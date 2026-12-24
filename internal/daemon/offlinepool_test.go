package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/agent"
	"agentbox/internal/agentrt"
	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/pool"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// awayHub is a pool's hub as a test has it: up, answering that the machine
// is connected; silent, as with no internet, where a request waits for as
// long as its caller does; or erring, where the hub can be reached but can't
// say how the machine is, and would still do as it's told.
type awayHub struct {
	mu      sync.Mutex
	silent  bool
	erring  bool
	changed []string // the requests that aren't reads
}

func (h *awayHub) set(silent, erring bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.silent, h.erring = silent, erring
}

func (h *awayHub) changes() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.changed)
}

func (h *awayHub) RoundTrip(req *http.Request) (*http.Response, error) {
	h.mu.Lock()
	silent, erring := h.silent, h.erring
	if req.Method != http.MethodGet {
		h.changed = append(h.changed, req.Method+" "+req.URL.Path)
	}
	h.mu.Unlock()
	if silent {
		<-req.Context().Done()
		return nil, &net.DNSError{Err: "i/o timeout", Name: req.URL.Hostname(), IsTimeout: true}
	}
	code, p := http.StatusOK, hubapi.PoolPlacement{ID: "plc_1", Status: hubapi.PoolConnected, ConnectedAt: time.Now().Add(-time.Hour)}
	switch {
	case req.Method == http.MethodDelete:
		p.Status = hubapi.PoolReleased
	case req.Method == http.MethodPost:
		p = hubapi.PoolPlacement{ID: "plc_2", Status: hubapi.PoolQueued}
	case erring && req.URL.Path != hubapi.PathHealth:
		code = http.StatusInternalServerError
	}
	b, err := json.Marshal(p)
	return &http.Response{StatusCode: code, Header: http.Header{}, Request: req, Body: io.NopCloser(strings.NewReader(string(b)))}, err
}

// newOfflinePoolTest is a daemon with p/a1 running here, and p/a2 on a pool
// whose hub is hub.
func newOfflinePoolTest(t *testing.T) (testDaemon, state.Agent, state.Agent, *awayHub) {
	t.Helper()
	d, local := newAutoStopIdleTest(t, "Running", time.Now().Add(-3*time.Hour))
	remote := state.Agent{
		Project: "p", Name: "a2", Instance: "ab-p-a2", AI: "claude",
		Branch: "agentbox/a2", Worktree: "/workspace/app", Status: state.AgentReady, CreatedAt: time.Now().Add(-3 * time.Hour),
	}
	hub := &awayHub{}
	remote = addPoolAgent(t, d, hub, remote)
	return d, local, remote, hub
}

