package chat

import (
	"fmt"
	"slices"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/meter"
	"agentbox/internal/state"
)

// What a turn's time goes on. Every moment of a turn is in one part and only
// one, so its parts add up to its wall time: where several things went on at
// once, the first of layers to cover the moment has it. What the model and
// the tools don't account for is a wait with a name (api.Part…), and what
// nothing accounts for is api.PartOther: a turn that has much of that has
// something AgentBox doesn't know of yet, which the log then says.

// The parts that have a field of their own in a timing row.
const (
	partStart = "start"
	partModel = "model"
	partTools = "tools"
)

const (
	// silentAfter is how long the model may stream nothing before the time
	// is no longer counted as its work but as silence (api.PartSilent): a
	// request that hangs, or that the AI tool sends again and again.
	silentAfter = 5 * time.Minute
	// pauseAfter is how long it may pause after something it streamed, with
	// nothing asked of it since, before subagents or background work, if
	// any run, are what the turn waits for: claude-agent-acp holds a turn
	// open for the subagents it left in the background.
	pauseAfter = time.Minute
	// longWait is how long a wait gets a timing row of its own, so the
	// longest can be listed.
	longWait = time.Minute
)

// waited says whether a part is a wait, rather than the turn at work: a build
// that ran for an hour isn't among the longest waits.
func waited(part string) bool { return part != partStart && part != partModel && part != partTools }

// unexplained says whether a part is time nobody can account for, so that a
// long stretch of it belongs in the log.
func unexplained(part string) bool {
	switch part {
	case api.PartSilent, api.PartEnding, api.PartOther:
		return true
	}
	return false
}

// stretch is a span of a turn's time that is all one part.
type stretch struct {
	span
	part string
}

// lull is a time the model streamed nothing for long: asked says a request
// was waiting for its answer, rather than the model pausing in one.
type lull struct {
	span
	asked bool
}

// wait is something a turn waits for that the daemon told of (Manager.Waits,
// Paused) or saw (Looked). A zero to is one still going on.
type wait struct {
	span
	part string
}

// timedFrom is when the time t's row covers starts.
func (t *turn) timedFrom() time.Time {
	if !t.resumedAt.IsZero() {
		return t.resumedAt
	}
	return t.startedAt
}

// generatedSpan files the time from the last the model was asked, or
// streamed, to now, when it streamed again or the turn ended.
func (t *turn) generatedSpan(from, now time.Time, asked bool) {
	s := span{from: from, to: now}
	if long := now.Sub(from); long >= silentAfter || (!asked && long >= pauseAfter) {
		t.lulls = append(t.lulls, lull{s, asked})
		return
	}
	if n := len(t.model); n > 0 && !t.model[n-1].to.Before(from) {
		t.model[n-1].to = now // one stretch, however many chunks streamed it
		return
	}
	t.model = append(t.model, s)
}

// wall is at on the wall clock alone. The monotonic clock a time.Now carries,
// and Sub and Before prefer, stands still while the machine is suspended: a
// night asleep in the middle of a turn would be missing from it, though the
// chat shows when it began and ended.
func wall(at time.Time) time.Time { return at.Round(0) }

