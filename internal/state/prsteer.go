package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PRSteering is whether comments on a project's agents' pull requests may
// steer them, and whose. Its zero value is off, with nobody listed.
type PRSteering struct {
	On bool
	// Since is when it was last turned on: a comment from before it doesn't
	// count.
	Since time.Time
	Users []PRSteerUser
}

// PRSteerUser is somebody who may steer: a GitHub account, by its numeric id,
// which a renamed login keeps and nobody else can take.
type PRSteerUser struct {
	ID      int64
	Login   string // what to call them, as last seen
	AddedAt time.Time
}

// User is the listed user with that account id.
func (p PRSteering) User(id int64) (PRSteerUser, bool) {
	for _, u := range p.Users {
		if u.ID == id && id != 0 {
			return u, true
		}
	}
	return PRSteerUser{}, false
}

// PRSteering reads a project's setting.
func (s *Store) PRSteering(ctx context.Context, project string) (PRSteering, error) {
	var out PRSteering
	var since int64
	switch err := s.db.QueryRowContext(ctx, `SELECT since FROM pr_steering WHERE project = ?`, project).Scan(&since); {
	case err == nil:
		out.On, out.Since = true, time.Unix(since, 0)
	case !errors.Is(err, sql.ErrNoRows):
		return PRSteering{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, login, added_at FROM pr_steer_users WHERE project = ? ORDER BY added_at, user_id`, project)
	if err != nil {
		return PRSteering{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var u PRSteerUser
		var added int64
		if err := rows.Scan(&u.ID, &u.Login, &added); err != nil {
			return PRSteering{}, err
		}
		u.AddedAt = time.Unix(added, 0)
		out.Users = append(out.Users, u)
	}
	return out, rows.Err()
}

// SetPRSteering turns a project's setting on, from now, or off. Turning on
// what is on already leaves its time alone.
func (s *Store) SetPRSteering(ctx context.Context, project string, on bool, now time.Time) error {
	if !on {
		_, err := s.db.ExecContext(ctx, `DELETE FROM pr_steering WHERE project = ?`, project)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO pr_steering (project, since) VALUES (?, ?) ON CONFLICT (project) DO NOTHING`, project, now.Unix())
	return err
}

// AddPRSteerUser lists a user. One listed already keeps the time they were
// added, and takes the login.
func (s *Store) AddPRSteerUser(ctx context.Context, project string, u PRSteerUser) error {
	if u.ID <= 0 {
		return errors.New("a GitHub user is listed by the account's numeric id")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO pr_steer_users (project, user_id, login, added_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (project, user_id) DO UPDATE SET login = excluded.login`, project, u.ID, u.Login, u.AddedAt.Unix())
	return err
}

// RenamePRSteerUser keeps the login a listed user goes by now. It never lists
// anybody.
func (s *Store) RenamePRSteerUser(ctx context.Context, project string, id int64, login string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE pr_steer_users SET login = ? WHERE project = ? AND user_id = ?`, login, project, id)
	return err
}

// RemovePRSteerUser takes a user off the list.
func (s *Store) RemovePRSteerUser(ctx context.Context, project string, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM pr_steer_users WHERE project = ? AND user_id = ?`, project, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("GitHub user %d isn't listed in %s: %w", id, project, ErrNotFound)
	}
	return nil
}

// ClaimPRSteer records a steering comment as judged, and reports whether it
// was new. It is written before anything is done about the comment, so one
// that a crash interrupts is lost rather than acted on twice.
func (s *Store) ClaimPRSteer(ctx context.Context, project, comment string, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO pr_steers (project, comment, at) VALUES (?, ?, ?) ON CONFLICT (project, comment) DO NOTHING`,
		project, comment, now.Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
