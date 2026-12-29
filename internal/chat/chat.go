// Package chat runs the conversations of the app's Chat tab, one per agent. The
// agent's AI tool (Claude Code, Codex, OpenCode or Cursor) runs inside the agent behind an ACP
// adapter, which the daemon speaks to over the adapter's stdin and stdout.
// What the tool reports becomes a list of items (messages, tool calls, plans,
// permission requests); every change is stored and published as a numbered event.
package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/hatch"
	"agentbox/internal/incus"
	"agentbox/internal/meter"
	"agentbox/internal/redact"
	"agentbox/internal/state"
	"agentbox/internal/trace"
)

var errStopped = errors.New("the chat was stopped")

const (
	// flushDelay batches streamed text: changes go out this long after the first one.
	flushDelay   = 50 * time.Millisecond
	saveInterval = time.Second
	// maxSaveRetry is the longest a save that keeps failing waits before it is
	// tried again: saveInterval at first, twice as long each time (saveDone).
	maxSaveRetry = time.Minute
	// startTimeout covers starting the adapter and its session; installing the
	// adapter in an older agent has its own limit.
	startTimeout = 2 * time.Minute
	// cancelTimeout is how long a cancelled turn waits for the tool to stop
	// before its adapter is stopped instead.
	cancelTimeout = 20 * time.Second
	// steerGrace is how long a turn that has just been given a message waits
	// before it's given another, so messages sent within moments of each other
	// go in as one. The first message of a turn never waits: a correction worth
	// changing course for shouldn't arrive late. See drainOutbox.
	steerGrace = 3 * time.Second

	maxOutput   = 8 << 10  // the end of a tool call's output that's kept
	maxDiffText = 64 << 10 // each side of a diff
	maxThought  = 64 << 10
)

// ToolNames are the AI tools the chat can drive.
var ToolNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "opencode": "OpenCode", "cursor": "Cursor", "gemini": "Gemini CLI", "copilot": "GitHub Copilot CLI"}

// Launcher starts an agent's ACP adapter. status says what it's doing while it
// prepares, like installing the adapter.
type Launcher func(ctx context.Context, a state.Agent, status func(detail string)) (*Process, error)

// ModelPreparer writes the model a chat should start on into its AI tool's own
// configuration, before its adapter is launched. Claude Code resolves a model
// at launch against a wider catalogue than the menu it validates mid-session
// against, so this is what lets a session begin on a model that menu doesn't
// list (D46); mid-session switching still goes through set_config_option.
// model is the stored preference, "" for none, and compactWindow the context
// the chat compacts at, 0 for the model's whole window (D83, D91). Optional:
// with none set, a chat starts exactly as it did before, on whatever its tool
// defaults to.
type ModelPreparer func(ctx context.Context, a state.Agent, model string, compactWindow int64) error

// Manager holds every agent's conversation.
type Manager struct {
	Store   *state.Store
	Launch  Launcher
	Prepare ModelPreparer // may be nil
	Publish func(api.ChatEvent)
	// Finished, when set, is called after an agent's turn ends, with how it
	// ended and what the chat saw as it did (TurnEnd). The daemon judges from
	// it what the agent is doing now — finished, asking, waiting on work,
	// stopped on an error (outcome.go there) — and tells the project's chat.
	Finished func(a state.Agent, end TurnEnd)
	// Activity, when set, is told what an agent's turn does as it does it,
	// for measuring where its time goes (meter.go). Called with the
	// conversation locked, so it must only queue.
	Activity func(a state.Agent, e meter.Event)
	// LeadIdle, when set, is called when a project's lead finishes a turn and
	// has nothing else to run, so the daemon can offer to compact it before
	// its prompt cache expires (cachecard.go in the daemon). Off the lock, in
	// a goroutine of its own.
	LeadIdle func(a state.Agent)
	// OrgSkills, when set, names the skills an agent has from its Claude
	// organization, installed beside the stored ones, so a mention of one
	// is turned into what its tool runs too.
	OrgSkills func(a state.Agent) []string
	// CacheTTL, when set, is how long a Claude Code chat's prompt cache lasts
	// after its session was last used: five minutes or an hour, depending on
	// its settings and its account (the daemon's cacheTTL). 0 leaves the chat
	// alone. With it, a chat left idle is compacted in its own session shortly
	// before its cache expires, or carried on from a summary in a fresh one if
	// the cache has expired already (idlecompact.go). Called off the
	// conversation's lock.
	CacheTTL func(a state.Agent) time.Duration
	// KeepIdle, when set, says why an idle chat is to be left as it is rather
	// than compacted — its session snoozed or settled, or waiting on the user
	// — or "" to go ahead. Called off the conversation's lock.
	KeepIdle func(a state.Agent) string
	// Continued, when set, is called after an idle chat was carried on from a
	// summary that way, so the daemon can take down the card that offered to
	// compact it (cachecard.go). Off the lock, in a goroutine of its own.
	Continued func(a state.Agent)
	// Idle, when set, is called after a turn ends with nothing following it:
	// no notice or message that waited started another. The daemon compacts a
	// lead's full chat then (D73), while nobody is waiting on it. Off the
	// conversation's lock, in a goroutine of its own.
	Idle func(a state.Agent)
	// TurnEnded, when set, is called after one of an agent's turns ends
	// (never a lead's), with the user message heading it, so the daemon can
	// checkpoint the worktree. Off the lock, in a goroutine of its own: by
	// then the turn may have been rolled back, which Turn tells.
	TurnEnded func(a state.Agent, turn string)
	// TurnStarted, when set, is called as one of an agent's turns starts
	// (never a lead's), so the daemon can wake what idle reclaim froze in its
	// machine before the turn's first command reaches it. Off the lock, in a
	// goroutine of its own.
	TurnStarted func(a state.Agent)
	// TurnFinished, when set, is called after any turn ends, a lead's too,
	// with what the anonymous usage stats count about it (TurnStats). Off the
	// lock, in a goroutine of its own.
	TurnFinished func(a state.Agent, stats TurnStats)
	// RunEnded, when set, is called with how a scheduled run that may end
	// without a word went (NoticeOptions.Run), once for each. Off the lock, in
	// a goroutine of its own.
	RunEnded func(a state.Agent, end RunEnd)
	// OwnMCP, when set, names the MCP servers of a lead whose calls go
	// through the daemon, which shows a scheduled run for those that change
	// something (ShowRun). A call to any other server shows it here.
	OwnMCP func(a state.Agent) []string
	// AuthFailed, when set, is called when a turn failed because the agent's
	// AI tool was refused by its provider: an expired or revoked login. The
	// daemon marks the account rejected, so a dead token is named where it is
	// stored rather than only inside the one agent that hit it.
	AuthFailed func(a state.Agent, detail string)
	// Lost, when set, is called when an agent's AI tool exited while a turn
	// was running, with what the chat says about it ("Claude Code exited
	// (exit status 143): …"). Its turn fails, which clears "working", but
	// nothing else would tell anybody the work stopped there. Off the
	// conversation's lock, in a goroutine of its own; never for a lead.
	Lost func(a state.Agent, why string)
	// Limits, when set, is given every reading of the account's usage limits
	// a chat's AI tool relays (D85). Off the conversation's lock, in a
	// goroutine of its own.
	Limits func(a state.Agent, reading acp.RateLimit)
	// CodexIdle, when set, is called as a Codex chat's turn ends, with the
	// agent on the account its adapter runs: codex-acp relays no usage limits
	// on the stream, so the daemon asks its /status (Ask). Off the
	// conversation's lock, in a goroutine of its own.
	CodexIdle func(a state.Agent)
	// LeadAccount, when set, is the Claude Code account a lead runs on when it
	// switches to a.AI (runner.go): the one its chat chose, while its project
	// may use it, else the project's. Without it a lead switched to Claude
	// Code runs on the machine's default until its record is read again.
	LeadAccount func(a state.Agent) (string, error)
	// LeadLogins, when set, is a lead switching to Codex, OpenCode or Cursor
	// with the accounts it runs that tool on (agent.Manager.LeadLogins).
	LeadLogins func(a state.Agent) (state.Agent, error)
	// PermissionChanged, when set, is told every time one of an agent's
	// (never a lead's) permission requests is asked, answered or given up,
	// so the daemon can show it in the project's lead chat too
	// (ShowAgentPermission). It is called in order, under the agent's
	// conversation lock: it must hand the change on and return, never call
	// back into the Manager.
	PermissionChanged func(a state.Agent, p api.ChatAgentPermission)
	// LeadWaiting, when set, is told when a lead's own chat puts a card in
	// front of the user and waits on it: its AI tool's permission request,
	// or AgentBox's approval (Approve). It may be told again while the card
	// waits. Called like PermissionChanged, under the conversation's lock: it
	// must hand it on and return.
	LeadWaiting func(a state.Agent)
	// IdleStop, when set, is how long a's chat may sit idle before its AI
	// tool is put to sleep, until its next turn resumes the session
	// (idle.go). applies is false for a chat that never sleeps; after 0 is
	// sleeping turned off for now. Off the conversation's lock.
	IdleStop func(a state.Agent) (after time.Duration, applies bool)
	// AutoApprove, when set, says whether a's chat has Claude Code's own
	// permission requests answered for it while it is on bypass permissions
	// (autoapprove.go). Asked at every such request, so a change of the
	// setting applies to the next one. Called under the conversation's lock.
	AutoApprove func(a state.Agent) bool
	// QuietLead, when set, is whether a project's lead is to be quiet
	// (quiet.go): the setting is on, and it can be given the tool it writes to
	// the user with. Called under the conversation's lock.
	QuietLead func(a state.Agent) bool
	// ReadyLead, when set, is called before a project's lead's AI tool
	// launches, to have the brief and tools it reads then say what LeadQuiet
	// does. Off the conversation's lock.
	ReadyLead func(ctx context.Context, a state.Agent) error
	// GoalOf is an agent's goal as the daemon keeps it, read once when its
	// chat first needs it. Called under the conversation's lock.
	GoalOf func(a state.Agent) (api.AgentGoal, bool)
	// GoalChanged is told when the agent's AI tool reports its own goal set,
	// checked, met, blocked or cleared (source "tool"). Off the lock.
	GoalChanged func(a state.Agent, g api.AgentGoal)
	// StayUp, when set, keeps an idle chat's AI tool running a while longer
	// because something is about to wake it: a schedule due soon. Off the
	// conversation's lock.
	StayUp func(a state.Agent) bool
	// StatusFacts, when set, is what the daemon knows of an agent's work
	// beyond its chat — its diff stat, its pull request and CI — for the
	// side responder's snapshot (status.go), or for a project's lead, how its
	// agents stand, in at most StatusLeadFacts bytes. It must not reach into
	// an agent's machine.
	StatusFacts func(ctx context.Context, a state.Agent) string
	// StatusAsk, when set, replaces the cheap model's throwaway session for
	// the side responder: for tests.
	StatusAsk func(ctx context.Context, a state.Agent, model, prompt string) (answer, ranOn string, err error)
	Logf      func(format string, args ...any) // may be nil
	Version   string                           // AgentBox's, told to adapters
	// Now and After are the clock a chat waits on: what time it is, and how
	// work is scheduled for later. Both are nil outside tests, where the real
	// clock is used; a test injects one so a wait of hours takes none.
	Now   func() time.Time
	After func(d time.Duration, f func()) Timer
	// ImageDir is the directory that keeps the pictures sent in an agent's
	// chat (images.go). With none, a message can't carry any.
	ImageDir func(project, agent string) string
	// ReadOutput reads a piece of a file on the machine a's AI tool runs on,
	// for a background task's output: the limit bytes that end at offset
	// before, or the file's last limit bytes when before is 0. It answers
	// with where the piece starts and how long the file is. Optional:
	// without it a task shows only what its tool call kept.
	ReadOutput func(ctx context.Context, a state.Agent, path string, before, limit int64) (data []byte, start, size int64, err error)

	mu    sync.Mutex
	convs map[string]*conversation
	// forgot is where the next conversation of a ref Forget dropped starts
	// numbering its events: one past the old one's last. A ref can be used again: a deleted session's id goes to the next new
	// one, and a reset project chat keeps its lead's. The app holds the old
	// thread under that ref, and skips every event numbered at or below
	// what it holds as one it has seen (lib/chat.ts advance): a conversation
	// counting from 1 again lost the new session's first message and answer
	// to it. Numbering on from here, with a gap, has the app read it again.
	forgot map[string]int64
	// epoch is where every conversation this Manager makes numbers its
	// events from, unless forgot says further: the microseconds since 1970
	// when it made its first. A daemon before it can't have numbered past
	// that (it would have taken more than an event a microsecond), so a
	// daemon started again numbers on, with a gap, rather than from 1. The
	// app of this one reconnects and reads everything again anyway; the
	// app of an AgentBox this one shares a project with doesn't see it go
	// (shareremote.go), and would skip every event numbered at or below
	// what it holds from before the restart, so the chat stopped changing.
	epoch int64
	// closing is set once Close has begun: the turns ending from then on
	// were cut short by AgentBox stopping.
	closing atomic.Bool
	// adopting are the refs whose adapters a starting daemon reattaches to
	// (adopt.go), under mu.
	adopting map[string]bool
	closedCh chan struct{} // closed with it; see closed
	// wakeGrace, when set, replaces the package's wakeGrace: tests.
	wakeGrace time.Duration
	// background tracks every goroutine a conversation spawns: the one that
	// launches and reads an adapter, and the shorter-lived ones a turn spawns
	// as it starts and ends (prompt, drainOutbox, and the hooks a finished or
	// idle turn calls). Wait joins all of them, not only the adapter's own.
	background sync.WaitGroup
	// lookedAt is when the stall watch last looked at the running turns (Looked).
	lookedAt atomic.Pointer[time.Time]
	// compactStuck is compactStuckAfter for a test, 0 for the real one.
	compactStuck time.Duration
}

// Timer is a wake-up that can be called off before it fires: what
// time.AfterFunc returns, and what a test's clock returns in its place.
type Timer interface{ Stop() bool }

func (m *Manager) logf(format string, args ...any) {
	if m.Logf != nil {
		m.Logf(format, args...)
	}
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) after(d time.Duration, f func()) Timer {
	if m.After != nil {
		return m.After(d, f)
	}
	return time.AfterFunc(d, f)
}

// resumeAfterLimit reads the installation's "Resume after a usage limit"
// setting, which is on until somebody turns it off. It is read afresh every
// time rather than remembered, so turning it off also stops the waits already
// running. A store that can't be read leaves the setting at its default: the
// feature failing quietly off would be the harder thing to notice.
func (m *Manager) resumeAfterLimit() bool {
	on, err := m.Store.FlagOn(context.Background(), state.SettingResumeAfterLimit)
	if err != nil {
		m.logf("chat: reading %s: %v", state.SettingResumeAfterLimit, err)
		return true
	}
	return on
}

// conversation locks and returns an agent's conversation, loaded from the store.
// The caller unlocks it.
func (m *Manager) conversation(a state.Agent) (*conversation, error) {
	if _, ok := ToolNames[a.AI]; !ok {
		return nil, fmt.Errorf("%s runs no AI tool to chat with", a.Ref())
	}
	var c *conversation
	for {
		m.mu.Lock()
		if m.convs == nil {
			m.convs = map[string]*conversation{}
		}
		c = m.convs[a.Ref()]
		if c == nil {
			c = &conversation{
				m: m, agent: a, seq: m.firstSeq(a.Ref()),
				byID: map[string]*api.ChatItem{}, dirty: map[string]bool{}, unsaved: map[string]bool{},
				tools: map[string]*api.ChatItem{}, pending: map[string]func(any, error){},
				session: api.ChatSession{State: api.ChatOff, Tool: a.AI, Options: []api.ChatOption{}, Commands: []api.ChatCommand{}},
			}
			m.convs[a.Ref()] = c
		}
		m.mu.Unlock()
		c.mu.Lock()
		if !c.gone {
			break
		}
		// Forgotten while this waited for it: the ref's next conversation
		// is a new one, numbered on from where that one ended.
		c.mu.Unlock()
	}
	// Take the caller's record, not the one the conversation was made with. A
	// project's chat is first read before its lead exists, with no worktree yet,
	// and the first message is what creates it; an agent can also change its
	// Claude Code account between turns.
	if c.loaded && c.agent.Status == state.AgentQueued && a.Status != state.AgentQueued && c.adapter == nil {
		// Read while the agent was queued, before creation saved its chat
		// options (model, effort, window, mode): that copy is empty, and a
		// session started from it would run on the tool's default model.
		c.loaded, c.items, c.byID = false, nil, map[string]*api.ChatItem{}
	}
	prev := c.agent
	c.agent = a
	c.usedAt = m.now()
	fresh := !c.loaded
	if err := c.load(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	// A lead runs the tool its chat switched to, whatever an older copy of
	// its record says (runner.go), and the account the switch resolved for
	// it, which a record from before the switch doesn't know.
	if tool := c.leadTool(a); tool != a.AI {
		c.agent.AI, c.agent.ClaudeAccount = tool, ""
		if prev.AI == tool {
			c.agent.ClaudeAccount = prev.ClaudeAccount
		}
	}
	c.session.Tool = c.agent.AI
	c.syncRunner()
	if fresh {
		// Idle under an earlier daemon: its cache may still be warm.
		c.resumeCacheClock()
	}
	return c, nil
}

// RenameClaudeAccount follows a Claude Code account to its new name in every
// conversation held, the running sessions' own accounts included. The token
// is the same, so a session carries on untouched; this is only so that what
// it reports next — a usage-limit reading, a refused token — is filed under
// the name the account has now, not one that no longer exists.
func (m *Manager) RenameClaudeAccount(old, name string) {
	m.mu.Lock()
	convs := make([]*conversation, 0, len(m.convs))
	for _, c := range m.convs {
		convs = append(convs, c)
	}
	m.mu.Unlock()
	for _, c := range convs {
		c.mu.Lock()
		if c.agent.ClaudeAccount == old {
			c.agent.ClaudeAccount = name
		}
		if c.adapter != nil && c.adapter.account == old {
			c.adapter.account = name
		}
		c.mu.Unlock()
	}
}

func (m *Manager) existing(ref string) *conversation {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.convs[ref]
}

// Thread returns an agent's conversation, with the number of the last event it includes.
func (m *Manager) Thread(a state.Agent) (api.ChatThread, error) {
	return m.Page(a, "", 0)
}

// Page returns a page of an agent's conversation: the items before the one
// called before (all of them when before is ""), going back far enough to hold
// limit messages (every one of them when limit is 0). A message is what you
// read in the timeline — what you wrote and what the AI tool answered — so a
// page of tool calls doesn't count as a page of conversation. A page always
// starts at a user message, where a turn does, so the app never sees half a
// turn: its tool calls, its subagents' work and its fold stay together.
//
// It reads the conversation the chat holds, which is chat_items as they are
// stored plus what hasn't been saved yet. A before the conversation doesn't
// have — it was cleared meanwhile — is an empty page.
func (m *Manager) Page(a state.Agent, before string, limit int) (api.ChatThread, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatThread{}, err
	}
	defer c.mu.Unlock()
	c.flush(false)
	return c.page(pageOf(c.items, before, limit)), nil
}

// Items is an agent's whole conversation to read and not to change: the items
// share their texts, diffs and lists with the conversation, where a page's
// are copies of their own. A long run's are thousands with tens of megabytes
// between them, and copying those costs more than reading them out of the
// store did. What a turn still running changes in place is copied.
func (m *Manager) Items(a state.Agent) ([]api.ChatItem, error) {
	c, err := m.conversation(a)
	if err != nil {
		return nil, err
	}
	defer c.mu.Unlock()
	c.flush(false)
	items := make([]api.ChatItem, 0, len(c.items))
	for _, held := range c.items {
		if held.Held {
			continue
		}
		it := *held
		if it.Tool != nil {
			tool := *it.Tool
			it.Tool = &tool
		}
		if it.Permission != nil {
			permission := *it.Permission
			it.Permission = &permission
		}
		if it.Subagent != nil {
			subagent := *it.Subagent
			it.Subagent = &subagent
		}
		items = append(items, it)
	}
	return items, nil
}

// Reread returns the end of an agent's conversation from the item called from,
// and at least limit messages: what the app reads again when it may have
// missed events, so that nothing it already shows goes from it. A from the
// conversation doesn't have — it was cleared, or never stored — is ignored,
// and what comes back is the latest limit messages.
func (m *Manager) Reread(a state.Agent, from string, limit int) (api.ChatThread, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatThread{}, err
	}
	defer c.mu.Unlock()
	c.flush(false)
	start, end := pageOf(c.items, "", limit)
	if i := slices.IndexFunc(c.items, func(it *api.ChatItem) bool { return it.ID == from }); i >= 0 && i < start {
		start = turnStart(c.items, i)
	}
	return c.page(start, end), nil
}

