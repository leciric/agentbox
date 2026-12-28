package connectors

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/hostcmd"
	"agentbox/internal/state"
)

// A connector that runs a command: a stdio MCP server on the user's own
// computer (internal/hostcmd), used by every agent of the projects it is on
// in. Its agents reach it as they do a remote one, through their relay, with
// this standing in for the server (commandhttp.go).
//
// There is one process, however many agents use it. A stdio server is written
// for one client, so this is that client: it starts the server and
// initializes it itself, gives every request an ID of its own and every
// answer back to the one session that asked (process). One each would keep
// what a server remembers of its client apart, but these are programs on the
// user's computer that share something there anyway: Roblox Studio's, which
// this was made for, serves its other copies from the first, and ending that
// one leaves the rest without Studio for some seconds. What a server does
// remember of its client, its agents share.
//
// A chat that starts while the command can't run still gets its tools, as
// they were when it last ran (listing), or the one tool that starts it
// (startTool); the next call starts it.

// CommandTimes are how long things are given; zero is the default.
type CommandTimes struct {
	// Start is how long a call waits for the command to answer initialize, and
	// StartLimit how long that may take: npx downloads a server the first time,
	// and would start over if it was stopped at it. List is for a chat that
	// asks for the tools of one that never ran.
	Start, StartLimit, List time.Duration
	// Call is how long a call goes without an answer or progress.
	Call time.Duration
	// Grace is how long it runs on once no chat has it, Idle how long while
	// one does but calls nothing.
	Grace, Idle time.Duration
	// Sweep is how often that is looked at.
	Sweep time.Duration
	// Settle is how long a server that lists no tools as it starts, and had
	// some, is given to find them.
	Settle time.Duration
}

func (t CommandTimes) orDefaults() CommandTimes {
	return CommandTimes{
		Start: cmp.Or(t.Start, time.Minute), StartLimit: cmp.Or(t.StartLimit, 10*time.Minute), List: cmp.Or(t.List, 20*time.Second), Call: cmp.Or(t.Call, 10*time.Minute),
		Grace: cmp.Or(t.Grace, 5*time.Minute), Idle: cmp.Or(t.Idle, 30*time.Minute),
		Sweep: cmp.Or(t.Sweep, 15*time.Second), Settle: cmp.Or(t.Settle, 3*time.Second),
	}
}

const (
	// maxStarts in startsWindow is as often as a command is started: one
	// that keeps ending is left alone for the rest of it.
	maxStarts    = 6
	startsWindow = time.Minute
	// maxCommandMessage bounds one message from a command: a screenshot is
	// a few MB.
	maxCommandMessage = 64 << 20
	// otherLists is how long a server has for each list that isn't its tools.
	otherLists = 3 * time.Second
	// tailLines and tailChars bound what an error quotes of its stderr.
	tailLines = 12
	tailChars = 1500
)

// command is one connector's, for as long as the daemon runs.
type command struct {
	s     *Service
	id    string
	name  string
	times CommandTimes

	mu       sync.Mutex
	spec     hostcmd.Spec
	sealed   []byte // its variables' values
	proc     *process
	starting *attempt
	ending   *process // stopped, and maybe not ended yet
	starts   []time.Time
	why      string // why it last failed
	listing  *listing
	loaded   bool // the listing kept from before was looked for
	sessions map[sessionKey]*cmdSession
	subs     map[string]map[*cmdSession]bool // resource URI → who follows it
	used     time.Time                       // when a call last ended, or a session
}

type attempt struct {
	done chan struct{}
	proc *process
	err  error
	// giveUp ends it, stopping the command.
	giveUp context.CancelCauseFunc
	// trying is the process that hasn't answered yet, under the command's mu.
	trying *process
}

// errStopped is why an attempt was given up on when nothing is wrong.
type errStopped struct{ error }

func specOf(c state.Connector) hostcmd.Spec {
	return hostcmd.Spec{ID: c.Command.ID, Name: c.Name, Command: c.Command.Command, Args: c.Command.Args, Env: c.Command.Env, Revision: c.Command.Revision}
}

// command is the one of c, whose spec is kept up with c's.
func (s *Service) command(c state.Connector) *command {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.commands == nil {
		s.commands = map[string]*command{}
	}
	cmd := s.commands[c.Command.ID]
	if cmd == nil {
		cmd = &command{s: s, id: c.Command.ID, name: c.Name, times: s.CommandTimes.orDefaults(), spec: specOf(c), sealed: c.Command.Values}
		s.commands[c.Command.ID] = cmd
	}
	return cmd
}

