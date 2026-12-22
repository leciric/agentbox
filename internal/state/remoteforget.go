package state

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"agentbox/internal/trace"
)

// RemovedRemoteAgent is an agent on another computer the user removed from
// this one: forgotten here, untouched there. It is never sent anywhere.
type RemovedRemoteAgent struct {
	Project, MachineID, Agent string
	// AgentID is its id when it came by computer sync, and LastItem and
	// Activity the last thing its chat did and what it was doing, as its
	// computer had last said. Anything newer brings it back.
	AgentID, LastItem, Activity string
	RemovedAt                   time.Time
}

// ForgetRemoteAgent removes one of a project's agents on another computer
// from this one until its computer has news of it (ReviveRemoteAgent), its
// review with it.
func (s *Store) ForgetRemoteAgent(ctx context.Context, r RemovedRemoteAgent, finish string) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM remote_agents WHERE project = ? AND machine_id = ? AND agent = ?`, r.Project, r.MachineID, r.Agent); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO remote_removed (project, machine_id, agent, agent_id, last_item, activity, removed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, r.Project, r.MachineID, r.Agent, r.AgentID, r.LastItem, r.Activity, r.RemovedAt.UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, dropRemoteReview, r.Project, r.MachineID, r.Agent, r.RemovedAt.UnixMilli(), finish); err != nil {
		return err
	}
	return tx.Commit()
}

// ReviveRemoteAgent takes a removal back: the agent has news, or is gone from
// its own computer too.
func (s *Store) ReviveRemoteAgent(ctx context.Context, project, machineID, agent string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM remote_removed WHERE project = ? AND machine_id = ? AND agent = ?`, project, machineID, agent)
	return err
}

// RemovedRemoteAgents are the agents on other computers removed from project.
func (s *Store) RemovedRemoteAgents(ctx context.Context, project string) ([]RemovedRemoteAgent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT machine_id, agent, agent_id, last_item, activity, removed_at FROM remote_removed WHERE project = ?`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []RemovedRemoteAgent
	for rows.Next() {
		r := RemovedRemoteAgent{Project: project}
		var at int64
		if err := rows.Scan(&r.MachineID, &r.Agent, &r.AgentID, &r.LastItem, &r.Activity, &at); err != nil {
			return nil, err
		}
		r.RemovedAt = time.UnixMilli(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// RemovedRemoteAgent is one of them, or ErrNotFound.
func (s *Store) RemovedRemoteAgent(ctx context.Context, project, machineID, agent string) (RemovedRemoteAgent, error) {
	r := RemovedRemoteAgent{Project: project, MachineID: machineID, Agent: agent}
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT agent_id, last_item, activity, removed_at FROM remote_removed WHERE project = ? AND machine_id = ? AND agent = ?`,
		project, machineID, agent).Scan(&r.AgentID, &r.LastItem, &r.Activity, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return RemovedRemoteAgent{}, ErrNotFound
	}
	r.RemovedAt = time.UnixMilli(at)
	return r, err
}

// RemoteReview is what this computer last knew of the review of an agent on
// another one.
type RemoteReview struct {
	Project, MachineID, Agent string
	// Item is its review item as JSON while it waits for one, and Mark the
	// fingerprint it was first listed with, at SeenAt.
	Item, Mark string
	SeenAt     time.Time
	// DroppedAt is when the user dropped it here, zero for never, and
	// DroppedFinish the finish dropped, "" when none was known.
	DroppedAt     time.Time
	DroppedFinish string
}

// SaveRemoteReview keeps an agent's item, mark and when it was listed; what
// was dropped stays as it is.
func (s *Store) SaveRemoteReview(ctx context.Context, r RemoteReview) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO remote_reviews (project, machine_id, agent, item, mark, seen_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, machine_id, agent) DO UPDATE SET item = excluded.item, mark = excluded.mark, seen_at = excluded.seen_at`,
		r.Project, r.MachineID, r.Agent, r.Item, r.Mark, millisOrZero(r.SeenAt))
	return err
}

const dropRemoteReview = `INSERT INTO remote_reviews (project, machine_id, agent, dropped_at, dropped_finish) VALUES (?, ?, ?, ?, ?)
	ON CONFLICT (project, machine_id, agent) DO UPDATE SET dropped_at = excluded.dropped_at, dropped_finish = excluded.dropped_finish`

// DropRemoteReview dismisses an agent's review here, and only here.
func (s *Store) DropRemoteReview(ctx context.Context, project, machineID, agent, finish string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, dropRemoteReview, project, machineID, agent, at.UnixMilli(), finish)
	return err
}

// RemoteReviews are what project knows of its other computers' reviews.
func (s *Store) RemoteReviews(ctx context.Context, project string) ([]RemoteReview, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT machine_id, agent, item, mark, seen_at, dropped_at, dropped_finish FROM remote_reviews WHERE project = ? ORDER BY machine_id, agent`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []RemoteReview
	for rows.Next() {
		r := RemoteReview{Project: project}
		var seen, dropped int64
		if err := rows.Scan(&r.MachineID, &r.Agent, &r.Item, &r.Mark, &seen, &dropped, &r.DroppedFinish); err != nil {
			return nil, err
		}
		r.SeenAt, r.DroppedAt = unixMilliOrZero(seen), unixMilliOrZero(dropped)
		out = append(out, r)
	}
	return out, rows.Err()
}
