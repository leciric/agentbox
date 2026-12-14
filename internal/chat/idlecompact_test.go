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
// as "session: text". A /compact is answered the way claude-agent-acp
// answers it: a "Compact conversation" card and a smaller context.
func cacheManager(t *testing.T, ttl time.Duration, used int64) (*Manager, *fakeTool, *fakeClock, func() []string) {
	t.Helper()
	f, prompts := compactingTool(used, nil)
	m, _ := newManager(t, openStore(t), f)
	clock := newClock(noon)
	m.Now, m.After = clock.Now, clock.After
	m.CacheTTL = func(state.Agent) time.Duration { return ttl }
	return m, f, clock, prompts
}

// compactedTo is the context a /compact leaves.
const compactedTo = 30_000

// compactingTool is cacheManager's tool. A /compact waits for gate, when set,
// to be closed.
func compactingTool(used int64, gate chan struct{}) (*fakeTool, func() []string) {
	var mu sync.Mutex
	var prompts []string
	f := newFakeTool(func(f *fakeTool, sessionID, text string) acp.PromptResponse {
		mu.Lock()
		prompts = append(prompts, sessionID+": "+text)
		mu.Unlock()
		if text == compactCommand {
			f.update(sessionID, `{"sessionUpdate":"tool_call","toolCallId":"compact-1","title":"Compact conversation","kind":"think","status":"in_progress"}`)
			if gate != nil {
				<-gate
			}
			f.update(sessionID, `{"sessionUpdate":"tool_call_update","toolCallId":"compact-1","status":"completed"}`)
			f.update(sessionID, fmt.Sprintf(`{"sessionUpdate":"usage_update","used":%d,"size":1000000}`, compactedTo))
			return acp.PromptResponse{StopReason: "end_turn"}
		}
		f.update(sessionID, fmt.Sprintf(`{"sessionUpdate":"usage_update","used":%d,"size":1000000}`, used))
		f.update(sessionID, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hello"}}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	return f, func() []string {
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

// continued is the chat's marker of an idle compaction, nil for none.
func continued(th api.ChatThread) *api.ChatItem {
	for i := range th.Items {
		if th.Items[i].CacheExpired != nil {
			return &th.Items[i]
		}
	}
	return nil
}

// idleCompacted waits for the marker of a compaction in place.
func idleCompacted(t *testing.T, m *Manager) api.ChatThread {
	t.Helper()
	return idleCompactedOf(t, m, testAgent)
}

func idleCompactedOf(t *testing.T, m *Manager, a state.Agent) api.ChatThread {
	t.Helper()
	return waitThread(t, m, a, "the compaction in place", func(th api.ChatThread) bool {
		it, card := continued(th), compactCard(th)
		return it != nil && it.CacheExpired.InPlace && card != nil && card.Tool.Status == "completed" &&
			th.Session.ContextUsed == compactedTo && th.Session.State == api.ChatReady
	})
}

// compactCard is Claude Code's own card of a compaction, nil for none.
func compactCard(th api.ChatThread) *api.ChatItem {
	for i := range th.Items {
		if it := &th.Items[i]; it.Kind == "tool" && isCompaction(it.Tool) {
			return it
		}
	}
	return nil
}

const big = 250_000 // a context over IdleCompactFloor

// An idle chat sends Claude Code's own /compact into its session two minutes
// before the cache it was using expires — five minutes or an hour, counted
// from the end of its last turn — and not a moment before. The session
// carries on, with its history; the marker says what was compacted.
func TestAnIdleChatIsCompactedInPlaceBeforeItsCacheExpires(t *testing.T) {
	t.Parallel()
	for _, ttl := range []time.Duration{5 * time.Minute, time.Hour} {
		t.Run(ttl.String(), func(t *testing.T) {
			t.Parallel()
			m, f, clock, prompts := cacheManager(t, ttl, big)
			say(t, m, "hi", 1)
			if got, want := armed(t, clock), ttl-2*time.Minute; got != want {
				t.Fatalf("the compaction is %s away, want %s", got, want)
			}
			clock.advance(ttl - 2*time.Minute - time.Second)
			if th, _ := m.Thread(testAgent); continued(th) != nil || len(prompts()) != 1 {
				t.Fatalf("compacted a second early: %s, prompts %q", summary(th), prompts())
			}
			clock.advance(time.Second)
			th := idleCompacted(t, m)
			if got := prompts(); !slices.Equal(got, []string{"session-1: hi", "session-1: /compact"}) {
				t.Errorf("prompts %q, want /compact on the same session", got)
			}
			it := continued(th)
			if want := (api.ChatCacheExpired{TTLSeconds: int64(ttl / time.Second), ContextUsed: big, InPlace: true}); *it.CacheExpired != want {
				t.Errorf("marker = %+v, want %+v", *it.CacheExpired, want)
			}
			if it.Kind != "notice" || !strings.HasPrefix(it.Text, "Continued from a summary") || !strings.Contains(it.Text, "250k tokens") ||
				!strings.Contains(it.Text, "same session") || it.Handoff != "" {
				t.Errorf("marker %s %q with handoff %q, want a notice of a compaction in the same session", it.Kind, it.Text, it.Handoff)
			}
			if card := compactCard(th); card == nil || card.Tool.Status != "completed" {
				t.Errorf("no completed compaction card: %s", summary(th))
			}
			if th.Session.ContextUsed != compactedTo {
				t.Errorf("context = %d, want the compacted session's %d", th.Session.ContextUsed, compactedTo)
			}
			if n := len(f.called(acp.MethodSessionNew)); n != 1 {
				t.Errorf("%d sessions started, want the one", n)
			}
			stored, err := m.Store.Chat(context.Background(), testAgent.Project, testAgent.Name)
			if err != nil || stored.SessionID != "session-1" || stored.Handoff != "" {
				t.Errorf("stored chat = %+v, %v; want the same session and no handoff", stored, err)
			}
		})
	}
}

// One idle spell compacts once: the compaction renews the cache, but the clock
// it starts again finds the chat compacted already, until a turn runs.
func TestAnIdleSpellCompactsOnce(t *testing.T) {
	t.Parallel()
	m, _, clock, prompts := cacheManager(t, time.Hour, big)
	say(t, m, "hi", 1)
	armed(t, clock)
	clock.advance(58 * time.Minute)
	idleCompacted(t, m)
	armed(t, clock)
	// Big enough still, so only having compacted keeps it from another.
	c := m.existing(testAgent.Ref())
	c.mu.Lock()
	c.session.ContextUsed = big
	c.mu.Unlock()
	for range 6 {
		clock.advance(30 * time.Minute)
	}
	if got := prompts(); len(got) != 2 {
		t.Fatalf("prompts %q, want one /compact in the idle spell", got)
	}
	th, _ := m.Thread(testAgent)
	if n := strings.Count(fmt.Sprint(kinds(th)), "notice"); n != 1 {
		t.Errorf("%d markers, want one: %s", n, summary(th))
	}
}

// Claude Code's adapter compacting the idle session by itself counts as the
// idle spell's compaction.
func TestTheToolsOwnCompactionCounts(t *testing.T) {
	t.Parallel()
	m, f, clock, prompts := cacheManager(t, time.Hour, big)
	say(t, m, "hi", 1)
	armed(t, clock)
	f.update("session-1", `{"sessionUpdate":"tool_call","toolCallId":"own-1","title":"Compact conversation","kind":"think","status":"in_progress"}`)
	f.update("session-1", `{"sessionUpdate":"tool_call_update","toolCallId":"own-1","status":"completed"}`)
	waitThread(t, m, testAgent, "its own compaction", func(th api.ChatThread) bool {
		c := compactCard(th)
		return c != nil && c.Tool.Status == "completed"
	})
	clock.advance(2 * time.Hour)
	if got := prompts(); len(got) != 1 {
		t.Errorf("prompts %q, want no /compact after the tool's own", got)
	}
	if th, _ := m.Thread(testAgent); continued(th) != nil {
		t.Errorf("a marker after the tool's own compaction: %s", summary(th))
	}
}

// Every turn renews the cache, so the clock starts again from the last one.
func TestATurnRestartsTheClock(t *testing.T) {
	t.Parallel()
	m, _, clock, prompts := cacheManager(t, time.Hour, big)
	say(t, m, "hi", 1)
	armed(t, clock)
	clock.advance(57 * time.Minute)
	say(t, m, "second", 2)
	if got := armed(t, clock); got != 58*time.Minute {
		t.Fatalf("after another turn the compaction is %s away, want 58m from its end", got)
	}
	clock.advance(57 * time.Minute)
	if th, _ := m.Thread(testAgent); continued(th) != nil {
		t.Fatal("compacted on the first turn's clock, though the second renewed the cache")
	}
	clock.advance(time.Minute)
	idleCompacted(t, m)
	// The next turn is a new idle spell, which compacts again.
	say(t, m, "third", 3)
	armed(t, clock)
	clock.advance(58 * time.Minute)
	waitThread(t, m, testAgent, "the second compaction", func(api.ChatThread) bool { return len(prompts()) == 5 })
	if got := prompts(); !slices.Equal(got, []string{"session-1: hi", "session-1: second", "session-1: /compact", "session-1: third", "session-1: /compact"}) {
		t.Errorf("prompts %q", got)
	}
}

// A chat under the floor keeps its session as it is, where a cold re-read is
// cheap; so does every chat once the setting is off, read when it is due.
func TestSmallChatsAndTheSettingKeepTheSession(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		used int64
		off  bool
		want bool
	}{
		{"under the floor", IdleCompactFloor - 1, false, false},
		{"at the floor", IdleCompactFloor, false, true},
		{"turned off", big, true, false},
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
			clock.advance(58 * time.Minute)
			if tc.want {
				idleCompacted(t, m)
				return
			}
			// Nor is it carried into a fresh session once the cache expires.
			clock.advance(2 * time.Hour)
			if th, _ := m.Thread(testAgent); continued(th) != nil {
				t.Fatalf("compacted: %s", summary(th))
			}
			say(t, m, "next", 2)
			if got := prompts(); !slices.Equal(got, []string{"session-1: hi", "session-1: next"}) {
				t.Errorf("prompts %q, want both on the one session", got)
			}
		})
	}
}

// A chat that is busy, waiting on a usage limit or on an answer, or whose
// session the daemon keeps (snoozed, settled, waiting on the user) is left as
// it is, and isn't carried into a fresh session once its cache expires either.
func TestBusyOrWaitingChatsAreLeftAlone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		set  func(m *Manager, c *conversation)
	}{
		{"waiting on a usage limit", func(_ *Manager, c *conversation) { c.session.Limited = true }},
		{"a permission request pending", func(_ *Manager, c *conversation) {
			c.pending["perm-1"] = func(any, error) {}
		}},
		{"a message waiting", func(_ *Manager, c *conversation) { c.draining = true }},
		{"snoozed or settled", func(m *Manager, _ *conversation) {
			m.KeepIdle = func(state.Agent) string { return "its session is snoozed" }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, _, clock, prompts := cacheManager(t, time.Hour, big)
			say(t, m, "hi", 1)
			armed(t, clock)
			c := m.existing(testAgent.Ref())
			c.mu.Lock()
			tc.set(m, c)
			c.mu.Unlock()
			clock.advance(58 * time.Minute)
			clock.advance(2 * time.Hour)
			if got := prompts(); len(got) != 1 {
				t.Errorf("prompts %q, want no /compact", got)
			}
			c.mu.Lock()
			handoff, marked := c.stored.Handoff, false
			for _, it := range c.items {
				marked = marked || it.CacheExpired != nil
			}
			c.mu.Unlock()
			if handoff != "" || marked {
				t.Errorf("carried on from a summary (handoff %q, marked %v), want the session kept", handoff, marked)
			}
		})
	}
}

