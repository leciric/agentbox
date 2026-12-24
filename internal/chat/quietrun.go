package chat

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Scheduled runs that may end without a word (state.Schedule.QuietIfNothing):
// the lead does the task, and when nothing came of it that the user should
// see it says so with its schedules tool, action nothing_to_report
// (NothingToReport). Only that call makes a run quiet; what the lead wrote is
// never read for it.
//
// Such a run has a turn of its own (deliverQueued merges nothing into it),
// and that turn is held back from the start: its chip, its head and the
// lead's work are in the conversation, marked ChatItem.Held, and go to no
// client. As it ends the run is shown whole or stays held for good. Held
// rather than shown and taken away again: a chip that came and went every
// hour would move the chat under whoever reads it, and would already have
// marked it unread, been its last line and been read by the phone. The
// chat itself still says it is working, so the run can be stopped; where its
// session stands doesn't (Attention.Held), as every client tells the user of
// a session that stops working.
//
// It is shown at once, not at its end, when the lead writes to the user
// (SayToUser), needs a permission or an approval, starts an agent or puts a
// request in front of the user (ShowRun, from the daemon), stalls, or fails. A
// message the user sends meanwhile shows as ever, with what the lead writes
// once it has it; the run itself stays held until it ends.

// NothingToReportAction is the schedules tool's action that ends a run
// quietly.
const NothingToReportAction = "nothing_to_report"

// RunNotice is a scheduled run that may end without a word, on the notice
// that starts it (NoticeOptions.Run): its chip in the chat, should it show.
type RunNotice struct {
	Task string
	Run  api.ChatScheduledRun
}

// RunEnd is how such a run went.
type RunEnd struct {
	Run string // ChatScheduledRun.Run
	// Quiet says it had nothing to report, and shows nowhere in the chat.
	Quiet bool
	// Error is why it failed; "" for one that reported.
	Error string
	// ChatItem is its chip, "" when it isn't shown.
	ChatItem string
}

// heldRun is the scheduled run a turn does, when it may end without a word.
type heldRun struct {
	run  string
	chip *api.ChatItem
	// shown says the whole run was let into the chat; open, that the user
	// wrote during it, so what the lead writes from there on shows.
	shown, open bool
}

// deliverRun starts the turn of a run that may end quietly. The conversation
// is locked and nothing runs.
func (c *conversation) deliverRun(text string, run RunNotice) {
	before := c.lastTurn()
	hold := func(it *api.ChatItem) *api.ChatItem {
		it.Held, it.Hidden = true, true
		return it
	}
	chip := hold(c.add("notice", before))
	chip.Text, chip.ScheduledRun = run.Task, &run.Run
	hold(c.add("notice", before)).Text = text
	head := hold(c.add("user", ""))
	about := run.Run
	head.Turn, head.Text, head.ScheduledRun = head.ID, text, &about
	c.beginTurn(head, text, attached{})
}

// heldRunOf is the scheduled run head's turn does, or did; nil for any other
// turn. Caller holds c.mu.
func (c *conversation) heldRunOf(head *api.ChatItem) *heldRun {
	if head == nil || head.Kind != "user" || head.ScheduledRun == nil {
		return nil
	}
	r := &heldRun{run: head.ScheduledRun.Run}
	for i := len(c.items) - 1; i >= 0; i-- {
		switch it := c.items[i]; {
		case it.Kind == "aside" && it.Turn == head.ID && it.Delivery == api.ChatAsideSent:
			r.open = true
		case it.Kind == "notice" && it.ScheduledRun != nil && it.ScheduledRun.Run == r.run:
			r.chip, r.shown = it, !it.Held
			return r
		}
	}
	return nil
}

// holdBack decides, for an item just added to a held run's turn, whether it
// is held with it. What says so is the run, not whether the turn's head is
// still held: something else that joined the turn, an agent's request or a
// message of the user's, may have let that in, and the lead's work after it is
// the run's all the same. So is what a subagent it left in the background does
// once the turn is over. Caller holds c.mu.
func (c *conversation) holdBack(it *api.ChatItem) {
	head := c.byID[it.Turn]
	if head == nil || head.ScheduledRun == nil {
		return
	}
	live := c.turn != nil && c.turn.id == head.ID
	var r *heldRun
	if live {
		r = c.turn.run
	} else {
		r = c.heldRunOf(head)
	}
	if r != nil && !r.shown {
		switch {
		case isWorkKind(it.Kind):
			if !r.open {
				it.Held, it.Hidden = true, true
				return
			}
		case live && (it.Kind == "permission" || it.Kind == "error"):
			c.showRun()
			return
		}
	}
	if head.Held {
		// Something of this turn shows: its head goes with it, hidden as such
		// a turn's always is, so the app knows which turn it is in.
		c.unhold(head)
	}
}

