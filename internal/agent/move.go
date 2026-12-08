package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/gitrepo"
	"agentbox/internal/image"
	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// Moving an agent to another machine ("Continue on another machine"): from
// this machine's Incus to a pool's runner, or back. The agent stays the same
// agent — its row, name, branch, chat, timeline, checkpoints, pull request
// watch, review and notices are all keyed on it, in this daemon's store, and
// none of them has to be carried anywhere. Only its machine changes, as a pool
// agent's does each time it is placed again on a new runner:
//
//   - Freeze: its chat's turn is ended (the daemon does that), and its
//     worktree — committed or not, untracked files included, ignored ones not
//     — becomes a work-in-progress commit on its HEAD, the one shape both
//     sides already read: a runner puts runnerapi.WIPRef back as it clones,
//     and gitrepo.ApplyTree puts one back here.
//   - Carry: the AI tool's session, from inside the old machine, into the new
//     one's home, where its chat resumes it (Claude Code; see carrySession).
//   - Thaw: the new machine is made, the branch checked out on the commit, and
//     the files put back; the new one is checked before the old one goes.
//
// What ran in the old machine — processes, Docker containers and images, its
// desktop, anything outside the worktree and the session — doesn't come
// along.

// MoveResult says how a move went.
type MoveResult struct {
	// From and To are the placements: pool.Local, or "pool:<name>".
	From, To string
	// Head is the branch's commit, and WIP the commit of everything in the
	// worktree on it, as they were moved.
	Head, WIP string
	// SessionCarried is set when the AI tool's session came along, which its
	// chat resumes; otherwise its chat starts a new session told the
	// conversation.
	SessionCarried bool
}

// PlacementOf is where a's machine runs: pool.Local or "pool:<name>".
func PlacementOf(a state.Agent) string {
	if name, ok := PoolOf(a); ok {
		return pool.PoolPrefix + name
	}
	return pool.Local
}

// PlacementName is how a placement reads in a sentence.
func PlacementName(placement string) string {
	if name, ok := strings.CutPrefix(placement, pool.PoolPrefix); ok {
		return "the pool " + name
	}
	return "this machine"
}

// ErrSamePlace is a move to where the agent's machine already runs.
var ErrSamePlace = errors.New("it runs there already")

// moveRef is where a move keeps the commit of the agent's worktree in the
// project's repository while it moves.
func moveRef(a state.Agent) string { return "refs/agentbox/move/" + a.Name }

// Move gives a its machine at to — pool.Local (or "") for this machine, or
// "pool:<name>" — carrying its work and its AI tool's session there, and
// retires the machine it had. The caller has ended its chat's turn and keeps
// its chat stopped until Move returns. A failure past CheckMove leaves the
// agent where it was, stopped, with its work where it was.
func (m *Manager) Move(ctx context.Context, a state.Agent, to string) (MoveResult, error) {
	res, err := m.CheckMove(ctx, a, to)
	if err != nil {
		return res, err
	}
	p, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return res, err
	}
	if name, ok := strings.CutPrefix(res.To, pool.PoolPrefix); ok {
		return m.moveToPool(ctx, a, p, repo, name, res)
	}
	return m.moveHere(ctx, a, p, repo, res)
}

// CheckMove refuses a move Move would refuse before touching anything — to
// where a runs already, to a pool that wouldn't take it, from one pool to
// another — so a caller can say so before ending its chat's turn. It answers
// where from and to.
func (m *Manager) CheckMove(ctx context.Context, a state.Agent, to string) (MoveResult, error) {
	res := MoveResult{From: PlacementOf(a)}
	if a.IsLead() {
		return res, fmt.Errorf("%s is its project's chat, which has no machine", a.Ref())
	}
	if a.Status != state.AgentReady {
		return res, fmt.Errorf("%s is %s: only an agent that has its machine can move", a.Ref(), a.Status)
	}
	target, err := pool.ParsePlacement(to)
	if err != nil {
		return res, err
	}
	res.To = pool.Local
	if target != "" {
		res.To = pool.PoolPrefix + target
	}
	if res.To == res.From {
		return res, fmt.Errorf("%s: %w (%s)", a.Ref(), ErrSamePlace, PlacementName(res.To))
	}
	p, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return res, err
	}
	if target != "" {
		if _, onPool := PoolOf(a); onPool {
			// Pool to pool would be a placement on the other pool from the
			// first one's WIP ref: not offered yet.
			return res, errors.New("an agent moves between this machine and a pool, not from one pool to another: move it here first")
		}
		_, err := m.placementFor(ctx, p, repo, res.To)
		return res, err
	}
	if m.Pools == nil {
		return res, fmt.Errorf("%s is on a pool, and this daemon has none", a.Ref())
	}
	if worktree := m.WorktreeFor(p, a.Name); worktreeExists(worktree) {
		return res, fmt.Errorf("%s is in the way of its worktree here: remove it first", worktree)
	}
	if m.Pools.BeingSetUp(a.Instance) {
		return res, fmt.Errorf("%s's machine is starting: move it once it runs", a.Ref())
	}
	return res, nil
}

