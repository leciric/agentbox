package chat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// cacheManager is a chat whose prompt cache lasts ttl, on a clock the test
// moves, with turns that leave used tokens of context and record each prompt
// as "session: text".
func cacheManager(t *testing.T, ttl time.Duration, used int64) (*Manager, *fakeTool, *fakeClock, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var prompts []string
	f := newFakeTool(func(f *fakeTool, sessionID, text string) acp.PromptResponse {
		mu.Lock()
		prompts = append(prompts, sessionID+": "+text)
		mu.Unlock()
		f.update(sessionID, fmt.Sprintf(`{"sessionUpdate":"usage_update","used":%d,"size":1000000}`, used))
		f.update(sessionID, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hello"}}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, openStore(t), f)
	clock := newClock(noon)
	m.Now, m.After = clock.Now, clock.After
	m.CacheTTL = func(state.Agent) time.Duration { return ttl }
	return m, f, clock, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(prompts)
	}
}

// armed waits for the chat to schedule its cache's expiry, which it does off
// the turn's path, and says how far off it is.
func armed(t *testing.T, clock *fakeClock) time.Duration {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if d, ok := clock.waiting(); ok {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatal("the cache's expiry was never scheduled")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func say(t *testing.T, m *Manager, text string, turns int) {
	t.Helper()
	if _, err := m.Send(testAgent, text); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "turn "+fmt.Sprint(turns), turnsEnded(turns))
}

func continued(th api.ChatThread) *api.ChatItem {
	for i := range th.Items {
		if th.Items[i].CacheExpired != nil {
			return &th.Items[i]
		}
	}
	return nil
}

// The chat is carried on from a summary when the cache it was using expires,
// counted from the end of its last turn — five minutes or an hour, whichever
// the chat's tool keeps — and not a moment before.
func TestAnIdleChatIsCompactedWhenItsCacheExpires(t *testing.T) {
	t.Parallel()
	for _, ttl := range []time.Duration{5 * time.Minute, time.Hour} {
		t.Run(ttl.String(), func(t *testing.T) {
			t.Parallel()
			m, f, clock, _ := cacheManager(t, ttl, 150_000)
			say(t, m, "hi", 1)
			if got := armed(t, clock); got != ttl {
				t.Fatalf("the expiry is %s away, want %s", got, ttl)
			}
			clock.advance(ttl - time.Second)
			th, _ := m.Thread(testAgent)
			if continued(th) != nil || th.Session.ContextUsed != 150_000 {
				t.Fatalf("compacted a second before the cache expired: %s", summary(th))
			}
			clock.advance(time.Second)
			th, _ = m.Thread(testAgent)
			it := continued(th)
			if it == nil {
				t.Fatalf("not compacted once the cache expired: %s", summary(th))
			}
			if want := (api.ChatCacheExpired{TTLSeconds: int64(ttl / time.Second), ContextUsed: 150_000}); *it.CacheExpired != want {
				t.Errorf("marker = %+v, want %+v", *it.CacheExpired, want)
			}
			if it.Kind != "notice" || !strings.Contains(it.Text, "150k tokens") || !strings.Contains(it.Handoff, "User: hi") {
				t.Errorf("marker %s %q with handoff %q, want a notice that says what was saved and shows the transfer", it.Kind, it.Text, it.Handoff)
			}
			if th.Session.ContextUsed != 0 {
				t.Errorf("context = %d, want the fresh session's unknown 0", th.Session.ContextUsed)
			}
			if _, ok := clock.waiting(); ok {
				t.Error("an expiry is still scheduled for a session that has gone")
			}
			// The fresh session is started now, so the next message doesn't wait.
			waitThread(t, m, testAgent, "the fresh session", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady })
			if n := len(f.called(acp.MethodSessionNew)); n != 2 {
				t.Errorf("%d sessions started, want the fresh one beside the first", n)
			}
		})
	}
}

// Every turn renews the cache, so the clock starts again from the last one,
// and the next message after the compaction goes to the fresh session with
// the conversation ahead of it.
func TestATurnRestartsTheClockAndTheNextMessageReadsTheSummary(t *testing.T) {
	t.Parallel()
	m, f, clock, prompts := cacheManager(t, time.Hour, 150_000)
	say(t, m, "hi", 1)
	armed(t, clock)
	clock.advance(59 * time.Minute)
	say(t, m, "second", 2)
	if got := armed(t, clock); got != time.Hour {
		t.Fatalf("after another turn the expiry is %s away, want an hour from its end", got)
	}
	clock.advance(59 * time.Minute) // two hours after the first turn
	if th, _ := m.Thread(testAgent); continued(th) != nil {
		t.Fatal("compacted on the first turn's clock, though the second renewed the cache")
	}
	clock.advance(time.Minute)
	th, _ := m.Thread(testAgent)
	it := continued(th)
	if it == nil {
		t.Fatalf("not compacted an hour after the last turn: %s", summary(th))
	}
	if !strings.Contains(it.Handoff, "User: second") {
		t.Errorf("the transfer leaves out the last turn: %q", it.Handoff)
	}

	say(t, m, "third", 3)
	got := prompts()
	if len(got) != 3 || !strings.HasPrefix(got[2], "session-2: [AgentBox: context transfer]") || !strings.HasSuffix(got[2], "---\n\nthird") {
		t.Errorf("prompts %q, want the third on the fresh session after the transfer", got)
	}
	if n := len(f.called(acp.MethodSessionResume)); n != 0 {
		t.Errorf("%d sessions resumed, want none: the old one is gone", n)
	}
	stored, err := m.Store.Chat(context.Background(), testAgent.Project, testAgent.Name)
	if err != nil || stored.Handoff != "" || stored.SessionID != "session-2" {
		t.Errorf("stored chat = %+v, %v; want the fresh session with its transfer delivered", stored, err)
	}
}

// A chat below the floor keeps its session, where reading it again costs about
// what reading a summary would; so does every chat once the setting is off,
// read when the cache expires.
func TestSmallChatsAndTheSettingKeepTheSession(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		used int64
		off  bool
		want bool
	}{
		{"under the floor", idleCompactFloor - 1, false, false},
		{"at the floor", idleCompactFloor, false, true},
		{"turned off", 150_000, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, _, clock, prompts := cacheManager(t, time.Hour, tc.used)
			say(t, m, "hi", 1)
			armed(t, clock)
			if tc.off {
				if err := m.Store.SetFlag(context.Background(), state.SettingCompactIdleChats, false); err != nil {
					t.Fatal(err)
				}
			}
			clock.advance(time.Hour)
			th, _ := m.Thread(testAgent)
			if got := continued(th) != nil; got != tc.want {
				t.Fatalf("compacted = %v, want %v: %s", got, tc.want, summary(th))
			}
			if tc.want {
				return
			}
			say(t, m, "next", 2)
			if got := prompts(); !slices.Equal(got, []string{"session-1: hi", "session-1: next"}) {
				t.Errorf("prompts %q, want both on the one session", got)
			}
		})
	}
}

