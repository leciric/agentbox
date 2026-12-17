package agent

import (
	"context"
	"errors"
	"fmt"
	"os"

	"agentbox/internal/gitrepo"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// ErrNoWIP is an agent with no worktree on this computer to save: a pool
// agent, whose runner pushes its own (runnerapi.WIPRef), or one whose
// machine isn't made yet or is gone.
var ErrNoWIP = errors.New("no worktree here to save")

func syncWIPRef(a state.Agent) string { return "refs/agentbox/sync-wip/" + a.Name }

// PushWIP saves a's worktree as it stands, uncommitted changes and untracked
// files included, as a work-in-progress commit on its branch's HEAD and
// pushes it to the branch's WIP ref on the project's remote, as moving it to
// a pool does (Move): never to the branch itself, so its pull request and CI
// see only what the agent pushed. Computer sync calls it while it is on, so
// another computer can carry the agent on.
//
// last is the commit it pushed before: when the worktree and HEAD are what
// that one holds, nothing is pushed and last is answered again.
func (m *Manager) PushWIP(ctx context.Context, a state.Agent, last string) (string, error) {
	if _, ok := PoolOf(a); ok || a.IsLead() || a.Worktree == "" || a.Branch == "" {
		return "", ErrNoWIP
	}
	if _, err := os.Stat(a.Worktree); err != nil {
		return "", ErrNoWIP
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return "", err
	}
	wt := gitrepo.Repo{Root: a.Worktree}
	wip, err := gitrepo.SnapshotWorktree(a.Worktree, syncWIPRef(a), runnerapi.WIPMarker)
	if err != nil {
		return "", fmt.Errorf("saving %s's worktree: %w", a.Ref(), err)
	}
	defer func() { _ = wt.DeleteRef(syncWIPRef(a)) }()
	if last != "" && sameSnapshot(wt, wip, last) {
		return last, nil
	}
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return "", err
	}
	if err := pushRef(ctx, a.Worktree, remote, token, wip, runnerapi.WIPRef(a.Branch)); err != nil {
		return "", fmt.Errorf("pushing %s's work in progress: %w", a.Ref(), err)
	}
	return wip, nil
}

// sameSnapshot says two work-in-progress commits hold the same files on the
// same HEAD.
func sameSnapshot(r gitrepo.Repo, a, b string) bool {
	for _, rev := range []string{"^{tree}", "^1"} {
		x, err1 := r.ResolveRef(a + rev)
		y, err2 := r.ResolveRef(b + rev)
		if err1 != nil || err2 != nil || x != y {
			return false
		}
	}
	return true
}
