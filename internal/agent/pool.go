package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/agentrt"
	"agentbox/internal/api"
	"agentbox/internal/claudesession"
	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/gitsafe"
	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// An agent placed on a pool runs in a runner pod in a Kubernetes cluster, which
// a hub hands out (internal/pool, agentbox runner). Its machine is its
// placement there: creating or starting it asks the pool for one, waits for a
// runner to claim it, gives the runner the agent's credentials and has it
// clone the branch; stopping it has the runner push its work in progress and
// ends the placement, and the pod with it. It has no worktree on this
// machine — the clone in the pod is its worktree — and none of Incus'
// snapshots, devices or GPU.

// poolWait is how long creating or starting a pool agent waits for a runner.
// A cluster adding a node for it takes minutes; one that can't, never.
const poolWait = 30 * time.Minute

// PoolOf is the pool a's machine is placed on, if any.
func PoolOf(a state.Agent) (string, bool) {
	name, err := pool.ParsePlacement(a.Placement)
	return name, err == nil && name != ""
}

// placementFor is the pool an agent of p is created on: the one asked for, or
// the project's default; "" is this machine. The project's places must allow it
// (state.Places). A pool must be connected, and the project's origin on
// GitHub, which the runner clones. A default that is another computer is the
// daemon's to send there, which it does before it gets here.
func (m *Manager) placementFor(p state.Project, repo gitrepo.Repo, asked string) (string, error) {
	placement := asked
	if placement == "" {
		placement = p.Places.Default
		if m.PoolOnly != "" {
			placement = pool.PoolPrefix + m.PoolOnly
		}
	}
	if strings.HasPrefix(placement, state.PlaceMachinePrefix) {
		return "", fmt.Errorf("%s's new agents go to another computer by default, and this one can't be made there: name a place", p.Name)
	}
	name, err := pool.ParsePlacement(placement)
	if err == nil {
		err = m.checkPoolOnly(name)
	}
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", p.CheckPlace(state.PlaceLocal, "")
	}
	if m.Pools == nil {
		return "", fmt.Errorf("this AgentBox can't place agents on pools: %w", errNoPools)
	}
	c, err := pool.Find(m.Pools.PoolsFile, name)
	if err != nil {
		return "", err
	}
	if err := c.Usable(); err != nil {
		return "", err
	}
	if err := m.poolAllows(p, name); err != nil {
		return "", err
	}
	if _, err := github.RepoOf(repo.Root); err != nil {
		return "", fmt.Errorf("pool placement needs a project whose origin is on GitHub: %w", err)
	}
	if p.Nesting {
		return "", errors.New("a pool's machines can't run Incus: turn nesting off for this project, or place its agents locally")
	}
	return name, nil
}

var errNoPools = errors.New("no pool runtime")

// ErrPoolOnly is what an AgentBox server (Manager.PoolOnly) answers a machine
// asked for anywhere but its pool.
var ErrPoolOnly = errors.New("an AgentBox server has no Incus, and runs every agent on its pool")

// checkPoolOnly refuses a placement (a pool's name, "" for this machine) that
// isn't the one pool of an AgentBox server.
func (m *Manager) checkPoolOnly(name string) error {
	if m.PoolOnly == "" || name == m.PoolOnly {
		return nil
	}
	if name == "" {
		return fmt.Errorf("a machine on this computer: %w, %s", ErrPoolOnly, m.PoolOnly)
	}
	return fmt.Errorf("the pool %s: %w, %s", name, ErrPoolOnly, m.PoolOnly)
}

// poolAllows refuses a pool p's places don't allow. An AgentBox server's one
// pool is always allowed: it has nowhere else.
func (m *Manager) poolAllows(p state.Project, name string) error {
	if m.PoolOnly == name && name != "" {
		return nil
	}
	return p.CheckPlace(pool.PoolPrefix+name, "")
}

// tempRef is where the daemon pushes an agent's starting commit, for its
// runner to make the branch from when the repository doesn't have it.
func tempRef(a state.Agent) string { return runnerapi.TempRefPrefix + a.Instance }

