package chat

import (
	"fmt"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A silent turn: one whose AI tool says nothing with nothing running that
// could explain it. The model was asked, by the prompt or a tool's result,
// and no answer comes: its request hangs, or the tool sends it again and
// again. The daemon's stall watch (daemon/stallwatch.go) decides when; here
// the turn says what it waits for (Progress.Doing), is marked quiet
// (SetQuiet), and is stopped and gone on with (CarryOnSilent).
//
// Going on is safe only because nothing runs, and that is known: no tool call, no subagent, no
// command in the background, nobody asked. A turn that has any of those is
// never stopped, however long it is silent, since stopping one can kill work
// that is live, and asking again can run a command twice. What did run has
// returned, its result is in the session, and the model is told so.

// carryOn is how to go on with a turn AgentBox stopped for going silent: what
// the next turn says to the model, with what was attached, and what the chat
// shows; count is how many turns in a row it makes.
type carryOn struct {
	prompt, notice string
	sent           attached
	count          int
}

// silentCarries is how many times in a row a turn that never got an answer is
// carried on. A third would hang like the two before it: that is for the
// project's chat, or the user, to see to.
const silentCarries = 2

// CarryOnSilent stops a's running turn, silent for at least quiet, and starts
// one that goes on with it, once it is certain nothing is running. Otherwise
// it leaves it alone and says why.
func (m *Manager) CarryOnSilent(a state.Agent, turn string, quiet time.Duration) (done bool, why string) {
	c := m.existing(a.Ref())
	if c == nil {
		return false, "its chat isn't loaded"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ad := c.turn, c.adapter
	if t == nil || t.id != turn {
		return false, "that turn is over"
	}
	silent := c.m.now().Sub(t.progressAt)
	waits, waiting := t.waitsFor()
	switch {
	case silent < quiet:
		return false, "it got on meanwhile"
	case ad == nil || !ad.ready:
		return false, "its AI tool is still starting"
	case t.cancelled:
		return false, "it is being stopped"
	case t.woken:
		return false, "its session started it by itself" // watchWoken ends it
	case t.adopted:
		// What it did and left running before is the earlier daemon's to
		// know: a subagent or a command it started then shows nowhere here,
		// nor whether the model ever answered.
		return false, "it began before AgentBox restarted, and what it left running isn't known"
	case len(c.pending) > 0:
		return false, "it waits for the user to answer a permission request"
	case waiting:
		return false, "it waits for something else (" + waits + ")"
	case c.callRunning() != nil:
		return false, "a tool call is running (" + toolWhat(c.callRunning().Tool) + ")"
	case subagentsRunning(ad):
		return false, "a subagent is running"
	case len(ad.background()) > 0:
		return false, "a command it left in the background is running, which stopping its turn could end"
	case t.carries >= silentCarries && t.modelCalls == 0:
		return false, fmt.Sprintf("it was asked again %d times already, with no answer", t.carries)
	}
	long := shortMinutes(silent)
	next := &carryOn{count: 1}
	if t.modelCalls == 0 {
		next.count = t.carries + 1
	}
	next.notice = fmt.Sprintf("%s said nothing for %s, with nothing running. AgentBox stopped the turn and told it to carry on.", ToolNames[c.agent.AI], long)
	next.prompt = fmt.Sprintf("Your turn went silent for %s with no command running, so AgentBox stopped it. "+
		"Every command you ran before that has returned, and its result is above: don't run one again unless you need a new result. Carry on where you left off.", long)
	if t.modelCalls == 0 && t.carries == 0 && strings.TrimSpace(t.text) != "" {
		// It never answered at all, so nothing was done with the message,
		// and a session may not have kept it.
		next.prompt = fmt.Sprintf("[AgentBox: you never answered this message, sent %s ago, so it is sent again.]\n\n%s", long, t.text)
		next.sent = t.sent
	}
	c.m.logf("chat %s: silent for %s with nothing running (%s); stopping its turn and carrying it on", c.agent.Ref(), long, c.doing())
	t.carryOn = next
	c.cancelTurn()
	return true, ""
}

// shortMinutes is a wait as a sentence says it.
func shortMinutes(d time.Duration) string {
	if m := int(d.Minutes()); m != 1 {
		return fmt.Sprintf("%d minutes", m)
	}
	return "a minute"
}

// carryOnStuck starts the turn that goes on with t, which was stopped for
// going silent. Messages that waited on t are given to it instead. The
// conversation is locked and no turn runs.
func (c *conversation) carryOnStuck(t *turn) {
	if c.gone || c.turn != nil || c.rolling || c.compaction != nil || c.m.closing.Load() {
		return
	}
	c.add("notice", t.id).Text = t.carryOn.notice
	user := c.add("user", "")
	user.Turn, user.Text, user.Hidden = user.ID, t.carryOn.prompt, true
	c.beginTurn(user, t.carryOn.prompt, t.carryOn.sent)
	if next := c.turn; next != nil {
		next.carries = t.carryOn.count
		for _, o := range c.outbox {
			if o.turn == t {
				o.turn = next
			}
		}
	}
}

// callRunning is a tool call of the main loop's that the turn waits on, or
// nil: one that went on in the background isn't. The conversation is locked.
func (c *conversation) callRunning() *api.ChatItem {
	for id, it := range c.tools {
		if it.Tool != nil && toolOpen(it.Tool) && (c.turn == nil || !c.turn.left[id]) {
			return it
		}
	}
	return nil
}

// Doing says what an agent's running turn waits for, as far as the chat
// knows, and the last its AI tool wrote on stderr: for the log. Both are ""
// with no turn running.
func (m *Manager) Doing(ref string) (doing, stderr string) {
	c := m.existing(ref)
	if c == nil {
		return "", ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turn == nil {
		return "", ""
	}
	if ad := c.adapter; ad != nil && ad.proc != nil && ad.proc.Stderr != nil {
		stderr = failureLine(ad.proc.Stderr())
	}
	return c.doing(), stderr
}

// doing says what the running turn is waiting for, as far as the chat knows:
// for the log, so it names tools and never what they were given. The
// conversation is locked and a turn runs.
func (c *conversation) doing() string {
	t, ad := c.turn, c.adapter
	var out string
	switch waits, waiting := t.waitsFor(); {
	case ad == nil || !ad.ready:
		out = "its AI tool is starting"
		if d := c.session.Detail; d != "" {
			out += ": " + d
		}
	case len(c.pending) > 0:
		out = "it waits for the user to answer a permission request (" + t.permFor + ")"
	case waiting:
		out = "it waits for: " + waits
	case c.callRunning() != nil:
		out = "running " + toolWhat(c.callRunning().Tool)
	case !t.askedAt.IsZero():
		out = "the model was asked at " + t.askedAt.Format(time.TimeOnly) + " and hasn't answered, " + t.after(c.m.now())
	case !t.genFrom.IsZero():
		out = "the model stopped after writing at " + t.genFrom.Format(time.TimeOnly) + ", and the turn didn't end"
	default:
		out = "no tool call running, and the model not asked"
	}
	if ad == nil {
		return out
	}
	if subagentsRunning(ad) {
		out += "; a subagent runs"
	}
	if n := len(ad.background()); n > 0 {
		out += fmt.Sprintf("; %d left in the background", n)
	}
	return out
}

// SetQuiet marks turn as silent since then, for the chat to say, or clears
// the mark with a nil since. It reports whether that changed anything.
func (m *Manager) SetQuiet(a state.Agent, turn string, since *time.Time) bool {
	c := m.existing(a.Ref())
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turn == nil || c.turn.id != turn || (since == nil) == (c.session.QuietSince == nil) {
		return false
	}
	c.session.QuietSince = since
	c.markSession()
	c.flush(false)
	return true
}

// startStep is something an adapter did as it started, for the log of a slow
// start.
type startStep struct {
	what string
	at   time.Time
}

// slowStart is how long a start may take before the log says what it went on.
const slowStart = 10 * time.Second

// step notes that ad's start got to what. The conversation is locked.
func (ad *adapter) step(what string) {
	ad.steps = append(ad.steps, startStep{what, time.Now()})
}

// startTook says what a start that ended at now went on, "" for a quick one.
// The conversation is locked.
func (ad *adapter) startTook(now time.Time) string {
	if len(ad.steps) == 0 || now.Sub(ad.steps[0].at) < slowStart {
		return ""
	}
	var parts []string
	for i, s := range ad.steps {
		to := now
		if i+1 < len(ad.steps) {
			to = ad.steps[i+1].at
		}
		if long := to.Sub(s.at); long >= time.Second {
			parts = append(parts, s.what+" "+long.Round(time.Second).String())
		}
	}
	return now.Sub(ad.steps[0].at).Round(time.Second).String() + ": " + strings.Join(parts, ", ")
}
