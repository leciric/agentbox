package state

import (
	"context"
	"time"

	"agentbox/internal/api"
)

// SetClaim keeps a claim an agent declared. One of the same ID is rewritten
// in place: it keeps its place among the agent's claims.
func (s *Store) SetClaim(ctx context.Context, project, agent string, c api.AgentClaim) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO agent_claims (project, agent, id, text, kind, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, agent, id) DO UPDATE SET text = excluded.text, kind = excluded.kind`,
		project, agent, c.ID, c.Text, c.Kind, c.CreatedAt.UnixMilli())
	return err
}

// Claims are the claims an agent declared, in the order it first declared
// them.
func (s *Store) Claims(ctx context.Context, project, agent string) ([]api.AgentClaim, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, text, kind, created_at FROM agent_claims WHERE project = ? AND agent = ? ORDER BY created_at, rowid`,
		project, agent)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []api.AgentClaim{}
	for rows.Next() {
		var c api.AgentClaim
		var at int64
		if err := rows.Scan(&c.ID, &c.Text, &c.Kind, &at); err != nil {
			return nil, err
		}
		c.CreatedAt = time.UnixMilli(at).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// RemoveClaim takes back one of an agent's claims, or ErrNotFound.
func (s *Store) RemoveClaim(ctx context.Context, project, agent, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_claims WHERE project = ? AND agent = ? AND id = ?`, project, agent, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

// removeClaims drops an agent's claims: its name may go to another agent.
func (s *Store) removeClaims(ctx context.Context, project, agent string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM agent_claims WHERE project = ? AND agent = ?`, project, agent)
	return err
}
