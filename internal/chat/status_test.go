package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

func TestRuleRoute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text string
		want route
	}{
		// Plain progress questions: the side responder's.
		{"how's it going?", routeAsk},
		{"How’s it going", routeAsk},
		{"hey, how is it going?", routeAsk},
		{"status?", routeAsk},
		{"any update?", routeAsk},
		{"did the tests pass?", routeAsk},
		{"did tests pass", routeAsk},
		{"is CI green?", routeAsk},
		{"is the PR up yet?", routeAsk},
		{"what are you working on?", routeAsk},
		{"are you done?", routeAsk},
		{"how far along are you?", routeAsk},
		{"ETA?", routeAsk},
		// Requests, however they're phrased: the agent's.
		{"can you also add a test for the parser?", routeTell},
		{"could you check the build?", routeTell},
		{"please run the linter", routeTell},
		{"why don't you use the existing helper?", routeTell},
		{"stop, that's the wrong file", routeTell},
		{"use pnpm instead of npm", routeTell},
		{"Also update the changelog.", routeTell},
		{"the API key is in .env.local", routeTell},
		{"/compact", routeTell},
		{"", routeTell},
		{strings.Repeat("is this a very long message? ", 20), routeTell},
		// Questions the rules can't place: the cheap model's call.
		{"why did you delete the migration?", routeUnsure},
		{"did you look at the flaky test in ci.yml?", routeUnsure},
		{"which approach did you pick for the cache?", routeUnsure},
		{"the second commit looks odd?", routeUnsure},
	} {
		if got := ruleRoute(tc.text); got != tc.want {
			t.Errorf("ruleRoute(%q) = %d, want %d", tc.text, got, tc.want)
		}
	}
}

// In a project's lead's chat, plain questions about its agents and their
// pull requests are the side responder's too; orders stay the lead's. An
// agent's own chat goes by ruleRoute alone.
func TestLeadRuleRoute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text  string
		want  route
		agent route // the same message in an agent's chat
	}{
		{"how are the agents doing?", routeAsk, routeUnsure},
		{"How are all the agents going right now?", routeAsk, routeUnsure},
		{"how's agent-12 doing?", routeAsk, routeUnsure},
		{"is agent-12 done?", routeAsk, routeUnsure},
		{"is agent 12 finished yet?", routeAsk, routeUnsure},
		{"are agent-3 and agent-4 still working?", routeAsk, routeUnsure},
		{"what is agent-12 working on?", routeAsk, routeUnsure},
		{"what's everyone doing", routeAsk, routeUnsure},
		{"any PRs ready?", routeAsk, routeUnsure},
		{"any pull requests ready to merge?", routeAsk, routeUnsure},
		{"are the PRs green?", routeAsk, routeUnsure},
		{"anything to review?", routeAsk, routeUnsure},
		{"which agents are stuck?", routeAsk, routeUnsure},
		{"who's waiting on me?", routeAsk, routeUnsure},
		{"has agent-12 opened a PR yet?", routeAsk, routeUnsure},
		{"does anyone need me?", routeAsk, routeUnsure},
		{"any update on agent-12?", routeAsk, routeUnsure},
		{"agents status?", routeAsk, routeUnsure},
		// What an agent's chat takes for a question, a lead's does too.
		{"how's it going?", routeAsk, routeAsk},
		{"did the tests pass?", routeAsk, routeAsk},
		// Orders.
		{"tell agent-12 to rebase", routeTell, routeTell},
		{"tell agent-12 to rebase, ok?", routeTell, routeUnsure},
		{"ask agent-12 if it is done?", routeTell, routeUnsure},
		{"can you check how the agents are doing?", routeTell, routeTell},
		{"can you check agent-12?", routeTell, routeTell},
		{"please check whether any PRs are ready", routeTell, routeTell},
		{"merge the PRs that are ready", routeTell, routeTell},
		{"is agent-12 done? if so merge its PR", routeUnsure, routeUnsure},
		{"how are the agents doing? tell agent-12 to rebase", routeUnsure, routeUnsure},
		{"stop agent-12", routeTell, routeTell},
		// The model's call.
		{"why did agent-12 drop the migration?", routeUnsure, routeUnsure},
		{"is the reminders page done?", routeUnsure, routeUnsure},
	} {
		if got := leadRuleRoute(tc.text); got != tc.want {
			t.Errorf("leadRuleRoute(%q) = %d, want %d", tc.text, got, tc.want)
		}
		if got := ruleRoute(tc.text); got != tc.agent {
			t.Errorf("ruleRoute(%q) = %d, want %d", tc.text, got, tc.agent)
		}
	}
}

