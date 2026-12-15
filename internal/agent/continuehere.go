package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentbox/internal/claudesession"
	"agentbox/internal/gitrepo"
	"agentbox/internal/gitsafe"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// Continuing an agent another of the user's computers ran ("Continue here",
// computer sync's second part; the daemon's continuehere.go). Unlike a move
// to a paired AgentBox, the other computer has no part in it and may be off:
// what this computer knows of the agent is the last copy of its record that
// sync brought, and its work is what reached GitHub — its branch, and the
// work in progress computer sync pushes to runnerapi.WIPRef (PushWIP).
//
//   - Here, Arrive with Arrival.FromRemote: the branch and the work in
//     progress fetched from GitHub (fetchContinued), whichever is newer,
//     and a machine made on them as for any arrival.
//   - There, once that computer is back and sync tells it the agent goes on
//     elsewhere, HandOver: its machine stopped and its worktree saved, and
//     what it holds that this computer didn't take pushed to LeftRef, never
//     over the branch or its WIP ref, which are this computer's now.

// LeftRef is where computer machine leaves the work branch's agent had there
// that the computer it went on on didn't take. Under the machine first, so no
// branch name is ever the directory of another's ref.
func LeftRef(machine, branch string) string {
	return "refs/agentbox/left/" + machine + "/" + branch
}

// fetchContinued fetches, for an arrival FromRemote, ar's branch and its work
// in progress from the project's repository on GitHub into staging, and sets
// ar's Head and WIP: the work in progress when it is on the branch's tip or
// ahead of it, else the branch alone, answering the work in progress it left
// for being behind the branch.
func (m *Manager) fetchContinued(ctx context.Context, repo gitrepo.Repo, account string, ar *Arrival, staging string) (stale string, err error) {
	remote, token, err := m.poolGit(repo, state.Agent{GitHubAccount: account})
	if err != nil {
		return "", fmt.Errorf("its project's GitHub repository: %w", err)
	}
	m.logf("Fetching its branch %s and its work in progress from GitHub", ar.Branch)
	fetch := func(src, dst string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := gitWithToken(ctx, repo.Root, token, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", gitsafe.UploadPack, "--end-of-options", remote, "+"+src+":"+dst); err != nil {
			return "", err
		}
		return repo.ResolveCommit(dst)
	}
	tip, berr := fetch("refs/heads/"+ar.Branch, staging+"branch")
	wip, werr := fetch(runnerapi.WIPRef(ar.Branch), staging+"wip")
	if wip != "" {
		head, err := repo.ResolveCommit(wip + "^1")
		if err == nil && (tip == "" || tip == head || repo.IsAncestor(tip, head)) {
			ar.Head, ar.WIP = head, wip
			if ar.Want != "" && ar.Want != wip {
				m.logf("GitHub's work in progress (%s) isn't the one its record names (%s): taking GitHub's", shortCommit(wip), shortCommit(ar.Want))
			}
			return "", nil
		}
		m.logf("Its work in progress on GitHub (%s) is behind its branch (%s): taking the branch", shortCommit(wip), shortCommit(tip))
		stale = wip
	}
	if tip != "" {
		ar.Head, ar.WIP = tip, ""
		return stale, nil
	}
	return "", fmt.Errorf("neither its branch %s nor its work in progress is on GitHub, so nothing of its work can be carried on here (%v; %v)", ar.Branch, missingRef(berr), missingRef(werr))
}

// missingRef reads a fetch's error, the usual one shortly.
func missingRef(err error) string {
	if err == nil {
		return "fetched"
	}
	if strings.Contains(err.Error(), "couldn't find remote ref") {
		return "not there"
	}
	return err.Error()
}

