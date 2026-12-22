package state

import (
	"context"
	"time"
)

// CloseRemoteSession keeps that session, one of another computer's, was
// closed here at the time at. Closing it again keeps the first time.
func (s *Store) CloseRemoteSession(ctx context.Context, project, session string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO remote_sessions_closed (project, session, closed_at) VALUES (?, ?, ?)
		ON CONFLICT (project, session) DO NOTHING`, project, session, at.UnixMilli())
	return err
}

// ReopenRemoteSession undoes CloseRemoteSession.
func (s *Store) ReopenRemoteSession(ctx context.Context, project, session string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM remote_sessions_closed WHERE project = ? AND session = ?`, project, session)
	return err
}

// ClosedRemoteSessions is when each of project's sessions of other computers
// that is closed here was, by the id it has here.
func (s *Store) ClosedRemoteSessions(ctx context.Context, project string) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT session, closed_at FROM remote_sessions_closed WHERE project = ?`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]time.Time{}
	for rows.Next() {
		var session string
		var at int64
		if err := rows.Scan(&session, &at); err != nil {
			return nil, err
		}
		out[session] = time.UnixMilli(at)
	}
	return out, rows.Err()
}
