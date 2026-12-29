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

// markerStore is a store with the setting on, and the epoch chats start at.
func markerStore(t *testing.T) (*state.Store, int64) {
	t.Helper()
	st := openStore(t)
	setMarker(t, st, true)
	return st, readOf(t, st).Epoch
}

func setMarker(t *testing.T, st *state.Store, on bool) {
	t.Helper()
	if changed, err := st.SetChatReadMarker(context.Background(), on); err != nil || !changed {
		t.Fatalf("SetChatReadMarker(%v) = %v, %v; want it changed", on, changed, err)
	}
}

func mark(t *testing.T, st *state.Store, item string, at int64, marked string) {
	t.Helper()
	ok, err := st.MarkChatUnread(context.Background(), state.ChatRead{Project: "p", Agent: "a", Item: item, Position: at, Marked: marked})
	if err != nil || !ok {
		t.Fatalf("MarkChatUnread(%s) = %v, %v", marked, ok, err)
	}
}

func fillChat(t *testing.T, st *state.Store) {
	t.Helper()
	var items []state.ChatItem
	for i, id := range []string{"i0", "i1", "i2", "i3"} {
		items = append(items, state.ChatItem{ID: id, Position: int64(i), Data: []byte(`{}`)})
	}
	if err := st.SaveChatItems(context.Background(), "p", "a", items); err != nil {
		t.Fatal(err)
	}
}

// TestChatReadOnlyMovesForward: a late write from another device moves nothing
// back, and marking unread does, past which only a write that knows of it goes.
func TestChatReadOnlyMovesForward(t *testing.T) {
	t.Parallel()
	st, e := markerStore(t)
	ctx := context.Background()
	if _, known, err := st.ChatRead(ctx, "p", "a"); err != nil || known {
		t.Fatalf("a chat never read has a position (%v)", err)
	}
	if !advance(t, st, "i5", 5, e) || advance(t, st, "i3", 3, e) || advance(t, st, "i5", 5, e) {
		t.Fatal("want 5 to move it, then neither 3 nor 5 again")
	}
	if r := readOf(t, st); r.Item != "i5" || r.Position != 5 {
		t.Fatalf("read to %+v, want i5", r)
	}

	mark(t, st, "i1", 1, "i2")
	r := readOf(t, st)
	if r.Item != "i1" || r.Position != 1 || r.Marked != "i2" || r.Epoch != e+1 {
		t.Fatalf("marked unread: %+v", r)
	}
	if marked, err := st.ChatsMarkedUnread(ctx); err != nil || len(marked) != 1 || marked[0].Agent != "a" {
		t.Fatalf("ChatsMarkedUnread() = %+v, %v", marked, err)
	}
	// On its way from another device since before the mark.
	if advance(t, st, "i6", 6, e) {
		t.Fatal("a write from before the mark moved it")
	}
	if !advance(t, st, "i4", 4, e+1) {
		t.Fatal("reading on after the mark moved nothing")
	}
	if r := readOf(t, st); r.Position != 4 || r.Marked != "" {
		t.Fatalf("read on: %+v, want 4 with no mark", r)
	}
}