// SpecOf is what the connector with a command's ID runs, and with what
// values, for the computer to show the user and to run (hostcmd.Link.Lookup).
func (s *Service) SpecOf(ctx context.Context, id string) (hostcmd.Spec, map[string]string, error) {
	wide, err := s.State.Connectors(ctx, "", "")
	if err != nil {
		return hostcmd.Spec{}, nil, err
	}
	for _, c := range wide {
		if c.Command != nil && c.Command.ID == id {
			values, err := s.values(c.Command.Values)
			return specOf(c), values, err
		}
	}
	return hostcmd.Spec{}, nil, errors.New("no connector runs this command any more")
}

func (s *Service) values(sealed []byte) (map[string]string, error) {
	values := map[string]string{}
	if len(sealed) == 0 {
		return values, nil
	}
	b, err := s.Secrets.Open(sealed)
	if err != nil {
		return nil, err
	}
	return values, json.Unmarshal([]byte(b), &values)
}

// CommandScopeChanged follows a change to a command's connector: it stops the
// command when it changed, went, or is on in no project, and ends the
// sessions of the projects it is off in.
func (s *Service) CommandScopeChanged(ctx context.Context, name string) {
	c, err := s.State.Connector(ctx, "", "", name)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return
	}
	s.mu.Lock()
	var gone []*command
	var kept *command
	for id, cmd := range s.commands {
		if cmd.name != name {
			continue
		}
		if err != nil || c.Command == nil || c.Command.ID != id {
			gone = append(gone, cmd)
			delete(s.commands, id)
		} else {
			kept = cmd
		}
	}
	s.mu.Unlock()
	for _, cmd := range gone {
		cmd.endSessions(func(string) bool { return true })
		cmd.stop("it was removed", false)
		if s.Commands != nil {
			s.Commands.Forget(cmd.id)
		}
	}
	if kept == nil {
		return
	}
	kept.endSessions(func(project string) bool { return !c.EnabledFor(project) })
	spec := specOf(c)
	kept.mu.Lock()
	changed := kept.spec.Fingerprint() != spec.Fingerprint()
	kept.spec, kept.sealed = spec, c.Command.Values
	if changed {
		kept.why, kept.starts, kept.listing = "", nil, nil
	}
	kept.mu.Unlock()
	on := c.Enabled
	for _, in := range c.Overrides {
		on = on || in
	}
	switch {
	case changed:
		kept.stop("its command was changed", false)
	case !on:
		kept.stop("it was turned off", false)
	}
}

// commandStatus is where a command's connector stands. One that failed to
// start says why, and is tried again at the next call all the same.
func (s *Service) commandStatus(c state.Connector) (status, why string) {
	if s.CommandsRefused != nil {
		if err := s.CommandsRefused(); err != nil {
			return api.ConnectorError, err.Error()
		}
	}
	cmd := s.command(c)
	switch err := s.checkCommand(specOf(c)); {
	case errors.Is(err, hostcmd.ErrNotApproved):
		return api.ConnectorApproval, ""
	case err != nil:
		return api.ConnectorError, s.noHost()
	}
	cmd.mu.Lock()
	defer cmd.mu.Unlock()
	if cmd.why != "" {
		return api.ConnectorError, cmd.why
	}
	return api.ConnectorConnected, ""
}

func (s *Service) checkCommand(spec hostcmd.Spec) error {
	if s.Commands == nil {
		return hostcmd.ErrNoHost
	}
	return s.Commands.Check(spec)
}

func (s *Service) noHost() string {
	if s.NoHost != nil {
		return s.NoHost()
	}
	return hostcmd.ErrNoHost.Error()
}

// commandInfo is a command as the API shows it.
func (s *Service) commandInfo(ctx context.Context, c state.Connector) *api.ConnectorCommand {
	cmd := s.command(c)
	l := cmd.lists(ctx)
	out := &api.ConnectorCommand{
		ID: c.Command.ID, Command: c.Command.Command, Args: append([]string{}, c.Command.Args...),
		Env: append([]string{}, c.Command.Env...), State: api.CommandStopped, Tools: -1,
	}
	if l != nil {
		out.Tools = len(l.Lists[listTools])
	}
	cmd.mu.Lock()
	defer cmd.mu.Unlock()
	out.Error = cmd.why
	switch {
	case cmd.proc != nil:
		out.State = api.CommandRunning
	case cmd.starting != nil:
		out.State = api.CommandStarting
	}
	return out
}

// CheckCommand starts a command's connector, as the user asks in Settings,
// and reads its tools: nil when it works.
func (s *Service) CheckCommand(ctx context.Context, c state.Connector) error {
	if c.Command == nil {
		return fmt.Errorf("%s is a remote server, and runs no command", c.Name)
	}
	cmd := s.command(c)
	cmd.mu.Lock()
	cmd.starts = nil // the user asks: not one that keeps ending on its own
	cmd.mu.Unlock()
	p, err := cmd.ensure(ctx)
	if err != nil {
		return err
	}
	return cmd.refresh(ctx, p)
}