// moveToPool moves a, whose machine is on this machine's Incus, to the pool
// name.
func (m *Manager) moveToPool(ctx context.Context, a state.Agent, p state.Project, repo gitrepo.Repo, name string, res MoveResult) (MoveResult, error) {
	cleanup := context.WithoutCancel(ctx)
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return res, err
	}
	local := m.localRuntime()
	inst, err := local.Instance(ctx, a.Instance)
	if err != nil {
		return res, fmt.Errorf("%s's machine: %w", a.Ref(), err)
	}

	switch inst.Status {
	case "Frozen":
		if err := m.Resume(ctx, a); err != nil {
			return res, err
		}
		fallthrough
	case "Running":
		m.logf("Stopping %s, so nothing changes its worktree while it moves", a.Ref())
		if err := m.Stop(ctx, a); err != nil {
			return res, err
		}
	}

	m.logf("Saving its worktree, uncommitted changes and untracked files included")
	wip, err := gitrepo.SnapshotWorktree(a.Worktree, moveRef(a), runnerapi.WIPMarker)
	if err != nil {
		return res, fmt.Errorf("saving its worktree: %w", err)
	}
	defer func() { _ = repo.DeleteRef(moveRef(a)) }()
	head, err := repo.ResolveCommit(wip + "^1")
	if err != nil {
		return res, err
	}
	res.Head, res.WIP = head, wip
	if err := m.checkPoolCanResume(ctx, repo, a, remote, token, head); err != nil {
		return res, err
	}
	m.logf("Pushing its work in progress (%s, on %s) to %s", shortCommit(wip), shortCommit(head), runnerapi.WIPRef(a.Branch))
	if err := pushRef(ctx, repo.Root, remote, token, wip, runnerapi.WIPRef(a.Branch)); err != nil {
		return res, fmt.Errorf("pushing its work in progress: %w", err)
	}

	// From here the agent is the pool's: every call about its machine goes
	// there (agentrt.Placed), and its Incus instance is reached through
	// local only, until it is deleted once the new machine checks out.
	was := a
	a.Placement, a.Worktree, a.PoolPlacement = pool.PoolPrefix+name, runnerapi.Workspace, ""
	if err := m.Store.SetAgentPlace(ctx, a.Project, a.Name, a.Placement, a.Worktree); err != nil {
		return res, err
	}
	m.Pools.Add(a.Instance, pool.Machine{Pool: name})
	back := func(step string, err error) (MoveResult, error) {
		m.logf("%s failed; %s stays on this machine, stopped", step, a.Ref())
		_ = m.Pools.Delete(cleanup, a.Instance)
		m.Pools.Forget(a.Instance)
		if serr := m.Store.SetAgentPlace(cleanup, was.Project, was.Name, was.Placement, was.Worktree); serr != nil {
			m.logf("putting %s back on this machine: %v", a.Ref(), serr)
		}
		// The WIP ref would bring this attempt's files back over whatever
		// it does here next, the next time it goes to a pool; the
		// placement's starting point is no use to anyone either.
		for _, ref := range []string{runnerapi.WIPRef(a.Branch), tempRef(a)} {
			_ = pushRef(cleanup, repo.Root, remote, token, "", ref)
		}
		return res, &CreateError{Ref: a.Ref(), Step: step, Err: err}
	}
	placed, step, err := m.placeOnPool(ctx, a, repo, "")
	if err != nil {
		return back(step, err)
	}
	a = placed
	m.logf("Checking that its worktree on the runner is the one it left")
	if err := m.checkMovedWorktree(ctx, a, repo, head, wip); err != nil {
		return back("checking the worktree", err)
	}
	// Its session, from the old machine's disk (stopped, and reached through
	// local), for the worktree where the runner cloned.
	home, err := m.carrySession(ctx, local, was, a.Worktree)
	if err != nil {
		m.logf("Its %s session stays behind (%v): its chat starts a new one, told the conversation", a.AI, err)
	}
	defer removeHome(home)
	if home != "" {
		if err := m.pushHome(ctx, a, home); err != nil {
			m.logf("Its %s session couldn't be put back (%v): its chat starts a new one, told the conversation", a.AI, err)
		} else {
			res.SessionCarried = true
		}
	}

	m.logf("Removing its old machine and worktree here; its branch %s stays", a.Branch)
	if err := local.Delete(cleanup, was.Instance); err != nil && !errors.Is(err, agentrt.ErrNotFound) {
		m.logf("Deleting its old machine %s: %v", was.Instance, err)
	}
	if m.NodeModules != nil {
		m.NodeModules.Remove(was.Instance)
	}
	if err := repo.RemoveWorktree(was.Worktree); err != nil {
		m.logf("Removing its old worktree %s: %v", was.Worktree, err)
	}
	return res, nil
}

