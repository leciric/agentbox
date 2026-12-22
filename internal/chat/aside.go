package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A hidden prompt in a session of its own, on a model of its own (D78).
//
// Ask (hidden.go) borrows the chat's session because it is warm and already
// knows the project. That is the right trade for a question about the
// conversation — compaction's is one — and the wrong one for a distillation,
// which is summarising rather than engineering and has no business being
// billed to the model the user chats on. It also spends the chat's own
// context: a 60 KiB window of events and the answer to it land in the
// session's history, so consolidating a project brings its next compaction
// closer.
//
// AskAside is the other half of that choice: the same AI tool, the same login
// and the same worktree, in a session nothing else will ever use. It starts an
// adapter of its own, asks once, and throws the session away — it never
// touches a conversation, never takes its lock, and never stores a session id,
// so a turn the user is taking meanwhile neither waits for it nor loses it.
//
// Everything about it is allowed to fail. The caller falls back to Ask, which
// is what consolidation did before there was a choice.

// asideStartTimeout bounds the adapter's handshake. The prompt itself is
// bounded by ctx, which a caller sets from how long it is willing to wait
// altogether; this is only the part before anything has been asked, where a
// tool that is being installed, or one that will never answer, looks the same.
const asideStartTimeout = startTimeout

// AskAside runs one hidden prompt in a session of its own and answers with
// what it said, and with the model it really ran on.
//
// model is the model to start on: "" leaves the tool on whatever it would
// choose for itself. A model the tool refuses is an error and not a silent
// downgrade — the whole point of asking is to spend less, and a pass that
// quietly ran on the expensive model would be invisible in the pass log.
//
// The session takes no turn and answers no permission request. It is not
// sandboxed beyond that: launching through the chat's own Launcher means it
// starts in the same HOME, so it reads the same brief and is held by the same
// permission policy — for a lead, the deny rules that keep it off the host's
// shell (leadSettings). What that leaves it able to do without asking is read
// files in the worktree, which wastes a little of a cheap model and nothing
// else; everything that would need permission is refused, because there is
// nobody watching this session to say yes.
func (m *Manager) AskAside(ctx context.Context, a state.Agent, model, ask string) (answer, ranOn string, err error) {
	return m.AskAsideWith(ctx, a, model, []acp.ContentBlock{{Type: "text", Text: ask}}, state.TokensConsolidation)
}

// AskAsideWith is AskAside with a prompt of several blocks, images among
// them, booked in the token ledger as kind. An adapter that takes no images
// (promptCapabilities.image) is sent a line saying one was left out in each
// one's place, so whatever reads them knows it didn't see them.
func (m *Manager) AskAsideWith(ctx context.Context, a state.Agent, model string, prompt []acp.ContentBlock, kind string) (answer, ranOn string, err error) {
	answer, ranOn, _, err = m.AskAsideAllowing(ctx, a, model, prompt, kind, nil)
	return answer, ranOn, err
}

// AskAsideAllowing is AskAsideWith with commands the session may run: a
// permission request for a command allow says yes to is allowed once, and
// every other request is refused as ever. It answers with the commands the
// session ran besides, as its tool calls named them, in order: what a review
// that checks by running tests did run (daemon/adversarial.go).
func (m *Manager) AskAsideAllowing(ctx context.Context, a state.Agent, model string, prompt []acp.ContentBlock, kind string, allow func(command string) bool) (answer, ranOn string, ran []string, err error) {
	h := &asideHandler{allow: allow}
	answer, ranOn, err = m.askAside(ctx, a, model, prompt, kind, h)
	h.mu.Lock()
	outside := h.outside
	h.mu.Unlock()
	if err == nil && outside != "" {
		// Its tool doesn't ask before running commands, so nothing held it
		// to allow: its answer can't be taken as a review that kept to it.
		err = fmt.Errorf("%w: %s", ErrAsideOutsidePolicy, outside)
	}
	return answer, ranOn, h.ranCommands(), err
}

// ErrAsideOutsidePolicy is an aside session running a command its policy
// refuses without asking first (AskAsideAllowing).
var ErrAsideOutsidePolicy = errors.New("it ran a command without asking, which its policy refuses")

