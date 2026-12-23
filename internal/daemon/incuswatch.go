package daemon

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/hostos"
	"agentbox/internal/incus"
	"agentbox/internal/state"
)

// Incus can die in a way that leaves it looking alive: in AgentBox's VM, on
// 2026-09-30, incusd was killed a second after it started, while
// incus.service's ExecStartPost (`incusd waitready --timeout=600`) still ran.
// systemd waits for that before it fails the unit, so for ten minutes the
// unit was "activating", Restart=on-failure did nothing, and systemd went on
// holding Incus's socket: every connection was accepted and none answered.
// The daemon's first call got EOF, and every later one waited on it, the
// startup's among them, before the daemon served its socket.
//
// So the daemon watches Incus. It asks it for /1.0 every few seconds, with a
// deadline. While a call hangs, every Incus call fails at once, with why
// (incus.Health), so no request waits on it; in the VM, where the
// daemon may use sudo, it restarts incus.service once incusd is gone, or has
// hung for minutes; and it sets up every machine that starts
// (settleMachines), whoever started it.
// The VM's own drop-in for incus.service (chv's user-data) makes systemd
// restart a dead incusd by itself; this is for everything else.

// incusWatch is the watch's settings and what it last found.
type incusWatch struct {
	every        time.Duration // how often Incus is asked; 0 for tests, which drive checkIncus
	probeTimeout time.Duration // how long it has to answer
	// deadGrace is how long incusd may be gone before the daemon restarts
	// incus.service, which gives systemd's own restart the first go.
	deadGrace time.Duration
	// hungGrace is how long a running incusd may not answer before it is
	// restarted anyway: a start after an unclean shutdown can be slow.
	hungGrace    time.Duration
	restartEvery time.Duration // the least time between two restarts
	settleTries  int           // how many times setting up one start of a machine may fail

	// usable reports whether Incus is there for this daemon to use at all:
	// one that isn't installed, or whose socket this user can't open, is host
	// setup's to fix, and Setup's to say.
	usable func() bool
	// restart restarts incus.service, or is nil where the daemon can't.
	restart func(context.Context) error
	unit    func(context.Context) (incusUnit, error)
	// settling holds a token for each machine being set up.
	settling chan struct{}

	mu          sync.Mutex
	status      api.IncusStatus
	lastRestart time.Time // the watch's own, like restartErr
	restartErr  string
	listing     bool // settleMachines is looking for machines that started
	listErr     string
	starts      map[string]*machineStart // by instance: the last start seen of each running one
}

// machineStart is one start of a machine, and how far setting it up went.
type machineStart struct {
	at    time.Time
	busy  bool // being set up now
	done  bool // set up, or given up on
	fails int
}

func (s *Server) newIncusWatch() *incusWatch {
	w := &incusWatch{
		every: 5 * time.Second, probeTimeout: 5 * time.Second,
		deadGrace: 15 * time.Second, hungGrace: 3 * time.Minute, restartEvery: 2 * time.Minute,
		settleTries: 5,
		usable:      s.cfg.Incus.Reachable,
		unit:        readIncusUnit,
		settling:    make(chan struct{}, settleParallel),
		status:      api.IncusStatus{Answering: true},
		starts:      map[string]*machineStart{},
	}
	if hostos.InVM() {
		w.restart = restartIncusUnit
	}
	return w
}