// buildOnPool is build's second half for an agent placed on a pool: the agent
// is in the store already, with its chat's defaults.
func (m *Manager) buildOnPool(ctx context.Context, pl plan, a state.Agent, undo *[]func()) (state.Agent, string, error) {
	m.Pools.Add(a.Instance, pool.Machine{Pool: pl.pool})
	*undo = append(*undo, func() {
		ctx := context.WithoutCancel(ctx)
		_ = m.Pools.Delete(ctx, a.Instance)
		// Its starting point went to the repository before the runner took
		// it: a create cancelled or failed while queued takes it back.
		m.forgetOnPool(ctx, pl.repo, a, false)
	})
	// The branch is on this machine too, where the agent started from, for
	// git and the app to show; its commits come back when it pushes.
	if !pl.repo.BranchExists(a.Branch) {
		if err := gitRun(pl.repo.Root, "branch", a.Branch, a.BaseCommit); err != nil {
			return a, "branch", err
		}
		*undo = append(*undo, func() { _ = pl.repo.DeleteBranch(a.Branch) })
	}
	if pl.tree != "" {
		// A fork's files: its runner puts them back as its work in
		// progress.
		undoWIP, err := m.poolForkWIP(ctx, pl.repo, a, pl.tree)
		if err != nil {
			return a, "files", err
		}
		*undo = append(*undo, undoWIP)
	}
	a, step, err := m.placeOnPool(ctx, a, pl.repo, pl.task, true)
	if err != nil {
		return a, step, err
	}
	if err := m.Store.SetAgentStatus(ctx, a.Project, a.Name, state.AgentReady); err != nil {
		return a, "state", err
	}
	a.Status = state.AgentReady
	return a, "", nil
}

