package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"agentbox/internal/gitrepo"
	"agentbox/internal/image"
	"agentbox/internal/incus"
	"agentbox/internal/state"
	"agentbox/internal/trace"
)

// Making an agent's machine, and what decides its order.
//
// Incus adds a proxy device to a running machine in a second, whatever the
// device: it looks at once whether the process it started for it says so, and
// sleeps a second before it looks again (incus.Client.Edit). Its changes to
// one machine go one after another. While one is made, though, commands run in
// the machine and files are written to it. Putting the proxies in before the
// machine starts would be worse: the start would take that second for each,
// and until it ends Incus runs nothing in the machine.
//
// So what is no proxy (the mounts, the GPU, the configuration) goes in before
// the start, in one call; the proxies the first turn needs go in as soon as
// the machine is up, beside everything else there is to do; and the ones it
// doesn't need, with the browser and the machine's snapshot, are added once
// the agent has begun (finishLater).

// machinePlan is what a machine is made from and for, beside its agent.
type machinePlan struct {
	repo     gitrepo.Repo
	source   string // the instance snapshot to copy
	envFiles []string
	task     string
	home     string // see makeMachine
	// tree, when set, settles what is in the worktree. It runs once the
	// machine is up, before anything reads the worktree's files.
	tree func(context.Context) error
}

// stepError is a step of makeMachine that failed, as build names them.
type stepError struct {
	step string
	err  error
}

func (e *stepError) Error() string { return e.step + ": " + e.err.Error() }
func (e *stepError) Unwrap() error { return e.err }

// makeMachine makes a's machine from the instance snapshot source, for a's
// worktree, which exists already: the Incus instance, its mounts,
// the in-agent API, its configuration and the tmux session. home, when set,
// is a directory whose contents are copied into the agent user's home before
// the AI tool first starts (Recreate's, for what the old machine's chat
// sessions were). What undoes the instance is appended to undo; on failure it
// returns the step that failed, as build names them.
func (m *Manager) makeMachine(ctx context.Context, a state.Agent, repo gitrepo.Repo, source string, envFiles []string, task, home string, undo *[]func()) (string, error) {
	return m.makeMachineFrom(ctx, a, machinePlan{repo: repo, source: source, envFiles: envFiles, task: task, home: home}, undo)
}

