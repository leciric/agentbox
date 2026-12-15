package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agentbox/internal/gitrepo"
	"agentbox/internal/gitsafe"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// Restoring brings a past agent back as it was: the same name, a machine and
// a worktree on its branch, with any uncommitted work it had laid over it, and
// its chat (the daemon's restore.go). Its work is looked for wherever it may
// still be, in this order, and the first place that has it wins unless a later
// one has the same branch further on:
//
//  1. Its branch in this repository.
//  2. Its WIP ref here: what the destroy kept (keptRef), the worktree's files
//     on top of its last commit, or a pool agent's own WIP ref.
//  3. Its worktree, while it is still in the worktree trash.
//  4. Every remote, origin first: its branch, then its WIP ref.
//
// The committed work and the uncommitted work are found separately: the
// branch starts at the newest commit found, and the first work in progress
// that was made on that commit, or on one the branch can move to, is laid
// over it as uncommitted changes.

// keptRef is where Destroy keeps an agent's worktree, as a commit of its files
// on its last commit, until it is restored or deleted for good: its branch may
// go when nothing on it is only here, and its uncommitted files with the
// worktree. Named by the agent, not its branch, which a later agent may take.
func keptRef(agent string) string { return "refs/agentbox/archived/" + agent }

// keepWorktree records a's worktree on keptRef before Destroy removes it.
func (m *Manager) keepWorktree(repo gitrepo.Repo, a state.Agent) {
	if _, err := os.Stat(a.Worktree); err != nil {
		return // gone already: an earlier attempt's, or never made
	}
	if _, err := gitrepo.SnapshotWorktree(a.Worktree, keptRef(a.Name), runnerapi.WIPMarker); err != nil {
		m.logf("Keeping %s's worktree for a restore: %v", a.Ref(), err)
	}
}

