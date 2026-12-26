package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/hostos"
	"agentbox/internal/pressure"
	"agentbox/internal/state"
)

// killAdvice is what an agent is told after a kill for memory. A number of
// workers written in a command wins over the share AgentBox gives it
// (agent.WorkerEnv), which is often 1: it names none higher.
const killAdvice = "Run fewer packages or workers at once: one package or one test file at a time, " +
	"and if the command sets -p, -j or --maxWorkers, set it to 1. Then try again."

// Memory is the kernel's to protect, as in T3 Code (19 Nov 2026, the user's
// decision): each agent's machine has a hard memory.max (agent.MemoryLimit),
// and every agent's together a memory.max under agentbox.agents
// (agent/sharedmemory.go), so a process that outgrows what
// it may have is killed at once, and the agent is told what was killed, at
// what size and for which limit (watchMemory). Nothing waits or is paused
// for memory: an agent's machine boots when asked (admission.go), and a
// heavy command (a test run, a build) starts the moment it asks. Until then
// heavy commands waited while the VM's PSI said memory was short and were
// paused when it stayed short, and PSI counts tasks stalled at those limits
// of their own too: on 19 Nov 2026 the agents throttled at their shared
// limit kept builds waiting and paused, and every boot behind them, for
// twenty minutes and more with the VM's memory free.
//
// A heavy command still asks, through the in-agent API: the shims for go,
// cargo, npm, make… first in every agent's PATH, whatever its AI tool
// (agent/heavyshims.go, cli.heavyShim), or `agentbox heavy -- <cmd>` around
// anything else. Asking is how the daemon knows an agent works (idle
// reclaim, the VM's own idle shrink, the package cache), and how many
// workers it starts with: the VM's cores split between the heavy commands
// running then (agent.HeavyWorkers), and fewer when memory is short unless
// that is turned off (workers.go). As it starts, its
// shell joins a cgroup of its own under the agent's machine's
// (agent.PlaceRun), so that what it used is measured (timing.go) and it is
// killed whole as its agent stops. Nothing freezes it: the experimental
// "Pause whole agents for memory" that did is gone (leftfrozen.go).
//
// The loop that reads the VM's memory is what must still work when the VM
// has none to spare: a reading allocates nothing and opens nothing
// (pressure.Sampler), the loop does nothing else (the agents' limits and
// kills are watched on a loop of their own, and the app told aside, as that
// asks Incus), a run's cgroup is written directly rather than through sudo
// (agent.PlaceRun hands its cgroup to the daemon's user), and in the VM the
// daemon's own memory is locked in and the OOM killer told to spare it
// (protectDaemon).

const (
	// pressureInterval is how often the VM's pressure is read, and the
	// agents' memory limits and kills looked at.
	pressureInterval = 2 * time.Second
	// oomScoreAdj is the daemon's in the VM: the OOM killer takes a process
	// of the daemon's only once it holds 90% of the VM more than any other.
	oomScoreAdj = -900
	// heavyTTL is how long a heavy command that didn't join a cgroup of its
	// own counts as running unless asked for again or ended; heavyMaxTTL
	// the most a request may ask for.
	heavyTTL    = 15 * time.Minute
	heavyMaxTTL = time.Hour
)

// runCgroups is what the daemon does to the runs' cgroups: agent's
// functions, or a test's.
type runCgroups interface {
	Place(instance, key string, pid int) error
	Populated(instance, key string) bool
	Remove(instance, key string) error
	// Memory is what the run holds now and held at most, without caches
	// (agent.RunMemory).
	Memory(instance, key string) (used, peak int64, ok bool)
}

type agentRunCgroups struct{}

func (agentRunCgroups) Place(instance, key string, pid int) error {
	return agent.PlaceRun(instance, key, pid)
}
func (agentRunCgroups) Populated(instance, key string) bool {
	return agent.RunPopulated(instance, key)
}
func (agentRunCgroups) Remove(instance, key string) error { return agent.RemoveRun(instance, key) }
func (agentRunCgroups) Memory(instance, key string) (used, peak int64, ok bool) {
	return agent.RunMemory(instance, key)
}

// heavyRuns is the heavy commands going and what the daemon keeps beside
// them, under mu.
type heavyRuns struct {
	mu sync.Mutex
	g  *pressure.Runs
	// instance is each run's agent's machine, by run ID.
	instance map[string]string
	// counts is each run's workers, by run ID, for the runs whose start
	// this daemon saw (workers.go).
	counts map[string]*runCount
	// counting is held from making a run's count to keeping it, so two
	// commands starting at once each count what the other will take.
	counting sync.Mutex
	// psiErr is the last error reading the VM's pressure, logged once.
	psiErr string
	// refresh asks for the agents to be refreshed (refreshAgents), aside
	// from the loop.
	refresh chan struct{}
	// reading is the loop's last reading of the VM, taken at readAt, with
	// the trend it made (resuming after a restart waits on them).
	reading pressure.Sample
	trend   pressure.Trend
	readAt  time.Time
}