// placeOnPool gets a's machine a placement and makes it the agent's: the
// starting commit pushed to the agent's temporary ref, a runner claimed and
// set up with the agent's credentials, its socket back to AgentBox, and its
// configuration, brief and terminal as on any machine.
func (m *Manager) placeOnPool(ctx context.Context, a state.Agent, repo gitrepo.Repo, task string, creating bool) (state.Agent, string, error) {
	poolName, _ := PoolOf(a)
	c, err := m.Pools.Client(poolName)
	if err != nil {
		return a, "pool", err
	}
	gh, err := github.RepoOf(repo.Root)
	if err != nil {
		return a, "pool", fmt.Errorf("pool placement needs a project whose origin is on GitHub: %w", err)
	}
	remote := "https://github.com/" + gh.Owner + "/" + gh.Name + ".git"
	token, err := m.Creds.GitHubToken(a.GitHubAccount)
	if err != nil {
		return a, "pool", err
	}
	if m.PoolRemote != nil {
		remote = m.PoolRemote(gh)
	}

	ref := tempRef(a)
	m.logf("Pushing %s's starting point, %s, to %s on %s", a.Ref(), shortCommit(a.BaseCommit), ref, gh)
	if err := pushRef(ctx, repo.Root, remote, token, a.BaseCommit, ref); err != nil {
		return a, "pushing the starting point", err
	}

	key := fmt.Sprintf("%s-%d", a.Instance, time.Now().UnixNano())
	req := hubapi.PoolPlacementRequest{
		IdempotencyKey: key, Label: "agentbox/" + a.Ref(), Repo: remote,
		Branch: a.Branch, Ref: ref, Commit: a.BaseCommit,
	}
	var placed hubapi.PoolPlacement
	for try := 0; ; try++ {
		// The same key makes a retry after a lost answer the same placement.
		if placed, err = c.Place(ctx, req); err == nil || try == 2 || ctx.Err() != nil {
			break
		}
		time.Sleep(time.Duration(try+1) * time.Second)
	}
	if err != nil {
		return a, "placing", err
	}
	a.PoolPlacement = placed.ID
	m.Pools.Add(a.Instance, pool.Machine{Pool: poolName, Placement: placed.ID})
	// Starting, not Running, until it is set up below: nothing may start
	// its AI tool before its logins are there.
	defer m.Pools.SettingUp(a.Instance)()
	if err := m.Store.SetAgentPoolPlacement(ctx, a.Project, a.Name, placed.ID); err != nil {
		return a, "state", err
	}
	m.logf("Asked the pool %s for a machine (%s)", poolName, placed.ID)

	wctx, cancel := context.WithTimeout(ctx, poolWait)
	defer cancel()
	// Where it is in the queue is the app's to show (Status.PoolQueue), until
	// a runner takes it or the wait ends.
	defer m.Pools.SetQueued(a.Instance, nil)
	if _, err := c.WaitConnected(wctx, placed.ID, 2*time.Second, func(p hubapi.PoolPlacement) {
		if p.Status == hubapi.PoolQueued {
			m.Pools.SetQueued(a.Instance, &pool.Queue{Position: p.QueuePosition, Waiting: p.Waiting})
		} else {
			m.Pools.SetQueued(a.Instance, nil)
		}
		switch {
		case p.Status == hubapi.PoolQueued && p.Waiting:
			m.logf("Waiting for a machine: the pool has none free, %d in the queue (the cluster may be adding a node)", p.QueuePosition)
		case p.Status == hubapi.PoolQueued:
			m.logf("Queued for a machine: %d in the queue", p.QueuePosition)
		case p.Status == hubapi.PoolClaimed:
			m.logf("The runner %s took it, and is connecting", p.Runner)
		case p.Status == hubapi.PoolConnected:
			m.logf("The runner %s is connected", p.Runner)
		}
	}); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("no runner of the pool %s took it within %s: the cluster has no room, or its runners can't reach the hub", poolName, poolWait)
		}
		return a, "waiting for a machine", err
	}

	m.logf("Cloning %s into the runner and checking out %s", gh, a.Branch)
	// The clone commits as a local agent's worktree would (GitIdentity): the
	// runner sets it in the repository, and signs its WIP commits with it.
	gitName, gitEmail := m.agentGitIdentity(ctx, a)
	if gitName == "" || gitEmail == "" {
		gitName, gitEmail = "AgentBox", "agentbox@users.noreply.github.com"
	}
	sessionKey, err := pool.SessionKey(m.Pools.PoolsFile, poolName, remote, a.Branch)
	if err != nil {
		return a, "setting the runner up", err
	}
	info, err := c.Setup(ctx, placed.ID, runnerapi.Setup{
		Repo: remote, Branch: a.Branch, Ref: ref, Commit: a.BaseCommit,
		User:     runnerapi.User{Name: m.User.Name, UID: m.User.UID, GID: m.User.GID},
		GitToken: token, GitName: gitName, GitEmail: gitEmail,
		Session: m.poolSession(ctx, a), SessionKey: sessionKey,
	})
	if err != nil {
		return a, "setting the runner up", err
	}
	m.Pools.SetRunnerInfo(a.Instance, placed.ID, info)
	if info.Workspace != "" && info.Workspace != a.Worktree {
		a.Worktree = info.Workspace
		if err := m.Store.SetAgentWorktree(ctx, a.Project, a.Name, a.Worktree); err != nil {
			return a, "state", err
		}
	}
	if info.Restored {
		m.logf("Its work in progress is back, on %s", shortCommit(info.Head))
	}
	if info.SessionRestored {
		m.logf("Its Claude Code session is back, for its chat to resume")
	}
	m.keepPoolSocket(a)
	files, err := m.sendAgentFiles(ctx, a, repo, creating)
	if err != nil {
		return a, "env files", err
	}
	m.recordFiles(ctx, a, files)
	m.logf("Configuring git, AI tool logins and the agent brief")
	if err := m.configure(ctx, a, "", files, task); err != nil {
		return a, "configure", err
	}
	m.logf("Starting the tmux session")
	if err := m.ensureSession(ctx, a); err != nil {
		return a, "session", err
	}
	return a, "", nil
}

// poolSession is the Claude Code session a pool agent's chat resumes, which
// its new runner brings back from the hub, where the runner before it kept
// it: a runner's disk goes with its pod, preempted or evicted. "" for
// another AI tool, or a chat with no session yet.
func (m *Manager) poolSession(ctx context.Context, a state.Agent) string {
	if a.AI != "claude" {
		return ""
	}
	c, err := m.Store.Chat(ctx, a.Project, a.Name)
	if err != nil || !claudesession.ValidID(c.SessionID) {
		return ""
	}
	return c.SessionID
}

// keepPoolSocket serves the agent's socket in its pod from this daemon, as the
// proxy device does on Incus: its tools reach AgentBox through it.
func (m *Manager) keepPoolSocket(a state.Agent) {
	if m.AgentSocket == nil || m.Pools == nil {
		return
	}
	host := m.AgentSocket(a.Instance)
	m.Pools.KeepSocket(a.Instance, api.InAgentSocket, func() (net.Conn, error) {
		return net.Dial("unix", host)
	})
}

