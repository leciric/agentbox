package connectors

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/state"
)

// What an agent's relay talks to for a command's connector: the streamable
// HTTP transport's server role, for a stdio server on the user's computer.
// initialize, pings and the lists are answered here, so a chat's MCP session
// starts, and has its tools, whether or not the command can run; the rest
// goes to the command, which it starts.

// sessionKey is who a session is of. The agent is the daemon's to say, from
// the socket, so a session's ID is worth nothing to another agent.
type sessionKey struct{ project, agent, id string }

// cmdSession is one MCP session: an agent's chat's, or a command's in its shell.
type cmdSession struct {
	key          sessionKey
	capabilities map[string]json.RawMessage // what its AI tool can answer
	mail         *mailbox                   // what goes on its GET stream
	streams      int                        // GET streams open; the command's mu
	seen         time.Time                  // the command's mu
	over         chan struct{}              // closed when the connector is off for it
}

const (
	maxSessions = 64 // an agent's, at once
	sessionLife = time.Hour
)

// startTool is the one tool of a command that never ran, and so has no
// others yet.
const startTool = "agentbox_start"

func (s *Service) proxyCommand(w http.ResponseWriter, r *http.Request, c state.Connector, project, agent string) {
	cmd := s.command(c)
	id := r.Header.Get("Mcp-Session-Id")
	if len(id) > 128 {
		RelayError(w, http.StatusBadRequest, "invalid session")
		return
	}
	switch r.Method {
	case http.MethodDelete:
		cmd.dropSession(sessionKey{project, agent, id})
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet:
		cmd.stream(w, r, cmd.session(sessionKey{project, agent, id}, nil))
	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, maxMessage+1))
		if err != nil {
			RelayError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(body) > maxMessage {
			RelayError(w, http.StatusRequestEntityTooLarge, "the message is too large to relay")
			return
		}
		var m rpc
		if err := json.Unmarshal(body, &m); err != nil {
			RelayError(w, http.StatusBadRequest, "not a JSON-RPC message")
			return
		}
		cmd.post(w, r, sessionKey{project, agent, id}, m)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// session is the one of that key. One the daemon doesn't know is taken up,
// not refused: the daemon was restarted, and the chat goes on.
func (c *command) session(k sessionKey, capabilities map[string]json.RawMessage) *cmdSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.sessions[k]; s != nil {
		s.seen = time.Now()
		return s
	}
	if c.sessions == nil {
		c.sessions = map[sessionKey]*cmdSession{}
	}
	var own []*cmdSession
	for _, s := range c.sessions {
		if s.streams > 0 {
			continue
		}
		if time.Since(s.seen) > sessionLife {
			c.forgetLocked(s)
		} else if s.key.project == k.project && s.key.agent == k.agent {
			own = append(own, s)
		}
	}
	if len(own) >= maxSessions {
		c.forgetLocked(slices.MinFunc(own, func(a, b *cmdSession) int { return a.seen.Compare(b.seen) }))
	}
	s := &cmdSession{key: k, capabilities: capabilities, mail: newMailbox(), seen: time.Now(), over: make(chan struct{})}
	c.sessions[k] = s
	return s
}

// forgetLocked ends a session, with c.mu held.
func (c *command) forgetLocked(s *cmdSession) {
	if c.sessions[s.key] != s {
		return
	}
	delete(c.sessions, s.key)
	close(s.over)
	c.used = time.Now()
	for uri, followers := range c.subs {
		if delete(followers, s); len(followers) == 0 {
			delete(c.subs, uri)
			if p := c.proc; p != nil {
				go c.unfollow(p, uri)
			}
		}
	}
}

func (c *command) unfollow(p *process, uri string) {
	ctx, cancel := context.WithTimeout(context.Background(), c.times.List)
	defer cancel()
	_, _ = p.ask(ctx, "resources/unsubscribe", map[string]any{"uri": uri})
}

func (c *command) dropSession(k sessionKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.sessions[k]; s != nil {
		c.forgetLocked(s)
	}
}

// endSessions ends the sessions of the projects off says it is off in.
func (c *command) endSessions(off func(project string) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range slices.Collect(maps.Values(c.sessions)) {
		if off(s.key.project) {
			c.forgetLocked(s)
		}
	}
}

