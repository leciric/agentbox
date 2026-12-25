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
	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/image"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// Moving an agent to another AgentBox it is paired with: the leg of "Continue
// on another machine" where the agent stops being this daemon's. Its rows go
// with it (internal/transfer's agent archive, which the daemon sends), and
// its machine is frozen and thawed the way Move does it between this machine
// and a pool:
//
//   - Freeze (Leave, here): its machine stopped, its worktree a
//     work-in-progress commit on its HEAD (moveRef), its AI tool's session
//     copied out as it lies under its home (carrySession, not yet renamed for
//     a worktree there, whose path only the other side knows), and a git
//     bundle of its branch, that commit and its checkpoints' refs: the other
//     AgentBox may not share this one's GitHub access, so its git state goes
//     with it instead of through GitHub.
//   - Thaw (Arrive, on the other AgentBox): the bundle fetched, the branch
//     checked out on its HEAD and the work in progress put back, the session
//     renamed for its worktree there, and a machine made as moveHere makes
//     one.
//
// Until the other AgentBox says it has the agent, nothing here is gone: a
// move that fails leaves it here, stopped, with its work in its worktree.
// Only an agent on this machine's Incus leaves this way; one on a pool comes
// here first.

// Leaving is an agent frozen to go to a paired AgentBox (Leave).
type Leaving struct {
	Agent state.Agent
	// Origin is its project's GitHub repository, owner/name, which the
	// other AgentBox finds the project by.
	Origin string
	// Head is its branch's commit and WIP its whole worktree's on it.
	Head, WIP string
	// Refs are its checkpoints' refs.
	Refs []string
	// Home is a directory laid out as its user's home with its AI tool's
	// session in it, for its worktree here; "" when none came along.
	Home string
	// Files are its gitignored files, when its project sends them off this
	// computer (agentfiles.go).
	Files []gitrepo.CarriedFile

	repo gitrepo.Repo
}

// checkpointPrefixes are where an agent's checkpoints and snapshots are in
// its project's repository.
func checkpointPrefixes(name string) []string {
	return []string{"refs/agentbox/snapshots/" + name + "/", "refs/agentbox/pre-restore/" + name + "/"}
}

// CheckLeave refuses a move to a paired AgentBox that can't happen, before
// anything changes, and answers its project's GitHub repository (owner/name).
func (m *Manager) CheckLeave(ctx context.Context, a state.Agent) (string, error) {
	if a.IsLead() {
		return "", fmt.Errorf("%s is its project's chat, which has no machine", a.Ref())
	}
	if a.Status != state.AgentReady {
		return "", fmt.Errorf("%s is %s: only an agent that has its machine can move", a.Ref(), a.Status)
	}
	if pool, ok := PoolOf(a); ok {
		return "", fmt.Errorf("%s runs on the pool %s: move it to this machine first, then to the other AgentBox", a.Ref(), pool)
	}
	if err := stayUntrusted(a); err != nil {
		return "", err
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return "", err
	}
	gh, err := github.RepoOf(repo.Root)
	if err != nil {
		return "", fmt.Errorf("%s's project has no GitHub repository, which the other AgentBox finds it by: %w", a.Ref(), err)
	}
	return gh.Owner + "/" + gh.Name, nil
}

