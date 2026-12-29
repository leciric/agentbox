package state

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agentbox/internal/redact"
	"agentbox/internal/trace"
)

// ChatItem is one stored entry of an agent's conversation. Package chat decides
// what Data holds.
type ChatItem struct {
	ID       string
	Position int64
	Data     []byte // JSON
}

// Chat is what AgentBox keeps about an agent's conversation besides its items.
type Chat struct {
	SessionID string            // the AI tool's session, resumed after the adapter restarts
	Options   map[string]string // settings you chose, like the model, applied to every new session
	// Handoff is what the next fresh session is told of the conversation it
	// continues, after a rollback or a fork; "" once a turn has carried it.
	Handoff string
	// A lead's AI tool and account, chosen in its composer. Tool is the one
	// its session runs, "" for Claude Code; NextTool, when set, is the one
	// chosen for its next message, which rolls the session over to it.
	// Account is the Claude Code account chosen for it, "" for the project's.
	// An agent's chat keeps none of them: its tool and account are its own.
	Tool, NextTool, Account string
	// ToolAccounts are the accounts chosen for the other tools, tool →
	// account (codex, cursor), "" or missing for the project's.
	ToolAccounts AccountMap
	// SessionCost is the session's running cost as its adapter last reported
	// it. Claude Code restores that total when it resumes the session, so the
	// token ledger counts a woken session's cost from here rather than from
	// zero; 0 whenever SessionID changes.
	SessionCost float64
	// IdleSince is when the session last went idle, its prompt cache last
	// written, and IdleContext its context then, in tokens; zero while a
	// turn runs. They outlive the daemon, so the next one can tell whether
	// the cache is still warm (the chat package's idlecompact.go).
	IdleSince   time.Time
	IdleContext int64
}

// The reads of one chat in order, which chat_items_by_position answers
// without sorting (TestChatReadsDoNotSort).
const (
	chatRowsSQL       = `SELECT agent, id, position, data, coalesce(pack, 0) FROM chat_items WHERE `
	chatItemsWhere    = `project = ? AND agent = ? ORDER BY position`
	lastChatItemWhere = `project = ? AND agent = ? ORDER BY position DESC LIMIT 1`
)

// ChatItems returns an agent's conversation, in order.
func (s *Store) ChatItems(ctx context.Context, project, agent string) ([]ChatItem, error) {
	items, err := s.chatRows(ctx, chatItemsWhere, project, agent)
	if err != nil {
		return nil, err
	}
	var out []ChatItem
	for _, it := range items {
		out = append(out, it.ChatItem)
	}
	return out, nil
}

// chatRows reads the items a WHERE (and what follows it) picks, whole:
// packed ones are unpacked (chatpack.go).
func (s *Store) chatRows(ctx context.Context, where string, args ...any) ([]ProjectChatItem, error) {
	var items []ProjectChatItem
	err := Unpacked(ctx, s.db, func() ([]*PackedItem, error) {
		items = nil
		rows, err := s.db.QueryContext(ctx, chatRowsSQL+where, args...)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var packs []int64
		for rows.Next() {
			var it ProjectChatItem
			var data string
			var pack int64
			if err := rows.Scan(&it.Agent, &it.ID, &it.Position, &data, &pack); err != nil {
				return nil, err
			}
			it.Data = []byte(data)
			items, packs = append(items, it), append(packs, pack)
		}
		var packed []*PackedItem
		for i, pack := range packs {
			if pack != 0 {
				packed = append(packed, &PackedItem{Pack: pack, ID: items[i].ID, Data: &items[i].Data})
			}
		}
		return packed, rows.Err()
	})
	if errors.Is(err, ErrPack) {
		// The rest of the chat is worth more than none of it.
		s.gate.log("reading a chat: %v", err)
		err = nil
	}
	return items, err
}

// LastChatItem returns an agent's most recent conversation item, which is how
// long ago it last did anything. ok is false for an agent that has never
// been written to.
func (s *Store) LastChatItem(ctx context.Context, project, agent string) (ChatItem, bool, error) {
	items, err := s.chatRows(ctx, lastChatItemWhere, project, agent)
	if err != nil || len(items) == 0 {
		return ChatItem{}, false, err
	}
	return items[0].ChatItem, true, nil
}

// LastChatLine returns an agent's most recent message that someone wrote:
// the user's or the AI tool's answer, not a hidden one (the prose AgentBox
// writes a lead), a quiet lead's work, a subagent's, a tool call or a
// thought. ok is false when there is none. Only the last two are ever packed,
// so it unpacks nothing.
func (s *Store) LastChatLine(ctx context.Context, project, agent string) (ChatItem, bool, error) {
	return s.lastChatText(ctx, project, agent, lineKinds)
}