// outOfChat reports whether head heads the turn of a run that isn't in the
// chat. Caller holds c.mu.
func (c *conversation) outOfChat(head *api.ChatItem) bool {
	r := c.heldRunOf(head)
	return head.Held || (r != nil && !r.shown)
}

// unhold lets an item into the chat. Caller holds c.mu.
func (c *conversation) unhold(it *api.ChatItem) {
	it.Held = false
	it.Hidden = it.Kind == "user" || (it.Work && isMessageUser(it.Tool) && it.Tool.Status != "failed")
	c.touch(it)
}

// showRun lets the running turn's run into the chat, whole, where it began.
// Caller holds c.mu.
func (c *conversation) showRun() {
	t := c.turn
	if t == nil || t.run == nil || t.run.shown {
		return
	}
	t.run.shown = true
	c.showHeld(t.id, t.run.chip)
}

// showHeld lets the run whose chip and turn those are into the chat. Caller
// holds c.mu.
func (c *conversation) showHeld(turn string, chip *api.ChatItem) {
	from := slices.Index(c.items, chip)
	if from < 0 {
		return
	}
	after := false // something already in the chat comes after
	for _, it := range slices.Backward(c.items[from:]) {
		switch {
		case !it.Held:
			// The head, let in on its own, shows nothing itself, but what
			// arrives after it would be put after it.
			after = true
		case it == chip || it.ID == turn || it.Turn == turn:
			c.unhold(it)
			c.missed = c.missed || after
		}
	}
}

// ShowRun lets the scheduled run a's chat is doing into the chat now, because
// of something it did that the user is to see: an agent it started, a request
// it made of them. It does nothing when no such run is going.
func (m *Manager) ShowRun(a state.Agent) {
	c := m.existing(a.Ref())
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.showRun()
	c.flush(true)
}

// NothingToReport is a lead saying the scheduled run it is doing has nothing
// for the user. It is refused when that can't be: the run is in the chat
// already, or this turn is no such run.
func (m *Manager) NothingToReport(a state.Agent) error {
	c, err := m.conversation(a)
	if err != nil {
		return err
	}
	defer c.mu.Unlock()
	if c.turn == nil || c.turn.run == nil || c.rolling {
		return errors.New("this turn isn't a scheduled run that may end without a report: write your reply as usual")
	}
	if c.turn.run.shown {
		return errors.New("this run is in the user's chat already (it wrote to them, asked something, started an agent or stalled): end it with a short report")
	}
	head := c.byID[c.turn.id]
	head.ScheduledRun.Nothing = true
	c.touch(head)
	c.flush(true)
	return nil
}

// noReport is what the chat says of a run that ended without a report and
// without saying there was nothing to report.
const noReport = "The scheduled task ended without a report, and without saying there was nothing to report."

// endRun settles the scheduled run t did: held for good when the lead said
// there was nothing to report and nothing speaks against it, and otherwise
// shown. result is the turn's, and err why it failed. Caller holds c.mu, with
// t still the running turn.
func (c *conversation) endRun(t *turn, result *api.ChatTurnResult, err error) {
	r := t.run
	if r == nil {
		return
	}
	end := RunEnd{Run: r.run}
	nothing := c.byID[t.id].ScheduledRun.Nothing
	switch {
	case result.State == "cancelled":
		end.Error = "it was stopped before it finished"
		if err != nil {
			end.Error += ": " + firstLine(errText(err))
		}
	case result.State != "completed":
		end.Error = firstLine(c.turnErrorText(err))
	case stopNotes[result.StopReason] != "":
		end.Error = stopNotes[result.StopReason]
	case nothing && !r.shown && (!r.open || c.answeredUser(t.id)):
		end.Quiet = true
	case !nothing && !r.shown && strings.TrimSpace(c.lastSaid(t.id)) == "":
		c.showRun()
		c.add("notice", t.id).Text = noReport
		end.Error = noReport
	}
	if !end.Quiet {
		c.showRun()
		end.ChatItem = r.chip.ID
		c.runsShown++
	}
	c.runEnded(end)
}

