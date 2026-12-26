package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// The quota planner's settings and figures (daemon's quota.go).

// QuotaPlan is what the user chose for one project: whether its marked todos
// may start by themselves as the week's allowance is about to reset, and
// when.
type QuotaPlan struct {
	On bool
	// BeforeHours is how long before the weekly reset it may begin.
	BeforeHours int
	// StopPercent is how much of a limit, weekly or 5-hour, may be used
	// before it stops starting more.
	StopPercent int
	// QuietFrom and QuietTo are the hours it starts nothing in, "HH:MM" on
	// the user's clock; both empty for none. From after To runs past midnight.
	QuietFrom, QuietTo string
}

// DefaultQuotaPlan is a project's plan until the user says otherwise.
func DefaultQuotaPlan() QuotaPlan { return QuotaPlan{BeforeHours: 24, StopPercent: 95} }

// QuotaPlan reads a project's plan.
func (s *Store) QuotaPlan(ctx context.Context, project string) (QuotaPlan, error) {
	p := DefaultQuotaPlan()
	err := s.db.QueryRowContext(ctx, `SELECT enabled, before_hours, stop_percent, quiet_from, quiet_to FROM quota_plans WHERE project = ?`, project).
		Scan(&p.On, &p.BeforeHours, &p.StopPercent, &p.QuietFrom, &p.QuietTo)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultQuotaPlan(), nil
	}
	return p, err
}

// SetQuotaPlan replaces a project's plan.
func (s *Store) SetQuotaPlan(ctx context.Context, project string, p QuotaPlan) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO quota_plans (project, enabled, before_hours, stop_percent, quiet_from, quiet_to) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (project) DO UPDATE SET enabled = excluded.enabled, before_hours = excluded.before_hours, stop_percent = excluded.stop_percent,
			quiet_from = excluded.quiet_from, quiet_to = excluded.quiet_to`,
		project, p.On, p.BeforeHours, p.StopPercent, p.QuietFrom, p.QuietTo)
	return err
}

// QuotaProjects are the projects whose plan is on, by name.
func (s *Store) QuotaProjects(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project FROM quota_plans WHERE enabled = 1 ORDER BY project`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SpareStarts are the last starts the planner made in each project, newest
// per project: when it last spent an account's allowance.
func (s *Store) SpareStarts(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project, max(spare_at) FROM todos WHERE spare_at > 0 GROUP BY project`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]time.Time{}
	for rows.Next() {
		var p string
		var at int64
		if err := rows.Scan(&p, &at); err != nil {
			return nil, err
		}
		out[p] = time.UnixMilli(at)
	}
	return out, rows.Err()
}

// SetSpareAt moves when the planner started the todo that job is making an
// agent for to when the agent was made.
func (s *Store) SetSpareAt(ctx context.Context, project, job string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE todos SET spare_at = ? WHERE project = ? AND job = ? AND spare_at > 0`, at.UnixMilli(), project, job)
	return err
}

// LimitPoint is one of a Claude account's limits as it was from At on, until
// the next point: how much of the window that ends at ResetsAt was used.
type LimitPoint struct {
	Name     string
	At       time.Time
	Used     float64
	ResetsAt time.Time
}

// limitHistoryKept is how long points are kept: the longest window, a week,
// and a day over.
const limitHistoryKept = 8 * 24 * time.Hour

// AddLimitPoints keeps an account's figures that changed since its last
// points, and drops the ones too old to matter.
func (s *Store) AddLimitPoints(ctx context.Context, account string, points []LimitPoint) error {
	for _, p := range points {
		if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO limit_history (account, name, at, used, resets_at)
			SELECT ?, ?, ?, ?, ? WHERE NOT EXISTS (
				SELECT 1 FROM (SELECT used, resets_at FROM limit_history WHERE account = ? AND name = ? ORDER BY at DESC LIMIT 1) WHERE used = ? AND resets_at = ?)`,
			account, p.Name, p.At.UnixMilli(), p.Used, p.ResetsAt.UnixMilli(), account, p.Name, p.Used, p.ResetsAt.UnixMilli()); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM limit_history WHERE account = ? AND at < ?`, account, p.At.Add(-limitHistoryKept).UnixMilli()); err != nil {
			return err
		}
	}
	return nil
}

// LimitPoints are an account's kept figures, oldest first.
func (s *Store) LimitPoints(ctx context.Context, account string) ([]LimitPoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, at, used, resets_at FROM limit_history WHERE account = ? ORDER BY at`, account)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []LimitPoint
	for rows.Next() {
		var p LimitPoint
		var at, resets int64
		if err := rows.Scan(&p.Name, &at, &p.Used, &resets); err != nil {
			return nil, err
		}
		p.At, p.ResetsAt = time.UnixMilli(at), time.UnixMilli(resets)
		out = append(out, p)
	}
	return out, rows.Err()
}
