package pool

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
	"agentbox/internal/runnerapi"
)

// Machine is where a pool agent's machine is: the pool, and the placement it
// holds there now.
type Machine struct {
	Pool      string
	Placement string
}

// Runtime is the agentrt.Runtime of machines that are runner pods in pools,
// reached through their hubs. It has none of Incus' capabilities — no
// devices, snapshots or storage — and a machine can't be paused: a pod is
// there or it isn't. It has ports (Dial, Listen) instead of devices.
//
// A machine is known by the name its agent gives it (Add), and is its
// placement: starting one is a new placement, which the agent's manager asks
// for, and stopping one ends it.
type Runtime struct {
	// PoolsFile is where the pools are saved (File).
	PoolsFile string
	// Exe is the agentbox binary UserArgs runs; os.Executable when empty.
	Exe string
	// Clients makes the client for a pool; NewClient when nil.
	Clients func(Config) *Client
	// Poll is how often WaitReady asks the hub; 2 seconds when zero.
	Poll time.Duration
	// RunnerGone is how long a machine's runner may be gone after it
	// connected before r ends its placement; RunnerGoneAfter when zero.
	RunnerGone time.Duration
	// StatusFor is how long the hub's answer about a running machine's
	// placement stands before Instance asks again (placementOf);
	// StatusForDefault when zero, and never when negative.
	StatusFor time.Duration
	// ListWait is how long a list, or a usage report, waits for a hub to
	// answer; ListWaitDefault when zero.
	ListWait time.Duration
	// OnLost, when set, is told of a machine whose runner went away on its
	// own — said it was stopping (SIGTERM: a spot preemption, an eviction,
	// a drain or scale-down) or idle, or vanished for RunnerGone — once r
	// has ended its placement. It runs on a goroutine of its own, once per
	// placement, and never for a machine stopped through r (Stop, ForceStop).
	OnLost func(name string, lost Lost)

	statusMu sync.Mutex
	statuses map[string]*placementStatus // the last answer about each placement, by ID

	mu       sync.Mutex
	machines map[string]Machine
	sockets  map[string]string      // the placement each kept socket is for, by name and path
	queued   map[string]Queue       // where each machine waiting for a runner is in its pool's queue, by name
	left     map[string]time.Time   // when each placement was first seen without the runner that connected for it, by ID
	settings map[string]int         // how many setups of each machine are under way (SettingUp), by name
	runners  map[string]Runner      // the runner each machine's placement has, by name
	usage    map[string]reported    // each machine's latest usage report, by name
	asking   map[string]*usageAsk   // the reports being asked for, by placement ID
	replaced map[string][]time.Time // when each machine was placed again after it was lost (TryReplace), by name
}

// Lost is a machine's runner gone on its own, as the hub said.
type Lost struct {
	// Placement is the placement it held, which has ended.
	Placement string
	// Why is hubapi.PoolLeftDraining, PoolLeftIdle or PoolLeftVanished.
	Why string
	// Pushed is set when the runner said it pushed its work in progress
	// as it went; a runner that vanished may have pushed it last only
	// periodically.
	Pushed bool
	// Pod and Node are where it ran, when known.
	Pod, Node string
}

// Involuntary reports whether the runner was taken away rather than left on
// its own: its pod told to stop, or gone without a word. An idle runner
// left because nothing used it.
func (l Lost) Involuntary() bool {
	return l.Why == hubapi.PoolLeftDraining || l.Why == hubapi.PoolLeftVanished
}

// Reason says in a few words why the machine went, for its agent's activity.
func (l Lost) Reason() string {
	pod := "its runner pod"
	if l.Pod != "" {
		pod += " " + l.Pod
		if l.Node != "" {
			pod += " on " + l.Node
		}
	}
	switch l.Why {
	case hubapi.PoolLeftDraining:
		s := pod + " was told to stop (spot preemption, eviction, drain or scale-down)"
		if l.Pushed {
			s += " and pushed its work first"
		}
		return s
	case hubapi.PoolLeftIdle:
		return pod + " exited idle"
	}
	return pod + " vanished without a word (its node lost, or the pod killed) and didn't come back"
}

// ResetReplaced forgets name's replacements (TryReplace): somebody started
// it by hand.
func (r *Runtime) ResetReplaced(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.replaced, name)
}

// TryReplace records an attempt to place name again after it was lost, and
// reports whether it may: no more than max in the last within.
func (r *Runtime) TryReplace(name string, now time.Time, max int, within time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	var recent []time.Time
	for _, at := range r.replaced[name] {
		if now.Sub(at) < within {
			recent = append(recent, at)
		}
	}
	if len(recent) >= max {
		r.replaced[name] = recent
		return false
	}
	if r.replaced == nil {
		r.replaced = map[string][]time.Time{}
	}
	r.replaced[name] = append(recent, now)
	return true
}