// TestChatReadFollowsItsChat: a cleared chat has nothing read, a rollback
// leaves the position on what is left, and neither makes one.
func TestChatReadFollowsItsChat(t *testing.T) {
	t.Parallel()
	st, e := markerStore(t)
	ctx := context.Background()
	fillChat(t, st)
	if err := st.TruncateChatItems(ctx, "p", "a", 4); err != nil {
		t.Fatal(err)
	}
	if _, known, _ := st.ChatRead(ctx, "p", "a"); known {
		t.Fatal("a rollback gave a chat a position")
	}
	if !advance(t, st, "i3", 3, e+1) {
		t.Fatal("reading on after the rollback moved nothing")
	}
	if err := st.TruncateChatItems(ctx, "p", "a", 2); err != nil {
		t.Fatal(err)
	}
	if r := readOf(t, st); r.Item != "i1" || r.Position != 1 || r.Epoch != e+2 {
		t.Fatalf("rolled back to i1: %+v", r)
	}
	fillChat(t, st)
	mark(t, st, "i1", 1, "i2")
	if err := st.TruncateChatItems(ctx, "p", "a", 3); err != nil {
		t.Fatal(err)
	}
	if r := readOf(t, st); r.Item != "i1" || r.Marked != "i2" {
		t.Fatalf("the marked item is still there: %+v", r)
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

// TestChatReadLateWrites: what a device said before the chat was cleared or
// rolled back, or the setting turned off and on, moves nothing after it,
// whether or not the chat had a position.
func TestChatReadLateWrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	toggle := func(t *testing.T, st *state.Store) {
		setMarker(t, st, false)
		setMarker(t, st, true)
	}
	for name, back := range map[string]func(*testing.T, *state.Store){
		"clear": func(t *testing.T, st *state.Store) {
			if err := st.ClearChat(ctx, "p", "a"); err != nil {
				t.Fatal(err)
			}
		},
		"rollback": func(t *testing.T, st *state.Store) {
			if err := st.TruncateChatItems(ctx, "p", "a", 3); err != nil {
				t.Fatal(err)
			}
		},
		"off and on": toggle,
	} {
		for had, before := range map[string]func(*testing.T, *state.Store){
			"no position":         func(*testing.T, *state.Store) {},
			"one before the cut":  func(t *testing.T, st *state.Store) { advance(t, st, "i0", 0, readOf(t, st).Epoch) },
			"one marked unread":   func(t *testing.T, st *state.Store) { mark(t, st, "i0", 0, "i1") },
			"none since a toggle": toggle,
		} {
			t.Run(name+", "+had, func(t *testing.T) {
				t.Parallel()
				st, _ := markerStore(t)
				fillChat(t, st)
				before(t, st)
				was := readOf(t, st)
				back(t, st)
				now := readOf(t, st)
				if now.Epoch <= was.Epoch {
					t.Fatalf("epoch %d, then %d; want it to go up", was.Epoch, now.Epoch)
				}
				if advance(t, st, "i3", 3, was.Epoch) {
					t.Fatalf("a write from before moved it: %+v", readOf(t, st))
				}
				if name == "off and on" {
					// The mark made since keeps a number of its own too.
					mark(t, st, "i0", 0, "i1")
					if advance(t, st, "i3", 3, was.Epoch) {
						t.Fatal("a write from before moved the new mark")
					}
				}
			})
		}
	}
}

// TestChatReadMarkerOff: with the setting off nothing is written, whatever a
// handler read before it was turned off, and turning it off again is no change.
func TestChatReadMarkerOff(t *testing.T) {
	t.Parallel()
	st := openStore(t)
	ctx := context.Background()
	fillChat(t, st)
	nothing := func(when string) {
		t.Helper()
		if advance(t, st, "i1", 1, readOf(t, st).Epoch) {
			t.Fatalf("%s: a read was kept", when)
		}
		if ok, err := st.MarkChatUnread(ctx, state.ChatRead{Project: "p", Agent: "a", Position: -1, Marked: "i0"}); err != nil || ok {
			t.Fatalf("%s: marked unread (%v)", when, err)
		}
		epoch := readOf(t, st).Epoch
		if err := st.TruncateChatItems(ctx, "p", "a", 3); err != nil {
			t.Fatal(err)
		}
		if err := st.ClearChat(ctx, "p", "a"); err != nil {
			t.Fatal(err)
		}
		if r, known, err := st.ChatRead(ctx, "p", "a"); err != nil || known || r.Epoch != epoch {
			t.Fatalf("%s: %+v, %v, %v; want no row", when, r, known, err)
		}
	}
	if changed, err := st.SetChatReadMarker(ctx, false); err != nil || changed {
		t.Fatalf("turning it off when it never was on = %v, %v", changed, err)
	}
	if _, stored, err := st.SettingValue(ctx, state.SettingChatReadMarker); err != nil || stored {
		t.Fatalf("that was stored (%v)", err)
	}
	nothing("never on")
	setMarker(t, st, true)
	if changed, err := st.SetChatReadMarker(ctx, true); err != nil || changed {
		t.Fatalf("turning it on twice = %v, %v", changed, err)
	}
	fillChat(t, st)
	mark(t, st, "i0", 0, "i1")
	setMarker(t, st, false)
	if _, known, _ := st.ChatRead(ctx, "p", "a"); known {
		t.Fatal("turning it off kept a position")
	}
	nothing("turned off")
}

// TestSetChatReadMarkerIsAllOrNothing: a reset that fails leaves the setting
// as it was, so that trying again does it.
func TestSetChatReadMarkerIsAllOrNothing(t *testing.T) {
	t.Parallel()
	st, e := markerStore(t)
	ctx := context.Background()
	advance(t, st, "i1", 1, e)
	if _, err := st.DB().ExecContext(ctx, `CREATE TRIGGER refuse BEFORE DELETE ON chat_reads BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetChatReadMarker(ctx, false); err == nil {
		t.Fatal("want the refusal")
	}
	if on, err := st.Flag(ctx, state.SettingChatReadMarker); err != nil || !on || readOf(t, st).Item != "i1" {
		t.Fatalf("half done: on %v, read %+v (%v)", on, readOf(t, st), err)
	}
	if _, err := st.DB().ExecContext(ctx, `DROP TRIGGER refuse`); err != nil {
		t.Fatal(err)
	}
	setMarker(t, st, false)
}

// TestTruncateChatItemsIsAllOrNothing: the items stay when how far they are
// read can't be moved.
func TestTruncateChatItemsIsAllOrNothing(t *testing.T) {
	t.Parallel()
	st, e := markerStore(t)
	ctx := context.Background()
	fillChat(t, st)
	advance(t, st, "i3", 3, e)
	if _, err := st.DB().ExecContext(ctx, `CREATE TRIGGER refuse BEFORE UPDATE ON chat_reads BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	if err := st.TruncateChatItems(ctx, "p", "a", 1); err == nil {
		t.Fatal("want the refusal")
	}
	if items, err := st.ChatItems(ctx, "p", "a"); err != nil || len(items) != 4 {
		t.Fatalf("%d items left (%v), want all 4", len(items), err)
	}
}
