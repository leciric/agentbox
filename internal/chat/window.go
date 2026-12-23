package chat

import (
	"context"
	"fmt"
	"slices"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// The context window, a Claude Code chat's own choice beside its model and
// effort (D91). Claude Code has no ACP option for it: what it moves is
// autoCompactWindow in settings.json, which is read once, when the adapter
// starts. So it is AgentBox's option, added to the adapter's own, and a change
// to it restarts the adapter before the next turn, resuming the same session —
// the conversation carries on, on the new window.

// windows reads what the store knows about Claude model windows, and the
// installation's compact window. Caller holds c.mu.
func (c *conversation) windows() (state.ClaudeWindows, int64) {
	ctx := context.Background()
	w, err := c.m.Store.ClaudeWindows(ctx)
	if err != nil {
		c.m.logf("chat %s: reading the model windows: %v", c.agent.Ref(), err)
	}
	installation, err := c.m.Store.ClaudeCompactWindow(ctx)
	if err != nil {
		installation = state.DefaultClaudeCompactWindow
	}
	return w, installation
}

// leadDefaults are the Settings keys a lead's Claude Code chat falls back to
// for an option its composer never chose. They are read each time rather than
// copied into the chat, the way an agent's are at creation: a lead is made
// once and lives as long as its project, so a default changed in Settings
// reaches it the next time its adapter starts.
var leadDefaults = map[string]string{
	"model":                       state.SettingDefaultLeadModel,
	state.ChatOptionContextWindow: state.SettingDefaultLeadContextWindow,
	"effort":                      state.SettingDefaultLeadEffort,
	"mode":                        state.SettingDefaultLeadMode,
}

// storedOption is the value this chat keeps for an option — the model, the
// context window, the effort or the permission mode — or, for a lead's Claude Code chat that chose none, the
// lead's default in Settings. Caller holds c.mu.
func (c *conversation) storedOption(id string) string {
	if value := c.stored.Options[id]; value != "" {
		return value
	}
	return c.leadDefault(id)
}

// leadDefault is the default in Settings for one of a lead's Claude Code
// chat's options, "" for any other chat or option. Caller holds c.mu.
func (c *conversation) leadDefault(id string) string {
	key, ok := leadDefaults[id]
	if !ok || !c.agent.IsLead() || c.agent.AI != "claude" {
		return ""
	}
	value, err := c.m.Store.Setting(context.Background(), key)
	if err != nil {
		c.m.logf("chat %s: reading the lead's default %s: %v", c.agent.Ref(), id, err)
	}
	return value
}

// windowModel is the model the context window is chosen for: the session's,
// once it has one, else the stored one. Caller holds c.mu.
func (c *conversation) windowModel(w state.ClaudeWindows) string {
	model := optionValueOf(c.session.Options, "model")
	if model == "" {
		model = w.NormalizeClaudeModel(c.storedOption("model"))
	}
	if model == "" {
		model = "default"
	}
	return model
}

// compactWindow is the compact window this chat should be running with now.
// Caller holds c.mu.
func (c *conversation) compactWindow() int64 {
	w, installation := c.windows()
	if c.agent.AI != "claude" {
		return installation
	}
	return w.CompactWindow(c.windowModel(w), c.storedOption(state.ChatOptionContextWindow), installation)
}

// launchSettings are the model and compact window an adapter starts with.
// The window is the one chosen for the model the chat runs — the session's,
// once it has one, which is also the tool's own default when nobody chose a
// model — and the name the stored model's, with its "[1m]" variant where that
// is the way to the long window: state.ClaudeWindows.Launch, when the two
// models are the same. A stored "opus[1m]" starts as "opus"
// (NormalizeClaudeModel). Caller holds c.mu.
func (c *conversation) launchSettings() (model string, window int64) {
	model = c.storedOption("model")
	if c.agent.AI != "claude" {
		_, installation := c.windows()
		return model, installation
	}
	w, _ := c.windows()
	window = c.compactWindow()
	return w.Model(w.NormalizeClaudeModel(model), window), window
}

// launchedAs is the name a Claude Code chat whose stored model is model is
// started under, for the window chosen for it: model itself, or its "[1m]"
// variant when that is the way to the long window (state.ClaudeWindows.Launch).
// Caller holds c.mu.
func (c *conversation) launchedAs(model string) string {
	if c.agent.AI != "claude" {
		return model
	}
	w, installation := c.windows()
	name, _ := w.Launch(model, c.storedOption(state.ChatOptionContextWindow), installation)
	return name
}

// refreshWindowOption puts the context window among the session's options, or
// takes it out when the model has only one. It needs no live session: the
// window is AgentBox's option, chosen for the stored model when the adapter
// hasn't reported one — before the chat has ever started, and while it
// connects or restarts — and stored, so the adapter that starts next is
// launched on it. Caller holds c.mu.
func (c *conversation) refreshWindowOption() {
	c.session.Options = slices.DeleteFunc(c.session.Options, func(o api.ChatOption) bool { return o.ID == state.ChatOptionContextWindow })
	if c.agent.AI != "claude" {
		return
	}
	w, installation := c.windows()
	option, ok := state.ContextWindowOption(w.ContextWindows(c.windowModel(w), installation), c.storedOption(state.ChatOptionContextWindow))
	if !ok {
		return
	}
	// Beside the model, where the composer looks for it.
	i := slices.IndexFunc(c.session.Options, func(o api.ChatOption) bool { return o.ID == "model" }) + 1
	c.session.Options = slices.Insert(c.session.Options, i, option)
}

// setContextWindow is SetOption for the context window. Caller holds c.mu, and
// this unlocks it.
func (m *Manager) setContextWindow(c *conversation, value string) (api.ChatSession, error) {
	defer c.mu.Unlock()
	w, installation := c.windows()
	model := c.windowModel(w)
	stored, err := w.ContextWindowChoice(model, value, installation)
	if err != nil {
		return api.ChatSession{}, err
	}
	c.stored.Options[state.ChatOptionContextWindow] = stored
	if err := m.Store.SaveChat(context.Background(), c.agent.Project, c.agent.Name, c.stored); err != nil {
		return api.ChatSession{}, err
	}
	c.refreshWindowOption()
	c.restartIfWindowMoved()
	c.markSession()
	c.flush(false)
	return c.view(), nil
}

// restartIfWindowMoved notes that the running adapter was started on another
// compact window than the chat now wants, so the next turn restarts it, and
// says so. Caller holds c.mu.
func (c *conversation) restartIfWindowMoved() {
	ad := c.adapter
	if ad == nil || !ad.ready {
		return // the adapter that starts next reads the new window anyway
	}
	want := c.compactWindow()
	if want == ad.window {
		if c.windowRestart {
			c.windowRestart = false
			c.add("notice", c.lastTurn()).Text = "Back on the window this session started with: nothing to restart."
		}
		return
	}
	if c.windowRestart {
		return
	}
	c.windowRestart = true
	if !c.conversed() {
		return // nothing to resume yet, so nothing worth saying
	}
	name := "the model's whole window"
	if want > 0 {
		name = state.FormatContextWindow(want)
	}
	c.add("notice", c.lastTurn()).Text = fmt.Sprintf(
		"The %s context window applies from your next message: %s restarts then and resumes this conversation, since it reads the window only when it starts.",
		name, ToolNames[c.agent.AI])
}

// contextSize is the window a usage_update reading is measured against. For
// Claude Code it is the room the session really has (state.ClaudeWindows.Room):
// the compact window the adapter started with, within the model's whole window
// as the adapter's own results have said it, else as the store knew it when
// the adapter started. The size on the update itself is only believed when it
// comes with a result's cost: every other one is claude-agent-acp's guess from
// the model's name, 200k for plain "opus", which showed a chat running at 1M as
// "of 200k" through the whole of its first turn. Caller holds c.mu.
func (c *conversation) contextSize(ad *adapter, u acp.SessionUpdate) int64 {
	if c.agent.AI != "claude" {
		return u.Size
	}
	model := optionValueOf(c.session.Options, "model")
	if model == "" { // no model to know the window of: the reading, within the compact window
		if ad.window > 0 && ad.window < u.Size {
			return ad.window
		}
		return u.Size
	}
	if u.Cost != nil && u.Size > 0 && !ad.replaying {
		if ad.models.Seen == nil {
			ad.models.Seen = map[string]int64{}
		}
		ad.models.Seen[model] = u.Size
	}
	return ad.models.Room(model, ad.window)
}

// restartIfThinkingMoved notes that the chat's model now differs from the
// running adapter's in taking adaptive thinking, which claude-agent-acp reads
// only when a session starts (acp.ClaudeSessionMeta): moving from Opus to
// Haiku 4.5 mid-session would otherwise send it adaptive on every turn, and a
// 400 for each. The next turn restarts the adapter, which resumes the same
// session asking for what the new model takes. Caller holds c.mu.
func (c *conversation) restartIfThinkingMoved() {
	ad := c.adapter
	if c.agent.AI != "claude" || ad == nil || !ad.ready {
		return // the adapter that starts next asks for the right thinking anyway
	}
	model, _ := c.launchSettings()
	c.thinkingRestart = acp.ClaudeAdaptiveThinking(model) != ad.thinking
}