// A lead's snapshot opens with its agents, whole, however long its own chat
// is, under the lead's rules; the same question to an agent is asked as ever.
func TestLeadStatusSnapshot(t *testing.T) {
	t.Parallel()
	for _, lead := range []bool{true, false} {
		store := openStore(t)
		f := newSteeringTool(answerHello)
		m, _ := newManager(t, store, f)
		asker := &statusAsker{answer: "Reminders page is done."}
		m.StatusAsk = asker.ask
		facts := strings.Repeat("x", StatusLeadFacts-len("the last agent")) + "the last agent"
		m.StatusFacts = func(context.Context, state.Agent) string { return facts }
		a := testAgent
		if lead {
			a.Role = state.RoleLead
		}
		held := make(chan struct{})
		f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
			f.update(s, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"On it."}}`)
			<-held
			return acp.PromptResponse{StopReason: "end_turn"}
		})
		if _, err := m.Send(a, strings.Repeat("the lead's own long chat ", 2000)); err != nil {
			t.Fatal(err)
		}
		waitThread(t, m, a, "the turn", func(th api.ChatThread) bool { return th.Session.State == api.ChatRunning })
		question, intent := "is agent-12 done?", api.ChatIntentAuto
		if !lead {
			question = "how's it going?"
		}
		before := time.Now()
		if it, err := m.SendMessage(a, api.ChatMessageRequest{Text: question, Intent: intent}); err != nil || it.Kind != "status" {
			t.Fatalf("lead %v: %q = %+v, %v; want a status question", lead, question, it, err)
		}
		th := waitThread(t, m, a, "the answer", statusIs(api.ChatStatusAnswered))
		prompt := asker.asked()[0]
		if strings.Contains(prompt, "the last agent") != lead || strings.Contains(prompt, "The project's agents") != lead || strings.Contains(prompt, "## From AgentBox") == lead {
			t.Errorf("lead %v: the wrong facts in the prompt", lead)
		}
		if strings.HasPrefix(prompt, statusLeadRules) != lead || strings.HasPrefix(prompt, statusRules) == lead {
			t.Errorf("lead %v: the prompt opens %q", lead, headText(prompt, 80))
		}
		if strings.Contains(prompt, "ROUTE:") {
			t.Errorf("lead %v: a plain question was put to the model to route", lead)
		}
		if most := statusLeadSnapshotCap + len(statusLeadRules) + 200; len(prompt) > most {
			t.Errorf("lead %v: the prompt is %d bytes, want at most %d", lead, len(prompt), most)
		}
		if at := statusOf(th).Status.AsOf; lead && (at == nil || at.Before(before.Add(-time.Second))) {
			t.Errorf("a lead's answer is as of %v, want when its agents were read", at)
		}
		close(held)
		waitThread(t, m, a, "the turn to end", turnsEnded(1))
	}
}

// What a lead's snapshot says an agent is doing: from the chat held, and for
// one nothing holds, from the store, without loading it.
func TestGlance(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newSteeringTool(answerHello)
	m, _ := newManager(t, store, f)
	_, release := busyAgent(t, f, m)
	defer release()
	g := m.Glance(context.Background(), testAgent)
	if g.Step != "Run the tests (1 of 2 done)" || !strings.Contains(g.Said, "moving on to the CLI") || g.Last.IsZero() || g.Doing != "" {
		t.Errorf("a working agent's glance = %+v", g)
	}
	release()
	waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))

	// A message to it since doesn't hide what it said.
	if err := store.SaveChatItems(context.Background(), testAgent.Project, testAgent.Name, []state.ChatItem{
		{ID: "later", Position: 1 << 40, Data: []byte(`{"id":"later","kind":"user","text":"thanks"}`)}}); err != nil {
		t.Fatal(err)
	}
	cold, _ := newManager(t, store, f)
	g = cold.Glance(context.Background(), testAgent)
	if !strings.Contains(g.Said, "moving on to the CLI") || g.Last.IsZero() {
		t.Errorf("a glance from the store = %+v", g)
	}
	if cold.existing(testAgent.Ref()) != nil {
		t.Error("a glance loaded the conversation")
	}

	now := time.Now()
	g = glance([]*api.ChatItem{
		{Kind: "tool", CreatedAt: now, UpdatedAt: now, Tool: &api.ChatTool{Title: "Run tests", Command: "go test ./...", Status: "in_progress"}},
		{Kind: "tool", Parent: "x", Tool: &api.ChatTool{Title: "a subagent's", Status: "in_progress"}},
		{Kind: "tool", Permission: &api.ChatPermission{Title: "Delete the bucket?"}, Tool: &api.ChatTool{Status: "completed"}},
		{Kind: "status", UpdatedAt: now.Add(time.Hour)},
	}, true)
	if g.Doing != "go test ./..." || g.Permission != "Delete the bucket?" || !g.Last.Equal(now) {
		t.Errorf("glance = %+v", g)
	}
}

func TestParseRoute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in    string
		route route
		body  string
	}{
		{"ROUTE: ASK\nIt is running the tests, as of 1m ago.", routeAsk, "It is running the tests, as of 1m ago."},
		{"**ROUTE: ASK**\n\nFine.", routeAsk, "Fine."},
		{"ROUTE: TELL", routeTell, ""},
		{"ROUTE: TELL\nbut here's an answer anyway", routeTell, ""},
		{"ROUTE: ASK", routeAsk, ""},
		{"It is running the tests.", routeTell, "It is running the tests."},
		{"", routeTell, ""},
	} {
		r, body := parseRoute(tc.in)
		if r != tc.route || body != tc.body {
			t.Errorf("parseRoute(%q) = %d, %q; want %d, %q", tc.in, r, body, tc.route, tc.body)
		}
	}
}

// statusAsker is a cheap model for tests: it answers with answer (or fails
// with err), and keeps every prompt it was given.
type statusAsker struct {
	mu      sync.Mutex
	answer  string
	err     error
	prompts []string
	models  []string
}

func (s *statusAsker) ask(_ context.Context, _ state.Agent, model, prompt string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prompts = append(s.prompts, prompt)
	s.models = append(s.models, model)
	return s.answer, model, s.err
}

func (s *statusAsker) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.prompts...)
}

// busyAgent starts a turn that does some work — a todo list, a test run, a
// message — and then holds until release closes.
func busyAgent(t *testing.T, f *fakeTool, m *Manager) (user api.ChatItem, release func()) {
	t.Helper()
	held := make(chan struct{})
	f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, `{"sessionUpdate":"plan","entries":[{"content":"Write the parser","priority":"high","status":"completed"},{"content":"Run the tests","priority":"high","status":"in_progress"}]}`)
		f.update(s, `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"go test ./parser","kind":"execute","status":"completed","rawInput":{"command":"go test ./parser"}}`)
		f.update(s, `{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"ok  \tparser\t0.41s"}}]}`)
		f.update(s, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"The parser tests pass; moving on to the CLI."}}`)
		<-held
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	user, err := m.Send(testAgent, "Write a parser for the config format")
	if err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to be at work", func(th api.ChatThread) bool {
		return th.Session.State == api.ChatRunning && strings.Contains(find(th, "assistant", 0).Text, "moving on")
	})
	var once sync.Once
	return user, func() { once.Do(func() { close(held) }) }
}