// HandOver readies a, whose agent another of the user's computers carries on
// with from took (the commit it continued from: a work-in-progress commit or
// its branch's), to be retired here: its machine stopped, and its worktree,
// when that holds anything took doesn't, pushed to LeftRef(machine, branch)
// on the project's repository, machine being this computer. It answers that
// ref, or "" when nothing was left. A failure leaves a here, stopped, with
// its work in its worktree: the caller doesn't retire it then.
func (m *Manager) HandOver(ctx context.Context, a state.Agent, took, machine string) (string, error) {
	if a.IsLead() {
		return "", fmt.Errorf("%s is its project's chat", a.Ref())
	}
	if _, onPool := PoolOf(a); onPool {
		// Its runner pushes its own work in progress, which the other
		// computer fetched; what came after is in its runner, which its
		// retirement pushes no further.
		return "", nil
	}
	if a.Worktree == "" || !worktreeExists(a.Worktree) {
		return "", nil // nothing here to keep
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return "", err
	}
	if inst, err := m.localRuntime().Instance(ctx, a.Instance); err == nil {
		switch inst.Status {
		case "Frozen":
			if err := m.Resume(ctx, a); err != nil {
				return "", err
			}
			fallthrough
		case "Running":
			m.logf("Stopping %s, so nothing changes its worktree while it is handed over", a.Ref())
			if err := m.Stop(ctx, a); err != nil {
				return "", err
			}
		}
	}
	wip, err := gitrepo.SnapshotWorktree(a.Worktree, moveRef(a), runnerapi.WIPMarker)
	if err != nil {
		return "", fmt.Errorf("saving its worktree: %w", err)
	}
	defer func() { _ = repo.DeleteRef(moveRef(a)) }()
	if took != "" && holdsNoMore(repo, wip, took) {
		m.logf("Its worktree here holds nothing the other computer didn't take")
		return "", nil
	}
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return "", err
	}
	ref := LeftRef(machine, a.Branch)
	m.logf("Pushing the work it had here (%s) to %s", shortCommit(wip), ref)
	if err := pushRef(ctx, repo.Root, remote, token, wip, ref); err != nil {
		return "", fmt.Errorf("pushing the work it had here: %w", err)
	}
	return ref, nil
}

// holdsNoMore says the work-in-progress commit wip, made here, holds nothing
// took doesn't: the same files on the same HEAD, took being a work-in-progress
// commit or the HEAD itself. A took this repository doesn't have (it never
// came here) is unknown, so wip may hold more.
func holdsNoMore(repo gitrepo.Repo, wip, took string) bool {
	tree, err1 := repo.ResolveCommit(wip + "^{tree}")
	head, err2 := repo.ResolveCommit(wip + "^1")
	tookTree, err3 := repo.ResolveCommit(took + "^{tree}")
	if err1 != nil || err2 != nil || err3 != nil || tree != tookTree {
		return false
	}
	if head == took {
		return true
	}
	tookHead, err := repo.ResolveCommit(took + "^1")
	return err == nil && tookHead == head
}

// SessionExport is an agent's AI tool's session, as computer sync carries it.
type SessionExport struct {
	// Tool is the AI tool's id (claude), ID the session's, Worktree the
	// directory it was started in, whose path its file names.
	Tool, ID, Worktree string
	Data               []byte
}

// ExportSession reads a's AI tool's session out of its machine, for computer
// sync to carry to the user's other computers: only Claude Code's, one file
// (carrySession). ErrNoSession when there is none.
func (m *Manager) ExportSession(ctx context.Context, a state.Agent) (SessionExport, error) {
	if _, onPool := PoolOf(a); onPool || a.AI != "claude" || a.IsLead() {
		return SessionExport{}, ErrNoSession
	}
	home, err := m.carrySession(ctx, m.localRuntime(), a, a.Worktree)
	if err != nil {
		return SessionExport{}, err
	}
	if home == "" {
		return SessionExport{}, ErrNoSession
	}
	defer removeHome(home)
	c, err := m.Store.Chat(ctx, a.Project, a.Name)
	if err != nil {
		return SessionExport{}, err
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", "projects", ClaudeProjectDir(a.Worktree), c.SessionID+".jsonl"))
	if err != nil {
		return SessionExport{}, err
	}
	return SessionExport{Tool: a.AI, ID: c.SessionID, Worktree: a.Worktree, Data: data}, nil
}

// ErrNoSession is an agent with no session of its AI tool to carry.
var ErrNoSession = errors.New("no session to carry")

// SessionHome lays e out as its home had it, in a new temporary directory,
// for Arrival.Session: answering that directory, which the caller removes.
func SessionHome(e SessionExport) (string, error) {
	if e.Tool != "claude" || !claudesession.ValidID(e.ID) || e.Worktree == "" {
		return "", fmt.Errorf("a %s session %q can't be put back", e.Tool, e.ID)
	}
	dir, err := os.MkdirTemp("", "agentbox-continue-")
	if err != nil {
		return "", err
	}
	proj := filepath.Join(dir, ".claude", "projects", ClaudeProjectDir(e.Worktree))
	if err := os.MkdirAll(proj, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	if err := os.WriteFile(filepath.Join(proj, e.ID+".jsonl"), e.Data, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}
