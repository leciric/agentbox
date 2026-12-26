package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ChatRead is how far the user has read an agent's conversation
// (SettingChatReadMarker): one place for every window and phone.
type ChatRead struct {
	Project, Agent string
	// Item is the last item read and Position where it is in the
	// conversation; "" and -1 when nothing of it is.
	Item     string
	Position int64
	// Epoch counts the times the position went back: marked unread, a
	// rollback, a cleared chat. A write that names an earlier one was made
	// before that, and moves nothing.
	Epoch int64
	// Marked is the item "Mark as unread from here" named, until it is read.
	Marked string
}

// ChatRead returns how far a conversation is read; false when it has no
// position yet.
func (s *Store) ChatRead(ctx context.Context, project, agent string) (ChatRead, bool, error) {
	r := ChatRead{Project: project, Agent: agent, Position: -1}
	err := s.db.QueryRowContext(ctx, `SELECT item, position, epoch, marked FROM chat_reads WHERE project = ? AND agent = ?`, project, agent).
		Scan(&r.Item, &r.Position, &r.Epoch, &r.Marked)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

// AdvanceChatRead moves how far a conversation is read forward to item, at
// position, and reports whether it did: never back, and not for a write from
// an earlier epoch, which left its device before the position went back.
// Reading on past what was marked unread takes the mark away.
func (s *Store) AdvanceChatRead(ctx context.Context, r ChatRead) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO chat_reads (project, agent, item, position, epoch, marked, updated_at) VALUES (?, ?, ?, ?, ?, '', ?)
		ON CONFLICT (project, agent) DO UPDATE SET item = excluded.item, position = excluded.position, marked = '', updated_at = excluded.updated_at
		WHERE excluded.position > chat_reads.position AND excluded.epoch = chat_reads.epoch`,
		r.Project, r.Agent, r.Item, r.Position, r.Epoch, time.Now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// MarkChatUnread puts how far a conversation is read at r.Item, right before
// r.Marked, wherever it was: the one way it goes back.
func (s *Store) MarkChatUnread(ctx context.Context, r ChatRead) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO chat_reads (project, agent, item, position, epoch, marked, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)
		ON CONFLICT (project, agent) DO UPDATE SET item = excluded.item, position = excluded.position, epoch = chat_reads.epoch + 1,
			marked = excluded.marked, updated_at = excluded.updated_at`,
		r.Project, r.Agent, r.Item, r.Position, r.Marked, time.Now().UnixMilli())
	return err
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

// ForgetChatReads drops every position: the setting was turned on or off, and
// a chat starts as read to its end.
func (s *Store) ForgetChatReads(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_reads`)
	return err
}

// What a cleared conversation and a rollback do to how far it is read. A
// cleared one keeps a position, before anything it will hold, so what comes
// next is unread. Neither makes one for a chat that has none.
const (
	clearChatReadSQL = `UPDATE chat_reads SET item = '', position = -1, epoch = epoch + 1, marked = '' WHERE project = ? AND agent = ?`
	// The arguments are keep, project, agent and keep.
	truncateChatReadSQL = `UPDATE chat_reads SET epoch = epoch + 1, marked = '', position = min(position, ?1 - 1),
		item = CASE WHEN position < ?1 THEN item
			ELSE coalesce((SELECT id FROM chat_items c WHERE c.project = ?2 AND c.agent = ?3 AND c.position = ?1 - 1), '') END
		WHERE project = ?2 AND agent = ?3 AND (position >= ?1 OR (marked != '' AND position + 1 >= ?1))`
)