// A message sent while the fresh session is still starting waits for it, and
// goes there with the transfer ahead of it: never to the session let go.
func TestAMessageSentMidCompactionWaitsForTheFreshSession(t *testing.T) {
	t.Parallel()
	m, f, clock, prompts := cacheManager(t, time.Hour, 150_000)
	say(t, m, "hi", 1)
	armed(t, clock)

	release, starting := make(chan struct{}), make(chan struct{})
	f.mu.Lock()
	f.during = func(method, _ string) {
		if method == acp.MethodSessionNew {
			close(starting)
			<-release
		}
	}
	f.mu.Unlock()
	clock.advance(time.Hour)
	<-starting

	msg, err := m.Send(testAgent, "what next?")
	if err != nil {
		t.Fatal(err)
	}
	if msg.Kind != "user" {
		t.Errorf("the message came back as %s, want the user message heading its turn", msg.Kind)
	}
	th, _ := m.Thread(testAgent)
	if th.Session.State != api.ChatStarting {
		t.Errorf("session %s while the fresh one starts, want %s", th.Session.State, api.ChatStarting)
	}
	if got := prompts(); len(got) != 1 {
		t.Errorf("prompts %q: the message went somewhere before the fresh session was up", got)
	}
	close(release)
	th = waitThread(t, m, testAgent, "the message's turn", turnsEnded(2))

	got := prompts()
	if len(got) != 2 || !strings.HasPrefix(got[1], "session-2: [AgentBox: context transfer]") || !strings.HasSuffix(got[1], "what next?") {
		t.Errorf("prompts %q, want the message on the fresh session after the transfer", got)
	}
	if k := kinds(th); !slices.Equal(k, []string{"user", "assistant", "notice", "user", "assistant"}) {
		t.Errorf("items %v, want the marker between the two turns", k)
	}
}

