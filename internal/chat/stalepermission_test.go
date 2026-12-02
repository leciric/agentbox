package chat

import (
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A card in a lead's chat, or an agent's own request, that stays waiting
// after the request is over marks its session as needing the user for good
// (daemon/sessionstatus.go). These are the ways one was left open.

// stalePermissions is a manager whose agent asks permission for "t1" when
// prompted "Run the tests", then waits for proceed and, once that closes,
// for finish; each change to the request is shown in the lead PermissionChanged
// names at the time, testLead unless route says otherwise.
type stalePermissions struct {
	m               *Manager
	proceed, finish chan struct{}
	asked           chan string
	mu              sync.Mutex
	route           state.Agent
}

func newStalePermissions(t *testing.T, endTool bool) *stalePermissions {
	t.Helper()
	s := &stalePermissions{proceed: make(chan struct{}), finish: make(chan struct{}), asked: make(chan string, 1), route: testLead}
	f := newFakeTool(func(f *fakeTool, sid, text string) acp.PromptResponse {
		if text != "Run the tests" {
			return acp.PromptResponse{StopReason: "end_turn"}
		}
		f.update(sid, `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"Run the tests","kind":"execute","status":"pending","rawInput":{"command":["bash","-lc","npm test"]}}`)
		go func() { s.asked <- f.ask(sid, `{"toolCallId":"t1"}`) }()
		<-s.proceed
		if endTool {
			// The tool went on without the answer: its call ended while the
			// request still waited.
			f.update(sid, `{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"failed"}`)
		}
		<-s.finish
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, openStore(t), f)
	s.m = m
	changes := make(chan api.ChatAgentPermission, 64)
	m.PermissionChanged = func(_ state.Agent, p api.ChatAgentPermission) { changes <- p }
	done := make(chan struct{})
	go func() {
		defer close(done)
		for p := range changes {
			s.mu.Lock()
			lead := s.route
			s.mu.Unlock()
			if err := m.ShowAgentPermission(lead, p); err != nil {
				t.Error(err)
			}
		}
	}()
	t.Cleanup(func() {
		select {
		case <-s.proceed:
		default:
			close(s.proceed)
		}
		select {
		case <-s.finish:
		default:
			close(s.finish)
		}
		waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))
		close(changes)
		<-done
	})
	if _, err := m.Send(testAgent, "Run the tests"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the request", func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })
	waitThread(t, m, testLead, "the card", func(th api.ChatThread) bool { return len(cards(th)) == 1 })
	return s
}

// A tool whose call ends while its permission request waits has gone on
// without the answer: the request, in the agent's chat and its card in the
// lead's, is given up there and then, not when the turn ends.
func TestARequestWhoseToolCallEndedIsGivenUp(t *testing.T) {
	t.Parallel()
	s := newStalePermissions(t, true)
	close(s.proceed)
	select {
	case got := <-s.asked:
		if got != "cancelled" {
			t.Errorf("the tool's request was answered %q, want cancelled", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the tool's request was never given up")
	}
	th := waitThread(t, s.m, testAgent, "the request to be given up", func(th api.ChatThread) bool {
		return find(th, "permission", 0).Permission.Outcome == "cancelled"
	})
	if th.Session.State != api.ChatRunning {
		t.Errorf("the agent's chat is %q with its turn still running, want running", th.Session.State)
	}
	waitThread(t, s.m, testLead, "the card to settle", func(th api.ChatThread) bool {
		return cards(th)[0].AgentPermission.Permission.Outcome == "cancelled"
	})
	if att := s.m.Attention(testAgent.Ref()); att.Permissions != 0 {
		t.Errorf("the agent's Attention() = %+v, want nothing waiting", att)
	}
	if att := s.m.Attention(testLead.Ref()); att.AgentPermissions != 0 {
		t.Errorf("the lead's Attention() = %+v, want nothing waiting", att)
	}
}

// A subagent that ends while a request about one of its tool calls waits has
// gone on without the answer: the request is given up there and then, as when
// the call itself ends, not when the main turn does.
func TestARequestOfASubagentThatEndedIsGivenUp(t *testing.T) {
	t.Parallel()
	proceed, finish, asked := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	f := newFakeTool(func(f *fakeTool, sid, text string) acp.PromptResponse {
		f.update(sid, `{"sessionUpdate":"subagent_spawned","subagentSessionId":"task-1","name":"general-purpose","task":"run the tests"}`)
		f.update("task-1", `{"sessionUpdate":"tool_call","toolCallId":"sub-1","title":"npm test","kind":"execute","status":"pending"}`)
		go func() { asked <- f.ask("task-1", `{"toolCallId":"sub-1"}`) }()
		<-proceed
		f.update(sid, `{"sessionUpdate":"subagent_state_update","subagentSessionId":"task-1","state":"failed"}`)
		<-finish
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, openStore(t), f)
	if _, err := m.Send(testAgent, "Run the tests"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the request", func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })
	close(proceed)
	select {
	case got := <-asked:
		if got != "cancelled" {
			t.Errorf("the subagent's request was answered %q, want cancelled", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the subagent's request was never given up")
	}
	th := waitThread(t, m, testAgent, "the request to be given up", func(th api.ChatThread) bool {
		return find(th, "permission", 0).Permission.Outcome == "cancelled"
	})
	if th.Session.State != api.ChatRunning {
		t.Errorf("the agent's chat is %q with its turn still running, want running", th.Session.State)
	}
	if att := m.Attention(testAgent.Ref()); att.Permissions != 0 {
		t.Errorf("the agent's Attention() = %+v, want nothing waiting", att)
	}
	close(finish)
	waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))
}

// A request settled while the daemon routes the agent's changes to another
// session of the lead (its session closed, or another became the most
// recently active) settles the card the first one showed.
func TestARequestSettledInAnotherSessionSettlesItsCard(t *testing.T) {
	t.Parallel()
	s := newStalePermissions(t, false)
	other := testLead
	other.Name = state.LeadName + ".s2"
	if _, err := s.m.Thread(other); err != nil { // held in memory, as an open session is
		t.Fatal(err)
	}
	s.mu.Lock()
	s.route = other
	s.mu.Unlock()
	th, _ := s.m.Thread(testAgent)
	if _, err := s.m.Answer(testAgent, find(th, "permission", 0).ID, "allow-once"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, s.m, testLead, "the card to settle", func(th api.ChatThread) bool {
		return cards(th)[0].AgentPermission.Permission.Outcome == "allow-once"
	})
	if att := s.m.Attention(testLead.Ref()); att.AgentPermissions != 0 {
		t.Errorf("the lead's Attention() = %+v, want nothing waiting", att)
	}
	if th, _ := s.m.Thread(other); len(cards(th)) != 0 {
		t.Errorf("the other session shows %d cards for a request it never showed", len(cards(th)))
	}
}

// A card still waiting can be dismissed by hand: it alone settles, as
// cancelled and dismissed, and the agent's own request is left as it is. A
// later answer to the request doesn't open it again.
func TestDismissingAnAgentsPermissionCard(t *testing.T) {
	t.Parallel()
	s := newStalePermissions(t, false)
	lead, _ := s.m.Thread(testLead)
	card := cards(lead)[0]
	got, err := s.m.DismissAgentPermission(testLead, card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p := got.AgentPermission; p.Permission.Outcome != "cancelled" || !p.Dismissed {
		t.Errorf("the dismissed card is %+v", p)
	}
	if att := s.m.Attention(testLead.Ref()); att.AgentPermissions != 0 {
		t.Errorf("the lead's Attention() = %+v once dismissed, want nothing waiting", att)
	}
	if att := s.m.Attention(testAgent.Ref()); att.Permissions != 1 {
		t.Errorf("the agent's Attention() = %+v, want its request left waiting", att)
	}
	if _, err := s.m.DismissAgentPermission(testLead, "nope"); err == nil {
		t.Error("dismissed a card that isn't there")
	}
	if _, err := s.m.Answer(testAgent, card.AgentPermission.Item, "allow-once"); err != nil {
		t.Fatal(err)
	}
	if got := <-s.asked; got != "allow-once" {
		t.Errorf("the agent's request was answered %q", got)
	}
	close(s.proceed)
	close(s.finish)
	waitThread(t, s.m, testAgent, "the turn to end", turnsEnded(1))
	lead, _ = s.m.Thread(testLead)
	if p := cards(lead)[0].AgentPermission; p.Permission.Outcome != "cancelled" || !p.Dismissed {
		t.Errorf("the dismissed card became %+v", p)
	}
}