// Around returns the part of an agent's conversation around the item id,
// which a search found: n messages before it and n after it, so the app opens
// a long chat at an old message without reading everything since. Like a
// page, it starts where a turn does, and it ends where one does too. An id the
// conversation doesn't have (cleared meanwhile) is an empty page; n of 0 is
// the whole conversation.
func (m *Manager) Around(a state.Agent, id string, n int) (api.ChatThread, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatThread{}, err
	}
	defer c.mu.Unlock()
	c.flush(false)
	i := slices.IndexFunc(c.items, func(it *api.ChatItem) bool { return it.ID == id })
	if i < 0 {
		return c.page(0, 0), nil
	}
	start, _ := pageOf(c.items, id, n)
	return c.page(start, pageAfter(c.items, i, n)), nil
}

// PageAfter returns the page after the item called after: forward far enough to
// hold limit messages, ending where a turn does, so the app reads on from an
// opened search result towards the end. An item the conversation doesn't have
// is an empty page.
func (m *Manager) PageAfter(a state.Agent, after string, limit int) (api.ChatThread, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatThread{}, err
	}
	defer c.mu.Unlock()
	c.flush(false)
	i := slices.IndexFunc(c.items, func(it *api.ChatItem) bool { return it.ID == after })
	if i < 0 {
		return c.page(0, 0), nil
	}
	return c.page(i+1, pageAfter(c.items, i, limit)), nil
}

// Search finds query in an agent's conversation, in its order (see
// state.Store.SearchChats), with at most limit hits, only of kinds when
// kinds isn't empty (state.ChatSearchKinds). What the conversation
// holds and hasn't stored yet, like an answer still streaming in, is stored
// first so that it is found too.
func (m *Manager) Search(ctx context.Context, a state.Agent, query string, kinds []string, limit int) (api.ChatSearch, error) {
	if c := m.existing(a.Ref()); c != nil {
		c.mu.Lock()
		c.flush(true)
		c.mu.Unlock()
	}
	hits, more, err := m.Store.SearchChats(ctx, state.ChatSearch{Query: query, Project: a.Project, Agent: a.Name, Kinds: kinds, Limit: limit})
	if err != nil {
		return api.ChatSearch{}, err
	}
	out := api.ChatSearch{Query: query, Hits: make([]api.ChatSearchHit, len(hits)), More: more, Authors: true}
	for i, h := range hits {
		snippet := make([]api.ChatSnippetPart, len(h.Snippet))
		for j, p := range h.Snippet {
			snippet[j] = api.ChatSnippetPart{Text: p.Text, Match: p.Match}
		}
		out.Hits[i] = api.ChatSearchHit{Agent: a.Ref(), ID: h.ID, Kind: h.Kind, Snippet: snippet}
		if h.AuthorID != "" && (h.Kind == "user" || h.Kind == "aside") {
			out.Hits[i].Author = &api.Person{ID: h.AuthorID, Name: h.Author}
		}
		if !h.At.IsZero() {
			out.Hits[i].At = &h.At
		}
	}
	return out, nil
}

// page is items[start:end] as a thread. The conversation is locked. An empty
// page, of an item the conversation doesn't have, has nothing around it.
func (c *conversation) page(start, end int) api.ChatThread {
	items := make([]api.ChatItem, 0, end-start)
	for _, it := range c.items[start:end] {
		if !it.Held {
			items = append(items, clone(*it))
		}
	}
	return api.ChatThread{Agent: c.agent.Ref(), Seq: c.seq, Session: c.view(), Items: items, Older: start > 0, Newer: start < end && end < len(c.items)}
}

// pageOf is where Page's page lies in items: items[start:end].
func pageOf(items []*api.ChatItem, before string, limit int) (start, end int) {
	end = len(items)
	if before != "" {
		end = slices.IndexFunc(items, func(it *api.ChatItem) bool { return it.ID == before })
		if end < 0 {
			return 0, 0
		}
	}
	if limit <= 0 {
		return 0, end
	}
	start = end
	for n := 0; start > 0 && n < limit; {
		start--
		if isMessage(*items[start]) {
			n++
		}
	}
	return turnStart(items, start), end
}

// pageAfter is where a page forward from items[i] ends: past limit more
// messages (every one when limit is 0) and the rest of the turn the last of
// them is in, at the next user message.
func pageAfter(items []*api.ChatItem, i, limit int) int {
	if limit <= 0 {
		return len(items)
	}
	end := i + 1
	for n := 0; end < len(items) && n < limit; end++ {
		if isMessage(*items[end]) {
			n++
		}
	}
	for end < len(items) && items[end].Kind != "user" {
		end++
	}
	return end
}

// turnStart is where the turn that items[i] belongs to begins: the user
// message at or before it.
func turnStart(items []*api.ChatItem, i int) int {
	for i > 0 && items[i].Kind != "user" {
		i--
	}
	return i
}

// isMessage says whether an item counts towards a page's limit (Page): a
// message of yours or the AI tool's own answer, shown in the conversation.
// The app counts the same way to ask for as much as it already has.
func isMessage(it api.ChatItem) bool {
	return (it.Kind == "user" || it.Kind == "aside" || it.Kind == "assistant") && it.Parent == "" && !it.Hidden && !it.Work
}

// LastMessage returns the text of the last thing an agent's AI tool said: the
// final assistant message of its most recent turn, which is usually how the
// tool summed up the work. The daemon reads it when the agent finishes, so the
// project's chat learns what happened without replaying the conversation.
//
// It answers with "" when that turn said nothing — the tool stopped after a
// tool call, or the conversation is empty.
func (m *Manager) LastMessage(a state.Agent) string {
	c, err := m.conversation(a)
	if err != nil {
		return ""
	}
	defer c.mu.Unlock()
	for i := len(c.items) - 1; i >= 0; i-- {
		it := c.items[i]
		if it.Held {
			continue // a scheduled run that isn't in the chat (quietrun.go)
		}
		if it.Kind == "user" {
			return "" // back at the start of the turn, with nothing said in it
		}
		// A subagent's words are its report to the agent, not the agent's
		// summary of the turn, and a quiet lead's work isn't its answer.
		if it.Kind == "assistant" && it.Parent == "" && !it.Work {
			if text := strings.TrimSpace(it.Text); text != "" {
				return text
			}
		}
	}
	return ""
}

// Start starts the agent's AI tool behind its adapter, unless it runs. It
// returns at once; the session's state follows as events.
func (m *Manager) Start(a state.Agent) (api.ChatSession, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatSession{}, err
	}
	defer c.mu.Unlock()
	// Starting the chat again is you saying you have dealt with whatever
	// stopped it — a spent usage limit included, which is the one the session
	// keeps a record of. The record goes with the banner that offered this.
	c.clearLimit()
	c.startAdapter()
	c.flush(false)
	return c.view(), nil
}

// Send adds your message and starts a turn, starting the AI tool first if needed.
//
// A message sent while a turn is already running isn't refused. It joins that
// turn, so the model reads it in the middle of its work and decides for itself
// what it's worth: changing course now, or carrying on and handling it once
// what it's doing is done. That judgement is the model's, not a queue's — see
// aside for what happens when the tool can't take it. A command for the tool
// (/compact, a skill: isCommand) is the exception: the model would only read
// it, so it waits for the turn to end and goes in as a prompt of its own.
//
// images are pictures sent with the message, which may then have no text.
func (m *Manager) Send(a state.Agent, text string, images ...api.ChatImageUpload) (api.ChatItem, error) {
	return m.SendMessage(a, api.ChatMessageRequest{Text: text, Images: images})
}

// SendMessage is Send for a message with files as well as pictures.
func (m *Manager) SendMessage(a state.Agent, msg api.ChatMessageRequest) (api.ChatItem, error) {
	text := strings.TrimSpace(msg.Text)
	if text == "" && len(msg.Images) == 0 && len(msg.Files) == 0 {
		return api.ChatItem{}, errors.New("the message is empty")
	}
	command := m.commandFor(a, text)
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	if had, ok, err := c.sentBefore(msg.ID); ok || err != nil {
		return had, err
	}
	if c.awaitingAdopt {
		return api.ChatItem{}, errReattaching
	}
	sent, err := c.saveAttached(msg)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.nameNext(msg.ID)()
	if c.compaction != nil {
		return clone(*c.hold(text, sent, command)), nil
	}
	if c.holding && c.turn == nil {
		return clone(*c.waitHidden(text, sent, command)), nil
	}
	// A question about how the work is going is the side responder's, not
	// the agent's (status.go).
	switch c.routeOf(text, sent, msg.Intent) {
	case routeAsk:
		return clone(*c.askStatus(text, msg.Intent == api.ChatIntentAsk, false)), nil
	case routeUnsure:
		return clone(*c.askStatus(text, false, true)), nil
	}
	if c.turn != nil {
		return clone(*c.aside(text, sent, command)), nil
	}
	return clone(*c.startTurn(text, sent)), nil
}

// Notice puts something in front of a conversation that the user didn't type:
// one of the project's agents finished, or asked a question.
//
// With act, it starts a turn, so the chat reacts on its own. Without, the
// notice waits in the conversation and the chat reads it the next time the user
// writes. A notice that arrives mid-turn is queued and delivered when the turn
// ends, so nothing is dropped and no turn is interrupted.
//
// Unlike a message somebody sent (see Send), a notice never joins the running
// turn. Notices are the automatic kind — an agent finished, an agent asked
// something — and a lead that reacts to one by messaging that agent can be told
// again by the turn its own message causes. Landing those mid-turn would tighten
// that circle into a loop; waiting for the turn to end leaves the lead a moment
// to settle, and several notices still become one.
func (m *Manager) Notice(a state.Agent, text string, opts NoticeOptions) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("the notice is empty")
	}
	c, err := m.conversation(a)
	if err != nil {
		return err
	}
	defer c.mu.Unlock()
	if c.turn != nil || c.rolling {
		// Busy: hold it until the running turn, or the rollover, ends. A
		// notice delivered mid-rollover would start a turn on the session
		// that is being replaced, and be lost with it.
		c.queued = append(c.queued, queuedNotice{text: text, opts: opts})
		return nil
	}
	c.deliver(text, opts)
	return nil
}

// Record adds a tool call the app made on a chat's behalf, already done:
// a block the chat rendered, published on Hatch from the app. The AI tool
// never hears of it. It is in the chat so the page is found where it was
// made, as one the AI tool published is (hatch.Collect).
func (m *Manager) Record(a state.Agent, tool api.ChatTool) (api.ChatItem, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	it := c.add("tool", c.lastTurn())
	// The user's own doing, not a quiet lead's work, nor a scheduled run's.
	it.Tool, it.Work = &tool, false
	if it.Held {
		if head := c.byID[it.Turn]; head.Held {
			c.unhold(head)
		}
		c.unhold(it)
	}
	c.flush(true)
	return clone(*it), nil
}

// ShowProjectMessage adds a message between this project's lead and another's
// to the chat, for the user to read; the AI tool never hears of it. The lead
// that sent it has its tool call's answer, and the one it went to is told by
// a hidden notice, fenced (the daemon's projectmessages.go), so the card and
// that notice say the same thing in the shape each reader needs.
func (m *Manager) ShowProjectMessage(a state.Agent, text string, pm api.ChatProjectMessage) (api.ChatItem, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	it := c.add("notice", c.lastTurn())
	it.Text, it.ProjectMessage = text, &pm
	c.flush(true)
	return clone(*it), nil
}

// ShowScheduledRun adds one of the project's scheduled tasks arriving to its
// lead's chat, as the chip the app shows it with; the lead itself reads it
// from a hidden notice (daemon.tellLead). It starts no turn.
func (m *Manager) ShowScheduledRun(a state.Agent, task string, run api.ChatScheduledRun) (api.ChatItem, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	it := c.add("notice", c.lastTurn())
	it.Text, it.ScheduledRun = task, &run
	c.flush(true)
	return clone(*it), nil
}

// NoticeOptions is how a notice is delivered.
type NoticeOptions struct {
	// Act starts a turn on the notice, so the conversation reacts to it now.
	// Without it the notice waits, and is read the next time somebody writes.
	Act bool
	// Hidden keeps the notice, and the turn it starts, out of what the app
	// shows: the caller is showing the same thing in a shape of its own, and
	// this text is only here because the model has to read something. See
	// api.ChatItem.Hidden.
	Hidden bool
	// Finished names the agents whose finishing the notice tells of
	// (api.ChatItem.Finished).
	Finished []string
	// Group is the group of agents the notice tells of (api.ChatItem.Group).
	Group string
	// Run is the scheduled run the notice starts, one that may end without a
	// word: it gets a turn of its own, held back until it ends (quietrun.go).
	// Such a notice always acts, and is hidden.
	Run *RunNotice
}

// deliver adds a notice and, when asked, starts the turn that reacts to it.
// The conversation is locked.
func (c *conversation) deliver(text string, opts NoticeOptions) {
	if opts.Run != nil {
		c.deliverRun(text, *opts.Run)
		return
	}
	it := c.add("notice", c.lastTurn())
	it.Text, it.Hidden, it.Finished, it.Group = text, opts.Hidden, opts.Finished, opts.Group
	if !opts.Act {
		c.flush(true)
		return
	}
	// The turn is the notice: the chat is answering what happened, not the user.
	// It carries the notice's text, so it is hidden for the same reason.
	user := c.add("user", "")
	user.Turn, user.Text, user.Hidden = user.ID, text, opts.Hidden
	c.beginTurn(user, text, attached{})
}

// startTurn adds a message of yours and starts its turn. The conversation is
// locked and no turn is running.
func (c *conversation) startTurn(text string, sent attached) *api.ChatItem {
	it := c.add("user", "")
	it.Turn, it.Text, it.Images, it.Files = it.ID, text, sent.images, sent.files
	sent.from(it)
	c.beginTurn(it, text, sent)
	return it
}

// beginTurn starts the turn that it heads, with text and what was sent with
// it as its prompt. The conversation is locked and no turn is running.
func (c *conversation) beginTurn(it *api.ChatItem, text string, sent attached) {
	c.beginResumedTurn(it, text, sent, 0)
}

// beginResumedTurn is beginTurn for a turn that carries on one AgentBox's
// restart cut short, for the resumes-th time (restart.go); 0 for any other.
func (c *conversation) beginResumedTurn(it *api.ChatItem, text string, sent attached, resumes int) {
	// Whatever the turn was waiting for, it is running now: a pending resume
	// has been overtaken, and the limit isn't what the session is doing.
	c.endLimit()
	c.busyAgain()
	if c.adapter != nil {
		// Tasks that end from here on end during this turn, which reads them.
		c.adapter.woke = nil
	}
	// From now, not from when the message was written: one that waited behind
	// a running turn would count all of that one's time as its own, and look
	// stalled the moment it began.
	started := time.Now()
	t := &turn{id: it.ID, text: text, sent: sent, startedAt: started, progressAt: started, resumes: resumes}
	t.run = c.heldRunOf(it)
	c.turn = t
	c.measure(meter.Event{Kind: meter.TurnBegin, ID: t.id})
	c.tools, c.plan, c.open, c.openMessage = map[string]*api.ChatItem{}, nil, nil, ""
	c.session.TurnStartedAt = &started
	if c.m.TurnStarted != nil && !c.agent.IsLead() {
		agent := c.agent
		c.m.background.Go(func() { c.m.TurnStarted(agent) })
	}
	if c.windowRestart && !c.rolling {
		// The context window changed since the adapter started, and it reads
		// that only at launch: a new adapter resumes the same session on it.
		c.stopAdapter()
		c.windowRestart = false
	}
	if c.thinkingRestart && !c.rolling {
		// The model moved across adaptive thinking (restartIfThinkingMoved),
		// which the adapter reads only when it starts the session.
		c.stopAdapter()
		c.thinkingRestart = false
	}
	if c.versionRestart && !c.rolling {
		// Likewise a newer version of the tool: ChatCommand starts the one
		// the machine has now, which resumes the same session.
		c.stopAdapter()
		c.versionRestart = false
	}
	c.switchToolBeforeTurn()
	c.reloadBeforeTurn()
	c.restartAccountBeforeTurn()
	ad := c.startAdapter()
	it.Quiet = ad.quiet
	if !ad.ready {
		// Taken, and waiting for the tool to start: said on the message, so
		// a session still starting never looks like one that ignored it.
		it.Delivery = api.ChatAsideStarting
		c.touch(it)
	}
	c.session.State = c.stateNow()
	c.markSession()
	// The app hears of the message and the turn before anything is written
	// (flush publishes, then stores): a write waits for whatever else holds
	// the database, another chat saving or memory consolidating, and the
	// message used to wait on screen with it.
	c.flush(true)
	c.recordTurn(t)
	c.m.background.Go(func() { c.prompt(ad, t) })
}

// aside takes a message that arrived while a turn was running. It goes into the
// conversation straight away, inside the turn it interrupted, and joins the
// outbox for drain to hand over. A command (isCommand) is queued there for the
// turn's end. The conversation is locked and a turn runs.
func (c *conversation) aside(text string, sent attached, command bool) *api.ChatItem {
	it := c.add("aside", c.turn.id)
	it.Text, it.Images, it.Files, it.Delivery = text, sent.images, sent.files, api.ChatAsideWaiting
	sent.from(it)
	if command {
		it.Delivery = api.ChatAsideQueued
	}
	c.outbox = append(c.outbox, &outgoing{item: it.ID, text: text, sent: sent, turn: c.turn, command: command})
	c.flush(true)
	c.drain()
	return it
}

// midTurn frames messages for a model that is in the middle of something, so the
// judgement the feature promises is one the model can actually make: it has to
// know the work isn't finished, and that acting now is its call rather than an
// instruction.
func midTurn(texts []string) string {
	what := "This message"
	if len(texts) > 1 {
		what = fmt.Sprintf("These %d messages", len(texts))
	}
	return "[AgentBox: " + what + " arrived while you were working, so the task you were" +
		" already given isn't finished. Decide what they're worth: if they change what you" +
		" should be doing, change course now; if they don't, carry on with what you were" +
		" doing and handle them once that's done. You don't need to acknowledge this note.]\n\n" +
		strings.Join(texts, "\n\n")
}

// drain starts handing the outbox over, unless that's already happening. One
// goroutine does it at a time and always takes the oldest message first, so
// nothing a sender wrote later reaches the tool earlier. The conversation is
// locked.
func (c *conversation) drain() {
	if c.draining || len(c.outbox) == 0 {
		return
	}
	c.draining = true
	c.m.background.Go(c.drainOutbox)
}