// A project's chat that rolled over reads a recap of what came before in its
// brief, so the transfer starts where its session did.
func TestTheSummaryStartsAfterTheLastRollover(t *testing.T) {
	t.Parallel()
	m, _, clock, _ := cacheManager(t, time.Hour, 150_000)
	say(t, m, "before the rollover", 1)
	if err := m.Rollover(testAgent); err != nil {
		t.Fatal(err)
	}
	say(t, m, "after it", 2)
	armed(t, clock)
	clock.advance(time.Hour)
	th, _ := m.Thread(testAgent)
	it := continued(th)
	if it == nil {
		t.Fatalf("not compacted: %s", summary(th))
	}
	if strings.Contains(it.Handoff, "before the rollover") || !strings.Contains(it.Handoff, "User: after it") {
		t.Errorf("handoff %q, want only the turns since the rollover", it.Handoff)
	}
}

// A chat whose tool was put to sleep (idle.go) before its cache expired stays
// asleep, reading as ready, and the turn that wakes it starts the fresh
// session with the transfer instead of resuming the old one.
func TestAnAsleepChatWakesOnTheFreshSession(t *testing.T) {
	t.Parallel()
	m, f, clock, prompts := cacheManager(t, time.Hour, 150_000)
	f.resume = true
	m.IdleStop = func(state.Agent) (time.Duration, bool) { return 15 * time.Minute, true }
	say(t, m, "hi", 1)
	deadline := time.Now().Add(5 * time.Second)
	for {
		c := m.existing(testAgent.Ref())
		c.mu.Lock()
		armed := c.cacheTimer != nil
		c.mu.Unlock()
		if armed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the cache's expiry was never scheduled")
		}
		time.Sleep(5 * time.Millisecond)
	}
	clock.advance(time.Second)
	for range 12 {
		clock.advance(5 * time.Minute)
	}
	th, _ := m.Thread(testAgent)
	if continued(th) == nil {
		t.Fatalf("not compacted once the cache expired: %s", summary(th))
	}
	if !m.Asleep(testAgent.Ref()) || th.Session.State != api.ChatReady {
		t.Errorf("asleep = %v, state %s; want it still asleep and ready", m.Asleep(testAgent.Ref()), th.Session.State)
	}
	if n := len(f.called(acp.MethodSessionNew)); n != 1 {
		t.Errorf("%d sessions started while it slept, want only the first", n)
	}

	say(t, m, "next", 2)
	got := prompts()
	if len(got) != 2 || !strings.HasPrefix(got[1], "session-2: [AgentBox: context transfer]") {
		t.Errorf("prompts %q, want the next on a fresh session after the transfer", got)
	}
	if n := len(f.called(acp.MethodSessionResume)); n != 0 {
		t.Errorf("%d sessions resumed, want none: the old one is gone", n)
	}
}
