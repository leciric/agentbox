package state_test

import (
	"context"
	"testing"

	"agentbox/internal/state"
)

func readOf(t *testing.T, st *state.Store) state.ChatRead {
	t.Helper()
	r, _, err := st.ChatRead(context.Background(), "p", "a")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func advance(t *testing.T, st *state.Store, item string, at, epoch int64) bool {
	t.Helper()
	moved, err := st.AdvanceChatRead(context.Background(), state.ChatRead{Project: "p", Agent: "a", Item: item, Position: at, Epoch: epoch})
	if err != nil {
		t.Fatal(err)
	}
	return moved
}

// TestChatReadOnlyMovesForward: a late write from another device moves nothing
// back, and marking unread does, past which only a write that knows of it goes.
func TestChatReadOnlyMovesForward(t *testing.T) {
	t.Parallel()
	st := openStore(t)
	ctx := context.Background()
	if _, known, err := st.ChatRead(ctx, "p", "a"); err != nil || known {
		t.Fatalf("a chat never read has a position (%v)", err)
	}
	if !advance(t, st, "i5", 5, 0) || advance(t, st, "i3", 3, 0) || advance(t, st, "i5", 5, 0) {
		t.Fatal("want 5 to move it, then neither 3 nor 5 again")
	}
	if r := readOf(t, st); r.Item != "i5" || r.Position != 5 {
		t.Fatalf("read to %+v, want i5", r)
	}

	if err := st.MarkChatUnread(ctx, state.ChatRead{Project: "p", Agent: "a", Item: "i1", Position: 1, Marked: "i2"}); err != nil {
		t.Fatal(err)
	}
	r := readOf(t, st)
	if r.Item != "i1" || r.Position != 1 || r.Marked != "i2" || r.Epoch != 1 {
		t.Fatalf("marked unread: %+v", r)
	}
	if marked, err := st.ChatsMarkedUnread(ctx); err != nil || len(marked) != 1 || marked[0].Agent != "a" {
		t.Fatalf("ChatsMarkedUnread() = %+v, %v", marked, err)
	}
	// On its way from another device since before the mark.
	if advance(t, st, "i6", 6, 0) {
		t.Fatal("a write from before the mark moved it")
	}
	if !advance(t, st, "i4", 4, 1) {
		t.Fatal("reading on after the mark moved nothing")
	}
	if r := readOf(t, st); r.Position != 4 || r.Marked != "" {
		t.Fatalf("read on: %+v, want 4 with no mark", r)
	}
	if err := st.ForgetChatReads(ctx); err != nil {
		t.Fatal(err)
	}
	if _, known, _ := st.ChatRead(ctx, "p", "a"); known {
		t.Fatal("a position is left after ForgetChatReads")
	}
}

// TestChatReadFollowsItsChat: a cleared chat has nothing read, a rollback
// leaves the position on what is left, and neither makes one.
func TestChatReadFollowsItsChat(t *testing.T) {
	t.Parallel()
	st := openStore(t)
	ctx := context.Background()
	fill := func() {
		t.Helper()
		var items []state.ChatItem
		for i, id := range []string{"i0", "i1", "i2", "i3"} {
			items = append(items, state.ChatItem{ID: id, Position: int64(i), Data: []byte(`{}`)})
		}
		if err := st.SaveChatItems(ctx, "p", "a", items); err != nil {
			t.Fatal(err)
		}
	}
	fill()
	if err := st.TruncateChatItems(ctx, "p", "a", 4); err != nil {
		t.Fatal(err)
	}
	if _, known, _ := st.ChatRead(ctx, "p", "a"); known {
		t.Fatal("a rollback gave a chat a position")
	}
	advance(t, st, "i3", 3, 0)
	if err := st.TruncateChatItems(ctx, "p", "a", 2); err != nil {
		t.Fatal(err)
	}
	if r := readOf(t, st); r.Item != "i1" || r.Position != 1 || r.Epoch != 1 {
		t.Fatalf("rolled back to i1: %+v", r)
	}
	fill()
	if err := st.MarkChatUnread(ctx, state.ChatRead{Project: "p", Agent: "a", Item: "i1", Position: 1, Marked: "i2"}); err != nil {
		t.Fatal(err)
	}
	if err := st.TruncateChatItems(ctx, "p", "a", 2); err != nil {
		t.Fatal(err)
	}
	if r := readOf(t, st); r.Item != "i1" || r.Marked != "" {
		t.Fatalf("the marked item was rolled back: %+v", r)
	}
	if err := st.ClearChat(ctx, "p", "a"); err != nil {
		t.Fatal(err)
	}
	if r := readOf(t, st); r.Item != "" || r.Position != -1 || !advance(t, st, "n0", 0, r.Epoch) {
		t.Fatalf("cleared: %+v, want nothing read", r)
	}
}