// makeMachineFrom is makeMachine from a machinePlan. Once it returns, nothing
// it started is still running, whether or not it failed: what undoes it races
// nothing.
func (m *Manager) makeMachineFrom(ctx context.Context, a state.Agent, pl machinePlan, undo *[]func()) (step string, err error) {
	steps := trace.NewSteps(ctx, a.Ref())
	defer func() { steps.End(err) }()

	// Again for a worktree that was there already (FinishCreate, Recreate).
	if err := hideLoaded(a); err != nil {
		return "worktree", err
	}
	// What the project knows about the task takes a second or more to search
	// for in a big memory, and needs no machine.
	reading, stopReading := context.WithCancel(ctx)
	var knowledge string
	read := make(chan struct{})
	go func() {
		defer close(read)
		_ = trace.Step(reading, "project memory", a.Ref(), func(ctx context.Context) error {
			knowledge = m.briefKnowledge(ctx, a, pl.task)
			return nil
		})
	}()
	defer func() { stopReading(); <-read }()

	if step, err := m.startMachine(ctx, a, pl, steps, undo); err != nil {
		return step, err
	}
	steps.Next("waiting for its boot")
	inst, err := m.Runtime.WaitReady(ctx, a.Instance, readyTimeout)
	if err != nil {
		return "waiting for the machine", err
	}
	steps.End(nil)

	// Side by side. The first that fails stops the others, and all have ended
	// before this goes on.
	g, together := errgroup.WithContext(ctx)
	part := func(step, name string, fn func(context.Context) error) {
		g.Go(func() error {
			if err := trace.Step(together, name, a.Ref(), fn); err != nil {
				return &stepError{step, err}
			}
			return nil
		})
	}
	part("worktree mount", "worktree mount", func(ctx context.Context) error { return m.checkMounts(ctx, a, pl.repo) })
	if m.AgentSocket != nil && m.Binary != "" {
		part("in-agent API", "agentbox command", func(ctx context.Context) error { return m.pushBinary(ctx, a.Instance) })
	}
	part("tmp", "/t's cap", func(ctx context.Context) error {
		m.CapTmp(ctx, a) // the base image mounts it uncapped
		return nil
	})
	part("package caches", "package caches", func(ctx context.Context) error {
		if err := m.applyPackageCache(ctx, a); err != nil {
			m.logf("%s isn't using the shared package caches: %v", a.Ref(), err)
		}
		return nil
	})
	// The devices added to the running machine, which Incus takes one after
	// another anyway: the in-agent API's first, since every agent waits for it.
	mounts := make(chan map[string][2]string, 1)
	g.Go(func() error {
		if err := trace.Step(together, "in-agent API", a.Ref(), func(ctx context.Context) error {
			return m.plugAgentAPI(uninterrupted(ctx), a)
		}); err != nil {
			return &stepError{"in-agent API", err}
		}
		if values, err := m.secretValues(together, a); err == nil && together.Err() == nil {
			_ = trace.Step(together, "secret proxy", a.Ref(), func(ctx context.Context) error {
				m.wireSecretProxy(ctx, a, values)
				return nil
			})
		}
		// Last, as only these depend on what is in the worktree.
		select {
		case <-together.Done(): // whatever failed has said so
		case want := <-mounts:
			if len(want) > 0 {
				_ = trace.Step(together, "node_modules and build outputs", a.Ref(), func(ctx context.Context) error {
					m.addMounts(uninterrupted(ctx), a, want)
					return nil
				})
			}
		}
		return nil
	})
	g.Go(func() error {
		steps := trace.NewSteps(together, a.Ref())
		failed := func(step string, err error) error {
			steps.End(err)
			return &stepError{step, err}
		}
		defer steps.End(nil)
		if pl.tree != nil {
			if err := pl.tree(steps.Next("base branch")); err != nil {
				var at *stepError
				if errors.As(err, &at) {
					return failed(at.step, at.err)
				}
				return failed("worktree", err)
			}
		}
		// Before the brief, which names them, and the session, so the AI tool
		// finds node_modules already there when its lockfile was installed
		// before.
		ctx := steps.Next("finding what is installed already")
		want := m.planNodeModules(ctx, a)
		maps.Copy(want, m.planBuildOutputs(ctx, a))
		mounts <- want
		if pl.home != "" {
			m.logf("Copying what the old machine's chats need into the new one")
			if err := m.pushHome(steps.Next("home"), a, pl.home); err != nil {
				return failed("home", err)
			}
		}
		m.logf("Configuring git, AI tool logins and the agent brief")
		if err := m.configureKnowing(steps.Next("git, logins and brief"), a, inst.IPv4(), m.filesThere(a, pl.envFiles), func() string {
			<-read
			return knowledge
		}); err != nil {
			return failed("configure", err)
		}
		return nil
	})
	if err := g.Wait(); err != nil {
		var at *stepError
		if errors.As(err, &at) {
			return at.step, at.err
		}
		return "configure", err
	}
	if err := ctx.Err(); err != nil {
		return "configure", err
	}
	ctx = steps.Next("session")
	m.logf("Starting the tmux session")
	if err := m.ensureSession(ctx, a); err != nil {
		return "session", err
	}
	return "", nil
}