// ensure is the command running, started if it isn't. It waits for a start
// under way, and gives up with ctx, not the start.
func (c *command) ensure(ctx context.Context) (*process, error) {
	c.mu.Lock()
	if c.proc != nil {
		defer c.mu.Unlock()
		return c.proc, nil
	}
	a := c.starting
	if a == nil {
		if err := c.s.checkCommand(c.spec); err != nil {
			c.mu.Unlock()
			return nil, c.refused(err)
		}
		now := time.Now()
		c.starts = slices.DeleteFunc(c.starts, func(t time.Time) bool { return now.Sub(t) > startsWindow })
		if len(c.starts) >= maxStarts {
			wait := (startsWindow - now.Sub(c.starts[0])).Round(time.Second)
			why := c.why
			c.mu.Unlock()
			return nil, fmt.Errorf("%s was started %d times in the last minute and keeps stopping: AgentBox starts it again in %s at the earliest. %s", c.name, maxStarts, wait, why)
		}
		c.starts = append(c.starts, now)
		started, giveUp := context.WithCancelCause(context.Background())
		a = &attempt{done: make(chan struct{}), giveUp: giveUp}
		c.starting, c.why = a, ""
		go c.start(started, a, c.spec, c.sealed, c.ending)
		c.mu.Unlock()
		c.changed()
	} else {
		c.mu.Unlock()
	}
	patience := time.NewTimer(c.times.Start)
	defer patience.Stop()
	select {
	case <-a.done:
		return a.proc, a.err
	case <-patience.C:
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ctx.Err()
		}
	}
	c.mu.Lock()
	p := a.trying
	c.mu.Unlock()
	said := ""
	if p != nil {
		said = p.wrote()
	}
	return nil, fmt.Errorf("%s is still starting on the user's computer, and goes on: the first time, it may be downloading what it runs (npx does), which can take minutes. Try again in a moment%s", c.name, said)
}

func (c *command) refused(err error) error {
	switch {
	case errors.Is(err, hostcmd.ErrNotApproved):
		return fmt.Errorf("%s runs a command on the user's computer that they haven't approved as it is now: ask them to approve it there, in AgentBox's Settings → Connectors", c.name)
	case errors.Is(err, hostcmd.ErrNoHost):
		return fmt.Errorf("%s runs on the user's computer, which can't start it: %s", c.name, c.s.noHost())
	}
	return err
}

// start is one attempt, ending in a.
func (c *command) start(ctx context.Context, a *attempt, spec hostcmd.Spec, sealed []byte, before *process) {
	defer a.giveUp(nil)
	ctx, cancel := context.WithTimeout(ctx, c.times.StartLimit)
	defer cancel()
	p, err := c.launch(ctx, a, spec, sealed, before)
	var stopped errStopped
	given := errors.As(context.Cause(ctx), &stopped)
	c.mu.Lock()
	if err == nil {
		// Ended already: its reader found nobody to tell.
		err = p.why()
	}
	if err == nil && given {
		// Given up on as it answered.
		err, c.ending = stopped, p
		go p.end()
	}
	if err == nil && c.spec.Fingerprint() != spec.Fingerprint() {
		err = fmt.Errorf("%s was changed while it started: try again", c.name)
		c.ending = p
		go p.end()
	}
	c.starting = nil
	if err != nil {
		if a.err = err; !given {
			c.why = err.Error()
		}
	} else {
		c.why, c.proc, a.proc = "", p, p
		c.used = time.Now()
		go c.sweep(p)
	}
	c.mu.Unlock()
	close(a.done)
	c.changed()
	if err != nil {
		c.s.logf("connector %s: its command didn't start", c.name) // why may quote what it printed
		return
	}
	go func() {
		if c.refresh(context.Background(), p) == nil {
			c.resubscribe(p)
		}
	}()
}