func (m *Manager) askAside(ctx context.Context, a state.Agent, model string, prompt []acp.ContentBlock, kind string, h *asideHandler) (answer, ranOn string, err error) {
	if m.Launch == nil {
		return "", "", errNoSession
	}
	proc, err := m.Launch(ctx, a, func(string) {})
	if err != nil {
		return "", "", err
	}
	// Whatever happens, the adapter goes: this session exists for one prompt,
	// and a process left behind would hold a login open for nothing.
	defer func() {
		proc.Stop()
		_ = proc.Stdout.Close()
	}()

	conn := acp.NewConn(proc.Stdout, proc.Stdin, h)
	explain := func(err error) error {
		if !errors.Is(err, acp.ErrClosed) {
			return err
		}
		if line := failureLine(proc.Stderr()); line != "" {
			return fmt.Errorf("%w: %s", err, line)
		}
		return err
	}

	start, cancel := context.WithTimeout(ctx, asideStartTimeout)
	defer cancel()
	var init acp.InitializeResponse
	if err := conn.Call(start, acp.MethodInitialize, acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersion,
		ClientInfo:      &acp.Implementation{Name: "agentbox", Title: "AgentBox", Version: m.Version},
	}, &init); err != nil {
		return "", "", explain(err)
	}
	// A new session every time, never a resume: the one thing this must not
	// do is read, or add to, the conversation the user is having.
	// It lists the models the user added too, so one of them can be the
	// review's model.
	var added state.ClaudeMenu
	if a.AI == "claude" {
		if added, err = m.Store.ClaudeMenu(ctx); err != nil {
			return "", "", err
		}
	}
	var session acp.SessionResponse
	if err := conn.Call(start, acp.MethodSessionNew, acp.NewSessionRequest{
		Cwd: sessionCwd(proc, a), McpServers: []acp.McpServer{}, Meta: acp.ClaudeCustomModelsMeta(claudeModels(added.Custom())...),
	}, &session); err != nil {
		return "", "", explain(err)
	}
	if session.SessionID == "" {
		return "", "", errors.New("the adapter started no session")
	}
	h.session(session.SessionID)

	options := toOptions(session.ConfigOptions)
	ranOn = optionValueOf(options, "model")
	if model != "" {
		set, err := setAsideModel(start, conn, session.SessionID, options, model, added.Adds(model))
		if err != nil {
			return "", "", fmt.Errorf("%s wouldn't run on %q: %w", ToolNames[a.AI], model, err)
		}
		ranOn = set
	}
	if h.allow != nil {
		// Its commands are held to allow only through the permission
		// requests the tool sends, so the session is pinned to the mode
		// that asks, whatever the tool or its settings default to.
		if err := pinAskingMode(start, conn, session.SessionID, options); err != nil {
			return "", ranOn, fmt.Errorf("%s's session couldn't be set to ask before it runs a command: %w", ToolNames[a.AI], err)
		}
	}

	started := time.Now()
	var res acp.PromptResponse
	err = conn.Call(ctx, acp.MethodSessionPrompt, acp.PromptRequest{
		SessionID: session.SessionID,
		Prompt:    withoutImages(prompt, !init.AgentCapabilities.PromptCapabilities.Image),
	}, &res)
	// A session nothing else will use still spent its tokens on this project:
	// a distillation is billed to the account like any turn, so it goes in
	// the ledger under the chat that asked for it. It heads no turn, so its
	// whole round trip is what's timed, and with no tools to run, all of it
	// is the model answering: its average TPS too.
	took := time.Since(started).Milliseconds()
	if rows := tokenRows(state.TokenRow{
		Project: a.Project, Agent: a.Name, AgentID: a.ID, AI: a.AI, Session: session.SessionID,
		Turn: newID(), Kind: kind, At: m.now(),
	}, res.ByModel(ranOn), ranOn, h.cost(), took, timing{output: res.MainOutput(), ms: took}); len(rows) > 0 {
		go m.recordTokens(rows)
	}
	if err != nil {
		return h.answer(), ranOn, explain(err)
	}
	answer = h.answer()
	if strings.TrimSpace(answer) == "" {
		return "", ranOn, errors.New("the session said nothing")
	}
	return answer, ranOn, nil
}

