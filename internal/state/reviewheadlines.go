package state

import (
	"context"
	"encoding/json"
	"time"
)

// ReviewHeadline is what the review of an agent's work says it is: a short
// title and one sentence (with at most a few bullets) of what changed for the
// user. It is made once, when the work first comes up for review, and kept:
// a later finish, push or summary doesn't make it again. Only a deliberate
// set (the agent's own, the lead's) replaces it.
type ReviewHeadline struct {
	Project     string
	Agent       string
	Title       string
	Description string
	Bullets     []string
	// Source is who made it: HeadlineModel, HeadlineAgent or HeadlineLead.
	Source string
	At     time.Time
}

// Who made a review headline.
const (
	HeadlineModel = "model" // the tool's cheap model, from the task, diff and summary
	HeadlineAgent = "agent" // the agent itself, because its work changed
	HeadlineLead  = "lead"  // the project's lead, or someone at the host's CLI
)

// AddReviewHeadline keeps h when the agent has none yet, and answers whether
// it did: what the cheap model made never replaces one that is there.
func (s *Store) AddReviewHeadline(ctx context.Context, h ReviewHeadline) (bool, error) {
	bullets, err := json.Marshal(nonNil(h.Bullets))
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO review_headlines (project, agent, title, description, bullets, source, at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, agent) DO NOTHING`,
		h.Project, h.Agent, h.Title, h.Description, string(bullets), h.Source, h.At.UnixMilli())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetReviewHeadline keeps h, replacing the agent's headline.
func (s *Store) SetReviewHeadline(ctx context.Context, h ReviewHeadline) error {
	bullets, err := json.Marshal(nonNil(h.Bullets))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO review_headlines (project, agent, title, description, bullets, source, at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, agent) DO UPDATE SET title = excluded.title, description = excluded.description,
			bullets = excluded.bullets, source = excluded.source, at = excluded.at`,
		h.Project, h.Agent, h.Title, h.Description, string(bullets), h.Source, h.At.UnixMilli())
	return err
}

// ReviewHeadlineOf is an agent's headline, and false when it has none.
func (s *Store) ReviewHeadlineOf(ctx context.Context, project, agent string) (ReviewHeadline, bool, error) {
	all, err := s.reviewHeadlines(ctx, `WHERE project = ? AND agent = ?`, project, agent)
	if err != nil || len(all) == 0 {
		return ReviewHeadline{}, false, err
	}
	return all[agent], true, nil
}

// ReviewHeadlines is every headline of a project's agents, by agent name.
func (s *Store) ReviewHeadlines(ctx context.Context, project string) (map[string]ReviewHeadline, error) {
	return s.reviewHeadlines(ctx, `WHERE project = ?`, project)
}

func (s *Store) reviewHeadlines(ctx context.Context, where string, args ...any) (map[string]ReviewHeadline, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project, agent, title, description, bullets, source, at FROM review_headlines `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ReviewHeadline{}
	for rows.Next() {
		var h ReviewHeadline
		var bullets string
		var at int64
		if err := rows.Scan(&h.Project, &h.Agent, &h.Title, &h.Description, &bullets, &h.Source, &at); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(bullets), &h.Bullets)
		h.At = time.UnixMilli(at)
		out[h.Agent] = h
	}
	return out, rows.Err()
}

// removeReviewHeadline drops an agent's headline with it: its name may go
// to another agent.
func (s *Store) removeReviewHeadline(ctx context.Context, project, agent string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM review_headlines WHERE project = ? AND agent = ?`, project, agent)
	return err
}
