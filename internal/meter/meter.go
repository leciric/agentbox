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
// How long anything took is told by a clock that only goes forward and counts
// sleep (bootTime). The wall clock, which may be set back or jump, only says
// which hours the time is filed in.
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
// A command that went on in the background has ended as far as the tool call
// goes, and so has a subagent's call when the turn that began it does. What
// they take from then on isn't seen: it is model time while a turn runs, idle
// between turns, and their waits are only in the stall totals. They have no
// row of their own among the calls that waited.
//
// What can't be measured is unmeasured and in none of them: tool time without
// all three stall totals (missing PSI file, cgroup recreated), a machine
// paused in a turn, and a gap of more than maxGap (suspended or starved). A
// machine stopped, or paused between turns, isn't running: that is nobody's
// time.
//
// A call that never says it runs is only known to have when it returns, so
// the time since it was last written is model time until then, and is moved.
package meter

import (
	"slices"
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

// Event is something that happened to an agent at At, which is as it is
// queued: At says the hour, not how long anything took.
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
	// Boot is how long this machine has been up, sleep included (bootTime).
	Boot func() time.Duration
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
	return &Meter{Read: agent.ReadAgentStalls, VM: ReadVM, Boot: bootTime, Record: record, wake: make(chan struct{}, 1), agents: map[string]*tracked{}}
}

// moment is a point in time: wall says which hour it is in, and boot (Boot)
// how far it is from another.
type moment struct {
	wall time.Time
	boot time.Duration
}

func (t moment) add(d time.Duration) moment { return moment{t.wall.Add(d), t.boot + d} }

func (t moment) since(from moment) time.Duration { return t.boot - from.boot }

type tracked struct {
	target Target
	// The cursor: when it is (nil before the first), and what was read then.
	at   *moment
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
	from         moment
	long, waited time.Duration
	known        bool // the stalls over it were read
}

// call is a tool call, as it was when it began or was last written.
type call struct {
	from moment
	said time.Time // from, on the chat's clock (Event.At)
	read agent.AgentStalls
	ok   bool
}

// began is when a call that e ends started running: at its from, or as much
// later as e says. The model's last write isn't always sent (writeEvery in
// internal/chat).
func (c *call) began(e Event, now moment) moment {
	if later := e.From.Sub(c.said); !e.From.IsZero() && later > 0 {
		return c.from.add(min(later, now.since(c.from)))
	}
	return c.from
}

type wait struct {
	since    moment
	question bool
}