func (c *command) launch(ctx context.Context, a *attempt, spec hostcmd.Spec, sealed []byte, before *process) (*process, error) {
	if before != nil {
		select {
		case <-before.ended:
		case <-ctx.Done():
			return nil, fmt.Errorf("%s's last run hasn't ended on the user's computer yet", c.name)
		}
	}
	values, err := c.s.values(sealed)
	if err != nil {
		return nil, fmt.Errorf("%s's variables: %w", c.name, err)
	}
	run, err := c.s.Commands.Start(ctx, spec, values)
	if err != nil {
		return nil, c.refused(err)
	}
	p := &process{c: c, run: run, values: values, calls: map[int64]*call{}, asked: map[int64]*question{}, ended: make(chan struct{})}
	go p.read()
	capabilities := map[string]any{}
	c.mu.Lock()
	a.trying = p
	for _, s := range c.sessions {
		for _, k := range []string{"sampling", "elicitation"} {
			if v, ok := s.capabilities[k]; ok {
				capabilities[k] = v
			}
		}
	}
	c.mu.Unlock()
	raw, err := p.ask(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion, "capabilities": capabilities,
		"clientInfo": map[string]any{"name": "agentbox", "version": "1"},
	})
	if err == nil {
		err = json.Unmarshal(raw, &p.server)
	}
	if err == nil {
		err = p.write(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	}
	if err == nil {
		return p, nil
	}
	var stopped errStopped
	switch {
	case errors.As(context.Cause(ctx), &stopped):
		err = stopped
	case ctx.Err() != nil:
		err = fmt.Errorf("%s didn't answer within %s of starting%s", c.name, c.times.StartLimit, p.wrote())
	}
	c.mu.Lock()
	c.ending = p
	c.mu.Unlock()
	go p.end()
	return nil, err
}

// stop ends the command, if it runs or is starting, failing what it was working on with why;
// failed says that is something wrong with it, for Settings to show.
func (c *command) stop(why string, failed bool) {
	err := fmt.Errorf("%s stopped: %s", c.name, why)
	c.mu.Lock()
	p := c.proc
	if p == nil && c.starting != nil {
		c.starting.giveUp(errStopped{err})
	}
	if p != nil {
		c.proc, c.ending = nil, p
		if failed {
			c.why = err.Error() + p.wrote()
		}
	}
	c.mu.Unlock()
	if p == nil {
		return
	}
	p.fail(err)
	c.s.logf("connector %s: stopping its command: %s", c.name, why)
	go p.end()
	c.changed()
}

// sweep stops p once nobody uses it.
func (c *command) sweep(p *process) {
	t := time.NewTicker(c.times.Sweep)
	defer t.Stop()
	for {
		select {
		case <-p.ended:
			return
		case <-t.C:
		}
		c.mu.Lock()
		idle, open := time.Since(c.used), false
		for _, s := range c.sessions {
			open = open || s.streams > 0
		}
		stop := c.proc == p && !p.busy() && (!open && idle > c.times.Grace || idle > c.times.Idle)
		c.mu.Unlock()
		if stop {
			c.stop("nobody used it for a while", false)
			return
		}
	}
}

// changed has the daemon publish where the connector stands now.
func (c *command) changed() {
	if c.s.OnChange == nil {
		return
	}
	if conn, err := c.s.State.Connector(context.Background(), "", "", c.name); err == nil && conn.Command != nil && conn.Command.ID == c.id {
		c.s.OnChange(conn, false)
	}
}

// process is one run of a command.
type process struct {
	c      *command
	run    *hostcmd.Process
	values map[string]string
	server serverInfo
	ended  chan struct{}

	refreshing sync.Mutex
	refreshed  time.Time

	mu       sync.Mutex
	next     int64
	calls    map[int64]*call     // what it was asked, by the ID it was asked with
	asked    map[int64]*question // what it asked an agent's AI tool
	gone     error               // why it takes no more calls
	stopping bool
	output   time.Time // when it last wrote a message
	noise    []byte    // the end of what it wrote to stdout that isn't MCP
}

type serverInfo struct {
	ProtocolVersion string                     `json:"protocolVersion"`
	Capabilities    map[string]json.RawMessage `json:"capabilities"`
	Instructions    string                     `json:"instructions,omitempty"`
	ServerInfo      json.RawMessage            `json:"serverInfo,omitempty"`
}

// call is a request on its way: an agent's, or the daemon's own (no session).
type call struct {
	session  *cmdSession
	id       json.RawMessage // as the agent's AI tool has it
	progress json.RawMessage // its progress token, if it gave one
	mail     *mailbox
	sent     time.Time
	n        int64
}

// question is a request the server made, waiting on an agent's AI tool.
type question struct {
	session *cmdSession
	id      json.RawMessage // the server's
}

// rpc is a JSON-RPC message, taken apart as far as routing it needs.
type rpc struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

func (m rpc) hasID() bool { return len(m.ID) > 0 && string(m.ID) != "null" }

func (m rpc) line() []byte {
	b, _ := json.Marshal(struct {
		V string `json:"jsonrpc"`
		rpc
	}{"2.0", m})
	return b
}

func rpcError(id json.RawMessage, code int, msg string) []byte {
	e, _ := json.Marshal(map[string]any{"code": code, "message": msg})
	return rpc{ID: id, Error: e}.line()
}

func rpcResult(id json.RawMessage, result any) []byte {
	b, _ := json.Marshal(result)
	return rpc{ID: id, Result: b}.line()
}