// reported is a usage report, and when this daemon got it.
type reported struct {
	placement string
	got       time.Time
	usage     runnerapi.Usage
}

var _ agentrt.Reported = (*Runtime)(nil)

// Usage is name's runner's latest report of its pod's use. One got from the
// same placement within maxAge is answered again rather than asked for: the
// usage loop, the agent's page and What's running all read it, and each read
// is a round trip through the hub, while the runner samples only every few
// seconds anyway.
func (r *Runtime) Usage(ctx context.Context, name string, maxAge time.Duration) (runnerapi.Usage, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return runnerapi.Usage{}, err
	}
	r.mu.Lock()
	last, ok := r.usage[name]
	r.mu.Unlock()
	if ok && last.placement == id && time.Since(last.got) < maxAge {
		return last.usage, nil
	}
	if err := c.hubDown(); err != nil {
		return runnerapi.Usage{}, err
	}
	// One at a time for each machine, and none waited for longer than a
	// list waits: a late report is there for the next read.
	r.mu.Lock()
	ask := r.asking[id]
	if ask == nil {
		ask = &usageAsk{done: make(chan struct{})}
		if r.asking == nil {
			r.asking = map[string]*usageAsk{}
		}
		r.asking[id] = ask
		go r.askUsage(context.WithoutCancel(ctx), name, id, c, ask)
	}
	r.mu.Unlock()
	wait := time.NewTimer(r.listWait())
	defer wait.Stop()
	select {
	case <-ask.done:
		return ask.usage, ask.err
	case <-ctx.Done():
		return runnerapi.Usage{}, ctx.Err()
	case <-wait.C:
		c.hubSlow()
		return runnerapi.Usage{}, fmt.Errorf("%s's runner hasn't said what it uses: %w", name, agentrt.ErrUnreachable)
	}
}

// usageAsk is a report being asked for: usage and err are set once done is
// closed.
type usageAsk struct {
	done  chan struct{}
	usage runnerapi.Usage
	err   error
}

// askUsage asks name's runner, for the placement id, for its report, and
// keeps it.
func (r *Runtime) askUsage(ctx context.Context, name, id string, c *Client, ask *usageAsk) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ask.usage, ask.err = c.Usage(ctx, id)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.asking, id)
	if ask.err == nil {
		if r.usage == nil {
			r.usage = map[string]reported{}
		}
		r.usage[name] = reported{placement: id, got: time.Now(), usage: ask.usage}
	}
	close(ask.done)
}

// Push has name's runner push its work in progress now (runnerapi.PathPush),
// and answers what it pushed, or, with nothing new, the HEAD it would have
// pushed it on.
func (r *Runtime) Push(ctx context.Context, name string) (runnerapi.Push, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return runnerapi.Push{}, err
	}
	p, err := c.Push(ctx, id)
	if err != nil {
		r.gone(id, err)
	}
	return p, err
}

// Restore has name's runner put its worktree back to a checkpoint
// (runnerapi.PathRestore).
func (r *Runtime) Restore(ctx context.Context, name string, in runnerapi.Restore) (runnerapi.Push, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return runnerapi.Push{}, err
	}
	p, err := c.Restore(ctx, id, in)
	if err != nil {
		r.gone(id, err)
	}
	return p, err
}

// SettingUp records that name's runner is being set up, until done is called:
// the machine is Starting meanwhile, though its runner is connected, so that
// nothing runs in it (its chat's AI tool, say) before the clone, the agent's
// logins and its session are there. A tool started a moment too soon had no
// credentials, and answered "Authentication required" for as long as it ran.
func (r *Runtime) SettingUp(name string) (done func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.settings == nil {
		r.settings = map[string]int{}
	}
	r.settings[name]++
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.settings[name]--; r.settings[name] <= 0 {
				delete(r.settings, name)
			}
		})
	}
}

// BeingSetUp says whether a setup of name is under way (SettingUp).
func (r *Runtime) BeingSetUp(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.settings[name] > 0
}

// Queue is where a machine waiting for a runner is in its pool's queue: its
// place in line, 1 being next, and whether it has waited long enough that
// the pool is waiting for a machine (hubapi.PoolWaitingAfter), such as a
// node the cluster adds.
type Queue struct {
	Position int
	Waiting  bool
}

// SetQueued records where name is in its pool's queue, as its placement's
// progress says; nil once it isn't queued any more.
func (r *Runtime) SetQueued(name string, q *Queue) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if q == nil {
		delete(r.queued, name)
		return
	}
	if r.queued == nil {
		r.queued = map[string]Queue{}
	}
	r.queued[name] = *q
}

// Queued is where name is in its pool's queue, while it waits there.
func (r *Runtime) Queued(name string) (Queue, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	q, ok := r.queued[name]
	return q, ok
}