// stretches is t's time up to now, part by part, in the order it went by, on
// the wall clock. How long the model was silent is told on the monotonic one,
// which leaves a sleep out.
func (t *turn) stretches(now time.Time) []stretch {
	awake := now
	from, now := wall(t.timedFrom()), wall(now)
	type layer struct {
		part  string
		spans []span
	}
	var layers []layer
	add := func(part string, spans ...span) {
		on := make([]span, len(spans))
		for i, s := range spans {
			on[i] = span{from: wall(s.from), to: wall(s.to), what: s.what}
		}
		layers = append(layers, layer{part, on})
	}
	waits := func(part string) (out []span) {
		for _, w := range t.others {
			if w.part != part {
				continue
			}
			s := span{from: wall(w.from), to: wall(w.to), what: w.what}
			if s.to.IsZero() {
				s.to = now
			}
			if part == api.PartQuestion || part == api.PartCredential {
				// A command run since says the agent went on with its work
				// and left the question open beside it.
				out = append(out, minus([]span{s}, t.toolsSince(s.from.Add(time.Second)))...)
				continue
			}
			out = append(out, s)
		}
		return out
	}

	if t.adopted {
		add(api.PartAway, span{from: from, to: t.promptAt})
	}
	add(api.PartAsleep, waits(api.PartAsleep)...)
	add(api.PartPaused, waits(api.PartPaused)...)
	switch {
	case t.adopted:
	case !t.promptAt.IsZero():
		add(partStart, span{from: from, to: t.promptAt})
	case !t.woken:
		// Its prompt never went: it waited for the tool all along.
		add(partStart, span{from: from, to: now})
	}

	model, lulls, ending := slices.Clone(t.model), slices.Clone(t.lulls), []span(nil)
	switch {
	case t.genFrom.IsZero():
	case t.askedAt.IsZero():
		// The model said its last: what is left is the AI tool ending.
		ending = append(ending, span{from: t.genFrom, to: now})
	case awake.Sub(t.genFrom) >= silentAfter:
		lulls = append(lulls, lull{span{from: t.genFrom, to: now}, true})
	default:
		model = append(model, span{from: t.genFrom, to: now}) // a request it never answered
	}
	add(partModel, model...)

	var tools, compactions []span
	for _, s := range t.toolSpans {
		if s.what == compactionTitle {
			compactions = append(compactions, s)
		} else {
			tools = append(tools, s)
		}
	}
	perms := t.perms
	if !t.permFrom.IsZero() {
		perms = append(slices.Clone(perms), span{from: t.permFrom, to: now, what: t.permFor})
	}
	add(api.PartCompaction, compactions...)
	add(api.PartPermission, perms...)
	add(api.PartQuestion, waits(api.PartQuestion)...)
	add(api.PartCredential, waits(api.PartCredential)...)
	add(partTools, tools...)

	var silent, paused, short []span
	for _, l := range lulls {
		switch {
		case l.asked:
			silent = append(silent, l.span)
		case l.to.Sub(l.from) >= silentAfter:
			paused = append(paused, l.span)
		default:
			short = append(short, l.span)
		}
	}
	add(api.PartSilent, silent...)
	var subagents, background []span
	if ad := t.on; ad != nil {
		for _, sa := range ad.subagents {
			if s := (span{from: sa.card.CreatedAt, to: sa.endedAt, what: sa.card.Subagent.Name}); sa.card.Subagent.State == subagentRunning {
				s.to = now
				subagents = append(subagents, s)
			} else {
				if s.to.IsZero() {
					s.to = sa.card.UpdatedAt // it went with its session
				}
				subagents = append(subagents, s)
			}
		}
		for _, b := range ad.tasks {
			if b.kind == taskTurn {
				continue
			}
			s := span{from: b.startedAt, to: b.endedAt, what: b.kind}
			if !b.done {
				s.to = now
			}
			background = append(background, s)
		}
	}
	add(api.PartSubagents, subagents...)
	add(api.PartSilent, paused...)
	add(partModel, short...)
	// Last, as a dev server left running covers every moment and explains
	// none but the wait at the end.
	add(api.PartBackground, background...)
	add(api.PartEnding, ending...)
	add(api.PartOther, span{from: from, to: now})

	left := []span{{from: from, to: now}}
	var out []stretch
	for _, l := range layers {
		for _, s := range within(l.spans, left) {
			out = append(out, stretch{s, l.part})
		}
		left = minus(left, l.spans)
	}
	slices.SortStableFunc(out, func(a, b stretch) int { return a.from.Compare(b.from) })
	return out
}

// toolsSince is the tool calls that started at from or later.
func (t *turn) toolsSince(from time.Time) (out []span) {
	for _, s := range t.toolSpans {
		if !s.from.Before(from) {
			out = append(out, span{from: wall(s.from), to: wall(s.to), what: s.what})
		}
	}
	return out
}