func (p *process) write(v any) error {
	b, ok := v.([]byte)
	if !ok {
		var err error
		if b, err = json.Marshal(v); err != nil {
			return err
		}
	}
	_, err := p.run.Write(append(slices.Clip(b), '\n'))
	return err
}

// send puts a request to the server under an ID of its own. It is refused,
// unsent, by a process that has stopped.
func (p *process) send(s *cmdSession, m rpc) (*call, error) {
	k := &call{session: s, id: m.ID, mail: newMailbox(), sent: time.Now()}
	p.mu.Lock()
	if p.gone != nil {
		defer p.mu.Unlock()
		return nil, p.gone
	}
	p.next++
	k.n = p.next
	m.ID = json.RawMessage(strconv.FormatInt(k.n, 10))
	if s != nil {
		m.Params, k.progress = withProgressToken(m.Params, m.ID)
	}
	p.calls[k.n] = k
	p.mu.Unlock()
	// A write that fails is a process ending, which fails the call.
	_ = p.write(m.line())
	return k, nil
}

// withProgressToken replaces a request's progress token, which two agents may
// both call 1, with the request's own ID, and says what it was.
func withProgressToken(params, id json.RawMessage) (out, token json.RawMessage) {
	var fields, meta map[string]json.RawMessage
	if json.Unmarshal(params, &fields) != nil || json.Unmarshal(fields["_meta"], &meta) != nil || meta["progressToken"] == nil {
		return params, nil
	}
	token = meta["progressToken"]
	meta["progressToken"] = id
	fields["_meta"], _ = json.Marshal(meta)
	out, _ = json.Marshal(fields)
	return out, token
}

// ask is a request of the daemon's own.
func (p *process) ask(ctx context.Context, method string, params any) (json.RawMessage, error) {
	b, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	k, err := p.send(nil, rpc{ID: json.RawMessage("0"), Method: method, Params: b})
	if err != nil {
		return nil, err
	}
	for {
		b, ok := k.mail.next(ctx, waits{})
		if !ok {
			p.drop(k)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, k.mail.why
		}
		var m rpc
		if json.Unmarshal(b, &m) != nil || m.Method != "" {
			continue
		}
		if m.Error != nil {
			var e struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(m.Error, &e)
			return nil, fmt.Errorf("%s answered %s with an error: %s", p.c.name, method, e.Message)
		}
		return m.Result, nil
	}
}

func (p *process) drop(k *call) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.calls, k.n)
}

// cancel gives a call up and tells the server so.
func (p *process) cancel(k *call, reason string) {
	p.mu.Lock()
	_, there := p.calls[k.n]
	delete(p.calls, k.n)
	p.mu.Unlock()
	if there {
		_ = p.write(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": k.n, "reason": reason}})
	}
}

func (p *process) busy() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls) > 0
}

// fail ends every call with why, and takes no more.
func (p *process) fail(why error) {
	p.mu.Lock()
	if p.gone == nil {
		p.gone = why
	}
	calls := p.calls
	p.calls = map[int64]*call{}
	p.mu.Unlock()
	for _, k := range calls {
		k.mail.close(why)
	}
}

// end has the process stop, the way a stdio server is told to, and sees that
// it does. The host makes one that won't (hostcmd.Host).
func (p *process) end() {
	p.mu.Lock()
	p.stopping = true
	p.mu.Unlock()
	p.run.Stop()
	select {
	case <-p.ended:
	case <-time.After(30 * time.Second):
		p.run.Kill()
	}
}