// addPoolAgent adds a to d with a machine on a pool whose hub is hub.
func addPoolAgent(t *testing.T, d testDaemon, hub *awayHub, a state.Agent) state.Agent {
	t.Helper()
	rt := d.srv.pools
	host := strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-")) + strconv.FormatInt(time.Now().UnixNano(), 36) + ".invalid"
	if err := pool.Save(rt.PoolsFile, pool.Config{Name: "team", Hub: "https://" + host, Token: hubapi.PoolTokenPrefix + "t"}); err != nil {
		t.Fatal(err)
	}
	rt.Clients = func(c pool.Config) *pool.Client {
		return &pool.Client{Pool: c, HTTP: &http.Client{Transport: hub}, NoMux: true, ProbeEvery: 2 * time.Millisecond}
	}
	rt.StatusFor = -1
	a.Placement, a.PoolPlacement = "pool:team", "plc_1"
	if err := d.srv.store.AddAgent(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	rt.Add(a.Instance, pool.Machine{Pool: "team", Placement: "plc_1"})
	return a
}

// With no internet, what the app asks of a project with a pool agent answers
// at once, its local agents as ever and the pool's as last known, marked.
func TestOfflinePoolHoldsNothingUp(t *testing.T) {
	t.Parallel()
	d, local, remote, hub := newOfflinePoolTest(t)
	ctx := context.Background()
	if agents, err := d.client.Agents(ctx, ""); err != nil || len(agents) != 2 || agents[1].Unreachable || agents[1].State != "running" {
		t.Fatalf("with the hub up: %+v, %v", agents, err)
	}
	for _, a := range []state.Agent{local, remote} {
		d.srv.recordAgentFinished(ctx, a, "done")
	}
	hub.set(true, false)
	d.srv.pools.ListWait = 20 * time.Millisecond

	check := func(what string, states map[string]string, unreachable map[string]bool) {
		t.Helper()
		if states["p/a1"] != "running" || unreachable["p/a1"] {
			t.Errorf("%s: the local agent is %q, unreachable %v", what, states["p/a1"], unreachable["p/a1"])
		}
		if states["p/a2"] != "running" || !unreachable["p/a2"] {
			t.Errorf("%s: the pool agent is %q, unreachable %v; want its last state, marked", what, states["p/a2"], unreachable["p/a2"])
		}
	}
	for _, c := range []struct {
		name string
		ask  func() error
	}{
		{"agents", func() error {
			agents, err := d.client.Agents(ctx, "")
			states, away := map[string]string{}, map[string]bool{}
			for _, a := range agents {
				states[a.Ref], away[a.Ref] = a.State, a.Unreachable
			}
			check("agents", states, away)
			return err
		}},
		{"fleet", func() error {
			fleet, err := d.client.Fleet(ctx, "p")
			states, away := map[string]string{}, map[string]bool{}
			for _, a := range fleet.Agents {
				states[a.Ref], away[a.Ref] = a.State, a.Unreachable
			}
			check("fleet", states, away)
			return err
		}},
		{"memory", func() error {
			u, err := d.srv.manager(nil).MemoryUsage(ctx)
			if len(u.Agents) != 2 {
				t.Errorf("memory has %d agents, want both", len(u.Agents))
			}
			return err
		}},
		{"cpu", func() error {
			u, err := d.srv.manager(nil).CPUUsage(ctx, time.Millisecond)
			if len(u.Agents) != 2 {
				t.Errorf("cpu has %d agents, want both", len(u.Agents))
			}
			return err
		}},
		{"usage", func() error {
			_, u, err := d.srv.manager(nil).Usage(ctx, time.Millisecond)
			if len(u) != 2 {
				t.Errorf("usage has %d agents, want both", len(u))
			}
			return err
		}},
		{"review", func() error {
			agents, err := d.srv.store.Agents(ctx, "p")
			if err != nil {
				return err
			}
			p, err := d.srv.store.Project(ctx, "p")
			if n := len(d.srv.liveWork(ctx, p, agents, true, false)); n != 2 {
				t.Errorf("the review reads %d agents, want both", n)
			}
			return err
		}},
		{"runners", func() error {
			out, err := d.srv.agentRunners(ctx, remote)
			for _, r := range out.Runners {
				if r.Missing {
					t.Errorf("%s is said to be missing from a machine that didn't answer", r.Tool)
				}
			}
			return err
		}},
	} {
		start := time.Now()
		if err := c.ask(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		// Generous, for a busy machine: a wait for the hub is its caller's,
		// for good.
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%s took %s with the hub away", c.name, took)
		}
	}
}

// Nothing that acts on agents' states takes a pool agent whose hub can't say
// for one that is idle, stopped or gone. The hub here would end the machine
// if asked, and is asked nothing of the kind, while the local agent, as idle,
// is stopped.
func TestUnreachablePoolAgentIsLeftAlone(t *testing.T) {
	t.Parallel()
	d, _, remote, hub := newOfflinePoolTest(t)
	ctx := context.Background()
	s := d.srv
	if _, err := d.client.Agents(ctx, ""); err != nil { // its state is known
		t.Fatal(err)
	}
	s.idleCgroups = &fakeIdleCgroups{}
	setAutoStopIdle(t, d, true, 2*time.Hour)
	for _, flag := range []string{state.SettingIdleReclaim, state.SettingRemoveStopped} {
		if err := s.store.SetFlag(ctx, flag, true); err != nil {
			t.Fatal(err)
		}
	}
	s.setOutcome(remote, api.AgentOutcomeDone, "")
	hub.set(false, true)

	later := time.Now().Add(1000 * time.Hour)
	s.stepIdleReclaim(ctx, later)
	s.stopIdleAgents(ctx, later)
	s.removeStoppedMachines(ctx, later)
	if res := s.removeStopped(ctx, []string{remote.Ref()}, later, 1); len(res.Removed) != 0 {
		t.Errorf("removed %v as stopped", res.Removed)
	}
	for _, how := range []string{api.RetireStop, api.RetireDestroy} {
		res, err := d.client.Retire(ctx, "p", api.RetireRequest{How: how, Agents: []string{remote.Name}, Force: true})
		if err != nil || len(res.Retired) != 0 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Reason, "can't be reached") {
			t.Errorf("retire with %s = %+v, %v; want it skipped, its pool unreachable", how, res, err)
		}
	}
	if retired, err := s.stopReviewed(ctx, remote, "work"); retired || err != nil {
		t.Errorf("stopReviewed = %v, %v; want it left", retired, err)
	}
	if _, err := s.manager(nil).Start(ctx, remote); !isUnreachable(err) {
		t.Errorf("Start = %v, want it refused, not placed again", err)
	}
	if got := hub.changes(); len(got) != 0 {
		t.Errorf("the hub was asked for %q", got)
	}
	if a, err := s.store.Agent(ctx, "p", remote.Name); err != nil || a.PoolPlacement != "plc_1" || a.Status != state.AgentReady {
		t.Errorf("the agent is %+v, %v; want it as it was", a, err)
	}
	if !s.holdsPlace(ctx, mustStatus(t, d, remote)) {
		t.Error("it holds no place in the queue: another agent would start for it")
	}
	if got := instanceStatus(t, d); got != "Stopped" {
		t.Errorf("the local agent is %q, want it stopped: these passes did nothing at all", got)
	}
}

