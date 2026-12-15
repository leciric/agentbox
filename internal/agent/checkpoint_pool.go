package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// A pool agent's checkpoints. Its worktree is the clone in its runner's pod,
// so nothing here runs git on it: the runner commits the worktree, as the
// work-in-progress commit it pushes to GitHub anyway (runnerapi.WIPRef), and
// the daemon fetches that commit into the project's repository under the
// checkpoint's own ref, refs/agentbox/snapshots/<agent>/turn-<n>, where every
// checkpoint is. The WIP ref moves on with the next push; the checkpoint's
// ref keeps the commit here. A rollback goes the other way: the checkpoint
// is pushed to runnerapi.RestoreRef, and the runner puts its worktree back to
// it (runnerapi.PathRestore). A fork places a new agent on the same pool,
// its branch at the checkpoint's HEAD and its work in progress the
// checkpoint's files, which its runner puts back as it clones.

// poolGit is where a pool agent's runner clones from and pushes to, and the
// token that reaches it, for the project's repository repo.
func (m *Manager) poolGit(repo gitrepo.Repo, a state.Agent) (remote, token string, err error) {
	gh, err := github.RepoOf(repo.Root)
	if err != nil {
		return "", "", err
	}
	if token, err = m.Creds.GitHubToken(a.GitHubAccount); err != nil {
		return "", "", err
	}
	remote = "https://github.com/" + gh.Owner + "/" + gh.Name + ".git"
	if m.PoolRemote != nil {
		remote = m.PoolRemote(gh)
	}
	return remote, token, nil
}

// checkpointRepo is the repository an agent's checkpoint refs are in: its
// worktree's, which shares the project's, or for a pool agent the project's
// own, since its worktree isn't on this machine.
func (m *Manager) checkpointRepo(ctx context.Context, a state.Agent) (gitrepo.Repo, error) {
	if _, ok := PoolOf(a); !ok {
		return gitrepo.Repo{Root: a.Worktree}, nil
	}
	_, repo, err := m.project(ctx, a.Project)
	return repo, err
}

// snapshotOnPool records a pool agent's worktree on ref in the project's
// repository, answering the commit and the HEAD it was made on. The runner
// pushes its work in progress, and the commit it pushed is fetched; with
// nothing new to push, the work in progress it last pushed is the worktree
// still, and with none, the worktree is its HEAD's files.
func (m *Manager) snapshotOnPool(ctx context.Context, a state.Agent, ref, message string) (commit, head string, err error) {
	if m.Pools == nil {
		return "", "", fmt.Errorf("%s is on a pool, and this daemon has none", a.Ref())
	}
	p, err := m.Pools.Push(ctx, a.Instance)
	if err != nil {
		return "", "", fmt.Errorf("having its runner push its work: %w", err)
	}
	if p.Head == "" {
		return "", "", errors.New("its runner has no clone yet")
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return "", "", err
	}
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return "", "", err
	}
	defer func() {
		if err != nil {
			_ = repo.DeleteRef(ref)
		}
	}()
	wip := runnerapi.WIPRef(a.Branch)
	fetchErr := gitWithToken(ctx, repo.Root, token, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", remote, "+"+wip+":"+ref)
	if fetchErr != nil && !strings.Contains(fetchErr.Error(), "couldn't find remote ref") {
		return "", "", fmt.Errorf("fetching its work in progress: %w", fetchErr)
	}
	switch {
	case p.Commit != "":
		// What it pushed, even if a later push moved the WIP ref on since.
		if _, err := repo.ResolveCommit(p.Commit); err != nil {
			return "", "", fmt.Errorf("fetching its work in progress: %s moved past %s", wip, shortCommit(p.Commit))
		}
		commit = p.Commit
	case fetchErr == nil:
		// Nothing new: the last push is the worktree, if it was made on
		// the HEAD it has now.
		if got, err := repo.ResolveCommit(ref); err == nil {
			if parent, err := repo.ResolveCommit(got + "^1"); err == nil && parent == p.Head {
				commit = got
			}
		}
	}
	if commit == "" {
		// Nothing pushed on this HEAD: nothing changed since the clone, so
		// the worktree is HEAD's files. HEAD is where it started, or what
		// it pushed of its branch.
		if _, err := repo.ResolveCommit(p.Head); err != nil {
			if err := m.FetchPoolBranch(ctx, a); err != nil {
				return "", "", err
			}
		}
		if commit, err = repo.CommitTreeOf(p.Head, p.Head, "", message); err != nil {
			return "", "", fmt.Errorf("its HEAD %s isn't on this machine: %w", shortCommit(p.Head), err)
		}
	}
	if err := repo.SetRef(ref, commit); err != nil {
		return "", "", err
	}
	return commit, p.Head, nil
}

// restoreOnPool has a pool agent's runner put its worktree back to the
// checkpoint cp: the commit goes to the agent's RestoreRef for the runner to
// fetch, and is removed from there after.
func (m *Manager) restoreOnPool(ctx context.Context, a state.Agent, cp state.Checkpoint) error {
	if m.Pools == nil {
		return fmt.Errorf("%s is on a pool, and this daemon has none", a.Ref())
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return err
	}
	ref := runnerapi.RestoreRef(a.Branch)
	if err := pushRef(ctx, repo.Root, remote, token, cp.Commit, ref); err != nil {
		return fmt.Errorf("pushing the checkpoint for its runner: %w", err)
	}
	defer func() {
		if err := pushRef(context.WithoutCancel(ctx), repo.Root, remote, token, "", ref); err != nil {
			m.logf("removing %s: %v", ref, err)
		}
	}()
	if _, err := m.Pools.Restore(ctx, a.Instance, runnerapi.Restore{Ref: ref, Commit: cp.Commit}); err != nil {
		return err
	}
	return nil
}

// poolForkWIP gives a pool fork its files: tree, a checkpoint's commit, made
// a work-in-progress commit on the fork's starting commit and pushed to its
// branch's WIP ref, which the runner that takes it puts back as it clones.
// The undo removes it.
func (m *Manager) poolForkWIP(ctx context.Context, repo gitrepo.Repo, a state.Agent, tree string) (undo func(), err error) {
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return nil, err
	}
	commit, err := repo.CommitTreeOf(tree, a.BaseCommit, "", runnerapi.WIPMarker)
	if err != nil {
		return nil, err
	}
	ref := runnerapi.WIPRef(a.Branch)
	if err := pushRef(ctx, repo.Root, remote, token, commit, ref); err != nil {
		return nil, fmt.Errorf("pushing its files as its work in progress: %w", err)
	}
	return func() { _ = pushRef(context.WithoutCancel(ctx), repo.Root, remote, token, "", ref) }, nil
}

// PoolWorkInProgress is a pool agent's worktree as it is now, everything in
// it, committed or not: commit is its files on head, the HEAD its runner has,
// both in the project's repository (on a ref of the agent's snapshots, which
// go with it). Its branch here is what it pushed to GitHub; the commits on
// head beyond that, and what commit holds beyond head, it hasn't pushed.
func (m *Manager) PoolWorkInProgress(ctx context.Context, a state.Agent) (commit, head string, err error) {
	if _, ok := PoolOf(a); !ok {
		return "", "", fmt.Errorf("%s isn't on a pool", a.Ref())
	}
	return m.snapshotOnPool(ctx, a, snapshotRef(a.Name, "finish"), "agentbox work in progress "+a.Ref())
}
