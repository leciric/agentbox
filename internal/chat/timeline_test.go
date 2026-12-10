package chat

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// TestRewindRestartsFromATurn: rolling back to turn 1 of three drops turns 2
// and 3, forgets the session, says so in a notice that shows the transfer,
// and the next turn's fresh session is told the conversation up to turn 1,
// once.
func TestRewindRestartsFromATurn(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	var mu sync.Mutex
	var prompts []string
	f := newFakeTool(func(f *fakeTool, sessionID, text string) acp.PromptResponse {
		mu.Lock()
		prompts = append(prompts, text)
		mu.Unlock()
		return answerHello(f, sessionID, text)
	})
	m, rec := newManager(t, store, f)
	var ended []string
	m.TurnEnded = func(_ state.Agent, turn string) {
		mu.Lock()
		ended = append(ended, turn)
		mu.Unlock()
	}
	var first string
	for i, text := range []string{"build the page", "add a test", "rename it"} {
		it, err := m.Send(testAgent, text)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = it.ID
		}
		waitThread(t, m, testAgent, "the turn", turnsEnded(i+1))
	}
	if n, prompt, ok := m.Turn(testAgent, first); !ok || n != 1 || prompt != "build the page" {
		t.Fatalf("Turn(first) = %d, %q, %v", n, prompt, ok)
	}
	if err := m.Rewind(testAgent, first, "You were rolled back.", "Rolled back to turn 1."); err != nil {
		t.Fatal(err)
	}
	th, _ := m.Thread(testAgent)
	if got := kinds(th); !slices.Equal(got, []string{"user", "assistant", "notice"}) {
		t.Fatalf("after Rewind: %v", got)
	}
	notice := th.Items[2]
	if notice.Text != "Rolled back to turn 1." || !strings.Contains(notice.Handoff, "User: build the page") || strings.Contains(notice.Handoff, "add a test") {
		t.Fatalf("notice %q with handoff %q", notice.Text, notice.Handoff)
	}
	if !slices.ContainsFunc(rec.all(), func(ev api.ChatEvent) bool { return ev.After == th.Items[1].ID }) {
		t.Error("no event said what came after the turn was removed")
	}
	if rows, _ := store.ChatItems(context.Background(), testAgent.Project, testAgent.Name); len(rows) != 3 {
		t.Errorf("%d items stored, want 3", len(rows))
	}
	if _, _, ok := m.Turn(testAgent, th.Items[0].ID); !ok {
		t.Error("turn 1 is gone")
	}

	if _, err := m.Send(testAgent, "try again"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn", turnsEnded(2))
	if _, err := m.Send(testAgent, "and again"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn", turnsEnded(3))
	// TurnEnded runs in the background, so its calls can come late and in
	// any order.
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(ended)
		mu.Unlock()
		if n >= 5 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 5 || !strings.HasPrefix(prompts[3], "[AgentBox: context transfer] You were rolled back.") ||
		!strings.HasSuffix(prompts[3], "try again") || prompts[4] != "and again" {
		t.Fatalf("prompts after the rollback: %q", prompts[3:])
	}
	if n := len(f.called(acp.MethodSessionNew)); n != 2 {
		t.Errorf("%d sessions started, want 2", n)
	}
	if len(ended) != 5 || !slices.Contains(ended, first) {
		t.Errorf("TurnEnded for %v", ended)
	}
	if stored, _ := store.Chat(context.Background(), testAgent.Project, testAgent.Name); stored.Handoff != "" {
		t.Error("the handoff is still stored after it was sent")
	}
}

// TestRewindRefusesARunningTurn: rolling back mid-turn would put files back
// under the tool's feet.
func TestRewindRefusesARunningTurn(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	release := make(chan struct{})
	f := newFakeTool(func(f *fakeTool, sessionID, text string) acp.PromptResponse {
		<-release
		return answerHello(f, sessionID, text)
	})
	m, _ := newManager(t, store, f)
	defer close(release)
	it, err := m.Send(testAgent, "build it")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Rewind(testAgent, it.ID, "", ""); !errors.Is(err, ErrTurnRunning) {
		t.Fatalf("Rewind mid-turn = %v, want ErrTurnRunning", err)
	}
	if err := m.Rewind(testAgent, "nope", "", ""); err == nil {
		t.Fatal("Rewind to no turn worked")
	}
}

// TestSeedAndUpTo: a fork's conversation starts as a copy of its source's up
// to the turn, its first prompt telling the fresh session what that was.
func TestSeedAndUpTo(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	var mu sync.Mutex
	var prompts []string
	f := newFakeTool(func(f *fakeTool, sessionID, text string) acp.PromptResponse {
		mu.Lock()
		prompts = append(prompts, text)
		mu.Unlock()
		return answerHello(f, sessionID, text)
	})
	m, _ := newManager(t, store, f)
	var turns []string
	for i, text := range []string{"one", "two"} {
		it, err := m.Send(testAgent, text)
		if err != nil {
			t.Fatal(err)
		}
		turns = append(turns, it.ID)
		waitThread(t, m, testAgent, "the turn", turnsEnded(i+1))
	}
	items, err := m.UpTo(testAgent, turns[0])
	if err != nil || len(items) != 2 || items[0].Text != "one" {
		t.Fatalf("UpTo(turn 1) = %+v, %v", items, err)
	}
	if all, _ := m.UpTo(testAgent, ""); len(all) != 4 {
		t.Fatalf("UpTo(\"\") has %d items", len(all))
	}
	fork := state.Agent{Project: "hello", Name: "agent-02", AI: "claude", Worktree: "/work/fork"}
	handoff := Handoff(itemPointers(items), "You are a fork.")
	if err := m.Seed(fork, testAgent, items, handoff, "Forked from agent-01 at turn 1."); err != nil {
		t.Fatal(err)
	}
	if err := m.Seed(fork, testAgent, items, handoff, ""); err == nil {
		t.Error("seeded a conversation twice")
	}
	if _, err := m.Send(fork, "three"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, fork, "the fork's turn", turnsEnded(2))
	if got := kinds(th); !slices.Equal(got, []string{"user", "assistant", "notice", "user", "assistant"}) {
		t.Fatalf("fork's items %v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	last := prompts[len(prompts)-1]
	if !strings.Contains(last, "You are a fork.") || !strings.Contains(last, "User: one") || strings.Contains(last, "User: two") {
		t.Fatalf("fork's first prompt %q", last)
	}
}

// TestHandoff: each turn says what the user asked, what was done and what was
// answered; past the budget the first turn stays and the latest follow.
func TestHandoff(t *testing.T) {
	t.Parallel()
	items := []*api.ChatItem{
		{ID: "u1", Kind: "user", Text: "fix the bug", Result: &api.ChatTurnResult{State: "completed"}},
		{ID: "t1", Kind: "tool", Tool: &api.ChatTool{Kind: "execute"}},
		{ID: "t2", Kind: "tool", Tool: &api.ChatTool{Kind: "execute"}},
		{ID: "t3", Kind: "tool", Tool: &api.ChatTool{Kind: "edit", Paths: []string{"a.go"}}},
		{ID: "t4", Kind: "tool", Tool: &api.ChatTool{Kind: "read"}},
		{ID: "a1", Kind: "assistant", Text: "Fixed."},
		{ID: "u2", Kind: "user", Text: "stop", Result: &api.ChatTurnResult{State: "cancelled"}},
	}
	got := Handoff(items, "Intro.")
	for _, want := range []string{"Intro.", "### Turn 1", "User: fix the bug", "You ran 2 commands, edited 1 file and read 1 file.", "You answered: Fixed.", "(This turn cancelled.)"} {
		if !strings.Contains(got, want) {
			t.Errorf("handoff lacks %q:\n%s", want, got)
		}
	}
	var long []*api.ChatItem
	for i := range 40 {
		long = append(long, &api.ChatItem{ID: "u", Kind: "user", Text: strings.Repeat("x", 3000) + string(rune('a'+i%26))})
	}
	got = Handoff(long, "")
	if len(got) > handoffBudget || !strings.Contains(got, "### Turn 1\n") || !strings.Contains(got, "### Turn 40\n") || !strings.Contains(got, "left out for length") {
		t.Errorf("long handoff is %d bytes:\n%.300s", len(got), got)
	}
}

func itemPointers(items []api.ChatItem) []*api.ChatItem {
	out := make([]*api.ChatItem, len(items))
	for i := range items {
		out[i] = &items[i]
	}
	return out
}

// TestASummaryThenIdleSleepThenTheNextTurn: a chat continued from a summary
// starts a session nobody prompts, which has no transcript to resume. Putting
// the adapter to sleep and sending the next message must start a session
// without trying to resume that one, say nothing about forgetting, and still
// send the pending handoff.
func TestASummaryThenIdleSleepThenTheNextTurn(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	var mu sync.Mutex
	var prompts []string
	f := newFakeTool(func(f *fakeTool, sessionID, text string) acp.PromptResponse {
		mu.Lock()
		prompts = append(prompts, text)
		mu.Unlock()
		return answerHello(f, sessionID, text)
	})
	// A session that was never prompted can't be resumed; resuming any
	// session here fails, as Claude Code's "Resource not found" does.
	f.resume, f.resumeFails = true, true
	m, _ := newManager(t, store, f)
	first, err := m.Send(testAgent, "build the page")
	if err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn", turnsEnded(1))
	if err := m.Rewind(testAgent, first.ID, "You continue from a summary.", "Continued from a summary."); err != nil {
		t.Fatal(err)
	}
	// The next connect, with no prompt sent in it.
	if _, err := m.Start(testAgent); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the new session", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady })
	if stored, _ := store.Chat(context.Background(), testAgent.Project, testAgent.Name); stored.SessionID != "" || stored.Handoff == "" {
		t.Errorf("stored session %q, handoff %d bytes: an unprompted session must not be stored, the handoff must stay", stored.SessionID, len(stored.Handoff))
	}
	m.Stop(testAgent.Ref(), "idle")

	if _, err := m.Send(testAgent, "carry on"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, testAgent, "the next turn", turnsEnded(2))
	for _, it := range th.Items {
		if it.Kind == "notice" && strings.Contains(it.Text, "doesn't remember") {
			t.Errorf("false notice: %q", it.Text)
		}
	}
	if n := len(f.called(acp.MethodSessionResume)); n != 0 {
		t.Errorf("%d resume calls, want none for a session never prompted", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 2 || !strings.HasPrefix(prompts[1], "[AgentBox: context transfer] You continue from a summary.") || !strings.HasSuffix(prompts[1], "carry on") {
		t.Errorf("prompts: %q", prompts)
	}
	stored, _ := store.Chat(context.Background(), testAgent.Project, testAgent.Name)
	if stored.Handoff != "" || stored.SessionID == "" {
		t.Errorf("after the prompt: session %q, handoff %d bytes; want the session kept and the handoff spent", stored.SessionID, len(stored.Handoff))
	}
}

// TestNoForgetNoticeWhileAHandoffIsPending: a session that can't be resumed
// but is about to be told the conversation does remember it.
func TestNoForgetNoticeWhileAHandoffIsPending(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	ctx := context.Background()
	f := newFakeTool(answerHello)
	f.resume, f.resumeFails = true, true
	m, _ := newManager(t, store, f)
	if _, err := m.Send(testAgent, "hi"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn", turnsEnded(1))
	m.Stop(testAgent.Ref(), "idle")
	stored, _ := store.Chat(ctx, testAgent.Project, testAgent.Name)
	stored.Handoff = "[AgentBox: context transfer] earlier"
	if err := store.SaveChat(ctx, testAgent.Project, testAgent.Name, stored); err != nil {
		t.Fatal(err)
	}
	m2, _ := newManager(t, store, f)
	if _, err := m2.Send(testAgent, "again"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m2, testAgent, "the turn", func(th api.ChatThread) bool {
		return th.Session.State == api.ChatReady && !slices.Contains(kinds(th), "notice") || slices.Contains(kinds(th), "notice")
	})
	if slices.Contains(kinds(th), "notice") {
		t.Errorf("notice %q with a handoff pending", find(th, "notice", 0).Text)
	}
}

// TestHandoffWithin: a lead's handoff keeps to its budget whatever the
// conversation: the first message and the latest stay, older turns give
// way, AgentBox's own messages aren't the user's, and a transfer the
// conversation began with is carried, cut.
func TestHandoffWithin(t *testing.T) {
	t.Parallel()
	const budget = 20_000 * 4
	var long []*api.ChatItem
	for i := range 200 {
		id := strconv.Itoa(i)
		long = append(long,
			&api.ChatItem{ID: "u" + id, Kind: "user", Text: "message " + id + " " + strings.Repeat("words ", 300)},
			&api.ChatItem{ID: "a" + id, Kind: "assistant", Text: "answer " + id + " " + strings.Repeat("prose ", 300)},
		)
	}
	got := HandoffWithin(long, "Intro.", budget)
	if len(got) > budget || len(got) < budget*3/4 {
		t.Errorf("a long conversation's handoff is %d bytes; want most of %d and no more", len(got), budget)
	}
	for _, want := range []string{"Intro.", "User: message 0 ", "User: message 199 ", "You answered: answer 199 ", "left out for length"} {
		if !strings.Contains(got, want) {
			t.Errorf("the handoff lacks %q", want)
		}
	}
	if strings.Contains(got, "message 100 ") {
		t.Error("the handoff kept a turn from the middle over the latest")
	}
	// Under the budget, everything goes.
	if short := HandoffWithin(long[:6], "Intro.", budget); !strings.Contains(short, "message 1 ") || strings.Contains(short, "left out") {
		t.Errorf("a short conversation's handoff left something out:\n%.400s", short)
	}
	// Two turns of enormous messages are cut in the middle, not left whole.
	var huge []*api.ChatItem
	for _, word := range []string{"first ", "ünïcode "} {
		huge = append(huge, &api.ChatItem{ID: "u", Kind: "user", Text: strings.Repeat(word, 2000)})
		for range 60 {
			huge = append(huge, &api.ChatItem{ID: "x", Kind: "aside", Text: strings.Repeat(word, 400)})
		}
	}
	if got := HandoffWithin(huge, "Intro.", 8000); len(got) > 8000 || !utf8.ValidString(got) || !strings.HasPrefix(got, "[AgentBox: context transfer] Intro.") {
		t.Errorf("an oversized handoff is %d bytes, valid %v:\n%.200s", len(got), utf8.ValidString(got), got)
	}

	items := []*api.ChatItem{
		{ID: "n0", Kind: "notice", Text: "Continues X.", Handoff: Handoff([]*api.ChatItem{{ID: "o1", Kind: "user", Text: "the oldest ask"}}, "Earlier intro.")},
		{ID: "u1", Kind: "user", Hidden: true, Text: "agent-03 finished."},
		{ID: "a1", Kind: "assistant", Text: "Merged it."},
		{ID: "n1", Kind: "notice", To: "agent-03", Text: "also update the docs"},
	}
	got = HandoffWithin(items, "Intro.", budget)
	for _, want := range []string{"Before this conversation", "User: the oldest ask", "AgentBox, not the user: agent-03 finished.", "(to agent-03) also update the docs"} {
		if !strings.Contains(got, want) {
			t.Errorf("the handoff lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Earlier intro.") || strings.Contains(got, "User: agent-03") {
		t.Errorf("the handoff repeats the earlier intro or calls AgentBox the user:\n%s", got)
	}
}

// TestThrough: a fork's copy runs up to and including the item, and drops a
// permission it couldn't answer.
func TestThrough(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newFakeTool(answerHello)
	m, _ := newManager(t, store, f)
	var ids []string
	for i, text := range []string{"one", "two"} {
		it, err := m.Send(testAgent, text)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, it.ID)
		waitThread(t, m, testAgent, "the turn", turnsEnded(i+1))
	}
	th, err := m.Thread(testAgent)
	if err != nil {
		t.Fatal(err)
	}
	answer := th.Items[1].ID
	items, err := m.Through(testAgent, answer)
	if err != nil || len(items) != 2 || items[0].Text != "one" || items[1].ID != answer {
		t.Fatalf("Through(the first answer) = %+v, %v", items, err)
	}
	if items, err := m.Through(testAgent, ids[1]); err != nil || len(items) != 3 {
		t.Errorf("Through(the second message) = %d items, %v; want it included", len(items), err)
	}
	if _, err := m.Through(testAgent, "nope"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("Through(no item) = %v; want ErrNotFound", err)
	}
}