// checkPoolCanResume refuses a move to a pool whose runner wouldn't put the
// agent's work back: a runner starts the branch from the repository's own
// when GitHub has it, else from the agent's starting commit, and restores the
// work in progress only on top of that (runner.restoreWIP).
func (m *Manager) checkPoolCanResume(ctx context.Context, repo gitrepo.Repo, a state.Agent, remote, token, head string) error {
	tmp := "refs/agentbox/move-remote/" + a.Name
	defer func() { _ = repo.DeleteRef(tmp) }()
	err := gitWithToken(ctx, repo.Root, token, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--end-of-options", remote, "+refs/heads/"+a.Branch+":"+tmp)
	switch {
	case err == nil:
		pushed, err := repo.ResolveCommit(tmp)
		if err != nil {
			return err
		}
		if !repo.IsAncestor(pushed, head) {
			return fmt.Errorf("its branch %s on GitHub (%s) has commits this worktree doesn't (%s): pull or push them in the agent first, so the runner can carry on from here", a.Branch, shortCommit(pushed), shortCommit(head))
		}
	case strings.Contains(err.Error(), "couldn't find remote ref"):
		if !repo.IsAncestor(a.BaseCommit, head) {
			return fmt.Errorf("its branch isn't on GitHub, and doesn't start from its recorded base %s any more: push it from the agent first", shortCommit(a.BaseCommit))
		}
	default:
		return fmt.Errorf("reading its branch on GitHub: %w", err)
	}
	return nil
}

// checkMovedWorktree checks that a's worktree in its new machine is wip's
// files on head: what a runner restores, it restores only when it can, and
// carrying on with anything else would leave the agent's work behind.
func (m *Manager) checkMovedWorktree(ctx context.Context, a state.Agent, repo gitrepo.Repo, head, wip string) error {
	want, err := repo.ResolveRef(wip + "^{tree}")
	if err != nil {
		return err
	}
	// The worktree's tree from a copy of its index, as gitrepo's snapshots
	// are taken: the agent's own index is left alone.
	script := "set -e; cd " + shellQuote(a.Worktree) + `; i=$(mktemp); trap 'rm -f "$i"' EXIT; cp .git/index "$i" 2>/dev/null || true; ` +
		`GIT_INDEX_FILE="$i" git add --all; GIT_INDEX_FILE="$i" git write-tree; git rev-parse HEAD`
	var out, errOut strings.Builder
	if err := m.Runtime.UserExec(ctx, a.Instance, m.User.Name, script, nil, &out, &errOut); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(errOut.String()))
	}
	got := strings.Fields(out.String())
	if len(got) != 2 {
		return fmt.Errorf("reading its worktree: %q", out.String())
	}
	if got[1] != head {
		return fmt.Errorf("its branch is at %s there, not %s", shortCommit(got[1]), shortCommit(head))
	}
	if got[0] != want {
		return fmt.Errorf("its files there aren't the ones it left (tree %s, not %s)", shortCommit(got[0]), shortCommit(want))
	}
	return nil
}