// post queues f, given when it was. The clock is read under the lock, so the
// queue is in its order.
func (m *Meter) post(f func(boot time.Duration)) {
	m.mu.Lock()
	boot := m.Boot()
	m.queue = append(m.queue, func() { f(boot) })
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Event queues e, which happened to t.
func (m *Meter) Event(t Target, e Event) {
	m.post(func(boot time.Duration) { m.handle(t, e, boot) })
}

// Tick queues the minute's sample: running are the agents whose machines
// run and aren't frozen.
func (m *Meter) Tick(now time.Time, running []Target) {
	m.post(func(boot time.Duration) { m.tick(moment{now.Round(0), boot}, running) })
}

// Forget stops measuring an agent, keeping what was measured of it.
func (m *Meter) Forget(id string) {
	m.post(func(time.Duration) {
		if a := m.agents[id]; a != nil {
			m.drop(a)
		}
	})
}

// drop is Forget, done.
func (m *Meter) drop(a *tracked) {
	m.record(a.take(nil))
	delete(m.agents, a.target.ID)
}

// ForgetProject drops all there is of a project that was removed: nothing of
// it is recorded once this returns.
func (m *Meter) ForgetProject(project string) {
	m.working.Lock()
	defer m.working.Unlock()
	m.drain()
	for id, a := range m.agents {
		if a.target.Project == project {
			delete(m.agents, id)
		}
	}
	m.calls = slices.DeleteFunc(m.calls, func(c state.ResourceCall) bool { return c.Project == project })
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

func (m *Meter) handle(t Target, e Event, boot time.Duration) {
	a := m.tracked(t)
	read, ok := m.Read(t.Instance)
	at := moment{e.At.Round(0), boot}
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
		a.writing[e.ID] = &call{from: at, said: e.At, read: read, ok: ok}
	case ToolBegin:
		if a.turn == "" {
			return
		}
		a.wentOn(at)
		delete(a.writing, e.ID)
		if a.tools[e.ID] == nil {
			a.tools[e.ID] = &call{from: at, said: e.At, read: read, ok: ok}
		}
	case ToolEnd:
		c := a.tools[e.ID]
		if c == nil {
			if c = a.writing[e.ID]; c == nil {
				return
			}
			// It never said it ran: it did since it was last written.
			// The end says when that was: not every write is sent.
			a.ranSince(c.began(e, at))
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
		if a.turn == "" {
			// As if stopped (tick), until something happens to it again.
			m.drop(a)
			return
		}
		a.paused = true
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
func (a *tracked) wentOn(at moment) {
	for id, w := range a.waits {
		if w.question && at.since(w.since) > time.Second {
			delete(a.waits, id)
		}
	}
}

// ranSince moves the model time filed since from to tool time.
func (a *tracked) ranSince(from moment) {
	kept := a.held[:0]
	for _, p := range a.held {
		if before := from.since(p.from); before > 0 {
			if before >= p.long {
				kept = append(kept, p)
				continue
			}
			// from falls inside p: only the rest of it was the call's.
			head := p
			head.long = before
			p.from = p.from.add(before)
			p.long -= before
			p.waited = min(p.waited, p.long)
			head.waited -= p.waited
			head.waited = max(head.waited, 0)
			kept = append(kept, head)
		}
		moved := state.ResourceTime{Model: -p.long}
		if p.known {
			moved.ResourceWait, moved.Compute = p.waited, p.long-p.waited
		} else {
			moved.Unmeasured = p.long
		}
		a.file(p.from, p.long, moved)
	}
	a.held = kept
}

// endCall keeps a row of a call that waited long enough for resources.
func (m *Meter) endCall(a *tracked, c *call, e Event, at moment, read agent.AgentStalls, ok bool) {
	if !c.ok || !ok || !continues(c.read, read) {
		return
	}
	cpu, io, mem, known := fullDeltas(c.read, read)
	if !known {
		return
	}
	from := c.began(e, at)
	long := at.since(from)
	waited := min(max(cpu, io, mem), long)
	if waited < MinCallWait {
		return
	}
	m.calls = append(m.calls, state.ResourceCall{
		Project: a.target.Project, Agent: a.target.Name, AgentID: a.target.ID, Turn: a.turn,
		Tool: e.Tool, Command: shortCommand(e.Command), At: from.wall, Wall: long,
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
func (a *tracked) advance(now moment, read agent.AgentStalls, ok bool) {
	prev, prevOK, from := a.read, a.ok, a.at
	if from != nil && now.since(*from) <= 0 {
		a.at.wall = now.wall // the same instant, but the clock may have been set
		return
	}
	a.at, a.read, a.ok = &now, read, ok
	if from == nil {
		return
	}
	long := now.since(*from)
	same := prevOK && ok && continues(prev, read)
	reset := prevOK && ok && !same
	// Between turns, time is only the agent's while its machine runs.
	if a.turn == "" && !same && !reset {
		return
	}
	var r state.ResourceTime
	defer func() { a.file(*from, long, r) }()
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
			p := piece{from: *from, long: long}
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

// file adds what an interval went on to the pending rows of its hours.
func (a *tracked) file(from moment, long time.Duration, what state.ResourceTime) {
	for _, part := range what.ByHour(from.wall, long) {
		r := a.pending[part.Hour.Unix()]
		if r == nil {
			r = &state.ResourceTime{Project: a.target.Project, Agent: a.target.Name, AgentID: a.target.ID, Hour: part.Hour}
			a.pending[part.Hour.Unix()] = r
		}
		r.Add(part)
	}
}

func (m *Meter) tick(now moment, running []Target) {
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
	m.record(append(rows, m.sampleVM(now)...))
}