// A message sent while the compaction runs waits for it, and then goes to the
// same session, after the marker.
func TestAMessageSentMidCompactionWaitsAndGoesToTheSameSession(t *testing.T) {
	t.Parallel()
	gate := make(chan struct{})
	f, prompts := compactingTool(big, gate)
	m, _ := newManager(t, openStore(t), f)
	clock := newClock(noon)
	m.Now, m.After = clock.Now, clock.After
	m.CacheTTL = func(state.Agent) time.Duration { return time.Hour }
	say(t, m, "hi", 1)
	armed(t, clock)
	clock.advance(58 * time.Minute)
	th := waitThread(t, m, testAgent, "the compaction running", func(th api.ChatThread) bool { return compactCard(th) != nil })
	if it := continued(th); it == nil || !it.CacheExpired.InPlace {
		t.Errorf("no marker while it compacts: %s", summary(th))
	}

	if _, err := m.Send(testAgent, "what next?"); err != nil {
		t.Fatal(err)
	}
	if got := prompts(); len(got) != 2 {
		t.Errorf("prompts %q: the message went in before the compaction ended", got)
	}
	close(gate)
	th = waitThread(t, m, testAgent, "the message's turn", turnsEnded(2))
	if got := prompts(); !slices.Equal(got, []string{"session-1: hi", "session-1: /compact", "session-1: what next?"}) {
		t.Errorf("prompts %q, want the message on the same session after /compact", got)
	}
	if k := kinds(th); !slices.Equal(k, []string{"user", "assistant", "notice", "tool", "user", "assistant"}) {
		t.Errorf("items %v, want the marker and the card between the two turns", k)
	}
	if n := len(f.called(acp.MethodSessionNew)); n != 1 {
		t.Errorf("%d sessions started, want the one", n)
	}
}