// moveHere moves a, whose machine is on a pool, to this machine's Incus.
func (m *Manager) moveHere(ctx context.Context, a state.Agent, p state.Project, repo gitrepo.Repo, res MoveResult) (MoveResult, error) {
	cleanup := context.WithoutCancel(ctx)
	poolName, _ := PoolOf(a)
	if ready, err := m.baseReady(ctx); err != nil {
		return res, err
	} else if !ready {
		return res, errors.New("the base image isn't built: run agentbox image build")
	}
	worktree := m.WorktreeFor(p, a.Name)

	running := false
	if inst, err := m.Runtime.Instance(ctx, a.Instance); err == nil && inst.Status == "Running" {
		running = true
	}
	var home string
	if running {
		var err error
		if home, err = m.carrySession(ctx, m.Runtime, a, worktree); err != nil {
			m.logf("Its %s session stays behind (%v): its chat starts a new one, told the conversation", a.AI, err)
		}
	} else {
		// A runner's home goes with its pod.
		m.logf("Its runner is gone, and its %s session with it: its chat starts a new one, told the conversation", a.AI)
	}
	defer removeHome(home)

	ref := moveRef(a)
	defer func() { _ = repo.DeleteRef(ref) }()
	var wip, head string
	var err error
	if running {
		m.logf("Having its runner push its work in progress")
		if wip, head, err = m.snapshotOnPool(ctx, a, ref, runnerapi.WIPMarker); err != nil {
			return res, err
		}
	} else if wip, head, err = m.lastPoolWork(ctx, repo, a, ref); err != nil {
		return res, err
	}
	res.Head, res.WIP = head, wip

	switch {
	case running:
		m.logf("Ending its placement on the pool %s", poolName)
		if err := m.Runtime.Delete(ctx, a.Instance); err != nil {
			return res, fmt.Errorf("ending its placement: %w", err)
		}
	case a.PoolPlacement != "":
		// What it held is over, or never connected: end it, so its pod
		// doesn't linger.
		_ = m.Runtime.ForceStop(ctx, a.Instance)
	}
	was := a
	m.Pools.Forget(a.Instance)
	a.Placement, a.Worktree, a.PoolPlacement = "", worktree, ""
	if err := m.Store.SetAgentPlace(ctx, a.Project, a.Name, a.Placement, a.Worktree); err != nil {
		m.Pools.Add(was.Instance, pool.Machine{Pool: poolName})
		return res, err
	}
	var undo []func()
	back := func(step string, err error) (MoveResult, error) {
		m.logf("%s failed; %s stays on the pool %s, stopped: starting it places it again with its work", step, a.Ref(), poolName)
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		if serr := m.Store.SetAgentPlace(cleanup, was.Project, was.Name, was.Placement, was.Worktree); serr != nil {
			m.logf("putting %s back on the pool: %v", a.Ref(), serr)
		}
		m.Pools.Add(was.Instance, pool.Machine{Pool: poolName})
		return res, &CreateError{Ref: a.Ref(), Step: step, Err: err}
	}

	m.logf("Checking out %s on %s here, with its work in progress", a.Branch, shortCommit(head))
	if err := gitRun(repo.Root, "branch", "--force", a.Branch, head); err != nil {
		return back("branch", err)
	}
	if err := repo.AddWorktreeOn(worktree, a.Branch, "agentbox: "+a.Ref()); err != nil {
		return back("worktree", err)
	}
	undo = append(undo, func() { _ = repo.RemoveWorktree(worktree) })
	if err := gitrepo.ApplyTree(worktree, wip); err != nil {
		return back("worktree", err)
	}
	if step, err := m.makeMachine(ctx, a, repo, image.SnapshotRef(), nil, "", home, &undo); err != nil {
		return back(step, err)
	}
	res.SessionCarried = home != ""
	if err := m.Store.SetPausedAt(ctx, a.Project, a.Name, time.Time{}); err != nil {
		m.logf("recording that %s isn't paused: %v", a.Ref(), err)
	}
	m.EnsureImageCache(ctx, a)
	m.EnsureDockerOnDemand(ctx, a)
	m.EnsureBrowser(ctx, a)
	m.EnsureNesting(ctx, a, p)
	// Nothing of it is on GitHub's agentbox refs any more: what is left
	// there would come back over its work the next time it goes to a pool.
	m.forgetOnPool(cleanup, repo, was, true)
	return res, nil
}