// RunnerGoneAfter is how long a placement may stay claimed after its runner
// connected and went away before the daemon ends it, which stops the
// machine. The hub keeps such a placement claimed for its daemon to end: it
// can't tell a runner that will dial again, after the hub restarted or the
// network dropped, from one whose pod was deleted, evicted, reached its
// deadline or exited idle. A runner dials again within seconds; one that
// exited pushed its work in progress first, which starting the agent again
// brings back.
const RunnerGoneAfter = 2 * time.Minute

var (
	_ agentrt.Runtime = (*Runtime)(nil)
	_ agentrt.Ports   = (*Runtime)(nil)
)

// NewClient is a pool's Client with the default HTTP client.
func NewClient(c Config) *Client { return &Client{Pool: c} }

// Runner is the runner pod a machine's placement has, for the apps to show
// where the agent runs.
type Runner struct {
	Placement string
	// Pod is the runner pod's name, and Node the Kubernetes node it runs on
	// ("" until the runner said, or when its chart doesn't tell it).
	Pod, Node string
	asked     bool // its Info was asked for
}

// Runner is the runner pod name's placement has; false while none took it.
func (r *Runtime) Runner(name string) (Runner, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runners[name]
	if !ok || run.Pod == "" || run.Placement != r.machines[name].Placement {
		return Runner{}, false
	}
	return run, true
}

// SetRunnerInfo records what name's runner, for placement, said of itself
// (Setup, Info).
func (r *Runtime) SetRunnerInfo(name, placement string, info runnerapi.Info) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setRunner(name, Runner{Placement: placement, Pod: info.Hostname, Node: info.Node, asked: true})
}

// setRunner records run for name; r.mu is held.
func (r *Runtime) setRunner(name string, run Runner) {
	if r.runners == nil {
		r.runners = map[string]Runner{}
	}
	r.runners[name] = run
}

// noteRunner records the runner p has for name, asking it for its node once
// per placement, the first time it is seen connected: a daemon that started
// after the runner was set up knows only its pod from the hub.
func (r *Runtime) noteRunner(ctx context.Context, name string, c *Client, p hubapi.PoolPlacement) {
	r.mu.Lock()
	run := r.runners[name]
	if p.Runner == "" || hubapi.PoolEnded(p.Status) {
		delete(r.runners, name)
		r.mu.Unlock()
		return
	}
	if run.Placement != p.ID || run.Pod != p.Runner {
		run = Runner{Placement: p.ID, Pod: p.Runner}
	}
	ask := p.Status == hubapi.PoolConnected && !run.asked
	run.asked = run.asked || ask
	r.setRunner(name, run)
	r.mu.Unlock()
	if !ask {
		return
	}
	ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info, err := c.Info(ictx, p.ID)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if cur := r.runners[name]; cur.Placement == p.ID {
		cur.Node = info.Node
		r.setRunner(name, cur)
	}
}

// Add tells r about a machine, replacing what it knew about name.
func (r *Runtime) Add(name string, m Machine) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.machines == nil {
		r.machines = map[string]Machine{}
	}
	r.machines[name] = m
}

// Forget stops r knowing about name.
func (r *Runtime) Forget(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.machines, name)
	delete(r.queued, name)
	delete(r.runners, name)
	delete(r.usage, name)
}

// Has reports whether name is one of r's machines: what agentrt.Placed routes
// by.
func (r *Runtime) Has(name string) bool {
	_, ok := r.Machine(name)
	return ok
}

// Machine is where name is.
func (r *Runtime) Machine(name string) (Machine, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.machines[name]
	return m, ok
}

// Client is the client for pool.
func (r *Runtime) Client(pool string) (*Client, error) {
	cfg, err := Find(r.PoolsFile, pool)
	if err != nil {
		return nil, err
	}
	if r.Clients != nil {
		return r.Clients(cfg), nil
	}
	return NewClient(cfg), nil
}

// placed is name's client and placement, or an error wrapping
// agentrt.ErrNotFound for a machine r doesn't know or that holds no
// placement.
func (r *Runtime) placed(name string) (*Client, string, error) {
	m, ok := r.Machine(name)
	if !ok || m.Placement == "" {
		return nil, "", fmt.Errorf("%s: %w", name, agentrt.ErrNotFound)
	}
	c, err := r.Client(m.Pool)
	if err != nil {
		return nil, "", err
	}
	return c, m.Placement, nil
}

// status is an Incus status for a placement's: Running while its runner is
// connected, Starting until then, Stopped once it ended.
func status(p hubapi.PoolPlacement) string {
	switch {
	case p.Status == hubapi.PoolConnected:
		return "Running"
	case hubapi.PoolEnded(p.Status):
		return "Stopped"
	}
	return "Starting"
}