// A project chat whose tool was put to sleep (idle.go) is woken on its own
// session to compact it, while its cache is still warm. An agent's isn't: its
// tool sleeps in its machine, and keeps its session as it is.
func TestAnAsleepLeadWakesToCompact(t *testing.T) {
	t.Parallel()
	for _, a := range []state.Agent{testLead, testAgent} {
		t.Run(a.Name, func(t *testing.T) {
			t.Parallel()
			m, f, clock, prompts := cacheManager(t, time.Hour, big)
			f.resume = true
			m.IdleStop = func(state.Agent) (time.Duration, bool) { return 15 * time.Minute, true }
			if _, err := m.Send(a, "hi"); err != nil {
				t.Fatal(err)
			}
			waitThread(t, m, a, "the turn", turnsEnded(1))
			waitCacheTimer(t, m, a)
			clock.advance(time.Second)
			for range 11 {
				clock.advance(5 * time.Minute) // 55m01s
			}
			if !m.Asleep(a.Ref()) {
				t.Fatal("not asleep before the compaction")
			}
			clock.advance(3 * time.Minute)
			if !a.IsLead() {
				clock.advance(2 * time.Hour)
				if got := prompts(); len(got) != 1 || f.sessionCount() != 1 || len(f.called(acp.MethodSessionResume)) != 0 {
					t.Errorf("prompts %q, %d resumes: an agent's sleeping tool was woken", got, len(f.called(acp.MethodSessionResume)))
				}
				if th, _ := m.Thread(a); continued(th) != nil {
					t.Errorf("an asleep agent was compacted: %s", summary(th))
				}
				return
			}
			idleCompactedOf(t, m, a)
			if got := prompts(); !slices.Equal(got, []string{"session-1: hi", "session-1: /compact"}) {
				t.Errorf("prompts %q, want /compact on the resumed session", got)
			}
			if n := len(f.called(acp.MethodSessionResume)); n != 1 {
				t.Errorf("%d resumes, want the one that compacted it", n)
			}
		})
	}
}