func writeMessage(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (c *command) post(w http.ResponseWriter, r *http.Request, k sessionKey, m rpc) {
	if m.Method == "initialize" {
		c.initialize(w, r, k, m)
		return
	}
	s := c.session(k, nil)
	switch {
	case m.Method == "" && m.hasID():
		if p := c.running(); p != nil {
			p.answerFrom(s, m)
		}
		w.WriteHeader(http.StatusAccepted)
	case !m.hasID():
		c.notified(s, m)
		w.WriteHeader(http.StatusAccepted)
	default:
		c.request(w, r, s, m)
	}
}

func (c *command) running() *process {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.proc
}

// versions are the protocol versions a client may ask for and get: what is
// answered here is the same in each.
var versions = []string{"2024-11-05", "2025-03-26", protocolVersion, "2025-11-25"}

func (c *command) initialize(w http.ResponseWriter, r *http.Request, k sessionKey, m rpc) {
	var params struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
	}
	_ = json.Unmarshal(m.Params, &params)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	k.id = hex.EncodeToString(id)
	c.session(k, params.Capabilities)

	version := protocolVersion
	if slices.Contains(versions, params.ProtocolVersion) {
		version = params.ProtocolVersion
	}
	changes := map[string]any{"listChanged": true}
	capabilities := map[string]any{"tools": changes}
	server := serverInfo{ServerInfo: json.RawMessage(`{"name":"` + c.name + `","version":"1"}`)}
	if l := c.lists(r.Context()); l != nil {
		// Only what is passed on: not a server's tasks, or its experiments.
		if raw, ok := l.Server.Capabilities["resources"]; ok {
			var has struct {
				Subscribe bool `json:"subscribe"`
			}
			_ = json.Unmarshal(raw, &has)
			capabilities["resources"] = map[string]any{"listChanged": true, "subscribe": has.Subscribe}
		}
		if _, ok := l.Server.Capabilities["prompts"]; ok {
			capabilities["prompts"] = changes
		}
		for _, name := range []string{"logging", "completions"} {
			if raw, ok := l.Server.Capabilities[name]; ok {
				capabilities[name] = raw
			}
		}
		server.Instructions = l.Server.Instructions
		if len(l.Server.ServerInfo) > 0 {
			server.ServerInfo = l.Server.ServerInfo
		}
	}
	result := map[string]any{"protocolVersion": version, "capabilities": capabilities, "serverInfo": server.ServerInfo}
	if server.Instructions != "" {
		result["instructions"] = server.Instructions
	}
	w.Header().Set("Mcp-Session-Id", k.id)
	writeMessage(w, rpcResult(m.ID, result))
}

// notified is a client's notification. Those about its session are the
// daemon's own to deal with: the server's is with the daemon.
func (c *command) notified(s *cmdSession, m rpc) {
	p := c.running()
	if p == nil || m.Method != "notifications/cancelled" {
		return
	}
	var params struct {
		RequestID json.RawMessage `json:"requestId"`
		Reason    string          `json:"reason"`
	}
	if json.Unmarshal(m.Params, &params) != nil {
		return
	}
	p.mu.Lock()
	var given *call
	for _, k := range p.calls {
		if k.session == s && bytes.Equal(k.id, params.RequestID) {
			given = k
		}
	}
	p.mu.Unlock()
	if given != nil {
		p.cancel(given, params.Reason)
		given.mail.close(nil)
	}
}

func (c *command) request(w http.ResponseWriter, r *http.Request, s *cmdSession, m rpc) {
	switch m.Method {
	case "ping":
		writeMessage(w, rpcResult(m.ID, struct{}{}))
		return
	case "logging/setLevel":
		if c.running() == nil { // nothing to start it for
			writeMessage(w, rpcResult(m.ID, struct{}{}))
			return
		}
	case "resources/subscribe", "resources/unsubscribe":
		if !c.follow(s, m) {
			writeMessage(w, rpcResult(m.ID, struct{}{}))
			return
		}
	case "tools/call":
		var params struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(m.Params, &params) == nil && params.Name == startTool {
			writeMessage(w, rpcResult(m.ID, c.startNow(r.Context())))
			return
		}
	}
	for _, l := range lists {
		if l.method == m.Method {
			writeMessage(w, rpcResult(m.ID, map[string]any{l.field: c.list(r.Context(), l.method)}))
			return
		}
	}
	c.forward(w, r, s, m)
}

// listPatience is how long a chat waits for a list there is a copy of.
const listPatience = 3 * time.Second