// watchIncus asks Incus every w.every until ctx ends.
func (s *Server) watchIncus(ctx context.Context) {
	var settles sync.WaitGroup
	defer settles.Wait()
	if s.incus.every == 0 {
		return // tests drive it
	}
	ticker := time.NewTicker(s.incus.every)
	defer ticker.Stop()
	for {
		if s.checkIncus(ctx) {
			settles.Go(func() { s.settleMachines(ctx) })
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// checkIncus asks Incus once and acts on the answer. It reports whether Incus
// answered, for the caller to set up the machines that started since
// (settleMachines): that waits for them to boot, and the watch mustn't.
func (s *Server) checkIncus(ctx context.Context) (answered bool) {
	w := s.incus
	probe, cancel := context.WithTimeout(ctx, w.probeTimeout)
	err := s.cfg.Incus.Probe(probe)
	hung := err != nil && probe.Err() != nil
	cancel()
	if ctx.Err() != nil {
		return false
	}
	now := time.Now()
	if err == nil {
		s.cfg.Incus.Health.SetNotAnswering("")
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.status.Answering {
			s.logf("Incus answers again, after %s", now.Sub(*w.status.Since).Round(time.Second))
			w.status = api.IncusStatus{Answering: true, Restarted: w.status.Restarted}
			s.events.publish(api.EventIncus, w.status)
		}
		return true
	}
	if errors.Is(err, exec.ErrNotFound) || !w.usable() {
		return false
	}

	w.mu.Lock()
	if w.status.Answering {
		w.status = api.IncusStatus{Since: &now, Restarted: w.status.Restarted}
		// A new incusd may have lost what the last one plugged in.
		w.starts = map[string]*machineStart{}
		s.logf("Incus isn't answering: %v", err)
	}
	since, restarted := *w.status.Since, w.status.Restarted
	w.mu.Unlock()

	// Only this goroutine restarts, so only status needs the lock, and asking
	// systemd doesn't hold it.
	down := now.Sub(since)
	detail := fmt.Sprintf("Incus hasn't answered AgentBox since %s: %s", since.Format(time.TimeOnly), firstLine(err))
	if w.restart != nil && now.Sub(w.lastRestart) >= w.restartEvery {
		u, uerr := w.unit(ctx)
		if gone := uerr == nil && u.MainPID == 0; (gone && down >= w.deadGrace) || down >= w.hungGrace {
			w.lastRestart, restarted = now, &now
			why := "incusd isn't running"
			if !gone {
				why = "incusd hasn't answered for " + down.Round(time.Second).String()
			}
			if uerr == nil {
				why += " (incus.service is " + u.State + ")"
			}
			s.logf("restarting incus.service: %s", why)
			if err := w.restart(ctx); err != nil {
				s.logf("restarting incus.service: %v", err)
				w.restartErr = firstLine(err)
			} else {
				w.restartErr = ""
			}
		}
	}
	switch {
	case restarted != nil && !restarted.Before(since) && w.restartErr != "":
		detail += "; restarting incus.service failed: " + w.restartErr
	case restarted != nil && !restarted.Before(since):
		detail += "; AgentBox restarted incus.service at " + restarted.Format(time.TimeOnly)
	case w.restart == nil:
		detail += ". Restart it with: sudo systemctl restart incus.service"
	}
	if hung {
		// Everything else would wait on it too: fail it at once instead.
		s.cfg.Incus.Health.SetNotAnswering(detail)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.status.Restarted = restarted
	if w.status.Detail != detail {
		w.status.Detail = detail
		s.events.publish(api.EventIncus, w.status)
	}
	return false
}

// incusStatus is what the watch last found.
func (s *Server) incusStatus() api.IncusStatus {
	s.incus.mu.Lock()
	defer s.incus.mu.Unlock()
	return s.incus.status
}

// settleParallel is how many machines are set up at once. Each is about six
// Incus calls and execs, and thirty agents' worth right as Incus came back is
// load enough to put it back into not answering (hungGrace).
const settleParallel = 4

// settleTimeout is how long setting up one start of a machine may take, its
// boot included, so that one that hangs doesn't hold its place for good.
const settleTimeout = 5 * time.Minute

// settleMachines sets up every ready agent's machine that started since the
// last look, and returns once it has. The daemon's own Start does most of the
// same, but Incus starts machines too: with the VM, the agents that ran, one
// after another. On 2026-12-22 that took it a minute, and the daemon, which
// looked once at what ran as it started, left without their in-agent API the
// agents whose turn hadn't come. So it looks at each answer of Incus, and
// tells one start of a machine from the next by when it was.
func (s *Server) settleMachines(ctx context.Context) {
	s.limitReadAhead()
	due := s.startedMachines(ctx)
	forEachLimited(due, len(due), func(d startedMachine) {
		s.incus.settling <- struct{}{}
		defer func() { <-s.incus.settling }()
		settle, cancel := context.WithTimeout(ctx, settleTimeout)
		defer cancel()
		err := s.settleMachine(settle, d.agent)
		w := s.incus
		w.mu.Lock()
		defer w.mu.Unlock()
		d.start.busy = false
		if err == nil || errors.Is(err, incus.ErrNotFound) {
			d.start.done = true
			return
		}
		if ctx.Err() != nil {
			return
		}
		s.logf("in-agent API for %s: %v", d.agent.Ref(), err)
		if d.start.fails++; d.start.fails >= w.settleTries {
			s.logf("giving up on %s's in-agent API after %d tries", d.agent.Ref(), d.start.fails)
			d.start.done = true
		}
	})
}

type startedMachine struct {
	agent state.Agent
	start *machineStart
}

// startedMachines is the ready agents whose machine's last start isn't set up
// yet, each marked busy for the caller to set up.
func (s *Server) startedMachines(ctx context.Context) []startedMachine {
	w := s.incus
	w.mu.Lock()
	if w.listing {
		w.mu.Unlock()
		return nil
	}
	w.listing = true
	w.mu.Unlock()
	started, err := s.cfg.Incus.Started(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.listing = false
	if err != nil {
		if msg := firstLine(err); msg != w.listErr && ctx.Err() == nil {
			w.listErr = msg
			s.logf("looking for agents that started: %v", err)
		}
		return nil
	}
	w.listErr = ""
	for name := range w.starts {
		if _, ok := started[name]; !ok {
			delete(w.starts, name) // stopped: its next start is a new one
		}
	}
	pending := false
	for name, at := range started {
		st := w.starts[name]
		if st == nil || !st.at.Equal(at) {
			st = &machineStart{at: at}
			w.starts[name] = st
		}
		pending = pending || !st.done && !st.busy
	}
	if !pending {
		return nil
	}
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		return nil // looked for again at the next answer
	}
	var due []startedMachine
	for _, a := range agents {
		// One still being created is seen to by its creation, and here once
		// it is ready.
		st := w.starts[a.Instance]
		if a.IsLead() || a.Status != state.AgentReady || st == nil || st.done || st.busy {
			continue
		}
		st.busy = true
		due = append(due, startedMachine{a, st})
	}
	return due
}

// settleMachine gives a running agent its in-agent API, its socket back if
// its /run hides it, and what an agent made before the daemon had it lacks.
func (s *Server) settleMachine(ctx context.Context, a state.Agent) error {
	m := s.manager(s.cfg.Log)
	if err := m.EnsureAgentAPI(ctx, a); err != nil {
		return err
	}
	if err := m.RestoreAgentAPISocket(ctx, a); err != nil {
		return err
	}
	// Booted, its Docker can be pointed at the shared image cache:
	// agents made before the cache existed get it here, with no
	// rebuild, the first time a daemon that has it starts.
	m.EnsureImageCache(ctx, a)
	// And its Docker started on first use rather than at boot, and
	// its browser closed when idle, without waiting for a restart.
	m.EnsureDockerOnDemand(ctx, a)
	m.RefreshBrowser(ctx, a)
	// And the same for the shared package caches.
	m.EnsurePackageCache(ctx, a)
	// And /t's cap, so one already running stops growing its tmpfs
	// into the VM's memory without waiting for a restart.
	m.CapTmp(ctx, a)
	return nil
}

// forEachLimited calls fn for each item, at most n at once, and returns once
// every call has.
func forEachLimited[T any](items []T, n int, fn func(T)) {
	sem := make(chan struct{}, max(n, 1))
	var wg sync.WaitGroup
	for _, it := range items {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			fn(it)
		})
	}
	wg.Wait()
}

// incusUnit is what systemd says of incus.service.
type incusUnit struct {
	State   string // ActiveState/SubState: activating/start-post
	MainPID int    // 0 when incusd isn't running
}

func readIncusUnit(ctx context.Context) (incusUnit, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", "-p", "ActiveState,SubState,MainPID", "incus.service").Output()
	if err != nil {
		return incusUnit{}, err
	}
	return parseIncusUnit(string(out))
}

func parseIncusUnit(out string) (incusUnit, error) {
	var u incusUnit
	props := map[string]string{}
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[k] = v
		}
	}
	pid, err := strconv.Atoi(props["MainPID"])
	if err != nil || props["ActiveState"] == "" {
		return u, fmt.Errorf("systemctl show incus.service said %q", strings.TrimSpace(out))
	}
	u.MainPID, u.State = pid, props["ActiveState"]+"/"+props["SubState"]
	return u, nil
}

// restartIncusUnit restarts incus.service without waiting for it to start,
// which may take minutes: the watch sees it answer. A unit that failed too
// often in a row has hit systemd's start limit, which reset-failed clears.
func restartIncusUnit(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "sudo", "-n", "systemctl", "reset-failed", "incus.service").Run()
	out, err := exec.CommandContext(ctx, "sudo", "-n", "systemctl", "--no-block", "restart", "incus.service").CombinedOutput()
	if err != nil {
		return fmt.Errorf("sudo systemctl restart incus.service: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
