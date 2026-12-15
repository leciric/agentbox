package state_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentbox/internal/state"
)

// A pool agent's detached chat is kept by agent: a new adapter replaces the
// old, its offset moves only for the adapter it belongs to, and ending an
// adapter that was replaced leaves the new one.
func TestPoolChats(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	now := time.Now()
	if _, err := st.PoolChat(ctx, "p", "agent-01"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("none yet = %v", err)
	}
	for _, id := range []string{"x1", "x2"} {
		if err := st.SavePoolChat(ctx, state.PoolChat{Project: "p", Agent: "agent-01", Placement: "plc_1", ExecID: id, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetPoolChatOutput(ctx, "p", "agent-01", "x1", 99, now); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPoolChatOutput(ctx, "p", "agent-01", "x2", 1234, now); err != nil {
		t.Fatal(err)
	}
	got, err := st.PoolChat(ctx, "p", "agent-01")
	if err != nil || got.ExecID != "x2" || got.OutputAt != 1234 || got.Placement != "plc_1" {
		t.Fatalf("PoolChat = %+v, %v", got, err)
	}
	if err := st.EndPoolChat(ctx, "p", "agent-01", "x1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PoolChat(ctx, "p", "agent-01"); err != nil {
		t.Fatalf("ending the replaced adapter ended the new one: %v", err)
	}
	if err := st.EndPoolChat(ctx, "p", "agent-01", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PoolChat(ctx, "p", "agent-01"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("after ending it = %v", err)
	}
}