func newHeavyRuns() *heavyRuns {
	return &heavyRuns{
		g:        pressure.NewRuns(pressure.DefaultPolicy),
		instance: map[string]string{},
		counts:   map[string]*runCount{},
		refresh:  make(chan struct{}, 1),
	}
}

// readSample reads the VM's memory through a pressure.Sampler, opened at the
// first reading. Its cap is what the front end said the VM may grow to.
func readSample() func() (pressure.Sample, error) {
	var (
		mu sync.Mutex
		s  *pressure.Sampler
	)
	vmCap, _ := strconv.ParseInt(os.Getenv(agent.VMMemoryCapEnv), 10, 64)
	return func() (pressure.Sample, error) {
		mu.Lock()
		if s == nil {
			var err error
			if s, err = pressure.OpenSampler(pressure.File, pressure.MemInfo, pressure.VMStat, vmCap); err != nil {
				mu.Unlock()
				return pressure.Sample{}, err
			}
			s.ReadSwaps(pressure.Swaps)
		}
		mu.Unlock()
		return s.Read()
	}
}

// runPressure is the pressure loop, and the loops beside it that may wait on
// SQLite, Incus or sudo: refreshing the agents as what holds them changes,
// and watching their memory limits and kills.
func (s *Server) runPressure(ctx context.Context) {
	if s.guest == "" {
		s.thawLeftFrozen(ctx)
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.heavy.refresh:
				s.refreshAgents(ctx)
			}
		}
	}()
	if s.pressureEvery <= 0 {
		return // a test steps it itself
	}
	s.protectDaemon()
	var limit sync.WaitGroup
	defer limit.Wait() // stopping waits for its last write
	limit.Go(func() { s.runAgentsLimit(ctx) })
	go func() {
		ticker := time.NewTicker(s.pressureEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.watchMemory(ctx)
			}
		}
	}()
	ticker := time.NewTicker(s.pressureEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.stepPressure(ctx)
		}
	}
}

// protectDaemon keeps the daemon going when the VM runs out of memory: its
// code locked in, so the pressure loop never waits on the binary being read
// back from disk, and the OOM killer told to take others first. That is the
// VM's daemon only: on a machine of the user's own, its memory is theirs.
//
// The lock is on top of the memory.min of the scope it runs in
// (vmprotect.go), which a daemon that couldn't move there lacks. Only the
// executable's mappings (lockMemory): a locked heap can never be given back.
func (s *Server) protectDaemon() {
	if !hostos.OwnsVM() {
		return
	}
	pid := strconv.Itoa(os.Getpid())
	if err := agent.Sudo("prlimit", "", "--pid", pid, "--memlock=unlimited:unlimited"); err != nil {
		s.logf("memory pressure: the daemon may not lock its memory in: %v", err)
	} else if err := lockMemory(); err != nil {
		s.logf("memory pressure: locking the daemon's memory in: %v", err)
	}
	if err := agent.Sudo("tee", strconv.Itoa(oomScoreAdj), "/proc/"+pid+"/oom_score_adj"); err != nil {
		s.logf("memory pressure: sparing the daemon from the OOM killer: %v", err)
	}
}

// refreshSoon has the agents refreshed aside, at once, so the app shows what
// changed without the loop waiting on Incus.
func (s *Server) refreshSoon() {
	select {
	case s.heavy.refresh <- struct{}{}:
	default:
	}
}