// drainOutbox gives each waiting message to the AI tool: into the running turn
// while one runs and the adapter takes them, otherwise as a turn of its own once
// that turn ends. A command only ever goes the second way, and the plain
// messages sent after it still join the running turn: they were written for
// it. It holds the conversation except while it waits on the adapter, which it
// must not do under the lock — the adapter's own replies come in on a
// goroutine that needs it.
func (c *conversation) drainOutbox() {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() { c.draining = false }()
	for len(c.outbox) > 0 {
		t, ad := c.turn, c.adapter
		if t == nil {
			// Nothing is running: what waits first becomes a turn of its own,
			// and finishTurn drains again for the rest when it ends.
			c.sendOutbox()
			return
		}
		i := slices.IndexFunc(c.outbox, func(o *outgoing) bool { return !o.command })
		if i < 0 {
			return // only commands wait, for the turn to end: finishTurn drains again
		}
		out := c.outbox[i]
		switch {
		case ad != nil && !ad.ready && ad.err == nil:
			// The tool is still starting. Wait for it rather than give up on a
			// turn that hasn't really begun.
			started := ad.started
			c.mu.Unlock()
			<-started
			c.mu.Lock()
			continue
		case t != out.turn, t.cancelled, t.deferred, ad == nil, !ad.ready, !ad.steering:
			// This one can't join the turn that's running, so none of them may:
			// they wait together and go in after it. finishTurn drains again.
			if t == out.turn {
				t.deferred = true
			}
			c.deferOutbox()
			return
		}
		// Each message pre-empts the generation, and an adapter given several in
		// quick succession takes minutes to settle the turn afterwards. So a turn
		// that was just given one waits a moment before it's given another, and
		// everything that gathers in the meantime goes in as a single message.
		// The first never waits: an urgent correction arriving late is the thing
		// this feature exists to avoid.
		if wait := steerGrace - time.Since(t.steeredAt); !t.steeredAt.IsZero() && wait > 0 {
			c.mu.Unlock()
			time.Sleep(wait)
			c.mu.Lock()
			continue
		}
		batch := make([]*outgoing, 0, len(c.outbox))
		texts := make([]string, 0, len(c.outbox))
		var sent attached
		for _, o := range c.outbox[i:] {
			if o.command {
				continue
			}
			if o.turn != t {
				break
			}
			batch = append(batch, o)
			texts = append(texts, o.text)
			sent = sent.join(o.sent)
		}
		for _, o := range batch {
			o.sending = true
		}
		sessionID, dir, embed := ad.sessionID, c.m.imageDir(c.agent), ad.embedded
		for i, text := range texts {
			texts[i] = steerSafe(c.agent.AI, text, func() map[string]bool { return c.m.skillNames(c.agent) })
		}
		if len(sent.images) > 0 && !ad.images {
			// Only possible for pictures taken while the adapter was still
			// starting, before it said it can't read them.
			texts = append(texts, fmt.Sprintf("[AgentBox: %d image(s) were sent too, which this tool can't read.]", len(sent.images)))
			sent.images = nil
		}
		c.mu.Unlock()
		var res acp.SteerResponse
		err := ad.conn.Call(context.Background(), acp.MethodSessionSteer, acp.SteerRequest{
			SessionID: sessionID,
			Prompt:    c.promptBlocks(dir, []string{midTurn(texts)}, sent, embed),
			// Should the session have gone idle underneath us, the message comes
			// back rather than becoming a turn of the adapter's own: a turn
			// AgentBox never asked for is one it doesn't follow or end.
			Meta: &acp.SteerMeta{Steering: acp.SteerOptions{IdleBehavior: acp.SteerPromptRequired}},
		}, &res)
		c.mu.Lock()
		if !slices.Contains(c.outbox, out) {
			return // cleared, or given up on, while the adapter had it
		}
		if err != nil || res.Outcome == acp.SteerPromptRequired {
			// Handed back unread: they wait again, and may be changed again.
			for _, o := range batch {
				o.sending = false
			}
			if err != nil {
				c.m.logf("chat %s: steering: %v", c.agent.Ref(), err)
			}
			if t == c.turn {
				t.deferred = true
			}
			c.deferOutbox()
			return
		}
		// Injected, or (from an adapter that didn't know to hand it back) a turn
		// of its own. Either way the tool has them; the commands among them wait on.
		c.outbox = slices.DeleteFunc(c.outbox, func(o *outgoing) bool { return slices.Contains(batch, o) })
		t.steeredAt = time.Now()
		for _, o := range batch {
			c.setDelivery(o.item, api.ChatAsideSent)
		}
		c.flush(true)
	}
}

// sendOutbox sends what waits first as one turn of its own: a command alone,
// since the tool runs one only as its prompt's first word, or else every
// message up to the next command. The messages are already in the
// conversation, from when they were taken, so the oldest becomes the turn's
// own message where it stands and the rest join it: the turn is one prompt,
// and no text is repeated. Whatever waits behind them goes in once that turn
// ends (finishTurn drains). The conversation is locked and no turn runs.
func (c *conversation) sendOutbox() {
	if len(c.outbox) == 0 {
		return
	}
	n := 1
	for n < len(c.outbox) && !c.outbox[0].command && !c.outbox[n].command {
		n++
	}
	out := c.outbox[:n:n]
	c.outbox = c.outbox[n:]
	if len(c.outbox) == 0 {
		c.outbox = nil
	}
	texts := make([]string, 0, len(out))
	var sent attached
	var head *api.ChatItem
	for _, o := range out {
		it := c.byID[o.item]
		if it == nil {
			continue
		}
		if o.text != "" {
			texts = append(texts, o.text)
		}
		sent = sent.join(o.sent)
		it.Delivery = ""
		if head == nil {
			head, it.Kind, it.Turn = it, "user", it.ID
		} else {
			it.Turn = head.ID
		}
		c.touch(it)
	}
	if head == nil {
		if len(c.outbox) > 0 {
			c.sendOutbox()
			return
		}
		c.flush(true)
		return
	}
	// The rest, held for a compaction or a machine waking, now waits for
	// this turn instead.
	for _, o := range c.outbox {
		c.setDelivery(o.item, o.waits())
	}
	c.beginTurn(head, strings.Join(texts, "\n\n"), sent)
}

// deferOutbox says of everything waiting that it goes in after the running turn.
// The conversation is locked.
func (c *conversation) deferOutbox() {
	for _, o := range c.outbox {
		c.setDelivery(o.item, o.waits())
	}
	c.flush(true)
}

// loseOutbox gives up on everything waiting, for a session that is ending: the
// messages were taken and can't be delivered now. It says so where the sender
// will see it, because a message that was accepted and then quietly dropped is
// worse than one that was refused. The conversation is locked.
func (c *conversation) loseOutbox(why string) {
	out := c.outbox
	c.outbox = nil
	if len(out) == 0 {
		return
	}
	for _, o := range out {
		c.setDelivery(o.item, api.ChatAsideLost)
	}
	what := "The message above never reached"
	if len(out) > 1 {
		what = fmt.Sprintf("The %d messages above never reached", len(out))
	}
	c.add("error", c.lastTurn()).Text = fmt.Sprintf("%s %s: %s", what, ToolNames[c.agent.AI], why)
	c.flush(true)
}

func (c *conversation) setDelivery(item, delivery string) {
	if it := c.byID[item]; it != nil && it.Kind == "aside" && it.Delivery != delivery {
		it.Delivery = delivery
		c.touch(it)
		if t := c.turn; delivery == api.ChatAsideSent && t != nil && t.run != nil && it.Turn == t.id && !t.run.open {
			// The lead has the user's message: what it writes from here on
			// may be the answer.
			c.closeOpen()
			t.run.open = true
		}
	}
}

// Cancel stops the running turn, if there is one.
func (m *Manager) Cancel(a state.Agent) (api.ChatSession, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatSession{}, err
	}
	defer c.mu.Unlock()
	// Stopping a chat that is waiting out a usage limit is how you say you
	// don't want it carried on, and there is no running turn to cancel then.
	// The limit itself stays on the session: it is still why the turn stopped,
	// and the chat still can't do anything until it resets.
	c.cancelResume()
	c.resumeTry = 0
	c.cancelTurn()
	return c.view(), nil
}

// cancelTurn stops the running turn, if there is one. The conversation is
// locked.
func (c *conversation) cancelTurn() {
	t := c.turn
	if t == nil || t.cancelled {
		c.flush(true)
		return
	}
	t.cancelled = true
	c.cancelPending()
	ad := c.adapter
	if t.woken {
		// No prompt call answers a turn the session started by itself, and
		// the adapter may not end one it is told to cancel: it ends here.
		if ad != nil && ad.ready {
			_ = ad.conn.Notify(acp.MethodSessionCancel, acp.CancelNotification{SessionID: ad.sessionID})
		}
		c.finishTurn(t, &acp.PromptResponse{StopReason: "cancelled"}, nil)
	} else if ad != nil && ad.ready {
		// The turn ends when the tool answers the prompt, as cancelled.
		if err := ad.conn.Notify(acp.MethodSessionCancel, acp.CancelNotification{SessionID: ad.sessionID}); err != nil {
			c.finishTurn(t, nil, err)
		} else {
			time.AfterFunc(cancelTimeout, func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				if c.turn == t && c.adapter == ad {
					// The adapter goes first, so that a turn carrying this one
					// on (compact.go) starts on a new one, not on this.
					c.stopAdapter()
					c.finishTurn(t, nil, fmt.Errorf("%s didn't stop within %s, so its session was stopped", ToolNames[c.agent.AI], cancelTimeout))
					c.flush(true)
				}
			})
		}
	} else {
		c.finishTurn(t, &acp.PromptResponse{StopReason: "cancelled"}, nil)
	}
	c.session.State = c.stateNow()
	c.markSession()
	c.flush(true)
}

// Answer answers a permission request with one of its options; an empty option
// cancels it.
func (m *Manager) Answer(a state.Agent, itemID, optionID string) (api.ChatItem, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatItem{}, err
	}
	defer c.mu.Unlock()
	it := c.byID[itemID]
	if it == nil || it.Permission == nil {
		return api.ChatItem{}, fmt.Errorf("no permission request %q: %w", itemID, state.ErrNotFound)
	}
	reply := c.pending[itemID]
	if reply == nil {
		if it.Permission.Outcome == "" {
			// Still open, but its AI tool isn't there to take an answer yet
			// (a pool chat reattaching): not settled, try again.
			return api.ChatItem{}, errors.New("that request can't take an answer right now: try again in a moment")
		}
		return api.ChatItem{}, state.Settled("that request isn't waiting for an answer anymore")
	}
	if optionID != "" && !slices.ContainsFunc(it.Permission.Options, func(o api.ChatPermissionOption) bool { return o.ID == optionID }) {
		return api.ChatItem{}, fmt.Errorf("the request has no option %q", optionID)
	}
	out := acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: "cancelled"}}
	it.Permission.Outcome = "cancelled"
	if optionID != "" {
		out.Outcome = acp.PermissionOutcome{Outcome: "selected", OptionID: optionID}
		it.Permission.Outcome = optionID
	}
	delete(c.pending, itemID)
	c.clockPending("")
	c.callAnswered(it.Permission.CallID)
	reply(out, nil)
	// However long the question waited, that was somebody's time, not the
	// turn's: its clock starts again from the answer.
	c.progressed()
	c.touch(it)
	c.session.State = c.stateNow()
	c.markSession()
	c.flush(true)
	return clone(*it), nil
}

// SetOption changes a setting of the session, like the model, and keeps it for
// the agent's later sessions.
func (m *Manager) SetOption(ctx context.Context, a state.Agent, id, value string) (api.ChatSession, error) {
	c, err := m.conversation(a)
	if err != nil {
		return api.ChatSession{}, err
	}
	if id == state.ChatOptionContextWindow && a.AI == "claude" {
		return m.setContextWindow(c, value)
	}
	if id == "model" && a.AI == "claude" {
		// "opus[1m]" names Opus: the window is chosen on its own (D91).
		w, _ := c.windows()
		value = w.NormalizeClaudeModel(value)
	}
	i := slices.IndexFunc(c.session.Options, func(o api.ChatOption) bool { return o.ID == id })
	if id == api.ChatOptionPlan {
		return m.setPlan(ctx, c, value == "true")
	}
	if i >= 0 && planChoice(c.session.Options[i]) != "" {
		// Plan is a toggle beside the mode (plan.go).
		if value == planChoice(c.session.Options[i]) {
			return m.setPlan(ctx, c, true)
		}
		return m.setLevel(ctx, c, c.session.Options[i], value)
	}
	if i < 0 {
		// No live session yet — a new agent whose chat hasn't started, or a
		// project chat that first message creates. The model is still worth
		// choosing now: it's the setting you want to pick before typing, and
		// it's the one AgentBox remembers a menu for. It's stored and applied
		// when the session starts, like every other chosen setting.
		option, ok := c.modelFromRememberedMenu(id)
		if !ok && c.adapter != nil && !c.adapter.ready {
			// The tool is starting and hasn't said what it offers yet. Keep
			// the choice: the session's setup sends it once the menu arrives,
			// if the menu has it (wanted), like any other stored setting.
			c.stored.Options[id] = value
			defer c.mu.Unlock()
			if err := m.Store.SaveChat(context.Background(), a.Project, a.Name, c.stored); err != nil {
				return api.ChatSession{}, err
			}
			return c.view(), nil
		}
		if !ok {
			c.mu.Unlock()
			return api.ChatSession{}, fmt.Errorf("%s has no setting %q (its settings are known once it has started)", ToolNames[a.AI], id)
		}
		if !validValue(option, value) && !c.modelNamedOutsideMenu(id, value) {
			c.mu.Unlock()
			return api.ChatSession{}, fmt.Errorf("%q isn't a choice for %s", value, option.Name)
		}
		c.stored.Options[id] = value
		if err := m.Store.SaveChat(context.Background(), a.Project, a.Name, c.stored); err != nil {
			c.mu.Unlock()
			return api.ChatSession{}, err
		}
		// Show the choice back straight away, so the composer reflects what
		// the next session will start on rather than looking unchanged.
		option.Value = value
		c.session.Options = append(c.session.Options, option)
		c.session.ContextUsed, c.session.ContextSize = 0, 0
		c.refreshWindowOption()
		c.markSession()
		c.flush(false)
		defer c.mu.Unlock()
		return c.view(), nil
	}
	option := c.session.Options[i]
	// A named model the live menu doesn't list can still be chosen: current
	// adapters ask the API about it and switch, and one that refuses may yet
	// resolve it at launch, against a wider catalogue (D46), so it is stored
	// and starts the next session (nameForNextSession). Every other setting,
	// and every model the menu does list, is unchanged.
	valid := validValue(option, value)
	named := !valid && c.modelNamedOutsideMenu(id, value)
	if !valid && !named {
		c.mu.Unlock()
		return api.ChatSession{}, fmt.Errorf("%q isn't a choice for %s", value, option.Name)
	}
	c.stored.Options[id] = value
	if err := m.Store.SaveChat(context.Background(), a.Project, a.Name, c.stored); err != nil {
		c.mu.Unlock()
		return api.ChatSession{}, err
	}
	ad := c.adapter
	if ad == nil || !ad.ready {
		// Applied when the session starts.
		if id == "model" && value != option.Value {
			c.session.ContextUsed, c.session.ContextSize = 0, 0
		}
		c.session.Options[i].Value = value
		c.refreshModelMenu()
		c.refreshWindowOption()
		c.markSession()
		c.flush(false)
		defer c.mu.Unlock()
		return c.view(), nil
	}
	req := setRequest(ad.sessionID, option, value)
	c.mu.Unlock()

	var out acp.SetConfigOptionResponse
	err = ad.conn.Call(ctx, acp.MethodSetConfigOption, req, &out)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil && named {
		// An error here would read as "your choice didn't stick" when it did:
		// it is stored. Say what the tool answered and when it takes effect
		// instead.
		if c.adapter == ad && c.stored.Options[id] == value {
			c.nameForNextSession(value, err)
		}
		return c.view(), nil
	}
	if err != nil {
		return c.view(), err
	}
	if c.adapter == ad && out.ConfigOptions != nil {
		c.setOptions(toOptions(out.ConfigOptions))
		// Another model can have another window, and so another place to
		// compact: that only reaches the tool on a restart (window.go).
		c.restartIfWindowMoved()
		c.restartIfThinkingMoved()
		c.markSession()
	}
	c.flush(false)
	return c.view(), nil
}

// modelNamedOutsideMenu reports a model chosen by naming it rather than by
// picking it off the menu the account was offered.
//
// This is the escape hatch, and it exists because of a chicken and egg: a
// model outside the curated menu — Fable — is advertised only once a session
// has already started on it, so it can never be picked from a menu the first
// time. Claude Code has the same problem and solves it the same way, and its
// own picker says so: "For other/previous model names, specify with --model."
// Naming one here is that, stored: it goes into the tool's settings before the
// next session starts (D46), and from then on the adapter really does advertise
// it, so it becomes an ordinary entry that rememberChoices keeps.
//
// AgentBox still invents no model list of its own. The menu is the adapter's,
// plus the models the user added in Settings (state.ClaudeMenu); this is the
// user naming another one, which is a different thing from AgentBox guessing
// what an account can run. A hidden model is named the same way.
//
// "default" is excluded because it is the menu's own sentinel rather than a
// model id, and the one value that must never be written as one. Caller holds
// c.mu.
func (c *conversation) modelNamedOutsideMenu(id, value string) bool {
	return id == "model" && c.agent.AI == "claude" && value != "" && value != "default"
}

// nameForNextSession shows a model the running session refused as the one the
// chat starts on next, and says so. Caller holds c.mu.
func (c *conversation) nameForNextSession(value string, refused error) {
	i := slices.IndexFunc(c.session.Options, func(o api.ChatOption) bool { return o.ID == "model" })
	if i < 0 {
		return
	}
	tool := ToolNames[c.agent.AI]
	running := c.runningModelName()
	c.session.Options[i].Value = value
	c.refreshModelMenu()
	c.session.ContextUsed, c.session.ContextSize = 0, 0
	c.refreshWindowOption()
	c.add("notice", c.lastTurn()).Text = fmt.Sprintf(
		"%s won't switch to %q while this session is running, which stays on %s: %s. The choice is saved, and this chat starts on it next time (clear the chat to start one now). "+
			"The installed %s or this account may not offer that model: if it fails then too, pick another below.",
		tool, value, running, strings.TrimSuffix(refusalReason(refused), "."), tool)
	c.markSession()
	c.flush(false)
}

// modelMenuSetting is where a tool's remembered model menu is stored, and
// whether it has one at all. Codex's, like Cursor's, is the daemon's to
// remember (SettingCodexModelChoices), with each model's efforts.
func modelMenuSetting(ai string) (string, bool) {
	switch ai {
	case "claude":
		return state.SettingClaudeModelChoices, true
	case "opencode":
		return state.SettingOpenCodeModelChoices, true
	case "cursor":
		return state.SettingCursorModelChoices, true
	case "gemini":
		return state.SettingGeminiModelChoices, true
	case "copilot":
		return state.SettingCopilotModelChoices, true
	case "codex":
		return state.SettingCodexModelChoices, true
	}
	return "", false
}

// modelFromRememberedMenu builds the "model" option from the menu the agent's
// own tool last advertised, for an agent whose session hasn't started yet,
// as the user changed it for Claude (state.ClaudeMenu).
// It's only ever a menu that really arrived (rememberChoices, or `opencode
// models` for OpenCode), with the models the user added the one addition;
// nothing else here invents a model. Caller holds c.mu.
func (c *conversation) modelFromRememberedMenu(id string) (api.ChatOption, bool) {
	key, ok := modelMenuSetting(c.agent.AI)
	if id != "model" || !ok {
		return api.ChatOption{}, false
	}
	raw, err := c.m.Store.Setting(context.Background(), key)
	if err != nil || raw == "" {
		return api.ChatOption{}, false
	}
	var choices []api.ChatOptionChoice
	if err := json.Unmarshal([]byte(raw), &choices); err != nil || len(choices) == 0 {
		return api.ChatOption{}, false
	}
	// A lead's chat, and an agent made before any default was chosen, store no
	// preference at all — not even AgentBox's own "opus[1m]" alias. Showing
	// that as an empty value would leave the composer's button blank; "default"
	// is what an untouched session actually reports (see the live probe in
	// D45), so that's the honest stand-in until a session has really started.
	value := c.storedOption("model")
	if value == "" && slices.ContainsFunc(choices, func(ch api.ChatOptionChoice) bool { return ch.Value == "default" }) {
		value = "default"
	}
	if c.agent.AI == "claude" {
		// The models added in Settings → Models go on top of the remembered
		// menu and the hidden ones off it, same as once a session runs
		// (setOptions). The other tools keep their own menus, untouched.
		c.models = choices
		choices = c.modelMenu(value)
	}
	return api.ChatOption{
		ID: "model", Name: "Model", Description: "AI model to use",
		Category: "model", Type: "select", Value: value, Choices: choices,
	}, true
}

// Clear removes the conversation and ends its session: the next message starts
// a new one. Chosen settings stay.
func (m *Manager) Clear(a state.Agent) error {
	c, err := m.conversation(a)
	if err != nil {
		return err
	}
	defer c.mu.Unlock()
	c.stopAdapter()
	// Dropped once the items are gone: refused, the clear leaves the
	// conversation as it was, with what it has waiting to be stored.
	c.writing.Lock()
	err = m.Store.ClearChat(context.Background(), a.Project, a.Name)
	if err == nil {
		c.dropBehind()
	}
	c.writing.Unlock()
	if err != nil {
		return err
	}
	c.loseRuns("the conversation was cleared before it finished", true)
	m.removeImages(a.Project, a.Name)
	c.items, c.byID = nil, map[string]*api.ChatItem{}
	c.dirty, c.unsaved, c.appends = map[string]bool{}, map[string]bool{}, nil
	c.turn, c.tools, c.plan, c.open, c.openMessage = nil, map[string]*api.ChatItem{}, nil, nil, ""
	c.measure(meter.Event{Kind: meter.TurnEnd})
	c.streams = nil
	c.queued, c.outbox, c.compaction = nil, nil, nil
	c.clearLimit()
	c.stopCacheClock()
	c.stored.SessionID, c.stored.Handoff = "", ""
	c.session.TurnStartedAt, c.session.ContextUsed, c.session.ContextSize = nil, 0, 0
	c.session.Commands = []api.ChatCommand{}
	if c.stored.NextTool != "" {
		// Nothing left to carry over: the tool chosen for the next message is
		// simply the one the chat runs now.
		c.applyTool(c.stored.NextTool)
		c.saveStored()
	}
	c.emit(api.ChatEvent{Cleared: true})
	c.markSession()
	c.flush(true)
	return nil
}