// KeepPoolAgents tells m's pool runtime where every pool agent's machine is,
// and serves the sockets of those holding a placement: what a daemon does as
// it starts.
func (m *Manager) KeepPoolAgents(ctx context.Context) error {
	if m.Pools == nil {
		return nil
	}
	agents, err := m.Store.Agents(ctx, "")
	if err != nil {
		return err
	}
	for _, a := range agents {
		name, ok := PoolOf(a)
		if !ok {
			continue
		}
		m.Pools.Add(a.Instance, pool.Machine{Pool: name, Placement: a.PoolPlacement})
		if a.PoolPlacement != "" {
			m.keepPoolSocket(a)
		}
	}
	return nil
}

// startOnPool starts a pool agent: nothing when its runner is connected, a new
// placement otherwise, which picks its work in progress back up. A new
// placement of a stopped agent is as much a placement as its first, so the
// project's places must still allow the pool; replacing says that the agent was
// running and lost its runner, and it stays where it runs.
func (m *Manager) startOnPool(ctx context.Context, a state.Agent, replacing bool) error {
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	if errors.Is(err, agentrt.ErrUnreachable) {
		// Its machine most likely runs on, with work its runner hasn't
		// pushed: a new placement would end it.
		return fmt.Errorf("%s's pool can't be reached, so its machine is left as it is: %w", a.Ref(), err)
	}
	if err == nil && inst.Status == "Running" {
		m.keepPoolSocket(a)
		return m.ensureSession(ctx, a)
	}
	if m.Pools.BeingSetUp(a.Instance) {
		// Another start or its create holds the placement, and sets it up:
		// ending that placement below would undo it.
		return fmt.Errorf("%s's machine is starting: try again once it runs", a.Ref())
	}
	p, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	if name, ok := PoolOf(a); ok && !replacing {
		if err := m.poolAllows(p, name); err != nil {
			return err
		}
	}
	if a.PoolPlacement != "" {
		// What it held is over, or never connected: end it, so its pod
		// doesn't linger.
		_ = m.Runtime.ForceStop(ctx, a.Instance)
	}
	if _, step, err := m.placeOnPool(ctx, a, repo, "", false); err != nil {
		return &CreateError{Ref: a.Ref(), Step: step, Err: err}
	}
	return nil
}

// A pool agent's runner can be taken away from it — its spot node preempted,
// the pod evicted, the node drained or scaled down — or vanish with its node.
// The daemon hears of it from the pool runtime (pool.Runtime.OnLost) and has
// ReplaceLost place the agent again, on a new runner, which brings back its
// work in progress from refs/agentbox/wip/<branch>: nobody has to open it to
// bring it back. Only so often (ReplaceAttempts in ReplaceWithin): a pool
// that loses every runner it hands out would otherwise keep a node busy for
// nothing.
const (
	ReplaceAttempts = 3
	ReplaceWithin   = 30 * time.Minute
)

// ErrReplaceExhausted is ReplaceLost giving up: the agent's machine was
// replaced ReplaceAttempts times in ReplaceWithin already.
var ErrReplaceExhausted = errors.New("replaced too often")

// ReplaceLost places a pool agent whose runner was taken away (lost) again on
// a new runner, and reports whether it did. It doesn't for a runner that left
// on its own (idle), nor for an agent that isn't ready or no longer holds
// the lost placement — somebody stopped, released, retired or started it
// meanwhile — nor while another start sets its machine up. a is the agent as
// the store has it now. Past ReplaceAttempts in ReplaceWithin it records that
// the agent holds no machine, and answers an error wrapping
// ErrReplaceExhausted that says so.
func (m *Manager) ReplaceLost(ctx context.Context, a state.Agent, lost pool.Lost) (bool, error) {
	if _, ok := PoolOf(a); !ok || m.Pools == nil || !lost.Involuntary() {
		return false, nil
	}
	if a.Status != state.AgentReady || a.PoolPlacement == "" || a.PoolPlacement != lost.Placement || m.Pools.BeingSetUp(a.Instance) {
		return false, nil
	}
	if !m.Pools.TryReplace(a.Instance, time.Now(), ReplaceAttempts, ReplaceWithin) {
		m.stoppedOnPool(ctx, a)
		return false, fmt.Errorf("%s's machine was lost again (%s) after being replaced %d times in %s, so it stays stopped: start it again once the pool is steadier: %w",
			a.Ref(), lost.Reason(), ReplaceAttempts, ReplaceWithin, ErrReplaceExhausted)
	}
	m.logf("%s's machine was lost: %s. Placing it again on a new runner", a.Ref(), lost.Reason())
	if err := m.startOnPool(ctx, a, true); err != nil {
		return false, err
	}
	return true, nil
}