// lastPoolWork is the work a pool agent with no runner left: its last WIP
// push when that is on its branch's HEAD on GitHub or after it, as a runner
// would put it back (runner.restoreWIP), otherwise its branch's HEAD as
// pushed. It is fetched to ref, and answered as the WIP commit and its HEAD.
func (m *Manager) lastPoolWork(ctx context.Context, repo gitrepo.Repo, a state.Agent, ref string) (wip, head string, err error) {
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return "", "", err
	}
	if err := m.FetchPoolBranch(ctx, a); err != nil {
		return "", "", err
	}
	branch, _ := repo.ResolveCommit("refs/heads/" + a.Branch)
	fetchErr := gitWithToken(ctx, repo.Root, token, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--end-of-options", remote, "+"+runnerapi.WIPRef(a.Branch)+":"+ref)
	if fetchErr == nil {
		got, _ := repo.ResolveCommit(ref)
		parent, perr := repo.ResolveCommit(got + "^1")
		if perr == nil && (branch == "" || repo.IsAncestor(branch, parent)) {
			return got, parent, nil
		}
		m.logf("Its last work in progress on GitHub isn't on its branch any more: carrying on from the branch")
	} else if !strings.Contains(fetchErr.Error(), "couldn't find remote ref") {
		return "", "", fmt.Errorf("fetching its work in progress: %w", fetchErr)
	}
	if branch == "" {
		return "", "", fmt.Errorf("neither its branch %s nor its work in progress is on GitHub", a.Branch)
	}
	wip, err = repo.CommitTreeOf(branch, branch, ref, runnerapi.WIPMarker)
	return wip, branch, err
}

// localRuntime is the runtime of this machine's own agents: what an agent's
// Incus instance is reached through once its record names a pool.
func (m *Manager) localRuntime() agentrt.Runtime {
	if p, ok := m.Runtime.(agentrt.Placed); ok {
		return p.Local
	}
	return m.Runtime
}

// carrySession copies a's AI tool's session out of its machine, on rt, into a
// new temporary directory laid out as its user's home, for a machine whose
// worktree is at worktree to resume it: "" when there is none to carry.
//
// Only Claude Code's for now: it keeps a session as one file named by its ID
// in a directory named for the session's working directory, which differs
// between the machines (Paths.Worktree here, runnerapi.Workspace on a pool),
// so the directory is renamed for the new one, and the old worktree's path in
// it is the new one's. The other tools' chats start a new session there told
// the conversation (chat.Process.Moved).
func (m *Manager) carrySession(ctx context.Context, rt agentrt.Runtime, a state.Agent, worktree string) (string, error) {
	if a.AI != "claude" {
		return "", nil
	}
	c, err := m.Store.Chat(ctx, a.Project, a.Name)
	if err != nil || c.SessionID == "" {
		return "", err
	}
	if !sessionIDPattern.MatchString(c.SessionID) {
		return "", fmt.Errorf("its session ID %q isn't one", c.SessionID)
	}
	tmp, err := os.MkdirTemp("", "agentbox-move-")
	if err != nil {
		return "", err
	}
	pulled := filepath.Join(tmp, "pulled")
	if err := os.Mkdir(pulled, 0o700); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if err := rt.PullDir(ctx, a.Instance, "/home/"+m.User.Name+"/.claude/projects", pulled); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("copying its sessions out: %w", err)
	}
	found, _ := filepath.Glob(filepath.Join(pulled, "projects", "*", c.SessionID+".jsonl"))
	if len(found) == 0 {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("its session %s isn't in its machine", c.SessionID)
	}
	home := filepath.Join(tmp, "home")
	dst := filepath.Join(home, ".claude", "projects", ClaudeProjectDir(worktree))
	if err := copySessionDir(filepath.Dir(found[0]), dst, a.Worktree, worktree); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	_ = os.RemoveAll(pulled)
	return home, nil
}

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// ClaudeProjectDir is the directory under ~/.claude/projects where Claude Code
// keeps the sessions started in dir: its path with every character that isn't
// a letter or digit made a '-'.
func ClaudeProjectDir(dir string) string {
	return nonAlnum.ReplaceAllString(dir, "-")
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// copySessionDir copies src's files and directories to dst, with from made to
// in its sessions' transcripts (*.jsonl): the session's working directory,
// and every path it named in it.
func copySessionDir(src, dst, from, to string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case !d.Type().IsRegular():
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".jsonl") && from != "" && from != to {
			data = rewritePaths(data, from, to)
		}
		return os.WriteFile(target, data, 0o600)
	})
}

// rewritePaths replaces the directory from with to in data wherever it is a
// whole path or the start of one, not where it is the start of a longer
// name (/w/agent-1 in /w/agent-10).
func rewritePaths(data []byte, from, to string) []byte {
	from = strings.TrimSuffix(from, "/")
	to = strings.TrimSuffix(to, "/")
	re := regexp.MustCompile(regexp.QuoteMeta(from) + `([/"\\\s'` + "`" + `:)]|$)`)
	return re.ReplaceAll(data, []byte(strings.ReplaceAll(to, "$", "$$")+"${1}"))
}

// removeHome removes the temporary directory carrySession made home in.
func removeHome(home string) {
	if home != "" {
		_ = os.RemoveAll(filepath.Dir(home))
	}
}
