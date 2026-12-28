// Package meter measures where each agent's time goes: the model, its tools,
// waits for CPU, disk and memory, waits for somebody, and nothing at all.
//
// It keeps one cursor per agent. Whatever happens to the agent (a turn or a
// tool call starts or ends, somebody is asked something, a minute passes)
// first moves the cursor to now, putting the time since into exactly one
// bucket by what was going on, and only then changes what is going on. The
// buckets therefore add up to the time measured by construction, parallel
// tool calls and subagents count once, and a daemon that restarts begins with
// a new cursor, so nothing is ever counted twice.
//
// The split, of the time measured:
//
//   - waiting: in a turn, and an answer is awaited: a permission, a question,
//     a credential;
//   - resource wait: in a turn, a tool call running and everything in the
//     agent stalled (PSI "full"). CPU, disk and memory stalls overlap, so
//     the largest of the three over each interval is taken, capped at the
//     interval: a lower bound;
//   - compute: the rest of the time a tool call was running. A call runs from
//     when the AI tool says it does, or else from the last the model wrote of
//     it: writing its input is the model's time;
//   - model: the rest of the turn;
//   - idle: the machine running, no turn.
//
// What can't be measured is unmeasured and in none of them: tool time without
// all three stall totals (missing PSI file, cgroup recreated), a machine
// paused, and a gap of more than maxGap (suspended or starved).
//
// A call that never says it runs is only known to have when it returns, so
// the time since it was last written is model time until then, and is moved.
package meter

import (
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/state"
)

const (
	// MinCallWait is how long a tool call must have waited for resources to
	// have a row of its own.
	MinCallWait = 5 * time.Second
	// maxGap is how far apart two moves of a cursor may be: ticks come every
	// minute, so a longer one means nothing here was running.
	maxGap = 3 * time.Minute
	// Every is how often Tick wants calling.
	Every = time.Minute
)

// Kind is what happened.
type Kind int

const (
	TurnBegin Kind = iota
	TurnEnd
	// ToolWrite is the model writing a call that isn't known to run yet.
	ToolWrite
	// ToolBegin is a call starting to run.
	ToolBegin
	ToolEnd
	// WaitBegin is somebody being asked: ID names the wait, and Question
	// says it is one the agent may leave open and carry on beside.
	WaitBegin
	WaitEnd
	PauseBegin
	PauseEnd
)

// Event is something that happened to an agent at At.
type Event struct {
	Kind Kind
	At   time.Time
	// ID is the turn's, the tool call's or the wait's.
	ID       string
	Question bool
	// ToolEnd's: the tool's name, what it ran, and when it started running
	// (for a call that never said it ran, when it was last written).
	Tool, Command string
	From          time.Time
}

// Target is an agent that can be measured: one with a machine on this host.
type Target struct {
	ID, Project, Name, Instance string
}

// Meter measures agents. Event and Tick only queue, so whoever calls them
// (the chat, under its lock) never waits; Run does the work.
type Meter struct {
	// Read reads an agent's stall totals; ok false when it has no cgroup.
	Read func(instance string) (agent.AgentStalls, bool)
	// VM reads the VM's own totals (ReadVM); ok false when there are none.
	VM func() (VMReading, bool)
	// Record takes finished rows. It must not block.
	Record func([]state.ResourceTime, []state.ResourceCall)

	mu    sync.Mutex
	queue []func()
	wake  chan struct{}

	// Everything below is the working goroutine's (work).
	working sync.Mutex
	agents  map[string]*tracked
	vm      *vmCursor
	calls   []state.ResourceCall
}

// New is a Meter reading this machine, recording with record.
func New(record func([]state.ResourceTime, []state.ResourceCall)) *Meter {
	return &Meter{Read: agent.ReadAgentStalls, VM: ReadVM, Record: record, wake: make(chan struct{}, 1), agents: map[string]*tracked{}}
}

type tracked struct {
	target Target
	// The cursor: when it is, and what was read then.
	at   time.Time
	read agent.AgentStalls
	ok   bool

	turn   string // "" between turns
	paused bool
	tools  map[string]*call // running
	// The calls written and not known to run, each as it was when last
	// written, and the model time filed since that may turn out to be theirs.
	writing map[string]*call
	held    []piece
	waits   map[string]wait

	pending map[int64]*state.ResourceTime // by hour
}

// piece is an interval filed as model while a call was being written.
type piece struct {
	from         time.Time
	long, waited time.Duration
	known        bool // the stalls over it were read
}

// call is a tool call, as it was when it began or was last written.
type call struct {
	from time.Time
	read agent.AgentStalls
	ok   bool
}

type wait struct {
	since    time.Time
	question bool
}