// list answers one of the lists: from the server while it runs, and as they
// were last otherwise. Tools never read are a reason to start it, since a
// chat asks for them only as it starts.
func (c *command) list(ctx context.Context, method string) []json.RawMessage {
	none := []json.RawMessage{}
	p, l := c.running(), c.lists(ctx)
	var err error
	if p == nil && l == nil && method == listTools {
		starting, cancel := context.WithTimeout(ctx, c.times.List)
		p, err = c.ensure(starting)
		cancel()
	}
	switch {
	case p != nil && l == nil:
		err = c.refresh(ctx, p)
	case p != nil:
		// As they are now, if it says so quickly; it is told of a change later.
		read := make(chan struct{})
		go func() { defer close(read); _ = c.refresh(context.Background(), p) }()
		select {
		case <-read:
		case <-time.After(listPatience):
		case <-ctx.Done():
		}
	}
	if l = c.lists(ctx); l == nil {
		if method != listTools || err == nil {
			return none
		}
		tool, _ := json.Marshal(map[string]any{
			"name": startTool,
			"description": fmt.Sprintf("Starts %s on the user's computer. It isn't running, so its tools aren't here yet; they appear once this works. Why: %v",
				c.name, err),
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		})
		return []json.RawMessage{tool}
	}
	if items := l.Lists[method]; items != nil {
		return items
	}
	return none
}

// toolText is a tool's result of text: an error in one reaches the agent
// whatever its AI tool does with a protocol error.
func toolText(text string, failed bool) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": failed}
}

func (c *command) startNow(ctx context.Context) map[string]any {
	p, err := c.ensure(ctx)
	if err == nil {
		err = c.refresh(ctx, p)
	}
	if err != nil {
		return toolText(err.Error(), true)
	}
	var names []string
	if l := c.lists(ctx); l != nil {
		for _, t := range l.Lists[listTools] {
			var tool Tool
			if json.Unmarshal(t, &tool) == nil {
				names = append(names, tool.Name)
			}
		}
	}
	return toolText(fmt.Sprintf("%s runs now. Its tools: %s. If you don't have them yet, `agentbox connector tools %s` in your shell describes them, and `agentbox connector call %s <tool> '<json>'` calls one.",
		c.name, strings.Join(names, ", "), c.name, c.name), false)
}

// follow keeps who follows a resource, and says whether the server has to be
// told: of the first to, and the last not to.
func (c *command) follow(s *cmdSession, m rpc) bool {
	var params struct {
		URI string `json:"uri"`
	}
	_ = json.Unmarshal(m.Params, &params)
	c.mu.Lock()
	defer c.mu.Unlock()
	followers := c.subs[params.URI]
	if m.Method == "resources/subscribe" {
		if c.subs == nil {
			c.subs = map[string]map[*cmdSession]bool{}
		}
		if followers == nil {
			followers = map[*cmdSession]bool{}
			c.subs[params.URI] = followers
		}
		followers[s] = true
		return len(followers) == 1
	}
	if !followers[s] {
		return false
	}
	if delete(followers, s); len(followers) > 0 {
		return false
	}
	delete(c.subs, params.URI)
	return c.proc != nil
}

// forward sends a request to the server, starting it if it has to, and
// streams back what comes of it: its progress, what the server asks on its
// account, and the answer.
func (c *command) forward(w http.ResponseWriter, r *http.Request, s *cmdSession, m rpc) {
	refuse := func(err error) []byte {
		if m.Method == "tools/call" {
			return rpcResult(m.ID, toolText(err.Error(), true))
		}
		return rpcError(m.ID, -32000, err.Error())
	}
	var p *process
	var k *call
	var err error
	// One that stopped in between was sent nothing: the next is another run.
	for range 3 {
		if p, err = c.ensure(r.Context()); err != nil {
			break
		}
		if k, err = p.send(s, m); err == nil {
			break
		}
		c.mu.Lock()
		if c.proc == p {
			c.proc, c.ending = nil, p // it ended, and its reader hasn't said so yet
		}
		c.mu.Unlock()
	}
	if err != nil {
		writeMessage(w, refuse(err))
		return
	}
	startEvents(w)
	idle := time.NewTimer(c.times.Call)
	defer idle.Stop()
	alive := time.NewTicker(keepAlive)
	defer alive.Stop()
	for {
		b, ok := k.mail.next(r.Context(), waits{idle.C, alive.C, s.over})
		switch {
		case ok:
			writeEvent(w, b)
			idle.Reset(c.times.Call)
			if k.mail.last(b) {
				return
			}
		case r.Context().Err() != nil:
			p.cancel(k, "the agent stopped waiting")
			return
		case errors.Is(k.mail.why, errAlive):
			writeComment(w)
		case errors.Is(k.mail.why, errOver):
			p.cancel(k, "the connector was turned off")
			writeEvent(w, refuse(fmt.Errorf("the connector %s was turned off", c.name)))
			return
		case errors.Is(k.mail.why, errIdle):
			why := fmt.Errorf("%s didn't answer within %s", c.name, c.times.Call)
			p.cancel(k, why.Error())
			writeEvent(w, refuse(why))
			p.mu.Lock()
			silent := p.output.Before(k.sent)
			p.mu.Unlock()
			if silent && c.running() == p {
				// Not one slow call: it has said nothing at all since.
				c.stop("it stopped answering", true)
			}
			return
		default:
			if k.mail.why != nil {
				writeEvent(w, refuse(k.mail.why))
			}
			return // cancelled by the client, which waits for no answer
		}
	}
}