// Leave freezes a to go to a paired AgentBox: its machine stopped, its
// worktree saved and its session copied out. Release takes back what Leave
// made, whether the agent went or not.
func (m *Manager) Leave(ctx context.Context, a state.Agent) (*Leaving, error) {
	origin, err := m.CheckLeave(ctx, a)
	if err != nil {
		return nil, err
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return nil, err
	}
	l := &Leaving{Agent: a, Origin: origin, repo: repo}
	if l.Files, err = m.carriedFiles(ctx, a, repo); err != nil {
		return nil, fmt.Errorf("reading the project's files: %w", err)
	}
	local := m.localRuntime()
	inst, err := local.Instance(ctx, a.Instance)
	if err != nil {
		return nil, fmt.Errorf("%s's machine: %w", a.Ref(), err)
	}
	switch inst.Status {
	case "Frozen":
		if err := m.Resume(ctx, a); err != nil {
			return nil, err
		}
		fallthrough
	case "Running":
		m.logf("Stopping %s, so nothing changes its worktree while it moves", a.Ref())
		if err := m.Stop(ctx, a); err != nil {
			return nil, err
		}
	}
	m.logf("Saving its worktree, uncommitted changes and untracked files included")
	if l.WIP, err = gitrepo.SnapshotWorktree(a.Worktree, moveRef(a), runnerapi.WIPMarker); err != nil {
		return nil, fmt.Errorf("saving its worktree: %w", err)
	}
	if l.Head, err = repo.ResolveCommit(l.WIP + "^1"); err != nil {
		l.Release()
		return nil, err
	}
	for _, prefix := range checkpointPrefixes(a.Name) {
		refs, _ := repo.Refs(prefix)
		l.Refs = append(l.Refs, refs...)
	}
	// The session as it lies here: the other side renames it for its own
	// worktree, whose path only it knows.
	if l.Home, err = m.carrySession(ctx, local, a, a.Worktree); err != nil {
		m.logf("Its %s session stays behind (%v): its chat starts a new one there, told the conversation", a.AI, err)
	}
	return l, nil
}

// Bundle writes a git bundle of l's branch, work in progress and checkpoints
// to path, from base on when the other side has it (else its whole history).
func (l *Leaving) Bundle(ctx context.Context, path, base string) error {
	args := []string{"bundle", "create", "--quiet", path, "refs/heads/" + l.Agent.Branch, moveRef(l.Agent)}
	args = append(args, l.Refs...)
	if base != "" && base != l.Head {
		args = append(args, "--not", base)
	}
	return gitRun(l.repo.Root, args...)
}

// Release takes back what Leave made: the work-in-progress ref and the copy
// of the session.
func (l *Leaving) Release() {
	_ = l.repo.DeleteRef(moveRef(l.Agent))
	removeHome(l.Home)
}

// Arrival is an agent a paired AgentBox sent, as Arrive makes it here.
type Arrival struct {
	// Name is the name it asks for here (its own there), ID its own.
	Name, ID string
	Title    string
	AI       string
	// Interface is chat or cli.
	Interface    string
	Autonomous   bool
	FinishNotice string
	CreatedAt    time.Time
	Branch       string
	BaseRef      string
	BaseCommit   string
	// Head and WIP are as Leaving's; Refs its checkpoints' refs there, all
	// in Bundle, a git bundle's path.
	Head, WIP string
	Refs      []string
	Bundle    string
	// FromRemote takes its branch and work in progress from the project's
	// GitHub repository instead of Bundle, as continuing an agent another of
	// the user's computers ran does (ContinueHere): Head and WIP are then
	// found there, not given, and Refs are none.
	FromRemote bool
	// Want, with FromRemote, is the work in progress the agent's record
	// last named, which GitHub's is expected to be.
	Want string
	// Worktree is where its worktree was there, and Session a directory
	// laid out as its home there with its AI tool's session, or "".
	Worktree, Session string
	SessionID         string
	// Files and NoFiles are Leaving's Files and its agent's NoFiles.
	Files   []gitrepo.CarriedFile
	NoFiles bool
	// Added runs once the agent is listed and its machine made, before it
	// is ready: what fails there undoes the arrival. refs maps each of Refs
	// to the ref it is on here.
	Added func(ctx context.Context, a state.Agent, refs map[string]string) error
}

// Arrived is what Arrive made.
type Arrived struct {
	Agent state.Agent
	// Head is the commit its branch is on and WIP the work in progress put
	// back on it ("" for none).
	Head, WIP string
	// StaleWIP, for an arrival FromRemote, is work in progress GitHub had
	// that its branch has moved on from since, so it was left there.
	StaleWIP string
	// SessionCarried says its AI tool's session came along, for its chat to
	// resume.
	SessionCarried bool
}