func waitCacheTimer(t *testing.T, m *Manager, a state.Agent) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c := m.existing(a.Ref())
		c.mu.Lock()
		armed := c.cacheTimer != nil
		c.mu.Unlock()
		if armed {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the cache's clock was never scheduled")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The fallback: a clock that runs out after the cache has expired — the
// machine slept through the window — carries the chat into a fresh session
// from a handoff rather than compact it cold.
func TestACacheExpiredAlreadyContinuesInAFreshSession(t *testing.T) {
	t.Parallel()
	m, f, clock, prompts := cacheManager(t, time.Hour, big)
	say(t, m, "hi", 1)
	armed(t, clock)
	clock.advance(time.Hour)
	th, _ := m.Thread(testAgent)
	it := continued(th)
	if it == nil {
		t.Fatalf("not carried on: %s", summary(th))
	}
	if want := (api.ChatCacheExpired{TTLSeconds: 3600, ContextUsed: big}); *it.CacheExpired != want {
		t.Errorf("marker = %+v, want %+v", *it.CacheExpired, want)
	}
	if it.Kind != "notice" || !strings.Contains(it.Text, "250k tokens") || !strings.Contains(it.Text, "fresh session") || !strings.Contains(it.Handoff, "User: hi") {
		t.Errorf("marker %s %q with handoff %q, want a notice of the fresh session and the transfer", it.Kind, it.Text, it.Handoff)
	}
	if th.Session.ContextUsed != 0 {
		t.Errorf("context = %d, want the fresh session's unknown 0", th.Session.ContextUsed)
	}
	if _, ok := clock.waiting(); ok {
		t.Error("a clock is still scheduled for a session that has gone")
	}
	waitThread(t, m, testAgent, "the fresh session", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady })
	say(t, m, "next", 2)
	got := prompts()
	if len(got) != 2 || !strings.HasPrefix(got[1], "session-2: [AgentBox: context transfer]") || !strings.HasSuffix(got[1], "---\n\nnext") {
		t.Errorf("prompts %q, want the next on the fresh session after the transfer", got)
	}
	if n := len(f.called(acp.MethodSessionNew)); n != 2 {
		t.Errorf("%d sessions started, want the fresh one beside the first", n)
	}
}

