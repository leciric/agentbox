package chat

import (
	"context"
	"fmt"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Carrying an idle chat on from a summary once its prompt cache has expired.
//
// Claude Code caches the conversation's prompt for five minutes or an hour
// (the daemon's cacheTTL says which), and each turn renews it. Left idle past
// that, the next message re-sends the whole context uncached: the token
// ledger showed cache writes of 105k–135k tokens after long gaps, for a
// message that may be one line. Compacting then is no better if it asks the
// model to summarise, because that prompt reads everything cold too
// (cachecard.go in the daemon).
//
// So when the cache expires on a chat that is still idle, the chat does what
// a rollback does (Rewind): it lets the session go and keeps a context
// transfer for the next one, written by Handoff and capped at handoffBudget,
// with no model call. The next message starts a fresh session whose first
// prompt carries the transfer, about 10k tokens at most, instead of resuming
// the old one. The conversation on screen is untouched apart from a marker
// (api.ChatItem.CacheExpired) that also shows what the new session is told.
//
// It happens when the cache expires rather than when the next message
// arrives, so that message doesn't wait on it: if the session was running, a
// fresh one is started straight away, as idle as the one it replaces; if its
// tool was put to sleep (idle.go), it stays asleep, and the turn that wakes it
// starts the fresh session instead of resuming the old one. A
// message sent while that fresh session is still starting waits for it, as
// any first message of a chat does (prompt waits on the adapter's start), and
// goes to the fresh session with the transfer ahead of it — never to the old
// one.
//
// claude-agent-acp also compacts an idle session by itself shortly before an
// hour's cache runs out, while it is running (compact.go): that reads the
// cache and writes a smaller one, and the clock starts again from it.
//
// What it leaves alone: a chat below idleCompactFloor, where a cold re-read
// costs about what the summary would; one that is busy, waiting on a usage
// limit, or has background work running, whose session is still in use;
// and every tool but Claude Code, which has no cache TTL to plan around. The
// installation's SettingCompactIdleChats turns it off, read again when the
// cache expires.
//
// Nothing of this outlives the daemon: a chat whose cache expires while
// AgentBox isn't running resumes its old session as before.

// idleCompactFloor is the context, in tokens, below which an idle chat keeps
// its session. A fresh session reads Claude Code's own prompt, its tools and
// the brief either way, some 20–30k tokens, and then the transfer, up to
// about 10k: below this, the conversation itself is about the size of its
// summary, and starting over would buy nothing but a poorer memory of it.
const idleCompactFloor = 50_000

// compactIdleChats reads the installation's "Compact idle chats" setting, on
// until somebody turns it off. A store that can't be read leaves it on, like
// resumeAfterLimit.
func (m *Manager) compactIdleChats() bool {
	on, err := m.Store.FlagOn(context.Background(), state.SettingCompactIdleChats)
	if err != nil {
		m.logf("chat: reading %s: %v", state.SettingCompactIdleChats, err)
		return true
	}
	return on
}

// startCacheClock starts the clock on the session's prompt cache: the chat has just
// gone idle, its cache was last written moments ago, and it expires after the
// tool's TTL unless something uses the session first. Anything that does —
// a turn, a hidden prompt — calls it off (stopCacheClock) and, when it ends idle,
// starts it again. The TTL is the daemon's to work out (CacheTTL), off the
// lock; the timer counts from now regardless. The conversation is locked.
func (c *conversation) startCacheClock() {
	c.stopCacheClock()
	if c.m.CacheTTL == nil || c.agent.AI != "claude" || c.gone {
		return
	}
	gen, agent, since := c.cacheGen, c.agent, c.m.now()
	c.m.background.Go(func() {
		if !c.m.compactIdleChats() {
			return
		}
		ttl := c.m.CacheTTL(agent)
		if ttl <= 0 {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.cacheGen != gen || c.gone {
			return
		}
		c.cacheTimer = c.m.after(ttl-c.m.now().Sub(since), func() { c.cacheExpired(gen, ttl) })
	})
}

// stopCacheClock calls off the clock startCacheClock started: the session is in use
// again, or has gone. The conversation is locked.
func (c *conversation) stopCacheClock() {
	c.cacheGen++
	if c.cacheTimer != nil {
		c.cacheTimer.Stop()
		c.cacheTimer = nil
	}
}

// cacheExpired is the cache running out on a chat that has been idle since
// startCacheClock numbered gen.
func (c *conversation) cacheExpired(gen uint64, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cacheGen != gen || c.gone || c.m.closing.Load() {
		return
	}
	c.cacheTimer = nil
	if len(c.session.Background) > 0 {
		// Work the last turn left running still belongs to this session, and
		// the turn it wakes when it ends starts the clock again. Look again
		// later in case it ends without one.
		c.cacheTimer = c.m.after(ttl, func() { c.cacheExpired(gen, ttl) })
		return
	}
	if c.keepsSession() {
		return
	}
	if !c.m.compactIdleChats() {
		return
	}
	used := c.session.ContextUsed
	if used < idleCompactFloor {
		// Unknown (0) included: nothing says the session is worth replacing.
		return
	}
	c.m.logf("chat %s: idle past its %s prompt cache with %d tokens of context; continuing from a summary", c.agent.Ref(), ttl, used)
	running, asleep := c.adapter != nil, c.asleep
	it, err := c.handOff(Handoff(c.sinceRollover(), idleIntro(ttl)), idleNotice(ttl, used), c.lastTurn())
	if err != nil {
		c.m.logf("chat %s: continuing from a summary: %v", c.agent.Ref(), err)
		c.flush(true)
		return
	}
	it.CacheExpired = &api.ChatCacheExpired{TTLSeconds: int64(ttl / time.Second), ContextUsed: used}
	switch {
	case running:
		// Ready for the next message, as the old one was.
		c.startAdapter()
	case asleep:
		// Its tool was put to sleep (idle.go) and stays so: the turn that
		// wakes it now starts the fresh session rather than resuming this one.
		c.asleep = true
		c.session.State = c.stateNow()
		c.markSession()
	}
	c.flush(true)
	if c.m.Continued != nil {
		agent := c.agent
		c.m.background.Go(func() { c.m.Continued(agent) })
	}
}

// keepsSession says whether an idle chat's session must stay as it is. The
// conversation is locked.
func (c *conversation) keepsSession() bool {
	switch {
	case c.turn != nil, c.rolling, c.compaction != nil:
		// Busy: what runs ends idle and starts the clock again.
		return true
	case c.stored.SessionID == "", c.stored.Handoff != "":
		// No session to resume, or a context transfer already waiting: the
		// next turn starts a fresh session anyway.
		return true
	case c.stored.NextTool != "":
		// A tool switch is waiting, and hands the conversation over itself.
		return true
	case c.session.Limited, c.resumeTimer != nil, c.heldResume != nil:
		// A turn is to be carried on in the middle of its work, and a summary
		// would drop the tool results it was working from.
		return true
	}
	return false
}

// sinceRollover is the conversation since it last rolled over into a fresh
// session with its context saved to the project's memory (rollover.go): the
// sessions after that read a recap of what came before in their brief, so the
// transfer needn't. All of it for a chat that never rolled over. The
// conversation is locked.
func (c *conversation) sinceRollover() []*api.ChatItem {
	for i := len(c.items) - 1; i >= 0; i-- {
		it := c.items[i]
		if it.Kind == "notice" && it.Text == RolloverNotice ||
			it.Kind == "compaction" && it.Compaction != nil && it.Compaction.State == api.ChatCompactionDone {
			return c.items[i+1:]
		}
	}
	return c.items
}

func idleIntro(ttl time.Duration) string {
	return "This conversation sat idle for longer than its prompt cache lasts (" + ttlWords(ttl) + "), " +
		"so rather than re-read all of it uncached it carries on in this new session."
}

func idleNotice(ttl time.Duration, used int64) string {
	return fmt.Sprintf("Continued from a summary: the chat was idle longer than its %s prompt cache lasts, "+
		"so the next message starts a fresh session instead of re-sending %s tokens of context uncached.", ttlWords(ttl), tokenWords(used))
}

// ttlWords is a cache lifetime as the notice says it: "1-hour", "5-minute".
func ttlWords(ttl time.Duration) string {
	if ttl >= time.Hour && ttl%time.Hour == 0 {
		return fmt.Sprintf("%d-hour", ttl/time.Hour)
	}
	return fmt.Sprintf("%d-minute", max(1, ttl/time.Minute))
}

// tokenWords is a token count as the notice says it: "152k".
func tokenWords(n int64) string {
	if n >= 1000 {
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return fmt.Sprint(n)
}
