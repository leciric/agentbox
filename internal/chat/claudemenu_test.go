package chat

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

func setClaudeMenu(t *testing.T, store *state.Store, change func(*state.ClaudeMenu) error) {
	t.Helper()
	ctx := context.Background()
	m, err := store.ClaudeMenu(ctx)
	if err == nil {
		err = change(&m)
	}
	if err == nil {
		err = store.SetClaudeMenu(ctx, m)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func mustThread(t *testing.T, m *Manager, a state.Agent) api.ChatThread {
	t.Helper()
	th, err := m.Thread(a)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func offers(s api.ChatSession, value string) bool {
	o, _ := findOption(s, "model")
	return slices.ContainsFunc(o.Choices, func(c api.ChatOptionChoice) bool { return c.Value == value })
}

// A model the user added is asked of the session, so Claude Code lists it, and
// is chosen in a running chat; one hidden leaves the menu, except of the chat
// that runs on it.
func TestAddedAndHiddenModelsInAChat(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	ctx := context.Background()
	setClaudeMenu(t, store, func(m *state.ClaudeMenu) error { return m.Add("claude-next-9", "Next 9", nil) })
	a := testAgent
	f := newFakeTool(answerHello)
	m, _ := newManager(t, store, f)
	if _, err := m.Start(a); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, a, "the session", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady })
	if sent := f.called(acp.MethodSessionNew); len(sent) != 1 || !strings.Contains(string(sent[0]), `"modelPicker":{"options":[{"label":"Next 9","model":"claude-next-9"}]}`) {
		t.Errorf("session/new asked for no added model: %s", sent)
	}
	if !offers(th.Session, "claude-next-9") || !offers(th.Session, "haiku") {
		t.Fatalf("the menu is %+v", th.Session.Options)
	}

	// The API knows it, so the running session switches.
	s, err := m.SetOption(ctx, a, "model", "claude-next-9")
	if err != nil || optionValue(s, "model") != "claude-next-9" {
		t.Fatalf("SetOption() = %+v, %v", s.Options, err)
	}
	if n := find(mustThread(t, m, a), "notice", 0); strings.Contains(n.Text, "next time") {
		t.Errorf("a model the session took was put off: %q", n.Text)
	}

	// Hidden while the chat is on it: it stays, with its name.
	setClaudeMenu(t, store, func(m *state.ClaudeMenu) error {
		_ = m.Hide("haiku", true)
		return m.Hide("claude-next-9", true)
	})
	m.ClaudeMenuChanged(true)
	th = mustThread(t, m, a)
	if offers(th.Session, "haiku") || !offers(th.Session, "claude-next-9") || optionValue(th.Session, "model") != "claude-next-9" {
		t.Errorf("after hiding the model it runs on and another: %+v", th.Session.Options)
	}
	// It keeps working, and leaves the menu once the chat moves off it.
	if _, err := m.Send(a, "hello"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, a, "the answer", func(th api.ChatThread) bool {
		return th.Session.State == api.ChatReady && find(th, "assistant", 0).Text != ""
	})
	if s, err = m.SetOption(ctx, a, "model", "sonnet"); err != nil || offers(s, "claude-next-9") {
		t.Errorf("after moving off the hidden model: %+v, %v", s.Options, err)
	}
	// Named by hand, a hidden one is still taken.
	if s, err = m.SetOption(ctx, a, "model", "haiku"); err != nil || optionValue(s, "model") != "haiku" || !offers(s, "haiku") {
		t.Errorf("naming a hidden model: %+v, %v", s.Options, err)
	}

	// None of it is remembered as Claude Code's own menu.
	raw, _ := store.Setting(ctx, state.SettingClaudeModelChoices)
	if got := state.ChoiceValues(raw); slices.Contains(got, "claude-next-9") || !slices.Contains(got, "haiku") {
		t.Errorf("remembered %v", got)
	}
}

// A session goes on listing an added model it was asked for; once the user
// removes the model, it leaves the chat's menu and isn't remembered as one the
// account offers.
func TestARemovedModelLeavesARunningChat(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	setClaudeMenu(t, store, func(m *state.ClaudeMenu) error { return m.Add("claude-next-9", "", nil) })
	a := testAgent
	f := newFakeTool(answerHello)
	f.custom = "claude-next-9"
	m, _ := newManager(t, store, f)
	if _, err := m.Start(a); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, a, "the session", func(th api.ChatThread) bool { return th.Session.State == api.ChatReady })
	if !offers(th.Session, "claude-next-9") {
		t.Fatalf("the menu is %+v", th.Session.Options)
	}
	setClaudeMenu(t, store, func(m *state.ClaudeMenu) error { return m.Remove("claude-next-9") })
	m.ClaudeMenuChanged(true)
	if th = mustThread(t, m, a); offers(th.Session, "claude-next-9") || !offers(th.Session, "haiku") {
		t.Errorf("after removing it: %+v", th.Session.Options)
	}
	m.existing(a.Ref()).rememberChoices()
	raw, _ := store.Setting(context.Background(), state.SettingClaudeModelChoices)
	if got := state.ChoiceValues(raw); slices.Contains(got, "claude-next-9") || !slices.Contains(got, "haiku") {
		t.Errorf("remembered %v", got)
	}
}

