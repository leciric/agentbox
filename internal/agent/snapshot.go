package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// A snapshot has two halves: the machine (an Incus snapshot) and the worktree
// (a commit on refs/agentbox/snapshots/<agent>/<name> holding tracked and
// untracked files, whose parent is the branch's commit at that moment). The
// worktree is a host mount, so an Incus snapshot alone would miss it.

// initialSnapshot is taken when an agent is created, so it can always go back.
const initialSnapshot = "initial"

var snapshotNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

func snapshotRef(agent, name string) string { return "refs/agentbox/snapshots/" + agent + "/" + name }

type Snapshot struct {
	Name      string
	CreatedAt time.Time
	Head      string // the commit the agent's branch was on
}

// Snapshot captures the agent's machine and worktree. With consistent, the
// agent is paused while both halves are taken, so they match exactly.
func (m *Manager) Snapshot(ctx context.Context, a state.Agent, name string, consistent bool) (Snapshot, error) {
	if name == "" {
		name = "snap-" + time.Now().Format("20060102-150405")
	}
	if !snapshotNameRe.MatchString(name) || name == "rm" || strings.HasPrefix(name, "base-") || strings.HasPrefix(name, "fork-") || strings.HasPrefix(name, "turn-") {
		return Snapshot{}, fmt.Errorf("invalid snapshot name %q: use lowercase letters, digits, dots, dashes and underscores (rm, base-*, fork-* and turn-* are reserved)", name)
	}
	return m.takeSnapshot(ctx, a, name, consistent)
}

func (m *Manager) takeSnapshot(ctx context.Context, a state.Agent, name string, consistent bool) (Snapshot, error) {
	// Checked first: a machine that can't be snapshotted isn't paused for it.
	// A pool agent's can't, whatever this machine's runtime takes, and its
	// worktree isn't here to record.
	if _, onPool := PoolOf(a); onPool || !m.hasSnapshots() {
		return Snapshot{}, agentrt.Unsupported("snapshots")
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return Snapshot{}, err
	}
	ref := snapshotRef(a.Name, name)
	if _, err := repo.ResolveRef(ref); err == nil {
		return Snapshot{}, fmt.Errorf("%s already has a snapshot named %q", a.Ref(), name)
	}
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	if err != nil {
		return Snapshot{}, err
	}
	running := inst.Status == "Running"

	message := "agentbox snapshot " + a.Ref() + "@" + name
	commit, err := gitrepo.SnapshotWorktree(a.Worktree, ref, message)
	if err != nil && running && strings.Contains(err.Error(), "ermission denied") {
		m.handBackFiles(ctx, a)
		commit, err = gitrepo.SnapshotWorktree(a.Worktree, ref, message)
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("snapshotting the worktree: %w", err)
	}
	if consistent && running {
		// Freeze the machine, then record the worktree again, so both halves match exactly.
		if err := m.Runtime.Pause(ctx, a.Instance); err != nil {
			_ = repo.DeleteRef(ref)
			return Snapshot{}, err
		}
		defer func() { _ = m.Runtime.Resume(context.WithoutCancel(ctx), a.Instance) }()
		if commit, err = gitrepo.SnapshotWorktree(a.Worktree, ref, message); err != nil {
			_ = repo.DeleteRef(ref)
			return Snapshot{}, fmt.Errorf("snapshotting the worktree: %w", err)
		}
	}
	if err := m.snapshots().CreateSnapshot(ctx, a.Instance, name); err != nil {
		_ = repo.DeleteRef(ref)
		return Snapshot{}, err
	}
	head, _ := repo.ResolveCommit(commit + "^")
	return Snapshot{Name: name, CreatedAt: time.Now(), Head: head}, nil
}

// Snapshots lists the agent's snapshots, oldest first: none when its machine
// can't take any.
func (m *Manager) Snapshots(ctx context.Context, a state.Agent) ([]Snapshot, error) {
	if !m.hasSnapshots() {
		return nil, nil
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return nil, err
	}
	machine, err := m.snapshots().Snapshots(ctx, a.Instance)
	if err != nil {
		return nil, err
	}
	var snapshots []Snapshot
	for _, s := range machine {
		commit, err := repo.ResolveRef(snapshotRef(a.Name, s.Name))
		if err != nil {
			continue // not a complete AgentBox snapshot, like a temporary one from base save
		}
		head, _ := repo.ResolveCommit(commit + "^")
		snapshots = append(snapshots, Snapshot{Name: s.Name, CreatedAt: s.CreatedAt, Head: head})
	}
	return snapshots, nil
}

