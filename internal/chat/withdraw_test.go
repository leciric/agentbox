package chat

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A message waiting for the running turn to end can be edited or withdrawn,
// and the turn it then starts carries exactly what is left.
func TestEditAndWithdrawWhileWaiting(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	release := make(chan struct{})
	var prompts []string
	var mu sync.Mutex
	f := newFakeTool(func(_ *fakeTool, _, text string) acp.PromptResponse {
		mu.Lock()
		first := len(prompts) == 0
		prompts = append(prompts, text)
		mu.Unlock()
		if first {
			<-release
		}
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, store, f)

	if _, err := m.Send(testAgent, "Start"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to start", func(th api.ChatThread) bool { return th.Session.State == api.ChatRunning })
	first, err := m.Send(testAgent, "first, with a typo")
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Send(testAgent, "second, never mind")
	if err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the messages to wait", func(th api.ChatThread) bool {
		return find(th, "aside", 1).Delivery == api.ChatAsideDeferred
	})

	edited, err := m.EditWaiting(testAgent, first.ID, "  first, fixed  ")
	if err != nil {
		t.Fatalf("editing a waiting message: %v", err)
	}
	if edited.Text != "first, fixed" || edited.Delivery != api.ChatAsideDeferred {
		t.Errorf("edited = %+v", edited)
	}
	if _, err := m.EditWaiting(testAgent, first.ID, "   "); err == nil {
		t.Error("a message edited down to nothing was taken: it should be withdrawn instead")
	}
	gone, err := m.WithdrawWaiting(testAgent, second.ID)
	if err != nil {
		t.Fatalf("withdrawing a waiting message: %v", err)
	}
	if gone.Delivery != api.ChatAsideWithdrawn || gone.Text != "" {
		t.Errorf("withdrawn = %+v, want it marked withdrawn with its text gone", gone)
	}
	if _, err := m.WithdrawWaiting(testAgent, second.ID); err == nil {
		t.Error("withdrawing a message twice succeeded")
	}
	if _, err := m.EditWaiting(testAgent, "nope", "x"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("editing a message that doesn't exist: %v, want ErrNotFound", err)
	}

	close(release)
	th := waitThread(t, m, testAgent, "both turns to end", turnsEnded(2))
	mu.Lock()
	got := append([]string(nil), prompts...)
	mu.Unlock()
	if !slices.Equal(got, []string{"Start", "first, fixed"}) {
		t.Errorf("prompts %q, want the edited message alone after the first turn", got)
	}
	// What was delivered can't be changed any more.
	if _, err := m.EditWaiting(testAgent, first.ID, "too late"); !errors.Is(err, ErrAlreadySent) {
		t.Errorf("editing a delivered message: %v, want ErrAlreadySent", err)
	}
	// The withdrawn message stays where it stood, and a fresh session handed
	// this conversation never reads it.
	if w := find(th, "aside", 0); w.ID != second.ID || w.Delivery != api.ChatAsideWithdrawn {
		t.Errorf("the withdrawn message = %+v", w)
	}
	items := make([]*api.ChatItem, len(th.Items))
	for i := range th.Items {
		items[i] = &th.Items[i]
	}
	if h := Handoff(items, ""); strings.Contains(h, "never mind") || strings.Contains(h, "while you worked") {
		t.Errorf("the handoff carries the withdrawn message:\n%s", h)
	}
}

// Withdrawing everything that waited starts no turn at all.
func TestWithdrawingEverythingWaitingStartsNoTurn(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	release := make(chan struct{})
	var prompts int
	var mu sync.Mutex
	f := newFakeTool(func(_ *fakeTool, _, _ string) acp.PromptResponse {
		mu.Lock()
		prompts++
		mu.Unlock()
		<-release
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, store, f)
	if _, err := m.Send(testAgent, "Start"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to start", func(th api.ChatThread) bool { return th.Session.State == api.ChatRunning })
	it, err := m.Send(testAgent, "oops")
	if err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the message to wait", func(th api.ChatThread) bool {
		return find(th, "aside", 0).Delivery == api.ChatAsideDeferred
	})
	if _, err := m.WithdrawWaiting(testAgent, it.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))
	time.Sleep(100 * time.Millisecond) // long enough for a second turn to have started
	mu.Lock()
	defer mu.Unlock()
	if prompts != 1 {
		t.Errorf("%d prompts, want 1: nothing was left to send", prompts)
	}
}

// A message the AI tool is being handed right now can't be changed: the steer
// that carries it is out of the lock, and the model may already be reading it.
// Once the tool has it, it stays that way.
func TestNoEditWhileTheToolIsBeingHandedIt(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	release := make(chan struct{})
	f := newSteeringTool(func(_ *fakeTool, _, _ string) acp.PromptResponse {
		<-release
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	steering, letGo := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.during = func(method, _ string) {
		if method == acp.MethodSessionSteer {
			once.Do(func() { close(steering) })
			<-letGo
		}
	}
	m, _ := newManager(t, store, f)
	if _, err := m.Send(testAgent, "Start"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to start", func(th api.ChatThread) bool { return th.Session.State == api.ChatRunning })
	it, err := m.Send(testAgent, "steer me")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-steering:
	case <-time.After(5 * time.Second):
		t.Fatal("the message was never steered")
	}
	if _, err := m.WithdrawWaiting(testAgent, it.ID); !errors.Is(err, ErrAlreadySent) {
		t.Errorf("withdrawing mid-steer: %v, want ErrAlreadySent", err)
	}
	if _, err := m.EditWaiting(testAgent, it.ID, "changed"); !errors.Is(err, ErrAlreadySent) {
		t.Errorf("editing mid-steer: %v, want ErrAlreadySent", err)
	}
	close(letGo)
	if got := f.waitSteer(t); !strings.Contains(got, "steer me") {
		t.Errorf("the tool was given %q", got)
	}
	waitThread(t, m, testAgent, "the message to be marked sent", func(th api.ChatThread) bool {
		return find(th, "aside", 0).Delivery == api.ChatAsideSent
	})
	if _, err := m.EditWaiting(testAgent, it.ID, "changed"); !errors.Is(err, ErrAlreadySent) {
		t.Errorf("editing a sent message: %v, want ErrAlreadySent", err)
	}
	close(release)
	waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))
}

// A message held through a compaction can be withdrawn, and the compaction's
// card stops counting it.
func TestWithdrawHeldMessageDuringCompaction(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newFakeTool(func(_ *fakeTool, _, _ string) acp.PromptResponse {
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, store, f)
	c, err := m.conversation(testAgent)
	if err != nil {
		t.Fatal(err)
	}
	c.compaction = c.add("notice", c.lastTurn())
	c.compaction.Compaction = &api.ChatCompaction{State: api.ChatCompactionRunning}
	c.mu.Unlock()

	it, err := m.Send(testAgent, "held")
	if err != nil {
		t.Fatal(err)
	}
	if it.Delivery != api.ChatAsideHeld {
		t.Fatalf("delivery %q, want held", it.Delivery)
	}
	if _, err := m.WithdrawWaiting(testAgent, it.ID); err != nil {
		t.Fatal(err)
	}
	c, _ = m.conversation(testAgent)
	defer c.mu.Unlock()
	if n := c.compaction.Compaction.Waiting; n != 0 {
		t.Errorf("the card counts %d waiting, want 0", n)
	}
	if len(c.outbox) != 0 {
		t.Errorf("%d messages still in the outbox", len(c.outbox))
	}
}
