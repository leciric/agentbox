package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

func runningAgents(names ...string) string {
	var out []string
	for _, n := range names {
		out = append(out, `{"name":"ab-hello-stack-`+n+`","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}}`)
	}
	return "[" + strings.Join(out, ",") + "]"
}

// createWait makes an agent and waits for its job, returning the agent the
// job ended with.
func createWait(t *testing.T, d testDaemon, req api.CreateAgentRequest) (api.Job, api.Agent) {
	t.Helper()
	ctx := context.Background()
	req.Project, req.AI = "hello-stack", "none"
	job, err := d.client.CreateAgent(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	var j api.Job
	waitFor(t, req.Name+"'s create to end", func() bool {
		j, err = d.client.Job(ctx, job.ID)
		return err == nil && j.Done()
	})
	var a api.Agent
	_ = json.Unmarshal(j.Result, &a)
	return j, a
}

// turnQueue turns the agent queue and the overlap check on or off; it is off
// unless turned on.
func turnQueue(t *testing.T, d testDaemon, on bool) {
	t.Helper()
	got, err := d.client.UpdateSettings(context.Background(), api.UpdateSettingsRequest{AgentQueue: &on})
	if err != nil || got.AgentQueue != on {
		t.Fatalf("agent queue = %v, %v; want %v", got.AgentQueue, err, on)
	}
}

// Off, as it starts, the number holds nothing back; turning it off lets
// whatever is queued start.
func TestQueueOffStartsEveryCreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgents("agent-01", "agent-02", "agent-03", "agent-04")})
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	if s, err := d.client.Settings(ctx); err != nil || s.AgentQueue {
		t.Fatalf("agent queue = %v, %v; want off by default", s.AgentQueue, err)
	}
	one := 1
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{MaxRunning: &one}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"agent-01", "agent-02"} {
		if j, a := createWait(t, d, api.CreateAgentRequest{Name: n}); j.Kind != "create" || j.Status != api.JobSucceeded {
			t.Fatalf("%s's create = %+v (%+v); want it started with the queue off", n, j, a)
		}
	}

	turnQueue(t, d, true)
	if j, _ := createWait(t, d, api.CreateAgentRequest{Name: "agent-03"}); j.Kind != "queue" {
		t.Fatalf("with the queue on, third create = %+v; want it queued", j)
	}
	turnQueue(t, d, false)
	waitFor(t, "agent-03 to leave the queue once it is off", func() bool {
		a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-03")
		return err == nil && a.Status != state.AgentQueued
	})
}

// Beyond the project's number, a create queues its agent, which starts by
// itself once a running one stops.
func TestCreateQueuesBeyondMaxRunning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgents("agent-01", "agent-02", "agent-03", "agent-04")})
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	turnQueue(t, d, true)
	one := 1
	p, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{MaxRunning: &one})
	if err != nil || p.MaxRunning != 1 || p.MaxRunningNow != 1 {
		t.Fatalf("project = %d/%d, %v", p.MaxRunning, p.MaxRunningNow, err)
	}

	if j, a := createWait(t, d, api.CreateAgentRequest{Name: "agent-01"}); j.Kind != "create" || j.Status != api.JobSucceeded {
		t.Fatalf("first create = %+v (%+v)", j, a)
	}
	j, a := createWait(t, d, api.CreateAgentRequest{Name: "agent-02", Title: "Second"})
	if j.Kind != "queue" || a.State != state.AgentQueued || a.QueuePosition != 1 || !strings.Contains(a.Waiting, "1 of 1") {
		t.Fatalf("second create = %+v, agent %+v; want it queued, #1, for room", j, a)
	}
	// Its name and branch are its own already.
	got, err := d.srv.store.Agent(ctx, "hello-stack", "agent-02")
	if err != nil || got.Status != state.AgentQueued || got.Branch == "" || got.Title != "Second" {
		t.Fatalf("queued row = %+v, %v", got, err)
	}
	// And a third waits behind it.
	if _, a := createWait(t, d, api.CreateAgentRequest{Name: "agent-03"}); a.QueuePosition != 2 {
		t.Errorf("third = %+v, want #2", a)
	}

	// agent-01 stops: agent-02 starts, and agent-03 is next.
	d.setInstances(t, runningAgents("agent-02", "agent-03"))
	d.srv.admitQueued(ctx)
	waitFor(t, "agent-02 to leave the queue", func() bool {
		a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-02")
		return err == nil && a.Status != state.AgentQueued
	})
	q, err := d.srv.store.Queue(ctx, "hello-stack")
	if err != nil || len(q) != 1 || q[0].Name != "agent-03" {
		t.Fatalf("queue = %+v, %v", q, err)
	}

	// Starting a queued agent by hand starts it past the number.
	if _, err := d.client.AgentAction(ctx, "hello-stack/agent-03", "start"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "agent-03 to leave the queue", func() bool {
		a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-03")
		return err == nil && a.Status != state.AgentQueued
	})
}

