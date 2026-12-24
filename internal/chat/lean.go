package chat

import (
	"fmt"
	"slices"
	"unicode/utf8"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A lean page is what the phone app reads (?lean=1): the newest part of a
// chat, small, with what it doesn't show left out of each item and read on
// demand (Item). A page that holds whole turns (Page) can be megabytes for
// an agent's chat, which is mostly one turn: its task, then hours of tool
// calls, each with the end of its output and its diffs. Over a phone's
// tunnel that was a request that never finished, a chat that loaded
// forever. After t3code's thread snapshots (THREAD_HISTORY_PAGE_POLICY and
// WireProjection.ts in pingdotgg/t3code): a bounded window of the newest
// items, outputs omitted and fetched with getTurnItem.
const (
	// leanItems is the most items a lean page holds, whatever its messages:
	// a long turn's work is read a page at a time as you scroll up to it.
	leanItems = 120
	// leanText is how much of a thought, a tool's title or its command a
	// lean item keeps: a line on the phone.
	leanText = 240
)

// Lean is an item as a lean page or event carries it: the tool's output
// and its diffs' texts left out, a thought's text, a title and a command cut
// to a line, and Trimmed set when anything was, so the whole item is read
// with Item when it's opened. A message's own text is kept whole: it's what
// the chat is read for.
func Lean(it api.ChatItem) api.ChatItem {
	trimmed := false
	cut := func(s string) string {
		if len(s) <= leanText {
			return s
		}
		trimmed = true
		end := leanText
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		return s[:end] + "…"
	}
	if it.Kind == "thought" {
		it.Text = cut(it.Text)
	}
	if t := it.Tool; t != nil {
		lean := *t
		lean.Title, lean.Command = cut(t.Title), cut(t.Command)
		if lean.Output != "" {
			lean.Output, trimmed = "", true
		}
		if len(t.Diffs) > 0 {
			lean.Diffs = make([]api.ChatDiff, len(t.Diffs))
			for i, d := range t.Diffs {
				lean.Diffs[i] = api.ChatDiff{Path: d.Path, Created: d.Created, Truncated: d.Truncated}
				trimmed = trimmed || d.OldText != "" || d.NewText != ""
			}
		}
		it.Tool = &lean
	}
	it.Trimmed = it.Trimmed || trimmed
	return it
}

// LeanPage is Page for the phone: back from before far enough to hold
// limit messages, as Page, but no further than leanItems items and without
// going back to where the turn started, each item Lean.
func (m *Manager) LeanPage(a state.Agent, before string, limit int) (api.ChatThread, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatThread{}, err
	}
	defer c.mu.Unlock()
	c.flush(false)
	start, end := leanPageOf(c.items, before, limit)
	return c.leanPage(start, end), nil
}

// LeanReread is Reread for the phone: everything from the item called from,
// which the phone holds as its oldest, or else the latest lean page.
func (m *Manager) LeanReread(a state.Agent, from string, limit int) (api.ChatThread, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatThread{}, err
	}
	defer c.mu.Unlock()
	c.flush(false)
	start, end := leanPageOf(c.items, "", limit)
	if i := slices.IndexFunc(c.items, func(it *api.ChatItem) bool { return it.ID == from }); i >= 0 && i < start {
		start = i
	}
	return c.leanPage(start, end), nil
}

// Item is one item of an agent's conversation whole: what a lean page left
// out of it (Trimmed), read when it's opened.
func (m *Manager) Item(a state.Agent, id string) (api.ChatItem, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	c.flush(false)
	it := c.byID[id]
	if it == nil || it.Held {
		return api.ChatItem{}, fmt.Errorf("%s has no chat item %q: %w", a.Ref(), id, state.ErrNotFound)
	}
	return clone(*it), nil
}

func (c *conversation) leanPage(start, end int) api.ChatThread {
	items := make([]api.ChatItem, 0, end-start)
	for _, it := range c.items[start:end] {
		if !it.Held {
			items = append(items, Lean(clone(*it)))
		}
	}
	return api.ChatThread{Agent: c.agent.Ref(), Seq: c.seq, Session: c.view(), Items: items, Older: start > 0, Newer: start < end && end < len(c.items)}
}

// leanPageOf is where LeanPage's page lies in items: back from before until
// it holds limit messages or leanItems items, whichever comes first. A
// scheduled run that isn't in the chat takes no place in it.
func leanPageOf(items []*api.ChatItem, before string, limit int) (start, end int) {
	end = len(items)
	if before != "" {
		end = slices.IndexFunc(items, func(it *api.ChatItem) bool { return it.ID == before })
		if end < 0 {
			return 0, 0
		}
	}
	if limit <= 0 {
		limit = end
	}
	start = end
	for n, shown := 0, 0; start > 0 && n < limit && shown < leanItems; {
		start--
		if !items[start].Held {
			shown++
		}
		if isMessage(*items[start]) {
			n++
		}
	}
	return start, end
}