// Stop ends an agent's chat session, if it has one, saying why to a running turn.
func (m *Manager) Stop(ref, reason string) {
	c := m.existing(ref)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loseOutbox(reason + ".")
	c.clearLimit()
	c.dropResume()
	if t := c.turn; t != nil {
		t.cancelled = true
		c.finishTurn(t, nil, errors.New(reason))
	}
	c.stopAdapter()
	c.flush(true)
}

// Forget stops an agent's session and drops its conversation from memory, for
// an agent being destroyed. Its stored items go with the agent.
func (m *Manager) Forget(ref string) {
	c := m.existing(ref)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gone = true
	c.writing.Lock()
	c.dropBehind()
	c.writing.Unlock()
	c.outbox = nil // the agent is going, and its conversation with it
	c.loseRuns("the chat session was deleted before it ran", false)
	c.cancelResume()
	c.stopCacheClock()
	if t := c.turn; t != nil {
		t.cancelled = true
		c.finishTurn(t, nil, errors.New("the agent was destroyed"))
	}
	c.stopAdapter()
	c.flush(false)
	// Gone from the map only now, with the number of its last event: what
	// asks for the ref meanwhile waits for this, and then makes the new one
	// (conversation). One more than that is the gap.
	m.mu.Lock()
	if m.convs[ref] == c {
		delete(m.convs, ref)
	}
	if m.forgot == nil {
		m.forgot = map[string]int64{}
	}
	m.forgot[ref] = c.seq + 1
	m.mu.Unlock()
}

// firstSeq is where a new conversation of ref numbers its events from: past
// the one Forget dropped, and past every daemon's before this one (epoch).
// m.mu is held.
func (m *Manager) firstSeq(ref string) int64 {
	if m.epoch == 0 {
		m.epoch = time.Now().UnixMicro()
	}
	return max(m.forgot[ref], m.epoch)
}

