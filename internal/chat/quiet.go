package chat

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Quiet leads (state.SettingQuietLead, experimental). A project's lead writes
// to its user with a tool, message_user, and the rest of its turn — the text
// it wrote besides, its thoughts, tool calls and subagents — sits behind
// "Show work". Each message is an ordinary assistant item marked ToUser, so
// everything that reads a chat's messages reads it too, and the rest is
// marked Work, which previews, unread marks and search leave out.
//
// One thing decides all of it: what the lead's session was started with. The
// brief that tells the lead about the tool, and the tool itself, are read
// once, when the adapter starts, so quiet is settled there (startAdapter),
// the lead's HOME is written to match before the tool launches (ReadyLead),
// and every turn is quiet exactly when its adapter is. A lead is therefore
// never told of a tool it doesn't have, nor hidden while it has none. Turning
// the setting on or off reaches a running lead before its next turn, which
// restarts the adapter and resumes the session (reloadBeforeTurn).
//
// A turn that ends without a message to the user has the last thing the lead
// wrote in it marked as one (messageLast), however it ends, so a lead that
// forgets the tool is still heard.

// MessageUserTool is the lead's tool that writes to the user.
const MessageUserTool = "message_user"

// messageUserCall matches a call of AgentBox's own message_user, by the name
// or title each AI tool gives it: mcp__agentbox__message_user (Claude Code),
// agentbox.message_user, agentbox_message_user. The server is part of it: a
// connector may have a tool of the same name, which is nothing of AgentBox's
// to allow (allowMessageUser) or to hide.
var messageUserCall = agentboxCall(MessageUserTool)

// schedulesCall matches a call of AgentBox's own schedules tool the same way.
var schedulesCall = agentboxCall("schedules")

func agentboxCall(tool string) *regexp.Regexp {
	return regexp.MustCompile(`^(?:(?:mcp(?:__|[._/])|tool: ?)?agentbox(?:__|[._/:])` + tool +
		`|` + tool + ` \(agentbox mcp server\))$`)
}

// isMessageUser reports whether t is a call of AgentBox's message_user.
func isMessageUser(t *api.ChatTool) bool { return isAgentBoxCall(t, messageUserCall) }

// isAgentBoxCall reports whether t is a call of the AgentBox tool that call
// matches. A call's title is only read when it has no name, and no kind of
// its own.
func isAgentBoxCall(t *api.ChatTool, call *regexp.Regexp) bool {
	if t == nil {
		return false
	}
	said := t.Name
	if said == "" && (t.Kind == "" || t.Kind == "other") {
		said = t.Title
	}
	return call.MatchString(strings.ToLower(strings.TrimSpace(said)))
}

// wantsQuiet reports whether a's session should be quiet were it started now:
// a project's lead, with the setting on.
func (m *Manager) wantsQuiet(a state.Agent) bool {
	return a.IsLead() && !a.IsHome() && m.QuietLead != nil && m.QuietLead(a)
}

// LeadQuiet reports whether a lead's brief and tools should be a quiet
// lead's: what its running session was started with, or, with none running,
// what the next would be. Not to be called with the conversation locked.
func (m *Manager) LeadQuiet(a state.Agent) bool {
	if c := m.existing(a.Ref()); c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.adapter != nil {
			return c.adapter.quiet
		}
	}
	return m.wantsQuiet(a)
}

// QuietChanged is told that the setting was turned on or off. A lead whose
// session was started the other way says so in its composer (QuietChanged)
// until its next turn restarts it, and offers to reload it now.
func (m *Manager) QuietChanged() {
	m.mu.Lock()
	var convs []*conversation
	for _, c := range m.convs {
		convs = append(convs, c)
	}
	m.mu.Unlock()
	for _, c := range convs {
		c.mu.Lock()
		if c.agent.IsLead() && c.adapter != nil && !c.gone {
			c.toolsChanged(c.toolsRestart)
			c.markSession()
			c.flush(false)
		}
		c.mu.Unlock()
	}
}

// quietStale reports whether the running session is quiet and shouldn't be,
// or the other way round. Caller holds c.mu.
func (c *conversation) quietStale() bool {
	return c.adapter != nil && c.adapter.quiet != c.m.wantsQuiet(c.agent)
}