func (m *Meter) post(f func()) {
	m.mu.Lock()
	m.queue = append(m.queue, f)
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Event queues e, which happened to t.
func (m *Meter) Event(t Target, e Event) {
	m.post(func() { m.handle(t, e) })
}

// Tick queues the minute's sample: running are the agents whose machines
// run and aren't frozen.
func (m *Meter) Tick(now time.Time, running []Target) {
	m.post(func() { m.tick(now, running) })
}

// Run does the queued work until done is closed, then what is left.
func (m *Meter) Run(done <-chan struct{}) {
	for {
		select {
		case <-done:
			m.Flush()
			return
		case <-m.wake:
			m.work()
		}
	}
}

// work does what is queued.
func (m *Meter) work() {
	m.working.Lock()
	defer m.working.Unlock()
	m.drain()
}

// drain is work for a caller that holds m.working.
func (m *Meter) drain() {
	for {
		m.mu.Lock()
		queue := m.queue
		m.queue = nil
		m.mu.Unlock()
		if len(queue) == 0 {
			return
		}
		for _, f := range queue {
			f()
		}
	}
}

// Flush does what is queued and records everything measured so far.
func (m *Meter) Flush() {
	m.working.Lock()
	defer m.working.Unlock()
	m.drain()
	var rows []state.ResourceTime
	for _, a := range m.agents {
		rows = a.take(rows)
	}
	m.record(rows)
}

func (m *Meter) record(rows []state.ResourceTime) {
	if len(rows) == 0 && len(m.calls) == 0 {
		return
	}
	m.Record(rows, m.calls)
	m.calls = nil
}

func (a *tracked) take(rows []state.ResourceTime) []state.ResourceTime {
	for _, r := range a.pending {
		rows = append(rows, *r)
	}
	clear(a.pending)
	return rows
}

func (m *Meter) tracked(t Target) *tracked {
	a := m.agents[t.ID]
	if a == nil {
		a = &tracked{tools: map[string]*call{}, writing: map[string]*call{}, waits: map[string]wait{}, pending: map[int64]*state.ResourceTime{}}
		m.agents[t.ID] = a
	}
	a.target = t
	return a
}

func (m *Meter) handle(t Target, e Event) {
	a := m.tracked(t)
	read, ok := m.Read(t.Instance)
	at := e.At.Round(0) // the wall clock: the monotonic one stops in a sleep
	a.advance(at, read, ok)
	switch e.Kind {
	case TurnBegin:
		a.turn, a.paused = e.ID, false
		a.forget()
	case TurnEnd:
		a.turn, a.paused = "", false
		a.forget()
		m.record(a.take(nil))
	case ToolWrite:
		if a.turn == "" || a.tools[e.ID] != nil {
			return
		}
		a.wentOn(at)
		a.writing[e.ID] = &call{from: at, read: read, ok: ok}
	case ToolBegin:
		if a.turn == "" {
			return
		}
		a.wentOn(at)
		delete(a.writing, e.ID)
		if a.tools[e.ID] == nil {
			a.tools[e.ID] = &call{from: at, read: read, ok: ok}
		}
	case ToolEnd:
		c := a.tools[e.ID]
		if c == nil {
			if c = a.writing[e.ID]; c == nil {
				return
			}
			// It never said it ran: it did since it was last written.
			// The end says when that was: not every write is sent.
			if wrote := e.From.Round(0); wrote.After(c.from) {
				a.ranSince(wrote)
			} else {
				a.ranSince(c.from)
			}
		}
		delete(a.tools, e.ID)
		delete(a.writing, e.ID)
		m.endCall(a, c, e, at, read, ok)
	case WaitBegin:
		if _, open := a.waits[e.ID]; !open && a.turn != "" {
			a.waits[e.ID] = wait{since: at, question: e.Question}
		}
	case WaitEnd:
		delete(a.waits, e.ID)
	case PauseBegin:
		a.paused = a.turn != ""
	case PauseEnd:
		a.paused = false
	}
	if len(a.writing) == 0 {
		a.held = nil // nothing left it could turn out to be
	}
}

// forget drops everything a turn had open.
func (a *tracked) forget() {
	clear(a.tools)
	clear(a.writing)
	clear(a.waits)
	a.held = nil
}

// wentOn drops the questions left open: a call made since one was asked says
// the agent carried on with its work beside it.
func (a *tracked) wentOn(at time.Time) {
	for id, w := range a.waits {
		if w.question && at.Sub(w.since) > time.Second {
			delete(a.waits, id)
		}
	}
}

// ranSince moves the model time filed since from to tool time.
func (a *tracked) ranSince(from time.Time) {
	kept := a.held[:0]
	for _, p := range a.held {
		filed := p.from // its hour is the row the whole piece was filed in
		if before := from.Sub(p.from); before > 0 {
			if before >= p.long {
				kept = append(kept, p)
				continue
			}
			// from falls inside p: only the rest of it was the call's.
			head := p
			head.long = before
			p.long -= before
			p.waited = min(p.waited, p.long)
			head.waited -= p.waited
			head.waited = max(head.waited, 0)
			kept = append(kept, head)
		}
		r := a.bucket(filed)
		r.Model -= p.long
		if p.known {
			r.ResourceWait += p.waited
			r.Compute += p.long - p.waited
		} else {
			r.Unmeasured += p.long
		}
	}
	a.held = kept
}

// endCall keeps a row of a call that waited long enough for resources.
func (m *Meter) endCall(a *tracked, c *call, e Event, at time.Time, read agent.AgentStalls, ok bool) {
	if !c.ok || !ok || !continues(c.read, read) {
		return
	}
	cpu, io, mem, known := fullDeltas(c.read, read)
	if !known {
		return
	}
	from := c.from
	if ran := e.From.Round(0); ran.After(from) {
		from = ran
	}
	long := at.Sub(from)
	waited := min(max(cpu, io, mem), long)
	if waited < MinCallWait {
		return
	}
	m.calls = append(m.calls, state.ResourceCall{
		Project: a.target.Project, Agent: a.target.Name, AgentID: a.target.ID, Turn: a.turn,
		Tool: e.Tool, Command: shortCommand(e.Command), At: from, Wall: long,
		Waited: waited, CPU: cpu, IO: io, Memory: mem,
	})
}

// continues says whether after was read from the same cgroup as before, with
// no total gone backwards.
func continues(before, after agent.AgentStalls) bool {
	if before.Cgroup != after.Cgroup {
		return false
	}
	return forward(before.CPU, after.CPU) && forward(before.IO, after.IO) && forward(before.Memory, after.Memory)
}

// forward says that neither total of a resource went backwards, as far as
// both readings have it.
func forward(before, after *agent.Stall) bool {
	return before == nil || after == nil || (after.Some >= before.Some && after.Full >= before.Full)
}

// fullDeltas is the full stall of each resource between two readings; known
// is false unless all three were read both times.
func fullDeltas(before, after agent.AgentStalls) (cpu, io, mem time.Duration, known bool) {
	if before.CPU == nil || before.IO == nil || before.Memory == nil || after.CPU == nil || after.IO == nil || after.Memory == nil {
		return 0, 0, 0, false
	}
	return after.CPU.Full - before.CPU.Full, after.IO.Full - before.IO.Full, after.Memory.Full - before.Memory.Full, true
}

// advance moves the cursor to now, filing the time since it.
func (a *tracked) advance(now time.Time, read agent.AgentStalls, ok bool) {
	prev, prevOK, from := a.read, a.ok, a.at
	if !from.IsZero() && !now.After(from) {
		return // the same instant, or the clock was set back
	}
	a.at, a.read, a.ok = now, read, ok
	if from.IsZero() {
		return
	}
	long := now.Sub(from)
	same := prevOK && ok && continues(prev, read)
	reset := prevOK && ok && !same
	// Between turns, time is only the agent's while its machine runs.
	if a.turn == "" && !same && !reset {
		return
	}
	r := a.bucket(from)
	if long > maxGap {
		r.Unmeasured += long
		return
	}
	if same {
		addStall(&r.CPU, prev.CPU, read.CPU, long)
		addStall(&r.IO, prev.IO, read.IO, long)
		addStall(&r.Memory, prev.Memory, read.Memory, long)
	}
	switch {
	case a.turn == "" && same:
		r.Idle += long
	case a.turn == "" || a.paused:
		r.Unmeasured += long
	case len(a.waits) > 0:
		r.Waiting += long
	case len(a.tools) > 0:
		cpu, io, mem, known := fullDeltas(prev, read)
		if !same || !known {
			r.Unmeasured += long
			return
		}
		waited := min(max(cpu, io, mem), long)
		r.ResourceWait += waited
		r.Compute += long - waited
	default:
		r.Model += long
		if len(a.writing) > 0 {
			p := piece{from: from, long: long}
			if cpu, io, mem, known := fullDeltas(prev, read); same && known {
				p.waited, p.known = min(max(cpu, io, mem), long), true
			}
			a.held = append(a.held, p)
		}
	}
}

func addStall(to *state.ResourceStall, before, after *agent.Stall, long time.Duration) {
	if before == nil || after == nil {
		return
	}
	to.Some += after.Some - before.Some
	to.Full += after.Full - before.Full
	to.Measured += long
}

// bucket is the pending row of the hour an interval began in.
func (a *tracked) bucket(from time.Time) *state.ResourceTime {
	hour := from.Truncate(time.Hour)
	r := a.pending[hour.Unix()]
	if r == nil {
		r = &state.ResourceTime{Project: a.target.Project, Agent: a.target.Name, AgentID: a.target.ID, Hour: hour}
		a.pending[hour.Unix()] = r
	}
	return r
}

func (m *Meter) tick(now time.Time, running []Target) {
	now = now.Round(0)
	var rows []state.ResourceTime
	on := make(map[string]bool, len(running))
	for _, t := range running {
		on[t.ID] = true
		a := m.tracked(t)
		read, ok := m.Read(t.Instance)
		a.advance(now, read, ok)
	}
	for id, a := range m.agents {
		if !on[id] {
			if a.turn == "" {
				// Stopped or frozen: what was measured is kept, and the
				// next time it runs starts a new baseline.
				rows = a.take(rows)
				delete(m.agents, id)
				continue
			}
			read, ok := m.Read(a.target.Instance)
			a.advance(now, read, ok)
		}
		rows = a.take(rows)
	}
	if r, ok := m.sampleVM(now); ok {
		rows = append(rows, r)
	}
	m.record(rows)
}