// State is the state of an agent's chat session, or "" if it hasn't chatted
// since the daemon started.
// AgentFor is the agent record a conversation would start its AI tool with.
func (m *Manager) AgentFor(ref string) state.Agent {
	c := m.existing(ref)
	if c == nil {
		return state.Agent{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.agent
}

func (m *Manager) State(ref string) string {
	c := m.existing(ref)
	if c == nil {
		return ""
	}
	if l, ok := c.listingNow(); ok {
		return l.state
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session.State
}

// Close ends every session and stores what hasn't been, for the daemon's shutdown.
func (m *Manager) Close() {
	// The turns this stops are AgentBox's doing, not the chats': they stay
	// recorded as running, for the next daemon to carry on (restart.go).
	m.closing.Store(true)
	m.mu.Lock()
	if m.closedCh == nil {
		m.closedCh = make(chan struct{})
	}
	select {
	case <-m.closedCh:
	default:
		close(m.closedCh)
	}
	convs := slices.Collect(maps.Values(m.convs))
	m.mu.Unlock()
	// Pool agents' adapters go on without AgentBox: let go of first, and
	// what they had handed over read to the end, off the lock that reading
	// takes (adopt.go).
	detached := map[*conversation]bool{}
	for _, c := range convs {
		if c.detach() {
			detached[c] = true
		}
	}
	var wg sync.WaitGroup
	for _, c := range convs {
		if detached[c] {
			c.mu.Lock()
			if t := c.turn; t != nil {
				// It goes on without AgentBox: what it took so far is this
				// daemon's to say, the rest the next one's (Adopt).
				c.timeTurn(t, state.TimingDetached, time.Now())
			}
			c.loseOutbox("AgentBox stopped.")
			c.cancelResume()
			c.stopCacheClock()
			c.adapter = nil
			c.flush(true)
			c.mu.Unlock()
			continue
		}
		c.mu.Lock()
		c.loseOutbox("AgentBox stopped.")
		c.cancelResume()
		c.stopCacheClock()
		if t := c.turn; t != nil {
			t.cancelled = true
			c.finishTurn(t, nil, errors.New("AgentBox stopped"))
		}
		if ad := c.adapter; ad != nil && ad.proc != nil {
			wg.Go(ad.proc.Stop)
		}
		c.stopAdapter()
		c.flush(true)
		c.mu.Unlock()
	}
	wg.Wait()
}

// Wait waits for every adapter's goroutine to end. Close doesn't: an adapter
// still launching when it is called has no process yet to stop, and finishes
// its launch — which can write to the agent's worktree, its tools, its HOME —
// before it finds it was stopped and goes. A test waits for that before its
// directories are removed.
func (m *Manager) Wait() { m.background.Wait() }

// conversation is one agent's chat. Everything in it is guarded by mu.
type conversation struct {
	// streams hold back, per open message, the end of its streamed text that
	// could still turn into a secret's value (mask.go).
	streams map[string]*redact.Stream
	// awaitingAdopt is a conversation whose adapter runs on in a pool
	// agent's runner, which the daemon is reattaching to (adopt.go): what an
	// earlier daemon left open stays so until it has, or has given up.
	awaitingAdopt bool
	// listing is what an agent listing reads of it while mu is held
	// (listing.go), kept at every flush.
	listing atomic.Pointer[listing]
	// nextID is the ID the next item added gets, "" for a new one: the one
	// its sender gave the message (once.go).
	nextID string

	m     *Manager
	agent state.Agent

	mu     sync.Mutex
	loaded bool
	usedAt time.Time // when it was last read or changed, for Unload
	seq    int64
	// finished closes once the last turn's Finished call has returned: the
	// next one waits for it, so the daemon hears an agent's turns end in the
	// order they did, though each is told from a goroutine of its own.
	finished chan struct{}
	// awaiting is the last turn's end while it waits on background work the
	// session wakes on: reported again, finished, should that work end
	// without waking it (awaitedEnded).
	awaiting *TurnEnd
	items    []*api.ChatItem
	byID     map[string]*api.ChatItem
	session  api.ChatSession
	stored   state.Chat
	// models is Claude Code's model menu as its adapter last advertised it,
	// before the user's changes to it (claudemenu.go).
	models []api.ChatOptionChoice
	// asked are the added models its session was asked to list as it started.
	asked   []state.AddedClaudeModel
	adapter *adapter // nil while no adapter runs
	turn    *turn    // the running turn
	gone    bool     // the agent was destroyed: nothing more is stored
	// desktopAt is when the AI tool last used the agent's desktop (desktop.go).
	desktopAt time.Time
	// goal is the AI tool's own goal as this chat last knew it (goal.go),
	// read from the daemon once (goalRead); goalEcho is the message id of the
	// tool's "Goal set" line being left out for the goal row.
	goal     *api.AgentGoal
	goalRead bool
	echoID   string
	// goalOut are goal changes not yet told to the daemon (GoalChanged), in
	// the order they happened; goalSending is whether a sender is telling
	// them, one at a time, so a quick set then met can't arrive met first.
	goalOut     []api.AgentGoal
	goalSending bool
	// queued holds notices that arrived mid-turn, or during a rollover;
	// finishTurn and rollover deliver them.
	queued []queuedNotice
	// missed says the next events leave a gap, for every client to read the
	// conversation again (quietrun.go, showHeld).
	missed bool
	// runsShown is Attention.RunsShown.
	runsShown int
	// permissionsTold is when a lead's model was last told about the
	// permission requests its agents' cards show (permissionNote).
	permissionsTold time.Time
	// rolling says a hidden prompt is running on the session: it is being
	// consolidated into the project's memory and replaced (rollover.go), or
	// asked to distil the project's events into memories and kept
	// (hidden.go). Notices wait for it, as they wait for a running turn.
	rolling bool
	// holding says the hidden prompt running is a keepalive (hidden.go):
	// messages the user sends wait in the outbox for it to answer, and
	// settleRolling starts their turn.
	holding bool
	// compaction is the running compaction's card (rollover.go). While it is
	// set, messages the user sends are held for the fresh session.
	compaction *api.ChatItem
	// windowRestart says the context window changed since the adapter
	// started, so the next turn restarts it (window.go).
	windowRestart bool
	// thinkingRestart says the model moved to or from one that takes
	// adaptive thinking since the adapter started, so the next turn
	// restarts it (restartIfThinkingMoved).
	thinkingRestart bool
	// toolsRestart says the chat's MCP servers changed since the adapter
	// started, so the next turn restarts it (tools.go).
	toolsRestart bool
	// accountRestart says the agent moved to another Claude Code account
	// since the adapter started, so the next turn restarts it (account.go).
	accountRestart bool
	// versionRestart says the agent's machine got a newer version of the
	// tool since the adapter started, so the next turn restarts it on that
	// (ToolUpdated).
	versionRestart bool
	// switching says the compaction running is a tool switch's, so its
	// rollover hands the chat to the chosen tool (runner.go).
	switching bool
	// capture, while a hidden prompt runs, collects what the session says
	// instead of the conversation collecting it.
	capture *strings.Builder
	// outbox holds messages somebody sent mid-turn, oldest first, until the AI
	// tool has them. drainOutbox empties it; draining says that it's running.
	outbox   []*outgoing
	draining bool
	// heldResume is a turn to carry on after AgentBox restarted, held until
	// the agent's machine can start (HoldResume, restart.go).
	heldResume *state.RunningTurn
	// errorNote tells the model that the turn before ended in an error, for
	// its next prompt to carry (turnerror.go); "" for none.
	errorNote string
	// taskSettled says the agent's task, kept until its AI tool has it, is
	// handed over or was never kept: no prompt need look for it (tasks.go).
	taskSettled bool
	// resumeTimer is the pending "carry on once the usage limit resets"
	// wake-up, resumeGen names it so a timer that fires late does nothing, and
	// resumeTry counts the waits this stretch of limit has already had. See
	// planResume in limit.go: none of it outlives the daemon.
	resumeTimer Timer
	resumeGen   int64
	resumeTry   int
	// limitedAt is since when the chat waits on a usage limit, for its timing.
	limitedAt time.Time
	// asleep says the adapter was stopped because the chat sat idle: the
	// session reads as ready, and the next turn resumes it (idle.go).
	// idleTimer is the wait before that, idleGen names it, and activeAt is
	// when the session last changed, which the wait is counted from.
	asleep bool
	// contextAt is when the AI tool said session.ContextUsed (ContextFill.At).
	contextAt time.Time
	sleptOn   string // the account the adapter that slept ran on (runsOn)
	idleTimer Timer
	idleGen   int64
	activeAt  time.Time
	// cacheTimer is the pending "the prompt cache has expired" wake-up of an
	// idle chat, and cacheGen names the stretch of idle it belongs to, so one
	// that fires after the session was used again does nothing
	// (idlecompact.go).
	cacheTimer Timer
	cacheGen   uint64
	// idleCompacted says the session was compacted since its last turn,
	// by AgentBox or by its tool, so this idle spell compacts no more.
	idleCompacted bool

	// The running turn's open text item, tool calls, plan and unanswered permission requests.
	open        *api.ChatItem
	openMessage string
	tools       map[string]*api.ChatItem
	plan        *api.ChatItem
	pending     map[string]func(result any, err error)

	// Changes flush hasn't published or stored yet.
	appends      []api.ChatAppend
	dirty        map[string]bool // items to publish whole
	sessionDirty bool
	unsaved      map[string]bool
	lastSave     time.Time
	timer        *time.Timer

	// behind is what queueUnsaved took and the store doesn't have yet, by
	// item: waiting for writing, being written, or waiting for a retry.
	// writing is held by one writer at a time: the store sees the snapshots
	// in the order they were taken, the newest of an item last.
	behindMu sync.Mutex
	behind   map[string]*state.ChatItem
	writing  sync.Mutex
	// saveFails counts the retries since a save last left nothing waiting,
	// and retry is the wait before the next one (saveDone).
	saveFails int
	retry     *time.Timer
}

// queuedNotice is something that arrived while a turn was running.
type queuedNotice struct {
	text string
	opts NoticeOptions
}

// outgoing is a message sent mid-turn, waiting for the AI tool. turn is the one
// it was sent during, which is the one it may still join.
type outgoing struct {
	item string // its "aside" item in the conversation
	text string
	sent attached
	turn *turn
	// command is a command for the tool (isCommand): it never joins a running
	// turn, and goes in as a turn of its own, alone.
	command bool
	// sending says the AI tool is being handed it right now (drainOutbox's
	// steer call, made without the lock). From then on it can't be edited or
	// withdrawn: the model may already be reading it.
	sending bool
}

// waits is what o's delivery says while it waits for the running turn to end.
func (o *outgoing) waits() string {
	if o.command {
		return api.ChatAsideQueued
	}
	return api.ChatAsideDeferred
}

type turn struct {
	id        string // the user message's
	text      string
	sent      attached
	cancelled bool
	// deferred means a message sent during this turn couldn't join it, so no
	// later one may either: they'd reach the tool out of the order they were sent.
	deferred  bool
	steeredAt time.Time // when it was last given a message, for steerGrace
	// startedAt is when the turn began, for generationMS's fallback: a turn
	// whose adapter never streamed text (an error, a tool-only turn) is timed
	// from here to when its prompt call answers.
	startedAt time.Time
	// firstOutputAt and lastOutputAt bracket the assistant text this turn
	// streamed, for generationMS's own measure of how long it took to
	// generate: ACP's own messages carry no timing, so this is this turn's
	// own clock on them as they arrive.
	firstOutputAt, lastOutputAt time.Time
	// generated is how long the turn's model has spent generating, tools and
	// permissions left out, for the average TPS (D83): the time from each
	// point the model was asked — the turn's start, a tool's result — or last
	// streamed, to what it streams next. ACP carries no timing of its own,
	// and claude-agent-acp doesn't pass the SDK's API time on. genFrom is
	// where the next stretch starts, zero while a tool runs or a permission
	// waits, when the model isn't generating. Only the main loop's own
	// stream counts: a subagent is another session, on its own model.
	generated time.Duration
	genFrom   time.Time
	// The rest of its timing (timing.go): promptAt is when its prompt went
	// to the tool, zero until it has; askedAt when the model was last asked
	// and hasn't streamed since, what the wait for its first token runs
	// from; modelCalls the requests it answered, firstToken the first
	// one's wait and ttft every one's together. clocks time the main
	// loop's tool calls still running, and toolSpans are when the ones that
	// ended ran.
	promptAt, askedAt time.Time
	modelCalls        int
	firstToken, ttft  time.Duration
	clocks            map[string]*toolClock
	toolSpans         []span
	// And what it waited for (parts.go): model is when the model worked and
	// lulls when it streamed nothing for long; perms when the turn waited on
	// a permission request, permFrom since when it does now and permFor on
	// what; others what the daemon told of; left the calls that went on in
	// the background, by call id. on is the adapter it runs on. resumedAt,
	// for an adopted turn, is where the time an earlier daemon recorded ends.
	model    []span
	lulls    []lull
	perms    []span
	permFrom time.Time
	permFor  string
	others   []*wait
	left     map[string]bool
	// carried is the calls an adopted turn had running already (carryCall).
	carried   map[string]bool
	on        *adapter
	resumedAt time.Time
	// progressAt is when the adapter last sent anything while this turn ran,
	// or the turn began, or somebody last answered it: the clock the daemon's
	// stall watch reads (Progress).
	progressAt time.Time
	// resumes is how many times AgentBox's restarts have carried this turn's
	// work on, counting this one (restart.go).
	resumes int
	// woken is a turn the session started by itself, with no prompt of
	// AgentBox's to answer (background.go).
	woken bool
	// adopted is a turn an earlier daemon prompted, carried on by this one
	// on the adapter it reattached to (adopt.go): the answer to that prompt
	// ends it, as an orphan of this daemon's connection.
	adopted bool
	// subagents is whether the turn started any subagent (subagents.go).
	subagents bool
	// compactedAt is when a compaction in this turn ended with nothing from
	// the model since, zero otherwise; carryOn is set on a turn AgentBox
	// stopped for going silent, and is how to go on with it (silent.go).
	compactedAt time.Time
	carryOn     *carryOn
	carries     int // how many stuck turns before it this one carries on
	// run is the scheduled run the turn does, when it may end without a word
	// (quietrun.go); nil for any other turn.
	run *heldRun
}

// streamed adds the stretch the model has been generating until now, when it
// streamed something of its own: text, a thought, a tool call it is writing.
func (t *turn) streamed(now time.Time) {
	if !t.genFrom.IsZero() && now.After(t.genFrom) {
		t.generated += now.Sub(t.genFrom)
		t.generatedSpan(t.genFrom, now, !t.askedAt.IsZero())
	}
	t.genFrom = now
	if !t.askedAt.IsZero() {
		// The first thing it streamed since it was asked.
		wait := max(now.Sub(t.askedAt), 0)
		if t.modelCalls == 0 {
			t.firstToken = wait
		}
		t.ttft += wait
		t.modelCalls++
		t.askedAt = time.Time{}
	}
}

// asked starts a stretch: the model was given something to answer.
func (t *turn) asked(now time.Time) { t.genFrom, t.askedAt = now, now }

// waits ends one without counting it: the model handed over to a tool or a
// permission, at whatever it last streamed.
func (t *turn) waits() { t.genFrom, t.askedAt = time.Time{}, time.Time{} }

// toolUpdate times a main-loop tool_call or tool_call_update. A call the
// model is writing streams its title and input, from the tool_call that
// opens it (claude-agent-acp sends it as the call starts and refines it as
// its input streams); in_progress is the tool running, and its progress
// beats and output say nothing of the model; a result asks the model again.
// With calls in parallel the last result is the one that counts, since
// each one starts the stretch over.
func (t *turn) toolUpdate(u acp.SessionUpdate, now time.Time) {
	if t.left[u.ToolCallID] {
		return // it runs in the background: the model waits on it no more
	}
	switch toolPhase(u) {
	case toolDone:
		t.asked(now)
	case toolRunning:
		if u.SessionUpdate == "tool_call" {
			t.streamed(now) // codex-acp opens a call as it runs it
		}
		t.waits()
	case toolWriting:
		t.streamed(now)
	}
}

// generationMS is how long a turn took to generate: from its first to its
// last streamed assistant chunk, when it streamed any, or from when it
// started to now otherwise.
func generationMS(t *turn) int64 {
	if !t.firstOutputAt.IsZero() && t.lastOutputAt.After(t.firstOutputAt) {
		return t.lastOutputAt.Sub(t.firstOutputAt).Milliseconds()
	}
	if !t.startedAt.IsZero() {
		return time.Since(t.startedAt).Milliseconds()
	}
	return 0
}

type adapter struct {
	proc *Process
	// quiet says the session was started as a quiet lead's, with the brief
	// and the tool for it (quiet.go). Set before anything launches.
	quiet bool
	conn  *acp.Conn
	// given is the process to run on instead of launching one: one an
	// earlier daemon started (Manager.Adopt).
	given *Process
	// detaching is set once Close let its process go on without this daemon
	// (Process.Detach): what it handed over is still read, and nothing about
	// its end is the chat's to report.
	detaching bool
	sessionID string
	started   chan struct{} // closed once the session is ready, or failed to start
	steps     []startStep   // what starting it went through (silent.go)
	ready     bool
	steering  bool   // it takes a message into a running turn, per acp.MethodSessionSteer
	images    bool   // it takes images in a prompt, per promptCapabilities.image
	embedded  bool   // it takes resource blocks in a prompt, per promptCapabilities.embeddedContext
	resumable bool   // it can resume a session (session/resume or session/load)
	timers    bool   // its tool armed a timer in its own process, so it never sleeps (idle.go)
	err       error  // why it didn't start
	replaying bool   // a loaded session replays history that's already here
	spend     spend  // what it has cost, for the token ledger (tokens.go)
	window    int64  // the compact window it was started with, 0 for the whole (window.go)
	thinking  bool   // it was started asking for adaptive thinking (acp.ClaudeSessionMeta)
	sizeOf    string // the model and window last remembered from its usage_update
	lostTurn  bool   // a turn's prompt failed because its output closed: it exited mid-turn
	// cutAt is when a turn ended the way one cut off does: "cancelled" when
	// nobody cancelled it, or with tool calls still running. An adapter whose
	// stdin is gone (its exec stream broke) can answer the prompt like that
	// and then exit 0; the turn reads as over, but it stopped mid-work.
	cutAt time.Time
	// replayed is when a loaded session's replay last said anything, and
	// replayTail that it may still be going on after awaitReplay stopped
	// waiting for it (repeatsHistory).
	replayed   time.Time
	replayTail bool
	// models is what the store knew of Claude model windows when it started,
	// and what its own results have said since: the model's whole window the
	// context ring measures against (contextSize).
	models state.ClaudeWindows
	// account is the Claude Code account it was started with. A session keeps
	// its token until it restarts, while c.agent follows the store (a
	// project's chat moves with its project's account), so what the session
	// reports about its account is filed under this one (sessionAgent).
	account string
	// login is the account its tool signs in with, whichever tool it is
	// (runsOn), as it was when it started: what AccountChanged compares.
	login string
	// subagents are the subagent sessions it announced, by session id
	// (subagents.go).
	subagents map[string]*subagent
	// tried is the value each setting was last sent while the session was
	// being set up (applyChoices).
	tried map[string]string
	// tasks are its background commands and monitors, by async task id, and
	// woke what of them ended since the last turn began (background.go).
	tasks map[string]*bgTask
	// compactions is the adapter's own compactions, by call ID: the cards of
	// the ones it started with no turn running, which head none (compact.go).
	compactions map[string]*api.ChatItem
	woke        []string
}

// sessionAgent is the agent as its running session knows it: with the Claude
// Code account the session was started with, which is the token it is really
// using, rather than one the agent has been moved to since.
func (c *conversation) sessionAgent(ad *adapter) state.Agent {
	a := c.agent
	if ad != nil {
		a.ClaudeAccount = ad.account
	}
	return a
}

func (c *conversation) load() error {
	if c.loaded {
		return nil
	}
	ctx := context.Background()
	rows, err := c.m.Store.ChatItems(ctx, c.agent.Project, c.agent.Name)
	if err != nil {
		return err
	}
	stored, err := c.m.Store.Chat(ctx, c.agent.Project, c.agent.Name)
	if err != nil {
		return err
	}
	for _, row := range rows {
		it := &api.ChatItem{}
		if json.Unmarshal(row.Data, it) != nil || it.ID == "" {
			continue
		}
		c.items = append(c.items, it)
		c.byID[it.ID] = it
	}
	c.stored = stored
	// A chat that has never run starts on the installation's default tool
	// (agent.LeadChoice): kept as its own from here, so changing the default
	// later doesn't move a conversation once it has begun.
	if c.agent.IsLead() && c.stored.Tool == "" && c.stored.SessionID == "" && c.agent.AI != "" {
		c.stored.Tool = c.agent.AI
	}
	c.loaded = true
	// Agents' requests already in the chat were shown before this daemon
	// started, and are settled below: only new ones are worth telling.
	c.permissionsTold = time.Now()
	if c.agent.AI == "claude" && c.stored.Options["model"] != "" {
		// A model stored as "opus[1m]" before the window was a choice of its
		// own reads as "opus" now, compacting where it always did (D91).
		w, _ := c.windows()
		c.stored.Options["model"] = w.NormalizeClaudeModel(c.stored.Options["model"])
	}
	// Before any session has run, the composer still needs the one setting
	// worth choosing ahead of the first message: the model. Seed it from the
	// menu a Claude Code adapter last advertised, so choosing it here is the
	// same menu, in the same place, as choosing it mid-conversation — not a
	// separate control that only sometimes exists.
	// The context window goes beside it, from the stored model, with or
	// without a remembered menu.
	if c.session.State == api.ChatOff {
		c.rememberedImageSupport()
		if option, ok := c.modelFromRememberedMenu("model"); ok {
			c.session.Options = []api.ChatOption{option}
		}
		c.refreshWindowOption()
	}
	if c.m.expectsAdoption(c.agent.Ref()) {
		// Its adapter runs on in its runner, and a daemon starting is
		// reattaching to it (adopt.go): what it left open is still open.
		c.awaitingAdopt = true
	} else {
		c.settle()
	}
	c.flush(true)
	return nil
}

// settle ends what a previous daemon left running: its session is gone.
func (c *conversation) settle() {
	var unfinished *api.ChatItem
	var turns []string
	lost := false
	for _, it := range c.items {
		changed := false
		switch {
		case it.Kind == "user" && it.Result == nil:
			unfinished = it
			turns = append(turns, it.ID)
			it.Result = &api.ChatTurnResult{State: "failed", EndedAt: it.UpdatedAt}
			changed = true
		case it.Streaming:
			it.Streaming = false
			changed = true
		case it.Tool != nil && (it.Tool.Status == "pending" || it.Tool.Status == "in_progress"):
			it.Tool.Status = "stopped"
			changed = true
		case it.Permission != nil && it.Permission.Outcome == "":
			it.Permission.Outcome = "cancelled"
			changed = true
		case it.AgentPermission != nil && it.AgentPermission.Permission.Outcome == "":
			// The agent's request went with the session that asked it.
			it.AgentPermission.Permission.Outcome = "cancelled"
			changed = true
		case it.Subagent != nil && it.Subagent.State == subagentRunning:
			it.Subagent.State = subagentStopped
			changed = true
		case it.Compaction != nil && it.Compaction.State == api.ChatCompactionRunning:
			it.Compaction.State = api.ChatCompactionFailed
			it.Compaction.Error = "AgentBox stopped while it ran"
			it.Text = "The session couldn't be replaced; AgentBox stopped first."
			changed = true
		case it.Status != nil && it.Status.State == api.ChatStatusAnswering:
			it.Status.State = api.ChatStatusFailed
			it.Status.Error = "AgentBox stopped before it answered"
			changed = true
		case it.Status != nil && it.Status.SentItem == statusSending:
			it.Status.SentItem = ""
			changed = true
		case it.Kind == "aside" && it.Delivery != api.ChatAsideSent && it.Delivery != api.ChatAsideLost:
			// The outbox only ever lived in memory, so a message still waiting
			// when the daemon stopped has nowhere to go now. Say so rather than
			// leave it looking delivered.
			it.Delivery = api.ChatAsideLost
			lost = true
			changed = true
		}
		if changed {
			c.unsaved[it.ID] = true
		}
	}
	for _, id := range turns {
		c.messageLast(id)
		c.settleRun(id)
	}
	if unfinished != nil {
		c.add("error", unfinished.ID).Text = "AgentBox stopped while this turn was running."
	}
	if lost {
		c.add("error", c.lastTurn()).Text = "AgentBox stopped before the messages above reached " + ToolNames[c.agent.AI] + "."
	}
}

func (c *conversation) startAdapter() *adapter {
	if c.adapter != nil {
		return c.adapter
	}
	if c.m.closing.Load() {
		// Close has stopped this chat's, or finds none to stop: a tool started
		// now, for a notice that came late say, would outlive AgentBox.
		ad := &adapter{started: make(chan struct{}), err: errStopped}
		close(ad.started)
		return ad
	}
	ad := &adapter{started: make(chan struct{}), tried: map[string]string{}, quiet: c.m.wantsQuiet(c.agent)}
	c.adapter = ad
	c.asleep = false
	c.session.Error = ""
	c.session.Detail = "Starting " + ToolNames[c.agent.AI]
	c.session.State = c.stateNow()
	c.markSession()
	c.m.background.Go(func() { c.run(ad) })
	return ad
}

// stopAdapter ends the adapter, if one runs. Its turn, if any, ends when the
// prompt fails.
func (c *conversation) stopAdapter() {
	ad := c.adapter
	if ad == nil {
		if c.asleep {
			// Stopped for good: off, not ready.
			c.asleep = false
			c.session.State = c.stateNow()
			c.markSession()
		}
		return
	}
	c.adapter = nil
	c.asleep = false
	c.cancelPending()
	c.stopSubagents(ad)
	if ad.proc != nil {
		go ad.proc.Stop()
	}
	c.session.Detail, c.session.Error = "", ""
	c.adapterGone(errAdapterStopped)
	c.session.State = c.stateNow()
	c.markSession()
}

func (c *conversation) stateNow() string {
	switch {
	case c.adapter == nil && c.session.Error != "":
		return api.ChatError
	case c.adapter == nil && c.asleep:
		// Its tool sleeps until the next turn wakes it: ready, as far as
		// anybody writing to it can tell (idle.go).
		return api.ChatReady
	case c.adapter == nil:
		return api.ChatOff
	case !c.adapter.ready:
		return api.ChatStarting
	case c.turn != nil && len(c.pending) > 0:
		return api.ChatWaiting
	case c.turn != nil:
		return api.ChatRunning
	default:
		return api.ChatReady
	}
}

// run starts an adapter and its session, then waits for the adapter to exit.
func (c *conversation) run(ad *adapter) {
	err := c.connect(ad)
	c.mu.Lock()
	// Until the session is ready, SetOption stores a choice and leaves sending
	// it to the setup, which may already be past it: the choice would show on
	// screen and never reach the tool. Whatever is still unsent goes now, and
	// the check is made under the same lock that marks the session ready, so
	// from then on SetOption sends it itself.
	for err == nil && c.adapter == ad {
		if _, _, ok := c.nextChoice(ad); !ok {
			break
		}
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
		c.applyChoices(ctx, ad)
		cancel()
		c.mu.Lock()
	}
	if err == nil && c.adapter != ad {
		err = errStopped
	}
	if took := ad.startTook(time.Now()); took != "" && !errors.Is(err, errStopped) {
		c.m.logf("chat %s: %s took %s", c.agent.Ref(), ToolNames[c.agent.AI], took)
	}
	if err != nil {
		ad.err = err
		close(ad.started)
		if c.adapter == ad {
			c.adapter = nil
			c.session.Detail, c.session.Error = "", err.Error()
			c.session.State = c.stateNow()
			c.markSession()
			c.m.logf("chat %s: %v", c.agent.Ref(), err)
		}
		c.flush(true)
		c.mu.Unlock()
		if ad.proc != nil {
			ad.proc.Stop()
			_ = ad.proc.Stdout.Close()
		}
		return
	}
	ad.ready = true
	close(ad.started)
	c.session.Detail = ""
	c.session.State = c.stateNow()
	c.markSession()
	c.watchIdle(ad)
	c.flush(true)
	c.mu.Unlock()

	<-ad.conn.Done()
	c.mu.Lock()
	detaching := ad.detaching
	c.mu.Unlock()
	if detaching {
		return // it runs on, for the next daemon (Close)
	}
	// Its output has ended; make sure the process has too.
	ad.proc.Stop()
	waitErr := ad.proc.Wait()
	_ = ad.proc.Stdout.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.adapter != ad {
		return // stopped on purpose
	}
	// Mid-turn whichever got here first: the prompt, failing on the closed
	// output, or this, before the prompt could.
	midTurn := ad.lostTurn || (c.turn != nil && !c.turn.cancelled) ||
		(!ad.cutAt.IsZero() && time.Since(ad.cutAt) < lostTurnGrace)
	c.adapter = nil
	c.cancelPending()
	msg := ToolNames[c.agent.AI] + " exited"
	if waitErr != nil {
		msg += " (" + waitErr.Error() + ")"
	}
	if line := failureLine(ad.proc.Stderr()); line != "" {
		msg += ": " + line
	}
	if why := killedWhy(ad.proc); why != "" {
		msg = ToolNames[c.agent.AI] + " was " + why
	}
	c.session.Detail, c.session.Error = "", msg
	c.adapterGone(errors.New(msg))
	c.session.State = c.stateNow()
	c.markSession()
	c.flush(true)
	c.m.logf("chat %s: %s", c.agent.Ref(), msg)
	if ad.proc.ExitCause != nil {
		// Killed, and by what, as far as the daemon knows: every time, so a
		// kill is never just "exit status 137" in the log.
		if cause := ad.proc.ExitCause(waitErr); cause != "" {
			c.m.logf("chat %s: its AI tool was killed: %s", c.agent.Ref(), cause)
		}
	}
	if midTurn && c.m.Lost != nil && !c.agent.IsLead() && !c.gone {
		agent := c.agent
		c.m.background.Go(func() { c.m.Lost(agent, msg) })
	}
}

// connect launches the adapter, then resumes the agent's session or starts a
// new one, with the settings you chose.
func (c *conversation) connect(ad *adapter) error {
	// Snapshot the agent under the lock: Start replaces c.agent on every call,
	// and this runs on the adapter's own goroutine.
	c.mu.Lock()
	a := c.agent
	model, window := c.launchSettings()
	ad.step("getting ready")
	ad.window = window
	ad.thinking = a.AI == "claude" && acp.ClaudeAdaptiveThinking(model)
	ad.models, _ = c.windows()
	ad.account = a.ClaudeAccount
	ad.login = runsOn(a)
	c.windowRestart = false
	c.thinkingRestart = false
	c.accountRestart = false
	c.versionRestart = false
	// It reads the MCP servers its configuration has now.
	c.toolsChanged(false)
	c.mu.Unlock()
	if c.m.ReadyLead != nil && a.IsLead() && !a.IsHome() && ad.given == nil {
		// Before the model below, which some tools keep in the same files.
		if err := c.m.ReadyLead(context.Background(), a); err != nil {
			return fmt.Errorf("writing the chat's brief: %w", err)
		}
	}
	tool := ToolNames[a.AI]
	status := func(detail string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.adapter == ad {
			c.session.Detail = detail
			ad.step(detail)
			c.markSession()
		}
	}
	// The model goes into the tool's own configuration first: it is read once,
	// when the adapter starts, so after that only set_config_option can move it
	// — and that refuses models this account's menu doesn't list (D46).
	if c.m.Prepare != nil && ad.given == nil {
		// Not for an adapter already running (adopt.go): it read its
		// configuration when it started.
		if err := c.m.Prepare(context.Background(), a, model, window); err != nil {
			c.m.logf("chat %s: preparing the model %q: %v", a.Ref(), model, err)
			// Said out loud, not just logged. A model that didn't reach the
			// tool means the session starts on something else, and an agent
			// answering on a model nobody chose is the failure this repo has
			// already been burned by. The session still starts: for a model
			// the menu does offer, set_config_option below applies it anyway.
			c.mu.Lock()
			c.add("notice", c.lastTurn()).Text = fmt.Sprintf(
				"AgentBox couldn't tell %s to start on %q (%v). If it isn't a model this account's menu lists, this session is running on something else — the model below says which.",
				tool, model, err)
			c.mu.Unlock()
		}
	}
	var proc *Process
	explain := func(err error) error {
		var rpcErr *acp.Error
		switch {
		case errors.As(err, &rpcErr) && rpcErr.Code == acp.CodeAuthRequired:
			return fmt.Errorf("%s has no login in this agent: %w (add one with agentbox auth %s)", tool, err, a.AI)
		case errors.Is(err, acp.ErrClosed):
			if line := failureLine(proc.Stderr()); line != "" {
				return fmt.Errorf("%w: %s%s", err, line, hint(proc.Stderr()))
			}
		}
		return err
	}

	// Incus' exec race can end the adapter before it answers anything, with
	// "Failed to retrieve PID of executing child process" on its stderr:
	// nothing ran, so it is launched again, the way WriteFile retries it.
	var init acp.InitializeResponse
	err := incus.RetryPIDFailure(context.Background(), func() error {
		if proc != nil {
			c.m.logf("chat %s: %s exited as it started (%s), starting it again", a.Ref(), tool, lastLine(proc.Stderr()))
			proc.Stop()
			_ = proc.Stdout.Close()
			proc = nil
		}
		launched := ad.given
		if launched == nil {
			var err error
			if launched, err = c.m.Launch(context.Background(), a, status); err != nil {
				return err
			}
		}
		proc = launched
		c.mu.Lock()
		ad.step("waiting for its first answer")
		ad.proc = proc
		if c.adapter != ad {
			c.mu.Unlock()
			return errStopped
		}
		if proc.Notice != "" {
			c.add("notice", c.lastTurn()).Text = proc.Notice
			c.flush(true)
		}
		ad.conn = acp.NewConnWith(proc.Stdout, proc.Stdin, handler{c: c, ad: ad}, acp.ConnOptions{
			FirstID: proc.FirstID,
			Orphan:  func(result json.RawMessage, err *acp.Error) { c.orphanAnswer(ad, result, err) },
		})
		c.mu.Unlock()
		if proc.Adopted {
			return nil // set up by the daemon that started it
		}
		ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
		defer cancel()
		init = acp.InitializeResponse{}
		if err := ad.conn.Call(ctx, acp.MethodInitialize, acp.InitializeRequest{
			ProtocolVersion: acp.ProtocolVersion,
			// Subagents as sessions of their own, each shown as a card (D86).
			// An adapter that doesn't know the capability ignores it.
			ClientCapabilities: acp.ClientCapabilities{Subagents: &struct{}{}, Meta: acp.SubagentSessionsMeta()},
			ClientInfo:         &acp.Implementation{Name: "agentbox", Title: "AgentBox", Version: c.m.Version},
		}, &init); err != nil {
			return explain(err)
		}
		if proc.Auth != nil {
			if err := ad.conn.Call(ctx, acp.MethodAuthenticate, proc.Auth, nil); err != nil {
				return explain(fmt.Errorf("signing %s in: %w", tool, err))
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if proc.Adopted {
		return c.adopted(ad)
	}
	c.mu.Lock()
	ad.step("opening the session")
	previous := c.stored.SessionID
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	// The agent's own configuration gives the tools their MCP servers, unless
	// the adapter runs where that configuration isn't (sessionMCP).
	mcp, cwd := sessionMCP(proc), sessionCwd(proc, a)
	var meta map[string]any
	if a.AI == "claude" {
		// Prompt suggestions off (nothing shows them), and Claude's thinking,
		// shown as thought items, for a model that takes adaptive thinking:
		// an older one would refuse every turn with it.
		// The models the user added are listed in the session's own menu.
		c.mu.Lock()
		c.asked = c.claudeMenu().Custom()
		meta = acp.ClaudeSessionMeta(model, claudeModels(c.asked)...)
		c.mu.Unlock()
	}
	var resp acp.SessionResponse
	var resumeErr error
	if previous != "" && proc.Moved {
		// Its sessions are kept on the machine it ran on before.
		resumeErr = errors.New("it runs on another machine now")
	} else if previous != "" {
		req := acp.ResumeSessionRequest{SessionID: previous, Cwd: cwd, McpServers: mcp, Meta: meta}
		switch caps := init.AgentCapabilities; {
		case caps.SessionCapabilities.Resume != nil:
			resumeErr = ad.conn.Call(ctx, acp.MethodSessionResume, req, &resp)
		case caps.LoadSession:
			c.setReplaying(ad, true)
			resumeErr = ad.conn.Call(ctx, acp.MethodSessionLoad, req, &resp)
			// Copilot's replay is waited out the same way: nothing it
			// says marks the end of one either.
			if resumeErr == nil && (c.agent.AI == "gemini" || c.agent.AI == "copilot") {
				c.awaitReplay(ctx, ad)
			}
			c.setReplaying(ad, false)
		default:
			resumeErr = errors.New("its adapter can't resume sessions")
		}
		resp.SessionID = previous
	}
	fresh := previous == "" || resumeErr != nil
	if fresh {
		resp = acp.SessionResponse{}
		if err := ad.conn.Call(ctx, acp.MethodSessionNew, acp.NewSessionRequest{Cwd: cwd, McpServers: mcp, Meta: meta}, &resp); err != nil {
			return explain(err)
		}
		if resp.SessionID == "" {
			return errors.New("the adapter started no session")
		}
	}

	c.mu.Lock()
	if c.adapter != ad {
		c.mu.Unlock()
		return errStopped
	}
	ad.sessionID = resp.SessionID
	ad.steering = init.Meta != nil && init.Meta.Steering != nil && init.Meta.Steering.Supported
	ad.images = init.AgentCapabilities.PromptCapabilities.Image
	ad.embedded = init.AgentCapabilities.PromptCapabilities.EmbeddedContext
	ad.resumable = init.AgentCapabilities.SessionCapabilities.Resume != nil || init.AgentCapabilities.LoadSession
	c.session.NoResume = !ad.resumable
	c.setImageSupport(ad.images)
	if resumeErr != nil && c.conversed() {
		if (c.turn != nil && c.turn.resumes > 0 || proc.Moved) && c.stored.Handoff == "" {
			// Carrying on a turn a restart cut short (restart.go), or a
			// conversation on another machine: a session that doesn't
			// remember it can't, unless it is told what it was.
			it := c.add("notice", c.lastTurn())
			c.stored.Handoff = c.handoffBefore(tool)
			it.Handoff = c.stored.Handoff
			it.Text = fmt.Sprintf("This is a new %s session: the earlier one couldn't be resumed (%v), so it is told the conversation above.", tool, explain(resumeErr))
		} else if c.stored.Handoff == "" {
			// With a handoff pending the first prompt carries the conversation,
			// so the new session does remember it: no notice.
			it := c.add("notice", c.lastTurn())
			it.Text = fmt.Sprintf("This is a new %s session, which doesn't remember the conversation above: the earlier session couldn't be resumed (%v).", tool, explain(resumeErr))
		}
	}
	if previous != "" && resumeErr == nil && resp.SessionID == previous && a.AI == "claude" {
		// Claude Code restores a resumed session's running cost, so the first
		// usage_update after a wake carries everything it cost before: what
		// the ledger booked then is already booked (tokens.go).
		ad.spend = spend{cost: c.stored.SessionCost, booked: c.stored.SessionCost}
	}
	// A session nobody has prompted has no transcript, so it can't be resumed:
	// its id is kept only once the first prompt goes out (prompt), and a stale
	// id it replaces is forgotten now.
	keep := resp.SessionID
	if fresh {
		keep = ""
	}
	if c.stored.SessionID != keep {
		c.stored.SessionID = keep
		c.stored.SessionCost = 0
		if err := c.m.Store.SaveChat(context.Background(), a.Project, a.Name, c.stored); err != nil {
			c.m.logf("chat %s: saving the session: %v", a.Ref(), err)
		}
	}
	if info := init.AgentInfo; info != nil {
		c.session.Adapter = strings.TrimSpace(cmp(info.Title, info.Name) + " " + info.Version)
	}
	c.setOptions(toOptions(resp.ConfigOptions))
	c.markSession()
	c.mu.Unlock()
	c.rememberChoices()
	c.applyChoices(ctx, ad)
	return nil
}

// applyChoices sends the settings you chose to a session being set up, one at
// a time: changing the model can change the choices of another setting, like
// the effort. It reads what is wanted afresh before each one, so a choice made
// while it runs is sent too.
func (c *conversation) applyChoices(ctx context.Context, ad *adapter) {
	for {
		c.mu.Lock()
		option, value, ok := c.nextChoice(ad)
		if ok {
			ad.tried[option.ID] = value
		}
		a, sessionID := c.agent, ad.sessionID
		c.mu.Unlock()
		if !ok {
			return
		}
		var out acp.SetConfigOptionResponse
		if err := ad.conn.Call(ctx, acp.MethodSetConfigOption, setRequest(sessionID, option, value), &out); err != nil {
			c.m.logf("chat %s: setting %s to %s: %v", a.Ref(), option.ID, value, err)
			if option.ID == "model" {
				// Say so, loudly. Every other setting may fall back to the
				// tool's own default in silence, but a model that didn't
				// apply means the agent is quietly answering on something
				// else — agents ran weeks of turns on Sonnet this way, with
				// nothing on screen to show for it.
				c.mu.Lock()
				c.add("notice", c.lastTurn()).Text = fmt.Sprintf(
					"%s wouldn't set the model to %q, so this agent is running on %s instead. That model may not be one this account offers any more \u2014 pick another below.",
					ToolNames[a.AI], value, c.runningModelName())
				c.mu.Unlock()
			}
			continue
		}
		c.mu.Lock()
		if c.adapter == ad && out.ConfigOptions != nil {
			c.setOptions(toOptions(out.ConfigOptions))
			c.markSession()
		}
		c.mu.Unlock()
	}
}

// nextChoice is the first setting, in the tool's order, that a session being
// set up should still be sent: one whose wanted value it hasn't been sent
// already, so a value it refused isn't sent again. Caller holds c.mu.
func (c *conversation) nextChoice(ad *adapter) (api.ChatOption, string, bool) {
	if c.adapter != ad {
		return api.ChatOption{}, "", false
	}
	for _, o := range c.session.Options {
		option, value, ok := c.wanted(o.ID)
		if sent, done := ad.tried[o.ID]; ok && (!done || sent != value) {
			return option, value, true
		}
	}
	return api.ChatOption{}, "", false
}

func (c *conversation) setReplaying(ad *adapter, replaying bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ad.replaying = replaying
}

// How long a loaded Gemini CLI session must say nothing before its first
// prompt goes, and the longest awaitReplay waits for that.
const (
	replayQuiet = 300 * time.Millisecond
	replayMax   = 10 * time.Second
	// replayShortest is the shortest message repeatsHistory takes for a
	// replayed one, in bytes.
	replayShortest = 40
)

// awaitReplay waits out the history Gemini CLI replays after it has answered
// session/load, so that it is still taken for a replay rather than become
// part of the turn of the message that resumed the chat. Gemini CLI (0.64)
// gives the replay no end: loadSession answers once the first entry is out
// and streams the rest without waiting (streamHistory), and nothing it can be
// asked is answered after the last. So the first prompt waits until the
// adapter has said nothing for replayQuiet, and that silence doesn't end the
// replay: until the session says something new, what repeats the
// conversation is still taken for it (repeatsHistory), so a replay that
// stops for longer and goes on stays out of the turn too.
func (c *conversation) awaitReplay(ctx context.Context, ad *adapter) {
	deadline := time.Now().Add(replayMax)
	c.mu.Lock()
	ad.replayed = time.Now()
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		ad.replayTail = true
		c.mu.Unlock()
	}()
	for {
		c.mu.Lock()
		wait := time.Until(ad.replayed.Add(replayQuiet))
		c.mu.Unlock()
		if wait <= 0 || !time.Now().Before(deadline) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(min(wait, time.Until(deadline))):
		}
	}
}

// wanted returns the value a setting should get: the one you chose, or full
// access for an autonomous agent's permission mode. ok is false when it
// already has it, or (other than for "model", see below) the choice isn't
// offered anymore.
func (c *conversation) wanted(id string) (api.ChatOption, string, bool) {
	i := slices.IndexFunc(c.session.Options, func(o api.ChatOption) bool { return o.ID == id })
	if i < 0 {
		return api.ChatOption{}, "", false
	}
	option := c.session.Options[i]
	if id == state.ChatOptionContextWindow {
		return option, "", false // AgentBox's own, applied at launch (window.go)
	}
	value, ok := c.stored.Options[id]
	if option.Category == "mode" {
		value, ok = c.wantedMode(option) // plan.go
	}
	if !ok && id != "model" {
		// A lead's default in Settings, for a setting its composer never
		// chose. The model is left out: it is the lead's at launch already
		// (launchSettings), like the window; and plan is never a default
		// mode, only a toggle (plan.go).
		if v := c.storedOption(id); v != "" && v != planChoice(option) {
			value, ok = v, true
		}
	}
	if !ok || value == option.Value {
		return option, value, false
	}
	if option.ID == "model" && c.launchedAs(value) == option.Value {
		// Started as its "[1m]" variant for the window chosen for it
		// (launchSettings): switching to the plain name would take the long
		// window away again.
		return option, value, false
	}
	if option.ID == "model" {
		// The model is worth trying even when it isn't literally among this
		// account's choices: the adapter resolves a preference itself (see
		// resolveModelPreference in claude-agent-acp) — "opus[1m]" becomes
		// plain "opus" on an account with no 1M-context entry, the same way
		// it turns a human-typed alias like "opus" into a full model ID.
		// validValue still gates an explicit pick made through SetOption:
		// that's someone choosing from what's on screen, not a stored
		// preference reaching past what this account happens to offer.
		//
		// A model absent from option.Choices (Fable, at the time of writing)
		// isn't necessarily unusable by this account at all: confirmed live,
		// this account's raw /v1/messages inference and the bare `claude`
		// CLI's explicit --model override both run claude-fable-5-2 fine —
		// but Claude Code's own mid-session picker doesn't offer it (the
		// interactive /model list is the same four entries set_config_option
		// validates against and refuses anything outside). set_config_option
		// itself has no equivalent of --model's one-off override — but a
		// separate, launch-time resolver (settings.json's "model" key) does
		// reach Fable, and PrepareChatModel now writes that file before the
		// adapter starts, which is how such a model gets onto this list in the
		// first place. See D45 and D46.
		// So "some surface of this account accepts this model" is
		// never proof it belongs in *this* list; only what set_config_option
		// itself validates against does.
		return option, value, true
	}
	return option, value, validValue(option, value)
}

// prompt sends a turn's message once the session is ready, and ends the turn
// when the tool answers.
func (c *conversation) prompt(ad *adapter, t *turn) {
	<-ad.started
	c.mu.Lock()
	if c.turn != t {
		c.mu.Unlock()
		return
	}
	c.started(t)
	if ad.err != nil {
		err := ad.err
		if !errors.Is(err, errStopped) {
			err = fmt.Errorf("%s didn't start: %w", ToolNames[c.agent.AI], err)
			c.carryUndelivered(t)
		}
		c.finishTurn(t, nil, err)
		c.mu.Unlock()
		return
	}
	if t.cancelled {
		// Stopped just as the session became ready: don't send the prompt at all.
		c.finishTurn(t, &acp.PromptResponse{StopReason: "cancelled"}, nil)
		c.mu.Unlock()
		return
	}
	c.session.State = c.stateNow()
	c.markSession()
	sessionID, dir, text, sent, embed := ad.sessionID, c.m.imageDir(c.agent), t.text, t.sent, ad.embedded
	// A slash command runs only as the prompt's first word, so it goes as it
	// was typed, and what AgentBox has to say goes with the next turn instead.
	command := slashCommand(text)
	// A session started after a rollback or a fork hasn't seen the
	// conversation: its first prompt carries it (timeline.go).
	handoff := c.stored.Handoff
	// A new session has only ever read the brief it has now.
	resumed := c.stored.SessionID == sessionID
	if !resumed {
		// The first prompt of a new session: now it has a transcript to resume.
		c.stored.SessionID = sessionID
		c.stored.SessionCost = 0
		if err := c.m.Store.SaveChat(context.Background(), c.agent.Project, c.agent.Name, c.stored); err != nil {
			c.m.logf("chat %s: saving the session: %v", c.agent.Ref(), err)
		}
	}
	handsTask := false
	safe := func(text string) string {
		return steerSafe(c.agent.AI, text, func() map[string]bool { return c.m.skillNames(c.agent) })
	}
	text = safe(text)
	if !command {
		// Nor has one whose agent's task never reached it (tasks.go).
		text, handsTask = c.withTask(t, text, handoff)
		if handoff != "" {
			text = safe(handoff) + "\n\n---\n\n" + text
		}
		if note := c.permissionNote(); note != "" {
			text = note + "\n\n" + text
		}
		if note := c.toldNote(t); note != "" {
			text = note + "\n\n" + text
		}
		if resumed {
			if note := c.quietNote(t); note != "" {
				text = note + "\n\n" + text
			}
		}
	} else {
		handoff = "" // not carried, so not cleared once the prompt is answered
	}
	if note := c.errorNote; note != "" {
		c.errorNote = ""
		text = note + "\n\n" + text
	}
	if len(sent.images) > 0 && !ad.images {
		// Attached before this tool's adapter had ever said whether it reads
		// images, and it turned out not to: the text still goes, and the
		// pictures are said to be missing where you see it.
		c.add("notice", t.id).Text = fmt.Sprintf("%s's adapter doesn't take images, so the %d sent with this message didn't reach it.", ToolNames[c.agent.AI], len(sent.images))
		c.flush(true)
		sent.images = nil
		if text == "" && len(sent.files) == 0 {
			text = "[AgentBox: the user sent only images, which this tool can't read.]"
		}
	}
	// Read under the lock: conversation replaces c.agent on every call.
	a := c.agent
	now := time.Now()
	t.asked(now)
	if t.promptAt.IsZero() {
		t.promptAt = now
	}
	t.on = ad
	if handsTask {
		c.handTaskOver(a)
	}
	c.mu.Unlock()

	var res acp.PromptResponse
	ctx, span := trace.Start(context.Background(), "acp turn", "agent", a.Ref(), "tool", a.AI)
	err := ad.conn.Call(ctx, acp.MethodSessionPrompt, acp.PromptRequest{
		SessionID: sessionID,
		Prompt:    c.promptBlocks(dir, skillPrompt(a.AI, projectMentionText(text, c.m.projectRoots()), c.m.skillNames(a)), sent, embed),
	}, &res)
	span.Set("stopReason", res.StopReason)
	span.End(err)
	if errors.Is(err, acp.ErrClosed) {
		err = killedTurn(ad.proc, ToolNames[a.AI], err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ad.detaching {
		// AgentBox closed and let the adapter go on with this turn: the
		// daemon that reattaches to it hears its answer.
		return
	}
	// A turn that failed still spent what it spent before it did: its
	// response is empty, so what is booked is the cost alone.
	c.book(ad, state.TokensTurn, t.id, &res, generationMS(t), t.generated.Milliseconds())
	if err != nil {
		if errors.Is(err, acp.ErrClosed) && c.turn == t && !t.cancelled {
			ad.lostTurn = true
		}
		c.finishTurn(t, nil, err)
	} else {
		if handoff != "" && c.stored.Handoff == handoff {
			c.stored.Handoff = ""
			if err := c.m.Store.SaveChat(context.Background(), c.agent.Project, c.agent.Name, c.stored); err != nil {
				c.m.logf("chat %s: %v", c.agent.Ref(), err)
			}
		}
		c.finishTurn(t, &res, nil)
	}
}

// started takes ChatAsideStarting off the message heading t: the tool has
// started, or the turn is over without it. Caller holds c.mu.
func (c *conversation) started(t *turn) {
	if it := c.byID[t.id]; it != nil && it.Delivery == api.ChatAsideStarting {
		it.Delivery = ""
		c.touch(it)
	}
}

// carryUndelivered keeps the message of a turn whose tool never started for
// the next turn to send ahead of its own: an agent's task, sent as its first
// turn, would otherwise be lost to a failed start, and the next message
// ("carry on") reach a session that was never told it. It goes into the
// handoff, which is saved and cleared once a turn has carried it. Caller
// holds c.mu.
func (c *conversation) carryUndelivered(t *turn) {
	if strings.TrimSpace(t.text) == "" {
		return
	}
	note := "[AgentBox: this message was sent to you earlier, but " + ToolNames[c.agent.AI] +
		" failed to start and it never reached you. Act on it as if it had just arrived.]\n\n" + t.text
	if c.stored.Handoff != "" {
		note = c.stored.Handoff + "\n\n---\n\n" + note
	}
	c.stored.Handoff = note
	if err := c.m.Store.SaveChat(context.Background(), c.agent.Project, c.agent.Name, c.stored); err != nil {
		c.m.logf("chat %s: %v", c.agent.Ref(), err)
	}
}

// hint adds what to do about a failure whose own message doesn't say. A tool
// manager's errors are the common one: they name themselves and nothing else.
func hint(stderr string) string {
	if strings.Contains(stderr, "mise ERROR") || strings.Contains(stderr, "not a valid shim") {
		return ". Its AI tool is installed with mise and couldn't find itself." +
			" Check that mise works for you (mise which claude-agent-acp), or put claude-agent-acp on your PATH another way"
	}
	return ""
}

// authSigns are what a refused login looks like by the time it reaches here.
// The adapter passes the provider's own wording through, so these are the
// sentences Anthropic and Claude Code write, matched case-insensitively.
//
// They are deliberately narrow. Saying a token is dead when it isn't would
// send someone to log in again for nothing, so nothing vague ("unauthorized",
// a bare 401) is on the list, and neither is a billing refusal: a spent credit
// balance is not a bad token.
var authSigns = []string{
	"oauth token is invalid",
	"oauth access token is invalid",
	"oauth token expired",
	"oauth token has expired",
	// The CLI's own refresh failing: "OAuth session expired and could not be
	// refreshed", with its machine-readable kind as the error's data.
	"oauth session expired",
	`"errorkind":"authentication_failed"`,
	"authentication_error",
	"invalid api key",
	"please run /login",
	"401 unauthorized",
}

// AuthFailure reports whether a failed turn failed on the agent's login.
func AuthFailure(text string) bool {
	text = strings.ToLower(text)
	for _, sign := range authSigns {
		if strings.Contains(text, sign) {
			return true
		}
	}
	return false
}

// firstLine keeps an error readable where only a sentence fits.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

var stopNotes = map[string]string{
	"max_tokens":        "The response stopped at the model's output limit.",
	"max_turn_requests": "The turn stopped at its limit of model requests.",
	"refusal":           "The model declined to continue.",
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// tellFinished tells the daemon, if it listens, that the agent's turn ended,
// after any earlier turn's end it is still being told. The conversation is
// locked.
func (c *conversation) tellFinished(end TurnEnd) {
	if c.m.Finished == nil || c.agent.IsLead() {
		return
	}
	agent := c.agent
	prev, done := c.finished, make(chan struct{})
	c.finished = done
	c.m.background.Go(func() {
		defer close(done)
		if prev != nil {
			<-prev
		}
		c.m.Finished(agent, end)
	})
}

// StopNote is what the chat says about a turn that stopped for reason, ""
// for a stop reason that is the model finishing.
func StopNote(reason string) string { return stopNotes[reason] }

// finishTurn ends a turn with the tool's answer, or with an error.
func (c *conversation) finishTurn(t *turn, res *acp.PromptResponse, err error) {
	if c.turn != t {
		return
	}
	c.started(t)
	c.closeOpen()
	c.messageLast(t.id)
	// The tool calls still running as the turn ends: Codex and OpenCode don't
	// report background work, but a command they left going shows here.
	var open []string
	left := false // but for the call that says a run had nothing to report
	now := time.Now()
	for _, it := range c.tools {
		if it.Tool.Status == "pending" || it.Tool.Status == "in_progress" {
			if it.Parent == "" {
				open = append(open, cmp(firstLine(it.Tool.Title), it.Tool.Kind))
				left = left || !isAgentBoxCall(it.Tool, schedulesCall)
			}
			it.Tool.Status = "stopped"
			c.stopClock(t, it.Tool, now)
			c.touch(it)
		}
	}
	slices.Sort(open)
	c.cancelPending()
	result := &api.ChatTurnResult{EndedAt: time.Now()}
	if user := c.byID[t.id]; user != nil && t.startedAt.Sub(user.CreatedAt) >= time.Second {
		started := t.startedAt
		result.StartedAt = &started // it waited its turn
	}
	limited := false
	switch {
	case t.cancelled:
		result.State = "cancelled"
		if res != nil {
			result.StopReason = res.StopReason
		}
		if err != nil && !errors.Is(err, acp.ErrClosed) {
			c.add("notice", t.id).Text = "Stopped: " + err.Error() + "."
		}
	case err != nil:
		result.State = "failed"
		c.add("error", t.id).Text = c.turnErrorText(err)
		if !c.m.closing.Load() {
			c.errorNote = turnErrorNote(err)
		}
		if c.m.AuthFailed != nil && AuthFailure(err.Error()) {
			// Off the lock this holds, and off this turn's path: nothing here
			// waits for it.
			agent, msg := c.sessionAgent(c.adapter), firstLine(err.Error())
			c.m.background.Go(func() { c.m.AuthFailed(agent, msg) })
		}
		// A spent usage limit is the one failure the chat can get over on its
		// own, by waiting for it to reset (limit.go).
		limited = c.limited(t, err.Error())
	case res.StopReason == "cancelled":
		result.State, result.StopReason = "cancelled", res.StopReason
	default:
		result.State, result.StopReason = "completed", res.StopReason
		if note := stopNotes[res.StopReason]; note != "" {
			c.add("notice", t.id).Text = note
		}
	}
	c.endRun(t, result, err, left)
	c.goalTurnEnded(t, result.State == "completed")
	if c.adapter != nil && err == nil && !t.cancelled && (res.StopReason == "cancelled" || len(open) > 0) {
		c.adapter.cutAt = time.Now()
	}
	if !limited {
		// Any other ending clears the limit and the count of waits with it, so
		// the next one starts its backoff from the beginning.
		c.clearLimit()
	}
	if !t.woken {
		c.unrecordTurn(t, err)
	}
	if c.adapter != nil && !t.cancelled {
		// Work the turn left running that wakes the session when it ends:
		// until then, the agent isn't done.
		result.Background = c.waitsOn(c.adapter)
		c.outliveTurn(c.adapter)
	}
	var resumeAt, until time.Time
	if limited {
		if c.session.ResumeAt != nil {
			resumeAt = *c.session.ResumeAt
		}
		if c.session.LimitedUntil != nil {
			until = *c.session.LimitedUntil
		}
	}
	end := TurnEnd{
		ResumeAt:    resumeAt,
		Until:       until,
		LastMessage: strings.TrimSpace(c.lastSaid(t.id)),
		Open:        open,
		Lost:        errors.Is(err, acp.ErrClosed) && !t.cancelled,
		Error:       errText(err),
		Limited:     limited,
		Shutdown:    c.m.closing.Load(),
		Woken:       t.woken,
	}
	result.Waits = timingParts(c.timeTurn(t, result.State, now), longWait)
	if user := c.byID[t.id]; user != nil {
		user.Result = result
		c.touch(user)
	}
	c.turn, c.tools, c.plan = nil, map[string]*api.ChatItem{}, nil
	c.measure(meter.Event{Kind: meter.TurnEnd, ID: t.id})
	c.session.TurnStartedAt, c.session.StalledSince, c.session.QuietSince = nil, nil, nil
	c.session.State = c.stateNow()
	c.markSession()
	c.flush(true)

	// A turn stopped for going silent goes on in another.
	if t.carryOn != nil {
		c.carryOnStuck(t)
	}
	// Anything that arrived while the turn ran. Several become one notice, so
	// three agents finishing at once wake the chat once, not three times.
	c.deliverQueued()
	// Messages somebody sent while the turn ran that the tool never took: now
	// that nothing runs, they go in as a turn of their own.
	c.drain()
	// Whoever ended the turn may want to know, so the daemon can tell the
	// project's chat that this agent finished.
	// Another turn already running — a message that waited, a notice — is
	// the agent still at work, whatever this one said.
	end.ChatTurnResult, end.Continues = *result, c.turn != nil
	c.awaiting = nil
	if len(end.Background) > 0 && !end.Continues {
		// Reported again should that work end without waking the session
		// (awaitedEnded).
		awaiting := end
		c.awaiting = &awaiting
	}
	c.tellFinished(end)
	if c.m.CodexIdle != nil && c.agent.AI == "codex" && c.adapter != nil && !c.adapter.replaying {
		agent := c.agent
		agent.CodexAccount = c.adapter.login
		c.m.background.Go(func() { c.m.CodexIdle(agent) })
	}
	if c.m.TurnFinished != nil {
		agent, stats := c.agent, c.turnStats(t, res, result.State)
		c.m.background.Go(func() { c.m.TurnFinished(agent, stats) })
	}
	if c.m.TurnEnded != nil && !c.agent.IsLead() {
		agent, turn := c.agent, t.id
		c.m.background.Go(func() { c.m.TurnEnded(agent, turn) })
	}
	// A lead is idle from here, and its prompt cache starts running out. The
	// daemon checks again when it acts: a message drain is still handing the
	// tool starts a turn this can't see yet.
	if c.m.LeadIdle != nil && c.agent.IsLead() && c.turn == nil && !c.gone {
		agent := c.agent
		c.m.background.Go(func() { c.m.LeadIdle(agent) })
	}
	// Nothing that waited started another turn, so the chat is idle, and its
	// prompt cache starts running out (idlecompact.go).
	if c.turn == nil && !c.gone {
		c.startCacheClock()
	}
	// The moment the daemon can replace a full session without anyone waiting.
	if c.m.Idle != nil && c.turn == nil && !c.gone {
		agent := c.agent
		c.m.background.Go(func() { c.m.Idle(agent) })
	}
}

func (c *conversation) cancelPending() {
	for id, reply := range c.pending {
		reply(acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: "cancelled"}}, nil)
		if it := c.byID[id]; it != nil && it.Permission != nil && it.Permission.Outcome == "" {
			it.Permission.Outcome = "cancelled"
			c.touch(it)
		}
	}
	c.pending = map[string]func(any, error){}
	c.clockPending("")
}

// conversed says whether the session has anything to remember: an item the
// model saw or wrote outside the turn being started. A chat whose only items
// are AgentBox's notices, like the one setting its model leaves, has none.
// Caller holds c.mu.
func (c *conversation) conversed() bool {
	for _, it := range c.items {
		if it.Kind != "notice" && it.Kind != "error" && (c.turn == nil || it.Turn != c.turn.id) {
			return true
		}
	}
	return false
}

func (c *conversation) lastTurn() string {
	if c.turn != nil {
		return c.turn.id
	}
	c.ensureLoaded()
	for i := len(c.items) - 1; i >= 0; i-- {
		// What comes between turns joins one the user can see, not a scheduled
		// run that ended without a word.
		if c.items[i].Kind == "user" && !c.outOfChat(c.items[i]) {
			return c.items[i].ID
		}
	}
	return ""
}

// handler takes what an adapter sends. Updates from an adapter that was
// replaced, or for another session (a subagent's), are dropped.
type handler struct {
	c  *conversation
	ad *adapter
}

func (h handler) Notify(method string, params json.RawMessage) {
	if method != acp.MethodSessionUpdate {
		return
	}
	var n acp.SessionNotification
	if json.Unmarshal(params, &n) != nil {
		return
	}
	c, u := h.c, n.Update
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.adapter != h.ad {
		return
	}
	c.ensureLoaded() // Unload may have let it go between turns
	// Whatever it is, and whichever session it's for — a subagent's own
	// updates are the turn's too — the adapter is alive and getting on.
	c.progressed()
	if h.ad.replaying {
		h.ad.replayed = time.Now()
	}
	if h.ad.replayTail && (h.ad.sessionID == "" || n.SessionID == h.ad.sessionID) && c.repeatsHistory(h.ad, u) {
		h.ad.replayed = time.Now()
		return
	}
	if strings.HasPrefix(u.SessionUpdate, "async_task_") {
		// The adapter's, whichever of its sessions started it.
		c.taskUpdate(h.ad, u)
		return
	}
	if h.ad.sessionID != "" && n.SessionID != h.ad.sessionID {
		// Another session is one of this adapter's subagents, or nothing to
		// do with this chat. A subagent is recorded whether or not a turn is
		// running: one started in the background goes on after its turn.
		if sa := h.ad.subagents[n.SessionID]; sa != nil && !h.ad.replaying {
			c.subagentUpdate(h.ad, sa, u)
			if c.turn != nil {
				c.turn.compactedAt = time.Time{} // a subagent getting on is the turn's
			}
		}
		return
	}
	switch u.SessionUpdate {
	case "subagent_spawned":
		if !h.ad.replaying {
			c.spawnSubagent(h.ad, nil, u)
		}
		return
	case "subagent_state_update":
		if !h.ad.replaying {
			c.endSubagent(h.ad, u)
		}
		return
	case "available_commands_update":
		commands := make([]api.ChatCommand, 0, len(u.AvailableCommands))
		for _, cmd := range u.AvailableCommands {
			command := api.ChatCommand{Name: cmd.Name, Description: cmd.Description}
			if cmd.Input != nil {
				command.Hint = cmd.Input.Hint
			}
			commands = append(commands, command)
		}
		c.session.Commands = commands
		c.markSession()
		return
	case "config_option_update":
		from, _ := c.modeOption()
		c.setOptions(toOptions(u.ConfigOptions))
		if !h.ad.replaying {
			c.modeMoved(from.Value)
		}
		c.markSession()
		return
	case "current_mode_update":
		from, _ := c.modeOption()
		for i, o := range c.session.Options {
			if o.Category == "mode" {
				c.session.Options[i].Value = u.CurrentModeID
			}
		}
		if !h.ad.replaying {
			c.modeMoved(from.Value)
		}
		c.markSession()
		return
	case "usage_update":
		if !h.ad.replaying {
			c.contextAt = c.m.now()
		} else if u.Used != c.session.ContextUsed {
			c.contextAt = time.Time{} // said some time ago
		}
		c.session.ContextUsed, c.session.ContextSize = u.Used, c.contextSize(h.ad, u)
		if model := optionValueOf(c.session.Options, "model"); c.agent.AI == "claude" && u.Cost != nil && !h.ad.replaying && u.Size > 0 && model != "" && h.ad.sizeOf != model+"="+strconv.FormatInt(u.Size, 10) {
			// The account's own answer to how long this model's window is,
			// which is what the context window offers next time (D91). Only
			// the reading that follows a model result is that answer: the
			// ones streamed before it are the adapter's guess from the name,
			// 200k for plain "opus", and remembering that guess is what kept
			// taking opus's 1M window away (RememberClaudeModelWindow).
			h.ad.sizeOf = model + "=" + strconv.FormatInt(u.Size, 10)
			ref, size := c.agent.Ref(), u.Size
			c.m.background.Go(func() {
				if err := c.m.Store.RememberClaudeModelWindow(context.Background(), model, size); err != nil {
					c.m.logf("chat %s: remembering %s's window: %v", ref, model, err)
				}
			})
		}
		h.ad.spend.observe(u.Cost)
		// A cost with no turn running and no hidden prompt asking is a result
		// the session made by itself — a background task finishing woke it —
		// and it goes in the ledger now: there is no turn for it to wait for.
		// Everything else is booked when its prompt answers.
		if u.Cost != nil && c.turn == nil && !c.rolling && !h.ad.replaying {
			c.book(h.ad, state.TokensBackground, newID(), nil, 0, 0)
		}
		// And the result that ends a turn the session started by itself
		// (background.go), which has no prompt call to answer.
		if t := c.turn; u.Cost != nil && t != nil && t.woken && !h.ad.replaying {
			c.endWoken(h.ad, t)
		}
		if rl := u.Meta.RateLimit; rl != nil && c.m.Limits != nil && !h.ad.replaying {
			agent, limit := c.sessionAgent(h.ad), *rl
			c.m.background.Go(func() { c.m.Limits(agent, limit) })
		}
		c.markSession()
		return
	}
	// The hidden consolidation prompt (rollover.go) runs outside any turn, so
	// what it says would be dropped by the return below. It is collected here
	// instead, which is what keeps it out of the conversation: nothing the
	// user sees gains an item for it.
	if c.capture != nil && c.turn == nil && !h.ad.replaying && u.SessionUpdate == "agent_message_chunk" {
		c.capture.WriteString(u.Text())
		return
	}
	if snap, ok := u.Goal(); ok && !h.ad.replaying && !c.agent.IsLead() {
		c.toolGoal(snap)
	}
	if c.ownCompaction(h.ad, u) {
		return
	}
	if c.wakes(h.ad, u) {
		c.wake(h.ad)
	}
	if h.ad.replaying || c.turn == nil {
		return
	}
	c.turn.afterCompaction(c, h.ad, u)
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if c.agent.AI == "gemini" && geminiModeNotice(u.Text()) {
			// Gemini CLI answers session/set_mode with this chunk, meant
			// for its own interface; the composer already shows the mode.
			return
		}
		if u.MessageID != "" && u.MessageID == c.echoID {
			return
		}
		if c.open == nil || c.open.Kind != "assistant" || (u.MessageID != "" && u.MessageID != c.openMessage) {
			if c.goalEcho(u.Text()) {
				c.echoID = cmp(u.MessageID, "-")
				return
			}
		}
		c.appendText("assistant", u.MessageID, u.Text())
	case "agent_thought_chunk":
		c.appendText("thought", u.MessageID, u.Text())
	case "tool_call", "tool_call_update":
		c.turn.toolUpdate(u, time.Now())
		c.updateTool(u)
	case "plan":
		c.updatePlan(u.Entries)
	}
}

// repeatsHistory reports whether u, said by a Gemini CLI session after
// awaitReplay stopped waiting for its replay, is the replay going on: a
// user_message_chunk, which Gemini CLI sends only when it replays; a tool
// call the conversation already has; or a message or thought it already has
// whole. The first update that says something new ends the replay, and is
// the turn's, as does a pause of replayMax. A short message is neither: a
// reply as short as "Done." may well say what an earlier one did, and is
// kept rather than lost. Caller holds c.mu.
func (c *conversation) repeatsHistory(ad *adapter, u acp.SessionUpdate) bool {
	if time.Since(ad.replayed) > replayMax {
		ad.replayTail = false
		return false
	}
	text := strings.TrimSpace(u.Text())
	var repeat bool
	switch u.SessionUpdate {
	case "user_message_chunk":
		repeat = true
	case "tool_call", "tool_call_update":
		repeat = u.ToolCallID != "" && c.had(func(it *api.ChatItem) bool { return it.Tool != nil && it.Tool.CallID == u.ToolCallID })
	case "agent_message_chunk":
		if len(text) < replayShortest || geminiModeNotice(u.Text()) {
			return false
		}
		repeat = c.had(func(it *api.ChatItem) bool { return it.Kind == "assistant" && strings.TrimSpace(it.Text) == text })
	case "agent_thought_chunk":
		if text == "" {
			return false
		}
		// A turn's thoughts are kept as one item, and replayed one by one.
		repeat = c.had(func(it *api.ChatItem) bool { return it.Kind == "thought" && strings.Contains(it.Text, text) })
	default:
		return false // usage, commands, options: not the conversation
	}
	if !repeat {
		ad.replayTail = false
	}
	return repeat
}

// had reports whether the conversation, before the turn running now, has an
// item match says it has. Caller holds c.mu.
func (c *conversation) had(match func(*api.ChatItem) bool) bool {
	for _, it := range c.items {
		if (c.turn == nil || it.Turn != c.turn.id) && match(it) {
			return true
		}
	}
	return false
}

func (h handler) Request(method string, params json.RawMessage, reply func(any, error)) {
	cancelled := acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: "cancelled"}}
	if method != acp.MethodRequestPermission {
		// AgentBox offers no files or terminals: the tools use their own, in the agent.
		reply(nil, &acp.Error{Code: acp.CodeMethodNotFound, Message: method + " isn't supported"})
		return
	}
	var req acp.RequestPermissionRequest
	if err := json.Unmarshal(params, &req); err != nil {
		reply(nil, &acp.Error{Code: -32602, Message: err.Error()})
		return
	}
	c := h.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.adapter != h.ad || c.turn == nil || c.turn.cancelled {
		reply(cancelled, nil)
		return
	}
	c.ensureLoaded()
	c.progressed()
	// Asking is getting on: the turn isn't silent after a compaction.
	c.turn.compactedAt = time.Time{}
	if req.SessionID == h.ad.sessionID || h.ad.subagents[req.SessionID] == nil {
		// The main loop's model is done with the call it asks about: what it
		// waits for now, the answer and then the tool, isn't generating.
		c.turn.waits()
	}
	title := ""
	if req.ToolCall.Title != nil {
		title = *req.ToolCall.Title
	}
	var tool *api.ChatTool
	if req.ToolCall.ToolCallID != "" {
		// A subagent asks under its own session, and the tool call it asks
		// about is one of its own; the question itself goes in the
		// conversation, where somebody will see it.
		if sa := h.ad.subagents[req.SessionID]; sa != nil && req.SessionID != h.ad.sessionID {
			sa.updateTool(c, req.ToolCall)
			tool = sa.tools[req.ToolCall.ToolCallID].Tool
		} else {
			c.updateTool(req.ToolCall)
			tool = c.tools[req.ToolCall.ToolCallID].Tool
		}
		if title == "" {
			title = tool.Title
		}
	}
	option, ok := c.autoAllow(req.Options) // planning on bypass permissions (plan.go)
	if !ok {
		option, ok = c.allowMessageUser(req) // a quiet lead writing to the user (quiet.go)
	}
	if !ok {
		option, ok = c.allowNothingToReport(req) // a scheduled run ending without a word (quietrun.go)
	}
	if ok {
		reply(acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: "selected", OptionID: option}}, nil)
		return
	}
	if it := c.openQuestion(req.ToolCall.ToolCallID); it != nil {
		// Asked again by an adapter reattached to (adopt.go): the question
		// on screen is this one, and its answer goes to this request.
		c.pending[it.ID] = reply
		c.clockPending(cmp(req.ToolCall.Meta.ClaudeCode.ToolName, "a tool call"))
		c.session.State = c.stateNow()
		c.markSession()
		c.flush(true)
		return
	}
	perm := api.ChatPermission{CallID: req.ToolCall.ToolCallID, Title: title, Options: []api.ChatPermissionOption{}}
	for _, o := range req.Options {
		perm.Options = append(perm.Options, api.ChatPermissionOption{ID: o.OptionID, Name: o.Name, Kind: o.Kind})
	}
	toolName := req.ToolCall.Meta.ClaudeCode.ToolName
	if tool != nil && tool.Name != "" {
		toolName = tool.Name
	}
	if option, ok := c.autoApprove(toolName, req.Options); ok {
		// Claude Code's own check, on bypass permissions (autoapprove.go).
		reply(acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: "selected", OptionID: option}}, nil)
		c.addAutoApproved(perm, tool, option)
		return
	}
	c.closeOpen()
	it := c.add("permission", c.turn.id)
	it.Permission = &perm
	if isPlanApproval(req.Options) {
		c.markPlanApproval(it.Permission)
	}
	c.pending[it.ID] = reply
	c.clockPending(cmp(toolName, "a tool call"))
	c.session.State = c.stateNow()
	c.markSession()
	c.flush(true)
}