func (r *Runtime) Instance(ctx context.Context, name string) (incus.Instance, error) {
	m, ok := r.Machine(name)
	if !ok {
		return incus.Instance{}, fmt.Errorf("%s: %w", name, agentrt.ErrNotFound)
	}
	if m.Placement == "" {
		return incus.Instance{Name: name, Status: "Stopped"}, nil
	}
	c, err := r.Client(m.Pool)
	if err != nil {
		return incus.Instance{}, err
	}
	p, err := r.placementOf(ctx, c, m.Placement)
	if errors.Is(err, ErrNoPlacement) {
		// The hub forgot it: as far as anyone can reach it, it's stopped.
		return incus.Instance{Name: name, Status: "Stopped"}, nil
	}
	if err != nil {
		return incus.Instance{}, unreachable(err)
	}
	if r.runnerLeft(ctx, name, c, p) {
		return incus.Instance{Name: name, Status: "Stopped"}, nil
	}
	r.noteRunner(ctx, name, c, p)
	return r.instance(name, p), nil
}

// instance is name's as its placement p says.
func (r *Runtime) instance(name string, p hubapi.PoolPlacement) incus.Instance {
	st := status(p)
	if st == "Running" && r.BeingSetUp(name) {
		st = "Starting"
	}
	return incus.Instance{Name: name, Status: st, LastUsedAt: p.ConnectedAt}
}

// runnerLeft says whether p's runner connected and has been gone for
// RunnerGone since, in which case it ends the placement: without that, the
// machine would be Starting for good, waiting for a runner that never comes
// back, since the hub hands a claimed placement to no other.
//
// A runner that said why it went (draining, idle) won't dial again: its
// placement ends as soon as its tunnel is down. OnLost hears of it. One
// that said it was released is going because its daemon asked it to, which
// ends the placement itself: no machine was lost.
func (r *Runtime) runnerLeft(ctx context.Context, name string, c *Client, p hubapi.PoolPlacement) bool {
	left := p.Status == hubapi.PoolClaimed && !p.ConnectedAt.IsZero()
	said := p.Left == hubapi.PoolLeftDraining || p.Left == hubapi.PoolLeftIdle || p.Left == hubapi.PoolLeftReleased
	now := time.Now()
	back := c.hubBack()
	r.mu.Lock()
	since, seen := r.left[p.ID]
	if seen && since.Before(back) {
		// The hub couldn't be reached meanwhile: how long its runner has
		// been gone counts from when it could, since the runner may have
		// lost the hub with us, and be about to dial again.
		seen = false
	}
	switch {
	case !left:
		delete(r.left, p.ID)
	case !seen:
		if r.left == nil {
			r.left = map[string]time.Time{}
		}
		r.left[p.ID] = now
	}
	r.mu.Unlock()
	after := r.RunnerGone
	if after <= 0 {
		after = RunnerGoneAfter
	}
	if !left || (!said && (!seen || now.Sub(since) < after)) {
		return false
	}
	r.mu.Lock()
	run := r.runners[name]
	r.mu.Unlock()
	ended, err := r.endHeld(ctx, name, c, p.ID)
	if err != nil {
		return false
	}
	r.mu.Lock()
	delete(r.left, p.ID)
	r.mu.Unlock()
	if ended && r.OnLost != nil && p.Left != hubapi.PoolLeftReleased {
		why := p.Left
		if !said {
			why = hubapi.PoolLeftVanished
		}
		lost := Lost{Placement: p.ID, Why: why, Pushed: p.LeftPushed, Pod: p.Runner}
		if run.Placement == p.ID {
			lost.Node = run.Node
		}
		go r.OnLost(name, lost)
	}
	return true
}

// Going reports whether name's runner is going or gone: its placement isn't
// connected, or its runner said it is leaving. It asks the hub, not what r
// last heard: it is for an agent's AI tool that just exited, which is about
// to be lost with its machine, or crashed. False when the hub can't say.
func (r *Runtime) Going(ctx context.Context, name string) bool {
	c, id, err := r.placed(name)
	if err != nil {
		return false
	}
	p, err := r.askPlacement(ctx, c, id)
	if err != nil {
		return false
	}
	return p.Status != hubapi.PoolConnected || p.Left != ""
}

