package chat

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

// agentTask is an agent's chat as most are: one task, then n tool calls of
// work with an answer now and then, each call with the end of its output and
// an edit's diff, as the chat keeps them (maxOutput, maxDiffText).
func agentTask(n int) []api.ChatItem {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var items []api.ChatItem
	add := func(it api.ChatItem) {
		at = at.Add(time.Second)
		it.Turn, it.CreatedAt, it.UpdatedAt = "u0", at, at
		items = append(items, it)
	}
	add(api.ChatItem{ID: "u0", Kind: "user", Text: "fix the bug"})
	for i := range n {
		if i%10 == 0 {
			add(api.ChatItem{ID: fmt.Sprintf("th%d", i), Kind: "thought", Text: strings.Repeat("thinking ", 200)})
		}
		tool := &api.ChatTool{CallID: fmt.Sprintf("c%d", i), Title: "go test ./...", Kind: "execute", Status: "completed", Command: "go test ./...", Output: strings.Repeat("ok  \tagentbox/internal/x\t0.1s\n", 300)[:maxOutput]}
		if i%4 == 0 {
			tool = &api.ChatTool{CallID: fmt.Sprintf("c%d", i), Title: "Edit chat.go", Kind: "edit", Status: "completed", Paths: []string{"chat.go"}, Diffs: []api.ChatDiff{{Path: "chat.go", OldText: strings.Repeat("old line\n", 2000), NewText: strings.Repeat("new line\n", 2000)}}}
		}
		add(api.ChatItem{ID: fmt.Sprintf("t%d", i), Kind: "tool", Tool: tool})
		if i%25 == 24 {
			add(api.ChatItem{ID: fmt.Sprintf("a%d", i), Kind: "assistant", Text: "Done with that part."})
		}
	}
	return items
}