// appendText adds streamed text to the open message or thought, or opens a new
// one when the kind or the message changes.
func (c *conversation) appendText(kind, messageID, text string) {
	if text == "" {
		return
	}
	if c.turn != nil {
		c.turn.streamed(time.Now())
	}
	if kind == "assistant" && c.turn != nil {
		now := time.Now()
		if c.turn.firstOutputAt.IsZero() {
			c.turn.firstOutputAt = now
			if c.agent.AI == "gemini" && !c.turn.startedAt.IsZero() {
				// Gemini CLI sends a model call's text in a chunk or two
				// once it has it, and counts the thinking before it as
				// output: timed from its chunks, a turn generated at
				// hundreds of thousands of tokens a second.
				c.turn.firstOutputAt = c.turn.startedAt
			}
		}
		c.turn.lastOutputAt = now
	}
	it := c.open
	if it != nil && (it.Kind != kind || (messageID != "" && c.openMessage != "" && messageID != c.openMessage)) {
		c.closeOpen()
		it = nil
	}
	if it == nil {
		if strings.TrimSpace(text) == "" {
			return // don't open a message with blank space
		}
		it = c.add(kind, c.turn.id)
		it.Text, it.Streaming = c.streamed(it.ID, text), true
		c.open, c.openMessage = it, messageID
		return
	}
	if kind == "thought" && len(it.Text) >= maxThought {
		return
	}
	if text = c.streamed(it.ID, text); text == "" {
		return // held back until the next piece says whether it's a secret
	}
	it.Text += text
	it.UpdatedAt = time.Now()
	c.unsaved[it.ID] = true
	if !c.dirty[it.ID] {
		c.appends = append(c.appends, api.ChatAppend{ID: it.ID, Text: text})
	}
	c.schedule(flushDelay)
}