// read takes what the server writes, until it ends.
func (p *process) read() {
	defer close(p.ended)
	r := bufio.NewReaderSize(p.run.Stdout, 64<<10)
	var line []byte
	tooLarge := false
	for {
		part, err := r.ReadSlice('\n')
		if !tooLarge {
			line = append(line, part...)
		}
		if len(line) > maxCommandMessage {
			tooLarge, line = true, nil
			p.fail(fmt.Errorf("%s sent a message larger than %d MB, and was stopped", p.c.name, maxCommandMessage>>20))
			go p.run.Kill()
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if b := bytes.TrimSpace(line); len(b) > 0 {
			p.take(b)
		}
		line = nil // take may have kept it
		if err != nil {
			break
		}
	}
	p.finished(p.run.Exit())
}

// finished settles what is left once the process ended.
func (p *process) finished(exit hostcmd.Exit) {
	c := p.c
	p.mu.Lock()
	stopping, busy, before := p.stopping, len(p.calls) > 0, p.gone
	p.mu.Unlock()
	why := before
	switch {
	case before != nil:
	case exit.Unapproved:
		why = c.refused(hostcmd.ErrNotApproved)
		if exit.Failed != hostcmd.ErrNotApproved.Error() {
			why = fmt.Errorf("%s: %s", c.name, exit.Failed)
		}
	case exit.Failed != "":
		why = fmt.Errorf("%s couldn't start: %s", c.name, exit.Failed)
	default:
		why = fmt.Errorf("%s stopped (%s)%s", c.name, exit, p.wrote())
	}
	p.fail(why)
	c.mu.Lock()
	was := c.proc == p || c.ending == p && !stopping
	if c.proc == p {
		c.proc, c.ending = nil, p
	}
	if was {
		if !stopping && (busy || before != nil || exit.Failed != "" || exit.Signal != "" || exit.Code != 0) {
			c.why = why.Error()
		}
	}
	c.mu.Unlock()
	if was {
		c.s.logf("connector %s: its command ended (%s)", c.name, exit)
		c.changed()
	}
}

var escapes = regexp.MustCompile("\x1b(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\))")

// wrote is the end of what the command wrote to stderr, to say with an
// error, without its variables' values; or of what it wrote to stdout that
// isn't MCP, when that is all there is.
func (p *process) wrote() string {
	text := p.run.Stderr()
	if strings.TrimSpace(text) == "" {
		p.mu.Lock()
		text = strings.ToValidUTF8(string(p.noise), "")
		p.mu.Unlock()
	}
	// The longest first, so one that is part of another leaves nothing of it.
	values := slices.SortedFunc(maps.Values(p.values), func(a, b string) int { return len(b) - len(a) })
	for _, v := range values {
		if len(v) >= 4 {
			text = strings.ReplaceAll(text, v, "***")
		}
	}
	text = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, escapes.ReplaceAllString(text, ""))
	lines := slices.DeleteFunc(strings.Split(text, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" })
	lines = lines[max(0, len(lines)-tailLines):]
	text = strings.Join(lines, "\n")
	if r := []rune(text); len(r) > tailChars {
		text = "…" + string(r[len(r)-tailChars:])
	}
	if text == "" {
		return ""
	}
	return ". It last wrote:\n" + text
}

// take routes one message from the server.
func (p *process) take(b []byte) {
	var m rpc
	if b[0] != '{' || json.Unmarshal(b, &m) != nil || m.Method == "" && !m.hasID() {
		p.mu.Lock()
		p.noise = append(p.noise, append(b[:min(len(b), 1<<10):min(len(b), 1<<10)], '\n')...)
		p.noise = p.noise[max(0, len(p.noise)-(4<<10)):]
		p.mu.Unlock()
		return
	}
	p.mu.Lock()
	p.output = time.Now()
	p.mu.Unlock()
	switch {
	case m.Method == "":
		n, ok := sentID(m.ID)
		if !ok {
			return
		}
		p.mu.Lock()
		k := p.calls[n]
		delete(p.calls, n)
		p.mu.Unlock()
		if k == nil {
			return // given up on
		}
		m.ID = k.id
		k.mail.put(m.line(), true)
		if k.session != nil {
			p.c.mu.Lock()
			p.c.used = time.Now()
			p.c.mu.Unlock()
		}
	case m.hasID():
		p.takeRequest(m)
	default:
		p.takeNotification(m)
	}
}

// sentID reads the id of a response to a request the process was sent: the
// number, or that number as text, since some servers answer 5 with "5". Any
// other text ("05", " 5") is no request's.
func sentID(raw json.RawMessage) (int64, bool) {
	n, err := strconv.ParseInt(strings.Trim(string(raw), `"`), 10, 64)
	sent := strconv.FormatInt(n, 10)
	return n, err == nil && (string(raw) == sent || string(raw) == `"`+sent+`"`)
}

// takeRequest is the server asking something of its client. Nothing in it
// says whose call it is about, so it goes to an agent only when there is one
// it can be.
func (p *process) takeRequest(m rpc) {
	if m.Method == "ping" {
		_ = p.write(rpcResult(m.ID, struct{}{}))
		return
	}
	s, mail := p.only()
	capability, _, _ := strings.Cut(m.Method, "/")
	if s == nil {
		_ = p.write(rpcError(m.ID, -32601, "AgentBox can't tell which of the agents using this server this is for"))
		return
	}
	if _, can := s.capabilities[capability]; !can || capability == "roots" {
		_ = p.write(rpcError(m.ID, -32601, "the agent's AI tool can't answer "+m.Method))
		return
	}
	p.mu.Lock()
	p.next++
	n := p.next
	p.asked[n] = &question{session: s, id: m.ID}
	p.mu.Unlock()
	m.ID, _ = json.Marshal(fmt.Sprintf("%s%d", askedPrefix, n))
	mail.put(m.line(), false)
}

const askedPrefix = "agentbox-"

// answerFrom takes an AI tool's answer to the server: only of the session
// that was asked.
func (p *process) answerFrom(s *cmdSession, m rpc) {
	var id string
	if json.Unmarshal(m.ID, &id) != nil {
		return
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, askedPrefix), 10, 64)
	if err != nil {
		return
	}
	p.mu.Lock()
	q := p.asked[n]
	if q == nil || q.session != s {
		p.mu.Unlock()
		return
	}
	delete(p.asked, n)
	p.mu.Unlock()
	m.ID = q.id
	_ = p.write(m.line())
}

// only is the one session the server can be talking to now: the only one
// with a call under way, and where to reach it. Nil when there are several,
// or none.
func (p *process) only() (*cmdSession, *mailbox) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var last *call
	for _, k := range p.calls {
		if k.session == nil {
			continue
		}
		if last != nil && last.session != k.session {
			return nil, nil
		}
		if last == nil || k.n > last.n {
			last = k
		}
	}
	if last == nil {
		return nil, nil
	}
	return last.session, last.mail
}

