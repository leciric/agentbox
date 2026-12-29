package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Job is a long-running daemon operation, like creating an agent. Finished
// jobs stay in the table as history.
type Job struct {
	ID         string
	Kind       string
	Target     string
	Status     string
	Error      string
	Result     string // JSON
	Log        string
	CreatedAt  time.Time
	FinishedAt time.Time // zero while running
}

const jobColumns = `id, kind, target, status, error, result, log, created_at, finished_at`

func (s *Store) AddJob(ctx context.Context, j Job) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO jobs (`+jobColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.Kind, j.Target, j.Status, j.Error, j.Result, j.Log, j.CreatedAt.UnixMilli(), unixMilli(j.FinishedAt))
	return err
}

func (s *Store) FinishJob(ctx context.Context, j Job) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET status = ?, error = ?, result = ?, log = ?, finished_at = ? WHERE id = ?`,
		j.Status, j.Error, j.Result, j.Log, unixMilli(j.FinishedAt), j.ID)
	return err
}

func (s *Store) Job(ctx context.Context, id string) (Job, error) {
	jobs, err := s.queryJobs(ctx, `WHERE id = ?`, id)
	if err != nil {
		return Job{}, err
	}
	if len(jobs) == 0 {
		return Job{}, fmt.Errorf("job %q: %w", id, ErrNotFound)
	}
	return jobs[0], nil
}

// Jobs lists the most recent jobs, newest first.
func (s *Store) Jobs(ctx context.Context, limit int) ([]Job, error) {
	return s.queryJobs(ctx, recentJobs, limit)
}

const (
	recentJobs = `ORDER BY created_at DESC LIMIT ?`
	// status is written out for jobs_running, an index of those rows only.
	runningJobQuery = `SELECT EXISTS (SELECT 1 FROM jobs WHERE kind = ? AND target = ? AND status = 'running')`
	lastJobQuery    = `SELECT status, created_at, finished_at FROM jobs WHERE target = ? ORDER BY created_at DESC LIMIT 1`
)

// HasRunningJob says whether a job of this kind, on this target, is still
// running: an agent's create job, watched to tell an unfinished create still
// under way from one that died with the daemon (see AgentCreating).
func (s *Store) HasRunningJob(ctx context.Context, kind, target string) (bool, error) {
	var running bool
	err := s.db.QueryRowContext(ctx, runningJobQuery, kind, target).Scan(&running)
	return running, err
}

// FailRunningJobs marks jobs left running by a previous daemon as failed.
func (s *Store) FailRunningJobs(ctx context.Context, reason string, at time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = 'failed', error = ?, finished_at = ? WHERE status = 'running'`,
		reason, at.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// JobActivityFor is the job history behind one target, whatever kind of job
// it was: "auto-stop idle agents" (internal/daemon/autostopidle.go) reads
// this rather than HasRunningJob, which asks about one kind at a time. It
// reports whether a job is running on target right now, and otherwise when
// the most recent one last touched it — its finish, or its start if none has
// finished yet.
func (s *Store) JobActivityFor(ctx context.Context, target string) (running bool, last time.Time, err error) {
	var status string
	var created, finished int64
	err = s.db.QueryRowContext(ctx, lastJobQuery, target).Scan(&status, &created, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return false, time.Time{}, nil
	}
	if err != nil {
		return false, time.Time{}, err
	}
	if status == "running" {
		return true, time.Time{}, nil
	}
	if finished == 0 {
		finished = created
	}
	return false, time.UnixMilli(finished), nil
}

func (s *Store) queryJobs(ctx context.Context, clause string, args ...any) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobColumns+` FROM jobs `+clause, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var jobs []Job
	for rows.Next() {
		var j Job
		var created, finished int64
		if err := rows.Scan(&j.ID, &j.Kind, &j.Target, &j.Status, &j.Error, &j.Result, &j.Log, &created, &finished); err != nil {
			return nil, err
		}
		j.CreatedAt = time.UnixMilli(created)
		if finished != 0 {
			j.FinishedAt = time.UnixMilli(finished)
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return jobs, nil
}

func unixMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