func (c *conversation) closeOpen() {
	if c.open == nil {
		return
	}
	c.open.Streaming = false
	c.releaseHeld(c.open)
	c.touch(c.open)
	c.open, c.openMessage = nil, ""
}

func (c *conversation) updateTool(u acp.SessionUpdate) {
	if u.ToolCallID == "" {
		return
	}
	it := c.tools[u.ToolCallID]
	if it == nil {
		c.closeOpen()
		it = c.add("tool", c.turn.id)
		it.Tool = &api.ChatTool{CallID: u.ToolCallID, Kind: "other", Status: "pending"}
		c.tools[u.ToolCallID] = it
	}
	open := toolOpen(it.Tool)
	applyTool(it.Tool, u)
	if it.Work && isMessageUser(it.Tool) {
		// The message itself is in the chat (SayToUser): the call says
		// nothing more, unless it failed.
		it.Hidden = it.Held || it.Tool.Status != "failed"
	}
	if t := c.turn; t != nil {
		if t.clocks == nil {
			t.clocks = map[string]*toolClock{}
		}
		if ran, ok := c.clockTool(t.clocks, it.Tool, open, u, "", t.id, time.Now()); ok {
			t.toolSpans = append(t.toolSpans, ran)
		}
	}
	c.sawTool(it.Tool)
	c.touch(it)
	c.changesShowRun(it.Tool)
	if open && !toolOpen(it.Tool) {
		c.toolEnded(u.ToolCallID)
	}
}

// toolEnded gives up the permission requests still waiting on callID, a tool
// call that has just finished: the tool went on without the answer, so
// nobody waits on it any more, and left open it would mark the agent and its
// lead's card as needing the user until the turn ended. The conversation is
// locked.
func (c *conversation) toolEnded(callID string) {
	gaveUp := false
	for id, reply := range c.pending {
		it := c.byID[id]
		if it == nil || it.Permission == nil || it.Permission.CallID != callID {
			continue
		}
		reply(acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: "cancelled"}}, nil)
		delete(c.pending, id)
		if it.Permission.Outcome == "" {
			it.Permission.Outcome = "cancelled"
			c.touch(it)
		}
		gaveUp = true
	}
	if gaveUp {
		c.clockPending("")
		c.session.State = c.stateNow()
		c.markSession()
	}
}