func (p *process) takeNotification(m rpc) {
	c := p.c
	switch m.Method {
	case "notifications/progress":
		var params map[string]json.RawMessage
		if json.Unmarshal(m.Params, &params) != nil {
			return
		}
		n, err := strconv.ParseInt(string(params["progressToken"]), 10, 64)
		if err != nil {
			return
		}
		p.mu.Lock()
		k := p.calls[n]
		p.mu.Unlock()
		if k == nil || k.progress == nil {
			return
		}
		params["progressToken"] = k.progress
		m.Params, _ = json.Marshal(params)
		k.mail.put(m.line(), false)
	case "notifications/cancelled":
		// Of something it asked.
		var params map[string]json.RawMessage
		if json.Unmarshal(m.Params, &params) != nil {
			return
		}
		p.mu.Lock()
		var asked *question
		for n, q := range p.asked {
			if bytes.Equal(q.id, params["requestId"]) {
				asked = q
				params["requestId"], _ = json.Marshal(fmt.Sprintf("%s%d", askedPrefix, n))
				delete(p.asked, n)
			}
		}
		p.mu.Unlock()
		if asked != nil {
			m.Params, _ = json.Marshal(params)
			asked.session.mail.put(m.line(), false)
		}
	case "notifications/tools/list_changed", "notifications/resources/list_changed", "notifications/prompts/list_changed":
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), c.times.List)
			defer cancel()
			told := c.relist(ctx, p, true)
			if !slices.Contains(told, m.Method) {
				c.broadcast(rpc{Method: m.Method}.line())
			}
		}()
	case "notifications/resources/updated":
		var params struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(m.Params, &params)
		c.mu.Lock()
		followers := slices.Collect(maps.Keys(c.subs[params.URI]))
		c.mu.Unlock()
		for _, s := range followers {
			s.mail.put(m.line(), false)
		}
	default:
		// A log line may say what an agent is doing: only that agent's.
		if _, mail := p.only(); mail != nil {
			mail.put(m.line(), false)
		}
	}
}

// broadcast sends a notification to every session.
func (c *command) broadcast(line []byte) {
	c.mu.Lock()
	sessions := slices.Collect(maps.Values(c.sessions))
	c.mu.Unlock()
	for _, s := range sessions {
		s.mail.put(line, false)
	}
}

// What a server lists, and so what is kept of it.
const (
	listTools     = "tools/list"
	listResources = "resources/list"
	listTemplates = "resources/templates/list"
	listPrompts   = "prompts/list"
)

// lists are those methods: the capability a server has them with, the field
// of the answer, and what says they changed.
var lists = []struct{ method, capability, field, changed string }{
	{listTools, "tools", "tools", "notifications/tools/list_changed"},
	{listResources, "resources", "resources", "notifications/resources/list_changed"},
	{listTemplates, "resources", "resourceTemplates", "notifications/resources/list_changed"},
	{listPrompts, "prompts", "prompts", "notifications/prompts/list_changed"},
}

// listing is what a server last said it has.
type listing struct {
	Server serverInfo                   `json:"server"`
	Lists  map[string][]json.RawMessage `json:"lists"`
}

// lists is what the server has, as it said last, maybe to an earlier daemon:
// nil when it never ran.
func (c *command) lists(ctx context.Context) *listing {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listing == nil && !c.loaded {
		kept, err := c.s.State.ConnectorListing(ctx, c.name, c.id)
		if err != nil {
			return nil
		}
		c.loaded = true
		var l listing
		if kept != "" && json.Unmarshal([]byte(kept), &l) == nil {
			c.listing = &l
		}
	}
	return c.listing
}

