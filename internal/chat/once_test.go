package chat

import (
	"testing"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

const phoneID = "00112233445566778899aabbccddeeff"

func countKind(th api.ChatThread, kind string) int {
	n := 0
	for _, it := range th.Items {
		if it.Kind == kind {
			n++
		}
	}
	return n
}

// A phone that lost the connection before the answer sends its message again:
// the chat has it once, after AgentBox restarted too.
func TestAMessageSentAgainWithItsIDIsSentOnce(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	answer := func(_ *fakeTool, _, _ string) acp.PromptResponse { return acp.PromptResponse{StopReason: "end_turn"} }
	m, _ := newManager(t, store, newFakeTool(answer))
	msg := api.ChatMessageRequest{ID: phoneID, Text: "Fix the login"}
	first, err := m.SendMessage(testAgent, msg)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != phoneID {
		t.Errorf("the message's id = %q, want the one it was sent with", first.ID)
	}
	idle := func(th api.ChatThread) bool { return th.Session.State == api.ChatReady && countKind(th, "user") > 0 }
	waitThread(t, m, testAgent, "the turn to end", idle)
	again, err := m.SendMessage(testAgent, msg)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID || again.Text != first.Text {
		t.Errorf("sent again = %+v, want the first", again)
	}
	th := waitThread(t, m, testAgent, "the chat to be idle", idle)
	if n := countKind(th, "user"); n != 1 {
		t.Errorf("the chat has %d messages, want 1", n)
	}

	// The next message without an ID gets one of its own.
	other, err := m.Send(testAgent, "And the logout")
	if err != nil {
		t.Fatal(err)
	}
	if other.ID == phoneID || other.ID == "" {
		t.Errorf("another message's id = %q", other.ID)
	}
	waitThread(t, m, testAgent, "the second turn to end", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady && countKind(th, "user") == 2 })
	m.Close()

	// AgentBox started again.
	m2, _ := newManager(t, store, newFakeTool(answer))
	if got, err := m2.SendMessage(testAgent, msg); err != nil || got.ID != phoneID {
		t.Fatalf("after a restart = %+v, %v", got, err)
	}
	if got, err := m2.HoldMessage(testAgent, msg); err != nil || got.ID != phoneID {
		t.Fatalf("held after a restart = %+v, %v", got, err)
	}
	if th := waitThread(t, m2, testAgent, "the chat", func(api.ChatThread) bool { return true }); countKind(th, "user")+countKind(th, "aside") != 2 {
		t.Errorf("after a restart the chat has %d messages, want 2", countKind(th, "user")+countKind(th, "aside"))
	}
}

func TestSentSaysWhetherAMessageArrived(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, openStore(t), newFakeTool(func(_ *fakeTool, _, _ string) acp.PromptResponse { return acp.PromptResponse{StopReason: "end_turn"} }))
	if _, ok, err := m.Sent(testAgent, phoneID); ok || err != nil {
		t.Errorf("before it was sent: %v, %v", ok, err)
	}
	if _, err := m.SendMessage(testAgent, api.ChatMessageRequest{ID: phoneID, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if it, ok, err := m.Sent(testAgent, phoneID); !ok || err != nil || it.Text != "hi" {
		t.Errorf("after: %+v, %v, %v", it, ok, err)
	}
	if _, ok, err := m.Sent(testAgent, ""); ok || err != nil {
		t.Errorf("no id: %v, %v", ok, err)
	}
}

func TestAMessageTellingAnAgentIsNotedOnce(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, openStore(t), newFakeTool(func(_ *fakeTool, _, _ string) acp.PromptResponse { return acp.PromptResponse{} }))
	lead := state.Agent{Project: testAgent.Project, Name: state.LeadName, AI: testAgent.AI, Role: state.RoleLead}
	for range 2 {
		it, err := m.Told(lead, phoneID, "agent-02", "Fix the login", 0, nil)
		if err != nil || it.ID != phoneID {
			t.Fatalf("Told = %+v, %v", it, err)
		}
	}
	if th := waitThread(t, m, lead, "the notice", func(th api.ChatThread) bool { return countKind(th, "notice") > 0 }); countKind(th, "notice") != 1 {
		t.Errorf("%d notices, want 1", countKind(th, "notice"))
	}
}

func TestAMessageIDIsHex(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, openStore(t), newFakeTool(func(_ *fakeTool, _, _ string) acp.PromptResponse { return acp.PromptResponse{} }))
	for _, id := range []string{"short", "../../../../etc/passwd", "ZZ112233445566778899aabbccddeeff"} {
		if _, err := m.SendMessage(testAgent, api.ChatMessageRequest{ID: id, Text: "hi"}); err == nil {
			t.Errorf("id %q was taken", id)
		}
	}
}