// Instances is every machine of r's. A pool or hub that can't be reached
// fails none of them: its machines are listed as last known, marked
// Unreachable (look).
func (r *Runtime) Instances(ctx context.Context) ([]incus.Instance, error) {
	r.mu.Lock()
	names := slices.Sorted(maps.Keys(r.machines))
	r.mu.Unlock()
	// One hub request each, a WAN round trip away: asked all at once, the
	// list costs one round trip rather than one per machine (the preview
	// proxy and every agent list wait on it).
	insts := make([]incus.Instance, len(names))
	known := make([]bool, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for i, name := range names {
		wg.Go(func() { insts[i], known[i] = r.look(ctx, name, sem) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []incus.Instance
	for i := range names {
		if known[i] {
			out = append(out, insts[i])
		}
	}
	return out, nil
}

// ListWaitDefault is how long Instances waits for the hubs, all of them
// together: a list has other machines in it, which somebody waits for too.
const ListWaitDefault = 1500 * time.Millisecond

func (r *Runtime) listWait() time.Duration {
	if r.ListWait > 0 {
		return r.ListWait
	}
	return ListWaitDefault
}

// look is Instance for a list, which no pool may fail or hold up: a machine
// whose hub can't be reached, or hasn't answered within ListWait, is as r
// last knew it, marked Unreachable. ok is false for a machine r no longer
// has.
func (r *Runtime) look(ctx context.Context, name string, sem chan struct{}) (inst incus.Instance, ok bool) {
	m, ok := r.Machine(name)
	if !ok {
		return incus.Instance{}, false
	}
	if m.Placement == "" {
		return incus.Instance{Name: name, Status: "Stopped"}, true
	}
	c, err := r.Client(m.Pool)
	if err != nil || c.hubDown() != nil {
		return r.lastKnown(name, m.Placement), true
	}
	type answer struct {
		inst incus.Instance
		err  error
	}
	got := make(chan answer, 1)
	asked := time.Now()
	// The answer is worth having when it comes late too: it is kept for the
	// next list.
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	go func() {
		defer cancel()
		sem <- struct{}{}
		defer func() { <-sem }()
		inst, err := r.Instance(actx, name)
		got <- answer{inst, err}
	}()
	wait := time.NewTimer(r.listWait())
	defer wait.Stop()
	select {
	case a := <-got:
		switch {
		case a.err == nil:
			return a.inst, true
		case errors.Is(a.err, agentrt.ErrNotFound):
			return incus.Instance{}, false
		}
	case <-ctx.Done():
	case <-wait.C:
		if inst, ok := r.heardSince(name, m.Placement, asked); ok {
			return inst, true
		}
		c.hubSlow()
	}
	return r.lastKnown(name, m.Placement), true
}

// heardSince is name, holding placement, when its hub has said how it is since
// asked: what the look at it still waits for is its runner (noteRunner).
func (r *Runtime) heardSince(name, placement string, asked time.Time) (incus.Instance, bool) {
	r.statusMu.Lock()
	st := r.statuses[placement]
	ok := st != nil && !st.failed && !st.at.Before(asked)
	r.statusMu.Unlock()
	if !ok {
		return incus.Instance{}, false
	}
	return r.instance(name, st.p), true
}

// lastKnown is name, holding placement, as its hub last said, marked
// Unreachable; "Unknown" when the hub hasn't said since this daemon started.
func (r *Runtime) lastKnown(name, placement string) incus.Instance {
	r.statusMu.Lock()
	st := r.statuses[placement]
	r.statusMu.Unlock()
	inst := incus.Instance{Name: name, Status: "Unknown"}
	if st != nil {
		inst = r.instance(name, st.p)
	}
	inst.Unreachable = true
	return inst
}

func (r *Runtime) Statuses(ctx context.Context) (map[string]string, error) {
	insts, err := r.Instances(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(insts))
	for _, inst := range insts {
		out[inst.Name] = inst.Status
	}
	return out, nil
}

// WaitReady waits until name's runner is connected.
func (r *Runtime) WaitReady(ctx context.Context, name string, timeout time.Duration) (incus.Instance, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return incus.Instance{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	every := r.Poll
	if every <= 0 {
		every = 2 * time.Second
	}
	p, err := c.WaitConnected(ctx, id, every, nil)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return incus.Instance{}, fmt.Errorf("%s's runner didn't connect within %s (it is %s)", name, timeout, p.Status)
		}
		return incus.Instance{}, err
	}
	return incus.Instance{Name: name, Status: status(p), LastUsedAt: p.ConnectedAt}, nil
}

// Start succeeds for a machine whose runner is connected. A pool machine that
// isn't is started by asking for a new placement, which is the agent
// manager's to do (it pushes the branch first, and sets the runner up).
func (r *Runtime) Start(ctx context.Context, name string) error {
	inst, err := r.Instance(ctx, name)
	if err != nil {
		return err
	}
	if inst.Status == "Running" {
		return nil
	}
	return fmt.Errorf("%s is %s: a pool's machine starts with a new placement: %w", name, strings.ToLower(inst.Status), agentrt.Unsupported("starting in place"))
}

// Stop has the runner push its work in progress and exit, and ends the
// placement.
func (r *Runtime) Stop(ctx context.Context, name string) error {
	return r.StopWithin(ctx, name, 2*time.Minute)
}

func (r *Runtime) StopWithin(ctx context.Context, name string, timeout time.Duration) error {
	c, id, err := r.placed(name)
	if errors.Is(err, agentrt.ErrNotFound) {
		return nil // nothing held, nothing to stop
	}
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, relErr := c.Release(rctx, id)
	if relErr != nil && !errors.Is(relErr, ErrNotConnected) && !errors.Is(relErr, ErrNoPlacement) {
		// The placement ends anyway: a runner that can't push now won't
		// later, and holding a pod for it helps nobody. Its last periodic
		// push stands.
		relErr = fmt.Errorf("%s's runner couldn't push its work in progress before stopping: %w", name, relErr)
	} else {
		relErr = nil
	}
	if err := r.end(ctx, name, c, id); err != nil {
		return err
	}
	return relErr
}

// ForceStop ends the placement without waiting for the runner to push.
func (r *Runtime) ForceStop(ctx context.Context, name string) error {
	c, id, err := r.placed(name)
	if errors.Is(err, agentrt.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return r.end(ctx, name, c, id)
}

// end ends the placement id of name, which then holds none.
func (r *Runtime) end(ctx context.Context, name string, c *Client, id string) error {
	_, err := r.endHeld(ctx, name, c, id)
	return err
}

// endHeld is end, reporting whether name still held id until now: false when
// something else (a stop, another end) took it off name first.
func (r *Runtime) endHeld(ctx context.Context, name string, c *Client, id string) (bool, error) {
	defer r.forgetStatus(id)
	if _, err := c.End(ctx, id); err != nil && !errors.Is(err, ErrNoPlacement) {
		return false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.machines[name]
	if !ok || m.Placement != id {
		return false, nil
	}
	m.Placement = ""
	r.machines[name] = m
	return true, nil
}

func (r *Runtime) Pause(context.Context, string) error  { return agentrt.Unsupported("pausing") }
func (r *Runtime) Resume(context.Context, string) error { return agentrt.Unsupported("pausing") }

// Rename moves what r knows about name to to: the placement stays.
func (r *Runtime) Rename(_ context.Context, name, to string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.machines[name]
	if !ok {
		return fmt.Errorf("%s: %w", name, agentrt.ErrNotFound)
	}
	delete(r.machines, name)
	r.machines[to] = m
	return nil
}

// Delete ends name's placement and forgets it. A runner still connected
// pushes its work in progress first, as for a stop: ended without that, it
// pushed as it exited, after `agentbox destroy --delete-branch` had deleted
// that ref, which then stayed on the remote.
func (r *Runtime) Delete(ctx context.Context, name string) error {
	if err := r.StopWithin(ctx, name, 30*time.Second); err != nil {
		if err := r.ForceStop(ctx, name); err != nil {
			return err
		}
	}
	r.Forget(name)
	return nil
}

// ExitError is a command that failed in a runner: its exit code, and what it
// wrote to stderr.
type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	if e.Stderr != "" {
		return e.Stderr
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

func (e *ExitError) ExitCode() int { return e.Code }

func (e *ExitError) Unwrap() error { return &incus.ExitError{Code: e.Code} }

func (r *Runtime) Exec(ctx context.Context, name string, command ...string) (string, error) {
	return r.ExecInput(ctx, nil, name, command...)
}

func (r *Runtime) ExecInput(ctx context.Context, stdin io.Reader, name string, command ...string) (string, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return "", err
	}
	var stdout, stderr bytes.Buffer
	code, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: command}, stdin, &stdout, &stderr, nil)
	r.gone(id, err)
	if err != nil {
		return stdout.String(), fmt.Errorf("%s in %s: %w", strings.Join(command, " "), name, err)
	}
	if code != 0 {
		return stdout.String(), &ExitError{Code: code, Stderr: strings.TrimSpace(stderr.String())}
	}
	return stdout.String(), nil
}

func (r *Runtime) UserExec(ctx context.Context, name, user, command string, stdin io.Reader, stdout, stderr io.Writer) error {
	c, id, err := r.placed(name)
	if err != nil {
		return err
	}
	code, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: []string{command}, User: user}, stdin, stdout, stderr, nil)
	if err != nil {
		return err
	}
	if code != 0 {
		return &ExitError{Code: code}
	}
	return nil
}

// UserStart runs command as UserExec does, returning while it runs.
func (r *Runtime) UserStart(name, user, command string, stderr io.Writer) (*agentrt.Proc, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	p := &running{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		code, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: []string{command}, User: user}, inR, outW, stderr, nil)
		if err == nil && code != 0 {
			err = &ExitError{Code: code}
		}
		p.err = err
		_ = outW.CloseWithError(io.EOF)
		_ = inR.Close()
	}()
	return &agentrt.Proc{Stdin: inW, Stdout: outR, Running: p}, nil
}