// uninterrupted is ctx without its cancellation. A change to an instance runs
// to its end even after Ctrl-C or another step's failure, so that deleting
// the instance never races it.
func uninterrupted(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

// startMachine copies pl's source, gives the copy its devices and
// configuration, and starts it.
func (m *Manager) startMachine(ctx context.Context, a state.Agent, pl machinePlan, steps *trace.Steps, undo *[]func()) (string, error) {
	m.logf("Creating instance %s from %s", a.Instance, pl.source)
	under := uninterrupted(steps.Next("copying the base"))
	// The base image can't be swapped for a new one while it is copied, and
	// a copy started during a swap waits for the new one.
	release := func() {}
	switch base := ProjectBaseInstance(a.Project); pl.source {
	case image.SnapshotRef():
		release = image.UseBase()
	case base + "/" + projectBaseSnapshot:
		// A base an earlier release saved can still mount the agent it was
		// saved from, which Incus refuses to copy once that agent is gone.
		if err := m.cleanBase(under, base); err != nil {
			return "copying the base", err
		}
		release = useProjectBase()
	}
	err := ctx.Err()
	if err == nil {
		err = m.snapshots().Copy(under, pl.source, a.Instance)
	}
	release()
	if err != nil {
		return "copying the base", err
	}
	*undo = append(*undo, func() { _ = m.Runtime.Delete(context.WithoutCancel(ctx), a.Instance) })

	under = uninterrupted(steps.Next("devices"))
	copied, err := m.devices().Details(under, a.Instance)
	if err != nil {
		return "copying the base", err
	}
	edits, err := m.firstEdits(under, a, pl.repo, copied)
	if err != nil {
		return "devices", err
	}
	if err := ctx.Err(); err != nil {
		return "devices", err
	}
	if err := m.devices().Edit(under, a.Instance, edits...); err != nil {
		return "devices", err
	}
	if err := m.admit(steps.Next("waiting for its turn to boot"), a); err != nil {
		return "devices", err
	}
	under = uninterrupted(steps.Next("starting the machine"))
	if err := ctx.Err(); err != nil {
		return "starting the machine", err
	}
	ClearStaleCgroups(a.Instance)
	if err := m.Runtime.Start(under, a.Instance); err != nil {
		return "starting the machine", err
	}
	return "", nil
}

// firstEdits is everything a's machine, just copied, has changed before it
// starts, from what the copy brought along.
func (m *Manager) firstEdits(ctx context.Context, a state.Agent, repo gitrepo.Repo, copied incus.Details) ([]incus.Edit, error) {
	var edits []incus.Edit
	// A copy of another agent brings that agent's devices along: its worktree,
	// its .git mounts (its own folder under .git/worktrees among them), its
	// sockets, node_modules and target/. This agent gets its own of each below
	// or as it starts.
	for _, device := range agentDevices(copied.Devices) {
		edits = append(edits, incus.RemoveDeviceEdit(device))
	}
	edits = append(edits,
		incus.SetConfigEdit("raw.idmap="+image.IDMap(m.User)),
		// Every `incus exec` into the machine, and so nothing in it, reports
		// to anyone (doNotTrackEnv says why).
		incus.SetConfigEdit(doNotTrackConfig),
		// Same paths as on the host, so the worktree's .git pointer resolves inside the agent.
		incus.AddDeviceEdit("worktree", "disk", "source="+a.Worktree, "path="+a.Worktree),
	)
	// .git read-only, with what git writes mounted again on top (gitguard.go).
	gitDevices, err := gitDirDevices(repo, a.Worktree, a.Untrusted != nil)
	if err != nil {
		return nil, err
	}
	for _, d := range gitDevices {
		edits = append(edits, incus.AddDeviceEdit(d.name, "disk", d.options...))
	}
	// The shared package caches, so the AI tool's first install finds them. A
	// directory that isn't there would keep the machine from starting: it is
	// left to applyPackageCache, which only logs.
	// Never an untrusted agent's: what a stranger's install left there, every
	// other agent would run.
	if m.PackageCacheDir != nil && a.Untrusted == nil {
		if source := m.PackageCacheDir(ctx); source != "" {
			device, has := copied.Devices[packageCacheDevice]
			if _, err := os.Stat(source); err == nil && device["source"] != source {
				if has {
					edits = append(edits, incus.RemoveDeviceEdit(packageCacheDevice))
				}
				edits = append(edits, packageCacheEdit(source))
			}
		}
	}
	// A copy of a machine made by an earlier release, or of a base saved from
	// one, carries the limits that release set on it.
	steps := oldLimitSteps(a.Instance, copied.Config, copied.Devices)
	// The VM's GPU, when "GPU for agents" is on (gpu.go); a copy of another
	// agent may carry it when it's off.
	gpu, err := m.wantGPU(ctx)
	if err != nil {
		return nil, err
	}
	more, err := m.editsOf(ctx, append(steps, m.gpuSteps(a.Instance, gpu, copied.Devices)...))
	return append(edits, more...), err
}

// checkMounts checks that git works in the worktree of the machine that just
// booted, and gives the agent the directory .git is mounted in.
func (m *Manager) checkMounts(ctx context.Context, a state.Agent, repo gitrepo.Repo) error {
	// A mount can be hidden by one the agent's OS makes at boot, so check, as the
	// agent's user, that git works in the worktree.
	var gitOut bytes.Buffer
	if err := m.Runtime.UserExec(ctx, a.Instance, m.User.Name, "git -C "+shellQuote(a.Worktree)+" rev-parse --git-dir", nil, &gitOut, &gitOut); err != nil {
		return fmt.Errorf("the worktree isn't usable inside the agent: %w: %s", err, strings.TrimSpace(gitOut.String()))
	}
	// Tools that find a monorepo's root through git write next to the main
	// checkout's .git: Turborepo keeps its cache there. Inside the agent that
	// directory only holds the .git mount, and root made it. Give it to the
	// agent's user, so those writes land in the agent's own filesystem; the
	// project's checkout on the host isn't mounted, and stays untouched.
	_, err := m.Runtime.Exec(ctx, a.Instance, "chown", fmt.Sprintf("%d:%d", m.User.UID, m.User.GID), filepath.Dir(repo.GitDir))
	return err
}

// addMounts adds the directories of want (device: source, path) to a's
// machine, in one call. One that can't be mounted is said, and stays where it
// was, in the worktree.
func (m *Manager) addMounts(ctx context.Context, a state.Agent, want map[string][2]string) {
	names := slices.Sorted(maps.Keys(want))
	var edits []incus.Edit
	for _, name := range names {
		edits = append(edits, incus.AddDeviceEdit(name, "disk", "source="+want[name][0], "path="+want[name][1]))
	}
	if len(edits) > 1 && m.devices().Edit(ctx, a.Instance, edits...) == nil {
		return
	}
	// None was added. One at a time, only the ones that can't be are missing.
	for i, name := range names {
		if err := m.devices().Edit(ctx, a.Instance, edits[i]); err != nil {
			m.logf("%s keeps %s in its worktree: %v", a.Ref(), want[name][1], err)
		}
	}
}

// What is left to do once an agent has begun.

// unfinished is an agent's machine that finishLater isn't done with.
type unfinished struct {
	drop     chan struct{} // closed when its agent is going: the rest is pointless
	dropOnce sync.Once
	done     chan struct{}
}

// unfinishedMachines has them by instance. It is this process's rather than
// a Manager's, which the daemon makes one of for each request.
var unfinishedMachines sync.Map // instance name → *unfinished

// finishLater does what a new agent's first turn doesn't wait for: its
// machine's first snapshot, Docker's setup, the browser, the project's nested
// Incus, and what a base check that came late (nil when none did) says. Later
// runs it when it is set, beside the agent's first turn; otherwise it is done
// when this returns. Nothing in it can fail the agent: what fails is logged.
func (m *Manager) finishLater(ctx context.Context, a state.Agent, p state.Project, late *baseCheck) {
	u := &unfinished{drop: make(chan struct{}), done: make(chan struct{})}
	unfinishedMachines.Store(a.Instance, u)
	rest := func(run context.Context, m *Manager) {
		defer close(u.done)
		defer unfinishedMachines.CompareAndDelete(a.Instance, u)
		run, stop := context.WithCancel(trace.Under(run, ctx))
		defer stop()
		go func() {
			select {
			case <-u.drop:
				stop()
			case <-run.Done():
			}
		}()
		var checking sync.WaitGroup
		defer checking.Wait()
		if late != nil {
			checking.Go(func() { m.lateBase(run, a, late) })
		}
		m.setUpRest(run, a, p)
	}
	if m.Later == nil {
		rest(ctx, m)
		return
	}
	m.Later(rest)
}

func (m *Manager) setUpRest(ctx context.Context, a state.Agent, p state.Project) {
	for _, s := range []struct {
		name string
		do   func(context.Context)
	}{
		// First, for as little of the agent's work as can be to be in it.
		{"first snapshot", func(ctx context.Context) {
			m.logf("Taking the %q snapshot", initialSnapshot)
			if err := m.snapshots().CreateSnapshot(uninterrupted(ctx), a.Instance, initialSnapshot); err != nil {
				m.logf("%s has no %q snapshot to go back to: %v", a.Ref(), initialSnapshot, err)
				if _, repo, err := m.project(uninterrupted(ctx), a.Project); err == nil {
					_ = repo.DeleteRef(snapshotRef(a.Name, initialSnapshot))
				}
			}
		}},
		{"image cache", func(ctx context.Context) { m.EnsureImageCache(ctx, a) }},
		{"Docker on demand", func(ctx context.Context) { m.EnsureDockerOnDemand(ctx, a) }},
		{"browser", func(ctx context.Context) { m.EnsureBrowser(ctx, a) }},
		{"nested Incus", func(ctx context.Context) { m.EnsureNesting(ctx, a, p) }},
	} {
		if ctx.Err() != nil {
			return
		}
		_ = trace.StepAfter(ctx, s.name, a.Ref(), func(ctx context.Context) error { s.do(ctx); return nil })
	}
}

// finishTimeout is how long something that changes a new agent's machine as a
// whole waits for finishLater: a browser that hangs mustn't keep an agent from
// being stopped.
const finishTimeout = time.Minute

// Finished waits, up to finishTimeout, until nothing of making the agent's
// machine is left to do.
func (m *Manager) Finished(ctx context.Context, a state.Agent) { waitFinished(ctx, a.Instance, false) }

// dropUnfinished gives up on what is left of making a machine that is about
// to be deleted, and waits for that to have stopped.
func dropUnfinished(ctx context.Context, instance string) { waitFinished(ctx, instance, true) }

func waitFinished(ctx context.Context, instance string, drop bool) {
	v, ok := unfinishedMachines.Load(instance)
	if !ok {
		return
	}
	u := v.(*unfinished)
	if drop {
		u.dropOnce.Do(func() { close(u.drop) })
	}
	select {
	case <-u.done:
	case <-ctx.Done():
	case <-time.After(finishTimeout):
	}
}

// recordFirstTree keeps a's worktree as it is before the agent begins: the
// half of its first snapshot (snapshot.go) that has to be from then. One that
// is kept already, by a create that was cut short, stays.
func (m *Manager) recordFirstTree(a state.Agent, repo gitrepo.Repo) error {
	ref := snapshotRef(a.Name, initialSnapshot)
	if hasRef(repo, ref) {
		return nil
	}
	if _, err := gitrepo.SnapshotWorktree(a.Worktree, ref, "agentbox snapshot "+a.Ref()+"@"+initialSnapshot); err != nil {
		return &stepError{"snapshot", fmt.Errorf("snapshotting the worktree: %w", err)}
	}
	return nil
}
