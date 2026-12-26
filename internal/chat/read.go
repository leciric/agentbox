package chat

import (
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// How far the user has read a chat (state.ChatRead): what counts as unread
// after it. The app counts the same way over the items it holds
// (desktop/src/renderer/lib/chatRead.ts); testdata/unread.json is the cases
// both are tested on.

// readable says whether an item is something a person reads as a new message:
// a reply, a question, a notice, or a message somebody else wrote. Not your
// own, nor tool calls, thinking, and the marks a session's changes leave.
func readable(it api.ChatItem) bool {
	if it.Parent != "" || it.Work || it.Held || (it.Hidden && len(it.Finished) == 0 && it.Group == "") {
		return false
	}
	switch it.Kind {
	case "assistant":
		return it.Streaming || strings.TrimSpace(it.Text) != ""
	case "user", "aside":
		return !it.Woken && (it.Author != nil && it.Author.ID != "" || it.Steer != nil)
	case "status":
		return true
	case "error":
		return true
	case "notice":
		return it.CacheExpired == nil && (it.To == "" || it.Author != nil && it.Author.ID != "")
	}
	return false
}

// unreadAfter is what of items is unread when read up to position: the first
// one and how many. marked counts whatever it is. Of a group's notices the
// timeline shows only the last.
func unreadAfter(items []*api.ChatItem, position int64, marked string) (first string, n int) {
	groups := map[string]bool{}
	for i := len(items) - 1; i > int(position) && i >= 0; i-- {
		it := items[i]
		if it.ID != marked {
			if !readable(*it) || it.Group != "" && groups[it.Group] {
				continue
			}
		}
		if it.Group != "" {
			groups[it.Group] = true
		}
		first = it.ID
		n++
	}
	return first, n
}

// Unread fills in what of a's conversation is unread, read up to r.Position.
func (m *Manager) Unread(a state.Agent, r *api.ChatRead) error {
	c, err := m.conversation(a)
	if err != nil {
		return err
	}
	defer c.mu.Unlock()
	for i := len(c.items) - 1; i >= 0; i-- {
		if !c.items[i].Held {
			r.End = c.items[i].ID
			break
		}
	}
	if r.Known {
		r.First, r.Unread = unreadAfter(c.items, r.Position, r.Marked)
	}
	return nil
}

// ItemPosition is where the item id is in a's conversation, and the item a
// client holds before it, with where that is: "" and -1 for none. ok is false
// for an item the conversation doesn't have.
func (m *Manager) ItemPosition(a state.Agent, id string) (at int64, before string, beforeAt int64, ok bool, err error) {
	c, err := m.conversation(a)
	if err != nil {
		return 0, "", -1, false, err
	}
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.items, func(it *api.ChatItem) bool { return it.ID == id && !it.Held })
	if i < 0 {
		return 0, "", -1, false, nil
	}
	for k := i - 1; k >= 0; k-- {
		if !c.items[k].Held {
			return int64(i), c.items[k].ID, int64(k), true, nil
		}
	}
	return int64(i), "", -1, true, nil
}
