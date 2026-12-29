package state_test

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"testing"
	"time"

	"agentbox/internal/state"
)

// leaveQueued adds a queued agent with a position of its own: its row, and
// one in agent_queue beside it.
func leaveQueued(t *testing.T, s *state.Store, project, name string, position int) {
	t.Helper()
	ctx := context.Background()
	a := state.Agent{Project: project, Name: name, Instance: "ab-" + project + "-" + name, AI: "none",
		Branch: "agentbox/" + name, Status: state.AgentQueued, CreatedAt: time.Now()}
	if err := s.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO agent_queue (project, name, position, request, queued_at) VALUES (?, ?, ?, ?, ?)`,
		project, name, position, `{"n":"`+name+`"}`, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
}

func TestQueue(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	if err := s.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	leaveQueued(t, s, "p", "a", 2)
	leaveQueued(t, s, "p", "b", 5)
	leaveQueued(t, s, "p", "c", 9)
	q, err := s.Queue(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(q) != 3 || q[0].Name != "a" || q[0].Position != 1 || q[2].Position != 3 || string(q[1].Request) != `{"n":"b"}` {
		t.Fatalf("queue = %+v", q)
	}

	// Starting one takes it out of line, once.
	a := state.Agent{Project: "p", Name: "b", Instance: "ab-p-b", AI: "none", Branch: "agentbox/b", Worktree: "/w/b"}
	if err := s.StartQueued(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.StartQueued(ctx, a); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("starting it twice: %v, want ErrNotFound", err)
	}
	got, err := s.Agent(ctx, "p", "b")
	if err != nil || got.Status != state.AgentCreating || got.Worktree != "/w/b" {
		t.Errorf("started agent = %+v, %v", got, err)
	}
	// Removing one takes its place in line with it.
	if err := s.RemoveAgent(ctx, "p", "a"); err != nil {
		t.Fatal(err)
	}
	if q, _ := s.Queue(ctx, "p"); len(q) != 1 || q[0].Name != "c" {
		t.Errorf("queue after starting b and removing a: %+v, want c", q)
	}
}

func TestEnqueue(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	if err := s.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		a := state.Agent{Project: "p", Name: name, Instance: "ab-p-" + name, AI: "none", Status: state.AgentQueued, CreatedAt: time.Now()}
		if err := s.Enqueue(ctx, a, []byte(`{"n":"`+name+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Enqueue(ctx, state.Agent{Project: "p", Name: "c", Status: state.AgentReady}, nil); err == nil {
		t.Error("a ready agent joined the queue")
	}
	q, err := s.Queue(ctx, "p")
	if err != nil || len(q) != 2 || q[0].Name != "a" || q[1].Position != 2 {
		t.Fatalf("queue = %+v, %v", q, err)
	}
	if err := s.SetQueuedRequest(ctx, "p", "b", []byte(`{"x":1}`)); err != nil {
		t.Fatal(err)
	}
	if req, err := s.QueuedRequest(ctx, "p", "b"); err != nil || string(req) != `{"x":1}` {
		t.Errorf("request = %s, %v", req, err)
	}
	if _, err := s.QueuedRequest(ctx, "p", "zz"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("request of nobody: %v", err)
	}
}

func TestMaxRunning(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	if err := s.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.EffectiveMaxRunning(ctx, "p"); err != nil || n != state.DefaultMaxRunning {
		t.Fatalf("default = %d, %v", n, err)
	}
	if err := s.SetMaxRunning(ctx, 0); err == nil {
		t.Error("0 at once was taken for the installation")
	}
	if err := s.SetMaxRunning(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.EffectiveMaxRunning(ctx, "p"); n != 5 {
		t.Errorf("following the installation: %d, want 5", n)
	}
	if err := s.SetProjectMaxRunning(ctx, "p", 1); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.EffectiveMaxRunning(ctx, "p"); n != 1 {
		t.Errorf("the project's own: %d, want 1", n)
	}
	if err := s.SetProjectMaxRunning(ctx, "p", state.MaxMaxRunning+1); err == nil {
		t.Error("too many at once was taken")
	}
	if err := s.SetProjectMaxRunning(ctx, "nope", 1); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
	if err := s.SetSetting(ctx, state.SettingMaxRunning, "lots"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.MaxRunning(ctx); n != state.DefaultMaxRunning {
		t.Errorf("garbage setting = %d", n)
	}
}

// What the projects list shows besides the projects themselves is what each
// project says of itself.
func TestProjectListings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "state.db"))
	for _, name := range []string{"web", "api"} {
		if err := s.AddProject(ctx, state.Project{Name: name, Root: "/src/" + name}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetProjectMaxRunning(ctx, "web", 7); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPRSteering(ctx, "web", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.ChooseProjectIcon(ctx, "api", "emoji", "🐦", nil, "", time.UnixMilli(1234)); err != nil {
		t.Fatal(err)
	}
	want := map[string]state.ProjectListing{"web": {MaxRunning: 7, PRSteering: true}, "api": {IconVersion: 1234}}
	if got, err := s.ProjectListings(ctx, ""); err != nil || !maps.Equal(got, want) {
		t.Errorf("ProjectListings() = %+v, %v; want %+v", got, err, want)
	}
	delete(want, "api")
	if got, err := s.ProjectListings(ctx, "web"); err != nil || !maps.Equal(got, want) {
		t.Errorf(`ProjectListings("web") = %+v, %v; want %+v`, got, err, want)
	}
}