// LastChatAnswer is LastChatLine for what the AI tool said alone, so it too
// skips a quiet lead's work.
func (s *Store) LastChatAnswer(ctx context.Context, project, agent string) (ChatItem, bool, error) {
	return s.lastChatText(ctx, project, agent, answerKinds)
}

// The kinds LastChatLine and LastChatAnswer look for.
const (
	lineKinds   = `'user', 'assistant'`
	answerKinds = `'assistant'`
)

func lastChatTextSQL(kinds string) string {
	return `SELECT id, position, data FROM chat_items WHERE project = ? AND agent = ? AND json_valid(data)
		AND json_extract(data, '$.kind') IN (` + kinds + `) AND coalesce(json_extract(data, '$.hidden'), 0) = 0
		AND coalesce(json_extract(data, '$.work'), 0) = 0
		AND coalesce(json_extract(data, '$.woken'), 0) = 0 AND coalesce(json_extract(data, '$.parent'), '') = ''
		AND coalesce(json_extract(data, '$.text'), '') != ''
		ORDER BY position DESC LIMIT 1`
}

func (s *Store) lastChatText(ctx context.Context, project, agent, kinds string) (ChatItem, bool, error) {
	var it ChatItem
	var data string
	err := s.db.QueryRowContext(ctx, lastChatTextSQL(kinds), project, agent).Scan(&it.ID, &it.Position, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatItem{}, false, nil
	}
	if err != nil {
		return ChatItem{}, false, err
	}
	it.Data = []byte(data)
	return it, true, nil
}

// ProjectChatItem is an item of one of a project's chats, with whose.
type ProjectChatItem struct {
	Agent string
	ChatItem
}

// pageCalls picks the calls PageCalls returns, in the words of the index
// chat_items_pages, which SQLite uses only for a query that repeats them.
const pageCalls = `json_valid(data) AND json_extract(data, '$.kind') = 'tool' AND (
	json_extract(data, '$.tool.name') LIKE '%publish\_page' ESCAPE '\' OR json_extract(data, '$.tool.title') LIKE '%publish\_page' ESCAPE '\'
	OR json_extract(data, '$.tool.name') LIKE '%update\_page' ESCAPE '\' OR json_extract(data, '$.tool.title') LIKE '%update\_page' ESCAPE '\')`

const pageCallsWhere = `project = ? AND ` + pageCalls + ` ORDER BY agent, position`

// PageCalls returns the tool calls of all of a project's chats, its lead's
// and its agents', whose name or title ends with publish_page or update_page
// (hatch.Publish, hatch.Update), in each chat's order (chats one after
// another). Matching ignores case.
func (s *Store) PageCalls(ctx context.Context, project string) ([]ProjectChatItem, error) {
	return s.chatRows(ctx, pageCallsWhere, project)
}