// refresh reads what a server that runs has now, unless that was just done.
func (c *command) refresh(ctx context.Context, p *process) error {
	ctx, cancel := context.WithTimeout(ctx, c.times.List)
	defer cancel()
	c.relist(ctx, p, false)
	if c.lists(ctx) == nil {
		return cmp.Or(p.why(), fmt.Errorf("%s didn't say what tools it has", c.name))
	}
	return nil
}

func (p *process) why() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.gone
}

// relist reads p's lists, keeps them and tells every session of those that
// changed, saying which it told of. Without force, lists read a moment ago
// will do.
func (c *command) relist(ctx context.Context, p *process, force bool) (told []string) {
	p.refreshing.Lock()
	defer p.refreshing.Unlock()
	if !force && time.Since(p.refreshed) < 2*time.Second {
		return nil
	}
	before := c.lists(ctx)
	now := &listing{Server: p.server, Lists: map[string][]json.RawMessage{}}
	for _, l := range lists {
		if _, ok := p.server.Capabilities[l.capability]; !ok {
			continue
		}
		had := 0
		if before != nil {
			had = len(before.Lists[l.method])
		}
		// Its tools are what matters: one that says it has resources and never
		// lists them holds up nothing.
		within := ctx
		if l.method != listTools {
			var cancel context.CancelFunc
			within, cancel = context.WithTimeout(ctx, otherLists)
			defer cancel()
		}
		items, err := p.list(within, l.method, l.field)
		if err == nil && len(items) == 0 && had > 0 && p.refreshed.IsZero() {
			// It has only just started: it may not have found them yet.
			select {
			case <-time.After(c.times.Settle):
				items, err = p.list(within, l.method, l.field)
			case <-ctx.Done():
				return nil
			}
		}
		if err != nil && (l.method == listTools || p.why() != nil) {
			return nil
		}
		now.Lists[l.method] = items
	}
	p.refreshed = time.Now()
	b, err := json.Marshal(now)
	if err != nil {
		return nil
	}
	c.mu.Lock()
	if c.proc != p {
		c.mu.Unlock()
		return nil
	}
	c.listing, c.loaded = now, true
	c.mu.Unlock()
	was, _ := json.Marshal(before)
	if bytes.Equal(was, b) {
		return nil
	}
	if err := c.s.State.SetConnectorListing(ctx, c.name, c.id, string(b)); err != nil {
		c.s.logf("connector %s: keeping its tools: %v", c.name, err)
	}
	for _, l := range lists {
		var old []json.RawMessage
		if before != nil {
			old = before.Lists[l.method]
		}
		if !slices.EqualFunc(old, now.Lists[l.method], func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) && !slices.Contains(told, l.changed) {
			told = append(told, l.changed)
			c.broadcast(rpc{Method: l.changed}.line())
		}
	}
	c.changed()
	return told
}

// list is every page of one list.
func (p *process) list(ctx context.Context, method, field string) ([]json.RawMessage, error) {
	all := []json.RawMessage{}
	cursor := ""
	for range 100 {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := p.ask(ctx, method, params)
		if err != nil {
			return nil, err
		}
		var page map[string]json.RawMessage
		var items []json.RawMessage
		var next string
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(page[field], &items)
		_ = json.Unmarshal(page["nextCursor"], &next)
		for _, item := range items {
			var compact bytes.Buffer
			if json.Compact(&compact, item) == nil {
				all = append(all, compact.Bytes())
			}
		}
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return all, nil
}

// resubscribe follows again, on a new process, what sessions followed.
func (c *command) resubscribe(p *process) {
	c.mu.Lock()
	uris := slices.Collect(maps.Keys(c.subs))
	c.mu.Unlock()
	for _, uri := range uris {
		ctx, cancel := context.WithTimeout(context.Background(), c.times.List)
		_, _ = p.ask(ctx, "resources/subscribe", map[string]any{"uri": uri})
		cancel()
	}
}

// closeCommands ends every command, as the daemon stops, waiting a little for
// them to, those still starting too.
func (s *Service) closeCommands() {
	s.mu.Lock()
	all := slices.Collect(maps.Values(s.commands))
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, c := range all {
		c.endSessions(func(string) bool { return true })
		c.mu.Lock()
		p, a := c.proc, c.starting
		c.mu.Unlock()
		c.stop("AgentBox is stopping", false)
		wg.Go(func() {
			if a != nil {
				select {
				case <-a.done:
				case <-ctx.Done():
					return
				}
				// What it had started, which is only told to end by now.
				c.mu.Lock()
				p = a.trying
				c.mu.Unlock()
			}
			if p != nil {
				select {
				case <-p.ended:
				case <-ctx.Done():
				}
			}
		})
	}
	wg.Wait()
}
