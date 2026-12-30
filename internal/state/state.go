// Package state persists AgentBox projects and agents in SQLite.
package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"

	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/memory"
	"agentbox/internal/naming"
	"agentbox/internal/trace"
)

var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
	// ErrSettled is an answer to a question or a permission request that
	// was already answered or closed, here or anywhere else: the API says so
	// with a 409 and api.ErrorSettled, which a phone answering from a
	// notification reads as nothing left to do.
	ErrSettled = errors.New("already settled")
)

// Settled is ErrSettled with its own sentence.
func Settled(format string, a ...any) error { return settledError(fmt.Sprintf(format, a...)) }

type settledError string

func (e settledError) Error() string        { return string(e) }
func (e settledError) Is(target error) bool { return target == ErrSettled }

// migrations run in order and are tracked with PRAGMA user_version. Append only.
// Before one that does more than add a table, a column or an index, the
// database is copied (changesData): add its number to TestMigrationsThatCopy.
var migrations = []string{
	`CREATE TABLE projects (
		name       TEXT PRIMARY KEY,
		root       TEXT NOT NULL UNIQUE,
		created_at INTEGER NOT NULL
	)`,
	`CREATE TABLE agents (
		project     TEXT NOT NULL REFERENCES projects(name),
		name        TEXT NOT NULL,
		instance    TEXT NOT NULL UNIQUE,
		ai          TEXT NOT NULL,
		autonomous  INTEGER NOT NULL,
		branch      TEXT NOT NULL,
		base_ref    TEXT NOT NULL,
		base_commit TEXT NOT NULL,
		worktree    TEXT NOT NULL,
		status      TEXT NOT NULL,
		created_at  INTEGER NOT NULL,
		PRIMARY KEY (project, name)
	)`,
	`ALTER TABLE agents ADD COLUMN source TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE jobs (
		id          TEXT PRIMARY KEY,
		kind        TEXT NOT NULL,
		target      TEXT NOT NULL,
		status      TEXT NOT NULL,
		error       TEXT NOT NULL DEFAULT '',
		result      TEXT NOT NULL DEFAULT '',
		log         TEXT NOT NULL DEFAULT '',
		created_at  INTEGER NOT NULL,
		finished_at INTEGER NOT NULL DEFAULT 0
	)`,
	`ALTER TABLE agents ADD COLUMN title TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE media (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		kind       TEXT NOT NULL,
		name       TEXT NOT NULL,
		file       TEXT NOT NULL DEFAULT '',
		mime       TEXT NOT NULL DEFAULT '',
		size       INTEGER NOT NULL DEFAULT 0,
		sha256     TEXT NOT NULL DEFAULT '',
		source     TEXT NOT NULL,
		text       TEXT NOT NULL DEFAULT '',
		meta       TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX media_by_agent ON media (project, agent, created_at)`,
	`ALTER TABLE projects ADD COLUMN claude_account TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN claude_account TEXT NOT NULL DEFAULT ''`,
	// Agents made before the chat use their AI tool's command line.
	`ALTER TABLE agents ADD COLUMN interface TEXT NOT NULL DEFAULT 'cli'`,
	`CREATE TABLE chat_items (
		project  TEXT NOT NULL,
		agent    TEXT NOT NULL,
		id       TEXT NOT NULL,
		position INTEGER NOT NULL,
		data     TEXT NOT NULL,
		PRIMARY KEY (project, agent, id)
	)`,
	`CREATE TABLE chats (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		session_id TEXT NOT NULL DEFAULT '',
		options    TEXT NOT NULL DEFAULT '{}',
		PRIMARY KEY (project, agent)
	)`,
	// Every agent made before the project chat does the work itself.
	`ALTER TABLE agents ADD COLUMN role TEXT NOT NULL DEFAULT 'worker'`,
	// What an agent asks its project's chat, and who answered.
	`CREATE TABLE questions (
		id          TEXT PRIMARY KEY,
		project     TEXT NOT NULL,
		agent       TEXT NOT NULL,
		text        TEXT NOT NULL,
		context     TEXT NOT NULL DEFAULT '',
		status      TEXT NOT NULL,
		answer      TEXT NOT NULL DEFAULT '',
		answered_by TEXT NOT NULL DEFAULT '',
		escalation  TEXT NOT NULL DEFAULT '',
		created_at  INTEGER NOT NULL,
		answered_at INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX questions_by_project ON questions (project, status, created_at)`,
	// How much a project's chat may do on its own: ask (the default) or on.
	`ALTER TABLE projects ADD COLUMN autonomy TEXT NOT NULL DEFAULT 'ask'`,
	// GitHub accounts are named too, mirroring Claude Code accounts.
	`ALTER TABLE projects ADD COLUMN github_account TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN github_account TEXT NOT NULL DEFAULT ''`,
	// Media kept past its agent starts its retention clock here, not at
	// created_at: an item already older than the retention window at the
	// moment it's kept shouldn't expire the instant it outlives its agent.
	// 0 means its agent still exists, so it never expires.
	`ALTER TABLE media ADD COLUMN orphaned_at INTEGER NOT NULL DEFAULT 0`,
	// How long a project keeps media whose agent is gone, in days, before the
	// daemon sweeps it away. Media of an agent that still exists is unaffected.
	`ALTER TABLE projects ADD COLUMN media_retention_days INTEGER NOT NULL DEFAULT 30`,
	// Settings that belong to this installation rather than to one project,
	// like the model new Claude Code agents start on.
	`CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	// What a project does when one of its agents finishes: tell its chat and
	// let it decide ('chat', what every project did before this column), or
	// only record it ('off'). A question from an agent is unaffected: the
	// agent is blocked on it, so it always starts a turn.
	`ALTER TABLE projects ADD COLUMN finish_notices TEXT NOT NULL DEFAULT 'chat'`,
	// The API keys and tokens you hand to agents, at project scope (agent '')
	// or to one agent. value is ciphertext, sealed by package secrets under the
	// key in ~/.config/agentbox/secrets.key: this file never holds a plaintext
	// secret.
	`CREATE TABLE secrets (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL DEFAULT '',
		name       TEXT NOT NULL,
		value      BLOB NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent, name)
	)`,
	// The model this project's new agents are created on: '' to follow the
	// installation's setting, a model name, or 'auto' to let the chat choose
	// one per task. Projects made before this follow the installation.
	`ALTER TABLE projects ADD COLUMN agent_model TEXT NOT NULL DEFAULT ''`,
	// What this one agent does to its project's chat when it finishes, which
	// only matters when the project's own finish_notices is 'lead': '' defers
	// to the project ('lead' wakes it, same as an agent that chose 'chat'),
	// 'chat' wakes it and 'off' only records the finish. Meaningless, and
	// ignored, when the project's finish_notices is 'chat' or 'off' — those
	// decide it for every agent themselves.
	`ALTER TABLE agents ADD COLUMN finish_notice TEXT NOT NULL DEFAULT ''`,

	// The project brain (D72),
	// queried by package memory. It lives in this database, and its schema
	// lives here, because migrations are one ordered list per file.

	// events is raw, append-only history: what happened, in whatever shape the
	// thing that happened has. Nothing rewrites a row, and nothing here is
	// summarised — a memory is a separate row somebody wrote on purpose.
	`CREATE TABLE events (
		id          TEXT PRIMARY KEY,
		project     TEXT NOT NULL,
		agent       TEXT NOT NULL DEFAULT '',
		session     TEXT NOT NULL DEFAULT '',
		at          INTEGER NOT NULL,
		type        TEXT NOT NULL,
		payload     TEXT NOT NULL DEFAULT '{}',
		artifact_id TEXT
	)`,
	`CREATE INDEX events_by_project ON events (project, at)`,
	`CREATE INDEX events_by_agent ON events (project, agent, at)`,
	// memories are what somebody decided is worth keeping. supersedes_id
	// points at the memory this one replaces, and is the only record of that:
	// a memory is superseded when another one names it, so the two can't
	// disagree. memories_superseded is the index that reverse lookup needs.
	`CREATE TABLE memories (
		id              TEXT PRIMARY KEY,
		project         TEXT NOT NULL,
		kind            TEXT NOT NULL,
		title           TEXT NOT NULL,
		content         TEXT NOT NULL,
		importance      INTEGER NOT NULL DEFAULT 3,
		created_at      INTEGER NOT NULL,
		updated_at      INTEGER NOT NULL,
		supersedes_id   TEXT,
		source_event_id TEXT
	)`,
	`CREATE INDEX memories_by_project ON memories (project, kind, created_at)`,
	`CREATE INDEX memories_superseded ON memories (supersedes_id)`,
	// One small JSON document per project: what it is doing right now.
	`CREATE TABLE working_memory (
		project    TEXT PRIMARY KEY,
		data       TEXT NOT NULL DEFAULT '{}',
		updated_at INTEGER NOT NULL
	)`,
	// artifacts are references to things that live elsewhere — a file, a
	// branch, a pull request, a media item. Never their contents.
	`CREATE TABLE artifacts (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL DEFAULT '',
		type       TEXT NOT NULL,
		path       TEXT NOT NULL,
		metadata   TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX artifacts_by_project ON artifacts (project, created_at)`,
	// What an agent said when it finished, in a shape that can be read back
	// without an LLM: the lists are JSON arrays of strings.
	`CREATE TABLE agent_reports (
		id               TEXT PRIMARY KEY,
		project          TEXT NOT NULL,
		agent            TEXT NOT NULL,
		created_at       INTEGER NOT NULL,
		task             TEXT NOT NULL DEFAULT '',
		status           TEXT NOT NULL DEFAULT '',
		summary          TEXT NOT NULL DEFAULT '',
		discoveries      TEXT NOT NULL DEFAULT '[]',
		decisions        TEXT NOT NULL DEFAULT '[]',
		remaining_issues TEXT NOT NULL DEFAULT '[]',
		artifacts        TEXT NOT NULL DEFAULT '[]'
	)`,
	`CREATE INDEX reports_by_project ON agent_reports (project, created_at)`,
	`CREATE INDEX reports_by_agent ON agent_reports (project, agent, created_at)`,
	// Search is FTS5, external-content: the index holds no copy of the row,
	// only its terms, and triggers keep it in step with every write. The
	// default unicode61 tokenizer splits internal/daemon/server.go into four
	// tokens, so a filename, a port or an error string is found as a phrase.
	`CREATE VIRTUAL TABLE memories_fts USING fts5(title, content, content='memories', content_rowid='rowid')`,
	`CREATE TRIGGER memories_fts_insert AFTER INSERT ON memories BEGIN
		INSERT INTO memories_fts (rowid, title, content) VALUES (new.rowid, new.title, new.content);
	END`,
	`CREATE TRIGGER memories_fts_delete AFTER DELETE ON memories BEGIN
		INSERT INTO memories_fts (memories_fts, rowid, title, content) VALUES ('delete', old.rowid, old.title, old.content);
	END`,
	`CREATE TRIGGER memories_fts_update AFTER UPDATE ON memories BEGIN
		INSERT INTO memories_fts (memories_fts, rowid, title, content) VALUES ('delete', old.rowid, old.title, old.content);
		INSERT INTO memories_fts (rowid, title, content) VALUES (new.rowid, new.title, new.content);
	END`,
	`CREATE VIRTUAL TABLE events_fts USING fts5(type, payload, content='events', content_rowid='rowid')`,
	`CREATE TRIGGER events_fts_insert AFTER INSERT ON events BEGIN
		INSERT INTO events_fts (rowid, type, payload) VALUES (new.rowid, new.type, new.payload);
	END`,
	`CREATE TRIGGER events_fts_delete AFTER DELETE ON events BEGIN
		INSERT INTO events_fts (events_fts, rowid, type, payload) VALUES ('delete', old.rowid, old.type, old.payload);
	END`,
	// A report's three lists are indexed as they are stored, JSON and all:
	// the tokenizer treats the brackets and quotes as separators, so what is
	// searchable is the words inside them. Every column here is a real column
	// of agent_reports, which is what an external-content index requires.
	`CREATE VIRTUAL TABLE reports_fts USING fts5(task, summary, discoveries, decisions, remaining_issues,
		content='agent_reports', content_rowid='rowid')`,
	`CREATE TRIGGER reports_fts_insert AFTER INSERT ON agent_reports BEGIN
		INSERT INTO reports_fts (rowid, task, summary, discoveries, decisions, remaining_issues)
		VALUES (new.rowid, new.task, new.summary, new.discoveries, new.decisions, new.remaining_issues);
	END`,
	`CREATE TRIGGER reports_fts_delete AFTER DELETE ON agent_reports BEGIN
		INSERT INTO reports_fts (reports_fts, rowid, task, summary, discoveries, decisions, remaining_issues)
		VALUES ('delete', old.rowid, old.task, old.summary, old.discoveries, old.decisions, old.remaining_issues);
	END`,

	// How full this project's chat lets its context get before the daemon
	// compacts the conversation and rolls the session over
	// (D73), as a percentage of
	// the context window: 0 switches it off. Projects made before this get
	// the default, like a new one.
	`ALTER TABLE projects ADD COLUMN rollover_threshold INTEGER NOT NULL DEFAULT 80`,
	// What a project's agents reported — created, finished, asked, answered —
	// which the app shows as a thread per agent beside the project's chat.
	// data is the JSON of api.AgentEvent, the way chat_items holds an item.
	`CREATE TABLE agent_events (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		data       TEXT NOT NULL
	)`,
	`CREATE INDEX agent_events_by_project ON agent_events (project, created_at)`,
	// How many tokens one built context of this project may cost
	// (D75). The default is
	// memory.DefaultBudgetTokens, written out because a migration is SQL and
	// can't name a Go constant; TestContextBudgetDefaultMatchesMemory is what
	// keeps the two the same number.
	`ALTER TABLE projects ADD COLUMN context_budget INTEGER NOT NULL DEFAULT 4000`,

	// Consolidation (D76): what
	// turns a thousand raw events into a page of memories, and the bookkeeping
	// that keeps a pass from doing the same work twice.

	// referenced_at is the last time something put this memory in front of a
	// model — a recap, a brief, a distillation's window. decayed_at is the
	// last time the mechanical pass took a point off its importance. Both are
	// 0 for "never", and both exist so a pass that runs every hour doesn't
	// decay the same memory every hour.
	`ALTER TABLE memories ADD COLUMN referenced_at INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE memories ADD COLUMN decayed_at INTEGER NOT NULL DEFAULT 0`,
	// resolved_at says an issue was closed without anything replacing it, and
	// resolved_by says what closed it. This is a stored flag where
	// supersedes_id deliberately isn't one, and it can be: supersession has a
	// derived truth beside it (a reverse lookup over supersedes_id) that a
	// second column could contradict, and resolution has none — this column
	// is the only record of its own fact.
	`ALTER TABLE memories ADD COLUMN resolved_at INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE memories ADD COLUMN resolved_by TEXT NOT NULL DEFAULT ''`,
	// Pairs of live memories of one kind whose titles are near-identical.
	// Candidates, not verdicts: nothing here deletes or hides a memory, and
	// the pass rewrites the whole set each time it runs, so a pair that stops
	// matching stops being listed.
	`CREATE TABLE memory_duplicates (
		project      TEXT NOT NULL,
		memory_id    TEXT NOT NULL,
		duplicate_of TEXT NOT NULL,
		similarity   INTEGER NOT NULL,
		found_at     INTEGER NOT NULL,
		PRIMARY KEY (project, memory_id, duplicate_of)
	)`,
	// One row per consolidation pass: what it read, what it wrote, what it
	// cost. A few integer columns rather than a metrics system — enough for
	// the app to show a project how many events became how many memories.
	// through_event and through_at are the watermark a distillation reached:
	// the newest successful distill pass is where the next one starts, so
	// nothing re-reads what it already folded in.
	`CREATE TABLE consolidation_passes (
		id                  TEXT PRIMARY KEY,
		project             TEXT NOT NULL,
		kind                TEXT NOT NULL,
		at                  INTEGER NOT NULL,
		duration_ms         INTEGER NOT NULL DEFAULT 0,
		events_read         INTEGER NOT NULL DEFAULT 0,
		memories_written    INTEGER NOT NULL DEFAULT 0,
		memories_superseded INTEGER NOT NULL DEFAULT 0,
		memories_resolved   INTEGER NOT NULL DEFAULT 0,
		memories_decayed    INTEGER NOT NULL DEFAULT 0,
		duplicates_found    INTEGER NOT NULL DEFAULT 0,
		input_bytes         INTEGER NOT NULL DEFAULT 0,
		output_bytes        INTEGER NOT NULL DEFAULT 0,
		through_event       TEXT NOT NULL DEFAULT '',
		through_at          INTEGER NOT NULL DEFAULT 0,
		error               TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX consolidation_passes_by_project ON consolidation_passes (project, kind, at)`,
	// How many new events a project gathers before its chat is asked to
	// distil them into memories, 0 to switch consolidation off entirely.
	// Projects made before this get the default, like a new one.
	`ALTER TABLE projects ADD COLUMN consolidation INTEGER NOT NULL DEFAULT 200`,

	// Project state as a graph (D77):
	// the tasks a project has, who is on each and what each is waiting on.
	// It is not memory — a memory is a judgement that outlives the work, and
	// a task is the work — so it lives beside the other tables rather than
	// inside them, and nothing here is indexed for search.

	// One row per task. status is a closed set, checked in Go rather than by
	// SQLite so the error can say what the set is; parent_task_id is the
	// subtask edge, and NULL for a task nothing contains. closed_at is 0 for
	// a task that is still open, and is derived from status on every write:
	// it is a convenience for listings, never a second opinion about whether
	// a task is done.
	`CREATE TABLE tasks (
		id             TEXT PRIMARY KEY,
		project        TEXT NOT NULL,
		agent          TEXT NOT NULL DEFAULT '',
		parent_task_id TEXT,
		status         TEXT NOT NULL DEFAULT 'open',
		goal           TEXT NOT NULL,
		detail         TEXT NOT NULL DEFAULT '',
		created_at     INTEGER NOT NULL,
		updated_at     INTEGER NOT NULL,
		closed_at      INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX tasks_by_project ON tasks (project, status, created_at)`,
	`CREATE INDEX tasks_by_agent ON tasks (project, agent, created_at)`,
	`CREATE INDEX tasks_by_parent ON tasks (parent_task_id)`,
	// The blocking edges, which are a second graph over the same rows and not
	// the parent one: a task is blocked on however many things it is blocked
	// on, and none of them contains it. Both directions are asked for — what
	// is this waiting on, and what is waiting on this — so there is an index
	// each way.
	`CREATE TABLE task_dependencies (
		project       TEXT NOT NULL,
		task_id       TEXT NOT NULL,
		depends_on_id TEXT NOT NULL,
		created_at    INTEGER NOT NULL,
		PRIMARY KEY (project, task_id, depends_on_id)
	)`,
	`CREATE INDEX task_dependencies_by_dependency ON task_dependencies (project, depends_on_id)`,

	// Which model distils this project's events into memories
	// (D78). Reading a window of
	// history and writing a few memories is not frontier work, and billing it
	// to the model the user chats on is how a project's chat spends a usage
	// limit on summarising itself. ConsolidationModelCheap is the default,
	// here and for projects made before this: it names no vendor's model, and
	// is resolved per AI tool when a pass runs.
	`ALTER TABLE projects ADD COLUMN consolidation_model TEXT NOT NULL DEFAULT 'cheap'`,
	// Which model a pass actually ran on, empty for a mechanical pass and for
	// a distillation on whatever the chat runs on. A distillation that fell
	// back — the cheap model was refused, or its session wouldn't start — is
	// a pass whose model isn't the project's setting, which is the only way
	// the cost table can say that falling back happened.
	`ALTER TABLE consolidation_passes ADD COLUMN model TEXT NOT NULL DEFAULT ''`,

	// How the user organised the sidebar
	// (D79): sections, which are
	// rows of their own, and two columns on a project saying where it sits.
	//
	// A section is a table rather than a name on a project so that renaming
	// one touches one row, and so an empty section can exist while the user
	// fills it. It is the one table here that isn't project-scoped: a section
	// is a sibling of a project, not something a project owns.
	`CREATE TABLE project_sections (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		position   INTEGER NOT NULL,
		collapsed  INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	)`,
	// The section a project is in, '' for none, and where it sits in that
	// list. There is no foreign key: '' is a real value and would have to
	// reference a row, so the store clears this column itself when a section
	// is deleted, in the same transaction. Position 0 means "never placed by
	// hand" and sorts last by name, which is why every project of an
	// installation that has organised nothing reads back alphabetically, as
	// it did before there was an order at all; a placed project is numbered
	// from 1.
	`ALTER TABLE projects ADD COLUMN section TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN position INTEGER NOT NULL DEFAULT 0`,

	// What every chat spent, turn by turn
	// (D83). One row per model a
	// turn used, so a turn whose subagent ran on another model is two rows
	// with one turn id. It is a ledger rather than state: nothing here refers
	// to an agents row, so it outlives the agent it describes — which is when
	// "who spent my limit" usually gets asked. cost_usd is the adapter's own
	// estimate at API prices, carried whole on one row of the turn, and
	// context_tokens is how full the session's context was when the turn
	// ended.
	`CREATE TABLE token_usage (
		id                 INTEGER PRIMARY KEY,
		project            TEXT NOT NULL,
		agent              TEXT NOT NULL,
		ai                 TEXT NOT NULL,
		session_id         TEXT NOT NULL DEFAULT '',
		turn               TEXT NOT NULL DEFAULT '',
		kind               TEXT NOT NULL,
		model              TEXT NOT NULL DEFAULT '',
		at                 INTEGER NOT NULL,
		input_tokens       INTEGER NOT NULL DEFAULT 0,
		output_tokens      INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		cost_usd           REAL NOT NULL DEFAULT 0,
		context_tokens     INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX token_usage_by_agent ON token_usage (project, agent, at)`,
	`CREATE INDEX token_usage_by_time ON token_usage (at)`,

	// The last thing Anthropic said about each Claude account's usage limits
	// (D85): how much of the
	// five-hour and weekly windows is used and when each resets, as
	// claude-agent-acp relays it on a chat's usage_update. One row per
	// account, replaced by the next reading; reading is the adapter's own JSON,
	// kept whole so a window Anthropic adds later isn't lost on the way in.
	`CREATE TABLE claude_limits (
		account TEXT PRIMARY KEY,
		reading TEXT NOT NULL,
		at      INTEGER NOT NULL
	)`,

	// The Claude Code accounts a project's agents may use, comma-separated.
	// '' allows every account on the machine, which is what every project
	// did before this column.
	`ALTER TABLE projects ADD COLUMN claude_accounts TEXT NOT NULL DEFAULT ''`,

	// What a project's agent branches are named with, before the agent's own
	// name. 'agentbox/' is what every agent's branch was before this column.
	`ALTER TABLE projects ADD COLUMN branch_prefix TEXT NOT NULL DEFAULT 'agentbox/'`,

	// What a question asks for: '' is a decision, which is what every
	// question was before these columns; github and secret are an agent
	// asking the user for a credential, and secret_name is the variable a
	// secret goes into. The value itself is never stored here.
	`ALTER TABLE questions ADD COLUMN kind TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE questions ADD COLUMN secret_name TEXT NOT NULL DEFAULT ''`,

	// The model windows a session reported used to be kept even when they
	// were only its compact window, which Claude Code caps the size it
	// reports at: an account whose opus compacted at 200k remembered opus as
	// a 200k model, and offered no 1M window for it anywhere. Any window
	// under 1M might be one of those, so they are forgotten, and the guess
	// from the model's name answers until a session reports one that can't
	// be a cap (RememberClaudeModelWindow).
	`UPDATE settings SET value = (
		SELECT COALESCE(json_group_object(w.key, w.value), '{}') FROM json_each(settings.value) AS w
		WHERE w.type = 'integer' AND w.value >= 1000000
	) WHERE key = 'claude_model_windows' AND json_valid(value) AND json_type(value) = 'object'`,

	// How many times each feature was used on a UTC day, kept until the
	// update check has sent it (SettingUsageStats). A feature is one of the
	// api.Feature keys and nothing else.
	`CREATE TABLE feature_usage (
		day     TEXT NOT NULL,
		feature TEXT NOT NULL,
		count   INTEGER NOT NULL,
		PRIMARY KEY (day, feature)
	) WITHOUT ROWID`,

	// RememberClaudeModelWindow trusted a session started with no
	// autoCompactWindow key at all as free to report the model's real window,
	// when Claude Code actually falls back to its own default there
	// (ClaudeShortWindow) same as it would with that default asked for
	// outright. So an account whose opus or sonnet was only ever run that way
	// still came in remembered at 200k, past the earlier migration above, which
	// only forgot windows a compact window had explicitly capped. This forgets
	// the same shape of entry for a model this build's own guess already calls
	// 1M by name — a haiku entry under 1M is left alone, since that one really
	// is its own answer.
	`UPDATE settings SET value = (
		SELECT COALESCE(json_group_object(w.key, w.value), '{}') FROM json_each(settings.value) AS w
		WHERE NOT (
			w.type = 'integer' AND w.value < 1000000 AND lower(w.key) NOT LIKE '%haiku%' AND (
				w.key LIKE '%[1m]'
				OR lower(w.key) IN ('opus', 'sonnet', 'default', 'best', 'opusplan')
				OR lower(w.key) LIKE '%fable%'
				OR lower(w.key) LIKE 'claude-opus-5%'
				OR lower(w.key) LIKE 'claude-sonnet-5%'
			)
		)
	) WHERE key = 'claude_model_windows' AND json_valid(value) AND json_type(value) = 'object'`,

	// PausedAt, for "auto-stop idle agents": 0 means never paused, or resumed
	// or started since.
	`ALTER TABLE agents ADD COLUMN paused_at INTEGER NOT NULL DEFAULT 0`,

	// A turn's own generation time (D96-ish, average TPS): from the first to
	// the last streamed assistant chunk the adapter sent, or, when it sent
	// none, from when the turn started to when it ended. 0 for every row
	// written before this migration, and for a row a hidden prompt or a
	// background result wrote with nothing to time it by; TokenTotals and
	// TokenBuckets leave those out of the average rather than dividing by
	// zero.
	`ALTER TABLE token_usage ADD COLUMN generation_ms INTEGER NOT NULL DEFAULT 0`,

	// Whether this project's agents get nesting: a real Incus daemon of their
	// own, for testing AgentBox features that touch agent machines. Off for
	// every project before this column, since it costs isolation.
	`ALTER TABLE projects ADD COLUMN nesting INTEGER NOT NULL DEFAULT 0`,

	// Agent names are never reused within a project (#name-reuse): the
	// number in agent-NN comes from a per-project high-water counter instead
	// of the first free number, so once a name is handed out — to a
	// worktree, a machine, a branch, a pull request — nothing ever hands it
	// out again to a different agent.
	`CREATE TABLE agent_seq (
		project TEXT PRIMARY KEY REFERENCES projects(name),
		next    INTEGER NOT NULL DEFAULT 1
	)`,
	// An id distinct from an agent's name, so a row that outlives its agent on
	// purpose — token_usage, kept for accounting — can still tell that agent
	// apart from whoever gets its name next, even though its name can't.
	// Existing rows get one now rather than waiting for something to set it.
	`ALTER TABLE agents ADD COLUMN id TEXT NOT NULL DEFAULT ''`,
	`UPDATE agents SET id = lower(hex(randomblob(16))) WHERE id = ''`,
	`ALTER TABLE token_usage ADD COLUMN agent_id TEXT NOT NULL DEFAULT ''`,
	// Chat, event and question rows a destroyed agent left behind before
	// removeChat and CancelQuestions ran on every removal, under a name
	// nothing here still owns: nothing reads these except by the name they
	// were filed under, and that name may already belong to somebody else.
	`DELETE FROM chat_items WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.project = chat_items.project AND a.name = chat_items.agent)`,
	`DELETE FROM chats WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.project = chats.project AND a.name = chats.agent)`,
	`DELETE FROM agent_events WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.project = agent_events.project AND a.name = agent_events.agent)`,
	`UPDATE questions SET status = 'cancelled' WHERE status IN ('pending', 'escalated')
		AND NOT EXISTS (SELECT 1 FROM agents a WHERE a.project = questions.project AND a.name = questions.agent)`,

	// Whether this project's agents push their own branch and open their own
	// pull request, rather than leaving both to the user or the lead. Off for
	// every project, existing and new: pushing publishes with the user's
	// GitHub token, so it is something a project opts into.
	`ALTER TABLE projects ADD COLUMN agent_prs INTEGER NOT NULL DEFAULT 0`,

	// Whether the daemon watches this project's agents' pull requests: "" to
	// follow the installation's SettingPRWatch, PRWatchOn or PRWatchOff.
	`ALTER TABLE projects ADD COLUMN pr_watch TEXT NOT NULL DEFAULT ''`,
	// The agents' pull requests the daemon is watching, and what it last saw
	// of each: the watch only speaks up when something turns bad, so what it
	// saw has to outlive a restart, or every broken pull request would be
	// announced again each time the daemon starts. A row goes when its pull
	// request is merged or closed. agent_id tells the agent that opened it
	// from a later one given its name.
	`CREATE TABLE pr_watches (
		project    TEXT NOT NULL,
		number     INTEGER NOT NULL,
		agent      TEXT NOT NULL,
		agent_id   TEXT NOT NULL DEFAULT '',
		head_sha   TEXT NOT NULL DEFAULT '',
		conflict   INTEGER NOT NULL DEFAULT 0,
		checks     TEXT NOT NULL DEFAULT '',
		review     TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (project, number)
	)`,
	// Both migrations above forgot opus at 200k, and it came back each time:
	// the size they blamed on the compact window was claude-agent-acp's guess
	// from the model's name, 200000 for plain "opus" or "sonnet", which it
	// streams on every usage_update until a model result gives it the real
	// window. The chat remembered that guess, and dropped the real 1M reading
	// that followed whenever the chat compacted at 1M — so choosing 1M was
	// what took 1M away. The chat now remembers only the reading after a
	// result, and this forgets what the guess left, one last time.
	`UPDATE settings SET value = (
		SELECT COALESCE(json_group_object(seen.key, seen.value), '{}') FROM json_each(settings.value) AS seen
		WHERE NOT (
			seen.type = 'integer' AND seen.value < 1000000 AND lower(seen.key) NOT LIKE '%haiku%' AND (
				seen.key LIKE '%[1m]'
				OR lower(seen.key) IN ('opus', 'sonnet', 'default', 'best', 'opusplan')
				OR lower(seen.key) LIKE '%fable%'
				OR lower(seen.key) LIKE 'claude-opus-5%'
				OR lower(seen.key) LIKE 'claude-sonnet-5%'
			)
		)
	) WHERE key = 'claude_model_windows' AND json_valid(value) AND json_type(value) = 'object'`,

	// Whether the daemon leaves this project's base branch alone, rather than
	// fetching its remote every few minutes and fast-forwarding it. Kept as
	// the opposite so that zero, the default for every project existing and
	// new, is on.
	`ALTER TABLE projects ADD COLUMN base_sync_off INTEGER NOT NULL DEFAULT 0`,

	// The shared budget turns itself on now for whoever hasn't chosen
	// (SettingSharedBudget), but not under an installation already in use:
	// one with projects is offered it instead. A fresh database has none, so
	// nothing is written there.
	`INSERT INTO settings (key, value) SELECT 'shared_budget_offer', '1'
	WHERE EXISTS (SELECT 1 FROM projects) AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'shared_budget')`,

	// The shared budget is off again unless the user turned it on, so the
	// choice is forgotten, and the budget off, where the daemon made it. Nothing records
	// who wrote the "1", so it's told from when: the daemon only turned it on
	// with no shared_budget_offer, which the entry above wrote on every
	// installation that had projects and no choice yet. An installation
	// with a project from before that version (1790600400 is 2026-09-28
	// 13:00 UTC, before its first commit) and no offer had chosen already,
	// so its "1" is the user's. One without is taken as the daemon's: a
	// user of it who had turned the budget on in the few hours since turns
	// it on again.
	`DELETE FROM settings WHERE key = 'shared_budget' AND value = '1'
	AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'shared_budget_offer')
	AND NOT EXISTS (SELECT 1 FROM projects WHERE created_at < 1790600400)`,
	// And with nothing turning it on by itself, there's nothing to offer
	// instead; the budget's disk settings went with its disk controls.
	`DELETE FROM settings WHERE key IN ('shared_budget_offer', 'shared_budget_disk_weight', 'shared_budget_disk_write')`,

	// The phones paired to chat from the local network (phones.go). Only a
	// hash of each phone's token is kept: the phone holds the token itself.
	`CREATE TABLE phones (
		id           TEXT PRIMARY KEY,
		name         TEXT NOT NULL,
		token_hash   TEXT NOT NULL UNIQUE,
		created_at   INTEGER NOT NULL,
		last_seen_at INTEGER NOT NULL DEFAULT 0,
		last_addr    TEXT NOT NULL DEFAULT ''
	)`,
	// The agent queue (queue.go). A project's own running limit, 0 for auto,
	// and whether its new agents queue unless told otherwise.
	`ALTER TABLE projects ADD COLUMN slots INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE projects ADD COLUMN always_queue INTEGER NOT NULL DEFAULT 0`,
	// One row per queued agent, beside its agents row (status "queued"): the
	// create request it starts from once a slot is free, and its place in
	// its project's queue.
	`CREATE TABLE agent_queue (
		project   TEXT NOT NULL,
		name      TEXT NOT NULL,
		position  INTEGER NOT NULL,
		request   TEXT NOT NULL,
		queued_at INTEGER NOT NULL,
		PRIMARY KEY (project, name)
	)`,
	// The most memory each agent's machine was seen to hold, and the most
	// CPU, kept after the agent is gone: a project's typical peak is learned
	// from these, and is what auto slots are worked out from.
	`CREATE TABLE agent_memory_peaks (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		peak       INTEGER NOT NULL,
		cpu_peak   REAL NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	`CREATE INDEX agent_memory_peaks_by_project ON agent_memory_peaks (project, updated_at)`,
	// The project's tasks became a list only the user manages: nothing
	// writes one on its own any more. Until now an agent's creation, the
	// lead's add_task and the user's Tasks tab all wrote the same rows, with
	// nothing on them to say which did, so the list is cleared rather than
	// keeping a guess at which were the user's.
	`DELETE FROM task_dependencies`,
	`DELETE FROM tasks`,

	// Connectors: remote MCP servers a project's agents use, at project
	// scope (agent '') or for one agent, like secrets. access_token,
	// refresh_token and client_secret are ciphertext, sealed by package
	// secrets under the same key: this file never holds a plaintext token.
	// The OAuth columns are filled in by a sign-in and emptied by
	// disconnecting; a 'secret' connector names one of the project's
	// secrets instead, and holds nothing of its own.
	`CREATE TABLE connectors (
		project        TEXT NOT NULL,
		agent          TEXT NOT NULL DEFAULT '',
		name           TEXT NOT NULL,
		url            TEXT NOT NULL,
		auth           TEXT NOT NULL DEFAULT 'oauth',
		secret         TEXT NOT NULL DEFAULT '',
		header         TEXT NOT NULL DEFAULT '',
		scheme         TEXT NOT NULL DEFAULT '',
		enabled        INTEGER NOT NULL DEFAULT 1,
		issuer         TEXT NOT NULL DEFAULT '',
		token_endpoint TEXT NOT NULL DEFAULT '',
		resource       TEXT NOT NULL DEFAULT '',
		client_id      TEXT NOT NULL DEFAULT '',
		client_secret  BLOB,
		token_auth     TEXT NOT NULL DEFAULT '',
		redirect_uri   TEXT NOT NULL DEFAULT '',
		access_token   BLOB,
		refresh_token  BLOB,
		expires_at     INTEGER NOT NULL DEFAULT 0,
		scope          TEXT NOT NULL DEFAULT '',
		error          TEXT NOT NULL DEFAULT '',
		connected_at   INTEGER NOT NULL DEFAULT 0,
		updated_at     INTEGER NOT NULL,
		PRIMARY KEY (project, agent, name)
	)`,
	// Which of its project's connectors an agent is given: NULL for every
	// one, or a JSON array of their names (create_agent's connectors). Its
	// own connectors aren't limited by it.
	`ALTER TABLE agents ADD COLUMN connectors TEXT`,
	// A connector request (request_connector) is a question of kind
	// 'connector': the connector it asks for, and where its server is when
	// the project has none of that name yet.
	`ALTER TABLE questions ADD COLUMN connector TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE questions ADD COLUMN connector_url TEXT NOT NULL DEFAULT ''`,

	// Agents run in AgentBox's VM, whose size is what they share and which
	// has no GPU, so the settings that capped each agent's machine, kept them
	// under a shared budget, kept the host's cores free of them and passed the
	// host's GPU to them are gone. The daemon takes what they set off the
	// machines themselves (agent.DropOldLimits).
	`DELETE FROM settings WHERE key IN ('default_cpu', 'default_cpu_allowance', 'default_memory', 'default_memory_seeded',
		'never_freeze_cpu', 'keep_free_cpu', 'shared_budget', 'shared_budget_memory', 'shared_budget_swap', 'shared_budget_cpu', 'gpu_for_agents')`,

	// A task done by its agent's pull request merging remembers which one,
	// so the Done list can say it was implemented and link to it. Empty on a
	// task closed by hand, and on any task that isn't done.
	`ALTER TABLE tasks ADD COLUMN pull_url TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE tasks ADD COLUMN pull_number INTEGER NOT NULL DEFAULT 0`,

	// Where a task of the Tasks tab goes when it starts: '' follows the
	// installation's setting (task_target), 'agent' and 'lead' are the task's
	// own choice. lead_queued_at is when a lead-bound task joined its
	// project's queue, and 0 when it isn't waiting there.
	`ALTER TABLE tasks ADD COLUMN route TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE tasks ADD COLUMN lead_queued_at INTEGER NOT NULL DEFAULT 0`,

	// An agent's size: how much its heavy phases may take from the VM's
	// burst pool (agent.Burst). '' and 'auto' are the project's learned
	// burst, as 'normal' is.
	`ALTER TABLE agents ADD COLUMN size TEXT NOT NULL DEFAULT ''`,
	// The size of the agents a project's chat creates: '' lets the chat
	// choose for each.
	`ALTER TABLE projects ADD COLUMN agent_size TEXT NOT NULL DEFAULT ''`,
	// The most an agent was seen using outside a heavy phase (its baseline:
	// writing code) and during one (holding a burst lease), learned apart
	// so admission counts the first and the burst pool the difference.
	`ALTER TABLE agent_memory_peaks ADD COLUMN base_peak INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE agent_memory_peaks ADD COLUMN burst_peak INTEGER NOT NULL DEFAULT 0`,

	// A project's name is free-form: what the user typed, shown everywhere.
	// The name column stays its slug, the identifier everything else is keyed
	// by (containers, folders, branches, sockets, URLs), so a project made
	// before this keeps the name it had as both.
	`ALTER TABLE projects ADD COLUMN display_name TEXT NOT NULL DEFAULT ''`,
	`UPDATE projects SET display_name = name WHERE display_name = ''`,

	// An agent's checkpoints: its worktree at the end of each chat turn, a
	// commit on refs/agentbox/snapshots/<agent>/turn-<n>, and what it had
	// before a rollback (internal/agent/checkpoint.go).
	`CREATE TABLE checkpoints (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		id         TEXT NOT NULL,
		kind       TEXT NOT NULL,
		turn       TEXT NOT NULL DEFAULT '',
		number     INTEGER NOT NULL DEFAULT 0,
		prompt     TEXT NOT NULL DEFAULT '',
		ref        TEXT NOT NULL,
		commit_id  TEXT NOT NULL,
		head       TEXT NOT NULL DEFAULT '',
		context    TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent, id)
	)`,
	// What a fresh session is told of the conversation it continues, after a
	// rollback or a fork, until its first turn has it.
	`ALTER TABLE chats ADD COLUMN handoff TEXT NOT NULL DEFAULT ''`,

	// What the app told the user about, across projects: an agent finishing,
	// asking, or keeping media. Kept past its agent, so the top bar's history
	// still has a finish the user missed, and with when it was seen, which is
	// also what marks an item new in the Media view (media_id).
	`CREATE TABLE notifications (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		kind       TEXT NOT NULL,
		media_id   TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		seen_at    INTEGER NOT NULL DEFAULT 0,
		data       TEXT NOT NULL
	)`,
	`CREATE INDEX notifications_by_time ON notifications (created_at)`,
	`CREATE INDEX notifications_by_media ON notifications (media_id) WHERE media_id != ''`,

	// The chats with a turn running, one row each, written as the turn starts
	// and removed once it ends on its own: what a daemon that stopped mid-turn
	// (an update, a crash, a quit, a reboot) finds on its next start, to carry
	// those turns on ("Continue agents after restarts"). resumes counts how
	// many times the turn has already been carried on, so a crash loop stops.
	`CREATE TABLE running_turns (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		kind       TEXT NOT NULL,
		turn       TEXT NOT NULL,
		prompt     TEXT NOT NULL,
		started_at INTEGER NOT NULL,
		resumes    INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (project, agent)
	)`,

	// The anonymous usage events not sent yet (SettingUsageStats), oldest
	// first: one row per event, with an id of its own so the server can tell
	// a retry from a new one. props is a JSON object of fixed fields
	// (internal/daemon/usageevents.go), never anything typed or named.
	`CREATE TABLE usage_events (
		seq   INTEGER PRIMARY KEY AUTOINCREMENT,
		id    TEXT NOT NULL,
		day   TEXT NOT NULL,
		name  TEXT NOT NULL,
		props TEXT NOT NULL
	)`,

	// A favorite media item is never removed on its own: not by the
	// retention sweep, not with its agent (Media.Favorite).
	`ALTER TABLE media ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0`,

	// Skills (internal/skills): a folder with a SKILL.md, stored whole so the
	// daemon can install it into every agent and lead that gets it. enabled is
	// the AgentBox-wide switch; skill_projects holds a project's override of
	// it, either way, so a skill can be on everywhere but one project or off
	// everywhere but one.
	`CREATE TABLE skills (
		name        TEXT PRIMARY KEY,
		description TEXT NOT NULL DEFAULT '',
		source      TEXT NOT NULL DEFAULT '',
		enabled     INTEGER NOT NULL DEFAULT 1,
		created_at  INTEGER NOT NULL,
		updated_at  INTEGER NOT NULL
	)`,
	`CREATE TABLE skill_files (
		skill   TEXT NOT NULL REFERENCES skills (name) ON DELETE CASCADE,
		path    TEXT NOT NULL,
		mode    INTEGER NOT NULL,
		content BLOB NOT NULL,
		PRIMARY KEY (skill, path)
	)`,
	`CREATE TABLE skill_projects (
		skill   TEXT NOT NULL REFERENCES skills (name) ON DELETE CASCADE,
		project TEXT NOT NULL,
		enabled INTEGER NOT NULL,
		PRIMARY KEY (skill, project)
	)`,

	// AgentBox-wide connectors are rows of connectors with project '' (and
	// agent ''): signed in once, given to every project. Their enabled is the
	// AgentBox-wide switch; connector_projects holds a project's override of
	// it, either way, like skill_projects. A project's own connector of the
	// same name replaces the AgentBox-wide one there.
	`CREATE TABLE connector_projects (
		connector TEXT NOT NULL,
		project   TEXT NOT NULL,
		enabled   INTEGER NOT NULL,
		PRIMARY KEY (connector, project)
	)`,

	// Search inside a chat (SearchChats): what the conversation shows you —
	// your messages, the AI tool's answers, its notices and errors, never
	// tool calls, a subagent's work or what's hidden — is search_text, a
	// virtual column read out of the item's JSON, and chat_items_fts indexes
	// it, external-content like memories_fts. The trigram tokenizer matches
	// any run of three or more characters, ignoring case and accents, the way
	// a browser's find does, so what the app highlights is what was found.
	// Items with nothing to read stay out of the index, which the triggers'
	// conditions keep to.
	`ALTER TABLE chat_items ADD COLUMN search_text TEXT GENERATED ALWAYS AS (
		CASE WHEN json_valid(data)
			AND json_extract(data, '$.kind') IN ('user', 'aside', 'assistant', 'notice', 'error')
			AND coalesce(json_extract(data, '$.parent'), '') = ''
			AND NOT coalesce(json_extract(data, '$.hidden'), 0)
			AND NOT coalesce(json_extract(data, '$.woken'), 0)
		THEN nullif(json_extract(data, '$.text'), '') END) VIRTUAL`,
	`CREATE VIRTUAL TABLE chat_items_fts USING fts5(search_text, content='chat_items', content_rowid='rowid',
		tokenize='trigram remove_diacritics 1')`,
	`CREATE TRIGGER chat_items_fts_insert AFTER INSERT ON chat_items WHEN new.search_text IS NOT NULL BEGIN
		INSERT INTO chat_items_fts (rowid, search_text) VALUES (new.rowid, new.search_text);
	END`,
	`CREATE TRIGGER chat_items_fts_delete AFTER DELETE ON chat_items WHEN old.search_text IS NOT NULL BEGIN
		INSERT INTO chat_items_fts (chat_items_fts, rowid, search_text) VALUES ('delete', old.rowid, old.search_text);
	END`,
	`CREATE TRIGGER chat_items_fts_update AFTER UPDATE ON chat_items BEGIN
		INSERT INTO chat_items_fts (chat_items_fts, rowid, search_text)
			SELECT 'delete', old.rowid, old.search_text WHERE old.search_text IS NOT NULL;
		INSERT INTO chat_items_fts (rowid, search_text)
			SELECT new.rowid, new.search_text WHERE new.search_text IS NOT NULL;
	END`,
	`INSERT INTO chat_items_fts (rowid, search_text) SELECT rowid, search_text FROM chat_items WHERE search_text IS NOT NULL`,

	// What would close an open memory (internal/memory/anchors.go): a pull
	// request, a branch, a question, or a path or symbol it is about. The
	// daemon resolves the memory once every pull request, branch and question
	// it names is over. mentioned_at is the last time something other than
	// a recap brought the memory up — written, merged into, or named by an
	// agent's event — which is how an open issue nobody talks about any more
	// drops out of the lead's "Still open". 0 reads as its created_at.
	`CREATE TABLE memory_anchors (
		project   TEXT NOT NULL,
		memory_id TEXT NOT NULL,
		kind      TEXT NOT NULL,
		value     TEXT NOT NULL,
		PRIMARY KEY (memory_id, kind, value)
	)`,
	`CREATE INDEX memory_anchors_by_value ON memory_anchors (project, kind, value)`,
	`ALTER TABLE memories ADD COLUMN mentioned_at INTEGER NOT NULL DEFAULT 0`,

	// Memory goes by the VM's measured pressure now (package pressure), with
	// no queue, slots, sizes or learned peaks: their columns, table and
	// settings go. agent_queue stays until the daemon has started what an
	// earlier release left queued (leftoverqueue.go), which empties it.
	`DROP TABLE agent_memory_peaks`,
	`ALTER TABLE projects DROP COLUMN slots`,
	`ALTER TABLE projects DROP COLUMN always_queue`,
	`ALTER TABLE projects DROP COLUMN agent_size`,
	`ALTER TABLE agents DROP COLUMN size`,
	`DELETE FROM settings WHERE key = 'agent_queue' OR key LIKE 'usage\_queued.%' ESCAPE '\'`,

	// The user's task list (the Tasks tab) is gone, and with it the tables
	// that held it, their indexes, and "tasks go to". The task_* events it
	// captured stay: events are history, never rewritten.
	`DROP TABLE task_dependencies`,
	`DROP TABLE tasks`,
	`DELETE FROM settings WHERE key = 'task_target'`,

	// A memory the context builder keeps handing to agents is offered to the
	// lead as a project note (internal/memory/promote.go). memory_serves is
	// which agents' briefs carried which memory, one row per pair however
	// often the brief was rewritten; promotion is '' until the lead is
	// offered it, then 'offered', 'promoted' (it is a note now, and no
	// context serves it again) or 'dismissed' (never offered again), and
	// promotion_at is when it last changed.
	`CREATE TABLE memory_serves (
		project   TEXT NOT NULL,
		memory_id TEXT NOT NULL,
		agent     TEXT NOT NULL,
		served_at INTEGER NOT NULL,
		PRIMARY KEY (memory_id, agent)
	)`,
	`ALTER TABLE memories ADD COLUMN promotion TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE memories ADD COLUMN promotion_at INTEGER NOT NULL DEFAULT 0`,

	// How many times a memory has been said again (internal/memory): each
	// restatement folded into it by dedup adds one, and the restatement's own
	// count with it. Search and the context builder weigh it, bounded.
	`ALTER TABLE memories ADD COLUMN confirmations INTEGER NOT NULL DEFAULT 0`,

	// AgentBox-wide memory (memory.Global): memories kept under the project
	// "*", which no project can be called, for what holds in every project —
	// the user's preferences, conventions they want everywhere. origin is
	// where one was written: the project whose chat (or user) wrote it, or the
	// Home chat's key, so the app can say where a preference came from.
	`ALTER TABLE memories ADD COLUMN origin TEXT NOT NULL DEFAULT ''`,

	// The Media views read a page at a time, newest first, from a cursor of
	// (created_at, id) (EachMedia): across every project, and within one.
	`CREATE INDEX media_by_time ON media (created_at, id)`,
	`CREATE INDEX media_by_project ON media (project, created_at, id)`,

	// What each paired phone may do (phones.go): a comma-separated list of
	// PhoneScopes. Phones paired before scopes existed keep what they could
	// already do, which is what a new pairing gets.
	`ALTER TABLE phones ADD COLUMN scopes TEXT NOT NULL DEFAULT 'read,chat,answer'`,
	// Every write a phone makes, allowed or not (PhoneAudit). Append-only: the
	// triggers refuse to change or delete a row, and unpairing a phone keeps
	// its rows, with the name it had.
	`CREATE TABLE phone_audit (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		phone_id   TEXT NOT NULL,
		phone_name TEXT NOT NULL,
		scope      TEXT NOT NULL,
		route      TEXT NOT NULL,
		status     INTEGER NOT NULL,
		result     TEXT NOT NULL,
		addr       TEXT NOT NULL,
		at         INTEGER NOT NULL
	)`,
	`CREATE INDEX phone_audit_by_phone ON phone_audit (phone_id, id)`,
	`CREATE TRIGGER phone_audit_no_update BEFORE UPDATE ON phone_audit BEGIN
		SELECT RAISE(ABORT, 'phone_audit is append-only');
	END`,
	`CREATE TRIGGER phone_audit_no_delete BEFORE DELETE ON phone_audit BEGIN
		SELECT RAISE(ABORT, 'phone_audit is append-only');
	END`,
	// "Ready to review" (internal/daemon/review.go): what the user decided
	// about a finished agent, reviewed or dismissed, and the fingerprint of
	// the work they decided it on. An agent whose work changes since — a new
	// finish, new commits, its pull request fixed — has another fingerprint,
	// and is back on the list.
	`CREATE TABLE agent_reviews (
		project     TEXT NOT NULL,
		agent       TEXT NOT NULL,
		verdict     TEXT NOT NULL,
		fingerprint TEXT NOT NULL,
		at          INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,

	// Past agents: what is kept of an agent whose machine was removed, by the
	// user or the lead's retire_agent (ArchiveAgent). Its chat_items, chats
	// row, media and token_usage stay under its name, which no later agent of
	// the project can take, until the user deletes it (DeleteArchivedAgent).
	// task is its first message, and pr_* its pull request as last read.
	// Existing agents are untouched: they are live, and archive as they go.
	`CREATE TABLE archived_agents (
		project        TEXT NOT NULL,
		name           TEXT NOT NULL,
		id             TEXT NOT NULL DEFAULT '',
		title          TEXT NOT NULL DEFAULT '',
		task           TEXT NOT NULL DEFAULT '',
		ai             TEXT NOT NULL DEFAULT '',
		interface      TEXT NOT NULL DEFAULT '',
		branch         TEXT NOT NULL DEFAULT '',
		base_ref       TEXT NOT NULL DEFAULT '',
		base_commit    TEXT NOT NULL DEFAULT '',
		github_account TEXT NOT NULL DEFAULT '',
		created_at     INTEGER NOT NULL,
		archived_at    INTEGER NOT NULL,
		pr_number      INTEGER NOT NULL DEFAULT 0,
		pr_title       TEXT NOT NULL DEFAULT '',
		pr_url         TEXT NOT NULL DEFAULT '',
		pr_state       TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (project, name)
	)`,
	`CREATE INDEX archived_agents_by_time ON archived_agents (archived_at)`,
	// A lead's AI tool and account are chosen in its chat's composer (Chat):
	// the tool its session runs on, the one chosen for the next message when
	// that differs, and the Claude Code account chosen for it ("" follows the
	// project).
	`ALTER TABLE chats ADD COLUMN tool TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE chats ADD COLUMN next_tool TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE chats ADD COLUMN account TEXT NOT NULL DEFAULT ''`,
	// Codex, OpenCode and Cursor logins are named accounts, like Claude
	// Code's (credentials/toolaccounts.go): the one a project's agents get for
	// each tool ("" for the machine's default), the one an agent was given,
	// and the one a lead's composer chose for each tool. OpenCode's accounts
	// are per provider, so its column is "provider=account,…"
	// (AccountMap); a provider it doesn't name gets its default.
	`ALTER TABLE projects ADD COLUMN codex_account TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN opencode_accounts TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN cursor_account TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN codex_account TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN opencode_accounts TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN cursor_account TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE chats ADD COLUMN tool_accounts TEXT NOT NULL DEFAULT ''`,
	// Leads of two projects talking (projectthreads.go): a thread is a
	// message and its replies, or an alignment on a topic until one of them
	// settles it. project started it and peer is the other; on a message,
	// project sent it and peer received it. A link is a pair of projects the
	// user let talk, written both ways round.
	`CREATE TABLE project_threads (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		peer       TEXT NOT NULL,
		kind       TEXT NOT NULL,
		topic      TEXT NOT NULL DEFAULT '',
		status     TEXT NOT NULL,
		summary    TEXT NOT NULL DEFAULT '',
		settled_by TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	`CREATE INDEX project_threads_by_pair ON project_threads (project, peer, created_at)`,
	`CREATE TABLE project_messages (
		id            TEXT PRIMARY KEY,
		thread        TEXT NOT NULL,
		project       TEXT NOT NULL,
		peer          TEXT NOT NULL,
		text          TEXT NOT NULL,
		hop           INTEGER NOT NULL,
		expects_reply INTEGER NOT NULL DEFAULT 0,
		created_at    INTEGER NOT NULL
	)`,
	`CREATE INDEX project_messages_by_thread ON project_messages (thread, created_at)`,
	`CREATE INDEX project_messages_by_pair ON project_messages (project, peer, created_at)`,
	`CREATE TABLE project_links (
		project     TEXT NOT NULL,
		peer        TEXT NOT NULL,
		approved_at INTEGER NOT NULL,
		PRIMARY KEY (project, peer)
	)`,
	// Request changes, from the review (internal/daemon/review.go): the
	// verdict "changes" keeps what the user asked the agent to change.
	`ALTER TABLE agent_reviews ADD COLUMN note TEXT NOT NULL DEFAULT ''`,
	// When each project last did anything, and when the user last wrote to
	// it (ProjectActivity), for the sidebar's order: polled every 30s, so
	// each maximum is one index lookup rather than a scan of every item.
	// The partial index's WHERE is repeated verbatim by the query, which is
	// what lets SQLite use it. json_valid guards json_extract, which fails on
	// anything that isn't JSON. julianday orders the times as times: they
	// are RFC 3339 with any offset and trimmed fractions, which sort wrong
	// as strings.
	`CREATE INDEX chat_items_created ON chat_items (project,
		julianday(CASE WHEN json_valid(data) THEN json_extract(data, '$.createdAt') END))`,
	`CREATE INDEX chat_items_user_created ON chat_items (project,
		julianday(CASE WHEN json_valid(data) THEN json_extract(data, '$.createdAt') END))
		WHERE json_valid(data) AND json_extract(data, '$.kind') = 'user'
			AND NOT coalesce(json_extract(data, '$.woken'), 0) AND NOT coalesce(json_extract(data, '$.hidden'), 0)`,
	// A project's icon (projecticons.go): the one the user chose, an emoji
	// or an image, and the one found in its repository, kept so it isn't
	// looked for on every read. detected_at is when it was last looked for
	// (unix ms), found or not. updated_at changes whenever what the project
	// shows does, and is the app's cache key for it.
	`CREATE TABLE project_icons (
		project       TEXT PRIMARY KEY,
		chosen        TEXT NOT NULL DEFAULT '',
		emoji         TEXT NOT NULL DEFAULT '',
		image         BLOB,
		mime          TEXT NOT NULL DEFAULT '',
		detected      BLOB,
		detected_mime TEXT NOT NULL DEFAULT '',
		detected_from TEXT NOT NULL DEFAULT '',
		detected_at   INTEGER NOT NULL DEFAULT 0,
		updated_at    INTEGER NOT NULL DEFAULT 0
	)`,
	// The usage limits of the other AI tools' accounts (toollimits.go): Codex's
	// are read off its /status, one row per tool and account, replaced by the
	// next reading. reading is the parsed windows as JSON. claude_limits keeps
	// Claude's, whose reading is the adapter's own.
	`CREATE TABLE tool_limits (
		tool    TEXT NOT NULL,
		account TEXT NOT NULL,
		reading TEXT NOT NULL,
		at      INTEGER NOT NULL,
		PRIMARY KEY (tool, account)
	)`,

	// Hatch moved from hatch.linting.dev to usehatch.dev. A stored sign-in
	// belongs to the old host (its issuer, the client registered there and
	// the resource the token was issued for), so the new host can't use it:
	// an OAuth connector comes out disconnected, which the app shows as
	// needing sign-in, and a secret or open one only changes address.
	`UPDATE connectors SET url = 'https://usehatch.dev' || substr(url, length('https://hatch.linting.dev') + 1),
		issuer = '', token_endpoint = '', resource = '', client_id = '', client_secret = NULL,
		token_auth = '', redirect_uri = '', access_token = NULL, refresh_token = NULL,
		expires_at = 0, scope = '', error = '', connected_at = 0
		WHERE auth = 'oauth' AND lower(url) LIKE 'https://hatch.linting.dev%'`,
	`UPDATE connectors SET url = 'https://usehatch.dev' || substr(url, length('https://hatch.linting.dev') + 1)
		WHERE lower(url) LIKE 'https://hatch.linting.dev%'`,

	// The agent tools "Keep Claude Code up to date" moves past tools.txt's
	// pins (ToolVersions), one row per tool by mise's name. version is the
	// one the base image runs instead of the pin, set only once an update to
	// it passed its checks ('' for the pin); latest is what the registry
	// offered at the last check, checked_at when that was (unix ms) and error
	// why the check or the update failed ('' when neither did).
	`CREATE TABLE tool_versions (
		name       TEXT PRIMARY KEY,
		version    TEXT NOT NULL DEFAULT '',
		latest     TEXT NOT NULL DEFAULT '',
		checked_at INTEGER NOT NULL DEFAULT 0,
		error      TEXT NOT NULL DEFAULT ''
	)`,

	// A question's notification stays unseen after the question is answered
	// or cancelled, or when its agent is destroyed: the inbox kept asking
	// what nobody could answer, and the sidebar kept its project active.
	// They are seen from now on when the question settles; this settles
	// those that already did.
	`UPDATE notifications SET seen_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
		WHERE seen_at = 0 AND kind = 'question' AND NOT EXISTS (
			SELECT 1 FROM questions q WHERE q.id = json_extract(notifications.data, '$.question') AND q.status IN ('pending', 'escalated'))`,

	// Scheduled tasks (schedules.go): when each runs (kind once, every or
	// cron; at and next_run are unix ms, 0 for none; every_ms the interval;
	// timezone an IANA name, '' for the daemon's), how late a missed run may
	// still run (grace_minutes, 0 for any), a shell command that must pass
	// first (precheck), and for an agent's run whether it reuses the last
	// run's agent (session 'reuse') and its model and effort. One row per run.
	`CREATE TABLE schedules (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		title      TEXT NOT NULL,
		task       TEXT NOT NULL,
		kind       TEXT NOT NULL,
		at         INTEGER NOT NULL DEFAULT 0,
		every_ms   INTEGER NOT NULL DEFAULT 0,
		cron       TEXT NOT NULL DEFAULT '',
		timezone   TEXT NOT NULL DEFAULT '',
		target     TEXT NOT NULL DEFAULT 'lead',
		session    TEXT NOT NULL DEFAULT '',
		model      TEXT NOT NULL DEFAULT '',
		effort     TEXT NOT NULL DEFAULT '',
		precheck   TEXT NOT NULL DEFAULT '',
		grace_minutes INTEGER NOT NULL DEFAULT 0,
		paused     INTEGER NOT NULL DEFAULT 0,
		next_run   INTEGER NOT NULL DEFAULT 0,
		created_by TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	`CREATE INDEX schedules_by_next ON schedules (paused, next_run)`,
	`CREATE TABLE schedule_runs (
		id        TEXT PRIMARY KEY,
		schedule  TEXT NOT NULL,
		project   TEXT NOT NULL,
		trigger   TEXT NOT NULL,
		due_at    INTEGER NOT NULL DEFAULT 0,
		ran_at    INTEGER NOT NULL,
		late      INTEGER NOT NULL DEFAULT 0,
		missed    INTEGER NOT NULL DEFAULT 0,
		outcome   TEXT NOT NULL DEFAULT '',
		agent     TEXT NOT NULL DEFAULT '',
		job       TEXT NOT NULL DEFAULT '',
		chat_item TEXT NOT NULL DEFAULT '',
		error     TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX schedule_runs_by_schedule ON schedule_runs (project, schedule, ran_at)`,
	// A group is one task run on several agents at once, to compare what
	// each made of it and keep one (groups.go). kept is the agent the user
	// chose ('' until then), recommended and recommendation the lead's pick
	// and why, when it was asked to judge (judge: as soon as every agent
	// finishes; judging: asked, not answered yet), and settled_at when the group was
	// decided: kept, or closed keeping none (unix ms, 0 while open).
	`CREATE TABLE agent_groups (
		id             TEXT PRIMARY KEY,
		project        TEXT NOT NULL,
		title          TEXT NOT NULL DEFAULT '',
		task           TEXT NOT NULL DEFAULT '',
		by_lead        INTEGER NOT NULL DEFAULT 0,
		kept           TEXT NOT NULL DEFAULT '',
		recommended    TEXT NOT NULL DEFAULT '',
		recommendation TEXT NOT NULL DEFAULT '',
		judge          INTEGER NOT NULL DEFAULT 0,
		judging        INTEGER NOT NULL DEFAULT 0,
		created_at     INTEGER NOT NULL,
		settled_at     INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX agent_groups_project ON agent_groups (project, created_at)`,
	// One row per agent a group asked for, in the order it asked: the tool
	// and model it runs, the job making it, the agent once made ('' before,
	// and error when it couldn't be), and when it first finished (unix ms).
	`CREATE TABLE agent_group_members (
		group_id    TEXT NOT NULL REFERENCES agent_groups (id) ON DELETE CASCADE,
		position    INTEGER NOT NULL,
		project     TEXT NOT NULL,
		agent       TEXT NOT NULL DEFAULT '',
		ai          TEXT NOT NULL,
		model       TEXT NOT NULL DEFAULT '',
		effort      TEXT NOT NULL DEFAULT '',
		job         TEXT NOT NULL DEFAULT '',
		error       TEXT NOT NULL DEFAULT '',
		finished_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (group_id, position)
	)`,
	`CREATE INDEX agent_group_members_agent ON agent_group_members (project, agent)`,
	// Notes on an agent's diff from the review (reviewnotes.go): kept here
	// until Request changes sends them, so closing the review loses none, and
	// after, as what was asked of the agent. sent_at is 0 while a draft;
	// sent_hash is the file's content hash as it was sent, which tells
	// whether a note on removed lines has been seen to since.
	`CREATE TABLE review_notes (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		project     TEXT NOT NULL,
		agent       TEXT NOT NULL,
		path        TEXT NOT NULL,
		side        TEXT NOT NULL,
		start_line  INTEGER NOT NULL,
		end_line    INTEGER NOT NULL,
		code        TEXT NOT NULL DEFAULT '',
		body        TEXT NOT NULL,
		created_at  INTEGER NOT NULL,
		sent_at     INTEGER NOT NULL DEFAULT 0,
		sent_hash   TEXT NOT NULL DEFAULT '',
		resolved_at INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX review_notes_agent ON review_notes (project, agent)`,
	// Whether this project's agents may run a whole test suite while the
	// installation blocks them (SettingBlockFullSuite, Project.FullTestSuite).
	`ALTER TABLE projects ADD COLUMN full_test_suite INTEGER NOT NULL DEFAULT 0`,
	// StoppedAt, for "remove stopped agents' machines": when the agent's
	// machine was last stopped through AgentBox; 0 when never, or not since
	// this column exists.
	`ALTER TABLE agents ADD COLUMN stopped_at INTEGER NOT NULL DEFAULT 0`,
	// A project secret the lead keeps fresh (a token its own script refreshes):
	// a credential request for it wakes the lead, which may fulfil it from the
	// stored value by name (questions fulfil). Agents' own secrets stay 0.
	`ALTER TABLE secrets ADD COLUMN lead_managed INTEGER NOT NULL DEFAULT 0`,
	// Whether this project hands its GitHub issues labelled agentbox to new
	// agents by itself (Project.PickUpIssues, issues.go). Off by default.
	`ALTER TABLE projects ADD COLUMN pick_up_issues INTEGER NOT NULL DEFAULT 0`,
	// The agent each of a project's GitHub issues was handed to, and the pull
	// request it opened once one is seen, which stays after the agent is
	// retired. job is the create job until the agent is named; one row per
	// issue, the latest hand-off winning.
	`CREATE TABLE issue_agents (
		project    TEXT NOT NULL,
		repo       TEXT NOT NULL,
		number     INTEGER NOT NULL,
		title      TEXT NOT NULL DEFAULT '',
		agent      TEXT NOT NULL DEFAULT '',
		job        TEXT NOT NULL DEFAULT '',
		auto       INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		pr_number  INTEGER NOT NULL DEFAULT 0,
		pr_url     TEXT NOT NULL DEFAULT '',
		pr_state   TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (project, repo, number)
	)`,
	// Detected icons no longer fall back to the GitHub owner's avatar
	// (projecticon): drop the ones already kept, so those projects show their
	// first letter instead. detected_at 0 makes the next read look again, which
	// still finds an icon the repository has; updated_at moves so the app's
	// cache doesn't keep the old image. A chosen icon is untouched.
	`UPDATE project_icons SET detected = NULL, detected_mime = '', detected_from = '', detected_at = 0,
		updated_at = max(updated_at + 1, CAST(strftime('%s','now') AS INTEGER) * 1000)
		WHERE detected_from LIKE 'github.com/%'`,
	// Event triggers (schedules.go, kind 'event'): the event a schedule runs
	// on and, for issue_labeled, the label; on each run, the event it ran
	// for, in a line (event) and where to see it (event_url). schedule_events
	// is every event a trigger has seen, by a key naming it (ci:<sha>,
	// review:<number>, issue:<number>, pr:<number>), so one event fires once:
	// fired is 0 for what was already there when the trigger first looked.
	`ALTER TABLE schedules ADD COLUMN event TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE schedules ADD COLUMN event_label TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE schedule_runs ADD COLUMN event TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE schedule_runs ADD COLUMN event_url TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE schedule_events (
		schedule TEXT NOT NULL,
		key      TEXT NOT NULL,
		project  TEXT NOT NULL,
		fired    INTEGER NOT NULL DEFAULT 0,
		seen_at  INTEGER NOT NULL,
		PRIMARY KEY (schedule, key)
	)`,
	// A paired phone's push notifications (phonepush.go): its Expo push
	// token, what it wants pushed, and its quiet hours, in minutes after
	// midnight in its own time zone. Gone with the phone.
	`CREATE TABLE phone_push (
		phone_id   TEXT PRIMARY KEY REFERENCES phones(id) ON DELETE CASCADE,
		token      TEXT NOT NULL,
		kinds      TEXT NOT NULL,
		quiet_from INTEGER NOT NULL DEFAULT 0,
		quiet_to   INTEGER NOT NULL DEFAULT 0,
		time_zone  TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL
	)`,
	// Leads directing agents on another machine through the hub (peers.go).
	// peer_agents are this machine's agents a lead elsewhere made, and which
	// machine and project its notices go back to; remote_agents are the
	// agents this machine's leads made elsewhere, as their notices last
	// described them, for the app and list_agents.
	`CREATE TABLE peer_agents (
		project        TEXT NOT NULL,
		agent          TEXT NOT NULL,
		origin_id      TEXT NOT NULL,
		origin_name    TEXT NOT NULL,
		origin_project TEXT NOT NULL,
		created_at     INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	`CREATE TABLE remote_agents (
		project      TEXT NOT NULL,
		machine_id   TEXT NOT NULL,
		machine_name TEXT NOT NULL,
		agent        TEXT NOT NULL,
		title        TEXT NOT NULL DEFAULT '',
		branch       TEXT NOT NULL DEFAULT '',
		status       TEXT NOT NULL DEFAULT '',
		summary      TEXT NOT NULL DEFAULT '',
		pr_url       TEXT NOT NULL DEFAULT '',
		updated_at   INTEGER NOT NULL,
		PRIMARY KEY (project, machine_id, agent)
	)`, // Whether this project's Pull requests tab, and the reads that keep its
	// counts, are off (Project.PullsOff). On by default.
	`ALTER TABLE projects ADD COLUMN pulls_off INTEGER NOT NULL DEFAULT 0`,
	// The other icons a look for a project's found in its repository, best
	// first, for the icon picker: their repository-relative paths, one per
	// line, the detected icon's first. Every project looks again once, since
	// the look now walks the tree and finds an app's icon past the usual
	// places, such as desktop/build/icon.svg.
	`ALTER TABLE project_icons ADD COLUMN candidates TEXT NOT NULL DEFAULT ''`,
	`UPDATE project_icons SET detected_at = 0`,
	// The AI tool this project's new agents run when they name none, and the
	// effort, context window and permission mode they start on with it
	// (Project.AgentTool). Empty is what every project did before: Claude Code
	// for the app and the command line, the chat's tool for the chat.
	`ALTER TABLE projects ADD COLUMN agent_tool TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN agent_effort TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN agent_context_window TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN agent_mode TEXT NOT NULL DEFAULT ''`,
	// A project's chat in sessions (leadsessions.go): each a lead conversation
	// of its own on one topic, as many as the user opens, none at all once
	// they have all been deleted. A session's lead is an agents row named
	// LeadSessionName(id) once it is first written to. Every project already
	// chatted with gets one session, "main", which is that chat: its lead row
	// is the one named "lead", so its conversation, HOME and socket stay where
	// they were. created_by_session is the session whose lead made an agent,
	// which its notices go back to; '' is no session's, as every agent made
	// before sessions, or by the user, is.
	`CREATE TABLE lead_sessions (
		project    TEXT NOT NULL,
		id         TEXT NOT NULL,
		topic      TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (project, id)
	)`,
	`INSERT INTO lead_sessions (project, id, topic, created_at)
		SELECT project, 'main', 'Chat', created_at * 1000 FROM agents WHERE role = 'lead' AND name = 'lead'`,
	`ALTER TABLE agents ADD COLUMN created_by_session TEXT NOT NULL DEFAULT ''`,
	// A session opened with no topic (AddUntitledLeadSession) is named from
	// its conversation after its lead's first turn, unless the user names it
	// first: untitled is 1 until one of them does.
	`ALTER TABLE lead_sessions ADD COLUMN untitled INTEGER NOT NULL DEFAULT 0`,
	// The Home chat has sessions too, kept under HomeProject. It gets "main",
	// its chat as it was: "Chat" when it has a conversation, and untitled, to
	// be named by its first turn, when it has none, so a new installation's
	// Home opens on a session to write in.
	`INSERT INTO lead_sessions (project, id, topic, created_at, untitled)
		SELECT '_home', 'main', CASE WHEN used THEN 'Chat' ELSE 'New session' END, CAST(strftime('%s', 'now') AS INTEGER) * 1000, NOT used
		FROM (SELECT EXISTS (SELECT 1 FROM chat_items WHERE project = '_home' AND agent = 'lead') AS used)`,
	// A session closed (CloseLeadSession) is kept, with its conversation, in
	// the chat's history until it is reopened or deleted: closed_at is when, 0
	// while it is open. lead_session_ids is every id a project's sessions ever
	// had, so a new session never takes a closed or deleted one's id, and with
	// it its lead's name, conversation, memory and agents. It is filled from
	// what the sessions deleted before it left behind: their leads' rows, their
	// conversations and what their turns spent.
	`ALTER TABLE lead_sessions ADD COLUMN closed_at INTEGER NOT NULL DEFAULT 0`,
	`CREATE TABLE lead_session_ids (
		project TEXT NOT NULL,
		id      TEXT NOT NULL,
		PRIMARY KEY (project, id)
	)`,
	`INSERT OR IGNORE INTO lead_session_ids (project, id)
		SELECT project, id FROM lead_sessions
		UNION SELECT project, substr(name, 6) FROM agents WHERE role = 'lead' AND name LIKE 'lead.%'
		UNION SELECT project, substr(agent, 6) FROM chat_items WHERE agent LIKE 'lead.%'
		UNION SELECT project, substr(agent, 6) FROM token_usage WHERE agent LIKE 'lead.%'`,
	// Each session has a pastel colour (SessionColors), which the app tints its
	// tab and its agents with. A new one gets one none of the open sessions
	// has; those from before get them in the order they were opened, the open
	// ones first, so they start out different.
	`ALTER TABLE lead_sessions ADD COLUMN color TEXT NOT NULL DEFAULT ''`,
	`UPDATE lead_sessions SET color = (
		SELECT json_extract('["rose","sky","lemon","mint","lilac","peach","teal","lime"]',
			'$[' || ((count(*) - 1) % 8) || ']')
		FROM lead_sessions o
		WHERE o.project = lead_sessions.project
			AND (o.closed_at != 0, o.created_at, o.id) <= (lead_sessions.closed_at != 0, lead_sessions.created_at, lead_sessions.id))`,

	// A chat that has never run starts on the installation's default tool
	// now (agent.LeadChoice), not always on Claude Code. Every chat's first
	// session that ran before is held to the Claude Code it ran, so no
	// conversation changes tool under anyone; the other sessions follow it.
	`UPDATE chats SET tool = 'claude' WHERE tool = '' AND agent = 'lead'`,

	// What average TPS is measured on: the output tokens of a turn's main
	// loop and the time its model spent streaming them, tools and
	// permissions left out (chat's turn.generated). generation_ms, from the
	// first to the last streamed text, also spans the turn's tools and
	// misses what the model said around them, so the average no longer reads
	// it. 0 for every row before this column: they can't be timed again, and
	// TokenTotals and TokenBuckets leave them out.
	`ALTER TABLE token_usage ADD COLUMN timed_output INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE token_usage ADD COLUMN timed_ms INTEGER NOT NULL DEFAULT 0`,

	// Gemini CLI's accounts, as cursor_account is Cursor's: the project's
	// choice and the one an agent holds.
	`ALTER TABLE projects ADD COLUMN gemini_account TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN gemini_account TEXT NOT NULL DEFAULT ''`,

	// The pull requests the user marked "Resolved — merge when CI is green"
	// in the review: the daemon merges each once its checks pass, from the
	// pull request watch, so it outlives the app being closed and the daemon
	// restarting. head_sha is the commit the user saw, fingerprint the verdict
	// it recorded; error is why it was given up, kept until the user dismisses
	// it or tries again, and a row goes when its pull request is merged or
	// closed.
	`CREATE TABLE pr_merge_when_green (
		project     TEXT NOT NULL,
		number      INTEGER NOT NULL,
		agent       TEXT NOT NULL DEFAULT '',
		method      TEXT NOT NULL,
		head_sha    TEXT NOT NULL DEFAULT '',
		fingerprint TEXT NOT NULL DEFAULT '',
		error       TEXT NOT NULL DEFAULT '',
		at          INTEGER NOT NULL,
		failed_at   INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (project, number)
	)`,

	// Agents' goals (Settings → Experimental, agent goals): one per agent,
	// either its AI tool's own /goal as its chat reported it (source
	// "tool"), or the one create_agent gave it, whose checks (a JSON list
	// of api.GoalCheck) the daemon runs after each turn, sending the agent
	// back at most budget times. Gone with the agent when it is archived.
	`CREATE TABLE agent_goals (
		project       TEXT NOT NULL,
		agent         TEXT NOT NULL,
		objective     TEXT NOT NULL,
		source        TEXT NOT NULL,
		status        TEXT NOT NULL,
		checks        TEXT NOT NULL DEFAULT '[]',
		checked       INTEGER NOT NULL DEFAULT 0,
		last_unmet    TEXT NOT NULL DEFAULT '',
		budget        INTEGER NOT NULL DEFAULT 0,
		continuations INTEGER NOT NULL DEFAULT 0,
		updated_at    INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,

	// A session forked from another (POST /v1/projects/{p}/sessions with
	// forkFrom) or continued from one: the session it came from, and for a
	// fork the message of that one's it was cut at. Kept as ids, not a key:
	// the parent can be deleted, and the child says so.
	`ALTER TABLE lead_sessions ADD COLUMN parent TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE lead_sessions ADD COLUMN parent_item TEXT NOT NULL DEFAULT ''`,

	// When each chat session was last on screen, in any window or on the
	// phone, for its unread mark (sessionseen.go). Kept apart from
	// lead_sessions: a Home session has no row there.
	`CREATE TABLE lead_session_seen (
		project TEXT NOT NULL,
		session TEXT NOT NULL,
		seen_at INTEGER NOT NULL,
		PRIMARY KEY (project, session)
	)`,

	// A chat session settles into the history by itself once its agents'
	// work is in (daemon/sessionsettle.go): settled marks one closed that
	// way, reopened_at is when it was last reopened or woken, which its idle
	// time counts from as well as its last message, and snoozed_until hides
	// an open one from the tabs until then (0 for not snoozed).
	// archived_agents.created_by_session keeps whose an agent was once its
	// machine is gone, its pull request still the session's.
	// projects.settle_hours is how long a session waits idle: 0 for the
	// default, DefaultSettleHours, and below 0 for never.
	`ALTER TABLE lead_sessions ADD COLUMN snoozed_until INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE lead_sessions ADD COLUMN reopened_at INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE lead_sessions ADD COLUMN settled INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE archived_agents ADD COLUMN created_by_session TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN settle_hours INTEGER NOT NULL DEFAULT 0`,
	// A chat's tabs: pinned ones first, then each where it was dragged to
	// (LeadSession.Pinned, Order). tab_order 0, every session's until its
	// tabs are first reordered, falls back to when it was opened.
	`ALTER TABLE lead_sessions ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE lead_sessions ADD COLUMN tab_order INTEGER NOT NULL DEFAULT 0`,

	// A mark to merge when green stays armed through red checks, conflicts
	// and new commits (mergewhengreen.go): waiting is what it waits on now
	// (checks, failing, conflict, draft, retry) and detail what says more
	// (the failing checks, GitHub's message); trouble_since is when it was
	// first seen unmergeable and bad_heads how many heads were, bad_head the
	// last, which the give-up limits count.
	`ALTER TABLE pr_merge_when_green ADD COLUMN waiting TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE pr_merge_when_green ADD COLUMN detail TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE pr_merge_when_green ADD COLUMN trouble_since INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE pr_merge_when_green ADD COLUMN bad_heads INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE pr_merge_when_green ADD COLUMN bad_head TEXT NOT NULL DEFAULT ''`,
	// A question from the Home chat to a project's lead is a thread too
	// (daemon/homeapi.go): project_session is the Home chat's session that
	// asked, which the answer wakes, and peer_session the lead's session that
	// was asked, which answers. Threads between two leads leave both empty.
	`ALTER TABLE project_threads ADD COLUMN project_session TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE project_threads ADD COLUMN peer_session TEXT NOT NULL DEFAULT ''`,

	// A chat item is rewritten as it changes — an answer while it streams, a
	// tool call as it runs — and the trigger above took every rewrite's text
	// out of chat_items_fts and put it back, trigram by trigram, even when it
	// was the same text, all inside the writer's hold on the lock. Only a
	// change to what is searched touches the index now.
	`DROP TRIGGER chat_items_fts_update`,
	`CREATE TRIGGER chat_items_fts_update AFTER UPDATE ON chat_items
		WHEN old.search_text IS NOT new.search_text OR old.rowid != new.rowid BEGIN
		INSERT INTO chat_items_fts (chat_items_fts, rowid, search_text)
			SELECT 'delete', old.rowid, old.search_text WHERE old.search_text IS NOT NULL;
		INSERT INTO chat_items_fts (rowid, search_text)
			SELECT new.rowid, new.search_text WHERE new.search_text IS NOT NULL;
	END`,

	// An agent On hold (daemon/admission.go): its machine stopped, or not
	// yet booted, until the VM has the memory for it (HoldMemory), or until
	// something touches it after it sat idle (HoldIdle); hold_at is since
	// when. '' is not on hold.
	`ALTER TABLE agents ADD COLUMN hold TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN hold_at INTEGER NOT NULL DEFAULT 0`,

	// Other apps paired over remote MCP (mcppairings.go, daemon/remotemcp.go):
	// what each may do, and in which projects ('[]' is all of them). The hub
	// holds their tokens; this is what the machine itself allows.
	`CREATE TABLE mcp_pairings (
		id           TEXT PRIMARY KEY,
		hub          TEXT NOT NULL,
		label        TEXT NOT NULL,
		client       TEXT NOT NULL DEFAULT '',
		access       TEXT NOT NULL,
		projects     TEXT NOT NULL DEFAULT '[]',
		created_at   INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0
	)`,
	// projects.ios_forward_ports are the ports its agents may forward to the
	// Mac's localhost for the iOS Simulator, comma-separated: none until the
	// user names them.
	`ALTER TABLE projects ADD COLUMN ios_forward_ports TEXT NOT NULL DEFAULT ''`,
	// questions.ports are the ports an iOS ports request asks the user to
	// let the project's agents forward to the Mac, comma-separated.
	`ALTER TABLE questions ADD COLUMN ports TEXT NOT NULL DEFAULT ''`,
	// GitHub Copilot CLI's accounts, as gemini_account is Gemini CLI's: the
	// project's choice and the one an agent holds.
	`ALTER TABLE projects ADD COLUMN copilot_account TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN copilot_account TEXT NOT NULL DEFAULT ''`,
	// The Work page reads the archive a page at a time (ArchivedPage), and an
	// install has every agent it ever had in it: the order it pages in, most
	// recently archived first and then by project and name, of one project
	// and of every one (which archived_agents_by_time, on the time alone, is
	// a prefix of); how many each pull request state keeps, from an index
	// alone; and the few whose pull request is still open, which are read
	// again from GitHub behind the page.
	`CREATE INDEX archived_agents_by_project_time ON archived_agents (project, archived_at DESC, name)`,
	`CREATE INDEX archived_agents_by_time_name ON archived_agents (archived_at DESC, project, name)`,
	`DROP INDEX archived_agents_by_time`,
	`CREATE INDEX archived_agents_by_pr ON archived_agents (project, pr_state, pr_number)`,
	`CREATE INDEX archived_agents_open_prs ON archived_agents (archived_at DESC, project, name) WHERE pr_state = 'open'`,
	// project_sections.color is a sidebar section's colour, one of
	// SectionColors, '' for none: what every section made before colours has.
	`ALTER TABLE project_sections ADD COLUMN color TEXT NOT NULL DEFAULT ''`,
	// project_sections.description is a line about the section, '' for none:
	// the sidebar shows it as the section's tooltip.
	`ALTER TABLE project_sections ADD COLUMN description TEXT NOT NULL DEFAULT ''`,
	// A project's todo list (todos.go): what the user, or the lead, means to
	// get done, in the order they put it. Not the task graph #250 dropped:
	// no statuses, subtasks or blocking edges, and nothing writes a todo on
	// its own. position is its place in the list, 1..n; job and agent are
	// the agent a todo was handed to, once it was, done_at when it was
	// checked off, 0 while it is open.
	`CREATE TABLE todos (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		text       TEXT NOT NULL,
		done       INTEGER NOT NULL DEFAULT 0,
		position   INTEGER NOT NULL,
		agent      TEXT NOT NULL DEFAULT '',
		job        TEXT NOT NULL DEFAULT '',
		created_by TEXT NOT NULL DEFAULT 'user',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		done_at    INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX todos_by_project ON todos (project, position)`,
	// memories.source is where a memory came from: '' for AgentBox's own,
	// 'repository' for one read from the project's checkout, a file under
	// .agentbox/memories that a co-worker shared (internal/memory/repo.go);
	// source_path is that file, relative to the checkout. Imported rows are
	// rewritten from their files, and go when their file does.
	`ALTER TABLE memories ADD COLUMN source TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE memories ADD COLUMN source_path TEXT NOT NULL DEFAULT ''`,
	// A chat's tab groups (sessiongroups.go): each a button in the row with
	// its sessions in a menu, or spread as tabs after it when not collapsed,
	// in the order position says. lead_sessions.tab_group is the group a
	// session is in, '' for none; a closed one keeps it for when it is
	// reopened, and a group goes once no session is in it.
	`CREATE TABLE lead_session_groups (
		project   TEXT NOT NULL,
		id        TEXT NOT NULL,
		name      TEXT NOT NULL DEFAULT '',
		color     TEXT NOT NULL DEFAULT '',
		collapsed INTEGER NOT NULL DEFAULT 1,
		position  INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (project, id)
	)`,
	`ALTER TABLE lead_sessions ADD COLUMN tab_group TEXT NOT NULL DEFAULT ''`,
	// running_turns.held is a turn AgentBox didn't carry on after it stopped
	// unexpectedly, or after too many restarts in a row: it waits for the
	// user's Resume all, and a later daemon leaves it waiting.
	`ALTER TABLE running_turns ADD COLUMN held INTEGER NOT NULL DEFAULT 0`,
	// How many times in a row AgentBox carried an agent's (or a chat's) work
	// on by itself as it started (daemon/restart.go), and when it last did:
	// a run of them each within the window of the last is a crash loop, and
	// one past the cap waits for the user. Kept across restarts, which is
	// what it counts.
	`CREATE TABLE auto_resumes (
		project TEXT NOT NULL,
		agent   TEXT NOT NULL,
		count   INTEGER NOT NULL DEFAULT 0,
		last_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (project, agent)
	)`,
	// Where an agent's time goes (timing.go): one row per chat turn (kind
	// turn), per tool call in one (tool) and per heavy command (command),
	// written in batches off the path of what they time and kept for
	// KeepTiming. started_at is unix milliseconds and ms the wall time;
	// the rest is what that kind has, 0 or '' otherwise. A turn's model_ms
	// is how long its model took from each request to its last token,
	// first_token_ms the wait for the first call's first token and ttft_ms
	// those waits over every call, start_ms from the message to the prompt
	// reaching the tool, and tool_ms the time at least one of its main
	// loop's tools ran. A tool's sub is the subagent that ran it, '' for
	// the main loop. A command's exit_code is -1 when it didn't say.
	`CREATE TABLE timing (
		id             INTEGER PRIMARY KEY,
		kind           TEXT NOT NULL,
		project        TEXT NOT NULL,
		agent          TEXT NOT NULL,
		agent_id       TEXT NOT NULL DEFAULT '',
		ai             TEXT NOT NULL DEFAULT '',
		turn           TEXT NOT NULL DEFAULT '',
		name           TEXT NOT NULL DEFAULT '',
		detail         TEXT NOT NULL DEFAULT '',
		sub            TEXT NOT NULL DEFAULT '',
		status         TEXT NOT NULL DEFAULT '',
		started_at     INTEGER NOT NULL,
		ms             INTEGER NOT NULL DEFAULT 0,
		start_ms       INTEGER NOT NULL DEFAULT 0,
		model_ms       INTEGER NOT NULL DEFAULT 0,
		first_token_ms INTEGER NOT NULL DEFAULT 0,
		ttft_ms        INTEGER NOT NULL DEFAULT 0,
		model_calls    INTEGER NOT NULL DEFAULT 0,
		tool_ms        INTEGER NOT NULL DEFAULT 0,
		tool_calls     INTEGER NOT NULL DEFAULT 0,
		jobs           INTEGER NOT NULL DEFAULT 0,
		exit_code      INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX timing_by_time ON timing (kind, started_at)`,
	`CREATE INDEX timing_by_agent ON timing (project, agent, kind, started_at)`,
	// Each project's learned run peak (internal/runslots): how much memory
	// an agent's machine reached while it held a run slot, which is how
	// many of that project's runs the VM fits at once.
	`CREATE TABLE run_peaks (
		project TEXT PRIMARY KEY,
		bytes   INTEGER NOT NULL DEFAULT 0,
		runs    INTEGER NOT NULL DEFAULT 0,
		at      INTEGER NOT NULL DEFAULT 0
	)`,
	// An agent's task until its AI tool has it (agenttasks.go): kept from the
	// moment the agent's row is added, so a create AgentBox's stop cuts short
	// — the daemon killed, the VM going down — still has it to send.
	`CREATE TABLE agent_tasks (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		text       TEXT NOT NULL,
		goal       TEXT NOT NULL DEFAULT '',
		by_lead    INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	// An MCP pairing made for an app that reaches this machine without a
	// hub (internal/daemon/remotemcplocal.go): route is "local" (a loopback
	// address of the computer) or "tunnel" (the tunnel phones use), and
	// token_hash its bearer token's hash. A hub's pairing has neither.
	`ALTER TABLE mcp_pairings ADD COLUMN route TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE mcp_pairings ADD COLUMN token_hash TEXT NOT NULL DEFAULT ''`,
	`CREATE INDEX mcp_pairings_by_token ON mcp_pairings (token_hash) WHERE token_hash != ''`,
	// Other AgentBoxes paired to reach some of this machine's projects
	// (share.go): only their token's hash is kept. projects is a
	// comma-separated list of slugs, unless all_projects; slots is how many
	// agents each may have running here, -1 for SettingShareSlots.
	`CREATE TABLE share_peers (
		id           TEXT PRIMARY KEY,
		name         TEXT NOT NULL,
		token_hash   TEXT NOT NULL UNIQUE,
		created_at   INTEGER NOT NULL,
		last_seen_at INTEGER NOT NULL DEFAULT 0,
		last_addr    TEXT NOT NULL DEFAULT '',
		all_projects INTEGER NOT NULL DEFAULT 0,
		projects     TEXT NOT NULL DEFAULT '',
		slots        INTEGER NOT NULL DEFAULT -1
	)`,
	// The agents a paired AgentBox made here, which its slots count.
	`CREATE TABLE share_peer_agents (
		peer_id    TEXT NOT NULL REFERENCES share_peers(id) ON DELETE CASCADE,
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	// The other AgentBoxes this one paired with, whose shared projects it
	// shows (share.go): their address, and the token they gave it, sealed by
	// internal/secrets.
	`CREATE TABLE share_remotes (
		id         TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		url        TEXT NOT NULL,
		token      BLOB NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	// "Pause whole agents for memory" (Settings → Experimental) is gone: it
	// could leave agents frozen and boots waiting until a restart. Its switch
	// and the boots it measured go; the agents it had frozen
	// (agent_freeze_frozen) are left for the daemon to thaw as it starts.
	`DELETE FROM settings WHERE key IN ('agent_freeze', 'boot_costs')`,
	// Run slots are gone (an agent's app, desktop and recordings start when
	// asked, 24 Nov 2026): the run peaks they learned go with them.
	`DROP TABLE IF EXISTS run_peaks`,
	// Whether a paired AgentBox may run the agents its messages ask for on
	// its own computer (sharemachines.go), on by default.
	`ALTER TABLE share_peers ADD COLUMN own_machine INTEGER NOT NULL DEFAULT 1`,
	// Who sent a message through a paired AgentBox (sharepeople.go): the
	// item's author, kept in its JSON, read out as a column for what a
	// peer spent (SharePeerUsage). '' is someone on this machine.
	`ALTER TABLE chat_items ADD COLUMN author TEXT GENERATED ALWAYS AS (
		CASE WHEN json_valid(data) THEN coalesce(json_extract(data, '$.author.id'), '') ELSE '' END) VIRTUAL`,
	// Who answered a question, when a paired AgentBox did (answered_by is
	// then "user"): its id and the name it had.
	`ALTER TABLE questions ADD COLUMN author_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE questions ADD COLUMN author_name TEXT NOT NULL DEFAULT ''`,
	// What a paired AgentBox may do in the projects it reaches: view, chat,
	// or full (chat, make agents, merge and open pull requests). Peers
	// paired before had everything.
	`ALTER TABLE share_peers ADD COLUMN access TEXT NOT NULL DEFAULT 'full'`,
	// The seconds each of a peer's agents has run here, counted a minute at
	// a time while it runs (shareMeter).
	`ALTER TABLE share_peer_agents ADD COLUMN run_seconds INTEGER NOT NULL DEFAULT 0`,
	// What each paired AgentBox did here, newest last, for Settings → Share:
	// kind is what (api.ShareActivity), agent and detail what it was done to.
	`CREATE TABLE share_activity (
		id      INTEGER PRIMARY KEY,
		peer_id TEXT NOT NULL,
		at      INTEGER NOT NULL,
		kind    TEXT NOT NULL,
		project TEXT NOT NULL DEFAULT '',
		agent   TEXT NOT NULL DEFAULT '',
		detail  TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX share_activity_by_peer ON share_activity (peer_id, id)`,
	// Where each paired AgentBox said it can be reached, space-separated, so
	// this machine can tell it its new address when that changes
	// (shareaddress.go). '' for one that paired before, or has no address.
	`ALTER TABLE share_peers ADD COLUMN urls TEXT NOT NULL DEFAULT ''`,
	// What was written in a shared project while its owner couldn't be
	// reached (shareoutbox.go), waiting to be sent to it in order (by id):
	// the owner's path and the body as it gets them, the key that makes
	// sending one twice do it once, and what the app shows of it. error is
	// why the owner refused it once back; the row then stays to be read.
	`CREATE TABLE share_outbox (
		id          INTEGER PRIMARY KEY,
		remote_id   TEXT NOT NULL REFERENCES share_remotes(id) ON DELETE CASCADE,
		send_key    TEXT NOT NULL,
		kind        TEXT NOT NULL,
		local_name  TEXT NOT NULL,
		chat        TEXT NOT NULL DEFAULT '',
		question    TEXT NOT NULL DEFAULT '',
		to_agent    TEXT NOT NULL DEFAULT '',
		path        TEXT NOT NULL,
		body        BLOB NOT NULL,
		text        TEXT NOT NULL DEFAULT '',
		attachments INTEGER NOT NULL DEFAULT 0,
		created_at  INTEGER NOT NULL,
		error       TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX share_outbox_by_remote ON share_outbox (remote_id, id)`,
	// The session of the other machine's project chat whose lead made a peer
	// agent, which its notices go back to; '' for one made before, whose
	// notices go to the session most recently active there.
	`ALTER TABLE peer_agents ADD COLUMN origin_session TEXT NOT NULL DEFAULT ''`,
	// What one worker of each tool (go test, vitest, npm test…) takes in
	// each project, learned from its heavy commands that finished
	// (agent.LearnPerWorker): bytes, and how many runs taught it.
	`CREATE TABLE worker_memory (
		project    TEXT NOT NULL,
		tool       TEXT NOT NULL,
		per_worker INTEGER NOT NULL,
		runs       INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (project, tool)
	)`,
	// Whether a paired AgentBox may sync with this one (internal/daemon/sync.go):
	// copy the data of the projects it reaches, and merge its own into them
	// and add its projects here. Off until the owner says so.
	`ALTER TABLE share_peers ADD COLUMN sync INTEGER NOT NULL DEFAULT 0`,
	// Global secrets: the secrets rows of project "*" (GlobalProject) and no
	// agent, which every agent of every project gets unless its project or itself has its
	// own of the name (agent > project > global, package secrets). The rows
	// need no column of their own; this index serves the one lookup they add,
	// every scope's row of one name (SecretsNamed), so a global secret can say
	// who overrides it.
	`CREATE INDEX secrets_by_name ON secrets (name, project, agent)`,
	// Whether the project skips the review of an agent's work before its
	// lead hears it finished (daemon/finishreview.go): 0, so on by default.
	`ALTER TABLE projects ADD COLUMN finish_review_off INTEGER NOT NULL DEFAULT 0`,
	// Where a project's new agents run: "" is this machine, "pool:<name>" a
	// hub's pool (package pool). And where each agent runs, with the hub's
	// placement ID while it holds one.
	`ALTER TABLE projects ADD COLUMN placement TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN placement TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE agents ADD COLUMN pool_placement TEXT NOT NULL DEFAULT ''`,
	// The projects each pool serves (until places.go): a pool allows none
	// until some are chosen, so the projects and agents already placed on one
	// keep it.
	`CREATE TABLE pool_projects (
		pool TEXT NOT NULL,
		project TEXT NOT NULL,
		PRIMARY KEY (pool, project)
	)`,
	`INSERT OR IGNORE INTO pool_projects (pool, project)
		SELECT substr(placement, 6), name FROM projects WHERE placement LIKE 'pool:%'
		UNION SELECT substr(placement, 6), project FROM agents WHERE placement LIKE 'pool:%'`,
	// The running cost Claude Code last reported for a chat's session, which
	// it carries into a resume of that session (Chat.SessionCost).
	`ALTER TABLE chats ADD COLUMN session_cost REAL NOT NULL DEFAULT 0`,
	// What a past agent's kept branch changed, and the commit it was measured
	// at (ArchivedChanges): the Work page lists it for every row, and a git
	// diff for each was most of a cold daemon's first page.
	`ALTER TABLE archived_agents ADD COLUMN changes_commit TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE archived_agents ADD COLUMN changes_files INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE archived_agents ADD COLUMN changes_insertions INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE archived_agents ADD COLUMN changes_deletions INTEGER NOT NULL DEFAULT 0`,
	// An agent's Media list, newest first, read from its own items: with only
	// media_by_project, it walked the whole project's for them, all of it for
	// an agent whose items are old.
	`CREATE INDEX media_by_agent_time ON media (project, agent, created_at, id)`,
	`DROP INDEX media_by_agent`, // media_by_agent_time's first three columns
	// The counts on a Media view's filters (MediaTallies) read this rather
	// than the table; and an agent's list of one kind reads its newest of it.
	`CREATE INDEX media_tallies ON media (project, agent, kind, created_at, id, size, favorite)`,
	// Leads talking across paired AgentBoxes (daemon/pairedleads.go). On a
	// peer, the projects of its own whose leads the owner's leads may
	// message (none until the user picks some); on the owner, the same list
	// as the peer last said it.
	`ALTER TABLE share_remotes ADD COLUMN lead_projects TEXT NOT NULL DEFAULT '[]'`,
	`ALTER TABLE share_peers ADD COLUMN lead_projects TEXT NOT NULL DEFAULT '[]'`,
	// What the other AgentBox's lead sent this one: by its key, each kept
	// once, so one sent again is not done twice; held while this machine's
	// user hasn't yet let the two projects talk, done once delivered or
	// refused. origin is the remote's id or the peer's.
	`CREATE TABLE paired_lead_ops (
		op_key     TEXT PRIMARY KEY,
		origin     TEXT NOT NULL,
		project    TEXT NOT NULL,
		peer       TEXT NOT NULL,
		status     TEXT NOT NULL,
		body       BLOB NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX paired_lead_ops_held ON paired_lead_ops (status, project, peer, created_at)`,
	// On an owner, what its leads send a peer's leads, in order (by id),
	// until the peer says it has it: its event stream carries each, and
	// every one not yet acknowledged again when it connects.
	`CREATE TABLE share_downbox (
		id         INTEGER PRIMARY KEY,
		peer_id    TEXT NOT NULL REFERENCES share_peers(id) ON DELETE CASCADE,
		op_key     TEXT NOT NULL UNIQUE,
		body       BLOB NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX share_downbox_by_peer ON share_downbox (peer_id, id)`,
	// The lead's standing instructions were "Agent preference:" memories,
	// found by a search before each create_agent, until they had a kind of
	// their own that its brief renders every time (memory.KindInstruction).
	`UPDATE memories SET kind = 'instruction' WHERE title LIKE 'Agent preference:%'`,
	// Who wrote each memory (internal/memory/author.go): 'user', 'lead',
	// 'agent' or 'distilled', which search and the context builder weigh and
	// which decides whether a later memory may replace it. Rows from before
	// are guessed: what a distillation or a compaction wrote names its event,
	// a shared file is anybody's, an AgentBox-wide memory with no origin came
	// from the user's own socket, and the rest are the lead's, which wrote
	// nearly all of them through remember.
	`ALTER TABLE memories ADD COLUMN author TEXT NOT NULL DEFAULT 'agent'`,
	`UPDATE memories SET author = CASE
		WHEN source_event_id IN (SELECT id FROM events WHERE type IN ('memory_consolidated', 'conversation_compacted')) THEN 'distilled'
		WHEN source = 'repository' THEN 'agent'
		WHEN project = '*' AND origin = '' THEN 'user'
		ELSE 'lead' END`,
	// May a paired AgentBox send this one its agents (internal/daemon/
	// movepeer.go): off until the owner says so, as a moved agent becomes
	// one of this machine's, running here on its AI accounts.
	`ALTER TABLE share_peers ADD COLUMN agents INTEGER NOT NULL DEFAULT 0`,
	// The agents that arrived from a paired AgentBox, by the id of the move
	// that sent each: what the sender asks for when it didn't hear the answer
	// to a move, so it retires its copy only when this one has it.
	`CREATE TABLE agent_arrivals (
		id         TEXT PRIMARY KEY,
		peer_id    TEXT NOT NULL,
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		at         INTEGER NOT NULL
	)`,
	// The Case Review (reviewcases.go): an agent's case, as the finish
	// reviewer wrote it for its latest finish (only the latest is kept), and
	// the user's marks on its claims, kept against the finish they were made
	// on.
	`CREATE TABLE review_cases (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		finish     TEXT NOT NULL,
		body       TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	`CREATE TABLE review_marks (
		project TEXT NOT NULL,
		agent   TEXT NOT NULL,
		finish  TEXT NOT NULL,
		claim   TEXT NOT NULL,
		mark    TEXT NOT NULL,
		at      INTEGER NOT NULL,
		PRIMARY KEY (project, agent, finish, claim)
	)`,
	// Review notes on media and claims, besides lines of the diff: target
	// says which; at_seconds is -1 when a media note names no moment.
	`ALTER TABLE review_notes ADD COLUMN target TEXT NOT NULL DEFAULT 'diff'`,
	`ALTER TABLE review_notes ADD COLUMN media_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE review_notes ADD COLUMN rect TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE review_notes ADD COLUMN at_seconds REAL NOT NULL DEFAULT -1`,
	`ALTER TABLE review_notes ADD COLUMN claim TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE review_notes ADD COLUMN claim_text TEXT NOT NULL DEFAULT ''`,
	// What an agent claims its work does, in its own words (claims.go): the
	// case's first claims, which its media names as proof.
	`CREATE TABLE agent_claims (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		id         TEXT NOT NULL,
		text       TEXT NOT NULL,
		kind       TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent, id)
	)`,
	// Round two of a review (L3 of the Case Review, reviewround.go): each
	// Send back, with the work it was on (its finish and branch tip), the
	// media the user saw and the notes it sent; and the agent's answer to
	// each note. Media a round saw that its agent deletes, to record it
	// again, is moved to superseded_media rather than deleted, so round two
	// can be compared with it.
	`CREATE TABLE review_rounds (
		project TEXT NOT NULL,
		agent   TEXT NOT NULL,
		finish  TEXT NOT NULL,
		tip     TEXT NOT NULL DEFAULT '',
		media   TEXT NOT NULL DEFAULT '[]',
		notes   TEXT NOT NULL DEFAULT '[]',
		asked   TEXT NOT NULL DEFAULT '',
		at      INTEGER NOT NULL,
		PRIMARY KEY (project, agent, at)
	)`,
	`ALTER TABLE review_notes ADD COLUMN answer TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE review_notes ADD COLUMN answered_at INTEGER NOT NULL DEFAULT 0`,
	`CREATE TABLE superseded_media (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		kind       TEXT NOT NULL,
		name       TEXT NOT NULL,
		file       TEXT NOT NULL DEFAULT '',
		mime       TEXT NOT NULL DEFAULT '',
		size       INTEGER NOT NULL DEFAULT 0,
		sha256     TEXT NOT NULL DEFAULT '',
		source     TEXT NOT NULL,
		text       TEXT NOT NULL DEFAULT '',
		meta       TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL,
		orphaned_at INTEGER NOT NULL DEFAULT 0,
		favorite   INTEGER NOT NULL DEFAULT 0
	)`,
	// Agent lifecycle hooks (hooks.go): a connector's tool called before an
	// agent is created or after it is retired, and what each call did. A
	// before_create run is also what that agent's after_retire hooks read.
	`CREATE TABLE hooks (
		id         TEXT PRIMARY KEY,
		project    TEXT NOT NULL,
		name       TEXT NOT NULL,
		event      TEXT NOT NULL,
		connector  TEXT NOT NULL,
		tool       TEXT NOT NULL,
		arguments  TEXT NOT NULL DEFAULT '{}',
		required   INTEGER NOT NULL DEFAULT 0,
		timeout_s  INTEGER NOT NULL DEFAULT 0,
		created_by TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		UNIQUE (project, name)
	)`,
	`CREATE TABLE hook_runs (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		project     TEXT NOT NULL,
		hook        TEXT NOT NULL,
		hook_name   TEXT NOT NULL,
		event       TEXT NOT NULL,
		agent       TEXT NOT NULL DEFAULT '',
		test        INTEGER NOT NULL DEFAULT 0,
		ok          INTEGER NOT NULL,
		error       TEXT NOT NULL DEFAULT '',
		arguments   TEXT NOT NULL DEFAULT '',
		result      TEXT NOT NULL DEFAULT '',
		result_json TEXT NOT NULL DEFAULT '',
		at          INTEGER NOT NULL,
		duration_ms INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX hook_runs_agent ON hook_runs (project, agent, event)`,
	`CREATE INDEX hook_runs_hook ON hook_runs (hook, id)`,
	// A pool agent's chat runs detached in its runner (pooldetached.go):
	// what the daemon reattaches to it by after a restart.
	`CREATE TABLE pool_chats (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		placement  TEXT NOT NULL,
		exec_id    TEXT NOT NULL,
		output_at  INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	// An agent's review title and description (reviewheadlines.go): made
	// once, by the cheap model or by whoever set them.
	`CREATE TABLE review_headlines (
		project     TEXT NOT NULL,
		agent       TEXT NOT NULL,
		title       TEXT NOT NULL,
		description TEXT NOT NULL,
		bullets     TEXT NOT NULL DEFAULT '[]',
		source      TEXT NOT NULL,
		at          INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	// The finish the user opened in the review after a Send back
	// (reviewrounds.go): until they do, the work it came back with is
	// "Updated" in the list.
	`ALTER TABLE review_rounds ADD COLUMN seen TEXT NOT NULL DEFAULT ''`,
	// A phone signed in to this machine's hub account reached it through the
	// hub (removed; see the DROP of phones_hub_revoked below): hub_session is the hub's ID of its session, which
	// the hub tells the daemon on each of its requests, and hub_account who
	// signed in. A revoked one is remembered, so its session can't come back.
	`ALTER TABLE phones ADD COLUMN hub_session TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE phones ADD COLUMN hub_account TEXT NOT NULL DEFAULT ''`,
	`CREATE UNIQUE INDEX phones_hub_session ON phones (hub_session) WHERE hub_session != ''`,
	`CREATE TABLE phones_hub_revoked (
		hub_session TEXT PRIMARY KEY,
		name        TEXT NOT NULL,
		at          INTEGER NOT NULL
	)`,
	// When a Claude Code chat last went idle, in Unix milliseconds, and its
	// context then (Chat.IdleSince, Chat.IdleContext): a daemon that starts
	// after its prompt cache expired knows to carry it on from a summary.
	`ALTER TABLE chats ADD COLUMN idle_since INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE chats ADD COLUMN idle_context INTEGER NOT NULL DEFAULT 0`,
	// The hook variables an agent was created with (Agent.HookVars), a JSON
	// object of strings: its lifecycle hooks' templates read them as
	// {{vars.<name>}}.
	`ALTER TABLE agents ADD COLUMN hook_vars TEXT NOT NULL DEFAULT ''`,
	// A hook's condition on those (Hook.When): "" always runs.
	`ALTER TABLE hooks ADD COLUMN run_when TEXT NOT NULL DEFAULT ''`,
	// An after_retire run claimed but not yet made (HookRun.Pending): what
	// the daemon needs to make it, so one a restart interrupted still runs.
	// "" is a finished run.
	`ALTER TABLE hook_runs ADD COLUMN pending TEXT NOT NULL DEFAULT ''`,
	// A pending run whose call began (HookRun.Started): a restart doesn't
	// make it again, since the call may have been made.
	`ALTER TABLE hook_runs ADD COLUMN started INTEGER NOT NULL DEFAULT 0`,
	// AgentBox Connect (connect.go): the session a Connect device redeemed
	// is a phone like any other, marked with its device key, so revoking
	// the device or signing out of Connect ends it. connect_keys are the
	// device keys approved while new devices need approval.
	`ALTER TABLE phones ADD COLUMN connect_key TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE connect_keys (
		jkt         TEXT PRIMARY KEY,
		name        TEXT NOT NULL,
		approved_at INTEGER NOT NULL
	)`,
	// The hub's phone sign-in is gone (AgentBox Connect replaced it): nothing
	// reads phones_hub_revoked any more. The hub_session and hub_account
	// columns of phones, and their index, stay, unused.
	`DROP TABLE phones_hub_revoked`,
	// A Connect session another computer of the account redeemed says which
	// computer, so its lead may direct agents here (connectlead.go); a phone's
	// stays ''.
	`ALTER TABLE phones ADD COLUMN connect_machine TEXT NOT NULL DEFAULT ''`,
	// Computer sync (projectsync.go in the daemon): which projects are kept in
	// step across the user's Connect computers, the records each holds — its
	// own and copies of the others' — and how each other computer last
	// answered. A sync request is told to be from one of the account's
	// computers by the session's connect_machine.
	`CREATE TABLE sync_projects (
		project    TEXT PRIMARY KEY,
		sync_id    TEXT NOT NULL UNIQUE,
		owner      TEXT NOT NULL,
		owner_name TEXT NOT NULL DEFAULT '',
		enabled    INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL
	)`,
	`CREATE TABLE sync_records (
		sync_id    TEXT NOT NULL,
		owner      TEXT NOT NULL,
		kind       TEXT NOT NULL,
		key        TEXT NOT NULL,
		seq        INTEGER NOT NULL,
		deleted    INTEGER NOT NULL DEFAULT 0,
		fp         TEXT NOT NULL DEFAULT '',
		hash       TEXT NOT NULL DEFAULT '',
		body       BLOB,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (sync_id, owner, kind, key)
	)`,
	`CREATE INDEX sync_records_seq ON sync_records (sync_id, owner, seq)`,
	`CREATE TABLE sync_peers (
		sync_id     TEXT NOT NULL,
		machine_id  TEXT NOT NULL,
		name        TEXT NOT NULL DEFAULT '',
		last_synced INTEGER NOT NULL DEFAULT 0,
		last_try    INTEGER NOT NULL DEFAULT 0,
		error       TEXT NOT NULL DEFAULT '',
		approval    TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (sync_id, machine_id)
	)`,
	// Continuing an agent another computer ran (the daemon's continuehere.go):
	// this computer's own say on a synced agent's line, by its id. generation
	// is when it took the agent on, which is how every computer tells the
	// copy that carries on from those it superseded; continued_from the
	// computer it took it from and took the commit it started from. On the
	// computer it left, handed_to and left_ref say where it went and where the
	// work it had there went; left_noted is the left_ref the computer carrying
	// on has told its chat of.
	`CREATE TABLE sync_agents (
		sync_id        TEXT NOT NULL,
		agent_id       TEXT NOT NULL,
		generation     INTEGER NOT NULL DEFAULT 0,
		continued_from TEXT NOT NULL DEFAULT '',
		took           TEXT NOT NULL DEFAULT '',
		handed_to      TEXT NOT NULL DEFAULT '',
		left_ref       TEXT NOT NULL DEFAULT '',
		left_noted     TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (sync_id, agent_id)
	)`,
	// The accounts of each AI tool a project's agents and chat may use, one
	// place for every tool (Settings → AI accounts): "key=a|b;key=c", a key
	// being a tool or "opencode/<provider>" (state.AccountLists). A tool with
	// no list may use every account, as every tool but Claude Code could.
	`ALTER TABLE projects ADD COLUMN allowed_accounts TEXT NOT NULL DEFAULT ''`,
	// Claude Code's allow-list moves into it, and claude_accounts goes unused.
	`UPDATE projects SET allowed_accounts = 'claude=' || replace(claude_accounts, ',', '|'), claude_accounts = ''
		WHERE claude_accounts != ''`,
	// A project's chat's composer chose the account its tool ran on, and new
	// agents that named none took it (agent.LeadToolDefault). The project's
	// default per tool is now the one place for that, and the composer
	// chooses for its own chat only: the account the chat chose for the tool
	// it runs becomes the project's default, which is what its new agents
	// already got, and the chat goes back to following it.
	`UPDATE projects SET claude_account = (SELECT c.account FROM chats c WHERE c.project = projects.name AND c.agent = 'lead')
		WHERE EXISTS (SELECT 1 FROM chats c WHERE c.project = projects.name AND c.agent = 'lead' AND c.account != ''
			AND COALESCE(NULLIF(c.next_tool, ''), NULLIF(c.tool, ''), 'claude') = 'claude')`,
	`UPDATE chats SET account = '' WHERE agent = 'lead' AND account != ''
		AND COALESCE(NULLIF(next_tool, ''), NULLIF(tool, ''), 'claude') = 'claude'
		AND project IN (SELECT name FROM projects)`,
	`UPDATE projects SET codex_account = (SELECT substr(substr(',' || c.tool_accounts || ',', instr(',' || c.tool_accounts || ',', ',codex=') + 7), 1, instr(substr(',' || c.tool_accounts || ',', instr(',' || c.tool_accounts || ',', ',codex=') + 7), ',') - 1) FROM chats c WHERE c.project = projects.name AND c.agent = 'lead')
		WHERE EXISTS (SELECT 1 FROM chats c WHERE c.project = projects.name AND c.agent = 'lead'
			AND instr(',' || c.tool_accounts, ',codex=') > 0 AND COALESCE(NULLIF(c.next_tool, ''), NULLIF(c.tool, ''), 'claude') = 'codex')`,
	`UPDATE projects SET cursor_account = (SELECT substr(substr(',' || c.tool_accounts || ',', instr(',' || c.tool_accounts || ',', ',cursor=') + 8), 1, instr(substr(',' || c.tool_accounts || ',', instr(',' || c.tool_accounts || ',', ',cursor=') + 8), ',') - 1) FROM chats c WHERE c.project = projects.name AND c.agent = 'lead')
		WHERE EXISTS (SELECT 1 FROM chats c WHERE c.project = projects.name AND c.agent = 'lead'
			AND instr(',' || c.tool_accounts, ',cursor=') > 0 AND COALESCE(NULLIF(c.next_tool, ''), NULLIF(c.tool, ''), 'claude') = 'cursor')`,
	`UPDATE projects SET gemini_account = (SELECT substr(substr(',' || c.tool_accounts || ',', instr(',' || c.tool_accounts || ',', ',gemini=') + 8), 1, instr(substr(',' || c.tool_accounts || ',', instr(',' || c.tool_accounts || ',', ',gemini=') + 8), ',') - 1) FROM chats c WHERE c.project = projects.name AND c.agent = 'lead')
		WHERE EXISTS (SELECT 1 FROM chats c WHERE c.project = projects.name AND c.agent = 'lead'
			AND instr(',' || c.tool_accounts, ',gemini=') > 0 AND COALESCE(NULLIF(c.next_tool, ''), NULLIF(c.tool, ''), 'claude') = 'gemini')`,
	`UPDATE projects SET copilot_account = (SELECT substr(substr(',' || c.tool_accounts || ',', instr(',' || c.tool_accounts || ',', ',copilot=') + 9), 1, instr(substr(',' || c.tool_accounts || ',', instr(',' || c.tool_accounts || ',', ',copilot=') + 9), ',') - 1) FROM chats c WHERE c.project = projects.name AND c.agent = 'lead')
		WHERE EXISTS (SELECT 1 FROM chats c WHERE c.project = projects.name AND c.agent = 'lead'
			AND instr(',' || c.tool_accounts, ',copilot=') > 0 AND COALESCE(NULLIF(c.next_tool, ''), NULLIF(c.tool, ''), 'claude') = 'copilot')`,
	// And those chats' tool_accounts lose the entry for the tool they run.
	`UPDATE chats SET tool_accounts = trim(replace(',' || tool_accounts || ',', ',codex=' || substr(substr(',' || tool_accounts || ',', instr(',' || tool_accounts || ',', ',codex=') + 7), 1, instr(substr(',' || tool_accounts || ',', instr(',' || tool_accounts || ',', ',codex=') + 7), ',') - 1) || ',', ','), ',')
		WHERE agent = 'lead' AND instr(',' || tool_accounts, ',codex=') > 0
		AND COALESCE(NULLIF(next_tool, ''), NULLIF(tool, ''), 'claude') = 'codex' AND project IN (SELECT name FROM projects)`,
	`UPDATE chats SET tool_accounts = trim(replace(',' || tool_accounts || ',', ',cursor=' || substr(substr(',' || tool_accounts || ',', instr(',' || tool_accounts || ',', ',cursor=') + 8), 1, instr(substr(',' || tool_accounts || ',', instr(',' || tool_accounts || ',', ',cursor=') + 8), ',') - 1) || ',', ','), ',')
		WHERE agent = 'lead' AND instr(',' || tool_accounts, ',cursor=') > 0
		AND COALESCE(NULLIF(next_tool, ''), NULLIF(tool, ''), 'claude') = 'cursor' AND project IN (SELECT name FROM projects)`,
	`UPDATE chats SET tool_accounts = trim(replace(',' || tool_accounts || ',', ',gemini=' || substr(substr(',' || tool_accounts || ',', instr(',' || tool_accounts || ',', ',gemini=') + 8), 1, instr(substr(',' || tool_accounts || ',', instr(',' || tool_accounts || ',', ',gemini=') + 8), ',') - 1) || ',', ','), ',')
		WHERE agent = 'lead' AND instr(',' || tool_accounts, ',gemini=') > 0
		AND COALESCE(NULLIF(next_tool, ''), NULLIF(tool, ''), 'claude') = 'gemini' AND project IN (SELECT name FROM projects)`,
	`UPDATE chats SET tool_accounts = trim(replace(',' || tool_accounts || ',', ',copilot=' || substr(substr(',' || tool_accounts || ',', instr(',' || tool_accounts || ',', ',copilot=') + 9), 1, instr(substr(',' || tool_accounts || ',', instr(',' || tool_accounts || ',', ',copilot=') + 9), ',') - 1) || ',', ','), ',')
		WHERE agent = 'lead' AND instr(',' || tool_accounts, ',copilot=') > 0
		AND COALESCE(NULLIF(next_tool, ''), NULLIF(tool, ''), 'claude') = 'copilot' AND project IN (SELECT name FROM projects)`,
	// Account profiles (accountprofiles.go): a named set of account choices
	// across every AI tool, a default and an allow-list per tool, that a
	// project uses instead of choosing each tool's itself. is_default marks
	// the one new projects get, which can't be removed.
	`CREATE TABLE account_profiles (
		id                INTEGER PRIMARY KEY,
		name              TEXT NOT NULL UNIQUE COLLATE NOCASE,
		is_default        INTEGER NOT NULL DEFAULT 0,
		claude_account    TEXT NOT NULL DEFAULT '',
		codex_account     TEXT NOT NULL DEFAULT '',
		cursor_account    TEXT NOT NULL DEFAULT '',
		gemini_account    TEXT NOT NULL DEFAULT '',
		copilot_account   TEXT NOT NULL DEFAULT '',
		opencode_accounts TEXT NOT NULL DEFAULT '',
		allowed_accounts  TEXT NOT NULL DEFAULT ''
	)`,
	// Default chooses nothing: every account allowed, the machine's default
	// used, which is what a project that never chose had.
	`INSERT INTO account_profiles (id, name, is_default) VALUES (1, 'Default', 1)`,
	// account_profile is the project's profile; account_overrides the tools
	// (claude, codex, cursor, gemini, copilot, opencode) it chooses itself,
	// with its own columns, rather than taking them from the profile.
	`ALTER TABLE projects ADD COLUMN account_profile INTEGER NOT NULL DEFAULT 1`,
	`ALTER TABLE projects ADD COLUMN account_overrides TEXT NOT NULL DEFAULT ''`,
	// Projects that chose exactly the same accounts share a profile made from
	// their choices, so what runs doesn't change: named '#<n>|<label>' for
	// now, the label being their default accounts, first by project name.
	`INSERT INTO account_profiles (name, claude_account, codex_account, cursor_account, gemini_account, copilot_account, opencode_accounts, allowed_accounts)
		SELECT '#' || min(rowid) || '|' || substr(
				CASE WHEN claude_account != '' THEN ' · Claude ' || claude_account ELSE '' END ||
				CASE WHEN codex_account != '' THEN ' · Codex ' || codex_account ELSE '' END ||
				CASE WHEN cursor_account != '' THEN ' · Cursor ' || cursor_account ELSE '' END ||
				CASE WHEN gemini_account != '' THEN ' · Gemini ' || gemini_account ELSE '' END ||
				CASE WHEN copilot_account != '' THEN ' · Copilot ' || copilot_account ELSE '' END, 4),
			claude_account, codex_account, cursor_account, gemini_account, copilot_account, opencode_accounts, allowed_accounts
		FROM projects
		WHERE claude_account != '' OR codex_account != '' OR cursor_account != '' OR gemini_account != '' OR copilot_account != ''
			OR opencode_accounts != '' OR allowed_accounts != ''
		GROUP BY claude_account, codex_account, cursor_account, gemini_account, copilot_account, opencode_accounts, allowed_accounts
		ORDER BY min(lower(display_name)), min(name)`,
	`UPDATE projects SET account_profile = (SELECT a.id FROM account_profiles a WHERE a.id != 1
			AND a.claude_account = projects.claude_account AND a.codex_account = projects.codex_account
			AND a.cursor_account = projects.cursor_account AND a.gemini_account = projects.gemini_account
			AND a.copilot_account = projects.copilot_account AND a.opencode_accounts = projects.opencode_accounts
			AND a.allowed_accounts = projects.allowed_accounts)
		WHERE claude_account != '' OR codex_account != '' OR cursor_account != '' OR gemini_account != '' OR copilot_account != ''
			OR opencode_accounts != '' OR allowed_accounts != ''`,
	// A profile is named after its default accounts when no other has the
	// same ones ("Claude work · Codex work"); substr after the '|' reads the
	// label before and after the rename alike.
	`UPDATE account_profiles SET name = substr(name, instr(name, '|') + 1)
		WHERE name LIKE '#%' AND substr(name, instr(name, '|') + 1) != ''
		AND (SELECT count(*) FROM account_profiles o WHERE o.id != 1
			AND substr(o.name, instr(o.name, '|') + 1) = substr(account_profiles.name, instr(account_profiles.name, '|') + 1)) = 1`,
	// The rest, Profile 1, 2, … in the same order.
	`UPDATE account_profiles SET name = 'Profile ' || (SELECT count(*) FROM account_profiles o
			WHERE o.id <= account_profiles.id AND (o.name LIKE '#%' OR o.name GLOB 'Profile [0-9]*'))
		WHERE name LIKE '#%'`,
	// What a phone's push notifications say about where each project stands
	// (internal/daemon/phonestatus.go): its platform, which decides where the
	// line goes, and the words for it from the phone's own language.
	`ALTER TABLE phone_push ADD COLUMN platform TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE phone_push ADD COLUMN labels TEXT NOT NULL DEFAULT ''`,
	// Agents destroyed on another computer were kept as "retired" rows that
	// nothing deleted (internal/daemon/peers.go forgets them now).
	`DELETE FROM remote_agents WHERE status = 'retired'`,
	// Who a project's commits are by, when it says (Project.CommitName and
	// CommitEmail); empty follows the GitHub account its agents push with.
	`ALTER TABLE projects ADD COLUMN commit_name TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN commit_email TEXT NOT NULL DEFAULT ''`,
	// The finish review's reviewer (Project.ReviewModel) and how many times
	// it sends work back before the lead is told (ReviewRounds): 0 is the
	// default, DefaultReviewRounds, and -1 never.
	`ALTER TABLE projects ADD COLUMN review_model TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN review_rounds INTEGER NOT NULL DEFAULT 0`,
	// How a secret reaches its agents. inject_host and inject_header map it
	// to an HTTPS host: the daemon's secret proxy adds the header, prefixed
	// by inject_prefix, to the agent's requests to that host, and the value
	// never enters the machine. expose_env (0 or 1) puts the value itself in
	// the agent's environment. A secret with neither isn't delivered at all.
	`ALTER TABLE secrets ADD COLUMN inject_host TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE secrets ADD COLUMN inject_header TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE secrets ADD COLUMN inject_prefix TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE secrets ADD COLUMN expose_env INTEGER NOT NULL DEFAULT 0`,
	// The secrets stored before delivery existed, of the names whose service
	// we know (secrets.Suggest), mapped to it so that they keep working.
	// Every other one is no longer delivered until the user says how.
	`UPDATE secrets SET
		inject_host = CASE name WHEN 'OPENAI_API_KEY' THEN 'api.openai.com' WHEN 'ANTHROPIC_API_KEY' THEN 'api.anthropic.com' WHEN 'GEMINI_API_KEY' THEN 'generativelanguage.googleapis.com' WHEN 'OPENROUTER_API_KEY' THEN 'openrouter.ai' WHEN 'GROQ_API_KEY' THEN 'api.groq.com' WHEN 'MISTRAL_API_KEY' THEN 'api.mistral.ai' WHEN 'STRIPE_SECRET_KEY' THEN 'api.stripe.com' WHEN 'STRIPE_API_KEY' THEN 'api.stripe.com' WHEN 'ELEVENLABS_API_KEY' THEN 'api.elevenlabs.io' WHEN 'RESEND_API_KEY' THEN 'api.resend.com' WHEN 'SENDGRID_API_KEY' THEN 'api.sendgrid.com' WHEN 'CLOUDFLARE_API_TOKEN' THEN 'api.cloudflare.com' WHEN 'HF_TOKEN' THEN 'huggingface.co' END,
		inject_header = CASE name WHEN 'OPENAI_API_KEY' THEN 'Authorization' WHEN 'ANTHROPIC_API_KEY' THEN 'x-api-key' WHEN 'GEMINI_API_KEY' THEN 'x-goog-api-key' WHEN 'OPENROUTER_API_KEY' THEN 'Authorization' WHEN 'GROQ_API_KEY' THEN 'Authorization' WHEN 'MISTRAL_API_KEY' THEN 'Authorization' WHEN 'STRIPE_SECRET_KEY' THEN 'Authorization' WHEN 'STRIPE_API_KEY' THEN 'Authorization' WHEN 'ELEVENLABS_API_KEY' THEN 'xi-api-key' WHEN 'RESEND_API_KEY' THEN 'Authorization' WHEN 'SENDGRID_API_KEY' THEN 'Authorization' WHEN 'CLOUDFLARE_API_TOKEN' THEN 'Authorization' WHEN 'HF_TOKEN' THEN 'Authorization' END,
		inject_prefix = CASE name WHEN 'OPENAI_API_KEY' THEN 'Bearer ' WHEN 'ANTHROPIC_API_KEY' THEN '' WHEN 'GEMINI_API_KEY' THEN '' WHEN 'OPENROUTER_API_KEY' THEN 'Bearer ' WHEN 'GROQ_API_KEY' THEN 'Bearer ' WHEN 'MISTRAL_API_KEY' THEN 'Bearer ' WHEN 'STRIPE_SECRET_KEY' THEN 'Bearer ' WHEN 'STRIPE_API_KEY' THEN 'Bearer ' WHEN 'ELEVENLABS_API_KEY' THEN '' WHEN 'RESEND_API_KEY' THEN 'Bearer ' WHEN 'SENDGRID_API_KEY' THEN 'Bearer ' WHEN 'CLOUDFLARE_API_TOKEN' THEN 'Bearer ' WHEN 'HF_TOKEN' THEN 'Bearer ' END
	 WHERE name IN ('OPENAI_API_KEY', 'ANTHROPIC_API_KEY', 'GEMINI_API_KEY', 'OPENROUTER_API_KEY', 'GROQ_API_KEY', 'MISTRAL_API_KEY', 'STRIPE_SECRET_KEY', 'STRIPE_API_KEY', 'ELEVENLABS_API_KEY', 'RESEND_API_KEY', 'SENDGRID_API_KEY', 'CLOUDFLARE_API_TOKEN', 'HF_TOKEN')`,
	// The command a project's agents must pass before they finish
	// (Project.FinishCheck), once the project says; until then it follows the
	// repository's scripts/check.sh.
	`ALTER TABLE projects ADD COLUMN finish_check TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE projects ADD COLUMN finish_check_set INTEGER NOT NULL DEFAULT 0`,
	// How many agents the project runs at once before new ones queue
	// (queue.go): 0 follows the installation's SettingMaxRunning. The
	// agent_queue table an earlier release left is the queue again.
	`ALTER TABLE projects ADD COLUMN max_running INTEGER NOT NULL DEFAULT 0`,
	// A sidebar section's icon (sectionicons.go), in place of the folder: an
	// emoji, one of the app's symbols (SectionIconSymbols) by name, or an
	// image with its type, the limits a project's chosen icon has. No row is
	// the folder. It goes with its section. updated_at keys the app's copy of
	// an image, as project_icons' does.
	`CREATE TABLE section_icons (
		section    TEXT PRIMARY KEY REFERENCES project_sections(id) ON DELETE CASCADE,
		kind       TEXT NOT NULL,
		value      TEXT NOT NULL DEFAULT '',
		image      BLOB,
		mime       TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL
	)`,
	// The lead session that made a schedule (Schedule.LeadSession): its runs
	// go to that session rather than whichever was last active. '' for the
	// user's schedules and those from before.
	`ALTER TABLE schedules ADD COLUMN lead_session TEXT NOT NULL DEFAULT ''`,
	// A create_agent that failed on another computer was kept as an agent
	// there, under the title it was asked for, though none was ever made
	// (failedCreates; internal/daemon/peers.go keeps none now).
	failedCreates,
	// Agents on other computers the user removed here, only here
	// (internal/daemon/remoteforget.go): what the agent's computer had last
	// said of it, so that sending the same again doesn't bring it back.
	`CREATE TABLE remote_removed (
		project    TEXT NOT NULL,
		machine_id TEXT NOT NULL,
		agent      TEXT NOT NULL,
		agent_id   TEXT NOT NULL DEFAULT '',
		last_item  TEXT NOT NULL DEFAULT '',
		activity   TEXT NOT NULL DEFAULT '',
		removed_at INTEGER NOT NULL,
		PRIMARY KEY (project, machine_id, agent)
	)`,
	// What the review list last knew of an agent on another computer: item is
	// its review item while it waits for one, mark the fingerprint it was
	// first listed with, at seen_at; dropped_at is when the user dropped it
	// here, with the finish dropped.
	`CREATE TABLE remote_reviews (
		project        TEXT NOT NULL,
		machine_id     TEXT NOT NULL,
		agent          TEXT NOT NULL,
		item           TEXT NOT NULL DEFAULT '',
		mark           TEXT NOT NULL DEFAULT '',
		seen_at        INTEGER NOT NULL DEFAULT 0,
		dropped_at     INTEGER NOT NULL DEFAULT 0,
		dropped_finish TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (project, machine_id, agent)
	)`,
	// Another computer's lead sessions closed here: hidden from this
	// computer's tabs, and left as they are there. session is the id it has
	// here, "<session>@<computer>".
	`CREATE TABLE remote_sessions_closed (
		project   TEXT NOT NULL,
		session   TEXT NOT NULL,
		closed_at INTEGER NOT NULL,
		PRIMARY KEY (project, session)
	)`,
	// A project's own secret, name, shared with another project, peer
	// (secretshares.go): a link, never a copy. The key is what makes a second
	// share of one name into one project impossible.
	`CREATE TABLE secret_shares (
		project    TEXT NOT NULL,
		name       TEXT NOT NULL,
		peer       TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		PRIMARY KEY (peer, name)
	)`,
	`CREATE INDEX secret_shares_by_source ON secret_shares (project, name)`,
	// A connector that runs a command on the user's computer has it here
	// instead of a url (ConnectorCommand, JSON), and its variables' values
	// sealed beside it.
	`ALTER TABLE connectors ADD COLUMN command TEXT`,
	`ALTER TABLE connectors ADD COLUMN command_env BLOB`,
	// What each such command's MCP server last listed: its tools, for a chat
	// that starts while it can't run.
	`CREATE TABLE connector_listings (
		connector  TEXT PRIMARY KEY,
		command_id TEXT NOT NULL,
		listing    TEXT NOT NULL
	)`,

	// Past agents' tool calls and thoughts, compressed many together
	// (chatpack.go). A chat_items row whose heavy parts are in a pack names
	// it, and its data is a stub: the same item, valid JSON, without them. No
	// migration packs anything: the daemon does, a little at a time.
	`CREATE TABLE chat_packs (
		id   INTEGER PRIMARY KEY AUTOINCREMENT,
		data BLOB NOT NULL
	)`,
	`ALTER TABLE chat_items ADD COLUMN pack INTEGER`,
	`CREATE INDEX chat_items_pack ON chat_items (pack) WHERE pack IS NOT NULL`,
	// The past agents packed, each by when it was archived: one restored and
	// archived again is packed again.
	`CREATE TABLE chat_packed (
		project     TEXT NOT NULL,
		agent       TEXT NOT NULL,
		archived_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	// A packed row that anyone gives other data isn't packed any more. The
	// code clears pack itself: this is for an older AgentBox on this
	// database, which has never heard of packs, as are the next two.
	`CREATE TRIGGER chat_items_unpacked AFTER UPDATE OF data ON chat_items
		WHEN new.pack IS NOT NULL AND new.pack IS old.pack AND new.data IS NOT old.data BEGIN
		UPDATE chat_items SET pack = NULL WHERE rowid = new.rowid;
	END`,
	// A pack goes with the last row that is in it.
	`CREATE TRIGGER chat_items_pack_deleted AFTER DELETE ON chat_items WHEN old.pack IS NOT NULL BEGIN
		DELETE FROM chat_packs WHERE id = old.pack AND NOT EXISTS (SELECT 1 FROM chat_items WHERE pack = old.pack);
	END`,
	`CREATE TRIGGER chat_items_pack_left AFTER UPDATE OF pack ON chat_items
		WHEN old.pack IS NOT NULL AND new.pack IS NOT old.pack BEGIN
		DELETE FROM chat_packs WHERE id = old.pack AND NOT EXISTS (SELECT 1 FROM chat_items WHERE pack = old.pack);
	END`,
	// Whether a schedule's run that wakes the lead may end without a trace in
	// its chat (Schedule.QuietIfNothing).
	`ALTER TABLE schedules ADD COLUMN quiet_if_nothing INTEGER NOT NULL DEFAULT 0`,
	// What is in the chats, without the scheduled runs that had nothing to
	// report (api.ChatItem.Held), which are no activity: a chat's newest item
	// (leadSessionActivity) and a project's (ProjectsActivity) are one lookup
	// each, however many quiet runs came after. The queries repeat the WHERE
	// verbatim, as for chat_items_user_created. chat_items_created, whose place
	// the second takes, stays: dropping it would have the database copied.
	`CREATE INDEX chat_items_shown ON chat_items (project, agent, position)
		WHERE json_valid(data) AND NOT coalesce(json_extract(data, '$.held'), 0)`,
	`CREATE INDEX chat_items_shown_created ON chat_items (project,
		julianday(CASE WHEN json_valid(data) THEN json_extract(data, '$.createdAt') END))
		WHERE json_valid(data) AND NOT coalesce(json_extract(data, '$.held'), 0)`,
	// The commit a watched pull request's checks were last seen failing on:
	// passing there since makes them flaky (PRWatch.FailedSHA).
	`ALTER TABLE pr_watches ADD COLUMN failed_sha TEXT NOT NULL DEFAULT ''`,
	// Who may steer a project's agents with a comment on their pull request
	// (daemon's prsteer.go). A row in pr_steering is the setting being on, and
	// since when: a comment older than that never counts. A person is GitHub's
	// numeric account id; login is only what to call them. pr_steers is every
	// steering comment already judged, whatever came of it: each is judged once.
	`CREATE TABLE pr_steering (
		project TEXT PRIMARY KEY,
		since   INTEGER NOT NULL
	)`,
	`CREATE TABLE pr_steer_users (
		project  TEXT NOT NULL,
		user_id  INTEGER NOT NULL,
		login    TEXT NOT NULL,
		added_at INTEGER NOT NULL,
		PRIMARY KEY (project, user_id)
	)`,
	`CREATE TABLE pr_steers (
		project TEXT NOT NULL,
		comment TEXT NOT NULL,
		at      INTEGER NOT NULL,
		PRIMARY KEY (project, comment)
	)`,
	// The quota planner (daemon's quota.go). spare is a todo the user marked
	// "run when there's quota to spare": any start uses the mark up, and
	// spare_at is when the planner was the one that started it. quota_plans is
	// what the user chose for a project; one without a row is off, on the
	// defaults. limit_history is a Claude account's figures as they changed,
	// one row per window and change, for how fast it is being used.
	`ALTER TABLE todos ADD COLUMN spare INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE todos ADD COLUMN spare_at INTEGER NOT NULL DEFAULT 0`,
	`CREATE TABLE quota_plans (
		project      TEXT PRIMARY KEY,
		enabled      INTEGER NOT NULL DEFAULT 0,
		before_hours INTEGER NOT NULL,
		stop_percent INTEGER NOT NULL,
		quiet_from   TEXT NOT NULL DEFAULT '',
		quiet_to     TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE limit_history (
		account   TEXT NOT NULL,
		name      TEXT NOT NULL,
		at        INTEGER NOT NULL,
		used      REAL NOT NULL,
		resets_at INTEGER NOT NULL,
		PRIMARY KEY (account, name, at)
	)`,
	// A chat is read by its agent in the order of position: without this,
	// SQLite sorted the whole chat in a temp B-tree, even for its last item
	// (the primary key orders by id). chat_items_shown leaves held items out,
	// so only a query that does too can use it.
	`CREATE INDEX chat_items_by_position ON chat_items (project, agent, position)`,
	// An agent's own events (AgentEventsOf), which the review and work lists
	// read for each agent they show: by project alone, each of those reads
	// went through all of its project's.
	`CREATE INDEX agent_events_by_agent ON agent_events (project, agent, created_at)`,
	// Every job ever run stays in jobs, with its log: the newest ones
	// (Jobs), the last of a target (JobActivityFor, asked about each running
	// agent every few minutes) and those running now were each a read of it all.
	`CREATE INDEX jobs_by_time ON jobs (created_at)`,
	`CREATE INDEX jobs_by_target ON jobs (target, created_at)`,
	`CREATE INDEX jobs_running ON jobs (kind, target) WHERE status = 'running'`,
	// What past agents spent, by their own ids (ArchivedTokens): every page of
	// the archive summed the whole ledger to find its few.
	`CREATE INDEX token_usage_by_agent_id ON token_usage (agent_id)`,
	// What a paired AgentBox spent (SharePeerUsage): the messages its people
	// wrote, which are few, and the ledger's rows of the turns they started.
	// Asked of each peer several times a minute, it went through the whole
	// ledger and looked up the message behind every row of it.
	`CREATE INDEX chat_items_by_author ON chat_items (author, project, agent, id) WHERE author != ''`,
	`CREATE INDEX token_usage_by_turn ON token_usage (turn) WHERE turn != ''`,
	// The calls that published a page (PageCalls): a handful in a project's
	// chats, which its artifacts list read whole to find them. The query
	// repeats the WHERE verbatim, as for chat_items_user_created.
	`CREATE INDEX chat_items_pages ON chat_items (project, agent, position)
		WHERE json_valid(data) AND json_extract(data, '$.kind') = 'tool' AND (
			json_extract(data, '$.tool.name') LIKE '%publish\_page' ESCAPE '\' OR json_extract(data, '$.tool.title') LIKE '%publish\_page' ESCAPE '\'
			OR json_extract(data, '$.tool.name') LIKE '%update\_page' ESCAPE '\' OR json_extract(data, '$.tool.title') LIKE '%update\_page' ESCAPE '\')`,
	// Places (places.go): where a profile's projects may run their agents.
	// Every profile keeps every computer, later ones included, and this one
	// as its default.
	`ALTER TABLE account_profiles ADD COLUMN all_computers INTEGER NOT NULL DEFAULT 1`,
	`ALTER TABLE account_profiles ADD COLUMN places TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE account_profiles ADD COLUMN default_place TEXT NOT NULL DEFAULT 'local'`,
	// What a project overrides: which places are allowed while own_places is
	// set, and its default, which is its placement as before ('' now follows
	// its profile's, which is this computer for every profile here).
	`ALTER TABLE projects ADD COLUMN own_places INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE projects ADD COLUMN all_computers INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE projects ADD COLUMN places TEXT NOT NULL DEFAULT ''`,
	// A pool goes only to the profiles whose projects use it now: whose
	// default it is, which stays theirs, or with an agent on it. Not those
	// pool_projects still let onto one they left, or never used.
	`UPDATE account_profiles SET places = COALESCE((SELECT group_concat(place, ',') FROM (
			SELECT DISTINCT u.place FROM (
				SELECT name AS project, placement AS place FROM projects
				UNION SELECT project, placement FROM agents) u
			JOIN projects p ON p.name = u.project
			WHERE p.account_profile = account_profiles.id AND u.place LIKE 'pool:%'
			ORDER BY u.place)), '')`,
	`DROP TABLE pool_projects`,
	// Where a past agent ran, which one that continues it goes back to.
	`ALTER TABLE archived_agents ADD COLUMN placement TEXT NOT NULL DEFAULT ''`,
	// What a turn's time went on beside the model, its tools and starting
	// (TimingRow.Parts), as JSON of milliseconds by part; '' in a row from
	// before it.
	`ALTER TABLE timing ADD COLUMN parts TEXT NOT NULL DEFAULT ''`,
	// Pull requests from forks, whose code and text are a stranger's until the
	// user says otherwise (daemon's forkpulls.go): every one AgentBox has read,
	// and the commit the user allowed it at, "" for never. A person in
	// fork_authors is always allowed, by GitHub's numeric account id.
	`CREATE TABLE fork_pulls (
		project     TEXT NOT NULL,
		number      INTEGER NOT NULL,
		title       TEXT NOT NULL,
		url         TEXT NOT NULL,
		author      TEXT NOT NULL,
		author_id   INTEGER NOT NULL,
		repo        TEXT NOT NULL,
		owner_id    INTEGER NOT NULL,
		head_branch TEXT NOT NULL,
		head_sha    TEXT NOT NULL,
		seen_at     INTEGER NOT NULL,
		allowed_sha TEXT NOT NULL DEFAULT '',
		allowed_at  INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (project, number)
	)`,
	`CREATE TABLE fork_authors (
		project  TEXT NOT NULL,
		user_id  INTEGER NOT NULL,
		login    TEXT NOT NULL,
		added_at INTEGER NOT NULL,
		PRIMARY KEY (project, user_id)
	)`,
	// The fork's pull request an agent was made for without the user having
	// allowed it (Agent.Untrusted), a JSON object; "" for every other agent.
	// It outlives the machine, for the agent that is restored or continued.
	`ALTER TABLE agents ADD COLUMN untrusted TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE archived_agents ADD COLUMN untrusted TEXT NOT NULL DEFAULT ''`,
	// What a project's agents are given of its gitignored files
	// (agentfiles.go), and the agents made to have none (--no-env).
	`CREATE TABLE project_files (
		project TEXT PRIMARY KEY REFERENCES projects(name),
		send    INTEGER NOT NULL DEFAULT 0,
		seen    TEXT NOT NULL DEFAULT ''
	)`,
	`ALTER TABLE agents ADD COLUMN no_files INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE agents ADD COLUMN given_files TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE archived_agents ADD COLUMN no_files INTEGER NOT NULL DEFAULT 0`,
	// How far the user has read each chat (chatreads.go), while
	// SettingChatReadMarker is on: item is the last item read and position
	// where it is, epoch goes up each time that may have gone back, and marked
	// is the item "Mark as unread from here" named. A row that isn't known has
	// no position, only its epoch.
	`CREATE TABLE chat_reads (
		project    TEXT NOT NULL,
		agent      TEXT NOT NULL,
		known      INTEGER NOT NULL,
		item       TEXT NOT NULL,
		position   INTEGER NOT NULL,
		epoch      INTEGER NOT NULL DEFAULT 0,
		marked     TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (project, agent)
	)`,
	// Where agents' time goes (resources.go): a row per agent and hour, the
	// VM's own with no agent, and one per tool call that waited for
	// resources.
	`CREATE TABLE resource_time (
		agent_id TEXT NOT NULL,
		hour     INTEGER NOT NULL,
		project  TEXT NOT NULL,
		agent    TEXT NOT NULL,
		model_us INTEGER NOT NULL, compute_us INTEGER NOT NULL, resource_wait_us INTEGER NOT NULL,
		waiting_us INTEGER NOT NULL, idle_us INTEGER NOT NULL, unmeasured_us INTEGER NOT NULL,
		cpu_some_us INTEGER NOT NULL, cpu_full_us INTEGER NOT NULL, cpu_measured_us INTEGER NOT NULL,
		io_some_us INTEGER NOT NULL, io_full_us INTEGER NOT NULL, io_measured_us INTEGER NOT NULL,
		memory_some_us INTEGER NOT NULL, memory_full_us INTEGER NOT NULL, memory_measured_us INTEGER NOT NULL,
		steal_us INTEGER NOT NULL, steal_measured_us INTEGER NOT NULL,
		PRIMARY KEY (agent_id, hour)
	) WITHOUT ROWID;
	CREATE INDEX resource_time_by_hour ON resource_time (hour);
	CREATE TABLE resource_calls (
		project TEXT NOT NULL, agent TEXT NOT NULL, agent_id TEXT NOT NULL,
		turn TEXT NOT NULL, tool TEXT NOT NULL, command TEXT NOT NULL,
		started_at INTEGER NOT NULL, ms INTEGER NOT NULL, waited_us INTEGER NOT NULL,
		cpu_us INTEGER NOT NULL, io_us INTEGER NOT NULL, memory_us INTEGER NOT NULL
	);
	CREATE INDEX resource_calls_by_time ON resource_calls (started_at)`,
	// The last successful read of what is read elsewhere, for when it can't
	// be reached (lastreads.go). data is gzipped JSON and size its length;
	// it is last, so a sum of the sizes reads none of it.
	`CREATE TABLE last_reads (
		kind  TEXT NOT NULL,
		owner TEXT NOT NULL,
		key   TEXT NOT NULL,
		at    INTEGER NOT NULL,
		size  INTEGER NOT NULL,
		data  BLOB NOT NULL,
		PRIMARY KEY (kind, owner, key)
	)`,
}

// failedCreates drops the rows a failed create_agent left among the remote
// agents. An agent that was made has a branch, whatever became of it, and one
// a failed create left behind is to be retired, so neither matches. The
// summary was cut to 200 characters: with its end gone, only a row named by
// its title, which no agent is, is taken for one.
const failedCreates = `DELETE FROM remote_agents
	WHERE status = 'failed' AND branch = '' AND pr_url = ''
		AND summary LIKE 'create_agent failed: %'
		AND summary NOT LIKE '%still exists: retire it%'
		AND (summary LIKE '%Nothing was created, so trying again is safe.'
			OR (summary LIKE '%…' AND agent IN (title, '(new agent)')))`

// DefaultMediaRetentionDays is what projects.media_retention_days reads as
// when it is zero. Nothing reads that column any more: how long media is kept
// is SettingMediaRetention, the installation's.
const DefaultMediaRetentionDays = 30

type Store struct {
	db        *sql.DB
	gate      *writeGate
	stop      chan struct{}
	stopped   chan struct{}
	closeOnce sync.Once
	timing    timingBuffer
	path      string
	// freeSpace measures the disk's free space, which tests replace.
	freeSpace  func(dir string) (int64, error)
	reclaiming atomic.Bool // Reclaim is running
	// accountPools is SetAccountPools's.
	accountPools atomic.Pointer[[]string]
}

// Options is how OpenWith tells of a migration as it goes, and whether it
// copies the database first.
type Options struct {
	// Logf logs what a migration is doing; nil logs nothing. SetLog is for
	// what the open store logs.
	Logf func(format string, args ...any)
	// Starting is told what a migration that may take a while is doing, for
	// whoever waits for the daemon to start; nil tells nobody.
	Starting func(what string)
	// NoCopy migrates without copying the database first (copy.go).
	NoCopy bool

	// free measures the free space, for tests; nil is freeSpace.
	free func(dir string) (int64, error)
}

func (o Options) logf(format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

func (o Options) starting(what string) {
	if o.Starting != nil {
		o.Starting(what)
	}
}

func (o Options) freeSpace(dir string) (int64, error) {
	if o.free != nil {
		return o.free(dir)
	}
	return freeSpace(dir)
}

// Open is OpenWith with nobody told, and in tests no copy: they open
// databases at old versions by the hundred.
func Open(path string) (*Store, error) {
	return OpenWith(path, Options{NoCopy: testing.Testing()})
}

// OpenWith opens the database at path, making it if it isn't there and
// migrating it to the current version, after copying it when that changes
// what's in it (copy.go).
func OpenWith(path string, opts Options) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// _txlock=immediate takes the write lock when a transaction begins rather
	// than at its first write. Every transaction in this package writes, and
	// several read before they do — a layout reads the sections it is about to
	// renumber (D79) — and a deferred transaction that upgrades from reading
	// to writing after somebody else has written fails outright: SQLite's busy
	// handler doesn't apply to that one case, so busy_timeout below wouldn't
	// save it. Taking the lock up front turns two writers racing into one
	// waiting for the other.
	//
	// synchronous(NORMAL) is WAL's usual setting: a commit is written to the
	// WAL without an fsync, and the WAL is synced when it is checkpointed. A
	// power cut can lose the last commits, never the database; a daemon that
	// crashes loses nothing. FULL, the default, fsynced every commit while it
	// held the write lock, and on a VM whose disk four or five agents are
	// building on, one fsync could take seconds.
	//
	// wal_autocheckpoint(0) takes checkpoints off the commit, where the writer
	// that happened to cross 1000 pages copied them into the database, fsync
	// included, before its write returned: the checkpointer below does it in
	// the background instead. journal_size_limit keeps the WAL from staying
	// at its largest after a burst.
	dsn := "file:" + path + "?_txlock=immediate&_pragma=foreign_keys(1)" +
		fmt.Sprintf("&_pragma=busy_timeout(%d)", busyTimeout.Milliseconds()) +
		"&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=wal_autocheckpoint(0)&_pragma=journal_size_limit(67108864)"
	if err := makeAutoVacuum(path); err != nil {
		return nil, err
	}
	registered, err := sql.Open("sqlite", "")
	if err != nil {
		return nil, err
	}
	drv := registered.Driver().(*sqlite.Driver)
	_ = registered.Close()
	gate := newWriteGate()
	db := sql.OpenDB(&gatedConnector{dsn: dsn, drv: drv, gate: gate})
	db.SetMaxIdleConns(idleConns)
	db.SetConnMaxIdleTime(idleConnsFor)
	s := &Store{db: db, gate: gate, stop: make(chan struct{}), stopped: make(chan struct{}), path: path, freeSpace: opts.freeSpace}
	if err := s.migrate(context.Background(), path, opts); err != nil {
		_ = db.Close()
		return nil, err
	}
	go s.checkpoints()
	return s, nil
}

// makeAutoVacuum makes the database at path, when there is none there yet, as
// one whose freed pages can be given back a few at a time (GiveBackSpace).
// That is settled as its first page is written: Reclaim converts one made
// before this. It isn't a pragma of every connection because it takes the
// write lock each time, behind the gate's back.
func makeAutoVacuum(path string) error {
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+path+fmt.Sprintf("?_pragma=busy_timeout(%d)", busyTimeout.Milliseconds())+
		"&_pragma=auto_vacuum(incremental)&_pragma=journal_mode(WAL)")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	return db.Ping()
}

// idleConns is how many connections stay open between queries, and
// idleConnsFor how long an unused one does. database/sql keeps 2: with a dozen
// requests reading at once, the others were closed after each query and opened
// for the next, the schema read and every pragma set again, and that was 30% of
// a busy daemon's CPU. Each open one holds up to 2 MB of pages.
const (
	idleConns    = 16
	idleConnsFor = 5 * time.Minute
)

// SetLog sends the store's own log lines — a write that held the lock past
// SlowWrite, a writer that gave up waiting for it — to logf.
func (s *Store) SetLog(logf func(format string, args ...any)) { s.gate.logf.Store(&logf) }

// checkpointEvery is how often the WAL is checkpointed.
var checkpointEvery = 10 * time.Second

// checkpoints copies the WAL into the database every checkpointEvery, in the
// background, PASSIVE: it never takes the write lock or waits for anybody,
// and it does what it can of a WAL that readers still need, the rest the next
// time. On close, a TRUNCATE leaves no WAL behind.
func (s *Store) checkpoints() {
	defer close(s.stopped)
	t := time.NewTicker(checkpointEvery)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			start := time.Now()
			var busy, logPages, done int
			if err := s.db.QueryRow(checkpointPragma+`(PASSIVE)`).Scan(&busy, &logPages, &done); err != nil {
				s.gate.log("sqlite: checkpointing the WAL: %v", err)
			} else if took := time.Since(start); took > 5*time.Second {
				s.gate.log("sqlite: checkpointing %d pages of the WAL took %s", done, took.Round(time.Millisecond))
			}
		}
	}
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		s.closeTiming()
		close(s.stop)
		<-s.stopped
		var a, b, c int
		_ = s.db.QueryRow(checkpointPragma+`(TRUNCATE)`).Scan(&a, &b, &c)
	})
	err := s.db.Close()
	// sql.DB's Close leaves a connection somebody is still using, or opening,
	// to close on its own, and until it has it writes beside the database:
	// its -shm file came back in a directory being removed. A query takes
	// moments; one that doesn't end is left after closeWait.
	for deadline := time.Now().Add(closeWait); s.db.Stats().OpenConnections > 0 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	return err
}

// closeWait is how long Close waits for the connections in use.
const closeWait = 5 * time.Second

// DB is the open database, for the packages that keep their own tables in it
// rather than their own file: package memory, whose schema is migrated here
// with everything else (D72).
// Anything that holds this has already been migrated to the current version.
func (s *Store) DB() *sql.DB { return s.db }

// migrate brings the database up to the latest migration in one transaction:
// one commit, so one fsync, rather than one per migration, which made opening
// a fresh database take 100ms or more — every test that opens one paid that.
// It is also what an upgrade should be: one that fails part of the way through
// rolls back whole, leaving the database at the version it was, not between
// two. SQLite's schema changes are transactional, user_version included.
func (s *Store) migrate(ctx context.Context, path string, opts Options) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version >= len(migrations) {
		return nil
	}
	tx, err := s.beginMigration(ctx, opts)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Read it again under the write lock: another process may have migrated
	// the database between the read above and taking the lock.
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version >= len(migrations) {
		return nil
	}
	needsCopy := version > 0 && !opts.NoCopy && slices.ContainsFunc(migrations[version:], changesData)
	var uncopied error
	if needsCopy {
		uncopied = s.copyFirst(ctx, tx, path, version, opts)
	}
	if version > 0 {
		opts.starting("Updating AgentBox's database")
		opts.logf("state.db: updating it from schema version %d to %d", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	if needsCopy {
		if err := noteCopy(ctx, tx, uncopied); err != nil {
			return err
		}
	}
	// Version 0 is a database made just now: only it gets the fresh-install
	// settings (freshInstallSettings), so an upgrade keeps what it has.
	if version == 0 {
		for _, kv := range freshInstallSettings {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO settings (key, value) VALUES (?, ?)`, kv[0], kv[1]); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(migrations))); err != nil {
		return err
	}
	return tx.Commit()
}

type Project struct {
	// Name is the project's slug, the identifier it is known by inside
	// AgentBox: its rows, containers, folders, sockets and URLs. It never
	// changes once the project is added (naming.ProjectSlug).
	Name string
	// DisplayName is what the user calls the project, free-form and shown
	// everywhere they see it; renaming a project changes only this. Empty
	// in a Project being added means the same as Name.
	DisplayName string
	Root        string
	CreatedAt   time.Time
	// ClaudeAccount is the Claude Code account this project's new agents use;
	// empty means the machine's default account.
	ClaudeAccount string
	// ClaudeAccounts are the Claude Code accounts this project's agents may
	// use, in the order they were given; empty allows every account.
	// When it isn't empty, ClaudeAccount is one of them or empty. It is
	// Allowed["claude"], read back.
	ClaudeAccounts []string
	// Allowed are the accounts of each AI tool this project's agents and chat
	// may use (AccountLists); a tool with none listed may use every account.
	Allowed AccountLists
	// AccountProfile is the id of the account profile (AccountProfile) the
	// project takes its AI accounts from: ClaudeAccount, Allowed, CodexAccount
	// and the rest are read back as its profile has them, except for the
	// tools in AccountOverrides, which the project chooses itself.
	AccountProfile     int64
	AccountProfileName string
	AccountOverrides   []string
	// GitHubAccount is the GitHub account this project's new agents use;
	// empty means the machine's default account.
	GitHubAccount string
	// CodexAccount, CursorAccount, GeminiAccount and CopilotAccount are the
	// Codex, Cursor, Gemini CLI and GitHub Copilot CLI accounts this project's
	// new agents and its lead use;
	// empty means the machine's default. OpenCodeAccounts is OpenCode's, one per provider (provider →
	// account); a provider it doesn't name gets that provider's default.
	CodexAccount     string
	OpenCodeAccounts AccountMap
	CursorAccount    string
	GeminiAccount    string
	CopilotAccount   string
	// Autonomy is how much this project's chat may do without being asked:
	// AutonomyAsk (propose, and wait) or AutonomyOn (act, within a budget).
	Autonomy string
	// AgentModel is the model this project's new agents are created on: empty
	// to follow the installation's setting, a model name every agent of the
	// project starts on unless one is named for it, or AgentModelAuto to let
	// the project's chat choose per task. See DirectAgentModel and
	// LeadPicksModel, which say what each of the three means where it is read.
	// It is a model of the project's tool (ModelTool): a Claude Code name
	// while AgentTool is empty or "claude", an OpenCode or Cursor id when
	// AgentTool names that tool.
	AgentModel string
	// AgentTool is the AI tool this project's new agents run when they name
	// none: "" for what agents always got (Claude Code in the app and on the
	// command line, the chat's own tool for what the chat creates), or
	// claude, codex, opencode or cursor.
	AgentTool string
	// AgentEffort, AgentContextWindow and AgentMode are what an agent on the
	// project's tool starts on unless it was given its own: an effort (Claude
	// Code and Cursor), a context window (Claude Code, D91), and a permission
	// mode as its kind (ModeKinds), which every tool names differently. Empty
	// follows the installation's settings, then the tool's own default.
	AgentEffort        string
	AgentContextWindow string
	AgentMode          string
	// BranchPrefix comes before the slug in the branch an agent is created on
	// (agent.branchFor): agentbox/ makes agentbox/fix-login. It may be empty, or have several
	// components, like thiago/agentbox/. Agents keep the branch they were
	// created on when it changes.
	BranchPrefix string
	// MediaRetentionDays is what the project once said about how long media
	// whose agent is gone survives. It is no longer read: SettingMediaRetention
	// replaced it, for the whole installation.
	MediaRetentionDays int
	// FinishNotices is what happens when one of this project's agents
	// finishes: FinishNoticesChat (tell the chat, and let it decide),
	// FinishNoticesOff (record it, and spend nothing), or FinishNoticesLead
	// (let the agent that finished decide, per Agent.FinishNotice).
	FinishNotices string
	// RolloverThreshold is how full this project's chat lets the model's
	// context get, as a percentage of it, before the daemon consolidates the
	// conversation into memory and carries it on in a fresh session (D73).
	// RolloverOff switches that off, and the conversation runs until the
	// model's own compaction, or its limit, deals with it.
	RolloverThreshold int
	// ContextBudget is how many estimated tokens one context built from this
	// project's memory may cost: the chat's recap, a worker's "What the
	// project knows", or an answer to POST /context (D75). A worker's share of
	// it is memory.AgentBudget. Zero is never stored; a project that hasn't
	// chosen gets DefaultContextBudget.
	ContextBudget int
	// Consolidation is how many new events this project gathers before its
	// chat is asked to distil them into memories (D76). ConsolidationOff
	// switches both halves of consolidation off for the project: no
	// distillation, and no mechanical pass either.
	Consolidation int
	// ConsolidationModel is the model that reads those events (D78):
	// ConsolidationModelCheap for the cheap model of whichever AI tool the
	// project already runs, a model id to name one, or ConsolidationModelChat
	// ("") for whatever the project's chat is running on, which is what
	// distillation did before there was a choice.
	ConsolidationModel string
	// Section is the id of the sidebar section this project is in, and "" for
	// a project in no section, which is where every project starts (D79).
	Section string
	// Position is where the project sits in its list — its section's, or the
	// list of projects in no section — from 1. Zero means nobody has placed
	// it by hand, and it sorts last in its list, by name.
	Position int
	// Nesting is whether this project's agents run a real Incus daemon of
	// their own, inside their own container, so they can test AgentBox
	// features that touch agent machines (limits, GPU, image builds) for
	// real. Off by default: it costs isolation, and needs the base image
	// built with Incus (image.Components.Incus).
	Nesting bool
	// AgentPRs is whether this project's agents push their own branch and
	// open their own pull request when they finish, and so whether the lead
	// stops doing it for them. The column defaults to off, so projects from before
	// it was on by default keep their value; the daemon sets it on when it adds
	// a project that has a remote. A push publishes, with the user's own GitHub
	// token.
	AgentPRs bool
	// PRWatch is whether the daemon watches this project's agents' pull
	// requests and tells an agent when its own breaks: "" follows the
	// installation's SettingPRWatch, PRWatchOn and PRWatchOff override it.
	PRWatch string
	// BaseSyncOff is whether the daemon leaves this project's base branch
	// alone. Off, so on by default: the daemon fetches the project's remote
	// every few minutes and before it creates an agent, and fast-forwards the
	// local base branch (main) to the remote's when it is strictly behind it —
	// never a branch with commits of its own, and a checked-out one only when
	// nothing in its checkout is changed.
	BaseSyncOff bool
	// SettleHours is how long one of this project's chat sessions waits idle,
	// once every pull request of its agents is merged or closed and none of
	// them works, before it settles into the history by itself: 0 for
	// DefaultSettleHours, below 0 for never (SettleAfter).
	SettleHours int
	// IOSForwardPorts are the ports this project's agents may forward to the
	// Mac's localhost (agentbox ios forward), which the user names: a port
	// there is the user's browser's localhost too, its cookies and sign-in
	// callbacks included.
	IOSForwardPorts []int
	// FullTestSuite is whether this project's agents may run a whole test
	// suite (`go test ./...`, a bare `npm test`) while the installation
	// blocks them (SettingBlockFullSuite); it means nothing otherwise.
	FullTestSuite bool
	// PickUpIssues is whether the project hands its open GitHub issues
	// labelled agentbox to new agents by itself (daemon/issues.go).
	PickUpIssues bool
	// PullsOff is whether the app leaves out this project's Pull requests
	// tab, and with it the reads of GitHub that keep the tab's counts. Off,
	// so on by default: a project that doesn't use pull requests, or whose
	// remote isn't GitHub, turns it off so as not to pay for them.
	PullsOff bool
	// FinishReviewOff is whether the project's lead hears of an agent's
	// finish without its work being reviewed first. Off, so on by default:
	// a cheaper model reads the agent's task, diff, pull request and
	// screenshots, and sends what it finds back to the agent once before the
	// lead is told (daemon/finishreview.go).
	FinishReviewOff bool
	// ReviewModel is the model the finish review runs on, as the agent's AI
	// tool names it; "" is the review's own default for the tool.
	ReviewModel string
	// ReviewRounds is how many times the finish review sends an agent's
	// work back to be fixed before the lead is told what is left: 0 for
	// DefaultReviewRounds, -1 for never, as stored (zero is a new project's
	// default). RoundsOfReview reads it.
	ReviewRounds int
	// Placement is Places.Default when that is a pool, "pool:<name>"
	// (pool.ParsePlacement), and "" when it is a computer. AddProject stores
	// it as the project's own default.
	Placement string
	// Places is where the project's agents may run, and go by default: its
	// profile's (places.go), but for which are allowed when OwnPlaces, and
	// the default when OwnDefaultPlace.
	Places          Places
	OwnPlaces       bool
	OwnDefaultPlace bool
	// CommitName and CommitEmail are who the project's commits are by, its
	// agents', its chat's and its pool runners' alike; either empty follows
	// the GitHub account they push with (agent.Manager.GitIdentity).
	CommitName  string
	CommitEmail string
	// FinishCheck is the command each new agent must pass before it may
	// finish, run in its worktree after each turn that ends its task (a goal
	// check, internal/daemon/finishcheck.go): "" is off. It counts only once
	// FinishCheckSet; until the project says, the repository's
	// scripts/check.sh is used when it has one.
	FinishCheck    string
	FinishCheckSet bool
}

// A project's PRWatch.
const (
	PRWatchOn  = "on"
	PRWatchOff = "off"
)

// How much a project's chat does on its own.
const (
	// AutonomyAsk does routine follow-through itself — retiring merged agents,
	// answering agents, the obvious next agent — and proposes product
	// decisions and anything costly or irreversible (D90).
	AutonomyAsk = "ask"
	// AutonomyOn also makes the product calls itself, and says what it did.
	AutonomyOn = "on"
)

// What a project does when one of its agents finishes.
const (
	// FinishNoticesChat puts the notice in front of the project's chat and
	// starts a turn, so the chat decides what happens next. The default.
	FinishNoticesChat = "chat"
	// FinishNoticesOff only records the notice in the chat's conversation:
	// the history shows the agent finished and what it said, but no turn is
	// started and no tokens are spent. Questions are unaffected.
	FinishNoticesOff = "off"
	// FinishNoticesLead leaves it to the agent that finished: its own
	// Agent.FinishNotice, which is FinishNoticesChat or FinishNoticesOff, or,
	// left unset, the same as FinishNoticesChat. The default for a new
	// project; an existing project keeps whatever it was set to.
	FinishNoticesLead = "lead"
)

// How full a project's chat lets its context get before it is compacted.
const (
	// DefaultRolloverThreshold is the percentage of the context window a new
	// project compacts at. It leaves a fifth of the window for the
	// consolidation itself and for the turn that follows it, which has to fit
	// beside the recap.
	DefaultRolloverThreshold = 80
	// RolloverOff is the threshold that never compacts.
	RolloverOff = 0
	// MinRolloverThreshold is the lowest percentage worth setting: below it a
	// fresh session, which starts with a brief and a recap already in it,
	// could be over the threshold from its first turn.
	MinRolloverThreshold = 10
	// MaxRolloverThreshold leaves room for the consolidation prompt to run on
	// the session it is summarising: at 100 there would be none.
	MaxRolloverThreshold = 95
)

// How much a project spends on one context built from its memory (D75). The
// numbers are package memory's, which is what spends them: one source of truth
// for a budget the setting only stores.
const (
	DefaultContextBudget = memory.DefaultBudgetTokens
	MinContextBudget     = memory.MinBudgetTokens
	MaxContextBudget     = memory.MaxBudgetTokens
)

// How much raw history a project gathers before it is distilled (D76).
const (
	// DefaultConsolidation is how many new events a new project gathers
	// before its chat is asked to turn them into memories. It is a few
	// hundred because the point is compression: one prompt that reads a
	// stretch of history costs far less than a stretch of history nobody ever
	// reads, and asking every twenty events would spend more than it saves.
	DefaultConsolidation = 200
	// ConsolidationOff switches consolidation off for a project: nothing
	// distils its events, and the mechanical pass leaves its memories alone.
	ConsolidationOff = 0
	// MinConsolidation is the smallest window worth asking about: below it
	// the chat would be interrupted for a handful of events that say nothing
	// on their own.
	MinConsolidation = 20
	// MaxConsolidation is the largest. Past it the window handed to the model
	// is bounded by memory.MaxDistillEvents anyway, so a bigger number would
	// only mean asking less often about the same amount of history.
	MaxConsolidation = 2000
)

// Which model distils a project's events into memories (D78). A distillation
// reads a window of history and writes a handful of memories: it is
// summarising, not engineering, and it does not need the model the user chats
// on — which is usually the most capable and most expensive one the account
// has.
const (
	// ConsolidationModelCheap asks for the cheap model of whichever AI tool
	// the project already runs, resolved by CheapModelFor when a pass runs.
	// It is a sentinel rather than a model id on purpose: the setting says
	// "the cheap one for this tool", so a project that switches tools doesn't
	// carry another vendor's model name with it.
	ConsolidationModelCheap = "cheap"
	// ConsolidationModelChat runs the distillation on the project chat's own
	// session, on whatever model that is. It is the behaviour D76 shipped,
	// kept as a choice: it starts no second adapter, and it is for somebody
	// who would rather spend the chat's context than the seconds.
	ConsolidationModelChat = ""
	// DefaultConsolidationModel is what a new project distils on, and what a
	// project made before D78 is migrated to.
	DefaultConsolidationModel = ConsolidationModelCheap
	// MaxConsolidationModelLen bounds a named model, which is a model id and
	// never a sentence.
	MaxConsolidationModelLen = 100
)

// cheapModels is the model AgentBox reaches for when a project asks for
// ConsolidationModelCheap, per AI tool.
//
// It is deliberately tiny and deliberately incomplete. Claude Code's Haiku is
// the entry AgentBox can stand behind: it is on the menu every account is
// offered, and it is an order of magnitude cheaper than what a project chat
// runs on. A tool with no entry here has no cheap model AgentBox is willing
// to guess at, and a project on it distils on its chat's own model — today's
// behaviour — until somebody names one. Naming a model in the setting always
// wins over this table.
var cheapModels = map[string]string{
	"claude": "haiku",
}

// CheapModelFor is the cheap model of an AI tool, or "" when AgentBox knows
// of none for it.
func CheapModelFor(ai string) string { return cheapModels[ai] }

// ConsolidationModelFor is the model a project's distillation should run on,
// given the AI tool it runs. "" means the project chat's own session, either
// because that is what the project asked for or because ConsolidationModelCheap
// couldn't be resolved for this tool.
func (p Project) ConsolidationModelFor(ai string) string {
	if p.ConsolidationModel == ConsolidationModelCheap {
		return CheapModelFor(ai)
	}
	return p.ConsolidationModel
}

// AgentModelAuto is the AgentModel that asks the project's chat to choose a
// model for each agent it creates, from the task's difficulty (see the "auto"
// section of internal/brief/lead.md.tmpl). It is not a model name and is never
// stored as one: an agent created without a model of its own falls back to the
// installation's setting exactly as it does when the project names nothing.
const AgentModelAuto = "auto"

// DirectAgentModel is the model every new agent of this project is created on,
// or "" when the project names none — either it was never set, or it is on
// AgentModelAuto, where the choice is the chat's per agent rather than the
// project's for all of them.
func (p Project) DirectAgentModel() string {
	if p.AgentModel == AgentModelAuto {
		return ""
	}
	return p.AgentModel
}

// LeadPicksModel reports whether this project's chat chooses each agent's model.
func (p Project) LeadPicksModel() bool { return p.AgentModel == AgentModelAuto }

// ModelTool is the tool AgentModel, AgentEffort, AgentContextWindow and
// AgentMode are settings of: AgentTool, or Claude Code for a project that
// names none, which is what AgentModel always meant.
func (p Project) ModelTool() string {
	if p.AgentTool == "" {
		return "claude"
	}
	return p.AgentTool
}

// AgentDefaults is what this project says an agent on ai starts on: its
// model (DirectAgentModel), effort, context window and permission mode kind,
// or nothing at all for an agent on another tool, since each is a setting of
// ModelTool's.
func (p Project) AgentDefaults(ai string) (model, effort, window, mode string) {
	if ai != p.ModelTool() {
		return "", "", "", ""
	}
	return p.DirectAgentModel(), p.AgentEffort, p.AgentContextWindow, p.AgentMode
}

// AgentTools are the tools a project may name as AgentTool.
var AgentTools = []string{"claude", "codex", "opencode", "cursor", "gemini", "copilot"}

// ModeKinds are the permission modes a project may start its agents on, by
// kind, the one name every tool's menu shares (acp's modeKinds): its standard
// mode, which asks, auto review, full access, and plan, which is the chat's
// Plan toggle rather than a level.
var ModeKinds = []string{"standard", "auto_review", "full_access", "plan"}

// ProjectAgentDefaults are the settings SetProjectAgentDefaults changes; a nil
// one is left as it is.
type ProjectAgentDefaults struct {
	Tool, Model, Effort, ContextWindow, Mode *string
}

// SetProjectAgentDefaults sets the tool this project's new agents run when
// they name none, and what they start on with it. The model, effort, window
// and mode belong to the tool, so changing the tool clears the ones this call
// doesn't set at the same time, rather than leave a Claude Code effort on a
// project that now runs OpenCode.
func (s *Store) SetProjectAgentDefaults(ctx context.Context, name string, d ProjectAgentDefaults) error {
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	if d.Tool != nil && *d.Tool != p.AgentTool {
		if *d.Tool != "" && !slices.Contains(AgentTools, *d.Tool) {
			return fmt.Errorf("%q isn't an AI tool a project's agents can run: choose one of %s, or none", *d.Tool, strings.Join(AgentTools, ", "))
		}
		empty := ""
		for _, v := range []**string{&d.Model, &d.Effort, &d.ContextWindow, &d.Mode} {
			if *v == nil {
				*v = &empty
			}
		}
		p.AgentTool = *d.Tool
	}
	if d.Mode != nil && *d.Mode != "" && !slices.Contains(ModeKinds, *d.Mode) {
		return fmt.Errorf("%q isn't a permission mode: choose one of %s, or none", *d.Mode, strings.Join(ModeKinds, ", "))
	}
	tool := p.ModelTool()
	if d.Effort != nil && *d.Effort != "" && tool != "claude" && tool != "cursor" {
		return fmt.Errorf("the effort is a Claude Code and Cursor setting, and %s has none", tool)
	}
	if d.ContextWindow != nil && *d.ContextWindow != "" && tool != "claude" {
		return fmt.Errorf("the context window is a Claude Code setting, and %s has none", tool)
	}
	if d.Model != nil {
		if err := s.SetProjectAgentModel(ctx, name, *d.Model); err != nil {
			return err
		}
	}
	for column, v := range map[string]*string{"agent_effort": d.Effort, "agent_context_window": d.ContextWindow, "agent_mode": d.Mode} {
		if v == nil {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE projects SET `+column+` = ? WHERE name = ?`, *v, p.Name); err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx, `UPDATE projects SET agent_tool = ? WHERE name = ?`, p.AgentTool, p.Name)
	return err
}

const projectColumns = `name, display_name, root, created_at, claude_account, autonomy, github_account, media_retention_days, finish_notices, agent_model, rollover_threshold, context_budget, consolidation, consolidation_model, allowed_accounts, branch_prefix, nesting, agent_prs, pr_watch, base_sync_off, codex_account, opencode_accounts, cursor_account, full_test_suite, pick_up_issues, pulls_off, agent_tool, agent_effort, agent_context_window, agent_mode, gemini_account, settle_hours, ios_forward_ports, copilot_account, finish_review_off, placement`

// projectPlacement is where the project sits in the sidebar (D79), read
// beside the columns above rather than with them: it is written by the
// layout, never by AddProject, which is what projectColumns is also the
// argument list of.
const projectPlacement = `section, position`

// projectCommit is who the project's commits are by (SetProjectCommitIdentity),
// read beside the columns above for the same reason: AddProject never sets it.
const projectCommit = `commit_name, commit_email, review_model, review_rounds, finish_check, finish_check_set`

// DefaultReviewRounds is how many times a finish review sends work back
// when the project hasn't said (Project.ReviewRounds); MaxReviewRounds is
// the most it may say.
const (
	DefaultReviewRounds = 2
	MaxReviewRounds     = 5
)

// RoundsOfReview is how many times p's finish review sends work back.
func (p Project) RoundsOfReview() int {
	switch {
	case p.ReviewRounds == 0:
		return DefaultReviewRounds
	case p.ReviewRounds < 0:
		return 0
	}
	return min(p.ReviewRounds, MaxReviewRounds)
}

// projectSelect is projectColumns qualified, for the one query that joins the
// sections in to order by them. One source of truth for the column list, so
// adding a column to a project can't leave this behind.
var projectSelect = "p." + strings.ReplaceAll(projectColumns, ", ", ", p.")

// projectOrder is the order the sidebar draws: the sections, in theirs, then
// the projects in no section. Within a list, a project placed by hand comes
// before one nobody has placed, which falls back to what it is called — so an
// installation that has organised nothing is alphabetical, exactly as it was
// before there was an order at all.
const projectOrder = `ORDER BY CASE WHEN p.section = '' THEN 1 ELSE 0 END, s.position,
	CASE WHEN p.position = 0 THEN 1 ELSE 0 END, p.position, lower(p.display_name), p.name`

// AddProject stores a new project. Its DisplayName is what it is called and
// must be free (ProjectNameFree); a Name left empty is made from it
// (ProjectSlug), and one given — a project made before display names, or a
// test's — is both when DisplayName is empty.
func (s *Store) AddProject(ctx context.Context, p Project) error {
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	if p.DisplayName == "" {
		p.DisplayName = p.Name
	}
	if p.DisplayName == "" {
		return errors.New("a project needs a name")
	}
	existing, err := s.projectWhere(ctx, "root = ?", p.Root)
	switch {
	case err == nil:
		return fmt.Errorf("%s is already project %q: %w", p.Root, existing.DisplayName, ErrExists)
	case !errors.Is(err, ErrNotFound):
		return err
	}
	if err := s.ProjectNameFree(ctx, p.DisplayName, ""); err != nil {
		return err
	}
	if p.Name == "" {
		if p.Name, err = s.ProjectSlug(ctx, p.DisplayName); err != nil {
			return err
		}
	} else if _, err := s.projectWhere(ctx, "name = ?", p.Name); err == nil {
		return fmt.Errorf("project %q: %w", p.Name, ErrExists)
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	if p.Autonomy == "" {
		p.Autonomy = AutonomyAsk
	}
	if p.MediaRetentionDays == 0 {
		p.MediaRetentionDays = DefaultMediaRetentionDays
	}
	if p.FinishNotices == "" {
		p.FinishNotices = FinishNoticesLead
	}
	// A project being added says nothing about compaction, so zero here is
	// "unsaid" rather than RolloverOff: switching it off is something the user
	// does afterwards, with SetProjectRolloverThreshold.
	if p.RolloverThreshold == 0 {
		p.RolloverThreshold = DefaultRolloverThreshold
	}
	if p.ContextBudget == 0 {
		p.ContextBudget = DefaultContextBudget
	}
	// Zero is "unsaid" here too, for the same reason: switching consolidation
	// off is something the user does afterwards.
	if p.Consolidation == 0 {
		p.Consolidation = DefaultConsolidation
	}
	// And here, where the empty string is the real choice "the chat's own
	// model": a project being added has said nothing about it, so it gets the
	// default, and asking for the chat's model is done afterwards with
	// SetProjectConsolidationModel.
	if p.ConsolidationModel == "" {
		p.ConsolidationModel = DefaultConsolidationModel
	}
	// And the empty branch prefix is a real choice too, made afterwards with
	// SetProjectBranchPrefix.
	if p.BranchPrefix == "" {
		p.BranchPrefix = DefaultBranchPrefix
	}
	// Zero is the default profile (accountprofiles.go).
	if p.AccountProfile != 0 {
		if _, err := s.AccountProfile(ctx, p.AccountProfile); err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO projects (`+projectColumns+`, account_profile, account_overrides) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
			COALESCE(NULLIF(?, 0), (SELECT id FROM account_profiles WHERE is_default = 1), 1), ?)`,
		p.Name, p.DisplayName, p.Root, p.CreatedAt.Unix(), p.ClaudeAccount, p.Autonomy, p.GitHubAccount, p.MediaRetentionDays,
		p.FinishNotices, p.AgentModel, p.RolloverThreshold, p.ContextBudget, p.Consolidation, p.ConsolidationModel,
		insertedAllowed(p).String(), p.BranchPrefix, p.Nesting, p.AgentPRs, p.PRWatch, p.BaseSyncOff,
		p.CodexAccount, p.OpenCodeAccounts.String(), p.CursorAccount, p.FullTestSuite, p.PickUpIssues, p.PullsOff, p.AgentTool, p.AgentEffort, p.AgentContextWindow, p.AgentMode, p.GeminiAccount, p.SettleHours, joinPorts(p.IOSForwardPorts), p.CopilotAccount, p.FinishReviewOff, p.Placement,
		p.AccountProfile, strings.Join(insertedOverrides(p), ","))
	return err
}

// Project finds a project by either of its names: its slug, exactly, or what
// it is called, in any case. The two can't point at different projects:
// ProjectNameFree and ProjectSlug keep every slug and display name apart,
// case-insensitively, from every other project's.
func (s *Store) Project(ctx context.Context, name string) (Project, error) {
	p, err := s.projectWhere(ctx, "name = ?", name)
	if errors.Is(err, ErrNotFound) {
		if slug, ok, ferr := s.projectCalled(ctx, strings.TrimSpace(name), ""); ferr != nil {
			return Project{}, ferr
		} else if ok {
			p, err = s.projectWhere(ctx, "name = ?", slug)
		}
	}
	if errors.Is(err, ErrNotFound) {
		return Project{}, fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return p, err
}

// sameName compares two project names the way the user would: ignoring case,
// and the different ways Unicode can spell one accented letter.
func sameName(a, b string) bool {
	return strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}

// projectCalled finds the slug of the project, other than except, that name
// is the slug or the display name of, in any case.
func (s *Store) projectCalled(ctx context.Context, name, except string) (string, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, display_name FROM projects WHERE name != ?`, except)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var slug, display string
		if err := rows.Scan(&slug, &display); err != nil {
			return "", false, err
		}
		if sameName(name, display) || sameName(name, slug) {
			return slug, true, nil
		}
	}
	return "", false, rows.Err()
}

// ProjectNameFree reports, as an error wrapping ErrExists, a display name
// another project than except (a slug, or "") already answers to, as its
// own name or its slug, in any case; or one that is the Home chat's.
func (s *Store) ProjectNameFree(ctx context.Context, display, except string) error {
	if sameName(display, HomeProject) {
		return fmt.Errorf("%s is the Home chat's name (choose another name): %w", display, ErrExists)
	}
	slug, ok, err := s.projectCalled(ctx, display, except)
	if err != nil {
		return err
	}
	if ok {
		other, err := s.projectWhere(ctx, "name = ?", slug)
		if err != nil {
			return err
		}
		return fmt.Errorf("there's already a project called %s (choose another name): %w", other.DisplayName, ErrExists)
	}
	return nil
}

// ProjectSlug is the slug a new project with that display name gets: one no
// project has as its slug or its display name (naming.ProjectSlug).
func (s *Store) ProjectSlug(ctx context.Context, display string) (string, error) {
	var lookErr error
	slug := naming.ProjectSlug(display, func(slug string) bool {
		if lookErr != nil {
			return false
		}
		_, ok, err := s.projectCalled(ctx, slug, "")
		lookErr = err
		return ok
	})
	return slug, lookErr
}

// SetProjectDisplayName renames a project: only what it is called changes,
// never its slug, so nothing on disk or in Incus moves.
func (s *Store) SetProjectDisplayName(ctx context.Context, name, display string) error {
	display = strings.TrimSpace(display)
	if display == "" {
		return errors.New("a project needs a name")
	}
	if err := s.ProjectNameFree(ctx, display, name); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET display_name = ? WHERE name = ?`, display, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// Projects lists every project in the order the sidebar shows them (D79).
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	profiles, err := s.accountProfilesByID(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectSelect+`, p.section, p.position, p.commit_name, p.commit_email, p.review_model, p.review_rounds, p.finish_check, p.finish_check_set, p.account_profile, p.account_overrides, p.own_places, p.all_computers, p.places
		FROM projects p LEFT JOIN project_sections s ON s.id = p.section `+projectOrder)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var projects []Project
	for rows.Next() {
		var p Project
		var created int64
		var allowed, opencode, ports, overrides, places string
		var own Places
		if err := rows.Scan(&p.Name, &p.DisplayName, &p.Root, &created, &p.ClaudeAccount, &p.Autonomy, &p.GitHubAccount, &p.MediaRetentionDays,
			&p.FinishNotices, &p.AgentModel, &p.RolloverThreshold, &p.ContextBudget, &p.Consolidation,
			&p.ConsolidationModel, &allowed, &p.BranchPrefix, &p.Nesting, &p.AgentPRs, &p.PRWatch, &p.BaseSyncOff,
			&p.CodexAccount, &opencode, &p.CursorAccount, &p.FullTestSuite, &p.PickUpIssues, &p.PullsOff, &p.AgentTool, &p.AgentEffort, &p.AgentContextWindow, &p.AgentMode, &p.GeminiAccount, &p.SettleHours, &ports, &p.CopilotAccount, &p.FinishReviewOff, &p.Placement, &p.Section, &p.Position,
			&p.CommitName, &p.CommitEmail, &p.ReviewModel, &p.ReviewRounds, &p.FinishCheck, &p.FinishCheckSet, &p.AccountProfile, &overrides, &p.OwnPlaces, &own.AllComputers, &places); err != nil {
			return nil, err
		}
		p.CreatedAt = time.Unix(created, 0)
		p.Allowed = ParseAccountLists(allowed)
		p.ClaudeAccounts = p.Allowed["claude"]
		p.OpenCodeAccounts = ParseAccountMap(opencode)
		p.IOSForwardPorts = splitPorts(ports)
		p.useProfile(profiles[p.AccountProfile], overrides)
		own.Allowed, own.AccountPools = splitPlaces(places), s.accountPoolNames()
		p.usePlaces(profiles[p.AccountProfile], own)
		projects = append(projects, p)
	}
	return projects, rows.Err()
}

func (s *Store) RemoveProject(ctx context.Context, name string) error {
	// Its agents' time still queued (resources.go) goes too: none is written
	// from here on.
	s.timing.write.Lock()
	defer s.timing.write.Unlock()
	// One transaction, so a project is never left half removed. The store's
	// connection takes the write lock when it begins, which also keeps an
	// agent from being added between the count and the delete.
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var agents int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM agents WHERE project = ?`, name).Scan(&agents); err != nil {
		return err
	}
	if agents > 0 {
		return fmt.Errorf("project %q still has %d agent(s): destroy them first", name, agents)
	}
	// Rows that reference the project come out first, then the project.
	for _, table := range projectOwned {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE project = ?`, name); err != nil {
			return fmt.Errorf("removing project %q's %s: %w", name, table, err)
		}
	}
	// And what another project's lead said to it, or agreed with it.
	for _, table := range peerOwned {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE peer = ?`, name); err != nil {
			return fmt.Errorf("removing project %q's %s: %w", name, table, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM last_reads WHERE owner = ?`, LastReadProject(name)); err != nil {
		return fmt.Errorf("removing project %q's last reads: %w", name, err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	// A project added again under this name is a new one, so it isn't left out
	// of automatic approval (SettingAutoApproveExcluded).
	if _, err := tx.ExecContext(ctx, `UPDATE settings
		SET value = (SELECT json_group_array(value) FROM json_each(settings.value) WHERE value <> ?)
		WHERE key = ? AND json_valid(value)`, name, SettingAutoApproveExcluded); err != nil {
		return err
	}
	// The hole it left in its list is closed up, so positions stay 1..n (D79).
	if err := renumber(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.dropResources(name)
	return nil
}

// projectOwned is every table with a project column that goes when the
// project does, so a project added again under the same name starts from
// nothing: not its old chat, memory, keys, sign-ins or agent numbering, and
// nothing that references projects(name) is left to fail the delete. A new
// table keyed by project must be listed here or in projectKept
// (TestEveryProjectTableIsRemovedOrKept).
var projectOwned = []string{
	"project_files",
	// Whether it is synced with the user's other computers; its records go
	// with the sync (RemoveSyncProject).
	"sync_projects",
	// agent_seq has a foreign key to projects: an agent ever made leaves a row.
	"agent_seq",
	"pool_chats",
	// Which agents arrived from a paired AgentBox: of no use once the project is gone.
	"agent_arrivals",
	// Members first: they point at their group.
	"agent_group_members",
	"agent_groups",
	"pr_watches",
	"pr_merge_when_green",
	// Where its agents' time went (resources.go).
	"resource_time",
	"resource_calls",
	"pr_steering",
	"pr_steer_users",
	"pr_steers",
	"fork_pulls",
	"fork_authors",
	"todos",
	"quota_plans",
	"agent_goals",
	"agent_tasks",
	// Which paired AgentBox made which agent (sharepeers.go).
	"share_peer_agents",
	// What a paired AgentBox's lead sent its lead (pairedleads.go).
	"paired_lead_ops",
	"peer_agents",
	"remote_agents",
	"remote_removed",
	"remote_reviews",
	"remote_sessions_closed",
	"lead_sessions",
	"lead_session_groups",
	"lead_session_ids",
	"lead_session_seen",
	"agent_queue",
	"agent_events",
	"agent_reviews",
	"review_notes",
	"review_cases",
	"review_headlines",
	"review_marks",
	"review_rounds",
	// Its files are in the agent's media directory, which goes with it.
	"superseded_media",
	"agent_claims",
	"issue_agents",
	"checkpoints",
	"questions",
	"notifications",
	"running_turns",
	"auto_resumes",
	// Timing is for finding out where time goes now, not a record to keep.
	"timing",
	// What its tools' workers take: learned again if it comes back.
	"worker_memory",
	"chat_items", // and its packs, by trigger
	"chats",
	"chat_packed",
	"chat_reads",
	"archived_agents",
	// Its secrets and connectors can't be read by anything once it's gone.
	"secrets",
	"secret_shares",
	"connectors",
	"connector_projects",
	"skill_projects",
	// Project memory (D72).
	"memory_serves",
	"memory_anchors",
	"memory_duplicates",
	"consolidation_passes",
	"working_memory",
	"memories",
	"agent_reports",
	"artifacts",
	"events",
	// Its lead's talks with other projects' (projectthreads.go).
	"project_threads",
	"project_messages",
	"project_links",
	"project_icons",
	// Its scheduled tasks and what they did (schedules.go).
	"schedules",
	"schedule_runs",
	"schedule_events",
	// Its agent lifecycle hooks and their runs (hooks.go).
	"hooks",
	"hook_runs",
}

// peerOwned is the tables that also name a project as peer: the other side
// of a talk between two projects' leads, or of a shared secret, which goes
// with either of them.
var peerOwned = []string{"project_threads", "project_messages", "project_links", "secret_shares"}

// projectKept is the project-keyed tables a removed project leaves alone, and
// why.
var projectKept = map[string]string{
	// agents is no exception to the rule: RemoveProject refuses while one is left.
	"agents": "a project with agents can't be removed",
	// Media has files on disk, and its favorites outlive their agents on
	// purpose; the retention sweep owns it, and deleting rows here would
	// strand the files.
	"media": "files on disk, swept by the media retention",
	// The ledger of what was spent, which `agentbox tokens` totals across
	// projects: a removed project's spending still happened.
	"token_usage": "spend history",
	// What a paired AgentBox did here (sharepeers.go) is the peer's history,
	// trimmed per peer and removed with it.
	"share_activity": "a paired AgentBox's history, removed with the peer",
}

// SetProjectClaudeAccount picks the Claude Code account a project's new agents
// use. An empty name falls back to the machine's default account.
func (s *Store) SetProjectClaudeAccount(ctx context.Context, name, account string) error {
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	return s.SetProjectClaudeAccounts(ctx, name, account, p.ClaudeAccounts)
}

// SetProjectClaudeAccounts sets a project's own Claude Code account and the
// accounts its agents may use, together, so the app can change both at once;
// an empty list allows every account. A list that leaves out the
// project's own account is refused rather than moving the project to another
// one: which account is billed stays something the user chose.
func (s *Store) SetProjectClaudeAccounts(ctx context.Context, name, account string, allowed []string) error {
	var list []string
	for _, a := range allowed {
		if a = strings.TrimSpace(a); a != "" && !slices.Contains(list, a) {
			list = append(list, a)
		}
	}
	if len(list) > 0 && account != "" && !slices.Contains(list, account) {
		return fmt.Errorf("%s may only use the Claude Code accounts %s, and its own account %q isn't one of them: add it, or make one of those the project's account",
			name, strings.Join(list, ", "), account)
	}
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE projects SET claude_account = ?, allowed_accounts = ? WHERE name = ?`,
		account, p.Allowed.with("claude", list).String(), p.Name); err != nil {
		return err
	}
	// Chosen for this project, so no longer its profile's (accountprofiles.go).
	return s.overrideTools(ctx, p, "claude")
}

// insertedAllowed is a project being added's Allowed, with its
// ClaudeAccounts, which callers made before Allowed still set.
func insertedAllowed(p Project) AccountLists {
	if len(p.ClaudeAccounts) > 0 {
		return p.Allowed.with("claude", p.ClaudeAccounts)
	}
	return p.Allowed
}

// ClaudeAccountRename is what renaming a Claude Code account carried over.
type ClaudeAccountRename struct {
	// Projects are the projects whose own account or allow-list named it.
	Projects []string
	// Agents are the agents on it, by project/name, the projects' chats
	// included.
	Agents []string
}

// RenameClaudeAccount carries every reference to a Claude Code account over to
// its new name, in one transaction: each project's own account and allow-list,
// each agent's account (the leads' too), and the account's usage-limit
// reading. A reading already filed under the new name belongs to an account
// that no longer exists, and is replaced. The token ledger names no account,
// so it has nothing to carry. move, when not nil, runs inside the transaction
// — it is where the credentials store renames the token — and an error from
// it undoes the whole rename.
func (s *Store) RenameClaudeAccount(ctx context.Context, old, name string, move func() error) (ClaudeAccountRename, error) {
	var done ClaudeAccountRename
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return done, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT name, claude_account, allowed_accounts FROM projects ORDER BY name`)
	if err != nil {
		return done, err
	}
	type project struct {
		name, account string
		allowed       AccountLists
	}
	var changed []project
	for rows.Next() {
		var p project
		var allowed string
		if err := rows.Scan(&p.name, &p.account, &allowed); err != nil {
			_ = rows.Close()
			return done, err
		}
		// The new name was free, but an allow-list may still name a removed
		// account of that name: it keeps one entry, where the old one was.
		lists, named := ParseAccountLists(allowed).renamed("claude", old, name)
		if p.account != old && !named {
			continue
		}
		if p.account == old {
			p.account = name
		}
		p.allowed = lists
		changed = append(changed, p)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return done, err
	}
	for _, p := range changed {
		if _, err := tx.ExecContext(ctx, `UPDATE projects SET claude_account = ?, allowed_accounts = ? WHERE name = ?`,
			p.account, p.allowed.String(), p.name); err != nil {
			return done, err
		}
		done.Projects = append(done.Projects, p.name)
	}

	profiled, err := renameInProfiles(ctx, tx, "claude", old, name)
	if err != nil {
		return done, err
	}
	for _, project := range profiled {
		if !slices.Contains(done.Projects, project) {
			done.Projects = append(done.Projects, project)
		}
	}

	rows, err = tx.QueryContext(ctx, `SELECT project, name FROM agents WHERE claude_account = ? ORDER BY project, name`, old)
	if err != nil {
		return done, err
	}
	for rows.Next() {
		var project, agent string
		if err := rows.Scan(&project, &agent); err != nil {
			_ = rows.Close()
			return done, err
		}
		done.Agents = append(done.Agents, project+"/"+agent)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return done, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agents SET claude_account = ? WHERE claude_account = ?`, name, old); err != nil {
		return done, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM claude_limits WHERE account = ?`, name); err != nil {
		return done, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE claude_limits SET account = ? WHERE account = ?`, name, old); err != nil {
		return done, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM limit_history WHERE account = ?`, name); err != nil {
		return done, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE limit_history SET account = ? WHERE account = ?`, name, old); err != nil {
		return done, err
	}
	if move != nil {
		if err := move(); err != nil {
			return ClaudeAccountRename{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ClaudeAccountRename{}, err
	}
	return done, nil
}

// SetProjectGitHubAccount picks the GitHub account a project's new agents use.
// An empty name falls back to the machine's default account.
func (s *Store) SetProjectGitHubAccount(ctx context.Context, name, account string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET github_account = ? WHERE name = ?`, account, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectAutonomy sets how much a project's chat does on its own.
func (s *Store) SetProjectAutonomy(ctx context.Context, name, autonomy string) error {
	if autonomy != AutonomyAsk && autonomy != AutonomyOn {
		return fmt.Errorf("unknown autonomy %q: use ask or on", autonomy)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET autonomy = ? WHERE name = ?`, autonomy, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectAgentModel sets the model this project's new agents are created
// on. Three values, and each means something different where it is read:
//
//   - "" follows the installation's setting, which is what every project did
//     before this existed.
//   - a model name: every agent of the project starts on it, unless a model is
//     named for one agent as it is created.
//   - AgentModelAuto: the project's chat chooses per task, and an agent it
//     chose nothing for falls back to the installation's setting.
//
// The model is not checked against the account's menu, for the reason
// ChatChoices gives: the adapter resolves aliases the menu never lists
// (D45), so a literal check would
// reject choices that work. "default" is refused, because it is the menu's own
// word for "no model of my own" rather than a model id — stored as one, every
// turn of every agent of the project would fail.
func (s *Store) SetProjectAgentModel(ctx context.Context, name, model string) error {
	if model == "default" {
		return errors.New(`"default" is the model menu's own word for "no model of my own", not a model: leave it empty to follow the model new agents start on`)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET agent_model = ? WHERE name = ?`, model, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// DefaultBranchPrefix is the BranchPrefix of a project that hasn't chosen one.
const DefaultBranchPrefix = "agentbox/"

// SetProjectBranchPrefix sets what this project's new agents' branches are
// named with, before the agent's name. It must make a valid branch name (see
// gitrepo.CheckBranchPrefix); "" names the branch after the agent alone.
func (s *Store) SetProjectBranchPrefix(ctx context.Context, name, prefix string) error {
	if err := gitrepo.CheckBranchPrefix(prefix); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET branch_prefix = ? WHERE name = ?`, prefix, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectNesting turns this project's agents' nesting on or off: whether
// they run a real Incus daemon of their own, inside their own container.
func (s *Store) SetProjectNesting(ctx context.Context, name string, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET nesting = ? WHERE name = ?`, on, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectIOSForwardPorts sets the ports this project's agents may forward
// to the Mac's localhost.
func (s *Store) SetProjectIOSForwardPorts(ctx context.Context, name string, ports []int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET ios_forward_ports = ? WHERE name = ?`, joinPorts(ports), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

func joinPorts(ports []int) string {
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ",")
}

func splitPorts(s string) []int {
	var ports []int
	for _, f := range strings.Split(s, ",") {
		if p, err := strconv.Atoi(strings.TrimSpace(f)); err == nil {
			ports = append(ports, p)
		}
	}
	return ports
}

// SetProjectFullTestSuite sets whether this project's agents may run a whole
// test suite while the installation blocks them.
func (s *Store) SetProjectFullTestSuite(ctx context.Context, name string, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET full_test_suite = ? WHERE name = ?`, on, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectAgentPRs sets whether this project's agents push their own branch
// and open their own pull request.
func (s *Store) SetProjectAgentPRs(ctx context.Context, name string, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET agent_prs = ? WHERE name = ?`, on, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectFinishReview sets whether an agent's work is reviewed before
// this project's lead hears it finished.
func (s *Store) SetProjectFinishReview(ctx context.Context, name string, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET finish_review_off = ? WHERE name = ?`, !on, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectBaseSync sets whether the daemon keeps this project's base branch
// up to date with its remote.
func (s *Store) SetProjectBaseSync(ctx context.Context, name string, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET base_sync_off = ? WHERE name = ?`, !on, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectPulls sets whether the app shows this project's Pull requests tab.
func (s *Store) SetProjectPulls(ctx context.Context, name string, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET pulls_off = ? WHERE name = ?`, !on, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectPRWatch sets whether the daemon watches this project's agents'
// pull requests: "" to follow the installation, PRWatchOn or PRWatchOff.
func (s *Store) SetProjectPRWatch(ctx context.Context, name, watch string) error {
	if watch != "" && watch != PRWatchOn && watch != PRWatchOff {
		return fmt.Errorf("unknown pull request watch %q: use on, off, or nothing to follow Settings", watch)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET pr_watch = ? WHERE name = ?`, watch, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectMediaRetentionDays sets how long this project keeps media whose
// agent is gone before the daemon sweeps it away.
func (s *Store) SetProjectMediaRetentionDays(ctx context.Context, name string, days int) error {
	if days < 1 {
		return fmt.Errorf("invalid media retention %d: use at least 1 day", days)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET media_retention_days = ? WHERE name = ?`, days, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectFinishNotices sets what happens when one of a project's agents
// finishes: tell its chat, only record it, or let the agent decide.
func (s *Store) SetProjectFinishNotices(ctx context.Context, name, notices string) error {
	if notices != FinishNoticesChat && notices != FinishNoticesOff && notices != FinishNoticesLead {
		return fmt.Errorf("unknown finish notices %q: use chat, off or lead", notices)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET finish_notices = ? WHERE name = ?`, notices, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectRolloverThreshold sets how full this project's chat lets the
// model's context get before the conversation is compacted, as a percentage of
// it. RolloverOff switches compaction off.
func (s *Store) SetProjectRolloverThreshold(ctx context.Context, name string, percent int) error {
	if percent != RolloverOff && (percent < MinRolloverThreshold || percent > MaxRolloverThreshold) {
		return fmt.Errorf("invalid rollover threshold %d: use 0 to switch it off, or a percentage between %d and %d",
			percent, MinRolloverThreshold, MaxRolloverThreshold)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET rollover_threshold = ? WHERE name = ?`, percent, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectContextBudget sets how many estimated tokens one context built
// from this project's memory may cost (D75). There is no "off": a consumer
// always gets something, and the smallest budget worth having is
// MinContextBudget.
func (s *Store) SetProjectContextBudget(ctx context.Context, name string, tokens int) error {
	if tokens < MinContextBudget || tokens > MaxContextBudget {
		return fmt.Errorf("invalid context budget %d: use between %d and %d tokens",
			tokens, MinContextBudget, MaxContextBudget)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET context_budget = ? WHERE name = ?`, tokens, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectConsolidation sets how many new events this project gathers
// before its chat is asked to distil them into memories. ConsolidationOff
// switches consolidation off for the project altogether.
func (s *Store) SetProjectConsolidation(ctx context.Context, name string, every int) error {
	if every != ConsolidationOff && (every < MinConsolidation || every > MaxConsolidation) {
		return fmt.Errorf("invalid consolidation %d: use 0 to switch it off, or a number of events between %d and %d",
			every, MinConsolidation, MaxConsolidation)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET consolidation = ? WHERE name = ?`, every, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectConsolidationModel sets which model distils this project's events
// into memories (D78): ConsolidationModelCheap for the cheap model of the AI
// tool it runs, a model id to name one, or ConsolidationModelChat ("") for
// whatever the project's chat is running on.
//
// A model id is stored as it is typed and checked no further. AgentBox invents
// no model list (D45): whether an account can run what it named is the AI
// tool's answer, and it gives it when the pass runs — where a refusal falls
// back to the chat's own session rather than losing the consolidation.
func (s *Store) SetProjectConsolidationModel(ctx context.Context, name, model string) error {
	model = strings.TrimSpace(model)
	if len(model) > MaxConsolidationModelLen || strings.ContainsAny(model, " \t\n") {
		return fmt.Errorf("invalid consolidation model %q: use a model id, %q, or nothing at all for whatever the chat runs on",
			model, ConsolidationModelCheap)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET consolidation_model = ? WHERE name = ?`, model, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

func (s *Store) projectWhere(ctx context.Context, where string, arg any) (Project, error) {
	var p Project
	var created int64
	var allowed, opencode, ports, overrides, places string
	var own Places
	err := s.db.QueryRowContext(ctx, `SELECT `+projectColumns+`, `+projectPlacement+`, `+projectCommit+`, account_profile, account_overrides, own_places, all_computers, places FROM projects WHERE `+where, arg).
		Scan(&p.Name, &p.DisplayName, &p.Root, &created, &p.ClaudeAccount, &p.Autonomy, &p.GitHubAccount, &p.MediaRetentionDays,
			&p.FinishNotices, &p.AgentModel, &p.RolloverThreshold, &p.ContextBudget, &p.Consolidation,
			&p.ConsolidationModel, &allowed, &p.BranchPrefix, &p.Nesting, &p.AgentPRs, &p.PRWatch, &p.BaseSyncOff,
			&p.CodexAccount, &opencode, &p.CursorAccount, &p.FullTestSuite, &p.PickUpIssues, &p.PullsOff, &p.AgentTool, &p.AgentEffort, &p.AgentContextWindow, &p.AgentMode, &p.GeminiAccount, &p.SettleHours, &ports, &p.CopilotAccount, &p.FinishReviewOff, &p.Placement, &p.Section, &p.Position,
			&p.CommitName, &p.CommitEmail, &p.ReviewModel, &p.ReviewRounds, &p.FinishCheck, &p.FinishCheckSet, &p.AccountProfile, &overrides, &p.OwnPlaces, &own.AllComputers, &places)
	p.Allowed = ParseAccountLists(allowed)
	p.ClaudeAccounts = p.Allowed["claude"]
	p.OpenCodeAccounts = ParseAccountMap(opencode)
	p.IOSForwardPorts = splitPorts(ports)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	p.CreatedAt = time.Unix(created, 0)
	if err != nil {
		return p, err
	}
	profile, err := s.AccountProfile(ctx, p.AccountProfile)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return p, err
	}
	p.useProfile(profile, overrides)
	own.Allowed, own.AccountPools = splitPlaces(places), s.accountPoolNames()
	p.usePlaces(profile, own)
	return p, nil
}

// Agent statuses. An agent stays "creating" if AgentBox died mid-create;
// destroy cleans it up.
const (
	AgentCreating = "creating"
	AgentReady    = "ready"
	// AgentQueued is an agent waiting in its project's queue: its name,
	// title and branch are chosen, but it has no worktree and no machine
	// until the daemon starts it (queue.go, and package daemon's).
	AgentQueued = "queued"
	// AgentDestroying is an agent whose destroy has begun: its machine is
	// being deleted, and it is archived once that is done. Lists of live
	// agents leave it out.
	AgentDestroying = "destroying"
)

type Agent struct {
	Project    string
	Name       string
	Instance   string
	AI         string
	Autonomous bool
	Branch     string
	BaseRef    string
	BaseCommit string
	Worktree   string
	Status     string
	CreatedAt  time.Time
	Source     string // the snapshot the machine was copied from
	Title      string // what the user calls the agent; optional
	// ClaudeAccount is the Claude Code account whose token this agent holds.
	// It is resolved when the agent is created, and empty for agents that
	// don't run Claude Code.
	ClaudeAccount string
	// GitHubAccount is the GitHub account whose token this agent holds. It is
	// resolved when the agent is created, and empty when none is stored.
	GitHubAccount string
	// CodexAccount, OpenCodeAccounts, CursorAccount, GeminiAccount and
	// CopilotAccount are the accounts whose
	// login this agent holds for its AI tool, resolved when it is created
	// (OpenCode's, the one each provider got); empty for the tools it doesn't
	// run. A lead's follow the tool its chat runs.
	CodexAccount     string
	OpenCodeAccounts AccountMap
	CursorAccount    string
	GeminiAccount    string
	CopilotAccount   string
	// Placement is where the machine runs: "" for this machine, or
	// "pool:<name>" (pool.ParsePlacement).
	Placement string
	// PoolPlacement is the hub's ID of the placement this agent holds on its
	// pool, while it holds one (SetAgentPoolPlacement).
	PoolPlacement string
	// HookVars are what its creator gave its lifecycle hooks, which their
	// templates read as {{vars.<name>}} (internal/hooks); nil for none.
	HookVars map[string]string
	// NoFiles is an agent made to be given none of the project's gitignored
	// files (--no-env), which holds for it wherever it goes.
	NoFiles bool
	// Interface is how you work with the agent's AI tool: in the app's chat
	// (InterfaceChat), or on its own command line in the terminal (InterfaceCLI).
	Interface string
	// Role is RoleWorker for an ordinary agent, or RoleLead for the one that
	// drives a project's chat. A lead runs on the host: it keeps the reserved
	// instance name, because the column is UNIQUE, but no such machine exists.
	// Ask IsLead, never Instance, before touching a machine.
	Role string
	// FinishNotice is this agent's own choice of what it does to its
	// project's chat when it genuinely finishes: FinishNoticesChat (wake it),
	// FinishNoticesOff (only record it), or "" to leave it unsaid, which
	// means the same as FinishNoticesChat. It is read only when the
	// project's own FinishNotices is FinishNoticesLead; otherwise the
	// project decides for every agent and this is ignored.
	FinishNotice string
	// PausedAt is when this agent was last paused, for "auto-stop idle agents"
	// (internal/daemon/autostopidle.go): a paused agent still holds its RAM
	// and swap, so it counts as idle from this moment rather than from
	// whatever it was last doing before it was paused. Zero when it has never
	// been paused, or was resumed or started since.
	PausedAt time.Time
	// StoppedAt is when this agent's machine was last stopped through
	// AgentBox (agent.Manager.Stop), for "remove stopped agents' machines".
	// It isn't cleared on start: a start after it (the machine's last use)
	// makes it stale, which the reader checks. Zero when never recorded.
	StoppedAt time.Time
	// Hold is why this agent is On hold, HoldMemory or HoldIdle, since
	// HoldAt; "" when it isn't. It is a mark beside the machine's state, never
	// a reason to remove the agent.
	Hold   string
	HoldAt time.Time
	// ID is an identity distinct from Name, set once at AddAgent and never
	// reused: what tells this agent apart from a different one that later
	// gets its name, for a row that outlives it on purpose (token_usage).
	ID string
	// Connectors limits which of its project's connectors the agent is
	// given, by name: nil for every one, empty for none. Its own connectors
	// are always its.
	Connectors []string
	// CreatedBySession is the chat session that made this agent, which its
	// finish and stall notices, questions and pull request watch go back to:
	// "" for none, as for every agent the user made or whose session was
	// deleted, whose notices go to the most recently active session
	// (leadsessions.go). A session's own lead row has none: its session is in
	// its name.
	CreatedBySession string
	// Untrusted is the pull request from a fork this agent was made for, when
	// the user hadn't allowed it: a stranger's code and text. The agent gets no
	// secrets, connectors, GitHub account or project memory, and can't write
	// the project's .git. It is set once and never cleared: what already ran
	// in the machine can't be taken back. nil for every other agent.
	Untrusted *api.UntrustedPull
}

// GetsConnector reports whether a project connector of that name reaches the
// agent, as far as its limit goes.
func (a Agent) GetsConnector(name string) bool {
	return a.Connectors == nil || slices.Contains(a.Connectors, name)
}

// IsLead reports whether the agent is a project's lead, which runs on the host
// rather than in a machine of its own.
func (a Agent) IsLead() bool { return a.Role == RoleLead }

// Agent interfaces.
const (
	InterfaceChat = "chat"
	InterfaceCLI  = "cli"
)

// Agent roles.
const (
	RoleWorker = "worker"
	RoleLead   = "lead"
)

// LeadName is the reserved name of a project's lead agent.
const LeadName = "lead"

// HomeProject is the key the Home chat is kept under: the user's main chat,
// across every project and tied to none. It drives a lead like a project's
// (HomeProject/LeadName), so its conversation, session and token rows sit in
// the same tables, but it has no projects row and no agents row. A project's
// slug can't start with an underscore (naming.ProjectSlug), and no project
// may be called it (ProjectNameFree), so no project ever shares it.
const HomeProject = "_home"

// IsHome reports whether the agent is the Home chat's lead.
func (a Agent) IsHome() bool { return a.Project == HomeProject && a.Role == RoleLead }

func (a Agent) Ref() string { return a.Project + "/" + a.Name }

const agentColumns = `project, name, instance, ai, autonomous, branch, base_ref, base_commit, worktree, status, created_at, source, title, claude_account, interface, role, github_account, finish_notice, id, connectors, codex_account, opencode_accounts, cursor_account, created_by_session, gemini_account, copilot_account, placement, pool_placement, hook_vars, untrusted, no_files`

func (s *Store) AddAgent(ctx context.Context, a Agent) error {
	if a.Interface == "" {
		a.Interface = InterfaceCLI
	}
	if a.Role == "" {
		a.Role = RoleWorker
	}
	if a.ID == "" {
		a.ID = NewAgentID()
	}
	connectors, err := connectorLimit(a.Connectors)
	if err != nil {
		return err
	}
	hookVars := ""
	if len(a.HookVars) > 0 {
		b, err := json.Marshal(a.HookVars)
		if err != nil {
			return err
		}
		hookVars = string(b)
	}
	untrusted, err := untrustedColumn(a.Untrusted)
	if err != nil {
		return err
	}
	// A name stays its agent's for good, archived or not: its chat, media
	// and pull request are still filed under it.
	var archived int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM archived_agents WHERE project = ? AND name = ?`, a.Project, a.Name).Scan(&archived); err != nil {
		return err
	}
	if archived > 0 {
		return fmt.Errorf("agent %s: a past agent has that name: %w", a.Ref(), ErrExists)
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO agents (`+agentColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Project, a.Name, a.Instance, a.AI, a.Autonomous, a.Branch, a.BaseRef, a.BaseCommit, a.Worktree, a.Status, a.CreatedAt.Unix(), a.Source, a.Title, a.ClaudeAccount, a.Interface, a.Role, a.GitHubAccount, a.FinishNotice, a.ID, connectors,
		a.CodexAccount, a.OpenCodeAccounts.String(), a.CursorAccount, a.CreatedBySession, a.GeminiAccount, a.CopilotAccount, a.Placement, a.PoolPlacement, hookVars, untrusted, a.NoFiles)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return fmt.Errorf("agent %s: %w", a.Ref(), ErrExists)
	}
	if err != nil {
		return err
	}
	// A conversation left by an earlier agent of the same name isn't this one's.
	// A lead's settings are kept: a session's name is never reused, so its
	// chat row was written for it before its first turn made it — what its
	// composer chose, or what it inherited from the session it was opened
	// after (the daemon's inheritSessionSettings) — and is its own.
	if a.Role == RoleLead {
		return removeChatItems(ctx, s.db, a.Project, a.Name)
	}
	return removeChat(ctx, s.db, a.Project, a.Name)
}

func (s *Store) SetAgentStatus(ctx context.Context, project, name, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET status = ? WHERE project = ? AND name = ?`, status, project, name)
	return err
}

// SetAgentPoolPlacement records the hub's ID of the placement an agent holds
// on its pool; "" when it holds none.
func (s *Store) SetAgentPoolPlacement(ctx context.Context, project, name, placementID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET pool_placement = ? WHERE project = ? AND name = ?`, placementID, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// SetAgentPlace records that an agent's machine is somewhere else now (a move,
// agent.Manager.Move): its placement ("" for this machine, or "pool:<name>")
// and its worktree there, holding no pool placement yet.
func (s *Store) SetAgentPlace(ctx context.Context, project, name, placement, worktree string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET placement = ?, worktree = ?, pool_placement = '' WHERE project = ? AND name = ?`, placement, worktree, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// SetAgentWorktree records where an agent's worktree is in its machine: for
// an agent on a pool, where its runner cloned the repository.
func (s *Store) SetAgentWorktree(ctx context.Context, project, name, worktree string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET worktree = ? WHERE project = ? AND name = ?`, worktree, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// SetProjectFinishCheck sets the command the project's new agents must pass
// before they finish: "" turns it off. set false goes back to the default,
// the repository's scripts/check.sh when it has one.
func (s *Store) SetProjectFinishCheck(ctx context.Context, name, command string, set bool) error {
	if !set {
		command = ""
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET finish_check = ?, finish_check_set = ? WHERE name = ?`, command, set, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectCommitIdentity sets who the project's commits are by: "" for
// either follows the GitHub account its agents push with. The caller has
// checked them (agent.CheckCommitIdentity).
func (s *Store) SetProjectCommitIdentity(ctx context.Context, name, commitName, commitEmail string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET commit_name = ?, commit_email = ? WHERE name = ?`, commitName, commitEmail, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetProjectReviewer sets the model a project's finish review runs on ("" for
// its default) and how many times it sends work back, as Project.ReviewRounds
// stores it (0 the default, -1 never).
func (s *Store) SetProjectReviewer(ctx context.Context, name, model string, rounds int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET review_model = ?, review_rounds = ? WHERE name = ?`, model, rounds, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

func (s *Store) SetAgentTitle(ctx context.Context, project, name, title string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET title = ? WHERE project = ? AND name = ?`, title, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// SetAgentClaudeAccount records the Claude Code account an agent's token comes
// from. The token itself is written into the agent by package agent.
func (s *Store) SetAgentClaudeAccount(ctx context.Context, project, name, account string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET claude_account = ? WHERE project = ? AND name = ?`, account, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// SetAgentAI records the AI tool an agent runs: a lead's, once its chat has
// switched to another (Store.Chat's Tool).
func (s *Store) SetAgentAI(ctx context.Context, project, name, ai string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET ai = ? WHERE project = ? AND name = ?`, ai, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// SetAgentGitHubAccount records the GitHub account an agent's token comes
// from. The token itself is written into the agent by package agent.
func (s *Store) SetAgentGitHubAccount(ctx context.Context, project, name, account string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET github_account = ? WHERE project = ? AND name = ?`, account, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// GitHubAccountRename is what renaming a GitHub account carried over.
type GitHubAccountRename struct {
	// Projects are the projects whose new agents get the account.
	Projects []string
	// Agents are the agents holding its token, by project/name.
	Agents []string
}

// RenameGitHubAccount carries every reference to a GitHub account over to its
// new name, in one transaction: each project's account and each agent's.
// Projects on the machine's default name no account, so the default marker
// the credentials store moves is all they need. move, when not nil, runs
// inside the transaction — it is where the credentials store renames the
// token — and an error from it undoes the whole rename.
func (s *Store) RenameGitHubAccount(ctx context.Context, old, name string, move func() error) (GitHubAccountRename, error) {
	var done GitHubAccountRename
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return done, err
	}
	defer func() { _ = tx.Rollback() }()

	collect := func(query string, scan func(*sql.Rows) (string, error)) ([]string, error) {
		rows, err := tx.QueryContext(ctx, query, old)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			v, err := scan(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	}
	if done.Projects, err = collect(`SELECT name FROM projects WHERE github_account = ? ORDER BY name`, func(rows *sql.Rows) (string, error) {
		var p string
		return p, rows.Scan(&p)
	}); err != nil {
		return done, err
	}
	if done.Agents, err = collect(`SELECT project, name FROM agents WHERE github_account = ? ORDER BY project, name`, func(rows *sql.Rows) (string, error) {
		var project, agent string
		err := rows.Scan(&project, &agent)
		return project + "/" + agent, err
	}); err != nil {
		return done, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET github_account = ? WHERE github_account = ?`, name, old); err != nil {
		return done, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agents SET github_account = ? WHERE github_account = ?`, name, old); err != nil {
		return done, err
	}
	if move != nil {
		if err := move(); err != nil {
			return GitHubAccountRename{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return GitHubAccountRename{}, err
	}
	return done, nil
}

// SetAgentBaseCommit records the commit an agent's worktree stands on. Only a
// lead moves: an ordinary agent's base commit is where its branch started.
func (s *Store) SetAgentBaseCommit(ctx context.Context, project, name, commit string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET base_commit = ? WHERE project = ? AND name = ?`, commit, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// SetAgentBase records the branch an agent's worktree follows and the commit
// it stands on, for a lead whose branch is gone.
func (s *Store) SetAgentBase(ctx context.Context, project, name, ref, commit string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET base_ref = ?, base_commit = ? WHERE project = ? AND name = ?`, ref, commit, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// SetAgentInterface records how you work with an agent's AI tool.
func (s *Store) SetAgentInterface(ctx context.Context, project, name, iface string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET interface = ? WHERE project = ? AND name = ?`, iface, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

func (s *Store) Agent(ctx context.Context, project, name string) (Agent, error) {
	agents, err := s.queryAgents(ctx, `WHERE project = ? AND name = ?`, project, name)
	if err != nil {
		return Agent{}, err
	}
	if len(agents) == 0 {
		return Agent{}, fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return agents[0], nil
}

func (s *Store) AgentByInstance(ctx context.Context, instance string) (Agent, error) {
	agents, err := s.queryAgents(ctx, `WHERE instance = ?`, instance)
	if err != nil {
		return Agent{}, err
	}
	if len(agents) == 0 {
		return Agent{}, fmt.Errorf("agent with instance %s: %w", instance, ErrNotFound)
	}
	return agents[0], nil
}

// Agents lists the agents of a project, or of every project when project is "".
func (s *Store) Agents(ctx context.Context, project string) ([]Agent, error) {
	if project == "" {
		return s.queryAgents(ctx, `ORDER BY project, name`)
	}
	return s.queryAgents(ctx, `WHERE project = ? ORDER BY name`, project)
}

func (s *Store) RemoveAgent(ctx context.Context, project, name string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE project = ? AND name = ?`, project, name); err != nil {
		return err
	}
	// The secrets given to this agent alone go with it, like its conversation.
	// Its project's secrets are untouched: they belong to the project.
	if err := s.RemoveAgentSecrets(ctx, project, name); err != nil {
		return err
	}
	// A queued agent leaves the queue with its row.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM agent_queue WHERE project = ? AND name = ?`, project, name); err != nil {
		return err
	}
	if err := s.RemoveAgentConnectors(ctx, project, name); err != nil {
		return err
	}
	if err := s.DeleteAgentTask(ctx, project, name); err != nil {
		return err
	}
	if err := s.removeAgentEvents(ctx, project, name); err != nil {
		return err
	}
	if err := s.removeAgentReview(ctx, project, name); err != nil {
		return err
	}
	if err := s.removeReviewNotes(ctx, project, name); err != nil {
		return err
	}
	if err := s.removeClaims(ctx, project, name); err != nil {
		return err
	}
	if err := s.removeReviewCase(ctx, project, name); err != nil {
		return err
	}
	if err := s.removeReviewHeadline(ctx, project, name); err != nil {
		return err
	}
	if err := s.removeReviewRounds(ctx, project, name); err != nil {
		return err
	}
	if err := s.removeCheckpoints(ctx, project, name); err != nil {
		return err
	}
	// Nobody will ever answer these now, and its name may go to somebody else.
	if err := s.CancelQuestions(ctx, project, name); err != nil {
		return err
	}
	return removeChat(ctx, s.db, project, name)
}

func (s *Store) queryAgents(ctx context.Context, clause string, args ...any) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+agentColumns+`, paused_at, stopped_at, hold, hold_at FROM agents `+clause, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var agents []Agent
	for rows.Next() {
		var a Agent
		var created, pausedAt, stoppedAt, holdAt int64
		var connectors sql.NullString
		var opencode, hookVars, untrusted string
		if err := rows.Scan(&a.Project, &a.Name, &a.Instance, &a.AI, &a.Autonomous, &a.Branch,
			&a.BaseRef, &a.BaseCommit, &a.Worktree, &a.Status, &created, &a.Source, &a.Title, &a.ClaudeAccount, &a.Interface, &a.Role, &a.GitHubAccount, &a.FinishNotice, &a.ID, &connectors,
			&a.CodexAccount, &opencode, &a.CursorAccount, &a.CreatedBySession, &a.GeminiAccount, &a.CopilotAccount, &a.Placement, &a.PoolPlacement, &hookVars, &untrusted, &a.NoFiles, &pausedAt, &stoppedAt, &a.Hold, &holdAt); err != nil {
			return nil, err
		}
		a.OpenCodeAccounts = ParseAccountMap(opencode)
		if a.Untrusted, err = parseUntrusted(untrusted); err != nil {
			return nil, fmt.Errorf("agent %s: %w", a.Ref(), err)
		}
		if hookVars != "" {
			if err := json.Unmarshal([]byte(hookVars), &a.HookVars); err != nil {
				return nil, fmt.Errorf("agent %s's hook variables: %w", a.Ref(), err)
			}
		}
		if connectors.Valid {
			a.Connectors = []string{}
			if err := json.Unmarshal([]byte(connectors.String), &a.Connectors); err != nil {
				return nil, fmt.Errorf("agent %s's connectors: %w", a.Ref(), err)
			}
		}
		a.CreatedAt = time.Unix(created, 0)
		if pausedAt != 0 {
			a.PausedAt = time.Unix(pausedAt, 0)
		}
		if stoppedAt != 0 {
			a.StoppedAt = time.Unix(stoppedAt, 0)
		}
		if holdAt != 0 {
			a.HoldAt = time.Unix(holdAt, 0)
		}
		agents = append(agents, a)
	}
	return agents, rows.Err()
}

// Why an agent is On hold (Agent.Hold).
const (
	// HoldMemory: it waits, machine stopped, for the VM to have the memory
	// to boot it, and boots by itself in turn.
	HoldMemory = "memory"
	// HoldIdle: its machine was stopped after it sat idle; whatever touches
	// it (a message, opening it, its lead) starts it again.
	HoldIdle = "idle"
	// HoldRestart: AgentBox stopped unexpectedly (or restarted too many
	// times in a row while it worked), so its machine wasn't started again
	// by itself: it waits for the user's Resume all, a message, or a start.
	HoldRestart = "restart"
)

// SetHold puts an agent On hold for why, or takes it off (""). Putting it
// on hold again for the same reason keeps when it first was.
func (s *Store) SetHold(ctx context.Context, project, name, why string) error {
	if why == "" {
		_, err := s.db.ExecContext(ctx, `UPDATE agents SET hold = '', hold_at = 0 WHERE project = ? AND name = ?`, project, name)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET hold = ?, hold_at = CASE WHEN hold = ? AND hold_at != 0 THEN hold_at ELSE ? END WHERE project = ? AND name = ?`,
		why, why, time.Now().Unix(), project, name)
	return err
}

// SetStoppedAt records when an agent's machine was stopped.
func (s *Store) SetStoppedAt(ctx context.Context, project, name string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET stopped_at = ? WHERE project = ? AND name = ?`, at.Unix(), project, name)
	return err
}

// SetPausedAt records when an agent was paused, or clears it (a zero at) when
// it is resumed or started: "auto-stop idle agents" reads this to count a
// paused agent as idle from the moment it was paused, not from whatever it
// was last doing before that.
func (s *Store) SetPausedAt(ctx context.Context, project, name string, at time.Time) error {
	var unix int64
	if !at.IsZero() {
		unix = at.Unix()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET paused_at = ? WHERE project = ? AND name = ?`, unix, project, name)
	return err
}
