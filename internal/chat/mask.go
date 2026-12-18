package chat

import (
	"encoding/json"

	"agentbox/internal/api"
	"agentbox/internal/redact"
)

// Masking the secrets agents were given.
//
// An agent's AI tool sees its secrets' values — they're in its environment —
// and they turn up in what it says and runs: a command it types, env's
// output, a config file it reads back. The daemon knows every value it handed
// out (secrets.Store.LearnAll, redact.Learn), so the conversation replaces
// each with ‹secret:NAME› before anything leaves it: the items it keeps in
// memory, publishes and stores, and the session it publishes. The store
// masks what it writes too (state.SaveChatItems), which is what catches a
// conversation written before this, or by something other than this file.
//
// Streamed text is where a value arrives cut in two: "sk_live_4e" in one
// chunk, "Xf9…" in the next. Each open message has a redact.Stream, which
// holds back the end of what came that could still become a value, until
// the next chunk says whether it does, and gives it up when the message
// closes. The app sees that text a chunk later, never the value.

// streamed is the part of a streamed piece of item id's text that is safe to
// show now, masked.
func (c *conversation) streamed(id, text string) string {
	if c.streams == nil {
		c.streams = map[string]*redact.Stream{}
	}
	st := c.streams[id]
	if st == nil {
		st = &redact.Stream{}
		c.streams[id] = st
	}
	return st.Push(text)
}

// releaseHeld adds to a closing item the text its stream held back. The
// caller publishes the item whole.
func (c *conversation) releaseHeld(it *api.ChatItem) {
	st := c.streams[it.ID]
	if st == nil {
		return
	}
	delete(c.streams, it.ID)
	it.Text += st.Flush()
}

// maskItems masks, in place, the items about to be published or stored, so
// what the conversation keeps in memory — and hands to a handoff, a fork or
// a finish summary — holds no value either.
func (c *conversation) maskItems() {
	if redact.KnownCount() == 0 {
		return
	}
	for _, it := range c.items {
		if c.dirty[it.ID] || c.unsaved[it.ID] {
			maskItem(it)
		}
	}
}

// maskItem masks every string of an item, whatever field it's in: text, a
// tool's arguments and output, a plan, a permission's title.
func maskItem(it *api.ChatItem) {
	data, err := json.Marshal(it)
	if err != nil {
		return
	}
	masked, changed := redact.MaskJSON(data)
	if !changed {
		return
	}
	var clean api.ChatItem
	if err := json.Unmarshal(masked, &clean); err != nil {
		return
	}
	*it = clean
}

// maskEvent masks what an event carries whole: an item, or the session (its
// title, a command's description). Appended text was masked as it streamed.
func maskEvent(ev *api.ChatEvent) {
	if redact.KnownCount() == 0 {
		return
	}
	if ev.Item != nil {
		item := *ev.Item
		maskItem(&item)
		ev.Item = &item
	}
	if ev.Session != nil {
		data, err := json.Marshal(ev.Session)
		if err != nil {
			return
		}
		if masked, changed := redact.MaskJSON(data); changed {
			var session api.ChatSession
			if json.Unmarshal(masked, &session) == nil {
				ev.Session = &session
			}
		}
	}
}