// applyTool copies what a tool_call or tool_call_update says into a tool call.
func applyTool(t *api.ChatTool, u acp.SessionUpdate) {
	if u.Title != nil && *u.Title != "" {
		t.Title = *u.Title
	}
	if u.Kind != "" {
		t.Kind = u.Kind
	}
	if u.Status != "" {
		t.Status = u.Status
	}
	if u.Returned() && (t.Status == "pending" || t.Status == "in_progress") {
		// An Agent call, whose subagent has a card that says how it went.
		// Left pending, a background one read as a tool still running for as
		// long as the turn did — to the app, and to the stall watch, which
		// counts a running tool's CPU as progress — and every one was marked
		// stopped when its turn ended.
		t.Status = "completed"
	}
	if name := cmp(u.Meta.ClaudeCode.ToolName, u.Name); name != "" {
		t.Name = name
	}
	if len(u.Locations) > 0 {
		var paths []string
		line := 0
		for _, l := range u.Locations {
			if l.Path != "" && !slices.Contains(paths, l.Path) {
				paths = append(paths, l.Path)
				if len(paths) == 1 {
					line = l.Line
				}
			}
		}
		t.Paths, t.Line = paths, line
	}
	if command := commandOf(u.RawInput); command != "" {
		t.Command = command
	}
	if hatch.Op(t.Name, t.Title) != "" {
		if page := hatch.Args(u.RawInput); page != nil {
			t.Page = page
		}
	}
	if content, ok := u.ToolContent(); ok {
		var texts []string
		var diffs []api.ChatDiff
		for _, block := range content {
			switch block.Type {
			case "diff":
				diffs = append(diffs, toDiff(block))
			case "content":
				if s := acp.BlockText(block.Content); strings.TrimSpace(s) != "" {
					texts = append(texts, unfence(s))
				}
			}
		}
		if len(diffs) > 0 {
			t.Diffs = diffs
		}
		if len(texts) > 0 {
			t.Output = tailText(strings.Join(texts, "\n"), maxOutput)
		}
	}
	if out := rawText(u.RawOutput); out != "" && (t.Output == "" || t.Status == "completed" || t.Status == "failed") {
		t.Output = tailText(out, maxOutput)
	}
}

func (c *conversation) updatePlan(entries []acp.PlanEntry) {
	if c.plan == nil {
		c.plan = c.add("plan", c.turn.id)
	}
	plan := make([]api.ChatPlanEntry, 0, len(entries))
	for _, e := range entries {
		plan = append(plan, api.ChatPlanEntry{Content: e.Content, Status: e.Status})
	}
	c.plan.Plan = plan
	c.touch(c.plan)
}

// add appends a new item to the conversation.
func (c *conversation) add(kind, turn string) *api.ChatItem {
	c.ensureLoaded()
	now := time.Now()
	id := c.nextID
	c.nextID = ""
	if id == "" {
		id = newID()
	}
	it := &api.ChatItem{ID: id, Turn: turn, Kind: kind, CreatedAt: now, UpdatedAt: now}
	it.Work = isWorkKind(kind) && c.quietTurn(turn)
	c.holdBack(it)
	c.items = append(c.items, it)
	c.byID[it.ID] = it
	c.touch(it)
	return it
}

// touch marks an item to be published whole and stored.
func (c *conversation) touch(it *api.ChatItem) {
	it.UpdatedAt = time.Now()
	c.dirty[it.ID] = true
	c.unsaved[it.ID] = true
	c.schedule(flushDelay)
}

func (c *conversation) markSession() {
	c.sessionDirty = true
	c.noteActive()
	c.schedule(flushDelay)
}

func (c *conversation) schedule(d time.Duration) {
	if c.timer != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(d, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.timer == timer {
			c.timer = nil
			c.flush(false)
		}
	})
	c.timer = timer
}

func (c *conversation) emit(ev api.ChatEvent) {
	maskEvent(&ev)
	c.seq++
	ev.Agent, ev.Seq = c.agent.Ref(), c.seq
	if c.m.Publish == nil {
		return // nobody is listening; the change is still stored
	}
	c.m.Publish(ev)
}

// flush publishes what changed, in the order it happened: text added to items
// first, then items published whole, in conversation order, then the session.
// It stores changed items at most once a second, unless save is set, and a
// finished Hatch page call before anything is published.
func (c *conversation) flush(save bool) {
	c.usedAt = c.m.now()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.maskItems()
	c.keepListing()
	if c.missed {
		// Items were let into the chat before some it already had: a number
		// left out has every client read the page again, in its order.
		c.seq++
		c.missed = false
	}
	if c.pageCallDone() {
		// The app reads the project's pages again from the store the moment
		// it hears a publish_page or update_page finished (lib/pages.ts
		// onChatItem): told first and stored up to a second later, the call
		// wasn't among them, so its page never showed as new.
		c.save()
	}
	var merged []api.ChatAppend
	for _, ap := range c.appends {
		switch n := len(merged); {
		case c.dirty[ap.ID]: // published whole below
		case c.byID[ap.ID] != nil && c.byID[ap.ID].Held: // nobody's to read yet
		case n > 0 && merged[n-1].ID == ap.ID:
			merged[n-1].Text += ap.Text
		default:
			merged = append(merged, ap)
		}
	}
	c.appends = nil
	for i := range merged {
		c.emit(api.ChatEvent{Append: &merged[i]})
	}
	if len(c.dirty) > 0 {
		for _, it := range c.items {
			if c.dirty[it.ID] && !it.Held {
				item := clone(*it)
				c.emit(api.ChatEvent{Item: &item})
				c.permissionChanged(&item)
			}
		}
		c.dirty = map[string]bool{}
	}
	if c.sessionDirty {
		session := c.view()
		c.emit(api.ChatEvent{Session: &session})
		c.sessionDirty = false
	}
	switch {
	case save:
		if len(c.unsaved) > 0 || c.unstored() {
			c.save()
		}
	case len(c.unsaved) == 0:
	case c.saveFails > 0: // stored after what failed, once a retry stores that (saveDone)
	case time.Since(c.lastSave) >= saveInterval:
		c.saveBehind()
	default:
		c.schedule(saveInterval)
	}
}

// pageCallDone is whether a publish_page or update_page about to be
// published as finished isn't stored yet.
func (c *conversation) pageCallDone() bool {
	for id := range c.dirty {
		it := c.byID[id]
		if it != nil && c.unsaved[id] && it.Kind == "tool" && it.Tool != nil && it.Tool.Status == "completed" && hatch.Op(it.Tool.Name, it.Tool.Title) != "" {
			return true
		}
	}
	return false
}

func (c *conversation) save() {
	if c.gone {
		c.unsaved = map[string]bool{}
		return
	}
	c.queueUnsaved()
	c.saveDone(c.writeBehind(c.agent))
}

// saveBehind is save for a flush that doesn't need the items stored before
// it returns, as most don't: what changed is taken now, under the lock, and
// written by a goroutine of its own. Written under the lock, a database busy
// with another writer held the conversation too, and a message sent while
// the chat streamed waited for it before it showed. The conversation is
// locked.
func (c *conversation) saveBehind() {
	if c.gone {
		c.unsaved = map[string]bool{}
		return
	}
	c.queueUnsaved()
	c.startWrite()
}

// startWrite stores what waits, in a goroutine of its own. The conversation
// is locked, but not while it writes.
func (c *conversation) startWrite() {
	a := c.agent
	c.m.background.Go(func() {
		err := c.writeBehind(a)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.saveDone(err)
	})
}

// saveDone follows up on a write that ended with err: what it failed to store
// is tried again, whether or not anything else happens in the chat, and later
// each time it fails. The conversation is locked.
func (c *conversation) saveDone(err error) {
	if err != nil {
		c.m.logf("chat %s: storing the conversation: %v", c.agent.Ref(), err)
	}
	if !c.unstored() {
		failed := c.saveFails > 0
		c.endRetry()
		if failed && len(c.unsaved) > 0 {
			c.schedule(flushDelay) // flush left them for after the retry
		}
		return
	}
	if err == nil || c.retry != nil {
		return // what waits was taken since, and has a write or a retry coming
	}
	wait := saveRetryWait(c.saveFails)
	c.saveFails++
	var timer *time.Timer
	timer = time.AfterFunc(wait, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.retry == timer {
			c.retry = nil
			c.startWrite()
		}
	})
	c.retry = timer
}

// saveRetryWait is how long a failed save waits after fails retries.
func saveRetryWait(fails int) time.Duration {
	wait := saveInterval
	for ; fails > 0 && wait < maxSaveRetry; fails-- {
		wait *= 2
	}
	return min(wait, maxSaveRetry)
}

// endRetry forgets that saves failed, with nothing left to retry. The
// conversation is locked.
func (c *conversation) endRetry() {
	if c.retry != nil {
		c.retry.Stop()
		c.retry = nil
	}
	c.saveFails = 0
}

// unstored is whether something queueUnsaved took isn't in the store yet.
func (c *conversation) unstored() bool {
	c.behindMu.Lock()
	defer c.behindMu.Unlock()
	return len(c.behind) > 0
}

// queueUnsaved takes the items not stored yet for writeBehind. The
// conversation is locked.
func (c *conversation) queueUnsaved() {
	c.behindMu.Lock()
	defer c.behindMu.Unlock()
	if c.behind == nil {
		c.behind = map[string]*state.ChatItem{}
	}
	for i, it := range c.items {
		if !c.unsaved[it.ID] {
			continue
		}
		data, err := json.Marshal(it)
		if err != nil {
			continue
		}
		c.behind[it.ID] = &state.ChatItem{ID: it.ID, Position: int64(i), Data: data}
	}
	c.unsaved = map[string]bool{}
	c.lastSave = time.Now()
}

// writeBehind stores what queueUnsaved took for a's conversation, after
// whatever is being stored already. An item waits in behind until it is
// stored, and longer if something newer of it has been taken since. It
// doesn't need the conversation's lock.
func (c *conversation) writeBehind(a state.Agent) error {
	c.writing.Lock()
	defer c.writing.Unlock()
	c.behindMu.Lock()
	queued := maps.Clone(c.behind)
	c.behindMu.Unlock()
	if len(queued) == 0 {
		return nil
	}
	rows := make([]state.ChatItem, 0, len(queued))
	for _, row := range queued {
		rows = append(rows, *row)
	}
	slices.SortFunc(rows, func(a, b state.ChatItem) int { return int(a.Position - b.Position) })
	if err := c.m.Store.SaveChatItems(context.Background(), a.Project, a.Name, rows); err != nil {
		return err
	}
	c.behindMu.Lock()
	defer c.behindMu.Unlock()
	for id, row := range queued {
		if c.behind[id] == row {
			delete(c.behind, id)
		}
	}
	return nil
}

// dropBehind forgets what is waiting to be stored, for a conversation whose
// items are going. The conversation is locked and writing is held, so nothing
// is being stored, and no write that waited its turn finds anything to store.
func (c *conversation) dropBehind() {
	c.behindMu.Lock()
	c.behind = nil
	c.behindMu.Unlock()
	c.endRetry()
}

func toOptions(options []acp.ConfigOption) []api.ChatOption {
	out := make([]api.ChatOption, 0, len(options))
	for _, o := range options {
		option := api.ChatOption{ID: o.ID, Name: o.Name, Description: o.Description, Category: o.Category, Type: o.Type, Value: o.Value, Choices: []api.ChatOptionChoice{}}
		for _, ch := range o.Choices {
			option.Choices = append(option.Choices, api.ChatOptionChoice{Value: ch.Value, Name: ch.Name, Description: ch.Description, Group: ch.Group, Kind: ch.Kind})
		}
		out = append(out, option)
	}
	return out
}

// setOptions replaces the session's options. usage_update reports the context
// window for whichever model is actually running, so once the model changes,
// the last reading belongs to a model that's no longer current: clearing it
// here means the composer shows nothing until a turn on the new model reports
// a fresh one, rather than the old model's size passed off as the new one's.
func (c *conversation) setOptions(opts []api.ChatOption) {
	if c.agent.AI == "claude" {
		// The live menu the adapter just advertised, as the user changed it.
		// What it really sent is kept apart (c.models), which is what gets
		// remembered, and what the menu is made from again when the user
		// changes it while the session runs (ClaudeMenuChanged).
		for i := range opts {
			if opts[i].Category == "model" && opts[i].Type == "select" {
				c.models = opts[i].Choices
				opts[i].Choices = c.modelMenu(opts[i].Value)
			}
		}
	}
	if old, new := optionValueOf(c.session.Options, "model"), optionValueOf(opts, "model"); old != "" && new != "" && old != new {
		c.session.ContextUsed, c.session.ContextSize = 0, 0
	}
	c.session.Options = opts
	c.refreshWindowOption()
}

// runningModelName names the model the session is actually on, for a message
// to you. The adapter's display name when it has one, else the raw value.
// Caller holds c.mu.
func (c *conversation) runningModelName() string {
	i := slices.IndexFunc(c.session.Options, func(o api.ChatOption) bool { return o.ID == "model" })
	if i < 0 {
		return "its default model"
	}
	option := c.session.Options[i]
	for _, ch := range option.Choices {
		if ch.Value == option.Value {
			return ch.Name
		}
	}
	if option.Value == "" {
		return "its default model"
	}
	return option.Value
}

// rememberChoices stores the menus a Claude Code adapter advertised — the
// models, and the effort levels — so a page with no chat running can offer the
// real thing. AgentBox never composes these lists itself: what an account may
// use comes over ACP and differs per account, and inventing an entry only
// produces a choice that resolves to nothing. Best effort — failing to
// remember a menu must not stop a session starting.
//
// The two menus are not quite alike. The models are the account's, and stay
// put. The effort levels are the ones "available for this model", and a model
// can advertise none at all (Haiku 4.5 sent no effort option; Haiku 5.5 does), so what is
// remembered is the levels Claude Code has been seen to name — enough to catch
// a level it has never heard of, not a promise about any one model. A session
// that sends no menu leaves the last one alone rather than forgetting it.
func (c *conversation) rememberChoices() {
	// c.agent is replaced under c.mu on every Start, so it's read here too.
	c.mu.Lock()
	ai, ref := c.agent.AI, c.agent.Ref()
	// Each tool's menus are remembered under its own keys: an OpenCode model
	// is a provider/model id and means nothing to Claude Code, so the two
	// lists must never land in the same setting.
	categories := map[string]string{}
	switch ai {
	case "claude":
		categories[state.SettingClaudeModelChoices] = "model"
		categories[state.SettingClaudeEffortChoices] = "thought_level"
		categories[state.SettingClaudeModeChoices] = "mode"
	case "opencode":
		categories[state.SettingOpenCodeModelChoices] = "model"
	case "gemini":
		categories[state.SettingGeminiModelChoices] = "model"
	case "copilot":
		categories[state.SettingCopilotModelChoices] = "model"
	}
	// Cursor's menu is left to the daemon, which asks Cursor for it with each
	// model's effort levels (SettingCursorModelChoices): a session's menu has
	// only the running model's.
	menus := map[string][]api.ChatOptionChoice{}
	for key, category := range categories {
		i := slices.IndexFunc(c.session.Options, func(o api.ChatOption) bool { return o.Category == category && o.Type == "select" })
		if i >= 0 {
			menus[key] = slices.Clone(c.session.Options[i].Choices)
			if key == state.SettingClaudeModelChoices {
				// The menu as the adapter sent it, not as the user changed it.
				menus[key] = state.AdvertisedClaudeModels(c.models, c.asked)
			}
		}
	}
	c.mu.Unlock()
	for key, choices := range menus {
		if key == state.SettingClaudeModeChoices {
			// Plan is a toggle beside the mode, not a level to default to
			// (plan.go), so the menu Settings offers is the levels alone.
			choices = slices.DeleteFunc(choices, func(ch api.ChatOptionChoice) bool { return ch.Kind == "plan" })
		}
		if len(choices) == 0 {
			continue
		}
		raw, err := json.Marshal(choices)
		if err != nil {
			continue
		}
		if err := c.m.Store.SetSetting(context.Background(), key, string(raw)); err != nil {
			c.m.logf("chat %s: remembering the %s menu: %v", ref, key, err)
		}
	}
}

func optionValueOf(options []api.ChatOption, id string) string {
	i := slices.IndexFunc(options, func(o api.ChatOption) bool { return o.ID == id })
	if i < 0 {
		return ""
	}
	return options[i].Value
}

// validValue reports whether value is a genuine choice of o — one the tool
// itself offers, not one AgentBox put on the menu because the user added it
// (state.ClaudeMenu.Merge). Such a model is never "valid" here even while it's
// on the menu: picking one goes through modelNamedOutsideMenu instead, like a
// model typed by hand (D46), because the running adapter doesn't list it and
// may refuse it. One the adapter does list, as a session started since the
// model was added does (acp.ClaudeSessionMeta), is a choice like any other.
func validValue(o api.ChatOption, value string) bool {
	if o.Type == "boolean" {
		return value == "true" || value == "false"
	}
	return slices.ContainsFunc(o.Choices, func(ch api.ChatOptionChoice) bool {
		return ch.Value == value && !state.IsAddedClaudeChoice(ch)
	})
}

func setRequest(sessionID string, o api.ChatOption, value string) acp.SetConfigOptionRequest {
	req := acp.SetConfigOptionRequest{SessionID: sessionID, ConfigID: o.ID, Value: value}
	if o.Type == "boolean" {
		req.Value, req.Type = value == "true", "boolean"
	}
	return req
}

func toDiff(block acp.ToolCallContent) api.ChatDiff {
	d := api.ChatDiff{Path: block.Path, NewText: block.NewText, Created: block.OldText == nil}
	if block.OldText != nil {
		d.OldText = *block.OldText
	}
	if len(d.OldText) > maxDiffText || len(d.NewText) > maxDiffText {
		d.OldText, d.NewText, d.Truncated = headText(d.OldText, maxDiffText), headText(d.NewText, maxDiffText), true
	}
	return d
}

// commandOf finds the command line in a tool call's input: a string, or an
// argument list whose shell wrapper (bash -lc '…') is left out.
func commandOf(raw json.RawMessage) string {
	var in struct {
		Command json.RawMessage `json:"command"`
		Cmd     string          `json:"cmd"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return ""
	}
	var s string
	if json.Unmarshal(in.Command, &s) == nil && s != "" {
		return s
	}
	var argv []string
	if json.Unmarshal(in.Command, &argv) == nil && len(argv) > 0 {
		if len(argv) == 3 && strings.HasSuffix(argv[0], "sh") && (argv[1] == "-c" || argv[1] == "-lc") {
			return argv[2]
		}
		return strings.Join(argv, " ")
	}
	return in.Cmd
}

// rawText is a tool call's raw output as text.
func rawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		for _, key := range []string{"formatted_output", "aggregated_output", "output", "stdout"} {
			var v string
			if json.Unmarshal(fields[key], &v) == nil && v != "" {
				var stderr string
				if key == "stdout" && json.Unmarshal(fields["stderr"], &stderr) == nil && stderr != "" {
					v += "\n" + stderr
				}
				return v
			}
		}
	}
	return string(raw)
}

// unfence takes the text out of a Markdown code fence that wraps all of it.
func unfence(s string) string {
	t := strings.TrimSpace(s)
	nl := strings.IndexByte(t, '\n')
	if !strings.HasPrefix(t, "```") || !strings.HasSuffix(t, "```") || nl < 0 || nl >= len(t)-3 {
		return s
	}
	return strings.TrimSuffix(strings.TrimSuffix(t[nl+1:], "```"), "\n")
}

func tailText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	i := len(s) - max
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return "…" + s[i:]
}

func headText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	i := max
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}

func cmp(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// clone copies a value through JSON, so what's published or returned doesn't
// share memory with the conversation, which keeps changing.
func clone[T any](v T) T {
	data, err := json.Marshal(v)
	if err != nil {
		panic("chat: " + err.Error())
	}
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		panic("chat: " + err.Error())
	}
	return out
}

// geminiModeNotice is whether a message chunk is Gemini CLI's
// "[MODE_UPDATE] yolo", which it sends whenever its mode changes.
func geminiModeNotice(text string) bool {
	mode, ok := strings.CutPrefix(text, "[MODE_UPDATE] ")
	return ok && mode != "" && !strings.ContainsAny(mode, " \n")
}