// ArrivalName is the name an agent called name takes in project here: its
// own when nothing here has it (a live or a past agent, a worktree), else the
// next free agent-NN, which only reserve takes (answering "" without it).
func (m *Manager) ArrivalName(ctx context.Context, project, name string, reserve bool) (string, error) {
	p, repo, err := m.project(ctx, project)
	if err != nil {
		return "", err
	}
	free := validateName(name) == nil && name != ""
	if free {
		if _, err := m.Store.Agent(ctx, project, name); err == nil {
			free = false
		} else if !errors.Is(err, state.ErrNotFound) {
			return "", err
		}
	}
	if free {
		if past, err := m.Store.PastAgentNames(ctx, project); err == nil {
			for _, n := range past {
				if n == name {
					free = false
				}
			}
		}
	}
	if free && worktreeExists(m.WorktreeFor(p, name)) {
		free = false
	}
	if free {
		return name, nil
	}
	if !reserve {
		return "", nil
	}
	return m.nextName(ctx, p, repo)
}

// CheckArrive refuses an agent running ai that couldn't be made here in
// project: its places leave this computer out, it has no login for its AI tool,
// or no base image to make its machine.
func (m *Manager) CheckArrive(ctx context.Context, project, ai string) error {
	if _, ok := Tools[ai]; !ok {
		return fmt.Errorf("this AgentBox doesn't know the AI tool %q", ai)
	}
	p, _, err := m.project(ctx, project)
	if err != nil {
		return err
	}
	if err := p.CheckPlace(state.PlaceLocal, ""); err != nil {
		return err
	}
	if _, err := m.CheckLogin(ai, p, Logins{}); err != nil {
		return err
	}
	if err := m.checkImageTool(ctx, ai); err != nil {
		return err
	}
	if ready, err := m.baseReady(ctx); err != nil {
		return err
	} else if !ready {
		return errors.New("its base image isn't built: run agentbox image build there")
	}
	return nil
}

// HasCommit says project's repository here has commit.
func (m *Manager) HasCommit(ctx context.Context, project, commit string) bool {
	_, repo, err := m.project(ctx, project)
	if err != nil || commit == "" {
		return false
	}
	_, err = repo.ResolveCommit(commit + "^{commit}")
	return err == nil
}

// FetchOrigin fetches project's repository's origin here, with its GitHub
// login: what a bundle that starts from a commit this AgentBox didn't have
// yet needs.
func (m *Manager) FetchOrigin(ctx context.Context, project string) error {
	p, repo, err := m.project(ctx, project)
	if err != nil {
		return err
	}
	token, _ := m.Creds.GitHubToken(p.GitHubAccount)
	return repo.Fetch(ctx, "origin", token)
}

