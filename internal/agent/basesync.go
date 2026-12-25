package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
	"agentbox/internal/trace"
)

// A new agent starts from what the project's base branch is on its remote.
// Finding that out is a round trip, and a fetch of seconds only when the
// branch moved; it runs while the machine is made (baseCheck), and is waited
// for before anything reads the worktree. If the branch had moved, the
// worktree, which nobody has worked in, moves with it.

// baseRecent is how fresh the last sync must be for a create not to wait for
// a remote that hasn't answered yet: the daemon syncs a project someone is
// looking at every five minutes. What the remote then says is acted on when it
// does (finishLater).
const baseRecent = 10 * time.Minute

// askAgainAfter is how old a remote's answer may be when a create that had to
// wait for something else gets to go on. A variable for tests.
var askAgainAfter = time.Minute

// syncBase brings the project's base branch up to date with its remote
// (gitrepo.Repo.SyncBase), and says in the log what it did. It is best effort:
// an agent is still made from what the repository has when the remote can't be
// reached. It fetches from GitHub with the project's account, as its agents
// would.
func (m *Manager) syncBase(ctx context.Context, p state.Project, repo gitrepo.Repo) {
	token, _ := m.GitHubToken(p) // without one, the user's own credential helper
	synced, err := repo.SyncBase(ctx, token)
	m.logSync(synced, err)
}

func (m *Manager) logSync(synced gitrepo.Synced, err error) {
	switch {
	case err != nil:
		m.logf("Couldn't bring %s up to date with %s: %v", synced.Branch, shortRef(synced.Upstream.Ref), err)
	case synced.Moved:
		m.logf("Fast-forwarded %s to %s", synced.Branch, shortRef(synced.Upstream.Ref))
	}
}

// baseCheck is a create asking the remote, in the background, where the
// branches it starts from are, and fetching the ones that moved.
type baseCheck struct {
	repo   gitrepo.Repo
	from   string
	asked  time.Time
	recent time.Time // the last sync, when it is recent enough not to wait for this one

	stop     context.CancelFunc
	answered chan struct{} // the remote has said whether anything moved
	done     chan struct{} // and what moved is here

	// Once done is closed.
	synced gitrepo.Synced
	err    error
}

// checkBase starts a baseCheck for an agent made from from. inHurry is
// whether somebody waits for the agent's first turn.
func (m *Manager) checkBase(ctx context.Context, p state.Project, repo gitrepo.Repo, from string, inHurry bool) *baseCheck {
	// It may outlive the create, which has its own way to stop it.
	running, stop := context.WithCancel(context.WithoutCancel(ctx))
	c := &baseCheck{repo: repo, from: from, asked: time.Now(), stop: stop, answered: make(chan struct{}), done: make(chan struct{})}
	if last := repo.SyncedAt(); inHurry && time.Since(last) < baseRecent {
		c.recent = last
	}
	token, _ := m.GitHubToken(p) // without one, the user's own credential helper
	go func() {
		defer stop()
		defer close(c.done)
		var ups []gitrepo.Upstream
		if branch, base, ok := repo.BaseBranch(); ok {
			ups = append(ups, base)
			c.synced = gitrepo.Synced{Branch: branch, Upstream: base}
		}
		if up, ok := followed(repo, from); ok {
			ups = append(ups, up)
		} else if remote, _, ok := strings.Cut(from, "/"); ok && !repo.BranchExists(from) {
			// The remote's branch itself: origin/feature.
			if ref := "refs/remotes/" + from; hasRef(repo, ref) {
				ups = append(ups, gitrepo.Upstream{Remote: remote, Ref: ref})
			}
		}
		moved, err := repo.Moved(running, token, ups...)
		close(c.answered)
		if err != nil {
			c.err = err
			return
		}
		c.synced, c.err = repo.SyncMoved(running, token, c.asked, moved)
	}()
	return c
}