// after says what came last in t before at, for the log.
func (t *turn) after(at time.Time) string {
	var last span
	for _, s := range t.toolSpans {
		if !s.to.After(at.Add(time.Second)) && s.to.After(last.to) {
			last = s
		}
	}
	if last.what == "" {
		return "with no tool call before it"
	}
	return "after " + last.what + " returned at " + last.to.Format(time.TimeOnly)
}

// union is spans in order, those that touch or overlap joined. What a joined
// one was is what the first of them was.
func union(spans []span) []span {
	spans = slices.DeleteFunc(slices.Clone(spans), func(s span) bool { return !s.to.After(s.from) })
	slices.SortFunc(spans, func(a, b span) int { return a.from.Compare(b.from) })
	var out []span
	for _, s := range spans {
		if n := len(out); n > 0 && !s.from.After(out[n-1].to) {
			if s.to.After(out[n-1].to) {
				out[n-1].to = s.to
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// minus is what of spans none of cut covers.
func minus(spans, cut []span) (out []span) {
	cut = union(cut)
	for _, s := range union(spans) {
		// Both are in order, but a cut may reach into the next span.
		i, _ := slices.BinarySearchFunc(cut, s.from, func(c span, at time.Time) int { return c.to.Compare(at) })
		for ; i < len(cut) && cut[i].from.Before(s.to); i++ {
			if cut[i].from.After(s.from) {
				out = append(out, span{from: s.from, to: cut[i].from, what: s.what})
			}
			s.from = cut[i].to
		}
		if s.to.After(s.from) {
			out = append(out, s)
		}
	}
	return out
}

// within is what of spans is inside windows, which are in order and apart.
func within(spans, windows []span) (out []span) {
	for _, s := range union(spans) {
		i, _ := slices.BinarySearchFunc(windows, s.from, func(w span, at time.Time) int { return w.to.Compare(at) })
		for ; i < len(windows) && windows[i].from.Before(s.to); i++ {
			w := span{from: s.from, to: s.to, what: s.what}
			if windows[i].from.After(w.from) {
				w.from = windows[i].from
			}
			if windows[i].to.Before(w.to) {
				w.to = windows[i].to
			}
			if w.to.After(w.from) {
				out = append(out, w)
			}
		}
	}
	return out
}

// clockPending times the turn's wait for the user: from the first permission
// request that waits to when none does. To be called whenever pending
// changed; what is what the newest asks about. Caller holds c.mu.
func (c *conversation) clockPending(what string) {
	t := c.turn
	if t == nil {
		return
	}
	switch waiting := len(c.pending) > 0; {
	case waiting && t.permFrom.IsZero():
		t.permFrom, t.permFor = wall(time.Now()), what
		c.measure(meter.Event{Kind: meter.WaitBegin, ID: "permission"})
	case !waiting && !t.permFrom.IsZero():
		s := span{from: t.permFrom, to: wall(time.Now()), what: t.permFor}
		t.permFrom, t.permFor = time.Time{}, ""
		t.perms = append(t.perms, s)
		c.measure(meter.Event{Kind: meter.WaitEnd, ID: "permission"})
		if long := s.to.Sub(s.from); long >= longWait {
			c.m.logf("chat %s: its turn waited %s for the user to answer a permission request (%s)", c.agent.Ref(), long.Round(time.Second), s.what)
		}
	}
}

// callAnswered has the call a permission request was about run from now, when
// the request was answered: what it waited is the permission's, not the
// call's, and claude-agent-acp doesn't say when a quick one starts. Caller
// holds c.mu.
func (c *conversation) callAnswered(callID string) {
	started := func(clocks map[string]*toolClock, tools map[string]*api.ChatItem) {
		k := clocks[callID]
		if k == nil || !k.ran.IsZero() {
			return
		}
		k.ran = time.Now()
		if it := tools[callID]; it != nil && it.Tool != nil {
			c.measureTool(meter.ToolBegin, it.Tool, time.Time{}, k.ran)
		}
	}
	if c.turn != nil {
		started(c.turn.clocks, c.tools)
	}
	if c.adapter != nil {
		for _, sa := range c.adapter.subagents {
			started(sa.clocks, sa.tools)
		}
	}
}

// Waits says that a's running turn waits for something the chat can't see,
// api.PartQuestion say, until the func it returns is called.
func (m *Manager) Waits(a state.Agent, part string) (over func()) {
	c := m.existing(a.Ref())
	if c == nil {
		return func() {}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.waitFor(part)
	id := fmt.Sprintf("%s-%p", part, w)
	if w != nil {
		c.measure(meter.Event{Kind: meter.WaitBegin, ID: id, Question: part == api.PartQuestion || part == api.PartCredential})
	}
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if w != nil && w.to.IsZero() {
			w.to = time.Now()
			c.measure(meter.Event{Kind: meter.WaitEnd, ID: id})
		}
	}
}

// waitFor opens a wait of the running turn's; nil with no turn. Caller holds
// c.mu.
func (c *conversation) waitFor(part string) *wait {
	if c.turn == nil {
		return nil
	}
	w := &wait{span{from: time.Now()}, part}
	c.turn.others = append(c.turn.others, w)
	return w
}

// waitsFor says whether the running turn has a wait open, and for which part.
// Caller holds c.mu.
func (t *turn) waitsFor() (string, bool) {
	for _, w := range t.others {
		if w.to.IsZero() {
			return w.part, true
		}
	}
	return "", false
}

// Paused tells the chat that a's machine was paused, or resumed: its turn
// stands still meanwhile, through no fault of its own.
func (m *Manager) Paused(a state.Agent, paused bool) {
	c := m.existing(a.Ref())
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turn == nil {
		return
	}
	var open *wait
	for _, w := range c.turn.others {
		if w.part == api.PartPaused && w.to.IsZero() {
			open = w
		}
	}
	switch {
	case paused && open == nil:
		c.waitFor(api.PartPaused)
		c.measure(meter.Event{Kind: meter.PauseBegin})
	case !paused && open != nil:
		open.to = time.Now()
		c.measure(meter.Event{Kind: meter.PauseEnd})
		c.progressed() // it has a fresh start: it wasn't silent, it was stopped
	}
}

// sleptAfter is how far apart two looks (Looked) must be for the machine not
// to have been running between them: the stall watch looks every minute.
const sleptAfter = 3 * time.Minute

// Looked is the daemon's stall watch, looking at the running turns at now. It
// returns how long nothing on this machine ran since it last did, 0 for not
// at all: it was suspended, stopped or starved. Every running turn is then
// told that it slept, and its silence starts again.
func (m *Manager) Looked(now time.Time) time.Duration {
	last := m.lookedAt.Swap(&now)
	if last == nil || !slept(*last, now) {
		return 0
	}
	m.mu.Lock()
	convs := make([]*conversation, 0, len(m.convs))
	for _, c := range m.convs {
		convs = append(convs, c)
	}
	m.mu.Unlock()
	for _, c := range convs {
		c.mu.Lock()
		if t := c.turn; t != nil {
			t.others = append(t.others, &wait{span{from: *last, to: now}, api.PartAsleep})
			t.progressAt = now
		}
		c.mu.Unlock()
	}
	return wall(now).Sub(wall(*last))
}

// slept reports whether the machine can't have been running all the time from
// last to now. By the wall clock: see wall.
func slept(last, now time.Time) bool { return wall(now).Sub(wall(last)) >= sleptAfter }

// timingParts is parts as the API gives them, the longest first.
func timingParts(parts map[string]time.Duration, atLeast time.Duration) []api.TimingPart {
	var out []api.TimingPart
	for part, long := range parts {
		if long >= atLeast {
			out = append(out, api.TimingPart{Part: part, MS: long.Milliseconds()})
		}
	}
	api.SortTimingParts(out)
	return out
}