func statusOf(th api.ChatThread) *api.ChatItem {
	for i := len(th.Items) - 1; i >= 0; i-- {
		if th.Items[i].Kind == "status" {
			return &th.Items[i]
		}
	}
	return nil
}

func statusIs(state string) func(api.ChatThread) bool {
	return func(th api.ChatThread) bool {
		it := statusOf(th)
		return it != nil && it.Status.State == state
	}
}

// The guarantee: a question asked mid-turn is answered without the working
// model ever seeing it or its answer — no steer, no second prompt, nothing in
// the handoff a fresh session would read — and the answer comes from a
// snapshot of what the chat already holds.
func TestStatusQuestionNeverReachesTheAgent(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newSteeringTool(answerHello)
	m, _ := newManager(t, store, f)
	asker := &statusAsker{answer: "It is running the tests; the parser's pass (as of just now)."}
	m.StatusAsk = asker.ask
	m.StatusFacts = func(context.Context, state.Agent) string { return "Pull request #12: checks passing" }
	_, release := busyAgent(t, f, m)
	defer release()

	item, err := m.SendMessage(testAgent, api.ChatMessageRequest{Text: "how's it going?", Intent: api.ChatIntentAsk})
	if err != nil {
		t.Fatal(err)
	}
	if item.Kind != "status" || item.Status == nil || !item.Status.Asked || item.Text != "how's it going?" {
		t.Fatalf("the question = %+v, want a status item asked from the composer", item)
	}
	th := waitThread(t, m, testAgent, "the answer", statusIs(api.ChatStatusAnswered))
	got := statusOf(th)
	if got.Status.Answer != asker.answer || got.Status.Model != "haiku" || got.Status.AsOf == nil {
		t.Errorf("status = %+v, want the cheap model's answer, on haiku, with its as-of time", got.Status)
	}

	// What the cheap model read: the snapshot, and only that.
	prompts := asker.asked()
	if len(prompts) != 1 {
		t.Fatalf("the cheap model was asked %d times, want once", len(prompts))
	}
	for _, want := range []string{"Write a parser for the config format", "[in_progress] Run the tests", "go test ./parser", "ok  \tparser", "The parser tests pass", "Pull request #12: checks passing", "how's it going?", "I can't tell from the transcript", "how old"} {
		if !strings.Contains(strings.ReplaceAll(prompts[0], "ok parser", "ok  \tparser"), want) && !strings.Contains(prompts[0], oneLine(want)) {
			t.Errorf("the snapshot prompt lacks %q:\n%s", want, prompts[0])
		}
	}

	// The working model: one prompt, its own, and nothing steered into it.
	time.Sleep(50 * time.Millisecond)
	if n := f.steerCount(); n != 0 {
		t.Errorf("%d messages were steered into the turn, want none: %q", n, f.steeredTexts())
	}
	for _, p := range f.called(acp.MethodSessionPrompt) {
		if strings.Contains(string(p), "how's it going") || strings.Contains(string(p), "running the tests;") {
			t.Errorf("the working model was given the question or its answer: %s", p)
		}
	}

	release()
	th = waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))
	if n := len(f.called(acp.MethodSessionPrompt)); n != 1 {
		t.Errorf("%d prompts, want 1: the question must not start a turn of its own", n)
	}
	items := make([]*api.ChatItem, len(th.Items))
	for i := range th.Items {
		items[i] = &th.Items[i]
	}
	if h := Handoff(items, ""); strings.Contains(h, "how's it going") || strings.Contains(h, "running the tests;") {
		t.Errorf("the handoff a fresh session would read holds the status question:\n%s", h)
	}
}