// wait waits for the check. late is true when it didn't: the last sync is
// recent and the remote hasn't answered yet. Once it has said that the base
// moved, the base is old whatever the last sync was, and is waited for.
func (c *baseCheck) wait(ctx context.Context) (late bool, err error) {
	if !c.recent.IsZero() {
		select {
		case <-c.answered:
		default:
			return true, nil
		}
	}
	select {
	case <-c.done:
		return false, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// end stops the check and waits for it, for a create that failed.
func (c *baseCheck) end() {
	if c != nil {
		c.stop()
		<-c.done
	}
}

// moveToBase waits for pl's baseCheck and, when the branch a is made from had
// moved, puts a's worktree and branch where it is now. late is whether the
// check is still to come.
func (m *Manager) moveToBase(ctx context.Context, a *state.Agent, c *baseCheck) (late bool, err error) {
	if late, err = c.wait(ctx); err != nil {
		return false, err
	}
	if late {
		m.logf("Starting from %s as it was %s ago: its remote hasn't answered yet", c.from, time.Since(c.recent).Round(time.Second))
		return true, nil
	}
	m.logSync(c.synced, c.err)
	commit, err := startCommit(c.repo, c.from)
	if err != nil || commit == a.BaseCommit {
		return false, err
	}
	m.logf("%s had moved: starting from %s", c.from, shortCommit(commit))
	if err := gitrepo.ResetWorktree(a.Worktree, commit); err != nil {
		return false, err
	}
	if err := m.Store.SetAgentBaseCommit(context.WithoutCancel(ctx), a.Project, a.Name, commit); err != nil {
		return false, err
	}
	a.BaseCommit = commit
	return false, nil
}

// lateBase waits for a check an agent started without, and has the agent told
// when it shows the agent started from an old base.
func (m *Manager) lateBase(ctx context.Context, a state.Agent, c *baseCheck) {
	defer c.stop()
	_ = trace.StepAfter(ctx, "base branch", a.Ref(), func(ctx context.Context) error {
		select {
		case <-c.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		m.logSync(c.synced, c.err)
		commit, err := startCommit(c.repo, c.from)
		if err != nil || commit == a.BaseCommit {
			return c.err
		}
		m.logf("%s started from %s, and %s has moved to %s", a.Ref(), shortCommit(a.BaseCommit), c.from, shortCommit(commit))
		if m.BaseMoved != nil {
			m.BaseMoved(ctx, a, fmt.Sprintf("%s moved while your machine was being made: your branch starts at %s, and %s is now at %s, which is already fetched. Bring it in (git merge %s) before you go far.",
				c.from, shortCommit(a.BaseCommit), c.from, shortCommit(commit), shortCommit(commit)))
		}
		return nil
	})
}

// startCommit is where an agent made from from starts, as last fetched.
func startCommit(repo gitrepo.Repo, from string) (string, error) {
	if newer, ok := newerBase(repo, from); ok {
		return newer, nil
	}
	return repo.ResolveCommit(from)
}

// newerBase is where an agent made from the project's base branch starts
// when that branch is behind its remote — a user's main that hasn't been
// pulled, and couldn't be fast-forwarded — rather than from a main that is
// missing what was merged since: the remote's copy, as last fetched, when it
// is strictly ahead. The local branch stays where it is. ok is false for any
// other starting point, and for a base branch with commits of its own.
func newerBase(repo gitrepo.Repo, from string) (string, bool) {
	up, ok := followed(repo, from)
	if !ok {
		return "", false
	}
	return repo.Ahead(from, up)
}

// followed is from's copy on a remote when an agent made from it follows that
// copy: from is the project's base branch, or the one checked out.
func followed(repo gitrepo.Repo, from string) (gitrepo.Upstream, bool) {
	if from == "" || from == "HEAD" || !repo.BranchExists(from) {
		return gitrepo.Upstream{}, false
	}
	if base, _, ok := repo.BaseBranch(); from != repo.CurrentBranch() && (!ok || from != base) {
		return gitrepo.Upstream{}, false
	}
	return repo.UpstreamOf(from)
}

func hasRef(repo gitrepo.Repo, ref string) bool {
	_, err := repo.ResolveRef(ref)
	return err == nil
}

// shortRef is a remote-tracking ref as git names it to a person: origin/main.
func shortRef(ref string) string {
	return strings.TrimPrefix(ref, "refs/remotes/")
}