// Restore puts the agent back to a snapshot: machine, branch and files. The
// state it had before is kept on refs/agentbox/pre-restore/<agent>/<time>, so
// commits made after the snapshot aren't lost.
func (m *Manager) Restore(ctx context.Context, a state.Agent, name string) error {
	if _, onPool := PoolOf(a); onPool || !m.hasSnapshots() {
		return agentrt.Unsupported("snapshots")
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	commit, err := repo.ResolveRef(snapshotRef(a.Name, name))
	if err != nil {
		return fmt.Errorf("%s has no snapshot %q", a.Ref(), name)
	}
	m.Finished(ctx, a)
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	if err != nil {
		return err
	}
	if inst.Status == "Frozen" {
		if err := m.Runtime.Resume(ctx, a.Instance); err != nil {
			return err
		}
		inst.Status = "Running"
	}
	if inst.Status == "Running" {
		m.handBackFiles(ctx, a)
	}

	backup := "refs/agentbox/pre-restore/" + a.Name + "/" + time.Now().UTC().Format("20060102-150405")
	if _, err := gitrepo.SnapshotWorktree(a.Worktree, backup, "before restoring "+name); err != nil {
		return fmt.Errorf("saving the current worktree: %w", err)
	}
	m.logf("Restoring the machine to %s (the current worktree is saved on %s)", name, backup)
	if err := m.snapshots().RestoreSnapshot(ctx, a.Instance, name); err != nil {
		return err
	}
	m.logf("Restoring the worktree and branch")
	if err := gitrepo.RestoreWorktree(a.Worktree, commit); err != nil {
		return err
	}
	if inst, err = m.Runtime.Instance(ctx, a.Instance); err != nil {
		return err
	}
	if inst.Status != "Running" {
		// A snapshot taken by an earlier release brings back the limits it
		// set on the machine.
		if err := m.dropOldLimits(ctx, a.Instance); err != nil {
			return err
		}
		if err := m.settleGPU(ctx, a.Instance); err != nil {
			return err
		}
		release := m.holdNodeModules(a)
		m.nodeModulesSources(ctx, a)
		m.buildOutputSources(ctx, a)
		ClearStaleCgroups(a.Instance)
		err := m.Runtime.Start(ctx, a.Instance)
		release()
		if err != nil {
			return err
		}
	}
	if _, err := m.Runtime.WaitReady(ctx, a.Instance, readyTimeout); err != nil {
		return err
	}
	// A snapshot taken before /t was capped brings back its uncapped fstab.
	m.CapTmp(ctx, a)
	// The snapshot holds the secrets file as it was when the snapshot was
	// taken; the agent's secrets are whatever they are now.
	if err := m.WriteSecrets(ctx, a); err != nil {
		return err
	}
	// Its skills too.
	if err := m.WriteSkills(ctx, a); err != nil {
		m.logf("installing the skills of %s: %v", a.Ref(), err)
	}
	return m.ensureSession(ctx, a)
}

func (m *Manager) DeleteSnapshot(ctx context.Context, a state.Agent, name string) error {
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	ref := snapshotRef(a.Name, name)
	if _, err := repo.ResolveRef(ref); err != nil {
		return fmt.Errorf("%s has no snapshot %q", a.Ref(), name)
	}
	if err := m.snapshots().DeleteSnapshot(ctx, a.Instance, name); err != nil && !strings.Contains(err.Error(), "not found") {
		return err
	}
	return repo.DeleteRef(ref)
}

type ForkOptions struct {
	Name     string // default: the next free agent-NN
	Title    string // default: the source's title, marked as a fork
	Snapshot string // default: a snapshot taken now and deleted afterwards
	// Checkpoint, instead of a snapshot, starts the fork's branch and files
	// where one of the source's checkpoints has them, on a copy of its machine
	// as it is now.
	Checkpoint string
}

// Fork creates a new agent from a snapshot of another one: a copy of its
// machine, and a new branch starting where the snapshot's branch was, with the
// snapshot's uncommitted and untracked files still uncommitted.
func (m *Manager) Fork(ctx context.Context, src state.Agent, opts ForkOptions) (state.Agent, error) {
	if err := validateName(opts.Name); err != nil {
		return state.Agent{}, err
	}
	title, err := CleanTitle(opts.Title)
	if err != nil {
		return state.Agent{}, err
	}
	if title == "" && src.Title != "" {
		title, _ = CleanTitle(src.Title + " (fork)")
	}
	p, repo, err := m.project(ctx, src.Project)
	if err != nil {
		return state.Agent{}, err
	}
	// The fork keeps the original's accounts.
	logins, err := m.CheckLogin(src.AI, p, Logins{Claude: src.ClaudeAccount, Codex: src.CodexAccount, OpenCode: src.OpenCodeAccounts, Cursor: src.CursorAccount, Gemini: src.GeminiAccount, Copilot: src.CopilotAccount})
	if err != nil {
		return state.Agent{}, err
	}
	if opts.Snapshot != "" && opts.Checkpoint != "" {
		return state.Agent{}, errors.New("fork from a snapshot or from a checkpoint, not both")
	}
	var cp state.Checkpoint
	if opts.Checkpoint != "" {
		if cp, err = m.Store.Checkpoint(ctx, src.Project, src.Name, CheckpointID(opts.Checkpoint)); err != nil {
			return state.Agent{}, err
		}
		if _, err := repo.ResolveRef(cp.Ref); err != nil {
			return state.Agent{}, fmt.Errorf("%s's checkpoint %s is gone from the repository", src.Ref(), cp.ID)
		}
	}
	if poolName, onPool := PoolOf(src); onPool {
		return m.forkOnPool(ctx, src, poolName, opts, p, repo, title, logins, cp)
	}
	if err := p.CheckPlace(state.PlaceLocal, ""); err != nil {
		return state.Agent{}, err
	}
	name := opts.Snapshot
	if name == "" {
		name = "fork-" + time.Now().UTC().Format("20060102-150405")
		m.logf("Snapshotting %s", src.Ref())
		if _, err := m.takeSnapshot(ctx, src, name, false); err != nil {
			return state.Agent{}, err
		}
		defer func() { _ = m.DeleteSnapshot(context.WithoutCancel(ctx), src, name) }()
	}
	tree, err := repo.ResolveRef(snapshotRef(src.Name, name))
	if err != nil {
		return state.Agent{}, fmt.Errorf("%s has no snapshot %q", src.Ref(), name)
	}
	head, err := repo.ResolveCommit(tree + "^")
	if err != nil {
		return state.Agent{}, err
	}
	baseRef := src.Ref() + "@" + name
	switch {
	case cp.ID != "":
		tree, head, baseRef = cp.Commit, cp.Head, src.Ref()+"@"+cp.ID
	case opts.Snapshot == "":
		baseRef = src.Ref()
	}
	return m.build(ctx, plan{
		project:    p,
		repo:       repo,
		name:       opts.Name,
		title:      title,
		ai:         src.AI,
		autonomous: src.Autonomous,
		logins:     logins,
		iface:      src.Interface,
		source:     src.Instance + "/" + name,
		baseRef:    baseRef,
		baseCommit: head,
		tree:       tree,
		copyEnv:    src.Untrusted == nil && !src.NoFiles,
		connectors: src.Connectors, // a copy is given what its source was
		untrusted:  src.Untrusted,
	})
}

// forkOnPool is Fork for a source on a pool, whose machine is a runner's pod:
// no copy of it can be made, so the fork is a new machine on the same pool,
// its branch where the checkpoint's was (or the source's now, with none
// asked for) and its files the checkpoint's, which its runner puts back as
// it clones (poolForkWIP).
func (m *Manager) forkOnPool(ctx context.Context, src state.Agent, poolName string, opts ForkOptions, p state.Project, repo gitrepo.Repo, title string, logins Logins, cp state.Checkpoint) (state.Agent, error) {
	if opts.Snapshot != "" {
		return state.Agent{}, fmt.Errorf("%s is on a pool, which has no snapshots: fork it from a checkpoint", src.Ref())
	}
	if err := m.poolAllows(p, poolName); err != nil {
		return state.Agent{}, err
	}
	tree, head, baseRef := cp.Commit, cp.Head, src.Ref()+"@"+cp.ID
	if cp.ID == "" {
		// Its files as they are now, taken the way a checkpoint is.
		name := "fork-" + time.Now().UTC().Format("20060102-150405")
		ref := snapshotRef(src.Name, name)
		m.logf("Snapshotting %s", src.Ref())
		var err error
		if tree, head, err = m.snapshotOnPool(ctx, src, ref, "agentbox snapshot "+src.Ref()+"@"+name); err != nil {
			return state.Agent{}, err
		}
		defer func() { _ = repo.DeleteRef(ref) }()
		baseRef = src.Ref()
	}
	return m.build(ctx, plan{
		pool:          poolName,
		project:       p,
		repo:          repo,
		name:          opts.Name,
		title:         title,
		ai:            src.AI,
		autonomous:    src.Autonomous,
		logins:        logins,
		githubAccount: src.GitHubAccount, // its runner clones and pushes as the source's did
		iface:         src.Interface,
		baseRef:       baseRef,
		baseCommit:    head,
		tree:          tree,
		copyEnv:       !src.NoFiles,
		connectors:    src.Connectors,
	})
}

func deleteAgentRefs(repo gitrepo.Repo, agent string) {
	for _, prefix := range []string{"refs/agentbox/snapshots/" + agent + "/", "refs/agentbox/pre-restore/" + agent + "/"} {
		refs, _ := repo.Refs(prefix)
		for _, ref := range refs {
			_ = repo.DeleteRef(ref)
		}
	}
}
