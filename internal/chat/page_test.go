package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// storeConversation saves items as a conversation the chat reads on load.
func storeConversation(t *testing.T, store *state.Store, a state.Agent, items []api.ChatItem) {
	t.Helper()
	rows := make([]state.ChatItem, 0, len(items))
	for i, it := range items {
		data, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, state.ChatItem{ID: it.ID, Position: int64(i), Data: data})
	}
	if err := store.SaveChatItems(context.Background(), a.Project, a.Name, rows); err != nil {
		t.Fatal(err)
	}
}

// longConversation is n settled turns, each of a message, two tool calls, a
// subagent with its own work, and an answer.
func longConversation(n int) []api.ChatItem {
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var items []api.ChatItem
	add := func(it api.ChatItem) {
		at = at.Add(time.Second)
		it.CreatedAt, it.UpdatedAt = at, at
		items = append(items, it)
	}
	for i := range n {
		turn := fmt.Sprintf("u%d", i)
		add(api.ChatItem{ID: turn, Turn: turn, Kind: "user", Text: "do it", Result: &api.ChatTurnResult{State: "done", EndedAt: at}})
		add(api.ChatItem{ID: turn + "-t1", Turn: turn, Kind: "tool", Tool: &api.ChatTool{CallID: turn + "-c1", Status: "completed"}})
		add(api.ChatItem{ID: turn + "-sub", Turn: turn, Kind: "subagent", Subagent: &api.ChatSubagent{State: "done"}})
		add(api.ChatItem{ID: turn + "-sub-said", Turn: turn, Kind: "assistant", Parent: turn + "-sub", Text: "found it"})
		add(api.ChatItem{ID: turn + "-t2", Turn: turn, Kind: "tool", Tool: &api.ChatTool{CallID: turn + "-c2", Status: "completed"}})
		add(api.ChatItem{ID: turn + "-said", Turn: turn, Kind: "assistant", Text: "done"})
	}
	return items
}

