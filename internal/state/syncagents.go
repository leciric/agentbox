package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SyncAgent is this computer's own say on one agent of a synced project, by
// the agent's id (sync_agents): see the migration that made the table.
type SyncAgent struct {
	SyncID, AgentID string
	// Generation is when this computer took the agent on from another; zero
	// for an agent it made, whose generation is when it was made.
	Generation time.Time
	// ContinuedFrom is the computer (Connect machine id) it took the agent
	// from, and Took the commit it started from there.
	ContinuedFrom, Took string
	// HandedTo is, on the computer an agent left, the one it goes on on, and
	// LeftRef where the work it had here went ("" for none).
	HandedTo, LeftRef string
	// LeftNoted is, on the computer carrying it on, the LeftRef its chat was
	// told of.
	LeftNoted string
}

// SyncAgentOf is this computer's say on agent id of sync, or ErrNotFound.
func (s *Store) SyncAgentOf(ctx context.Context, syncID, agentID string) (SyncAgent, error) {
	a := SyncAgent{SyncID: syncID, AgentID: agentID}
	var gen int64
	err := s.db.QueryRowContext(ctx, `SELECT generation, continued_from, took, handed_to, left_ref, left_noted
		FROM sync_agents WHERE sync_id = ? AND agent_id = ?`, syncID, agentID).
		Scan(&gen, &a.ContinuedFrom, &a.Took, &a.HandedTo, &a.LeftRef, &a.LeftNoted)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	a.Generation = unixMilliOrZero(gen)
	return a, err
}

// SaveSyncAgent writes this computer's say on an agent.
func (s *Store) SaveSyncAgent(ctx context.Context, a SyncAgent) error {
	gen := int64(0)
	if !a.Generation.IsZero() {
		gen = a.Generation.UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sync_agents (sync_id, agent_id, generation, continued_from, took, handed_to, left_ref, left_noted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (sync_id, agent_id) DO UPDATE SET generation = excluded.generation, continued_from = excluded.continued_from,
			took = excluded.took, handed_to = excluded.handed_to, left_ref = excluded.left_ref, left_noted = excluded.left_noted`,
		a.SyncID, a.AgentID, gen, a.ContinuedFrom, a.Took, a.HandedTo, a.LeftRef, a.LeftNoted)
	return err
}

// SyncAgents lists this computer's say on the agents of sync.
func (s *Store) SyncAgents(ctx context.Context, syncID string) ([]SyncAgent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT agent_id, generation, continued_from, took, handed_to, left_ref, left_noted
		FROM sync_agents WHERE sync_id = ? ORDER BY agent_id`, syncID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SyncAgent
	for rows.Next() {
		a := SyncAgent{SyncID: syncID}
		var gen int64
		if err := rows.Scan(&a.AgentID, &gen, &a.ContinuedFrom, &a.Took, &a.HandedTo, &a.LeftRef, &a.LeftNoted); err != nil {
			return nil, err
		}
		a.Generation = unixMilliOrZero(gen)
		out = append(out, a)
	}
	return out, rows.Err()
}