// SayToUser puts a quiet lead's message in its conversation, for the user to
// read. It is refused when the session wasn't started quiet: what the lead
// writes is read as it is then.
func (m *Manager) SayToUser(a state.Agent, text string) (api.ChatItem, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return api.ChatItem{}, errors.New("the message is empty")
	}
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	if c.adapter == nil || !c.adapter.quiet {
		return api.ChatItem{}, errors.New("the user reads what you write in this chat as it is: write it as your reply instead")
	}
	if c.rolling {
		return api.ChatItem{}, errors.New("this prompt is AgentBox's own, which the user doesn't see: answer it without " + MessageUserTool)
	}
	// Between turns too: a subagent left running in the background may be
	// what the lead reports on. It joins the last turn then.
	if t := c.turn; t != nil && t.run != nil && !t.run.open {
		c.showRun() // it reports after all
	}
	it := c.add("assistant", c.lastTurn())
	it.Text, it.ToUser, it.Work = text, true, false
	c.flush(true)
	return clone(*it), nil
}

// allowMessageUser is the option that lets a quiet lead's message_user go
// ahead: a tool that asks before it uses one would otherwise have the user
// allow the lead to talk to them. The conversation is locked, and req's tool
// call is in it.
func (c *conversation) allowMessageUser(req acp.RequestPermissionRequest) (string, bool) {
	it := c.tools[req.ToolCall.ToolCallID]
	if !c.quietTurn(c.turn.id) || it == nil || !isMessageUser(it.Tool) {
		return "", false
	}
	for _, kind := range []string{"allow_always", "allow_once"} {
		for _, o := range req.Options {
			if o.Kind == kind {
				return o.OptionID, true
			}
		}
	}
	return "", false
}

// isWorkKind says which items of a quiet turn are its work. Everything else
// is always shown: errors and notices (an agent's finish, its permission
// request, another project's message, a scheduled run), permission requests,
// status answers and what the user wrote.
func isWorkKind(kind string) bool {
	switch kind {
	case "assistant", "thought", "tool", "plan", "subagent":
		return true
	}
	return false
}

// quietTurn reports whether the turn headed by the user item id is quiet.
// Caller holds c.mu.
func (c *conversation) quietTurn(id string) bool {
	head := c.byID[id]
	return head != nil && head.Quiet
}

// messageLast marks the last thing the lead wrote in the quiet turn id as its
// message to the user, when it sent none. Caller holds c.mu.
func (c *conversation) messageLast(id string) {
	if !c.quietTurn(id) {
		return
	}
	var last *api.ChatItem
	for i := len(c.items) - 1; i >= 0; i-- {
		it := c.items[i]
		if it.ID == id {
			break
		}
		if it.Turn != id || it.Kind != "assistant" || it.Parent != "" {
			continue
		}
		if it.ToUser {
			return
		}
		if last == nil && strings.TrimSpace(it.Text) != "" {
			last = it
		}
	}
	if last == nil {
		return
	}
	last.ToUser, last.Work = true, false
	c.touch(last)
}

// quietNote tells a session that went on across the setting changing what it
// means, for t's prompt; "" when nothing changed since the last turn the
// model answered. The brief says it too, but not every tool reads its brief
// again when it resumes a session, and the conversation it remembers was held
// the other way. Caller holds c.mu.
func (c *conversation) quietNote(t *turn) string {
	head := c.byID[t.id]
	if head == nil || !c.agent.IsLead() {
		return ""
	}
	before := false
	answered := map[string]bool{}
	for i := len(c.items) - 1; i >= 0; i-- {
		it := c.items[i]
		switch {
		case it == head:
			before = true
		case !before:
		case isWorkKind(it.Kind):
			answered[it.Turn] = true
		case it.Kind == "user" && answered[it.ID] && !it.Woken && !slashCommand(it.Text):
			// A slash command's prompt carries no note, and a woken turn has
			// no prompt.
			switch {
			case head.Quiet == it.Quiet:
				return ""
			case head.Quiet:
				return "[AgentBox: from this turn on, the user sees only what you send them with your " + MessageUserTool +
					" tool. Anything else you write is folded away with your work. Send every answer, question and result with it.]"
			default:
				return "[AgentBox: your " + MessageUserTool + " tool is gone, and the user reads what you write again. Just write your replies.]"
			}
		}
	}
	return ""
}

// quietMoved is what the conversation says as the session restarts for the
// setting. Caller holds c.mu.
func (c *conversation) quietMoved(quiet bool) string {
	state := "off"
	if quiet {
		state = "on"
	}
	return fmt.Sprintf("Quiet lead was turned %s: %s restarts and resumes this conversation.", state, ToolNames[c.agent.AI])
}
