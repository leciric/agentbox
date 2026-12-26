package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A daemon starting finds the pool chats the last one left running in their
// runners: one whose agent holds another placement now went with the old
// one, and is forgotten; one whose runner it can't reach is given up on,
// its conversation settled as after any restart — the turn failed, for
// continueTurns to carry on — rather than left looking as if it ran.
func TestPoolChatsAfterARestart(t *testing.T) {
	reattachWait = 10 * time.Millisecond
	reattachUnreachable = 50 * time.Millisecond
	d, _, _ := newPoolLostTest(t)
	ctx := context.Background()
	working := state.Agent{
		Project: "p", Name: "c1", Instance: "ab-p-c1", AI: "claude", Placement: "pool:team", PoolPlacement: "plc_1",
		Branch: "agentbox/c1", Status: state.AgentReady, CreatedAt: time.Now(),
	}
	if err := d.srv.store.AddAgent(ctx, working); err != nil {
		t.Fatal(err)
	}
	moved := state.Agent{
		Project: "p", Name: "a2", Instance: "ab-p-a2", AI: "claude", Placement: "pool:team", PoolPlacement: "plc_new",
		Branch: "agentbox/a2", Status: state.AgentReady, CreatedAt: time.Now(),
	}
	if err := d.srv.store.AddAgent(ctx, moved); err != nil {
		t.Fatal(err)
	}
	for _, c := range []state.PoolChat{
		{Project: "p", Agent: "c1", Placement: "plc_1", ExecID: "x1", OutputAt: 10, UpdatedAt: time.Now()},
		{Project: "p", Agent: "a2", Placement: "plc_old", ExecID: "x2", UpdatedAt: time.Now()},
	} {
		if err := d.srv.store.SavePoolChat(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	// c1's turn was running when the last daemon stopped.
	turn, _ := json.Marshal(api.ChatItem{ID: "u1", Kind: "user", Turn: "u1", Text: "build it", CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err := d.srv.store.SaveChatItems(ctx, "p", "c1", []state.ChatItem{{ID: "u1", Position: 1, Data: turn}}); err != nil {
		t.Fatal(err)
	}

	expected := d.srv.expectPoolChats(ctx)
	if len(expected) != 1 || expected[0].Name != "c1" {
		t.Fatalf("expected %v, want c1 alone", expected)
	}
	if _, err := d.srv.store.PoolChat(ctx, "p", "a2"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("the chat of a placement that is over is still kept: %v", err)
	}
	// Read meanwhile, the turn is still open.
	th, err := d.srv.chat.Thread(expected[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(th.Items) == 0 || th.Items[0].Result != nil {
		t.Fatalf("before the reattach, the turn reads %+v", th.Items)
	}
	// No hub answers for its pool: given up.
	if adopted := d.srv.reattachPoolChats(ctx, expected); len(adopted) != 0 {
		t.Fatalf("adopted %v", adopted)
	}
	if _, err := d.srv.store.PoolChat(ctx, "p", "c1"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("a chat given up on is still kept: %v", err)
	}
	th, err = d.srv.chat.Thread(expected[0])
	if err != nil {
		t.Fatal(err)
	}
	if r := th.Items[0].Result; r == nil || r.State != "failed" {
		t.Fatalf("given up on, the turn reads %+v", r)
	}
}