// stoppedOnPool records that a pool agent holds no placement once stopped.
func (m *Manager) stoppedOnPool(ctx context.Context, a state.Agent) {
	if err := m.Store.SetAgentPoolPlacement(ctx, a.Project, a.Name, ""); err != nil {
		m.logf("recording that %s holds no machine: %v", a.Ref(), err)
	}
}

// forgetOnPool removes a destroyed pool agent's temporary ref from the
// repository, and its work in progress with its branch when that goes too.
func (m *Manager) forgetOnPool(ctx context.Context, repo gitrepo.Repo, a state.Agent, deleteBranch bool) {
	m.Pools.Forget(a.Instance)
	gh, err := github.RepoOf(repo.Root)
	if err != nil {
		return
	}
	token, err := m.Creds.GitHubToken(a.GitHubAccount)
	if err != nil {
		return
	}
	remote := "https://github.com/" + gh.Owner + "/" + gh.Name + ".git"
	if m.PoolRemote != nil {
		remote = m.PoolRemote(gh)
	}
	refs := []string{tempRef(a)}
	if deleteBranch {
		refs = append(refs, runnerapi.WIPRef(a.Branch))
	}
	for _, ref := range refs {
		if err := pushRef(ctx, repo.Root, remote, token, "", ref); err != nil {
			m.logf("removing %s from %s: %v", ref, gh, err)
		}
	}
}

// FetchPoolBranch brings a pool agent's branch, as the agent last pushed it
// from its pod to GitHub, back to this machine's repository, where git, the
// review and a merge read it: it has no worktree here, and its branch here
// stays where it started otherwise. The branch is the agent's, so what GitHub
// has wins, a force-push included. A branch nobody pushed is no error.
func (m *Manager) FetchPoolBranch(ctx context.Context, a state.Agent) error {
	if _, ok := PoolOf(a); !ok || a.Branch == "" {
		return nil
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	remote, token, err := m.poolGit(repo, a)
	if err != nil {
		return err
	}
	ref := "refs/heads/" + a.Branch
	err = gitWithToken(ctx, repo.Root, token, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", gitsafe.UploadPack, "--end-of-options", remote, "+"+ref+":"+ref)
	if err != nil && strings.Contains(err.Error(), "couldn't find remote ref") {
		return nil
	}
	return err
}

// BranchDiff is a pool agent's work as its branch in the repository at root
// has it, measured from where it left its base, as Diff measures a worktree.
// A branch the repository doesn't have is no work yet.
func BranchDiff(root string, a state.Agent, onto []string, stat bool, paths ...string) (string, error) {
	rev := "refs/heads/" + a.Branch
	if a.Branch == "" || !(gitrepo.Repo{Root: root}).BranchExists(a.Branch) {
		return "", nil
	}
	base := gitrepo.DiffBaseAt(root, rev, a.BaseRef, a.BaseCommit, onto...)
	if base == "" {
		return "", nil
	}
	return gitrepo.DiffRevs(root, base, rev, stat, paths...)
}

// pushRef pushes commit from the repository at root to ref on remote, with
// the GitHub token when there is one; no commit deletes ref.
func pushRef(ctx context.Context, root, remote, token, commit, ref string) error {
	return gitWithToken(ctx, root, token, "push", "--quiet", "--no-verify", "--force", gitsafe.ReceivePack, "--end-of-options", remote, commit+":"+ref)
}

// gitWithToken runs git in the repository at root, signed in to GitHub with
// token when there is one.
func gitWithToken(ctx context.Context, root, token string, gitArgs ...string) error {
	var args []string
	if token != "" {
		// The token reaches git's helper through its environment, never its
		// command line.
		args = append(args, "-c", "credential.helper=",
			"-c", `credential.helper=!f() { test "$1" = get || exit 0; echo username=x-access-token; echo "password=$AGENTBOX_GIT_TOKEN"; }; f`)
	}
	args = append(args, gitArgs...)
	cmd := gitsafe.Command(ctx, root, args...)
	cmd.Env = append(cmd.Env, "AGENTBOX_GIT_TOKEN="+token)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %v: %s", gitsafe.Subcommand(gitArgs), err, strings.TrimSpace(out.String()))
	}
	return nil
}

// gitRun runs git in the repository at root.
func gitRun(root string, args ...string) error {
	out, err := gitsafe.Command(context.Background(), root, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}