// ErrNotDetachable is UserStartDetached on a runner older than detached
// commands: its chat runs the old way, dying with the daemon's stream.
var ErrNotDetachable = errors.New("the runner is older than detached commands")

// UserStartDetached runs command as UserStart does, detached
// (runnerapi.ExecRequest.Detach): a pool agent's chat, which outlives the
// daemon's connection to it.
func (r *Runtime) UserStartDetached(name, user, command string, stderr io.Writer) (*Detached, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// A runner older than detached commands would run it attached, and
	// never say it started: asked first, and run the old way.
	info, err := c.Info(ctx, id)
	if err != nil {
		return nil, err
	}
	if !info.Detach {
		return nil, ErrNotDetachable
	}
	return c.StartDetached(ctx, id, runnerapi.ExecRequest{Command: []string{command}, User: user}, stderr)
}

// Reattach attaches to the detached command execID in name's runner, from
// offset in its output, with the requests a daemon starting afresh no longer
// has (Client.Reattach). ErrNoDetached when its runner doesn't have it.
func (r *Runtime) Reattach(ctx context.Context, name, execID string, offset int64, stderr io.Writer) (*Detached, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return nil, err
	}
	return c.Reattach(ctx, id, execID, offset, true, stderr)
}

// running is a command UserStart started.
type running struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func (p *running) Wait() error {
	<-p.done
	return p.err
}