// pinAskingMode sets the session's permission mode to the one that asks
// before running a command: the choice of kind standard (Claude Code's
// "default"), or one called "default" from an adapter that sends no kinds.
// A tool with no mode setting is left as it is (daemon.policyCantHold keeps
// the review off a tool configured to run anything).
func pinAskingMode(ctx context.Context, conn *acp.Conn, sessionID string, options []api.ChatOption) error {
	i := slices.IndexFunc(options, func(o api.ChatOption) bool { return o.Category == "mode" && o.Type == "select" })
	if i < 0 {
		return nil
	}
	option := options[i]
	j := slices.IndexFunc(option.Choices, func(c api.ChatOptionChoice) bool { return c.Kind == "standard" })
	if j < 0 {
		j = slices.IndexFunc(option.Choices, func(c api.ChatOptionChoice) bool { return c.Value == "default" })
	}
	if j < 0 {
		return fmt.Errorf("it offers no mode that asks (it offers %s)", strings.Join(choiceValues(option), ", "))
	}
	want := option.Choices[j].Value
	if option.Value == want {
		return nil
	}
	var out acp.SetConfigOptionResponse
	if err := conn.Call(ctx, acp.MethodSetConfigOption, setRequest(sessionID, option, want), &out); err != nil {
		return err
	}
	if got := optionValueOf(toOptions(out.ConfigOptions), option.ID); got != "" && got != want {
		return fmt.Errorf("it stayed on %q", got)
	}
	return nil
}

// withoutImages is prompt with each image replaced by a line saying it was
// left out, when drop is set.
func withoutImages(prompt []acp.ContentBlock, drop bool) []acp.ContentBlock {
	if !drop {
		return prompt
	}
	out := make([]acp.ContentBlock, 0, len(prompt))
	for _, b := range prompt {
		if b.Type == "image" {
			b = acp.ContentBlock{Type: "text", Text: "(An image was left out here: this AI tool takes none.)"}
		}
		out = append(out, b)
	}
	return out
}

// setAsideModel points the session at a model and answers with the one it
// reports afterwards, which is not always the one that was asked for: a tool
// resolves aliases ("haiku") to whatever the account really runs.
//
// A model the session's own menu doesn't list is refused here rather than
// sent, because set_config_option is validated against that menu (D46) and
// its refusal arrives as an internal error that says nothing useful. Unlike
// the chat, an aside has nowhere to store a preference for next time: this
// session is the only one there will be, so a model it can't take is an
// answer now, and the caller falls back. One the user added is sent all the
// same: the menu leaves it out when an alias already is that model, which
// setting it then chooses.
func setAsideModel(ctx context.Context, conn *acp.Conn, sessionID string, options []api.ChatOption, model string, added bool) (string, error) {
	i := slices.IndexFunc(options, func(o api.ChatOption) bool { return o.ID == "model" })
	if i < 0 {
		return "", errors.New("it offers no model setting")
	}
	option := options[i]
	if !added && !validValue(option, model) {
		return "", fmt.Errorf("this account's menu doesn't list it (it offers %s)", strings.Join(choiceValues(option), ", "))
	}
	var out acp.SetConfigOptionResponse
	if err := conn.Call(ctx, acp.MethodSetConfigOption, setRequest(sessionID, option, model), &out); err != nil {
		return "", err
	}
	if value := optionValueOf(toOptions(out.ConfigOptions), "model"); value != "" {
		return value, nil
	}
	return model, nil
}

// choiceValues are the values a setting offers, for an error that says what
// could have been asked for instead.
func choiceValues(o api.ChatOption) []string {
	out := make([]string, 0, len(o.Choices))
	for _, c := range o.Choices {
		out = append(out, c.Value)
	}
	return out
}

// Model is the model an agent's chat is running on, as its tool last said, or
// the preference its next session will start on when none is running. It is
// "" when nothing is known, which is a chat whose session has never started
// and whose model was never chosen.
//
// It reads a conversation this daemon already has rather than making one:
// asking what a chat runs on must not start a chat.
func (m *Manager) Model(a state.Agent) string {
	c := m.existing(a.Ref())
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if value := optionValueOf(c.session.Options, "model"); value != "" {
		return value
	}
	return c.storedOption("model")
}

// asideHandler is the whole client side of an aside session: it collects the
// text and refuses everything else.
type asideHandler struct {
	mu        sync.Mutex
	sessionID string
	text      strings.Builder
	spend     spend
	// allow says yes to the commands it may run (AskAsideAllowing); nil
	// refuses them all.
	allow func(command string) bool
	// runs is the calls that ran, in the order they started, each with the
	// status it last reported. commands is each tool call's command, by
	// call ID: a permission request may carry only the ID (ACP allows it),
	// and a later update only the status. approved and refused are the
	// calls Request answered.
	runs     []*asideRun
	byCall   map[string]*asideRun
	commands map[string]string
	approved map[string]bool
	refused  map[string]bool
	// outside is the first command that ran without being allowed and that
	// allow refuses: a tool that runs commands without asking, which the
	// policy can't hold (AskAsideAllowing answers an error then).
	outside string
}

