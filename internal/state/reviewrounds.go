package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agentbox/internal/trace"
)

// ReviewRound is one Send back (L3 of the Case Review): the work it turned
// down, by its finish and its branch's tip then, the media the user had
// before them (by ID), the notes it sent the agent, and what it asked in a
// line (the verdict's note). The work the agent comes back with is compared
// with it.
type ReviewRound struct {
	Project string
	Agent   string
	Finish  string
	Tip     string
	Media   []string
	Notes   []int64
	Asked   string
	At      time.Time
	// Seen is the finish the user last opened in the review after this
	// round: the work the agent came back with is new to them until it is
	// its latest finish.
	Seen string
}

// AddReviewRound keeps a Send back.
func (s *Store) AddReviewRound(ctx context.Context, r ReviewRound) error {
	media, err := json.Marshal(nonNil(r.Media))
	if err != nil {
		return err
	}
	notes, err := json.Marshal(nonNil(r.Notes))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO review_rounds (project, agent, finish, tip, media, notes, asked, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, agent, at) DO UPDATE SET finish = excluded.finish, tip = excluded.tip, media = excluded.media, notes = excluded.notes, asked = excluded.asked`,
		r.Project, r.Agent, r.Finish, r.Tip, string(media), string(notes), r.Asked, r.At.UnixMilli())
	return err
}

func nonNil[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

// ReviewRounds is an agent's Send backs, oldest first.
func (s *Store) ReviewRounds(ctx context.Context, project, agent string) ([]ReviewRound, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT finish, tip, media, notes, asked, at, seen FROM review_rounds WHERE project = ? AND agent = ? ORDER BY at`, project, agent)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ReviewRound
	for rows.Next() {
		r := ReviewRound{Project: project, Agent: agent}
		var media, notes string
		var at int64
		if err := rows.Scan(&r.Finish, &r.Tip, &media, &notes, &r.Asked, &at, &r.Seen); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(media), &r.Media)
		_ = json.Unmarshal([]byte(notes), &r.Notes)
		r.At = time.UnixMilli(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// SeeReviewRound records that the user opened the agent's work at finish
// in the review, after its latest Send back. It answers whether that changed
// anything: false when there is no round, or it was already seen.
func (s *Store) SeeReviewRound(ctx context.Context, project, agent, finish string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE review_rounds SET seen = ? WHERE project = ? AND agent = ? AND seen != ?
		AND at = (SELECT MAX(at) FROM review_rounds WHERE project = ? AND agent = ?)`,
		finish, project, agent, finish, project, agent)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// removeReviewRounds drops an agent's rounds, and the media they kept, with
// it: its name may go to another agent.
func (s *Store) removeReviewRounds(ctx context.Context, project, agent string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM review_rounds WHERE project = ? AND agent = ?`, project, agent); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM superseded_media WHERE project = ? AND agent = ?`, project, agent)
	return err
}

// SupersedeMedia takes an item out of its agent's media without deleting it
// or its files: a round of its review saw it, and the agent is replacing it.
// MediaItem still finds it, and its files stay where they were, until its
// agent goes.
func (s *Store) SupersedeMedia(ctx context.Context, id string) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO superseded_media (`+mediaColumns+`) SELECT `+mediaColumns+` FROM media WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("media %s: %w", id, ErrNotFound)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM media WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// supersededItem is an item SupersedeMedia kept, or ErrNotFound.
func (s *Store) supersededItem(ctx context.Context, id string) (Media, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+mediaColumns+` FROM superseded_media WHERE id = ?`, id)
	var m Media
	var created, orphaned int64
	err := row.Scan(&m.ID, &m.Project, &m.Agent, &m.Kind, &m.Name, &m.File, &m.Mime, &m.Size,
		&m.SHA256, &m.Source, &m.Text, &m.Meta, &created, &orphaned, &m.Favorite)
	if errors.Is(err, sql.ErrNoRows) {
		return Media{}, fmt.Errorf("media %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Media{}, err
	}
	m.CreatedAt = time.UnixMilli(created)
	if orphaned > 0 {
		m.OrphanedAt = time.UnixMilli(orphaned)
	}
	m.Superseded = true
	return m, nil
}

// SetReviewNoteAnswer keeps the agent's answer to a note it was sent.
func (s *Store) SetReviewNoteAnswer(ctx context.Context, project, agent string, id int64, answer string, at time.Time) error {
	return s.oneNote(s.db.ExecContext(ctx,
		`UPDATE review_notes SET answer = ?, answered_at = ? WHERE project = ? AND agent = ? AND id = ? AND sent_at > 0`, answer, at.UnixMilli(), project, agent, id))
}