// A message sent while the fresh session is still starting waits for it, and
// goes there with the transfer ahead of it: never to the session let go.
func TestAMessageSentMidHandoffWaitsForTheFreshSession(t *testing.T) {
	t.Parallel()
	m, f, clock, prompts := cacheManager(t, time.Hour, big)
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

	if _, err := m.Send(testAgent, "what next?"); err != nil {
		t.Fatal(err)
	}
	if got := prompts(); len(got) != 1 {
		t.Errorf("prompts %q: the message went somewhere before the fresh session was up", got)
	}
	close(release)
	th := waitThread(t, m, testAgent, "the message's turn", turnsEnded(2))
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
func TestTheHandoffStartsAfterTheLastRollover(t *testing.T) {
	t.Parallel()
	m, _, clock, _ := cacheManager(t, time.Hour, big)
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
		t.Fatalf("not carried on: %s", summary(th))
	}
	if strings.Contains(it.Handoff, "before the rollover") || !strings.Contains(it.Handoff, "User: after it") {
		t.Errorf("handoff %q, want only the turns since the rollover", it.Handoff)
	}
}

// A chat whose tool slept through its cache stays asleep, reading as ready,
// and the turn that wakes it starts the fresh session with the transfer
// instead of resuming the old one.
func TestAnAsleepChatPastItsCacheWakesOnTheFreshSession(t *testing.T) {
	t.Parallel()
	m, f, clock, prompts := cacheManager(t, time.Hour, big)
	f.resume = true
	m.IdleStop = func(state.Agent) (time.Duration, bool) { return 15 * time.Minute, true }
	say(t, m, "hi", 1)
	waitCacheTimer(t, m, testAgent)
	clock.advance(time.Second)
	for range 11 {
		clock.advance(5 * time.Minute)
	}
	clock.advance(5 * time.Minute) // past the window in one step: the machine slept
	th, _ := m.Thread(testAgent)
	if it := continued(th); it == nil || it.CacheExpired.InPlace {
		t.Fatalf("not carried into a fresh session once the cache expired: %s", summary(th))
	}
	if !m.Asleep(testAgent.Ref()) || th.Session.State != api.ChatReady {
		t.Errorf("asleep = %v, state %s; want it still asleep and ready", m.Asleep(testAgent.Ref()), th.Session.State)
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

// A daemon that starts while an idle project chat's cache is still warm
// compacts it in time, resuming its session; one that starts after it expired
// carries it on from a handoff. When it went idle, and its context then, are
// in the store. An agent's chat, whose tool would start in its machine, is
// only carried on once its cache has expired.
func TestADaemonStartingLaterKnowsWhenTheChatWentIdle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		a     state.Agent
		after time.Duration // since the chat went idle
		want  string        // "in place", "fresh" or ""
	}{
		{"cache still warm", testLead, 30 * time.Minute, "in place"},
		{"cache expired", testLead, 3 * time.Hour, "fresh"},
		{"an agent, cache still warm", testAgent, 30 * time.Minute, ""},
		{"an agent, cache expired", testAgent, 3 * time.Hour, "fresh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := tc.a
			store := openStore(t)
			f1, _ := compactingTool(big, nil)
			m1, _ := newManager(t, store, f1)
			clock := newClock(noon)
			m1.Now, m1.After = clock.Now, clock.After
			m1.CacheTTL = func(state.Agent) time.Duration { return time.Hour }
			if _, err := m1.Send(a, "hi"); err != nil {
				t.Fatal(err)
			}
			waitThread(t, m1, a, "the turn", turnsEnded(1))
			armed(t, clock)
			m1.Close()
			stored, err := store.Chat(context.Background(), a.Project, a.Name)
			if err != nil || !stored.IdleSince.Equal(noon) || stored.IdleContext != big {
				t.Fatalf("stored idle since %s with %d, %v; want noon with %d", stored.IdleSince, stored.IdleContext, err, big)
			}

			later := newClock(noon.Add(tc.after))
			f2, prompts := compactingTool(big, nil)
			f2.resume = true
			m2, _ := newManager(t, store, f2)
			m2.Now, m2.After = later.Now, later.After
			m2.CacheTTL = func(state.Agent) time.Duration { return time.Hour }
			if _, err := m2.Thread(a); err != nil {
				t.Fatal(err)
			}
			wait := armed(t, later)
			if tc.want == "in place" || tc.want == "" {
				if want := 28 * time.Minute; wait != want {
					t.Errorf("compaction %s away, want %s", wait, want)
				}
			}
			later.advance(wait)
			switch tc.want {
			case "in place":
				idleCompactedOf(t, m2, a)
				if got := prompts(); !slices.Equal(got, []string{"session-1: /compact"}) {
					t.Errorf("prompts %q, want /compact on the resumed session", got)
				}
				if n := len(f2.called(acp.MethodSessionResume)); n != 1 {
					t.Errorf("%d resumes, want one", n)
				}
			case "fresh":
				th, _ := m2.Thread(a)
				if it := continued(th); it == nil || it.CacheExpired.InPlace || !strings.Contains(it.Handoff, "User: hi") {
					t.Fatalf("not carried into a fresh session: %s", summary(th))
				}
				if got := prompts(); len(got) != 0 {
					t.Errorf("prompts %q, want none sent to a cold cache", got)
				}
				stored, _ = store.Chat(context.Background(), a.Project, a.Name)
				if !stored.IdleSince.IsZero() || stored.SessionID != "" || stored.Handoff == "" {
					t.Errorf("stored %+v, want the session gone, its handoff kept and no idle time", stored)
				}
			default:
				later.advance(time.Hour) // not carried on at expiry either: the clock was spent
				th, _ := m2.Thread(a)
				if continued(th) != nil || len(prompts()) != 0 || f2.sessionCount() != 0 {
					t.Errorf("an agent's sleeping tool was woken or its session let go: %s, prompts %q", summary(th), prompts())
				}
			}
		})
	}
}

