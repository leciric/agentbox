package chat

import (
	"errors"
	"regexp"

	"agentbox/internal/api"
)

// A message is sent once. A phone whose connection dropped before the answer
// came can't tell whether its message arrived, so it names each message
// itself (api.ChatMessageRequest.ID) and sends it again with the same name:
// the name is the item's ID, stored with the conversation, so one that did
// arrive is found there, after a restart of AgentBox too.

var messageID = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

// sentBefore is the message with that ID, when the chat has it already. No ID
// is a sender that sends once. The conversation is locked.
func (c *conversation) sentBefore(id string) (api.ChatItem, bool, error) {
	if id == "" {
		return api.ChatItem{}, false, nil
	}
	if !messageID.MatchString(id) {
		return api.ChatItem{}, false, errors.New("a message's id is 16 to 64 lower-case hex digits")
	}
	c.ensureLoaded()
	if it := c.byID[id]; it != nil {
		return clone(*it), true, nil
	}
	return api.ChatItem{}, false, nil
}

// nameNext gives the next item added (add) that ID, and returns what takes it
// back, for a send that ends up adding none. The conversation is locked.
func (c *conversation) nameNext(id string) func() {
	c.nextID = id
	return func() { c.nextID = "" }
}