// A chat not started yet shows the menu the daemon read after an update.
func TestARefreshedMenuReachesAnIdleChat(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	a := testAgent
	m, _ := newManager(t, store, newFakeTool(answerHello))
	if th := mustThread(t, m, a); offers(th.Session, "opus") {
		t.Fatalf("a menu before any was read: %+v", th.Session.Options)
	}
	raw, _ := json.Marshal([]api.ChatOptionChoice{{Value: "default", Name: "Default"}, {Value: "opus", Name: "Opus 5.6"}})
	if err := store.SetSetting(context.Background(), state.SettingClaudeModelChoices, string(raw)); err != nil {
		t.Fatal(err)
	}
	m.ClaudeMenuChanged(false)
	if th := mustThread(t, m, a); !offers(th.Session, "opus") {
		t.Errorf("the idle chat's menu is %+v", th.Session.Options)
	}
}

// A model Claude Code or the account refuses fails the turn with an error that
// says so and what to do, not an internal one.
func TestARefusedModelSaysSo(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	a := testAgent
	f := newFakeTool(answerHello)
	f.values["model"] = "claude-made-up-9"
	f.promptErr = &acp.Error{Code: -32603, Message: "Internal error: There's an issue with the selected model (claude-made-up-9). It may not exist or you may not have access to it.", Data: json.RawMessage(`{"errorKind":"model_not_found"}`)}
	m, _ := newManager(t, store, f)
	if _, err := m.Send(a, "hello"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, a, "the error", func(th api.ChatThread) bool { return find(th, "error", 0).Text != "" })
	if got := find(th, "error", 0).Text; !strings.Contains(got, `can't run on "claude-made-up-9"`) || !strings.Contains(got, "Pick another") || strings.Contains(got, "errorKind") {
		t.Errorf("the error reads %q", got)
	}
}

// A review on an added model runs on it, though the session's menu leaves it
// out because an alias is the same model.
func TestAnAsideRunsOnAnAddedModel(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	setClaudeMenu(t, store, func(m *state.ClaudeMenu) error { return m.Add("claude-opus-5-6", "", nil) })
	f := newFakeTool(answerHello)
	m, _ := newManager(t, store, f)
	if _, ranOn, err := m.AskAside(context.Background(), testAgent, "claude-opus-5-6", "review this"); err != nil || ranOn != "claude-opus-5-6" {
		t.Errorf("AskAside() ran on %q, %v", ranOn, err)
	}
	if _, _, err := m.AskAside(context.Background(), testAgent, "claude-never-added", "review this"); err == nil {
		t.Error("a model nobody added was taken")
	}
}