// keepPoolWIP fetches a destroyed pool agent's WIP ref onto keptRef, before
// the destroy deletes it from GitHub: its worktree was in its pod.
func (m *Manager) keepPoolWIP(ctx context.Context, repo gitrepo.Repo, a state.Agent) {
	if a.Branch == "" {
		return
	}
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err = gitWithToken(ctx, repo.Root, token, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", gitsafe.UploadPack, "--end-of-options", remote, "+"+runnerapi.WIPRef(a.Branch)+":"+keptRef(a.Name))
	if err != nil && !strings.Contains(err.Error(), "couldn't find remote ref") {
		m.logf("Keeping %s's work in progress for a restore: %v", a.Ref(), err)
	}
}

// ForgetKept deletes what Destroy kept of a past agent for a restore: when it
// is deleted for good, or once it is back.
func ForgetKept(repo gitrepo.Repo, agent string) {
	_ = repo.DeleteRef(keptRef(agent))
}

// RestorePoint is where a past agent's work was found: the commit its branch
// starts at and the work in progress laid over it.
type RestorePoint struct {
	// Commit is where the branch starts; "" when no commit of it was found,
	// and it starts where it was made from.
	Commit string
	// Tree is a commit whose files are the uncommitted work, "" for none.
	Tree string
	// BranchHere says its branch is still in this repository, and is
	// checked out as it is rather than made again at Commit.
	BranchHere bool
	// Found says where each part came from, and Missed where nothing was,
	// in words, in the order they were looked at.
	Found, Missed []string
}

// ErrNothingLeft is a past agent none of whose work is anywhere any more.
var ErrNothingLeft = errors.New("nothing of its work is left")

// candidate is a commit found in one place.
type candidate struct {
	commit, where string
}

// FindRestorePoint looks for a past agent's work everywhere it may still be
// (see the top of this file), fetching its branch and WIP ref from every
// remote. It is ErrNothingLeft, with where it looked, when there is none.
func (m *Manager) FindRestorePoint(ctx context.Context, past state.ArchivedAgent) (RestorePoint, error) {
	var pt RestorePoint
	p, repo, err := m.project(ctx, past.Project)
	if err != nil {
		return pt, err
	}
	branch := past.Branch
	var commits, wips []candidate
	missed := func(what string) { pt.Missed = append(pt.Missed, what) }

	// 1. Its branch here.
	if branch != "" {
		if tip, err := repo.BranchTip(branch); err == nil && tip != "" {
			commits = append(commits, candidate{tip, "its branch " + branch + " in this repository"})
			pt.BranchHere = true
		} else {
			missed("its branch " + branch + " isn't in this repository")
		}
	}
	// 2. Its WIP ref here.
	if c, err := repo.ResolveCommit(keptRef(past.Name)); err == nil {
		wips = append(wips, candidate{c, "the WIP ref kept when it was removed"})
	}
	if branch != "" {
		if c, err := repo.ResolveCommit(runnerapi.WIPRef(branch)); err == nil {
			wips = append(wips, candidate{c, "its WIP ref " + runnerapi.WIPRef(branch) + " in this repository"})
		}
	}
	if len(wips) == 0 {
		missed("no WIP ref of it is in this repository")
	}
	// 3. Its worktree in the trash, laid over whatever commit wins below.
	trashed := m.trashedWorktree(past)
	if trashed == "" {
		missed("its worktree isn't in the worktree trash")
	}
	// 4. Every remote.
	if branch != "" {
		remotes, _ := repo.Remotes()
		if len(remotes) == 0 {
			missed("this repository has no remotes")
		}
		token := ""
		if account, err := m.GitHubAccountFor(p, past.GitHubAccount); err == nil {
			token, _ = m.Creds.GitHubToken(account)
		}
		for _, remote := range remotes {
			c, w := m.fetchPast(ctx, repo, remote, token, past)
			if c != "" {
				commits = append(commits, candidate{c, "its branch on " + remote})
			}
			if w != "" {
				wips = append(wips, candidate{w, "its WIP ref on " + remote})
			}
			if c == "" && w == "" {
				missed("neither its branch nor its WIP ref is on " + remote)
			}
		}
	}

	// The committed work: the first found, unless a later one is that branch
	// further on.
	if len(commits) > 0 {
		best := commits[0]
		for _, c := range commits[1:] {
			if c.commit != best.commit && repo.IsAncestor(best.commit, c.commit) {
				best = c
			}
		}
		pt.Commit = best.commit
		pt.Found = append(pt.Found, fmt.Sprintf("its commits, from %s (%s)", best.where, shortCommit(best.commit)))
	}
	// The uncommitted work: the first made on the commit the branch starts
	// at, or on one further on, which the branch then starts at instead.
	for _, w := range wips {
		parent, err := repo.ResolveCommit(w.commit + "^")
		if err != nil || repo.CommitSubject(w.commit) != runnerapi.WIPMarker {
			continue
		}
		if pt.Commit != "" && parent != pt.Commit && !repo.IsAncestor(pt.Commit, parent) {
			pt.Missed = append(pt.Missed, w.where+" was made on another commit, and is left out")
			continue
		}
		if pt.Commit != parent {
			pt.Commit = parent
			pt.Found = append(pt.Found, fmt.Sprintf("its last commit, from %s (%s)", w.where, shortCommit(parent)))
		}
		if !repo.SameTree(w.commit, parent) {
			pt.Tree = w.commit
			pt.Found = append(pt.Found, "its uncommitted work, from "+w.where)
		}
		break
	}
	if pt.Tree == "" && trashed != "" {
		parent := pt.Commit
		if parent == "" {
			parent = past.BaseCommit
		}
		if parent != "" {
			if c, err := repo.SnapshotDir(trashed, parent, runnerapi.WIPMarker); err == nil {
				if pt.Commit == "" {
					pt.Commit = parent
				}
				if !repo.SameTree(c, parent) {
					pt.Tree = c
					pt.Found = append(pt.Found, "its uncommitted work, from its worktree in the trash")
				}
			} else {
				m.logf("Reading %s's worktree in the trash: %v", past.Ref(), err)
			}
		}
	}
	if pt.Commit == "" {
		return pt, ErrNothingLeft
	}
	return pt, nil
}

// fetchPast fetches past's branch and WIP ref from remote, each onto a ref of
// its own, and returns the commits found: "" for none. A GitHub token is only
// ever handed to a remote on GitHub.
func (m *Manager) fetchPast(ctx context.Context, repo gitrepo.Repo, remote, token string, past state.ArchivedAgent) (commit, wip string) {
	if !strings.Contains(repo.RemoteURL(remote), "github.com") {
		token = ""
	}
	fetch := func(from, to string) string {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err := gitWithToken(ctx, repo.Root, token, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", gitsafe.UploadPack, "--end-of-options", remote, "+"+from+":"+to)
		if err != nil {
			if !strings.Contains(err.Error(), "couldn't find remote ref") {
				m.logf("Looking for %s's work on %s: %v", past.Ref(), remote, err)
			}
			return ""
		}
		c, _ := repo.ResolveCommit(to)
		return c
	}
	commit = fetch("refs/heads/"+past.Branch, "refs/remotes/"+remote+"/"+past.Branch)
	// Kept on a ref of its own until the restore is done with it
	// (ForgetFetched), so git can't collect it meanwhile.
	wip = fetch(runnerapi.WIPRef(past.Branch), fetchedRef(past.Name, remote))
	return commit, wip
}

// fetchedRef is where FindRestorePoint keeps a remote's WIP ref of agent.
func fetchedRef(agent, remote string) string {
	return "refs/agentbox/restore/" + agent + "/" + remote
}

// ForgetFetched deletes the WIP refs FindRestorePoint fetched from remotes.
func ForgetFetched(repo gitrepo.Repo, agent string) {
	refs, _ := repo.Refs("refs/agentbox/restore/" + agent + "/")
	for _, ref := range refs {
		_ = repo.DeleteRef(ref)
	}
}

// trashedWorktree is past's worktree in the worktree trash, the newest when
// several are, or "" when none is: trashWorktree names each
// <project>-<agent>-<time>.
func (m *Manager) trashedWorktree(past state.ArchivedAgent) string {
	prefix := past.Project + "-" + past.Name + "-"
	var found []string
	trashes, _ := m.Paths.WorktreeTrashes()
	for _, trash := range trashes {
		entries, _ := os.ReadDir(trash)
		for _, e := range entries {
			rest, ok := strings.CutPrefix(e.Name(), prefix)
			if ok && e.IsDir() && rest != "" && !strings.Contains(rest, "-") {
				found = append(found, filepath.Join(trash, e.Name()))
			}
		}
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool {
		a, _ := os.Stat(found[i])
		b, _ := os.Stat(found[j])
		return a != nil && b != nil && a.ModTime().After(b.ModTime())
	})
	return found[0]
}