func ids(items []api.ChatItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func TestPagesWalkBackThroughTheWholeConversation(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	all := longConversation(25)
	storeConversation(t, store, testAgent, all)
	m := &Manager{Store: store}

	whole, err := m.Thread(testAgent)
	if err != nil {
		t.Fatal(err)
	}
	if len(whole.Items) != len(all) || whole.Older {
		t.Fatalf("Thread() = %d items, older %v; want all %d and nothing older", len(whole.Items), whole.Older, len(all))
	}

	latest, err := m.Page(testAgent, "", 6)
	if err != nil {
		t.Fatal(err)
	}
	// Six messages are three turns of a message and an answer; the
	// subagent's words are under its card, and don't count.
	if got, want := ids(latest.Items), ids(all[len(all)-18:]); !slices.Equal(got, want) {
		t.Fatalf("the latest page = %v, want %v", got, want)
	}
	if !latest.Older || latest.Seq != whole.Seq || latest.Session.State != whole.Session.State {
		t.Errorf("the latest page: older %v, seq %d, session %q; want older, and the thread's seq and session", latest.Older, latest.Seq, latest.Session.State)
	}

	// Walking back a page at a time gets every item once, in order.
	got := latest.Items
	pages := 1
	for page := latest; page.Older; pages++ {
		page, err = m.Page(testAgent, page.Items[0].ID, 6)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 0 || page.Items[0].Kind != "user" {
			t.Fatalf("page %d doesn't start at a turn: %v", pages+1, ids(page.Items))
		}
		got = append(page.Items, got...)
	}
	if !slices.Equal(ids(got), ids(all)) {
		t.Errorf("the pages together = %v, want the conversation %v", ids(got), ids(all))
	}
	if pages != 9 {
		t.Errorf("25 turns came in %d pages of 3, want 9", pages)
	}

	// Without a limit, before is everything before it.
	head, err := m.Page(testAgent, "u2", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids(head.Items), ids(all[:12])) || head.Older {
		t.Errorf("Page(before u2) = %v, older %v; want the first two turns and nothing older", ids(head.Items), head.Older)
	}

	// An item the conversation doesn't have, because it was cleared, is an
	// empty page.
	gone, err := m.Page(testAgent, "nowhere", 6)
	if err != nil || len(gone.Items) != 0 || gone.Older {
		t.Errorf("Page(before an unknown item) = %v, older %v, %v; want an empty page", ids(gone.Items), gone.Older, err)
	}
}

// Reading a chat again from the oldest item the app holds gives it everything
// since, however many messages arrived meanwhile: the latest page of the same
// size would push the oldest it shows out, and they'd vanish from its screen.
func TestRereadKeepsEverythingFromTheOldestItemHeld(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	all := longConversation(25)
	storeConversation(t, store, testAgent, all)
	m := &Manager{Store: store}

	// The app held the chat from u19 on, and turns landed since it last read it.
	got, err := m.Reread(testAgent, "u19", 6)
	if err != nil {
		t.Fatal(err)
	}
	if want := ids(all[19*6:]); !slices.Equal(ids(got.Items), want) || !got.Older {
		t.Errorf("Reread(from u19, 6) = %v, older %v; want %v, older", ids(got.Items), got.Older, want)
	}
	// From an item inside a turn, it starts at the turn.
	if got, _ := m.Reread(testAgent, "u19-t2", 6); got.Items[0].ID != "u19" {
		t.Errorf("Reread(from u19-t2) starts at %s, want its turn, u19", got.Items[0].ID)
	}
	// A from within the latest page changes nothing.
	latest, _ := m.Page(testAgent, "", 6)
	if got, _ := m.Reread(testAgent, "u24", 6); !slices.Equal(ids(got.Items), ids(latest.Items)) {
		t.Errorf("Reread(from u24, 6) = %v, want the latest page %v", ids(got.Items), ids(latest.Items))
	}
	// A from the conversation doesn't have — it was cleared — is the latest page.
	if got, _ := m.Reread(testAgent, "nowhere", 6); !slices.Equal(ids(got.Items), ids(latest.Items)) {
		t.Errorf("Reread(from an unknown item) = %v, want the latest page %v", ids(got.Items), ids(latest.Items))
	}
}

// A page never splits a turn, however much work the turn did, and what the
// app doesn't show doesn't count towards it.
func TestAPageHoldsWholeTurnsOfShownMessages(t *testing.T) {
	t.Parallel()
	item := func(id, kind string) *api.ChatItem { return &api.ChatItem{ID: id, Kind: kind} }
	items := []*api.ChatItem{item("u0", "user"), item("a0", "assistant")}
	items = append(items, item("u1", "user"))
	for i := range 200 {
		items = append(items, item(fmt.Sprintf("t%d", i), "tool"))
	}
	items = append(items, item("a1", "assistant"))
	// A lead's turns for its agents' notices are hidden, both halves.
	notice := item("n", "user")
	notice.Hidden = true
	hiddenSaid := item("n-said", "assistant")
	hiddenSaid.Hidden = true
	items = append(items, notice, hiddenSaid)

	start, end := pageOf(items, "", 1)
	if start != 2 || end != len(items) {
		t.Errorf("pageOf(limit 1) = [%d:%d], want the whole last shown turn [2:%d]", start, end, len(items))
	}
	if start, end := pageOf(items, "u1", 5); start != 0 || end != 2 {
		t.Errorf("pageOf(before u1) = [%d:%d], want [0:2]", start, end)
	}
	// An aside counts: it is a message you sent, into the running turn.
	items = append(items, &api.ChatItem{ID: "x", Kind: "aside"})
	if start, _ := pageOf(items, "", 1); items[start].ID != "n" {
		t.Errorf("the page for one message starts at %s, want the turn the aside joined, n", items[start].ID)
	}
}

// A search finds an answer still streaming in, which the conversation holds
// and hasn't stored yet.
func TestSearchFindsWhatIsNotStoredYet(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	storeConversation(t, store, testAgent, longConversation(2))
	m := &Manager{Store: store}
	c, err := m.conversation(testAgent)
	if err != nil {
		t.Fatal(err)
	}
	it := c.add("assistant", "u1")
	it.Text, it.Streaming = "Deployed to staging", true
	c.mu.Unlock()

	found, err := m.Search(context.Background(), testAgent, "STAGING", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Hits) != 1 || found.Hits[0].ID != it.ID || found.Hits[0].Agent != testAgent.Ref() {
		t.Fatalf("Search(staging) = %+v, want the unsaved answer", found)
	}
	if found, _ := m.Search(context.Background(), testAgent, "found it", nil, 0); len(found.Hits) != 0 {
		t.Errorf("a subagent's message was found: %+v", found.Hits)
	}
	if found, _ := m.Search(context.Background(), testAgent, "done", nil, 0); len(found.Hits) != 2 {
		t.Errorf("Search(done) = %d hits, want the two answers", len(found.Hits))
	}
}

// A search result opens the chat around it: a few messages on each side, in
// whole turns, and pages forward from there reach the end, every item once.
func TestAroundAnItemPagesBothWays(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	all := longConversation(25)
	storeConversation(t, store, testAgent, all)
	m := &Manager{Store: store}

	// u10's answer, with two messages each side: u9's answer and u10's
	// message before it (from u9's turn on), u11's two after it (through
	// u11's turn).
	around, err := m.Around(testAgent, "u10-said", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ids(around.Items), ids(all[9*6:12*6]); !slices.Equal(got, want) {
		t.Fatalf("Around(u10-said, 2) = %v, want %v", got, want)
	}
	if !around.Older || !around.Newer {
		t.Errorf("Around(u10-said, 2): older %v, newer %v; want both", around.Older, around.Newer)
	}

	// Paging forward ends at the conversation's end, with nothing newer.
	got := around.Items
	for page := around; page.Newer; {
		page, err = m.PageAfter(testAgent, page.Items[len(page.Items)-1].ID, 4)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 0 || page.Items[0].Kind != "user" {
			t.Fatalf("a page forward doesn't start at a turn: %v", ids(page.Items))
		}
		got = append(got, page.Items...)
	}
	if want := ids(all[9*6:]); !slices.Equal(ids(got), want) {
		t.Errorf("forward from u9 = %v, want %v", ids(got), want)
	}

	// At the ends there is nothing older, or nothing newer.
	first, err := m.Around(testAgent, "u0", 2)
	if err != nil || first.Older || !first.Newer || !slices.Equal(ids(first.Items), ids(all[:2*6])) {
		t.Errorf("Around(u0, 2) = %v, older %v, newer %v, %v; want the first two turns and newer only", ids(first.Items), first.Older, first.Newer, err)
	}
	last, err := m.Around(testAgent, "u24-said", 2)
	if err != nil || !last.Older || last.Newer || !slices.Equal(ids(last.Items), ids(all[23*6:])) {
		t.Errorf("Around(u24-said, 2) = %v, older %v, newer %v, %v; want the last two turns and older only", ids(last.Items), last.Older, last.Newer, err)
	}
	// The latest page has nothing newer.
	if latest, err := m.Page(testAgent, "", 4); err != nil || latest.Newer {
		t.Errorf("the latest page: newer %v, %v", latest.Newer, err)
	}

	// An item the conversation doesn't have is an empty page either way.
	for name, read := range map[string]func() (api.ChatThread, error){
		"Around":    func() (api.ChatThread, error) { return m.Around(testAgent, "nowhere", 2) },
		"PageAfter": func() (api.ChatThread, error) { return m.PageAfter(testAgent, "nowhere", 2) },
	} {
		if page, err := read(); err != nil || len(page.Items) != 0 || page.Older || page.Newer {
			t.Errorf("%s(an unknown item) = %v, older %v, newer %v, %v; want an empty page", name, ids(page.Items), page.Older, page.Newer, err)
		}
	}
}

// Items is the whole conversation, sharing what is big and nothing that a
// running turn changes in place.
func TestItemsAreTheWholeConversationToRead(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	all := longConversation(3)
	storeConversation(t, store, testAgent, all)
	m := &Manager{Store: store}
	items, err := m.Items(testAgent)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids(items), ids(all)) {
		t.Fatalf("Items() = %v, want %v", ids(items), ids(all))
	}
	items[1].Tool.Status, items[2].Subagent.State, items[5].Text = "changed", "changed", "changed"
	again, err := m.Items(testAgent)
	if err != nil {
		t.Fatal(err)
	}
	if again[1].Tool.Status != "completed" || again[2].Subagent.State != "done" || again[5].Text != "done" {
		t.Error("changing what Items returned changed the conversation")
	}
}
