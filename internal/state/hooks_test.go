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