// stepPressure reads the VM's memory: for how short it is, which GET
// /v1/pressure shows, and for what a restart carries on to wait to settle.
// It also lets the next machine in line boot (admission.go), and forgets the
// runs that ended.
func (s *Server) stepPressure(ctx context.Context) {
	sample, err := s.readPressure()
	h := s.heavy
	h.mu.Lock()
	if err != nil {
		// No PSI (not Linux, or a kernel without it): memory is never short
		// to the loop, which is what memory pressure of 0 makes of it.
		if msg := err.Error(); msg != h.psiErr {
			h.psiErr = msg
			s.logf("memory pressure: %v; taken as none", err)
		}
		sample = pressure.Sample{}
	}
	now := time.Now()
	sample.Mem = s.hostLoad.withCeiling(sample.Mem, now)
	s.watchPSI(now, sample.PSI)
	gone := h.g.Expire(func(r *pressure.Run) bool {
		if r.Placed {
			return s.runCgroups.Populated(h.instance[r.ID()], r.Key)
		}
		return now.Before(r.Until)
	})
	h.g.Observe(now, sample)
	trend, why := h.g.Trend(), h.g.Why()
	h.reading, h.trend, h.readAt = sample, trend, now
	type ended struct {
		run      pressure.Run
		instance string
		count    *runCount
	}
	var ends []ended
	for _, r := range gone {
		ends = append(ends, ended{*r, h.instance[r.ID()], h.counts[r.ID()]})
		h.forget(r)
	}
	h.mu.Unlock()

	// Removing a cgroup may take sudo: aside, with what the run used read
	// first. It didn't say it ended, so it may not have succeeded.
	for _, c := range ends {
		if c.run.Placed {
			go func(c ended) {
				s.learnWorkers(ctx, endedRun{c.instance, c.run.Key, true, c.count}, false)
				if err := s.runCgroups.Remove(c.instance, c.run.Key); err != nil {
					s.logf("memory pressure: %s: removing its cgroup: %v", c.run.ID(), err)
				}
			}(c)
		}
	}
	if len(ends) > 0 {
		s.refreshSoon()
	}
	s.stepAdmission(now)
	s.notePressure(now, sample, err == nil, why)
}

// forget drops what the daemon kept beside a run that went. Under mu.
func (h *heavyRuns) forget(r *pressure.Run) {
	id := r.ID()
	delete(h.instance, id)
	delete(h.counts, id)
}

// agentByRef is the agent a ref names.
func (s *Server) agentByRef(ctx context.Context, ref string) (state.Agent, error) {
	project, name, ok := strings.Cut(ref, "/")
	if !ok {
		return state.Agent{}, fmt.Errorf("%q isn't project/agent", ref)
	}
	return s.store.Agent(ctx, project, name)
}

// poolMachine is whether instance is a pool agent's machine, a runner pod
// whose memory is the cluster's, not this VM's.
func (s *Server) poolMachine(instance string) bool {
	return s.pools != nil && s.pools.Has(instance)
}

// startHeavy is POST /v1/self/heavy: a heavy command of the calling agent's
// starting, or asking again while it runs. It starts at once: nothing waits
// for memory (api.HeavyRequest.WaitSeconds is a daemon before this one's),
// with as many workers as its share of the VM's cores among the heavy
// commands running now, in every agent (agent.HeavyWorkers), and fewer when
// memory is short (countWorkers). Asking again answers the count it started
// with.
func (s *Server) startHeavy(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var req api.HeavyRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		key := strings.TrimSpace(req.Key)
		if key == "" {
			return fmt.Errorf("a heavy command needs a key naming it")
		}
		ttl := heavyTTL
		if req.TTLSeconds > 0 {
			ttl = min(time.Duration(req.TTLSeconds)*time.Second, heavyMaxTTL)
		}
		// A pool agent's machine is a pod whose memory belongs to the cluster:
		// it starts at once, uncounted, with the worker counts as they are
		// (Workers 0), and nothing of it is kept here.
		if s.poolMachine(instance) {
			return writeJSON(w, http.StatusOK, api.HeavyStart{Started: true})
		}
		a, err := s.store.AgentByInstance(r.Context(), instance)
		if err != nil {
			return err
		}
		s.wakeIdle(a.Ref())
		running, fresh := s.startRun(a.Ref(), instance, key, req.Command, ttl)
		id := a.Ref() + "/" + key
		count, seen := s.countOf(id)
		switch {
		case fresh && req.Workers > 0:
			// Started before this daemon did: what it started with.
			count = api.HeavyWorkers{Workers: req.Workers}
			s.keepCount(id, a.Project, req.Command, count)
		case fresh || !seen:
			s.heavy.counting.Lock()
			count = s.countWorkers(r.Context(), a, instance, key, req.Command, running)
			s.keepCount(id, a.Project, req.Command, count)
			s.heavy.counting.Unlock()
		}
		return writeJSON(w, http.StatusOK, api.HeavyStart{Started: true, Workers: count.Workers, Count: &count})
	}
}

// startRun has the heavy command key of agent ref, in instance, start now,
// or renews it for ttl, and reports how many heavy commands run now, in
// every agent, this one counted, and whether it started just now.
func (s *Server) startRun(ref, instance, key, command string, ttl time.Duration) (running int, fresh bool) {
	h := s.heavy
	h.mu.Lock()
	run := h.g.Ask(ref, key, command, ttl, time.Now())
	fresh = h.instance[run.ID()] == ""
	h.instance[run.ID()] = instance
	running = len(h.g.Running())
	h.mu.Unlock()
	if fresh {
		s.refreshSoon()
	}
	return running, fresh
}

