package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// The Claude model menu of a chat: what its adapter advertised (c.models), as
// the user changed it in Settings → Models (state.ClaudeMenu). The composer
// and the phone read it from the session's options.

// claudeMenu is what the user changed about the menu.
func (c *conversation) claudeMenu() state.ClaudeMenu {
	menu, err := c.m.Store.ClaudeMenu(context.Background())
	if err != nil {
		c.m.logf("chat %s: reading the added and hidden models: %v", c.agent.Ref(), err)
	}
	return menu
}

// modelMenu is the menu to show while the chat is on model current, which
// stays on it when hidden: the composer takes the model's name from there.
// Caller holds c.mu.
//
// A running session goes on listing the added models it started with, so one
// the user removed since is taken out here.
func (c *conversation) modelMenu(current string) []api.ChatOptionChoice {
	menu := c.claudeMenu()
	var removed []state.AddedClaudeModel
	for _, a := range c.asked {
		if a.Value != current && !menu.Adds(a.Value) {
			removed = append(removed, a)
		}
	}
	return menu.Visible(state.AdvertisedClaudeModels(c.models, removed), current)
}

// refreshModelMenu makes the model option's menu again from what was last
// advertised. Caller holds c.mu.
func (c *conversation) refreshModelMenu() {
	if c.agent.AI != "claude" || len(c.models) == 0 {
		return
	}
	for i, o := range c.session.Options {
		if o.Category == "model" && o.Type == "select" {
			c.session.Options[i].Choices = c.modelMenu(o.Value)
		}
	}
}

// ClaudeMenuChanged shows every Claude Code chat's composer the menu as it is
// now: the user added or hid a model, or the daemon read a newer menu, which a
// chat with no session takes too. edited says the user changed it: the model
// list of a lead's create_agent is fixed when its MCP servers start, so leads
// reload them before their next turn.
func (m *Manager) ClaudeMenuChanged(edited bool) {
	m.mu.Lock()
	convs := make([]*conversation, 0, len(m.convs))
	for _, c := range m.convs {
		convs = append(convs, c)
	}
	m.mu.Unlock()
	for _, c := range convs {
		c.mu.Lock()
		if c.gone || !c.loaded {
			c.mu.Unlock()
			continue
		}
		if c.agent.AI == "claude" {
			i := slices.IndexFunc(c.session.Options, func(o api.ChatOption) bool { return o.ID == "model" })
			if c.adapter != nil {
				c.refreshModelMenu()
			} else if option, ok := c.modelFromRememberedMenu("model"); ok && i >= 0 {
				c.session.Options[i].Choices = option.Choices
			} else if ok {
				c.session.Options = slices.Insert(c.session.Options, 0, option)
			}
			c.refreshWindowOption()
		}
		if edited && c.agent.IsLead() && c.adapter != nil {
			c.toolsChanged(true)
		}
		c.markSession()
		c.flush(false)
		c.mu.Unlock()
	}
}

// claudeModels are added models as acp.ClaudeSessionMeta takes them.
func claudeModels(added []state.AddedClaudeModel) []acp.ClaudeModel {
	out := make([]acp.ClaudeModel, 0, len(added))
	for _, a := range added {
		out = append(out, acp.ClaudeModel{ID: a.Value, Name: a.Name})
	}
	return out
}

// refusalReason is why the adapter refused a setting, in its own words: the
// details it sends beside an "Internal error", or its message.
func refusalReason(err error) string {
	var rpc *acp.Error
	if !errors.As(err, &rpc) {
		return firstLine(err.Error())
	}
	var data struct {
		Details string `json:"details"`
	}
	if json.Unmarshal(rpc.Data, &data) == nil && data.Details != "" {
		return firstLine(data.Details)
	}
	return firstLine(rpc.Message)
}

// modelRefused reports a turn that failed because Claude Code, or the account,
// hasn't got the model: claude-agent-acp names the kind in the error's data.
func modelRefused(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, `"errorkind":"model_not_found"`) || strings.Contains(text, "issue with the selected model")
}

// turnErrorText is a failed turn's error as the chat shows it. A refused model
// says what to do about it, instead of an internal error. Caller holds c.mu.
func (c *conversation) turnErrorText(err error) string {
	if c.agent.AI != "claude" || !modelRefused(err) {
		return err.Error()
	}
	model := optionValueOf(c.session.Options, "model")
	return fmt.Sprintf("Claude Code can't run on %q: the installed Claude Code or this account doesn't offer that model. Pick another below and send the message again.", model)
}