// A task naming files a running agent changes waits behind that agent,
// unless the create says to ignore it; an agent with room otherwise goes past.
func TestCreateWaitsForOverlappingFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgents("agent-01", "agent-02", "agent-03", "agent-04")})
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	turnQueue(t, d, true)
	ten := 10
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{MaxRunning: &ten}); err != nil {
		t.Fatal(err)
	}
	createWait(t, d, api.CreateAgentRequest{Name: "agent-01"})
	a1, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(a1.Worktree, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a1.Worktree, "api", "routes.go"), []byte("package api\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, a := createWait(t, d, api.CreateAgentRequest{Name: "agent-02", Task: "Add a /health route in `api/routes.go`."})
	if a.State != state.AgentQueued || !strings.Contains(a.Waiting, "agent-01") || !strings.Contains(a.Waiting, "api/routes.go") {
		t.Fatalf("overlapping create = %+v; want it queued behind agent-01", a)
	}
	// One that names other files starts, though agent-02 is queued.
	if j, _ := createWait(t, d, api.CreateAgentRequest{Name: "agent-03", Task: "Fix web/index.html"}); j.Kind != "create" {
		t.Errorf("unrelated create = %+v, want it made", j)
	}
	// With the flag, an overlapping one starts too.
	if j, _ := createWait(t, d, api.CreateAgentRequest{Name: "agent-04", Task: "Also api/routes.go", IgnoreOverlap: true}); j.Kind != "create" {
		t.Errorf("create ignoring overlap = %+v, want it made", j)
	}
	// And the lead lets the queued one go.
	lead := leadClient(t, d)
	got, err := lead.LetQueuedOverlap(ctx, "agent-02")
	if err != nil {
		t.Fatal(err)
	}
	if got.State == state.AgentQueued && strings.Contains(got.Waiting, "api/routes.go") {
		t.Errorf("after let overlap: %+v", got)
	}
}

func leadClient(t *testing.T, d testDaemon) *api.Client {
	t.Helper()
	if err := d.srv.serveLeadAPI("hello-stack"); err != nil {
		t.Fatal(err)
	}
	return api.NewClient(d.srv.leadSocketPath("hello-stack"))
}

// Two agents that changed the same file each show the other, and the
// project's chat hears of it once.
func TestOverlapScan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgents("agent-01", "agent-02", "agent-03", "agent-04")})
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	turnQueue(t, d, true)
	createWait(t, d, api.CreateAgentRequest{Name: "agent-01"})
	createWait(t, d, api.CreateAgentRequest{Name: "agent-02"})
	for _, n := range []string{"agent-01", "agent-02", "agent-01"} {
		a, err := d.srv.store.Agent(ctx, "hello-stack", n)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(a.Worktree, "shared.txt"), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(a.Worktree, n+".txt"), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d.srv.overlapScan(ctx, "hello-stack")
	d.srv.overlapScan(ctx, "hello-stack")
	agents, err := d.client.Agents(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if a.Name != "agent-01" && a.Name != "agent-02" {
			continue
		}
		if len(a.Overlaps) != 1 || !slices.Equal(a.Overlaps[0].Files, []string{"shared.txt"}) {
			t.Errorf("%s's overlaps = %+v", a.Name, a.Overlaps)
		}
	}
	d.srv.queue.mu.Lock()
	told := len(d.srv.queue.told)
	d.srv.queue.mu.Unlock()
	if told != 1 {
		t.Errorf("told %d overlaps, want 1", told)
	}
}

func TestTaskPaths(t *testing.T) {
	t.Parallel()
	got := taskPaths("Fix `internal/daemon/queue.go:42`, the desktop/src/ folder and README.md, e.g. see https://x.io/a/b. Version 1.2 and 3/4.")
	want := []string{"internal/daemon/queue.go", "desktop/src/", "README.md"}
	if !slices.Equal(got, want) {
		t.Errorf("taskPaths = %q, want %q", got, want)
	}
	changed := []string{"README.md", "desktop/src/a.ts", "docs/README.md", "internal/daemon/queue.go", "other.go"}
	if m := pathsMatching(want, changed); !slices.Equal(m, []string{"README.md", "desktop/src/a.ts", "docs/README.md", "internal/daemon/queue.go"}) {
		t.Errorf("pathsMatching = %q", m)
	}
	if fileList([]string{"a", "b", "c", "d"}, 2) != "a, b and 2 more" {
		t.Error(fileList([]string{"a", "b", "c", "d"}, 2))
	}
}