func (p *running) Kill() { p.cancel() }

// UserArgs is `agentbox pool exec`, which runs command in name's runner as
// UserExec does, on this machine's terminal when tty is set.
func (r *Runtime) UserArgs(name, user, command string, tty bool) []string {
	args := r.execArgs(name)
	args = append(args, "--user", user)
	if tty {
		args = append(args, "--tty")
	}
	return append(args, "--", command)
}

// RootArgs is `agentbox pool exec` with no user, which runs the bash command
// as root, as the runner is, with plain pipes.
func (r *Runtime) RootArgs(name, command string) []string {
	return append(r.execArgs(name), "--", command)
}

// execArgs is `agentbox pool exec` for name's placement, before its options.
func (r *Runtime) execArgs(name string) []string {
	exe := r.Exe
	if exe == "" {
		exe, _ = os.Executable()
	}
	m, _ := r.Machine(name)
	return []string{exe, "pool", "exec", "--pools-file", r.PoolsFile, "--pool", m.Pool, "--placement", m.Placement}
}

// WriteFile writes content to path in name's pod. What only its owner may
// read goes to the runner's tmpfs.
func (r *Runtime) WriteFile(ctx context.Context, name, path string, content []byte, uid, gid int, mode os.FileMode) error {
	c, id, err := r.placed(name)
	if err != nil {
		return err
	}
	return c.WriteFile(ctx, id, path, content, uid, gid, uint32(mode.Perm()))
}

func (r *Runtime) PushFile(ctx context.Context, local, name, file string, mode os.FileMode) error {
	content, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	return r.WriteFile(ctx, name, file, content, 0, 0, mode)
}

func (r *Runtime) PullFile(ctx context.Context, name, file, target string) error {
	c, id, err := r.placed(name)
	if err != nil {
		return err
	}
	body, err := c.ReadFile(ctx, id, file, false)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	tmp := target + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

// PullDir copies the directory from into dir, where it lands under its own
// name when dir is there, as incus file pull -r does.
func (r *Runtime) PullDir(ctx context.Context, name, from, dir string) error {
	c, id, err := r.placed(name)
	if err != nil {
		return err
	}
	body, err := c.ReadFile(ctx, id, from, true)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	target := dir
	if _, err := os.Stat(dir); err == nil {
		target = filepath.Join(dir, path.Base(from))
	}
	return untar(body, target)
}

// untar writes a tar stream under dir, refusing a name that would land
// outside it.
func untar(r io.Reader, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if !filepath.IsLocal(hdr.Name) {
			return fmt.Errorf("the runner sent %q, outside the directory", hdr.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(hdr.Name))
		mode := fs.FileMode(hdr.Mode).Perm()
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, mode|0o700); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		}
	}
}

// DialPort is a connection to port on name's pod's loopback address.
func (r *Runtime) DialPort(ctx context.Context, name string, port int) (net.Conn, error) {
	c, id, err := r.placed(name)
	if err != nil {
		return nil, err
	}
	conn, err := c.Dial(ctx, id, port)
	r.gone(id, err)
	return conn, err
}

// gone drops what the hub last said about the placement id when reaching its
// runner found it gone, so the next status asks again.
func (r *Runtime) gone(id string, err error) {
	if errors.Is(err, ErrNotConnected) || errors.Is(err, ErrNoPlacement) {
		r.forgetStatus(id)
	}
}

// ServeSocket has name's runner listen on the unix socket path in its pod and
// brings every connection to it here, to one dial makes, until ctx ends or
// the runner goes.
func (r *Runtime) ServeSocket(ctx context.Context, name, path string, dial func() (net.Conn, error)) error {
	c, id, err := r.placed(name)
	if err != nil {
		return err
	}
	return c.Listen(ctx, id, path, dial)
}

