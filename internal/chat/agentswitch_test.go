package chat

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// An agent's chat switches tool at once, between turns: the old session ends,
// the record the daemon moved is the one the chat runs, and the new tool's
// first prompt carries the conversation it never saw.
func TestAgentSwitchesToolAtOnceAndHandsTheConversationOver(t *testing.T) {
	t.Parallel()
	f := newFakeTool(answerHello)
	m, store, rec := newRunnerManager(t, f)
	if _, err := m.Send(testAgent, "remember the word pelican"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the first turn", turnsEnded(1))

	codex := testAgent
	codex.AI, codex.CodexAccount = "codex", "work"
	s, err := m.SwitchTool(testAgent, "codex", func() (state.Agent, error) { return codex, nil })
	if err != nil {
		t.Fatal(err)
	}
	if s.Tool != "codex" || s.NextTool != "" || s.State != api.ChatOff {
		t.Errorf("session tool %q, next %q, state %q; want codex at once, its session not started", s.Tool, s.NextTool, s.State)
	}
	stored, err := store.Chat(context.Background(), testAgent.Project, testAgent.Name)
	if err != nil || stored.SessionID != "" || !strings.Contains(stored.Handoff, "pelican") || !strings.Contains(stored.Handoff, "from Claude Code to Codex") {
		t.Fatalf("stored session %q, handoff %q (%v); want no session, the conversation handed over", stored.SessionID, stored.Handoff, err)
	}

	if _, err := m.Send(codex, "what was the word?"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, codex, "the second turn", turnsEnded(2))
	if got := rec.launched(); !slices.Equal(got, []string{"claude", "codex"}) {
		t.Errorf("launched %v, want claude then codex", got)
	}
	if n := len(f.called(acp.MethodSessionResume)); n != 0 {
		t.Errorf("%d sessions resumed, want none: another tool can't resume the old one", n)
	}
	if prompt := promptText(t, f, 1); !strings.Contains(prompt, "pelican") || !strings.HasSuffix(prompt, "what was the word?") {
		t.Errorf("the new tool's first prompt = %q, want the conversation before the message", prompt)
	}
	if notice := find(th, "notice", 0); !strings.Contains(notice.Text, "Switched from Claude Code to Codex") || notice.Handoff == "" {
		t.Errorf("notice = %+v, want it to say the tool changed, with the handoff", notice)
	}
	if stored, _ := store.Chat(context.Background(), testAgent.Project, testAgent.Name); stored.Handoff != "" {
		t.Errorf("handoff still stored after the first prompt: %d bytes", len(stored.Handoff))
	}
}

// A turn running refuses the switch before the agent is touched, and a
// failure to move the agent leaves the chat as it was.
func TestAgentSwitchRefusedLeavesTheChatAlone(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	f := newFakeTool(func(f *fakeTool, sessionID, text string) acp.PromptResponse {
		if text == "slow" {
			<-release
		}
		return answerHello(f, sessionID, text)
	})
	m, _, _ := newRunnerManager(t, f)
	if _, err := m.Send(testAgent, "slow"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to start", func(th api.ChatThread) bool { return th.Session.State == api.ChatRunning })
	prepared := false
	_, err := m.SwitchTool(testAgent, "codex", func() (state.Agent, error) { prepared = true; return testAgent, nil })
	if !errors.Is(err, ErrTurnRunning) || prepared {
		t.Errorf("SwitchTool() mid-turn = %v, prepared %v; want ErrTurnRunning before the agent is moved", err, prepared)
	}
	close(release)
	waitThread(t, m, testAgent, "the turn", turnsEnded(1))

	if _, err := m.SwitchTool(testAgent, "opencode", func() (state.Agent, error) {
		return testAgent, errors.New("no OpenCode in this machine")
	}); err == nil || !strings.Contains(err.Error(), "no OpenCode") {
		t.Errorf("SwitchTool() = %v, want prepare's refusal", err)
	}
	th, err := m.Thread(testAgent)
	if err != nil {
		t.Fatal(err)
	}
	if th.Session.Tool != "claude" || slices.ContainsFunc(th.Items, func(it api.ChatItem) bool { return it.Kind == "notice" }) {
		t.Errorf("after a refused switch: tool %q, items %+v; want Claude Code, no notice", th.Session.Tool, th.Items)
	}
	if _, err := m.SwitchTool(testLead, "codex", func() (state.Agent, error) { return testLead, nil }); err == nil {
		t.Error("a lead switched at once: it switches from its composer's next message")
	}
}