// onLog is a daemon's log that calls itself with each line.
type onLog func(line string)

func (f onLog) Write(p []byte) (int, error) { f(string(p)); return len(p), nil }

// Automatic cleanup leaves a finished pool agent whose hub couldn't say how
// it is, even when the hub is back by the time the agent would be destroyed,
// which nothing after the pass's own look at it would stop. With the hub
// answering from the start, the same pass removes the same agent.
func TestCleanupLeavesAnUnreachablePoolAgent(t *testing.T) {
	t.Parallel()
	hub := &awayHub{}
	d := startTestDaemon(t, t.TempDir(), statefulIncus, testConfig{log: onLog(func(line string) {
		if strings.Contains(line, "removing hello-stack/a1: ") {
			hub.set(false, false) // back, just before the destroy
		}
	})})
	ctx := context.Background()
	root := testutil.FixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: root}); err != nil {
		t.Fatal(err)
	}
	repo, err := gitrepo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	base, err := repo.ResolveCommit("main")
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, root, "branch", "agentbox/a1", base)
	now := time.Now()
	hub.set(false, true)
	a := addPoolAgent(t, d, hub, state.Agent{
		Project: "hello-stack", Name: "a1", Instance: "ab-hello-stack-a1", AI: "claude", Interface: state.InterfaceChat,
		Branch: "agentbox/a1", BaseRef: "main", BaseCommit: base, Worktree: "/workspace/app",
		Status: state.AgentReady, CreatedAt: now.Add(-72 * time.Hour),
	})
	finished := now.Add(-48 * time.Hour)
	data, err := json.Marshal(api.AgentEvent{Agent: a.Name, Kind: api.AgentFinished, At: finished})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.AddAgentEvent(ctx, state.AgentEvent{ID: "a1-finished", Project: a.Project, Agent: a.Name, CreatedAt: finished, Data: data}); err != nil {
		t.Fatal(err)
	}

	d.srv.removeFinishedAgents(ctx, now)
	if got := hub.changes(); len(got) != 0 {
		t.Errorf("the hub was asked for %q", got)
	}
	if got, err := d.srv.store.Agent(ctx, a.Project, a.Name); err != nil || got.PoolPlacement != "plc_1" {
		t.Fatalf("the agent is %+v, %v; want it as it was", got, err)
	}

	hub.set(false, false)
	d.srv.removeFinishedAgents(ctx, now)
	if _, err := d.srv.store.Agent(ctx, a.Project, a.Name); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("with its hub answering it is still there (%v): the pass above had another reason to keep it", err)
	}
	if len(hub.changes()) == 0 {
		t.Error("it was removed without ending its machine")
	}
}

func isUnreachable(err error) bool { return errors.Is(err, agentrt.ErrUnreachable) }

// mustStatus is a's status as the daemon lists it.
func mustStatus(t *testing.T, d testDaemon, a state.Agent) agent.Status {
	t.Helper()
	list, err := d.srv.manager(nil).List(context.Background(), a.Project)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range list {
		if st.Name == a.Name {
			return st
		}
	}
	t.Fatalf("%s isn't listed", a.Ref())
	return agent.Status{}
}