// KeepSocket keeps name's runner listening on the unix socket path for as long
// as name holds the placement it holds now, bringing each connection to it to
// one dial makes: ServeSocket, again whenever the runner's side drops, until
// the placement ends. Asking again for the same placement does nothing.
func (r *Runtime) KeepSocket(name, path string, dial func() (net.Conn, error)) {
	m, ok := r.Machine(name)
	if !ok || m.Placement == "" {
		return
	}
	key := name + "\x00" + path
	r.mu.Lock()
	if r.sockets == nil {
		r.sockets = map[string]string{}
	}
	if r.sockets[key] == m.Placement {
		r.mu.Unlock()
		return
	}
	r.sockets[key] = m.Placement
	r.mu.Unlock()
	go func() {
		defer func() {
			r.mu.Lock()
			if r.sockets[key] == m.Placement {
				delete(r.sockets, key)
			}
			r.mu.Unlock()
		}()
		backoff := time.Second
		for {
			if cur, ok := r.Machine(name); !ok || cur.Placement != m.Placement {
				return
			}
			started := time.Now()
			err := r.ServeSocket(context.Background(), name, path, dial)
			if errors.Is(err, ErrNoPlacement) || errors.Is(err, agentrt.ErrNotFound) {
				return
			}
			// The runner's side dropped: what the hub says of it now is also
			// how a runner that went away is noticed with nobody looking,
			// at no cost while it stays connected (runnerLeft).
			if c, cerr := r.Client(m.Pool); cerr == nil {
				p, perr := r.askPlacement(context.Background(), c, m.Placement)
				if errors.Is(perr, ErrNoPlacement) || (perr == nil && hubapi.PoolEnded(p.Status)) {
					return
				}
				if perr == nil && r.runnerLeft(context.Background(), name, c, p) {
					return
				}
			}
			if time.Since(started) > time.Minute {
				backoff = time.Second
			}
			time.Sleep(backoff)
			backoff = min(2*backoff, 30*time.Second)
		}
	}()
}

// StatusForDefault is how long an answer about a running machine stands.
const StatusForDefault = 2 * time.Second

// statusStale is how old an answer about a running machine may be and still
// be given, while a fresh one is asked for: a running machine stays running,
// and every agent list and page asks about every machine.
const statusStale = 30 * time.Second

// placementStatus is the hub's last answer about a placement.
type placementStatus struct {
	p          hubapi.PoolPlacement
	at         time.Time
	refreshing bool
	// failed is set once the hub was asked again and didn't say: what a
	// machine last was (lastKnown), and not what it is.
	failed bool
}

// placementOf is the placement id as the hub last said, asking it again when
// that is older than StatusFor. A connected placement's answer is given for
// up to statusStale while the hub is asked in the background, so opening an
// agent doesn't wait a WAN round trip to learn it is still running; any other
// is asked about each time, since it is about to change (it is starting).
func (r *Runtime) placementOf(ctx context.Context, c *Client, id string) (hubapi.PoolPlacement, error) {
	fresh := r.StatusFor
	if fresh == 0 {
		fresh = StatusForDefault
	}
	if fresh < 0 {
		return r.askPlacement(ctx, c, id)
	}
	r.statusMu.Lock()
	st := r.statuses[id]
	if st != nil && !st.failed && st.p.Status == hubapi.PoolConnected {
		age := time.Since(st.at)
		if age < fresh {
			p := st.p
			r.statusMu.Unlock()
			return p, nil
		}
		if age < statusStale {
			p := st.p
			if !st.refreshing {
				st.refreshing = true
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					_, _ = r.askPlacement(ctx, c, id)
				}()
			}
			r.statusMu.Unlock()
			return p, nil
		}
	}
	r.statusMu.Unlock()
	return r.askPlacement(ctx, c, id)
}

// askPlacement asks the hub about the placement id, and keeps the answer.
func (r *Runtime) askPlacement(ctx context.Context, c *Client, id string) (hubapi.PoolPlacement, error) {
	p, err := c.Placement(ctx, id)
	r.statusMu.Lock()
	defer r.statusMu.Unlock()
	if r.statuses == nil {
		r.statuses = map[string]*placementStatus{}
	}
	if errors.Is(err, ErrNoPlacement) {
		delete(r.statuses, id)
		return p, err
	}
	if err != nil {
		if st := r.statuses[id]; st != nil {
			st.failed, st.refreshing = true, false
		}
		return p, err
	}
	r.statuses[id] = &placementStatus{p: p, at: time.Now()}
	return p, nil
}

// forgetStatus drops what the hub said about the placement id, which r has
// just changed.
func (r *Runtime) forgetStatus(id string) {
	r.statusMu.Lock()
	defer r.statusMu.Unlock()
	delete(r.statuses, id)
}
