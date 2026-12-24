package state

import (
	"context"
	"fmt"

	"agentbox/internal/redact"
)

// Masking the secrets agents were given in what is already stored.
//
// The chat masks every value it knows as it publishes and stores
// (internal/chat/mask.go), and SaveChatItems, SaveChat and AddAgentEvent mask
// what they write. That leaves what was written before, and what was written
// before a secret was given: a value an agent pasted on Monday that the user
// stored as a secret on Tuesday. MaskStoredSecrets rewrites those rows once,
// and the daemon runs it again whenever the secrets change (SecretsVersion).
//
// It is a pass, not a migration: the values live in Go (redact.Learn), sealed
// in the database, and a migration's SQL can't open them. Like memory's scrub,
// a row with nothing to mask is left byte for byte, and one that changed
// between the read and the write is left for the next run rather than
// overwritten, so running it again — or while chats write — is safe.

// maskedColumn is a column of chat-derived text, JSON or plain.
type maskedColumn struct {
	table, column string
	json          bool
	where         string // which rows, "" for all
}

var maskedColumns = []maskedColumn{
	// maskPacks does the packed ones.
	{table: "chat_items", column: "data", json: true, where: "(pack IS NULL OR NOT EXISTS (SELECT 1 FROM chat_packs WHERE id = pack))"},
	{table: "chats", column: "handoff"},
	{table: "agent_events", column: "data", json: true},
	{table: "archived_agents", column: "title"},
	{table: "archived_agents", column: "task"},
	{table: "project_messages", column: "text"},
	{table: "project_threads", column: "topic"},
	{table: "project_threads", column: "summary"},
	{table: "questions", column: "text"},
	{table: "questions", column: "context"},
	{table: "questions", column: "answer"},
	{table: "notifications", column: "data", json: true},
	{table: "agent_goals", column: "objective"},
	{table: "agent_tasks", column: "text"},
	{table: "todos", column: "text"},
}

// maskBatch is how many rows are read at once: a transcript's items run to
// tens of thousands, and the write between batches lets chats write too.
const maskBatch = 500

// MaskedRows is how many rows of each table MaskStoredSecrets rewrote.
type MaskedRows map[string]int

// MaskStoredSecrets masks the secrets redact knows in every stored transcript
// and what was made from one, and returns how many rows it rewrote. With
// nothing learnt it does nothing.
func (s *Store) MaskStoredSecrets(ctx context.Context) (MaskedRows, error) {
	out := MaskedRows{}
	if redact.KnownCount() == 0 {
		return out, nil
	}
	for _, c := range maskedColumns {
		n, err := s.maskColumn(ctx, c)
		if err != nil {
			return out, fmt.Errorf("%s.%s: %w", c.table, c.column, err)
		}
		if n > 0 {
			out[c.table] += n
		}
	}
	n, err := s.maskPacks(ctx)
	if err != nil {
		return out, fmt.Errorf("chat_packs: %w", err)
	}
	if n > 0 {
		out["chat_items"] += n
	}
	return out, nil
}

func (s *Store) maskColumn(ctx context.Context, c maskedColumn) (int, error) {
	type change struct {
		rowid    int64
		old, new string
	}
	where := `rowid > ?`
	if c.where != "" {
		where += ` AND ` + c.where
	}
	changed := 0
	for after := int64(-1 << 62); ; {
		rows, err := s.db.QueryContext(ctx,
			`SELECT rowid, `+c.column+` FROM `+c.table+` WHERE `+where+` ORDER BY rowid LIMIT ?`, after, maskBatch)
		if err != nil {
			return changed, err
		}
		var batch []change
		read := 0
		for rows.Next() {
			var id int64
			var v string
			if err := rows.Scan(&id, &v); err != nil {
				_ = rows.Close()
				return changed, err
			}
			read++
			after = id
			var masked string
			if c.json {
				b, _ := redact.MaskJSON([]byte(v))
				masked = string(b)
			} else {
				masked = redact.Mask(v)
			}
			if masked != v {
				batch = append(batch, change{id, v, masked})
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return changed, err
		}
		for _, ch := range batch {
			res, err := s.db.ExecContext(ctx,
				`UPDATE `+c.table+` SET `+c.column+` = ? WHERE rowid = ? AND `+c.column+` = ?`, ch.new, ch.rowid, ch.old)
			if err != nil {
				return changed, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				changed++
			}
		}
		if read < maskBatch {
			return changed, nil
		}
	}
}