// A plain send the rules can't place goes to the cheap model, which answers
// it when it is a question…
func TestUnsureQuestionIsAnswered(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newSteeringTool(answerHello)
	m, _ := newManager(t, store, f)
	asker := &statusAsker{answer: "ROUTE: ASK\nIt chose an LRU cache (2m ago)."}
	m.StatusAsk = asker.ask
	_, release := busyAgent(t, f, m)
	defer release()

	item, err := m.SendMessage(testAgent, api.ChatMessageRequest{Text: "which approach did you pick for the cache?", Intent: api.ChatIntentAuto})
	if err != nil {
		t.Fatal(err)
	}
	if item.Kind != "status" || item.Status.Asked {
		t.Fatalf("item = %+v, want a status question AgentBox picked out", item)
	}
	th := waitThread(t, m, testAgent, "the answer", statusIs(api.ChatStatusAnswered))
	if got := statusOf(th).Status.Answer; got != "It chose an LRU cache (2m ago)." {
		t.Errorf("answer = %q, without the route line", got)
	}
	if p := asker.asked(); len(p) != 1 || !strings.Contains(p[0], "ROUTE: ASK") {
		t.Errorf("the cheap model wasn't asked to decide: %q", p)
	}
	if n := f.steerCount(); n != 0 {
		t.Errorf("%d steers, want none", n)
	}
}

// …and steers it, as today, when it is an instruction, when it can't say, or
// when it fails.
func TestUnsureInstructionIsSteered(t *testing.T) {
	t.Parallel()
	for name, asker := range map[string]*statusAsker{
		"tell":   {answer: "ROUTE: TELL"},
		"unsure": {answer: "Hmm, maybe a question."},
		"failed": {err: errors.New("the adapter wouldn't start")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := openStore(t)
			f := newSteeringTool(answerHello)
			m, _ := newManager(t, store, f)
			m.StatusAsk = asker.ask
			user, release := busyAgent(t, f, m)
			defer release()

			if _, err := m.SendMessage(testAgent, api.ChatMessageRequest{Text: "why did you delete the migration?", Intent: api.ChatIntentAuto}); err != nil {
				t.Fatal(err)
			}
			if got := f.waitSteer(t); !strings.Contains(got, "why did you delete the migration?") {
				t.Errorf("steered %q", got)
			}
			th := waitThread(t, m, testAgent, "the question to be steered", statusIs(api.ChatStatusSteered))
			st := statusOf(th)
			if !st.Hidden {
				t.Errorf("a steered status item is shown: %+v", st)
			}
			aside := find(th, "aside", 0)
			if aside.Text != "why did you delete the migration?" || aside.Turn != user.ID || st.Status.SentItem != aside.ID {
				t.Errorf("aside = %+v, status = %+v: want the message as an aside of the running turn", aside, st.Status)
			}
		})
	}
}

