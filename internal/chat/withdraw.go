package chat

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// ErrAlreadySent is the answer to changing a message the AI tool already has,
// or is being handed right now: what the model may have read can't be unsaid.
var ErrAlreadySent = errors.New("the message has already been sent to the AI tool, so it can't be changed")

// EditWaiting replaces the text of a message that is still waiting for the AI
// tool: sent mid-turn and not yet handed over, held through a compaction, or
// waiting for its machine. Its pictures and files stay as they were sent.
//
// It can't race delivery. Everything that hands the outbox over does it under
// the conversation's lock — sendOutbox at once, drainOutbox marking what it
// steers as sending before it lets go — so a message found here, waiting and
// not sending, is one the tool hasn't seen, and it goes with its new text.
func (m *Manager) EditWaiting(a state.Agent, item, text string) (api.ChatItem, error) {
	text = strings.TrimSpace(text)
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	it, o, err := c.waiting(item)
	if err != nil {
		return api.ChatItem{}, err
	}
	if it.Steer != nil {
		return api.ChatItem{}, errors.New("a message from a pull request comment is somebody else's words: it can be withdrawn, not edited")
	}
	if o.command {
		// Whether it is a command was decided when it was sent, and it decides
		// how it is delivered: edit it and the tool would get something else.
		return api.ChatItem{}, errors.New("a command can be withdrawn, not edited")
	}
	if text == "" && len(o.sent.images) == 0 && len(o.sent.files) == 0 {
		return api.ChatItem{}, errors.New("the message is empty: withdraw it instead")
	}
	it.Text, o.text = text, text
	c.touch(it)
	c.flush(true)
	return clone(*it), nil
}

// WithdrawWaiting takes back a message that is still waiting for the AI tool
// (see EditWaiting for which, and why it can't race delivery). It stays in the
// conversation as withdrawn, so the chat doesn't rearrange itself under the
// sender, but its text and attachments go: nothing that later reads the
// conversation — a handoff to a fresh session, a search — finds what was
// taken back.
func (m *Manager) WithdrawWaiting(a state.Agent, item string) (api.ChatItem, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	it, o, err := c.waiting(item)
	if err != nil {
		return api.ChatItem{}, err
	}
	c.outbox = slices.DeleteFunc(c.outbox, func(x *outgoing) bool { return x == o })
	if it.Delivery == api.ChatAsideHeld && c.compaction != nil && c.compaction.Compaction != nil && c.compaction.Compaction.Waiting > 0 {
		c.compaction.Compaction.Waiting--
		c.touch(c.compaction)
	}
	it.Text, it.Images, it.Files, it.Delivery = "", nil, nil, api.ChatAsideWithdrawn
	if it.Steer != nil {
		steer := *it.Steer // shared with the clones already given out
		steer.Text = ""
		it.Steer = &steer
	}
	c.touch(it)
	c.flush(true)
	return clone(*it), nil
}

// waiting finds a message in the outbox that may still be changed. The
// conversation is locked.
func (c *conversation) waiting(item string) (*api.ChatItem, *outgoing, error) {
	it := c.byID[item]
	if it == nil {
		return nil, nil, fmt.Errorf("no message %s in this chat: %w", item, state.ErrNotFound)
	}
	if it.Kind != "user" && it.Kind != "aside" {
		return nil, nil, fmt.Errorf("%s isn't a message you sent", item)
	}
	if it.Delivery == api.ChatAsideWithdrawn {
		return nil, nil, errors.New("the message was withdrawn")
	}
	for _, o := range c.outbox {
		if o.item == item {
			if o.sending {
				return nil, nil, ErrAlreadySent
			}
			return it, o, nil
		}
	}
	return nil, nil, ErrAlreadySent
}
