package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// PoolChat is a pool agent's chat as it runs detached in its runner
// (runnerapi.ExecRequest.Detach): the command's id there, and how far into
// its output the daemon has read, which a daemon starting again reattaches
// from. Kept while the chat runs; dropped when it ends, or another starts.
type PoolChat struct {
	Project, Agent string
	// Placement is the pool placement the runner serves: one that ended
	// takes the chat with it.
	Placement string
	ExecID    string
	// OutputAt is the offset in the command's stdout the daemon had read to,
	// at a line's end.
	OutputAt  int64
	UpdatedAt time.Time
}

// SavePoolChat records c, replacing the agent's earlier one.
func (s *Store) SavePoolChat(ctx context.Context, c PoolChat) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO pool_chats (project, agent, placement, exec_id, output_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, agent) DO UPDATE SET placement = excluded.placement, exec_id = excluded.exec_id,
			output_at = excluded.output_at, updated_at = excluded.updated_at`,
		c.Project, c.Agent, c.Placement, c.ExecID, c.OutputAt, c.UpdatedAt.UnixMilli())
	return err
}

// SetPoolChatOutput moves the agent's chat's offset on, if it is still
// execID.
func (s *Store) SetPoolChatOutput(ctx context.Context, project, agent, execID string, at int64, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE pool_chats SET output_at = ?, updated_at = ? WHERE project = ? AND agent = ? AND exec_id = ?`,
		at, now.UnixMilli(), project, agent, execID)
	return err
}

// PoolChat is the agent's detached chat; ErrNotFound when it has none.
func (s *Store) PoolChat(ctx context.Context, project, agent string) (PoolChat, error) {
	c := PoolChat{Project: project, Agent: agent}
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT placement, exec_id, output_at, updated_at FROM pool_chats WHERE project = ? AND agent = ?`, project, agent).
		Scan(&c.Placement, &c.ExecID, &c.OutputAt, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	c.UpdatedAt = time.UnixMilli(at)
	return c, err
}

// EndPoolChat forgets the agent's detached chat, if it is still execID ("":
// whichever).
func (s *Store) EndPoolChat(ctx context.Context, project, agent, execID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pool_chats WHERE project = ? AND agent = ? AND (? = '' OR exec_id = ?)`, project, agent, execID, execID)
	return err
}
