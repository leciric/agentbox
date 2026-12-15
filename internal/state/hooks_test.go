package state

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHooks(t *testing.T) {
	s := openSearchStore(t)
	ctx := context.Background()
	now := time.UnixMilli(time.Now().UnixMilli())
	h := Hook{ID: "h1", Project: "p", Name: "ticket", Event: HookBeforeCreate, Connector: "linear", Tool: "create_issue",
		Arguments: `{"title":"{{title}}"}`, Required: true, Timeout: 20 * time.Second, CreatedBy: "lead", CreatedAt: now, UpdatedAt: now}
	if err := s.AddHook(ctx, h); err != nil {
		t.Fatal(err)
	}
	if err := s.AddHook(ctx, Hook{ID: "h2", Project: "p", Name: "ticket", Event: HookAfterRetire, CreatedAt: now, UpdatedAt: now}); !errors.Is(err, ErrExists) {
		t.Errorf("a second hook named ticket: %v", err)
	}
	if err := s.AddHook(ctx, Hook{ID: "h2", Project: "p", Name: "close", Event: HookAfterRetire, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Hook(ctx, "p", "ticket")
	if err != nil || got.ID != "h1" || !got.Required || got.Timeout != 20*time.Second || got.Arguments != h.Arguments {
		t.Fatalf("by name: %+v, %v", got, err)
	}
	if _, err := s.Hook(ctx, "other", "h1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("another project's hook: %v", err)
	}
	if list, _ := s.Hooks(ctx, "p", HookAfterRetire); len(list) != 1 || list[0].ID != "h2" {
		t.Errorf("after_retire hooks = %+v", list)
	}
	got.Name = "close"
	if err := s.UpdateHook(ctx, got); !errors.Is(err, ErrExists) {
		t.Errorf("renamed onto close: %v", err)
	}

	for _, r := range []HookRun{
		{Project: "p", Hook: "h1", HookName: "ticket", Event: HookBeforeCreate, Agent: "agent-01", OK: true, Result: "LIN-1", At: now},
		{Project: "p", Hook: "h1", HookName: "ticket", Event: HookBeforeCreate, Agent: "agent-02", Error: "down", At: now},
		{Project: "p", Hook: "h1", HookName: "ticket", Event: HookBeforeCreate, Agent: "agent-sample", Test: true, OK: true, At: now},
	} {
		if _, err := s.AddHookRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if runs, _ := s.AgentHookRuns(ctx, "p", "agent-01", HookBeforeCreate); len(runs) != 1 || runs[0].Result != "LIN-1" {
		t.Errorf("agent-01's runs = %+v", runs)
	}
	if runs, _ := s.AgentHookRuns(ctx, "p", "agent-sample", HookBeforeCreate); len(runs) != 0 {
		t.Errorf("a test counted as an agent's run: %+v", runs)
	}
	last, _ := s.LastHookRuns(ctx, "p")
	if last["h1"].Agent != "agent-sample" || len(last) != 1 {
		t.Errorf("last runs = %+v", last)
	}
	runs, failed, err := s.HookRunCounts(ctx, "p")
	if err != nil || runs["h1"] != 2 || failed["h1"] != 1 {
		t.Errorf("counts = %v %v %v", runs, failed, err)
	}

	if err := s.DeleteHook(ctx, "p", "h1"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHook(ctx, "p", "h1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting it again: %v", err)
	}
	// Its runs stay: an agent's after_retire hooks still read them.
	if runs, _ := s.AgentHookRuns(ctx, "p", "agent-01", HookBeforeCreate); len(runs) != 1 {
		t.Errorf("agent-01's runs after deleting the hook = %+v", runs)
	}
}

// An after_retire run is claimed once per agent and hook, pending until it
// is finished; pending runs are listed for a restart and counted nowhere else.
func TestHookRunClaims(t *testing.T) {
	s := openSearchStore(t)
	ctx := context.Background()
	now := time.UnixMilli(time.Now().UnixMilli())
	claim := HookRun{Project: "p", Hook: "h2", HookName: "close", Event: HookAfterRetire, Agent: "agent-01", At: now, Pending: `{"how":"stop"}`}
	id, claimed, err := s.ClaimHookRun(ctx, claim)
	if err != nil || !claimed || id == 0 {
		t.Fatalf("first claim = %d, %v, %v", id, claimed, err)
	}
	if _, claimed, err := s.ClaimHookRun(ctx, claim); err != nil || claimed {
		t.Errorf("second claim of a pending run = %v, %v; want refused", claimed, err)
	}
	other := claim
	other.Agent = "agent-02"
	id2, claimed, err := s.ClaimHookRun(ctx, other)
	if err != nil || !claimed {
		t.Fatalf("another agent's claim = %v, %v", claimed, err)
	}
	if _, _, err := s.ClaimHookRun(ctx, HookRun{Project: "p", Hook: "h2", Agent: "agent-03"}); err == nil {
		t.Error("a claim with nothing pending was taken")
	}
	// A test run of the hook claims nothing for its sample.
	if _, err := s.AddHookRun(ctx, HookRun{Project: "p", Hook: "h2", HookName: "close", Event: HookAfterRetire, Agent: "agent-04", Test: true, OK: true, At: now}); err != nil {
		t.Fatal(err)
	}
	if _, claimed, _ := s.ClaimHookRun(ctx, HookRun{Project: "p", Hook: "h2", HookName: "close", Event: HookAfterRetire, Agent: "agent-04", At: now, Pending: "{}"}); !claimed {
		t.Error("a test run kept the agent's real run from being claimed")
	}

	if runs, _ := s.AgentHookRuns(ctx, "p", "agent-01", HookAfterRetire); len(runs) != 0 {
		t.Errorf("a pending run read as the agent's: %+v", runs)
	}
	if runs, failed, _ := s.HookRunCounts(ctx, "p"); runs["h2"] != 0 || failed["h2"] != 0 {
		t.Errorf("pending runs counted: %v, %v", runs, failed)
	}
	if last, _ := s.LastHookRuns(ctx, "p"); last["h2"].Test != true {
		t.Errorf("last run = %+v; want the test, not a pending one", last["h2"])
	}

	if err := s.StartHookRun(ctx, id2); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingHookRuns(ctx)
	if err != nil || len(pending) != 3 || pending[0].ID != id || pending[0].Started || !pending[1].Started || pending[0].Pending != `{"how":"stop"}` {
		t.Fatalf("pending = %+v, %v", pending, err)
	}

	done := HookRun{ID: id, HookName: "close", OK: true, Arguments: `{"q":1}`, Result: "closed", At: now, Duration: time.Second}
	if err := s.FinishHookRun(ctx, done); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishHookRun(ctx, HookRun{ID: 999}); !errors.Is(err, ErrNotFound) {
		t.Errorf("finishing a run that isn't there: %v", err)
	}
	if runs, _ := s.AgentHookRuns(ctx, "p", "agent-01", HookAfterRetire); len(runs) != 1 || !runs[0].OK || runs[0].Result != "closed" || runs[0].Pending != "" || runs[0].Duration != time.Second {
		t.Errorf("finished run = %+v", runs)
	}
	if pending, _ := s.PendingHookRuns(ctx); len(pending) != 2 {
		t.Errorf("pending after one finished = %+v", pending)
	}
	if _, claimed, _ := s.ClaimHookRun(ctx, claim); claimed {
		t.Error("a finished run was claimed again")
	}
	if runs, _, _ := s.HookRunCounts(ctx, "p"); runs["h2"] != 1 {
		t.Errorf("counts after finishing = %v", runs)
	}
}