// stream is a session's GET stream: what the server says outside any call.
func (c *command) stream(w http.ResponseWriter, r *http.Request, s *cmdSession) {
	c.mu.Lock()
	s.streams++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		s.streams--
		s.seen, c.used = time.Now(), time.Now()
		c.mu.Unlock()
	}()
	startEvents(w)
	alive := time.NewTicker(keepAlive)
	defer alive.Stop()
	for {
		b, ok := s.mail.next(r.Context(), waits{nil, alive.C, s.over})
		switch {
		case ok:
			writeEvent(w, b)
		case r.Context().Err() == nil && errors.Is(s.mail.why, errAlive):
			writeComment(w)
		default:
			return
		}
	}
}

const keepAlive = 25 * time.Second

func startEvents(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_ = http.NewResponseController(w).Flush()
}

func writeEvent(w http.ResponseWriter, b []byte) {
	_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
	_ = http.NewResponseController(w).Flush()
}

func writeComment(w http.ResponseWriter) {
	_, _ = io.WriteString(w, ": still here\n\n")
	_ = http.NewResponseController(w).Flush()
}

// mailbox is what waits to go out on a stream, read by that stream alone.
type mailbox struct {
	mu     sync.Mutex
	items  [][]byte
	answer []byte // the message that ends it
	closed bool
	failed error
	ready  chan struct{}
	// why is, for the reader, why next returned nothing.
	why error
}

// maxMail bounds what waits for a stream nobody reads; an answer always fits.
const maxMail = 256

func newMailbox() *mailbox { return &mailbox{ready: make(chan struct{}, 1)} }

func (m *mailbox) wake() {
	select {
	case m.ready <- struct{}{}:
	default:
	}
}

func (m *mailbox) put(b []byte, answer bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || !answer && (len(m.items) >= maxMail || slices.ContainsFunc(m.items, func(have []byte) bool { return bytes.Equal(have, b) })) {
		return // full, or it says the same already
	}
	m.items = append(m.items, b)
	if answer {
		m.answer, m.closed = b, true
	}
	m.wake()
}

// last says whether b is the answer.
func (m *mailbox) last(b []byte) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.answer != nil && len(m.items) == 0 && bytes.Equal(m.answer, b)
}

func (m *mailbox) close(why error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed, m.failed = true, why
	}
	m.wake()
}

var (
	errAlive = errors.New("alive")
	errIdle  = errors.New("idle")
	errOver  = errors.New("over")
)

type waits struct {
	idle, alive <-chan time.Time
	over        <-chan struct{}
}

// next waits for the next message. Without one, why says what happened
// instead.
func (m *mailbox) next(ctx context.Context, w waits) (b []byte, ok bool) {
	for {
		m.mu.Lock()
		if len(m.items) > 0 {
			b, m.items = m.items[0], m.items[1:]
			if len(m.items) > 0 {
				m.wake()
			}
			m.mu.Unlock()
			return b, true
		}
		if m.closed {
			m.why = m.failed
			m.mu.Unlock()
			return nil, false
		}
		m.mu.Unlock()
		select {
		case <-m.ready:
		case <-ctx.Done():
			m.why = ctx.Err()
			return nil, false
		case <-w.idle:
			m.why = errIdle
			return nil, false
		case <-w.alive:
			m.why = errAlive
			return nil, false
		case <-w.over:
			m.why = errOver
			return nil, false
		}
	}
}