// asideRun is one command an aside session ran, and how it last said it
// was going.
type asideRun struct {
	command, status string
}

// ranCommands is what the session ran, or was allowed to.
func (h *asideHandler) ranCommands() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.runs))
	for _, r := range h.runs {
		status := r.status
		if status == "in_progress" {
			status = "still running when it answered"
		}
		out = append(out, r.command+" ("+status+")")
	}
	return out
}

// sawCommand keeps a tool call's command, and, once the call is under way,
// that it ran and how it is going: a call approved but never started, or
// still pending, isn't a run. h.mu is held.
func (h *asideHandler) sawCommand(u acp.SessionUpdate) {
	if h.allow == nil {
		return
	}
	command, id := commandOf(u.RawInput), u.ToolCallID
	if id != "" {
		if h.commands == nil {
			h.commands = map[string]string{}
		}
		if command != "" {
			h.commands[id] = command
		} else {
			command = h.commands[id]
		}
	}
	switch u.Status {
	case "in_progress", "completed", "failed":
	default:
		return
	}
	if command == "" || h.refused[id] {
		return
	}
	if r := h.byCall[id]; id != "" && r != nil {
		r.status = u.Status
		return
	}
	if !h.approved[id] && !h.allow(command) && h.outside == "" {
		h.outside = command // ran without asking, and the policy says no
	}
	r := &asideRun{command: command, status: u.Status}
	h.runs = append(h.runs, r)
	if id != "" {
		if h.byCall == nil {
			h.byCall = map[string]*asideRun{}
		}
		h.byCall[id] = r
	}
}

// cost is what the session has cost so far, for the token ledger.
func (h *asideHandler) cost() float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.spend.take()
}

func (h *asideHandler) session(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessionID = id
}

func (h *asideHandler) answer() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.text.String()
}

// Notify keeps the message chunks and the cost, and drops the rest. There is
// no conversation to update — the session is about to be thrown away — and no
// plan or tool call worth showing anybody.
func (h *asideHandler) Notify(method string, params json.RawMessage) {
	if method != acp.MethodSessionUpdate {
		return
	}
	var n acp.SessionNotification
	if json.Unmarshal(params, &n) != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessionID != "" && n.SessionID != h.sessionID {
		return
	}
	switch n.Update.SessionUpdate {
	case "agent_message_chunk":
		h.text.WriteString(n.Update.Text())
	case "usage_update":
		h.spend.observe(n.Update.Cost)
	case "tool_call", "tool_call_update":
		h.sawCommand(n.Update)
	}
}

// Request says no, to everything. A permission request is the interesting
// one: answering "cancelled" is what the chat's own handler does outside a
// turn, and it is the honest answer here — nobody is watching this session,
// so nothing can say yes on the user's behalf.
func (h *asideHandler) Request(method string, params json.RawMessage, reply func(any, error)) {
	if method == acp.MethodRequestPermission {
		var req acp.RequestPermissionRequest
		if h.allow != nil && json.Unmarshal(params, &req) == nil {
			id := req.ToolCall.ToolCallID
			h.mu.Lock()
			command := commandOf(req.ToolCall.RawInput)
			if command == "" && id != "" {
				command = h.commands[id] // a request that names the call alone
			}
			h.mu.Unlock()
			if command != "" && h.allow(command) {
				for _, o := range req.Options {
					if o.Kind == "allow_once" {
						h.mu.Lock()
						if id != "" {
							if h.approved == nil {
								h.approved = map[string]bool{}
							}
							h.approved[id] = true
						}
						h.mu.Unlock()
						reply(acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: "selected", OptionID: o.OptionID}}, nil)
						return
					}
				}
			}
			if id != "" {
				h.mu.Lock()
				if h.refused == nil {
					h.refused = map[string]bool{}
				}
				h.refused[id] = true
				h.mu.Unlock()
			}
		}
		reply(acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: "cancelled"}}, nil)
		return
	}
	reply(nil, &acp.Error{Code: acp.CodeMethodNotFound, Message: method + " isn't supported"})
}
