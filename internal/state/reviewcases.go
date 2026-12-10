package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"agentbox/internal/api"
)

// SetReviewCase keeps c as the agent's case, the one of its finish c.Finish,
// in place of any it had: only the latest finish's case is worth keeping.
func (s *Store) SetReviewCase(ctx context.Context, project, agent string, c api.ReviewCase) error {
	body, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO review_cases (project, agent, finish, body, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (project, agent) DO UPDATE SET finish = excluded.finish, body = excluded.body, created_at = excluded.created_at`,
		project, agent, c.Finish, string(body), time.Now().UnixMilli())
	return err
}

// ReviewCase is the agent's kept case, or ErrNotFound.
func (s *Store) ReviewCase(ctx context.Context, project, agent string) (api.ReviewCase, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body FROM review_cases WHERE project = ? AND agent = ?`, project, agent).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return api.ReviewCase{}, ErrNotFound
	}
	if err != nil {
		return api.ReviewCase{}, err
	}
	var c api.ReviewCase
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		return api.ReviewCase{}, err
	}
	return c, nil
}

// SetReviewMark keeps the user's mark on a claim of the case of finish, or
// clears it when mark is "".
func (s *Store) SetReviewMark(ctx context.Context, project, agent, finish, claim, mark string, at time.Time) error {
	if mark == "" {
		_, err := s.db.ExecContext(ctx,
			`DELETE FROM review_marks WHERE project = ? AND agent = ? AND finish = ? AND claim = ?`, project, agent, finish, claim)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO review_marks (project, agent, finish, claim, mark, at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, agent, finish, claim) DO UPDATE SET mark = excluded.mark, at = excluded.at`,
		project, agent, finish, claim, mark, at.UnixMilli())
	return err
}

// ReviewMarks is the user's marks on the claims of the case of finish, by
// claim ID.
func (s *Store) ReviewMarks(ctx context.Context, project, agent, finish string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT claim, mark FROM review_marks WHERE project = ? AND agent = ? AND finish = ?`, project, agent, finish)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var claim, mark string
		if err := rows.Scan(&claim, &mark); err != nil {
			return nil, err
		}
		out[claim] = mark
	}
	return out, rows.Err()
}

// removeReviewCase drops an agent's case and marks with it: its name may go
// to another agent.
func (s *Store) removeReviewCase(ctx context.Context, project, agent string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM review_cases WHERE project = ? AND agent = ?`, project, agent); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM review_marks WHERE project = ? AND agent = ?`, project, agent)
	return err
}