// A turn starting clears the idle time kept in the store: a daemon that
// starts mid-turn has no cache clock to resume.
func TestATurnClearsTheStoredIdleTime(t *testing.T) {
	t.Parallel()
	gate := make(chan struct{})
	var once sync.Once
	f := newFakeTool(func(f *fakeTool, sessionID, text string) acp.PromptResponse {
		if text == "second" {
			once.Do(func() { <-gate })
		}
		f.update(sessionID, fmt.Sprintf(`{"sessionUpdate":"usage_update","used":%d,"size":1000000}`, big))
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, openStore(t), f)
	clock := newClock(noon)
	m.Now, m.After = clock.Now, clock.After
	m.CacheTTL = func(state.Agent) time.Duration { return time.Hour }
	say(t, m, "hi", 1)
	armed(t, clock)
	if _, err := m.Send(testAgent, "second"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the second turn", func(th api.ChatThread) bool { return th.Session.TurnStartedAt != nil })
	stored, _ := m.Store.Chat(context.Background(), testAgent.Project, testAgent.Name)
	close(gate)
	if !stored.IdleSince.IsZero() || stored.IdleContext != 0 {
		t.Errorf("stored idle since %s with %d mid-turn, want none", stored.IdleSince, stored.IdleContext)
	}
}

// A /compact that fails leaves the session as it was, and the marker says so
// rather than claim a summary.
func TestAFailedCompactionSaysSo(t *testing.T) {
	t.Parallel()
	m, f, clock, _ := cacheManager(t, time.Hour, big)
	say(t, m, "hi", 1)
	armed(t, clock)
	f.mu.Lock()
	f.promptErr = &acp.Error{Code: -32603, Message: "overloaded"}
	f.mu.Unlock()
	clock.advance(58 * time.Minute)
	th := waitThread(t, m, testAgent, "the failure", func(th api.ChatThread) bool {
		for _, it := range th.Items {
			if it.Kind == "notice" && strings.HasPrefix(it.Text, "Compacting the idle chat failed") {
				return true
			}
		}
		return false
	})
	if continued(th) != nil {
		t.Errorf("a compaction marker after it failed: %s", summary(th))
	}
	stored, _ := m.Store.Chat(context.Background(), testAgent.Project, testAgent.Name)
	if stored.SessionID != "session-1" || stored.Handoff != "" {
		t.Errorf("stored %+v, want the session kept", stored)
	}
}
