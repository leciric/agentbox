package state

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"agentbox/internal/trace"
)

// ChatRead is how far the user has read an agent's conversation
// (SettingChatReadMarker): one place for every window and phone.
type ChatRead struct {
	Project, Agent string
	// Item is the last item read and Position where it is in the
	// conversation; "" and -1 when nothing of it is.
	Item     string
	Position int64
	// Epoch goes up each time the position may have gone back: marked unread,
	// a rollback, a cleared chat, the setting turned off and on. A write that
	// names an earlier one was made before that, and moves nothing.
	Epoch int64
	// Marked is the item "Mark as unread from here" named, until it is read.
	Marked string
}

// settingChatReadEpoch is the epoch of a chat with no row in chat_reads. Each
// turn of SettingChatReadMarker, on or off, puts it past every epoch there
// was, so nothing still on its way from before matches one after it.
const settingChatReadEpoch = "chat_read_epoch"

const (
	chatReadBaseSQL = `coalesce((SELECT CAST(value AS INTEGER) FROM settings WHERE key = '` + settingChatReadEpoch + `'), 0)`
	// chatReadOnSQL is in each statement that writes a row, so none is written
	// once the setting is off, whatever its handler read before.
	chatReadOnSQL = `EXISTS (SELECT 1 FROM settings WHERE key = '` + SettingChatReadMarker + `' AND value = '1')`
)

// ChatRead returns how far a conversation is read; false when it has no
// position yet, which has an epoch all the same.
func (s *Store) ChatRead(ctx context.Context, project, agent string) (ChatRead, bool, error) {
	r := ChatRead{Project: project, Agent: agent, Position: -1}
	var known bool
	err := s.db.QueryRowContext(ctx, `SELECT known, item, position, epoch, marked FROM chat_reads WHERE project = ? AND agent = ?`, project, agent).
		Scan(&known, &r.Item, &r.Position, &r.Epoch, &r.Marked)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRowContext(ctx, `SELECT `+chatReadBaseSQL).Scan(&r.Epoch)
	}
	return r, known && err == nil, err
}

// AdvanceChatRead moves how far a conversation is read forward to item, at
// position, and reports whether it did: never back, not for a write from an
// earlier epoch, which left its device before the position went back, and not
// with the setting off. Reading on past what was marked unread takes the mark
// away.
func (s *Store) AdvanceChatRead(ctx context.Context, r ChatRead) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO chat_reads (project, agent, known, item, position, epoch, marked, updated_at)
		SELECT ?1, ?2, 1, ?3, ?4, ?5, '', ?6 WHERE `+chatReadOnSQL+`
			AND (?5 = `+chatReadBaseSQL+` OR EXISTS (SELECT 1 FROM chat_reads WHERE project = ?1 AND agent = ?2))
		ON CONFLICT (project, agent) DO UPDATE SET known = 1, item = excluded.item, position = excluded.position, marked = '', updated_at = excluded.updated_at
		WHERE excluded.epoch = chat_reads.epoch AND (NOT chat_reads.known OR excluded.position > chat_reads.position)`,
		r.Project, r.Agent, r.Item, r.Position, r.Epoch, time.Now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// MarkChatUnread puts how far a conversation is read at r.Item, right before
// r.Marked, wherever it was: the one way it goes back. It reports whether it
// did: not with the setting off.
func (s *Store) MarkChatUnread(ctx context.Context, r ChatRead) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO chat_reads (project, agent, known, item, position, epoch, marked, updated_at)
		SELECT ?1, ?2, 1, ?3, ?4, `+chatReadBaseSQL+` + 1, ?5, ?6 WHERE `+chatReadOnSQL+`
		ON CONFLICT (project, agent) DO UPDATE SET known = 1, item = excluded.item, position = excluded.position, epoch = chat_reads.epoch + 1,
			marked = excluded.marked, updated_at = excluded.updated_at`,
		r.Project, r.Agent, r.Item, r.Position, r.Marked, time.Now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ChatsMarkedUnread returns the chats marked unread and not read since.
func (s *Store) ChatsMarkedUnread(ctx context.Context) ([]ChatRead, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project, agent, item, position, epoch, marked FROM chat_reads WHERE marked != '' ORDER BY project, agent`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ChatRead
	for rows.Next() {
		var r ChatRead
		if err := rows.Scan(&r.Project, &r.Agent, &r.Item, &r.Position, &r.Epoch, &r.Marked); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetChatReadMarker turns SettingChatReadMarker on or off, and reports whether
// that changed it. Changing it drops every position with it, or neither: a
// chat starts as read to its end. The epochs go on from where they were.
func (s *Store) SetChatReadMarker(ctx context.Context, on bool) (bool, error) {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	value := "0"
	if on {
		value = "1"
	}
	// Never set is off: turning that off changes nothing.
	res, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) SELECT ?1, ?2 WHERE ?2 = '1' OR EXISTS (SELECT 1 FROM settings WHERE key = ?1)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value WHERE value != excluded.value`, SettingChatReadMarker, value)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	for _, q := range []string{
		`INSERT INTO settings (key, value) SELECT '` + settingChatReadEpoch + `', CAST(max(` + chatReadBaseSQL + `, coalesce((SELECT max(epoch) FROM chat_reads), 0)) + 1 AS TEXT) WHERE true
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		`DELETE FROM chat_reads`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// What a cleared conversation and a rollback do to how far it is read, with
// the setting on. A cleared one that has a position keeps one, before anything
// it will hold, so what comes next is unread. Neither makes one for a chat
// that has none, but both always count in its epoch: what was read before then
// may be gone.
const (
	// The arguments are project, agent and now.
	clearChatReadSQL = `INSERT INTO chat_reads (project, agent, known, item, position, epoch, marked, updated_at)
		SELECT ?1, ?2, 0, '', -1, ` + chatReadBaseSQL + ` + 1, '', ?3 WHERE ` + chatReadOnSQL + `
		ON CONFLICT (project, agent) DO UPDATE SET item = '', position = -1, epoch = epoch + 1, marked = '', updated_at = excluded.updated_at`
	// The arguments are project, agent, now and keep, once the items are gone.
	truncateChatReadSQL = `INSERT INTO chat_reads (project, agent, known, item, position, epoch, marked, updated_at)
		SELECT ?1, ?2, 0, '', -1, ` + chatReadBaseSQL + ` + 1, '', ?3 WHERE ` + chatReadOnSQL + `
		ON CONFLICT (project, agent) DO UPDATE SET epoch = epoch + 1, updated_at = excluded.updated_at, position = min(position, ?4 - 1),
			marked = CASE WHEN EXISTS (SELECT 1 FROM chat_items c WHERE c.project = ?1 AND c.agent = ?2 AND c.id = marked) THEN marked ELSE '' END,
			item = CASE WHEN position < ?4 THEN item
				ELSE coalesce((SELECT id FROM chat_items c WHERE c.project = ?1 AND c.agent = ?2 AND c.position = ?4 - 1), '') END`
)
