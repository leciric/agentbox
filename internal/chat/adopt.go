package chat

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/meter"
	"agentbox/internal/state"
)

// Pool agents keep working while AgentBox is closed. A pool agent's adapter
// runs detached in its runner (Process.Detach): Close lets it go on, its turn
// left open in the store rather than failed, and the next daemon reattaches
// to it (Adopt), from where in its output the last one had read. What it said
// meanwhile — the rest of the turn, its tool calls, a question, the answer to
// the prompt that ends the turn — then comes through the connection as it
// would have live, and is taken as live: the turn finishes, Finished hears
// of it, a question waits for its answer.
//
// The earlier daemon's requests are answered on this one's connection, to ids
// it never sent: the reattached connection numbers its own from FirstID up,
// and hands answers to the ones below to orphanAnswer. A question the adapter
// asked before the earlier daemon went, which it read but nobody answered, is
// asked again by the runner (runnerapi.Attach.Pending): it lands on the
// question already on screen (openQuestion).

// errReattaching is a message sent while the daemon reattaches to the chat.
var errReattaching = errors.New("the chat is reconnecting to its agent's runner: try again in a moment")

// ExpectAdoption says the daemon is about to reattach to ref's adapter
// (Adopt), or give up (GiveUpAdoption): until then, what an earlier daemon
// left open in its conversation stays open, rather than being settled as a
// restart's casualty.
func (m *Manager) ExpectAdoption(ref string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.adopting == nil {
		m.adopting = map[string]bool{}
	}
	m.adopting[ref] = true
}

func (m *Manager) expectsAdoption(ref string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.adopting[ref]
}

func (m *Manager) adopted(ref string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.adopting, ref)
}

// GiveUpAdoption is a reattach that couldn't be: the adapter, or its runner,
// is gone. The conversation is settled as after any restart.
func (m *Manager) GiveUpAdoption(a state.Agent) {
	m.adopted(a.Ref())
	c, err := m.conversation(a)
	if err != nil {
		return
	}
	defer c.mu.Unlock()
	if c.awaitingAdopt {
		c.awaitingAdopt = false
		c.settle()
		c.flush(true)
	}
}

// Adopt takes on proc, the adapter of a's chat that an earlier daemon
// started and this one reattached to (Process.Adopted). The turn it left
// running carries on, and is ended by the adapter's answer to it; the
// conversation is otherwise settled as after any restart. It reports
// whether a turn was carried on.
func (m *Manager) Adopt(a state.Agent, proc *Process) (bool, error) {
	c, err := m.conversation(a)
	m.adopted(a.Ref())
	if err != nil {
		return false, err
	}
	defer c.mu.Unlock()
	c.awaitingAdopt = false
	if c.adapter != nil || c.gone {
		// Something started its own meanwhile: one adapter to a session.
		go proc.Stop()
		return false, errors.New("its chat started again meanwhile")
	}
	var open *api.ChatItem
	for i := len(c.items) - 1; i >= 0; i-- {
		if it := c.items[i]; it.Kind == "user" {
			if it.Result == nil {
				open = it
			}
			break
		}
	}
	keep := ""
	if open != nil {
		keep = open.ID
	}
	c.settleExcept(keep)
	ad := &adapter{started: make(chan struct{}), tried: map[string]string{}, given: proc}
	c.adapter = ad
	c.asleep = false
	c.session.Error = ""
	c.session.Detail = "Reconnecting to " + ToolNames[c.agent.AI]
	if open != nil {
		t := &turn{id: open.ID, text: open.Text, adopted: true, startedAt: open.CreatedAt, progressAt: time.Now(), on: ad}
		// What it did before was timed by the daemon that prompted it, up to
		// when that one closed; from there to now nobody watched.
		t.promptAt = time.Now()
		if at, err := c.m.Store.TimedUntil(context.Background(), a.Project, a.Name, open.ID); err != nil {
			c.m.logf("chat %s: how far its turn was timed: %v", a.Ref(), err)
		} else {
			t.resumedAt = at
		}
		t.run = c.heldRunOf(open)
		c.turn = t
		c.measure(meter.Event{Kind: meter.TurnBegin, ID: t.id})
		c.tools, c.plan, c.open, c.openMessage = map[string]*api.ChatItem{}, nil, nil, ""
		for _, it := range c.items {
			if it.Turn == open.ID && it.Tool != nil && it.Parent == "" && it.Tool.CallID != "" {
				c.tools[it.Tool.CallID] = it
				c.carryCall(t, it.Tool)
			}
		}
		started := open.CreatedAt
		c.session.TurnStartedAt = &started
	}
	c.session.State = c.stateNow()
	c.markSession()
	c.flush(true)
	c.m.background.Go(func() { c.run(ad) })
	return open != nil, nil
}