// Every send that isn't the composer's plain or Ask send — the lead telling an
// agent something, a wake, the CLI — carries no intent and is steered as it
// always was, without asking any model; so is an instruction the rules place,
// and a message with a picture.
func TestTellIsSteeredWithoutAModel(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newSteeringTool(answerHello)
	m, _ := newManager(t, store, f)
	asker := &statusAsker{answer: "ROUTE: ASK\nno"}
	m.StatusAsk = asker.ask
	_, release := busyAgent(t, f, m)
	defer release()

	for _, msg := range []api.ChatMessageRequest{
		{Text: "how's it going?"}, // no intent: tell
		{Text: "how's it going?", Intent: api.ChatIntentTell},
		{Text: "please also add a test", Intent: api.ChatIntentAuto},
		{Text: "/compact", Intent: api.ChatIntentAsk},
	} {
		it, err := m.SendMessage(testAgent, msg)
		if err != nil {
			t.Fatal(err)
		}
		if it.Kind != "aside" {
			t.Errorf("%+v went to %s, want an aside", msg, it.Kind)
		}
	}
	if p := asker.asked(); len(p) != 0 {
		t.Errorf("the cheap model was asked %d times, want never", len(p))
	}
}

// Between turns a plain send starts the next turn, as it always did; Ask is
// still answered on the side.
func TestIdleAgent(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newSteeringTool(answerHello)
	m, _ := newManager(t, store, f)
	asker := &statusAsker{answer: "It said hello (just now)."}
	m.StatusAsk = asker.ask
	if _, err := m.Send(testAgent, "hi"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn", turnsEnded(1))

	it, err := m.SendMessage(testAgent, api.ChatMessageRequest{Text: "how's it going?", Intent: api.ChatIntentAuto})
	if err != nil || it.Kind != "user" {
		t.Fatalf("a plain send between turns = %+v, %v; want a turn", it, err)
	}
	waitThread(t, m, testAgent, "the second turn", turnsEnded(2))
	it, err = m.SendMessage(testAgent, api.ChatMessageRequest{Text: "what did you say?", Intent: api.ChatIntentAsk})
	if err != nil || it.Kind != "status" {
		t.Fatalf("Ask between turns = %+v, %v; want a status question", it, err)
	}
	waitThread(t, m, testAgent, "the answer", statusIs(api.ChatStatusAnswered))
	if n := len(f.called(acp.MethodSessionPrompt)); n != 2 {
		t.Errorf("%d prompts, want 2: Ask must not start a turn", n)
	}
}

// Send to agent: the question becomes a message, once.
func TestStatusQuestionSentOnToTheAgent(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newSteeringTool(answerHello)
	m, _ := newManager(t, store, f)
	m.StatusAsk = (&statusAsker{answer: "I can't tell from the transcript."}).ask
	_, release := busyAgent(t, f, m)
	defer release()

	item, err := m.SendMessage(testAgent, api.ChatMessageRequest{Text: "did you see the flaky test?", Intent: api.ChatIntentAsk})
	if err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the answer", statusIs(api.ChatStatusAnswered))
	text, err := m.StatusQuestion(testAgent, item.ID)
	if err != nil || text != "did you see the flaky test?" {
		t.Fatalf("StatusQuestion = %q, %v", text, err)
	}
	if _, err := m.StatusQuestion(testAgent, item.ID); err == nil {
		t.Error("the same question could be sent twice")
	}
	sent, err := m.SendMessage(testAgent, api.ChatMessageRequest{Text: text, Intent: api.ChatIntentTell})
	if err != nil {
		t.Fatal(err)
	}
	m.StatusSent(testAgent, item.ID, sent.ID)
	if got := f.waitSteer(t); !strings.Contains(got, "did you see the flaky test?") {
		t.Errorf("steered %q", got)
	}
	th := waitThread(t, m, testAgent, "the question marked sent", func(th api.ChatThread) bool {
		return statusOf(th).Status.SentItem == sent.ID
	})
	if statusOf(th).Hidden {
		t.Error("a status question sent on was hidden; its answer should stay")
	}
	if _, err := m.StatusQuestion(testAgent, find(th, "user", 0).ID); err == nil {
		t.Error("an ordinary message could be sent as a status question")
	}
}

// The snapshot is capped, however much the chat holds, and keeps the newest.
func TestStatusSnapshotIsCapped(t *testing.T) {
	t.Parallel()
	m := &Manager{}
	c := &conversation{m: m, loaded: true, agent: testAgent, byID: map[string]*api.ChatItem{}, dirty: map[string]bool{}, unsaved: map[string]bool{}}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	add := func(it *api.ChatItem) {
		it.ID = newID()
		c.items = append(c.items, it)
	}
	add(&api.ChatItem{Kind: "user", Text: strings.Repeat("task ", 2000), CreatedAt: now.Add(-time.Hour)})
	for i := range 200 {
		at := now.Add(-time.Duration(200-i) * time.Minute)
		add(&api.ChatItem{Kind: "tool", UpdatedAt: at, Tool: &api.ChatTool{Title: "step", Status: "completed", Command: strings.Repeat("x", 5000), Output: strings.Repeat("y", 5000)}})
		add(&api.ChatItem{Kind: "assistant", UpdatedAt: at, Text: strings.Repeat("said ", 1000)})
	}
	add(&api.ChatItem{Kind: "tool", UpdatedAt: now.Add(-2 * time.Second), Tool: &api.ChatTool{Title: "the newest call", Status: "in_progress"}})
	snap, asOf := c.snapshot(now)
	if len(snap) > statusSnapshotCap {
		t.Errorf("snapshot is %d bytes, want at most %d", len(snap), statusSnapshotCap)
	}
	if !asOf.Equal(now.Add(-2 * time.Second)) {
		t.Errorf("as of %v, want the newest item's time", asOf)
	}
	if !strings.Contains(snap, "the newest call") || !strings.Contains(snap, "(just now)") {
		t.Errorf("the snapshot lost the newest tool call:\n%s", headText(snap, 2000))
	}
	if n := strings.Count(snap, "] step"); n > statusTools {
		t.Errorf("%d tool calls, want at most %d", n, statusTools)
	}
}

// The real cheap-model path: a throwaway session on the agent's own tool, on
// its cheap model, booked in the ledger as a status answer.
func TestStatusAnswerIsBookedInTheLedger(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	live := newSteeringTool(answerHello)
	var asked string
	var mu sync.Mutex
	aside := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
		mu.Lock()
		asked = text
		mu.Unlock()
		f.update(s, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Running the tests (just now)."}}`)
		f.update(s, `{"sessionUpdate":"usage_update","used":4000,"size":200000,"cost":{"amount":0.002,"currency":"USD"}}`)
		return acp.PromptResponse{StopReason: "end_turn", Usage: &acp.Usage{InputTokens: 3500, OutputTokens: 40, TotalTokens: 3540}}
	})
	m := asideManager(t, store, live, aside)
	_, release := busyAgent(t, live, m)
	defer release()

	if _, err := m.SendMessage(testAgent, api.ChatMessageRequest{Text: "status?", Intent: api.ChatIntentAuto}); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, testAgent, "the answer", statusIs(api.ChatStatusAnswered))
	if st := statusOf(th).Status; st.Answer != "Running the tests (just now)." || st.Model != "haiku" {
		t.Errorf("status = %+v", st)
	}
	mu.Lock()
	if !strings.Contains(asked, "<snapshot>") || !strings.Contains(asked, "status?") {
		t.Errorf("the aside session was asked %q", asked)
	}
	mu.Unlock()
	var row *state.TokenRow
	deadline := time.Now().Add(5 * time.Second)
	for row == nil && time.Now().Before(deadline) {
		rows, err := store.TokenRows(context.Background(), state.TokenFilter{}, 100)
		if err != nil {
			t.Fatal(err)
		}
		for i := range rows {
			if rows[i].Kind == state.TokensStatus {
				row = &rows[i]
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if row == nil {
		t.Fatal("no status row in the ledger")
	}
	if row.Agent != testAgent.Name || row.Total() == 0 {
		t.Errorf("ledger row = %+v", row)
	}
	if n := live.steerCount(); n != 0 {
		t.Errorf("%d steers into the working session, want none", n)
	}
}