// joinHeavy is POST /v1/self/heavy/{key}/join: a process of the agent's, and
// what it starts after, into a started run's cgroup.
func (s *Server) joinHeavy(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var req api.HeavyJoin
		if err := readJSON(r, &req); err != nil {
			return err
		}
		if req.PID <= 0 {
			return fmt.Errorf("say which process joins it")
		}
		// A pod's PIDs are not in any cgroup of this VM.
		if s.poolMachine(instance) {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		a, err := s.store.AgentByInstance(r.Context(), instance)
		if err != nil {
			return err
		}
		key := r.PathValue("key")
		h := s.heavy
		h.mu.Lock()
		run := h.g.Get(a.Ref(), key)
		h.mu.Unlock()
		if run == nil {
			return fmt.Errorf("%s hasn't started", key)
		}
		if err := s.runCgroups.Place(instance, key, req.PID); err != nil {
			s.logf("memory pressure: %s/%s: joining its cgroup: %v", a.Ref(), key, err)
			return err
		}
		h.mu.Lock()
		h.g.Place(a.Ref(), key)
		h.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// endHeavy is DELETE /v1/self/heavy/{key}, with how the command ended
// (api.HeavyEnd), which is kept as its timing (timing.go).
func (s *Server) endHeavy(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var end api.HeavyEnd
		if err := readJSON(r, &end); err != nil {
			return err
		}
		if s.poolMachine(instance) { // nothing was kept for it
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		a, err := s.store.AgentByInstance(r.Context(), instance)
		if err != nil {
			return err
		}
		var ended *pressure.Run
		// An agentbox that says how it ended says Command too: an older one's
		// exit status is no news.
		ok := end.Command != "" && end.ExitCode == 0
		s.endRuns(func(g *pressure.Runs) []*pressure.Run {
			if run := g.End(a.Ref(), r.PathValue("key")); run != nil {
				ended = run
				return []*pressure.Run{run}
			}
			return nil
		}, ok)
		s.recordCommand(a, end, ended, time.Now())
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// dropHeavy ends every run of an agent, as it stops or goes.
func (s *Server) dropHeavy(ref string) {
	s.endRuns(func(g *pressure.Runs) []*pressure.Run { return g.Drop(ref) }, false)
}

// endRuns ends the runs end takes out: what they used learned from
// (learnWorkers; ok, they succeeded), and their cgroups removed.
func (s *Server) endRuns(end func(*pressure.Runs) []*pressure.Run, ok bool) {
	h := s.heavy
	h.mu.Lock()
	gone := end(h.g)
	instances := make([]string, len(gone))
	counts := make([]*runCount, len(gone))
	for i, r := range gone {
		instances[i], counts[i] = h.instance[r.ID()], h.counts[r.ID()]
		h.forget(r)
	}
	h.mu.Unlock()
	for i, r := range gone {
		if r.Placed {
			s.learnWorkers(context.Background(), endedRun{instances[i], r.Key, true, counts[i]}, ok)
			if err := s.runCgroups.Remove(instances[i], r.Key); err != nil {
				s.logf("memory pressure: %s: removing its cgroup: %v", r.ID(), err)
			}
		}
	}
	if len(gone) > 0 {
		s.refreshSoon()
	}
}

// memoryHold is what memory holds of an agent, nil for nothing: what
// admission holds of its machine's boot (admission.go). Nothing else waits
// or is paused for memory.
func (s *Server) memoryHold(ref string) *api.MemoryHold { return s.admitHold(ref) }

// getPressure is GET /v1/pressure.
func (s *Server) getPressure(w http.ResponseWriter, r *http.Request) error {
	h := s.heavy
	h.mu.Lock()
	psi := h.g.Last()
	out := api.PressureStatus{Some: psi.Some.Avg10, Full: psi.Full.Avg10, Why: string(h.g.Why()), Runs: []api.HeavyRun{}}
	if load, ok := s.hostLoad.current(time.Now()); ok {
		out.Host = &load
	}
	for _, run := range h.g.Running() {
		hr := api.HeavyRun{Agent: run.Agent, Key: run.Key, Command: run.Command, State: "running", Since: run.Started, Placed: run.Placed}
		if c := h.counts[run.ID()]; c != nil {
			count := c.count
			hr.Workers = &count
		}
		out.Runs = append(out.Runs, hr)
	}
	h.mu.Unlock()
	if use, ok := s.agentsUse(); ok {
		out.Agents = &use
	}
	return writeJSON(w, http.StatusOK, out)
}

// watchMemory keeps every running agent's memory.max where the VM's size
// puts it, with its io.weight and its other caps (agent.Caps), and tells an agent at once when a process of its was killed for
// it.
func (s *Server) watchMemory(ctx context.Context) {
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		return
	}
	share := s.agentMemoryShare(ctx)
	total := s.vmMemory()
	agentsHit, agentsLimit := s.watchShared(s.reachableMemory(total, time.Now()))
	limit := agent.MemoryLimit(total, share)
	caps := agent.AgentCaps(limit, s.vmSwap(), share)
	var pooled, readyHere []state.Agent
	defer func() {
		if len(pooled) > 0 {
			go s.watchPoolKills(context.WithoutCancel(ctx), pooled)
		}
	}()
	for _, a := range agents {
		if a.IsLead() || a.Instance == "" {
			continue
		}
		// A runner pod's memory is its node's, none of this VM's limits
		// apply, and its kills are its runner's to count (poolkills.go).
		if s.onPool(a.Instance) {
			if a.Status == state.AgentReady {
				pooled = append(pooled, a)
			}
			continue
		}
		if s.guest != "" {
			continue // the machines' cgroups are the VM's own daemon's
		}
		// One being made runs its machine too — the old home pushed in,
		// caches filled, Docker set up — and several made at once, with no
		// limit, could take the whole VM: limited as soon as its cgroup is
		// there (it isn't before its machine starts, and nothing is written).
		if a.Status != state.AgentReady && a.Status != state.AgentCreating {
			continue
		}
		if err := s.setMemoryLimit(a.Instance, limit); err != nil {
			s.logOnce("memory.max "+a.Instance, fmt.Sprintf("memory.max: %s: %v", a.Ref(), err))
		}
		if err := s.setIOWeight(a.Instance, agent.AgentIOWeight); err != nil {
			s.logOnce("io.weight "+a.Instance, fmt.Sprintf("io.weight: %s: %v", a.Ref(), err))
		}
		// Its swap, CPU weight and task count, at the same moment
		// (agent/caps.go).
		if err := s.setCaps(a.Instance, caps); err != nil {
			s.logOnce("caps "+a.Instance, fmt.Sprintf("swap, cpu and pids caps: %s: %v", a.Ref(), err))
		}
		ready := a.Status == state.AgentReady
		if ready {
			readyHere = append(readyHere, a)
			s.raiseOOMScore(a.Ref(), a.Instance)
			s.watchThrash(ctx, a, limit)
		}
		now, ok := s.memoryEvents(a.Instance)
		if !ok {
			continue
		}
		s.mu.Lock()
		seen, known := s.oomSeen[a.Instance]
		s.oomSeen[a.Instance] = now
		if known && now.Kills > seen.Kills {
			s.oomAt[a.Instance] = time.Now()
		}
		s.mu.Unlock()
		if !known && now.Kills > 0 {
			// Before this daemon was there to tell anyone: said once, so the
			// log has every kill the daemon sees.
			s.logf("memory: %s: %d of its machine's processes had been killed for memory before this daemon first looked (%d times at its own limit)", a.Ref(), now.Kills, now.OwnLimit)
		}
		if !ready {
			// One being made has no chat to tell yet: its kills are logged.
			if known && now.Kills > seen.Kills {
				s.countOOMKills(now.Kills - seen.Kills)
				s.logf("memory: %s: %d of its machine's processes killed for memory while it was being made (%d more times at its own limit of %s)",
					a.Ref(), now.Kills-seen.Kills, now.OwnLimit-seen.OwnLimit, agent.HumanBytes(now.Limit))
			}
			continue
		}
		// The first look at a machine counts what was killed before this
		// daemon was there to tell anyone.
		if known && now.Kills > seen.Kills {
			// A limit nested in the machine, when one reached it since; else
			// its own, when it did; else the VM ran out.
			k := killCause{limit: now.Limit, own: now.OwnLimit > seen.OwnLimit, shared: agentsHit, sharedLimit: agentsLimit, total: total, atCap: s.vmAtCap()}
			for path, n := range now.Nested {
				if n.Reached > seen.Nested[path].Reached && (k.nestedPath == "" || path < k.nestedPath) {
					k.nestedPath, k.nestedLimit = path, n.Limit
				}
			}
			s.countOOMKills(now.Kills - seen.Kills)
			go s.tellKilled(context.WithoutCancel(ctx), a, now.Kills-seen.Kills, k)
		}
	}
	s.watchSharedThrash(ctx, readyHere)
}

// vmAtCap is the VM's memory cap when the VM has grown all the way to it,
// by the pressure loop's last reading: raising it (agentbox vm resize
// --memory-cap) is then what gives every agent more. 0 short of it, where
// the host grows the VM or can't spare more (api.HostLoad.VMCeiling), and
// for a VM that doesn't grow.
func (s *Server) vmAtCap() int64 {
	vmCap := s.vmCap()
	if vmCap <= 0 || !(pressure.Mem{Total: s.lastMem().Total, Cap: vmCap}).AtCap() {
		return 0
	}
	return vmCap
}

// configuredCap is the VM's memory cap as its front end set it
// (agent.VMMemoryCapEnv): 0 for a VM that doesn't grow, or outside one.
func configuredCap() int64 {
	n, _ := strconv.ParseInt(os.Getenv(agent.VMMemoryCapEnv), 10, 64)
	return max(n, 0)
}

// lastMem is the VM's memory as the pressure loop last read it.
func (s *Server) lastMem() pressure.Mem {
	h := s.heavy
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.g.Last().Mem
}

// thrashFor is how long an agent stays spent — holding all it may of memory
// that can't be given back — and stalled before its largest process is
// killed (agent/thrash.go): three looks, so a build's moment at its peak
// isn't thrashing. In the load lab every second of it was the VM's disk
// reading 200 MB/s and the daemon's requests waiting seconds on it.
const thrashFor = 6 * time.Second

// thrashToldEvery is the least time between two messages telling an agent
// what holds its memory when nothing in it was worth killing: it stays as it
// is until the agent does something about it, and each message is a turn.
const thrashToldEvery = 10 * time.Minute

// thrashState is what watchThrash knows of one machine: the look it was
// first seen spent at, zero when it isn't, and when it was last told what
// holds its memory.
type thrashState struct {
	since agent.ThrashSample
	told  time.Time
}

// watchThrash acts on an agent that has been thrashing at its own limit for
// thrashFor: its largest process is killed, as the kernel's OOM killer would
// have, sooner, and it is told; or, when nothing it may kill holds enough to
// end it (agent.ThrashMinVictim), nothing is, and it is told what holds its
// memory instead, at most every thrashToldEvery. limit is its memory.max.
func (s *Server) watchThrash(ctx context.Context, a state.Agent, limit int64) {
	now, ok := s.thrash(a.Instance)
	act, stalled := s.thrashedFor(a.Instance, now, ok)
	if !act {
		return
	}
	s.mu.Lock()
	told := s.thrashing[a.Instance].told
	s.mu.Unlock()
	mayTell := told.IsZero() || now.At.Sub(told) >= thrashToldEvery
	k, err := s.killLargest(a.Instance, agent.ThrashMinVictim(limit))
	if err != nil {
		s.logOnce("thrash "+a.Instance, fmt.Sprintf("memory: %s is thrashing at its limit: %v", a.Ref(), err))
		return
	}
	held := fmt.Sprintf("%s that can't be given back with no swap (%s in its processes, %s in files in /t and /dev/shm, which are memory) of the %s it may have, and %s of file cache",
		agent.HumanBytes(now.Held), agent.HumanBytes(now.Anon), agent.HumanBytes(now.Shmem), agent.HumanBytes(limit), agent.HumanBytes(now.Cache))
	if k.Killed == nil {
		// Nothing worth killing: said in the log every time, and to the agent
		// now and then.
		what := fmt.Sprintf("its machine holds %s, stalled on memory %.0f%% of the last %s; nothing was killed, as no process AgentBox may kill holds %s or more, so killing one would free nothing that lasts. The largest: %s",
			held, stalled*100, thrashFor, agent.HumanBytes(agent.ThrashMinVictim(limit)), holderWords(k.Largest))
		s.logf("memory: %s is thrashing at its limit and nothing was killed: %s", a.Ref(), what)
		if !mayTell {
			return
		}
		s.mu.Lock()
		st := s.thrashing[a.Instance]
		st.told = now.At
		s.thrashing[a.Instance] = st
		s.mu.Unlock()
		text := "Your machine is out of memory and spending its time reclaiming rather than running: " + strings.Replace(what, "its machine holds", "it holds", 1) + ". " +
			"Free some: delete what you no longer need under /t and /dev/shm (`du -sh /t/* | sort -h`), stop servers, containers and watchers you left running, and run fewer workers at once."
		go func() {
			ctx := context.WithoutCancel(ctx)
			if _, err := s.tellUnlessRetired(ctx, a, text); err != nil {
				s.logf("memory: telling %s what holds its memory: %v", a.Ref(), err)
			}
			s.captureEvent(ctx, a.Project, a.Name, "memory_spent", map[string]any{
				"limit": limit, "held": now.Held, "anon": now.Anon, "shmem": now.Shmem, "cache": now.Cache,
			}, "")
		}()
		return
	}
	s.tellThrashKilled(ctx, a, *k.Killed, limit, true, fmt.Sprintf("your machine had held %s for %s,", held, thrashFor))
}

// thrashedFor takes a look, now, at the cgroup known as key, and says
// whether it has been thrashing for thrashFor, and the share of the time it
// was stalled; ok is false when it isn't there to look at.
func (s *Server) thrashedFor(key string, now agent.ThrashSample, ok bool) (act bool, stalled float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ok {
		delete(s.thrashing, key)
		return false, 0
	}
	st := s.thrashing[key]
	switch {
	case !now.Spent:
		st.since = agent.ThrashSample{}
	case st.since.At.IsZero():
		st.since = now
	}
	stalled = now.StalledShare(st.since)
	act = now.Spent && now.At.Sub(st.since.At) >= thrashFor && stalled >= agent.ThrashShare
	if act {
		st.since = agent.ThrashSample{}
	}
	s.thrashing[key] = st
	return act, stalled
}

// tellThrashKilled notes that v was killed in a's machine for thrashing at
// limit, its own or the one the agents share, and tells the agent why.
func (s *Server) tellThrashKilled(ctx context.Context, a state.Agent, v agent.OOMVictim, limit int64, own bool, why string) {
	s.noteKill(a.Instance, v, "thrash")
	s.countOOMKills(1)
	text := fmt.Sprintf("`%s` (pid %d, using %s) was killed for memory: %s "+
		"and was reading its programs back from the disk more than running them. "+
		killAdvice,
		v.Name, v.PID, agent.HumanBytes(v.RSS), why)
	s.logf("memory: %s: %s", a.Ref(), text)
	go func() {
		ctx := context.WithoutCancel(ctx)
		if _, err := s.tellUnlessRetired(ctx, a, text); err != nil {
			s.logf("memory: telling %s a process was killed: %v", a.Ref(), err)
		}
		s.captureEvent(ctx, a.Project, a.Name, "oom_kill", map[string]any{
			"kills": 1, "limit": limit, "own_limit": own, "thrashing": true,
			"process": v.Name, "pid": v.PID, "rss": v.RSS,
		}, "")
	}()
}

// holderWords names a machine's biggest processes for the log and its agent,
// saying which AgentBox never kills.
func holderWords(hs []agent.ThrashHolder) string {
	if len(hs) == 0 {
		return "no process holds any"
	}
	var out []string
	for _, h := range hs {
		w := fmt.Sprintf("`%s` (pid %d) %s", h.Name, h.PID, agent.HumanBytes(h.Anon))
		if h.Kept {
			w += ", which your chat needs"
		}
		out = append(out, w)
	}
	return strings.Join(out, "; ")
}

// agentMemoryShare is the share of the VM, in percent, one agent may have
// (agent.MemoryLimit): what the settings chose, or agent.DefaultAgentMemoryShare.
func (s *Server) agentMemoryShare(ctx context.Context) int {
	if v, err := s.store.Setting(ctx, state.SettingAgentMemoryShare); err == nil && v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return min(max(n, agent.MinAgentMemoryShare), agent.MaxAgentMemoryShare)
		}
	}
	return agent.DefaultAgentMemoryShare
}

// setAgentMemoryShare stores the share a settings request chooses, 0 going
// back to the default, and has running agents' memory.max follow at once:
// lowering it is how a runaway agent is stopped from taking the VM.
func (s *Server) setAgentMemoryShare(ctx context.Context, share int) error {
	value := ""
	if share != 0 {
		if share < agent.MinAgentMemoryShare || share > agent.MaxAgentMemoryShare {
			return fmt.Errorf("an agent's share of the VM's memory is from %d%% to %d%%; %d%% isn't",
				agent.MinAgentMemoryShare, agent.MaxAgentMemoryShare, share)
		}
		value = strconv.Itoa(share)
	}
	if err := s.store.SetSetting(ctx, state.SettingAgentMemoryShare, value); err != nil {
		return err
	}
	if s.pressureEvery > 0 {
		go s.watchMemory(s.background())
	}
	return nil
}

// logOnce logs msg under key, unless it was the last thing logged under it.
func (s *Server) logOnce(key, msg string) {
	s.mu.Lock()
	same := s.loggedOnce[key] == msg
	s.loggedOnce[key] = msg
	s.mu.Unlock()
	if !same {
		s.logf("%s", msg)
	}
}

// killCause is whose memory limit a kill was for: a cgroup nested in the
// machine (nestedPath, from the machine's cgroup, with nestedLimit), the
// machine's own memory.max (own, limit), every agent's together (shared,
// sharedLimit, of a VM of total), or none of them, the VM's.
type killCause struct {
	limit       int64
	own         bool
	nestedPath  string
	nestedLimit int64
	shared      bool
	sharedLimit int64
	total       int64
	// atCap is the VM's memory cap when it had grown all the way to it
	// (vmAtCap), 0 otherwise.
	atCap int64
	// node is set for a pool agent's machine, a runner pod: the Kubernetes
	// node that ran out, and what it has (nodeMemory, 0 unknown).
	node       string
	nodeMemory int64
	pool       bool
	// victim is the process killed when the caller knows it (a runner's
	// report); nil looks for it in this VM's kernel log.
	victim *agent.OOMVictim
}

// tellKilled tells an agent that n of its processes were killed for memory,
// for a nested cgroup's limit, its own memory.max, or the VM's, and records it.
func (s *Server) tellKilled(ctx context.Context, a state.Agent, n int64, k killCause) {
	var v agent.OOMVictim
	found := false
	if k.victim != nil {
		v, found = *k.victim, true
	} else if !k.pool {
		v, found = s.oomVictim(a.Instance)
	}
	what := "A process in your machine was"
	if n > 1 {
		what = fmt.Sprintf("%d processes in your machine were", n)
	}
	if found {
		what = fmt.Sprintf("`%s` (pid %d, using %s) was", v.Name, v.PID, agent.HumanBytes(v.RSS))
		if n > 1 {
			what = fmt.Sprintf("%d processes in your machine were, the last `%s` (pid %d, using %s),", n, v.Name, v.PID, agent.HumanBytes(v.RSS))
		}
	}
	var why string
	switch {
	case k.pool:
		node := "the Kubernetes node your machine runs on"
		if k.node != "" {
			node += " (" + k.node
			if k.nodeMemory > 0 {
				node += ", " + agent.HumanBytes(k.nodeMemory)
			}
			node += ")"
		}
		why = node + " ran out of memory, with every agent's machine on it together; the commands you run are what the OOM killer takes first, so the same command at the same size will likely be killed again"
	case k.nestedPath != "":
		why = fmt.Sprintf("it was in a cgroup inside your machine, /%s, whose memory limit is %s (a container started with --memory, or a systemd slice); your machine and the VM had memory to spare, so raise that limit or run it without one",
			k.nestedPath, agent.HumanBytes(k.nestedLimit))
	case k.own:
		why = fmt.Sprintf("your machine reached its limit of %s, all one agent can have in this VM", agent.HumanBytes(k.limit))
	case k.shared:
		why = fmt.Sprintf("every agent's machine together reached the limit they share, %s", agent.HumanBytes(k.sharedLimit))
		if k.total > 0 {
			why += fmt.Sprintf(" of this VM's %s", agent.HumanBytes(k.total))
		}
		why += ", which keeps the rest for AgentBox and the project chats; your machine was under its own"
	default:
		why = "the VM ran out of memory, with every agent's work together"
	}
	if k.atCap > 0 && k.nestedPath == "" && !k.own && !k.pool {
		// More for every agent comes from a bigger VM.
		why += fmt.Sprintf("; the VM is at its %s memory cap, which the user can raise with `agentbox vm resize --memory-cap` on their computer", agent.HumanBytes(k.atCap))
	}
	text := fmt.Sprintf("%s killed for memory: %s. "+
		killAdvice,
		what, why)
	s.logf("memory: %s: %s", a.Ref(), text)
	if _, err := s.tellUnlessRetired(ctx, a, text); err != nil {
		s.logf("memory: telling %s a process was killed: %v", a.Ref(), err)
	}
	cause := "vm"
	switch {
	case k.pool:
		cause = "node"
	case k.nestedPath != "":
		cause = "nested"
	case k.own:
		cause = "own"
	case k.shared:
		cause = "agents"
	}
	payload := map[string]any{"kills": n, "limit": k.limit, "own_limit": k.own && k.nestedPath == "", "cause": cause}
	if k.nestedPath != "" {
		payload["cgroup"], payload["cgroup_limit"] = k.nestedPath, k.nestedLimit
	}
	if cause == "agents" {
		payload["shared_limit"] = k.sharedLimit
	}
	if k.pool && k.node != "" {
		payload["node"] = k.node
	}
	if found {
		payload["process"], payload["pid"], payload["rss"] = v.Name, v.PID, v.RSS
	}
	s.captureEvent(ctx, a.Project, a.Name, "oom_kill", payload, "")
}
