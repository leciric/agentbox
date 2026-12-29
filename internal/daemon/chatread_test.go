package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// nextRead is the next EventChatRead already published, or false.
func nextRead(t *testing.T, events <-chan api.Event) (api.ChatRead, bool) {
	t.Helper()
	for {
		select {
		case ev := <-events:
			if ev.Type != api.EventChatRead {
				continue
			}
			var r api.ChatRead
			if err := json.Unmarshal(ev.Data, &r); err != nil {
				t.Fatal(err)
			}
			return r, true
		default:
			return api.ChatRead{}, false
		}
	}
}

// TestChatRead: off by default, when nothing is kept or said; on, the
// position goes forward only, "Mark as unread from here" takes it back, and
// each move is an event. An agent's chat and a session's are kept apart.
func TestChatRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	addAgent(t, d, repo, "hello-stack", "agent-01", "Reminders page")
	const ref = "hello-stack/agent-01"
	var rows []state.ChatItem
	for i, kind := range []string{"user", "assistant", "tool", "assistant", "assistant", "notice"} {
		id := fmt.Sprintf("i%d", i)
		it := api.ChatItem{ID: id, Turn: "i0", Kind: kind, Text: "Text", CreatedAt: time.Now()}
		if kind == "notice" {
			// Its group is on no list any more, so its card isn't drawn: never unread.
			it.Group = "left"
		}
		if kind == "user" {
			it.Result = &api.ChatTurnResult{State: "completed", EndedAt: time.Now()}
		}
		data, _ := json.Marshal(it)
		rows = append(rows, state.ChatItem{ID: id, Position: int64(i), Data: data})
	}
	if err := d.srv.store.SaveChatItems(ctx, "hello-stack", "agent-01", rows); err != nil {
		t.Fatal(err)
	}
	events, stop := d.srv.events.subscribe()
	defer stop()
	read := func(item string, epoch int64) api.ChatRead {
		t.Helper()
		r, err := d.client.ReadChat(ctx, ref, api.ReadChatRequest{Item: item, Epoch: epoch})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	if s, err := d.client.Settings(ctx); err != nil || s.ChatReadMarker {
		t.Fatalf("on by default (%v)", err)
	}
	if r := read("i1", 0); r.On || r.Known {
		t.Fatalf("reading with it off = %+v", r)
	}
	if r, err := d.client.UnreadChat(ctx, ref, "i1"); err != nil || r.On {
		t.Fatalf("marking unread with it off = %+v, %v", r, err)
	}
	if _, known, _ := d.srv.store.ChatRead(ctx, "hello-stack", "agent-01"); known {
		t.Fatal("a position was kept with the setting off")
	}
	if r, ok := nextRead(t, events); ok {
		t.Fatalf("said %+v with the setting off", r)
	}

	on, off := true, false
	if s, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{ChatReadMarker: &on}); err != nil || !s.ChatReadMarker {
		t.Fatalf("turning it on: %+v, %v", s.ChatReadMarker, err)
	}
	start, err := d.client.ChatRead(ctx, ref)
	if err != nil || !start.On || start.Known || start.Unread != 0 || start.End != "i5" {
		t.Fatalf("a chat with no position = %+v, %v; want none unread", start, err)
	}
	if r := read("i1", start.Epoch); r.Item != "i1" || r.First != "i3" || r.Unread != 2 {
		t.Fatalf("read to i1 = %+v, want 2 unread from i3", r)
	}
	if r, ok := nextRead(t, events); !ok || r.Agent != ref || r.Item != "i1" {
		t.Fatalf("event %+v, %v; want %s read to i1", r, ok, ref)
	}
	if r := read("i0", start.Epoch); r.Item != "i1" {
		t.Fatalf("a late write moved it back: %+v", r)
	}
	if r := read("gone", start.Epoch); r.Item != "i1" {
		t.Fatalf("an item that is gone moved it: %+v", r)
	}
	if r, ok := nextRead(t, events); ok {
		t.Fatalf("said %+v when nothing moved", r)
	}
	if r := read("i4", start.Epoch); r.Unread != 0 || r.First != "" {
		t.Fatalf("read to the end = %+v", r)
	}
	nextRead(t, events)
	// Whoever moved it hung up: the others are told all the same.
	gone, hangUp := context.WithCancel(ctx)
	hangUp()
	a, err := d.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.answerChatRead(httptest.NewRecorder(), httptest.NewRequestWithContext(gone, "PUT", "/", nil), a, true); err != nil {
		t.Fatal(err)
	}
	if r, ok := nextRead(t, events); !ok || r.Item != "i4" {
		t.Fatalf("event %+v, %v; want read to i4", r, ok)
	}
	marked, err := d.client.UnreadChat(ctx, ref, "i3")
	if err != nil || marked.Item != "i2" || marked.Marked != "i3" || marked.First != "i3" || marked.Unread != 2 || marked.Epoch == 0 {
		t.Fatalf("UnreadChat(i3) = %+v, %v", marked, err)
	}
	if u, err := d.client.ChatsUnread(ctx); err != nil || len(u.Marked) != 1 || u.Marked[0] != ref {
		t.Fatalf("ChatsUnread() = %+v, %v", u, err)
	}
	if r := read("i4", start.Epoch); r.Item != "i2" {
		t.Fatalf("a write from before the mark undid it: %+v", r)
	}
	if r := read("i4", marked.Epoch); r.Item != "i4" || r.Marked != "" {
		t.Fatalf("reading on after the mark = %+v", r)
	}
	if r, err := d.client.ChatRead(ctx, "hello-stack/lead"); err != nil || r.Known {
		t.Fatalf("the project's chat = %+v, %v; want its own position", r, err)
	}
	if _, err := d.client.UnreadChat(ctx, ref, "gone"); !api.IsNotFound(err) {
		t.Fatalf("marking an item that is gone: %v", err)
	}

	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{ChatReadMarker: &off}); err != nil {
		t.Fatal(err)
	}
	if _, known, _ := d.srv.store.ChatRead(ctx, "hello-stack", "agent-01"); known {
		t.Fatal("turning it off kept a position")
	}
}
