package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Compacting an idle chat before its prompt cache expires.
//
// Claude Code caches the conversation's prompt for five minutes or an hour
// (the daemon's cacheTTL says which), and each turn renews it. Left idle past
// that, the next message re-sends the whole context uncached: the token
// ledger showed cache writes of 105k–135k tokens after long gaps, for a
// message that may be one line.
//
// So, as T3 Code does (its IdleCompaction.ts), a chat still idle
// idleCompactLead before its cache expires sends Claude Code's own /compact
// into the same session, while the cache is still warm: the model reads the
// conversation from the cache and writes its summary cheaply, and the session
// carries on from it with its history on screen and in Claude Code's own
// transcript. It goes the way a keepalive does (hidden.go): no turn, nothing
// read as busy, and a message the user sends meanwhile waits for it and then
// goes to the same session. It shows as a marker (api.ChatItem.CacheExpired,
// InPlace) and Claude Code's own "Compact conversation" card (compact.go).
//
// An earlier version waited for the cache to expire and then let the session
// go for a fresh one, told of the conversation by a mechanical handoff of
// about 10k tokens (Handoff, no model call). That lost most of what the
// session knew. It is now only the fallback for a cache that has already
// expired when the chat is looked at — the daemon was down, or the machine
// asleep, past the window — where /compact would read everything cold.
// IdleSince and IdleContext in the store outlive the daemon for that.
//
// What it leaves alone, for that idle spell: a chat below idleCompactFloor,
// where a cold re-read is cheap and compacting mostly loses context; one that
// is busy, waiting on a usage limit, has background work, permission requests
// or questions pending; one whose session the daemon keeps (KeepIdle:
// snoozed or settled, or waiting on the user); and one that has compacted
// since its last turn — Claude Code's adapter compacts an idle session by
// itself too (compact.go) — so an idle spell compacts at most once; and an
// agent's chat whose tool is asleep in its machine, which isn't woken for
// it (a lead's tool, on the host, is). Every
// tool but Claude Code, which has no cache TTL to plan around, is left alone.
// The installation's SettingCompactIdleChats turns it off, read again each
// time.

// IdleCompactFloor is the context, in tokens, below which an idle chat is
// neither compacted nor carried into a fresh session: Claude Code's own idle
// compaction defaults to 200k and won't go below 100k. Below it a cold
// re-read is cheap, and compacting mostly loses context for little saving.
const IdleCompactFloor = 200_000

// idleCompactLead is how long before the cache expires the compaction starts:
// enough for a sleeping tool to resume its session and send /compact while
// the cache is still warm.
const idleCompactLead = 2 * time.Minute

// idleCompactTimeout bounds the compaction's round trip: summarising a few
// hundred thousand tokens takes a minute or two.
const idleCompactTimeout = 10 * time.Minute

// compactCommand is Claude Code's own command, sent as a prompt.
const compactCommand = "/compact"

// idleCompactAt is how long after a chat went idle it is compacted, for a
// cache that lasts ttl.
func idleCompactAt(ttl time.Duration) time.Duration {
	if ttl <= 2*idleCompactLead {
		return ttl / 2
	}
	return ttl - idleCompactLead
}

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

// startCacheClock starts the clock on the session's prompt cache: the chat
// has just gone idle, its cache was last written moments ago. The
// conversation is locked.
func (c *conversation) startCacheClock() {
	c.startCacheClockAt(c.m.now(), c.session.ContextUsed)
}

// startCacheClockAt starts the clock on a cache last written at since, with
// used tokens of context then. Anything that uses the session — a turn, a
// hidden prompt — calls it off (stopCacheClock) and, when it ends idle,
// starts it again. The TTL is the daemon's to work out (CacheTTL), off the
// lock; the timer counts from since regardless. The conversation is locked.
func (c *conversation) startCacheClockAt(since time.Time, used int64) {
	c.stopCacheClock()
	if c.m.CacheTTL == nil || c.agent.AI != "claude" || c.gone {
		return
	}
	c.noteIdle(since, used)
	gen, agent := c.cacheGen, c.agent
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
		wait := max(0, idleCompactAt(ttl)-wallSince(c.m.now(), since))
		c.cacheTimer = c.m.after(wait, func() { c.cacheDue(agent, gen, ttl, since, used) })
	})
}