// adopted finishes connecting to an adapter an earlier daemon set up: its
// session is the conversation's, and what it can do is what this tool's
// adapter said it could last time.
func (c *conversation) adopted(ad *adapter) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.adapter != ad {
		return errStopped
	}
	if c.stored.SessionID == "" {
		return errors.New("its session isn't known")
	}
	ad.sessionID = c.stored.SessionID
	ad.images = !c.session.NoImages
	ad.resumable = !c.session.NoResume
	if c.agent.AI == "claude" {
		// Its running cost, which its next usage_update carries on from.
		ad.spend = spend{cost: c.stored.SessionCost, booked: c.stored.SessionCost}
	}
	// What it runs on was chosen before: nothing to send it.
	for _, o := range c.session.Options {
		if _, value, ok := c.wanted(o.ID); ok {
			ad.tried[o.ID] = value
		}
	}
	c.session.Detail = ""
	c.add("notice", c.lastTurn()).Text = "AgentBox reconnected to " + ToolNames[c.agent.AI] + ", which kept working in its runner while AgentBox was away."
	return nil
}

// orphanAnswer is the adapter's answer to a request an earlier daemon sent:
// the prompt of the turn it left running ends that turn.
func (c *conversation) orphanAnswer(ad *adapter, result json.RawMessage, rpcErr *acp.Error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.turn
	if c.adapter != ad || t == nil || !t.adopted {
		return
	}
	if rpcErr != nil {
		c.finishTurn(t, nil, rpcErr)
		return
	}
	var res acp.PromptResponse
	if json.Unmarshal(result, &res) != nil || res.StopReason == "" {
		return // the answer to something else: a setting, say
	}
	c.book(ad, state.TokensTurn, t.id, &res, generationMS(t), t.generated.Milliseconds())
	c.finishTurn(t, &res, nil)
}

// openQuestion is the question on screen about callID that nobody has
// answered, and that no request waits on: one the adapter asks again.
func (c *conversation) openQuestion(callID string) *api.ChatItem {
	if callID == "" || c.turn == nil {
		return nil
	}
	for i := len(c.items) - 1; i >= 0; i-- {
		it := c.items[i]
		if it.Turn != c.turn.id {
			continue
		}
		if p := it.Permission; p != nil && p.Outcome == "" && p.CallID == callID && c.pending[it.ID] == nil {
			return it
		}
	}
	return nil
}

// detach lets the conversation's adapter go on without this daemon, if it
// can (Process.Detach), and waits for what it had handed over to be read.
// It reports whether it did.
func (c *conversation) detach() bool {
	c.mu.Lock()
	ad := c.adapter
	if ad == nil || ad.proc == nil || ad.proc.Detach == nil || !ad.ready {
		c.mu.Unlock()
		return false
	}
	ad.detaching = true
	c.mu.Unlock()
	ad.proc.Detach()
	select {
	case <-ad.conn.Done():
	case <-time.After(3 * time.Second):
	}
	return true
}

// settleExcept is settle for a conversation whose adapter was reattached to:
// the turn keep (none for "") and what is in it carry on, open; the rest is
// settled as after a restart. The conversation is locked.
func (c *conversation) settleExcept(keep string) {
	if keep == "" {
		c.settle()
		return
	}
	var held []*api.ChatItem
	for _, it := range c.items {
		if it.Turn != keep {
			continue
		}
		switch {
		case it.Kind == "user" && it.Result == nil,
			it.Tool != nil && (it.Tool.Status == "pending" || it.Tool.Status == "in_progress"),
			it.Permission != nil && it.Permission.Outcome == "":
			held = append(held, it)
		}
	}
	// Hidden from settle, then put back as they were.
	type was struct {
		result *api.ChatTurnResult
		status string
	}
	saved := make([]was, len(held))
	for i, it := range held {
		switch {
		case it.Kind == "user":
			saved[i].result = it.Result
			it.Result = &api.ChatTurnResult{}
		case it.Tool != nil:
			saved[i].status = it.Tool.Status
			it.Tool.Status = "completed"
		case it.Permission != nil:
			it.Permission.Outcome = "held"
		}
	}
	c.settle()
	for i, it := range held {
		switch {
		case it.Kind == "user":
			it.Result = saved[i].result
		case it.Tool != nil:
			it.Tool.Status = saved[i].status
		case it.Permission != nil:
			it.Permission.Outcome = ""
		}
	}
}