// SaveChatItems adds or replaces items, all of them or none. The secrets
// AgentBox gave agents are masked in what it stores (redact.MaskJSON): the
// conversation masks them first, and this catches any writer that doesn't.
func (s *Store) SaveChatItems(ctx context.Context, project, agent string, items []ChatItem) error {
	if len(items) == 0 {
		return nil
	}
	// Before the transaction, which has every other writer waiting for it.
	masked := make([]string, len(items))
	for i, it := range items {
		data, _ := redact.MaskJSON(it.Data)
		masked[i] = string(data)
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO chat_items (project, agent, id, position, data) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (project, agent, id) DO UPDATE SET position = excluded.position, data = excluded.data, pack = NULL
		WHERE chat_items.position IS NOT excluded.position OR chat_items.data IS NOT excluded.data`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for i, it := range items {
		if _, err := stmt.ExecContext(ctx, project, agent, it.ID, it.Position, masked[i]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Chat returns what's kept about an agent's conversation; an agent that never
// chatted has no session and no options.
func (s *Store) Chat(ctx context.Context, project, agent string) (Chat, error) {
	c := Chat{Options: map[string]string{}}
	var options, toolAccounts string
	var idleSince int64
	err := s.db.QueryRowContext(ctx, `SELECT session_id, options, handoff, tool, next_tool, account, tool_accounts, session_cost, idle_since, idle_context FROM chats WHERE project = ? AND agent = ?`, project, agent).
		Scan(&c.SessionID, &options, &c.Handoff, &c.Tool, &c.NextTool, &c.Account, &toolAccounts, &c.SessionCost, &idleSince, &c.IdleContext)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if json.Unmarshal([]byte(options), &c.Options) != nil || c.Options == nil {
		c.Options = map[string]string{}
	}
	c.ToolAccounts = ParseAccountMap(toolAccounts)
	if idleSince > 0 {
		c.IdleSince = time.UnixMilli(idleSince)
	}
	return c, nil
}

func (s *Store) SaveChat(ctx context.Context, project, agent string, c Chat) error {
	if c.Options == nil {
		c.Options = map[string]string{}
	}
	options, err := json.Marshal(c.Options)
	if err != nil {
		return err
	}
	var idleSince int64
	if !c.IdleSince.IsZero() {
		idleSince = c.IdleSince.UnixMilli()
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO chats (project, agent, session_id, options, handoff, tool, next_tool, account, tool_accounts, session_cost, idle_since, idle_context) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, agent) DO UPDATE SET session_id = excluded.session_id, options = excluded.options, handoff = excluded.handoff,
			tool = excluded.tool, next_tool = excluded.next_tool, account = excluded.account, tool_accounts = excluded.tool_accounts, session_cost = excluded.session_cost,
			idle_since = excluded.idle_since, idle_context = excluded.idle_context`,
		project, agent, c.SessionID, string(options), redact.Mask(c.Handoff), c.Tool, c.NextTool, c.Account, c.ToolAccounts.String(), c.SessionCost, idleSince, c.IdleContext)
	return err
}

// ClearChat removes a conversation's items and forgets its session. The options stay.
func (s *Store) ClearChat(ctx context.Context, project, agent string) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_items WHERE project = ? AND agent = ?`, project, agent); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, clearChatReadSQL, project, agent, time.Now().UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE chats SET session_id = '', handoff = '', idle_since = 0, idle_context = 0 WHERE project = ? AND agent = ?`, project, agent); err != nil {
		return err
	}
	return tx.Commit()
}

// TruncateChatItems removes every item from position keep on: what a rollback
// takes out of a conversation.
func (s *Store) TruncateChatItems(ctx context.Context, project, agent string, keep int64) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_items WHERE project = ? AND agent = ? AND position >= ?`, project, agent, keep); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, truncateChatReadSQL, project, agent, time.Now().UnixMilli(), keep); err != nil {
		return err
	}
	return tx.Commit()
}

// removeChat deletes everything kept about an agent's conversation, with the agent.
func removeChat(ctx context.Context, db *sql.DB, project, agent string) error {
	if err := removeChatItems(ctx, db, project, agent); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM chats WHERE project = ? AND agent = ?`, project, agent)
	return err
}

// removeChatItems is removeChat keeping the chat's settings (Chat).
func removeChatItems(ctx context.Context, db *sql.DB, project, agent string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM chat_items WHERE project = ? AND agent = ?`, project, agent); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM chat_reads WHERE project = ? AND agent = ?`, project, agent); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM running_turns WHERE project = ? AND agent = ?`, project, agent)
	return err
}

// heldMark is in the JSON of an item of a scheduled run that isn't in the
// chat (api.ChatItem.Held), and of no other: a quote inside any string of an
// item's is escaped.
const heldMark = `"held":true`

// HeldChatItem reports whether it is such an item, which nobody but the
// chat's own computer has a use for.
func HeldChatItem(it ChatItem) bool { return bytes.Contains(it.Data, []byte(heldMark)) }

// chatFingerprintQuery reads no item's text: which are held is known to
// chat_items_shown (its WHERE, verbatim), and octet_length is in the row's
// header, where length has to count the characters.
const chatFingerprintQuery = `SELECT COUNT(*), MAX(position), SUM(octet_length(data)) FROM chat_items INDEXED BY chat_items_shown
	WHERE project = ? AND agent = ? AND json_valid(data) AND NOT coalesce(json_extract(data, '$.held'), 0)`

// ChatFingerprint is cheap to read and changes whenever an agent's
// conversation does: how many items, the last one's position, and their
// size together. A scheduled run that isn't in the chat (HeldChatItem) is no
// change to it.
func (s *Store) ChatFingerprint(ctx context.Context, project, agent string) (string, error) {
	var n, last, size sql.NullInt64
	err := s.db.QueryRowContext(ctx, chatFingerprintQuery, project, agent).Scan(&n, &last, &size)
	return fmt.Sprintf("%d:%d:%d", n.Int64, last.Int64, size.Int64), err
}