// stopCacheClock calls off the clock startCacheClock started: the session is
// in use again, or has gone. The conversation is locked.
func (c *conversation) stopCacheClock() {
	c.cacheGen++
	if c.cacheTimer != nil {
		c.cacheTimer.Stop()
		c.cacheTimer = nil
	}
}

// wallSince is how long ago since was by the wall clock, which goes on while
// the machine sleeps; the monotonic one doesn't, and neither does the cache.
func wallSince(now, since time.Time) time.Duration {
	return now.Round(0).Sub(since.Round(0))
}

// noteIdle keeps when the session went idle, for a daemon that starts after
// this one (resumeCacheClock). The conversation is locked.
func (c *conversation) noteIdle(since time.Time, used int64) {
	since = since.Round(0).Truncate(time.Millisecond)
	if c.stored.IdleSince.Equal(since) && c.stored.IdleContext == used {
		return
	}
	c.stored.IdleSince, c.stored.IdleContext = since, used
	c.saveStored()
}

// busyAgain is a turn starting on the session: it is no longer idle, and
// whatever compacted it during the last idle spell is behind it. The
// conversation is locked.
func (c *conversation) busyAgain() {
	c.stopCacheClock()
	c.idleCompacted = false
	if !c.stored.IdleSince.IsZero() {
		c.stored.IdleSince, c.stored.IdleContext = time.Time{}, 0
		c.saveStored()
	}
}

// resumeCacheClock starts the clock of a chat this daemon has just read from
// the store, from when it went idle under an earlier one: one whose cache is
// still warm is compacted in time, one whose cache has expired is carried on
// from a handoff. The conversation is locked.
func (c *conversation) resumeCacheClock() {
	if c.stored.IdleSince.IsZero() || c.turn != nil || c.adapter != nil || c.rolling {
		return
	}
	c.startCacheClockAt(c.stored.IdleSince, c.stored.IdleContext)
}

// cacheDue is the clock running out on a chat that has been idle since since,
// as startCacheClock numbered gen: idleCompactLead before its cache expires,
// or later if the timer was late. Called off the lock.
func (c *conversation) cacheDue(agent state.Agent, gen uint64, ttl time.Duration, since time.Time, armedUsed int64) {
	if c.m.closing.Load() || !c.m.compactIdleChats() {
		return
	}
	var kept string
	if c.m.KeepIdle != nil {
		kept = c.m.KeepIdle(agent)
	}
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
		c.cacheTimer = c.m.after(ttl, func() { c.cacheDue(agent, gen, ttl, since, armedUsed) })
		return
	}
	used := c.session.ContextUsed
	if used == 0 {
		used = armedUsed // a daemon that hasn't heard from the session yet
	}
	if why := c.idleSkip(used); why != "" || kept != "" {
		if why == "" {
			why = kept
		}
		c.m.logf("chat %s: idle with %d tokens of context, left alone: %s", c.agent.Ref(), used, why)
		return
	}
	if wallSince(c.m.now(), since) >= ttl {
		c.continueFresh(ttl, used)
		return
	}
	if c.adapter == nil && !c.agent.IsLead() {
		// An agent's tool sleeps in its machine, which idle reclaim may have
		// frozen or stopped since: waking all that to compact costs more than
		// a cold re-read. A lead's runs on the host.
		c.m.logf("chat %s: idle with %d tokens of context, left alone: its tool is asleep in its machine", c.agent.Ref(), used)
		return
	}
	c.compactInPlace(ttl, used)
}