// answeredUser says whether the held turn shows anything the lead wrote: to
// a message the user sent during it, since nothing else would. Caller holds
// c.mu.
func (c *conversation) answeredUser(turn string) bool {
	return slices.ContainsFunc(c.items, func(it *api.ChatItem) bool {
		return it.Turn == turn && it.Kind == "assistant" && !it.Held && !it.Work && it.Parent == "" && strings.TrimSpace(it.Text) != ""
	})
}

func (c *conversation) runEnded(end RunEnd) {
	if c.m.RunEnded == nil {
		return
	}
	agent := c.agent
	c.m.background.Go(func() { c.m.RunEnded(agent, end) })
}

// settleRun ends the run of a turn an earlier daemon left running, showing
// it. Caller holds c.mu.
func (c *conversation) settleRun(turn string) {
	r := c.heldRunOf(c.byID[turn])
	if r == nil {
		return
	}
	if !r.shown {
		c.showHeld(turn, r.chip)
	}
	c.runEnded(RunEnd{Run: r.run, Error: "AgentBox stopped while it ran", ChatItem: r.chip.ID})
}

// loseRuns gives up on the scheduled runs waiting for their turn, and with
// running on the one that has it, in a conversation that is going. Caller
// holds c.mu.
func (c *conversation) loseRuns(why string, running bool) {
	c.queued = slices.DeleteFunc(c.queued, func(n queuedNotice) bool {
		if n.opts.Run == nil {
			return false
		}
		c.runEnded(RunEnd{Run: n.opts.Run.Run.Run, Error: why})
		return true
	})
	if t := c.turn; running && t != nil && t.run != nil {
		c.runEnded(RunEnd{Run: t.run.run, Error: why})
		t.run = nil
	}
}

// ScheduledRun is where the scheduled run named run stands in a's chat, for a daemon
// that starts and finds it unfinished: known says the chat has it, and going
// that it is still being done, or waits its turn.
func (m *Manager) ScheduledRun(a state.Agent, run string) (end RunEnd, known, going bool, err error) {
	c, err := m.conversation(a)
	if err != nil {
		return RunEnd{}, false, false, err
	}
	defer c.mu.Unlock()
	for _, n := range c.queued {
		if n.opts.Run != nil && n.opts.Run.Run.Run == run {
			return RunEnd{}, true, true, nil
		}
	}
	for _, it := range slices.Backward(c.items) {
		if it.Kind != "user" || it.ScheduledRun == nil || it.ScheduledRun.Run != run {
			continue
		}
		r := c.heldRunOf(it)
		if r == nil || it.Result == nil {
			return RunEnd{}, true, r != nil, nil
		}
		end := RunEnd{Run: run, Quiet: !r.shown}
		if r.shown {
			end.ChatItem = r.chip.ID
			if it.Result.State != "completed" {
				end.Error = "its turn didn't finish"
			}
		}
		return end, true, false, nil
	}
	return RunEnd{}, false, false, nil
}

// ShowLostRun shows a scheduled run that never began, with why.
func (m *Manager) ShowLostRun(a state.Agent, run RunNotice, why string) (api.ChatItem, error) {
	item, err := m.ShowScheduledRun(a, run.Task, run.Run)
	if err != nil {
		return item, err
	}
	c, err := m.conversation(a)
	if err != nil {
		return item, err
	}
	defer c.mu.Unlock()
	c.add("error", c.lastTurn()).Text = why
	c.flush(true)
	return item, nil
}

// allowNothingToReport is the option that lets a held run say it has nothing
// to report, for a tool that asks before it uses one: asking the user would
// be the run showing after all. Once only, as the same tool makes and deletes
// schedules. The conversation is locked, and req's tool call is in it.
func (c *conversation) allowNothingToReport(req acp.RequestPermissionRequest) (string, bool) {
	t, it := c.turn, c.tools[req.ToolCall.ToolCallID]
	if t == nil || t.run == nil || it == nil || !isAgentBoxCall(it.Tool, schedulesCall) {
		return "", false
	}
	var in struct{ Action string }
	if json.Unmarshal(req.ToolCall.RawInput, &in) != nil || in.Action != NothingToReportAction {
		return "", false
	}
	for _, o := range req.Options {
		if o.Kind == "allow_once" {
			return o.OptionID, true
		}
	}
	return "", false
}