// A phone's page of an agent's chat is its newest items, not the whole turn
// a page of messages goes back to, and small: what it doesn't show is left
// out, and read whole with Item.
func TestALeanPageIsTheNewestItemsLeftSmall(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	all := agentTask(1000)
	storeConversation(t, store, testAgent, all)
	m := &Manager{Store: store}

	whole, err := m.Page(testAgent, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	lean, err := m.LeanPage(testAgent, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(lean.Items) != leanItems || !lean.Older {
		t.Fatalf("LeanPage(20) holds %d items, older %v; want the newest %d, older", len(lean.Items), lean.Older, leanItems)
	}
	held, _ := m.Page(testAgent, "", 0)
	if want := ids(held.Items[len(held.Items)-leanItems:]); !slices.Equal(ids(lean.Items), want) {
		t.Errorf("LeanPage(20) = %v…, want the newest items %v…", ids(lean.Items)[:3], want[:3])
	}
	wholeSize, leanSize := len(mustJSON(t, whole)), len(mustJSON(t, lean))
	t.Logf("the newest page of a 1000-call task: %d bytes whole, %d lean", wholeSize, leanSize)
	if leanSize > 64<<10 || leanSize*20 > wholeSize {
		t.Errorf("a lean page is %d bytes, against %d whole; want it under 64 KiB and a twentieth", leanSize, wholeSize)
	}
	for _, it := range lean.Items {
		if it.Tool != nil && (it.Tool.Output != "" || (len(it.Tool.Diffs) > 0 && it.Tool.Diffs[0].NewText != "")) {
			t.Fatalf("lean item %s still has its output or diff", it.ID)
		}
		if it.Kind == "tool" && !it.Trimmed {
			t.Errorf("lean item %s left its output out without saying so", it.ID)
		}
	}

	// Scrolling up reads the page before, the same size, back to the task.
	seen := len(lean.Items)
	for page := lean; page.Older; seen += len(page.Items) {
		if page, err = m.LeanPage(testAgent, page.Items[0].ID, 20); err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 0 || len(page.Items) > leanItems {
			t.Fatalf("an older lean page holds %d items", len(page.Items))
		}
		if !page.Older && page.Items[0].ID != "u0" {
			t.Errorf("the oldest lean page starts at %s, want the task, u0", page.Items[0].ID)
		}
	}
	if seen != len(held.Items) {
		t.Errorf("lean pages held %d items in all, want %d", seen, len(held.Items))
	}

	// What a page left out is read whole.
	it, err := m.Item(testAgent, "t999")
	if err != nil || it.Tool == nil || it.Tool.Output == "" || it.Trimmed {
		t.Errorf("Item(t999) = %+v, %v; want it whole", it.Tool, err)
	}
	if _, err := m.Item(testAgent, "nowhere"); err == nil {
		t.Error("Item(an unknown id) succeeded")
	}
}

// A short chat's lean page is its messages, as many as asked for, and reading
// it again from the oldest item held keeps everything since.
func TestALeanPageOfAShortChatCountsMessages(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	all := longConversation(25)
	storeConversation(t, store, testAgent, all)
	m := &Manager{Store: store}

	got, err := m.LeanPage(testAgent, "", 6)
	if err != nil {
		t.Fatal(err)
	}
	// Each turn of longConversation has two messages, so six is three turns,
	// back to the last turn's user message but not the tool calls before it.
	if n := len(slices.DeleteFunc(slices.Clone(got.Items), func(it api.ChatItem) bool { return !isMessage(it) })); n != 6 || got.Items[0].Kind != "user" {
		t.Errorf("LeanPage(6) = %v, want 6 messages from a user's", ids(got.Items))
	}
	again, err := m.LeanReread(testAgent, "u19-t2", 6)
	if err != nil || again.Items[0].ID != "u19-t2" || again.Items[len(again.Items)-1].ID != all[len(all)-1].ID {
		t.Errorf("LeanReread(from u19-t2) = %v, %v; want from u19-t2 to the end", ids(again.Items), err)
	}
	if latest, _ := m.LeanReread(testAgent, "nowhere", 6); !slices.Equal(ids(latest.Items), ids(got.Items)) {
		t.Errorf("LeanReread(from an unknown item) = %v, want the latest lean page %v", ids(latest.Items), ids(got.Items))
	}
}

func TestLeanCutsWhatThePhoneDoesntShow(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 400)
	tool := &api.ChatTool{Title: long, Command: "ls", Output: "out", Diffs: []api.ChatDiff{{Path: "a.go", OldText: "a", NewText: "b", Created: true}}}
	in := api.ChatItem{ID: "t", Kind: "tool", Tool: tool}
	out := Lean(in)
	if !out.Trimmed || out.Tool.Output != "" || out.Tool.Diffs[0] != (api.ChatDiff{Path: "a.go", Created: true}) || out.Tool.Command != "ls" {
		t.Errorf("Lean(tool) = %+v", out.Tool)
	}
	if !strings.HasSuffix(out.Tool.Title, "…") || len(out.Tool.Title) > leanText+len("…") || !strings.HasPrefix(long, strings.TrimSuffix(out.Tool.Title, "…")) {
		t.Errorf("Lean cut the title to %q, want a whole-rune prefix of at most %d bytes", out.Tool.Title, leanText)
	}
	if tool.Output != "out" || tool.Diffs[0].NewText != "b" {
		t.Error("Lean changed the item it was given")
	}
	said := api.ChatItem{ID: "a", Kind: "assistant", Text: long}
	if got := Lean(said); got.Text != long || got.Trimmed {
		t.Error("Lean cut a message's text")
	}
	if got := Lean(api.ChatItem{Kind: "thought", Text: long}); !got.Trimmed || len(got.Text) > leanText+len("…") {
		t.Errorf("Lean left a thought of %d bytes", len(got.Text))
	}
	if got := Lean(api.ChatItem{Kind: "tool", Tool: &api.ChatTool{Title: "Read"}}); got.Trimmed {
		t.Error("Lean marked an item with nothing left out as trimmed")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