// Arrive makes, in project, the agent a paired AgentBox sent: its branch
// and worktree from the bundle, its session renamed for its worktree here,
// and its machine. A failure takes all of that back.
func (m *Manager) Arrive(ctx context.Context, project string, ar Arrival) (Arrived, error) {
	var out Arrived
	p, repo, err := m.project(ctx, project)
	if err != nil {
		return out, err
	}
	if err := m.CheckArrive(ctx, project, ar.AI); err != nil {
		return out, err
	}
	logins, err := m.CheckLogin(ar.AI, p, Logins{})
	if err != nil {
		return out, err
	}
	ghAccount, err := m.GitHubAccountFor(p, "")
	if err != nil {
		return out, err
	}
	name, err := m.ArrivalName(ctx, project, ar.Name, true)
	if err != nil {
		return out, err
	}
	iface, err := interfaceFor(ar.AI, ar.Interface)
	if err != nil {
		return out, err
	}
	if ar.Branch == "" || strings.HasPrefix(ar.Branch, "-") || gitRun(repo.Root, "check-ref-format", "refs/heads/"+ar.Branch) != nil {
		return out, fmt.Errorf("its branch %q can't be one here", ar.Branch)
	}
	cleanup := context.WithoutCancel(ctx)
	var undo []func()
	fail := func(step string, err error) (Arrived, error) {
		m.logf("%s failed; taking the arrival back", step)
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		return Arrived{}, &CreateError{Ref: project + "/" + name, Step: step, Err: err}
	}

	// Its git state, from the bundle or GitHub, under refs of its own until
	// it is known to be whole.
	staging := "refs/agentbox/arriving/" + name + "/"
	defer func() {
		refs, _ := repo.Refs(staging)
		for _, ref := range refs {
			_ = repo.DeleteRef(ref)
		}
	}()
	if ar.FromRemote {
		ar.Refs = nil
		if out.StaleWIP, err = m.fetchContinued(ctx, repo, ghAccount, &ar, staging); err != nil {
			return fail("fetching its branch", err)
		}
	} else {
		m.logf("Fetching its branch %s, its work in progress and %d checkpoint refs from what was sent", ar.Branch, len(ar.Refs))
		if err := gitRun(repo.Root, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", ar.Bundle, "+refs/*:"+staging+"*"); err != nil {
			return fail("fetching its branch", err)
		}
	}
	for _, c := range []string{ar.Head, ar.WIP} {
		if c == "" && ar.FromRemote {
			continue // no work in progress: its branch as it was pushed
		}
		if _, err := repo.ResolveCommit(c + "^{commit}"); err != nil {
			return fail("fetching its branch", fmt.Errorf("what was sent doesn't hold %s", shortCommit(c)))
		}
	}
	if ar.WIP != "" || !ar.FromRemote {
		if wipHead, err := repo.ResolveCommit(ar.WIP + "^1"); err != nil || wipHead != ar.Head {
			return fail("fetching its branch", fmt.Errorf("its work in progress %s isn't on its branch's %s", shortCommit(ar.WIP), shortCommit(ar.Head)))
		}
	}
	oldTip, _ := repo.BranchTip(ar.Branch)
	if oldTip != "" && oldTip != ar.Head && !repo.IsAncestor(oldTip, ar.Head) {
		return fail("branch", fmt.Errorf("this AgentBox has a branch %s with commits the agent's doesn't (%s): rename or remove it here first", ar.Branch, shortCommit(oldTip)))
	}

	a := state.Agent{
		Project: p.Name, Name: name, ID: ar.ID, Title: ar.Title,
		Instance: InstanceName(p.Name, name), AI: ar.AI, Autonomous: ar.Autonomous,
		Branch: ar.Branch, BaseRef: ar.BaseRef, BaseCommit: ar.BaseCommit,
		Worktree: m.WorktreeFor(p, name), Status: state.AgentCreating, CreatedAt: ar.CreatedAt,
		Source: image.SnapshotRef(), Interface: iface, FinishNotice: ar.FinishNotice,
		ClaudeAccount: logins.Claude, CodexAccount: logins.Codex, OpenCodeAccounts: logins.OpenCode,
		CursorAccount: logins.Cursor, GeminiAccount: logins.Gemini, CopilotAccount: logins.Copilot,
		GitHubAccount: ghAccount, NoFiles: ar.NoFiles,
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now()
	}
	// It keeps its id: the same agent, wherever it runs.
	if err := m.Store.AddAgent(ctx, a); err != nil {
		return fail("state", err)
	}
	undo = append(undo, func() { _ = m.Store.RemoveAgent(cleanup, a.Project, a.Name) })

	m.logf("Checking out %s on %s here, with its work in progress", a.Branch, shortCommit(ar.Head))
	if err := gitRun(repo.Root, "branch", "--force", a.Branch, ar.Head); err != nil {
		return fail("branch", err)
	}
	undo = append(undo, func() {
		if oldTip != "" {
			_ = gitRun(repo.Root, "branch", "--force", a.Branch, oldTip)
		} else {
			_ = repo.DeleteBranch(a.Branch)
		}
	})
	refs := map[string]string{}
	for _, ref := range ar.Refs {
		to := ""
		for _, prefix := range checkpointPrefixes(ar.Name) {
			if rest, ok := strings.CutPrefix(ref, prefix); ok && rest != "" {
				to = strings.TrimSuffix(prefix, ar.Name+"/") + name + "/" + rest
			}
		}
		if to == "" {
			continue // not a checkpoint's: nothing else is taken from it
		}
		if err := gitRun(repo.Root, "update-ref", to, staging+strings.TrimPrefix(ref, "refs/")); err != nil {
			m.logf("Its checkpoint %s stays behind: %v", ref, err)
			continue
		}
		refs[ref] = to
	}
	undo = append(undo, func() { deleteAgentRefs(repo, a.Name) })
	if err := repo.AddWorktreeOn(a.Worktree, a.Branch, "agentbox: "+a.Ref()); err != nil {
		return fail("worktree", err)
	}
	undo = append(undo, func() { _ = repo.RemoveWorktree(a.Worktree) })
	if ar.WIP != "" {
		if err := gitrepo.ApplyTree(a.Worktree, ar.WIP); err != nil {
			return fail("worktree", err)
		}
	}

	files, err := m.writeCarried(repo, a.Worktree, ar.Files)
	if err != nil {
		return fail("env files", err)
	}
	m.recordFiles(ctx, a, files)

	home, err := m.rehomeSession(ar, a.Worktree)
	if err != nil {
		m.logf("Its %s session couldn't be put back (%v): its chat starts a new one, told the conversation", a.AI, err)
	}
	defer removeHome(home)
	if m.NodeModules != nil {
		undo = append(undo, func() { m.NodeModules.Remove(a.Instance) })
	}
	if step, err := m.makeMachine(ctx, a, repo, image.SnapshotRef(), files, "", home, &undo); err != nil {
		return fail(step, err)
	}
	if ar.Added != nil {
		if err := ar.Added(ctx, a, refs); err != nil {
			return fail("its records", err)
		}
	}
	if err := m.Store.SetAgentStatus(ctx, a.Project, a.Name, state.AgentReady); err != nil {
		return fail("state", err)
	}
	a.Status = state.AgentReady
	m.EnsureImageCache(ctx, a)
	m.EnsureDockerOnDemand(ctx, a)
	m.EnsureBrowser(ctx, a)
	m.EnsureNesting(ctx, a, p)
	out.Agent, out.SessionCarried, out.Head, out.WIP = a, home != "", ar.Head, ar.WIP
	return out, nil
}

// rehomeSession is the session an arrival brought, in a new temporary
// directory laid out as its home, renamed for its worktree here: "" when it
// brought none.
func (m *Manager) rehomeSession(ar Arrival, worktree string) (string, error) {
	if ar.Session != "" && ar.AI == "codex" && ar.SessionID != "" {
		// A Codex rollout names no directory: it goes back as it was.
		src := filepath.Join(ar.Session, ".codex", "sessions")
		if _, err := os.Stat(src); err != nil {
			return "", nil // none came: a paired AgentBox sends Claude Code's alone
		}
		tmp, err := os.MkdirTemp("", "agentbox-move-")
		if err != nil {
			return "", err
		}
		home := filepath.Join(tmp, "home")
		if err := claudesession.CopyDir(src, filepath.Join(home, ".codex", "sessions"), "", ""); err != nil {
			_ = os.RemoveAll(tmp)
			return "", err
		}
		return home, nil
	}
	if ar.Session == "" || ar.AI != "claude" || !claudesession.ValidID(ar.SessionID) {
		return "", nil
	}
	found, _ := filepath.Glob(filepath.Join(ar.Session, ".claude", "projects", "*", ar.SessionID+".jsonl"))
	if len(found) == 0 {
		return "", fmt.Errorf("its session %s wasn't in what was sent", ar.SessionID)
	}
	tmp, err := os.MkdirTemp("", "agentbox-move-")
	if err != nil {
		return "", err
	}
	home := filepath.Join(tmp, "home")
	dst := filepath.Join(home, ".claude", "projects", ClaudeProjectDir(worktree))
	if err := claudesession.CopyDir(filepath.Dir(found[0]), dst, ar.Worktree, worktree); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	return home, nil
}