// idleSkip says why an idle chat with used tokens of context is left as it
// is, or "" to compact it. The conversation is locked.
func (c *conversation) idleSkip(used int64) string {
	switch {
	case c.idleCompacted:
		return "it has compacted since its last turn"
	case c.keepsSession():
		return "it is busy, or its session is not one to compact"
	case len(c.pending) > 0:
		return "it is waiting on an answer"
	case len(c.outbox) > 0 || len(c.queued) > 0 || c.draining:
		return "messages are waiting for it"
	case used < IdleCompactFloor:
		// Unknown (0) included: nothing says the session is worth it.
		return fmt.Sprintf("under %d tokens", IdleCompactFloor)
	}
	return ""
}

// compactInPlace sends /compact into the chat's own session, whose cache is
// still warm, and marks the chat once it is done. Messages sent meanwhile
// wait for it, and then go to the same session. The conversation is locked.
func (c *conversation) compactInPlace(ttl time.Duration, used int64) {
	if c.adapter == nil && !c.asleep && c.stored.SessionID != "" {
		// A lead read from the store by this daemon, its tool never started:
		// it is as good as asleep, and the compaction resumes its session.
		c.asleep = true
	}
	ad, err := c.beginHidden(true)
	if err != nil {
		c.m.logf("chat %s: compacting it while idle: %v", c.agent.Ref(), err)
		return
	}
	c.idleCompacted = true
	c.m.logf("chat %s: idle for %s of its %s prompt cache with %d tokens of context; compacting it in place",
		c.agent.Ref(), idleCompactAt(ttl), ttl, used)
	// The marker goes up now, ahead of anything sent while it runs, which
	// goes to the compacted session after it.
	it := c.add("notice", c.lastTurn())
	it.Text = compactedNotice(ttl, used)
	it.CacheExpired = &api.ChatCacheExpired{TTLSeconds: int64(ttl / time.Second), ContextUsed: used, InPlace: true}
	c.flush(true)
	agent := c.agent
	c.m.background.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), idleCompactTimeout)
		defer cancel()
		ok := true
		_, _ = c.runHidden(ctx, ad, compactCommand, state.TokensCompaction, func(_ string, err error) {
			if err == nil || errors.Is(err, errSaidNothing) {
				return
			}
			ok = false
			c.m.logf("chat %s: compacting it while idle: %v", c.agent.Ref(), err)
			it.CacheExpired = nil
			it.Text = "Compacting the idle chat failed (" + err.Error() + "). It carries on as it was."
			c.touch(it)
			c.flush(true)
		})
		if ok && c.m.Continued != nil {
			c.m.Continued(agent)
		}
	})
}

// continueFresh is the fallback for a cache that has already expired: the
// chat does what a rollback does (Rewind), letting the session go and keeping
// a context transfer for the next one, written by Handoff with no model
// call, rather than have the next message re-read everything uncached. If
// the session was running a fresh one is started straight away; if its tool
// was asleep it stays so, and the turn that wakes it starts the fresh
// session. The conversation is locked.
func (c *conversation) continueFresh(ttl time.Duration, used int64) {
	c.m.logf("chat %s: idle past its %s prompt cache with %d tokens of context; continuing from a summary", c.agent.Ref(), ttl, used)
	running, asleep := c.adapter != nil, c.asleep
	it, err := c.handOff(Handoff(c.sinceRollover(), idleIntro(ttl)), idleNotice(ttl, used), c.lastTurn())
	if err != nil {
		c.m.logf("chat %s: continuing from a summary: %v", c.agent.Ref(), err)
		c.flush(true)
		return
	}
	c.stored.IdleSince, c.stored.IdleContext = time.Time{}, 0
	c.saveStored()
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

func compactedNotice(ttl time.Duration, used int64) string {
	return fmt.Sprintf("Continued from a summary: the chat was idle near the end of its %s prompt cache, "+
		"so Claude Code compacted its %s tokens of context in the same session while the cache was still warm.", ttlWords(ttl), tokenWords(used))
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
