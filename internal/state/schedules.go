package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"agentbox/internal/trace"
)

// Scheduled tasks: something a project's lead is to do at a time the user
// chose, once or again and again. The daemon runs them
// (internal/daemon/schedules.go), and package schedule says when; this is
// only what was asked for and what came of each run.

// What a schedule's run does.
const (
	// ScheduleTargetLead wakes the project's lead with the task as a message.
	ScheduleTargetLead = "lead"
	// ScheduleTargetAgent creates an agent with the task as its first message.
	ScheduleTargetAgent = "agent"
)

// ScheduleSessionReuse is Schedule.Session for an agent's run that goes to
// the last run's agent; anything else makes a fresh one.
const ScheduleSessionReuse = "reuse"

// What started a run.
const (
	ScheduleTriggerTime   = "schedule"
	ScheduleTriggerManual = "manual"
	// ScheduleTriggerEvent is an event trigger's run: something happened.
	ScheduleTriggerEvent = "event"
)

// How a run went.
const (
	ScheduleRunSent   = "sent"
	ScheduleRunAgent  = "agent"
	ScheduleRunFailed = "failed"
	// ScheduleRunSkipped is a run that didn't happen: its precheck failed, or
	// it was missed by more than its grace.
	ScheduleRunSkipped = "skipped"
	// ScheduleRunRunning is a run of a schedule with QuietIfNothing the lead
	// hasn't finished, and ScheduleRunNothing one it had nothing to report of.
	ScheduleRunRunning = "running"
	ScheduleRunNothing = "nothing"
)

// Schedule is one scheduled task of a project.
type Schedule struct {
	ID      string
	Project string
	Title   string
	// Task is what the lead, or the new agent, is told to do.
	Task string
	// Pull is the pull request one run of an event trigger is about, 0 for
	// none. It is never stored.
	Pull int
	// Kind, At, Every, Cron and Timezone are when it runs (schedule.Spec).
	Kind     string
	At       time.Time
	Every    time.Duration
	Cron     string
	Timezone string
	// Event and EventLabel are what a kind "event" schedule runs on
	// (schedule.EventCIFailed…), and the label issue_labeled waits for.
	Event      string
	EventLabel string
	Target     string
	// Session is ScheduleSessionReuse for an agent's run that tells the agent
	// the last run made, while it is still there, rather than making another.
	Session string
	// Model and Effort are what an agent's run creates it on; empty for the
	// project's defaults.
	Model  string
	Effort string
	// Precheck is a shell command run in the lead's worktree before each
	// run: when it fails, the run is skipped.
	Precheck string
	// Grace is how late a missed run may still run; zero runs it however
	// late. A run later than that is skipped, and recorded as skipped.
	Grace time.Duration
	// QuietIfNothing lets a run that wakes the lead end without a trace in
	// its chat, when the lead says there was nothing to report.
	QuietIfNothing bool
	Paused         bool
	// NextRun is when it runs next; zero when it never will again: a one-off
	// that ran, or a cron expression that no longer matches anything.
	NextRun time.Time
	// CreatedBy is "lead" or "user".
	CreatedBy string
	// LeadSession is the lead session that made it, whose chat its runs go
	// to while it is open; empty for the user's, which go to the session
	// most recently active.
	LeadSession string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ScheduleRun is one time a schedule ran.
type ScheduleRun struct {
	ID       string
	Schedule string
	Project  string
	Trigger  string
	// DueAt is when it was meant to run, RanAt when it did. Late is set when
	// the daemon wasn't there to run it on time; Missed counts the other
	// times it was due meanwhile, which this one run stands for.
	DueAt  time.Time
	RanAt  time.Time
	Late   bool
	Missed int
	// Outcome is one of ScheduleRunSent and the others; empty while it is
	// being delivered.
	Outcome string
	// Agent is the agent it created, Job the job creating it, ChatItem the
	// chat item it arrived as in the lead's chat.
	Agent    string
	Job      string
	ChatItem string
	Error    string
	// Event is what an event trigger's run was for, in a line, and EventURL
	// where to see it.
	Event    string
	EventURL string
}

const scheduleColumns = `id, project, title, task, kind, at, every_ms, cron, timezone, event, event_label, target, session, model, effort, precheck, grace_minutes, paused, next_run, created_by, created_at, updated_at, lead_session, quiet_if_nothing`

func msOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func msTimeOrZero(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// AddSchedule stores a new schedule.
func (s *Store) AddSchedule(ctx context.Context, sc Schedule) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO schedules (`+scheduleColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sc.ID, sc.Project, sc.Title, sc.Task, sc.Kind, msOrZero(sc.At), sc.Every.Milliseconds(), sc.Cron, sc.Timezone, sc.Event, sc.EventLabel, sc.Target,
		sc.Session, sc.Model, sc.Effort, sc.Precheck, int64(sc.Grace/time.Minute), sc.Paused, msOrZero(sc.NextRun), sc.CreatedBy, sc.CreatedAt.UnixMilli(), sc.UpdatedAt.UnixMilli(), sc.LeadSession, sc.QuietIfNothing)
	return err
}

// UpdateSchedule rewrites what a schedule is: everything but its project and
// when it was made.
func (s *Store) UpdateSchedule(ctx context.Context, sc Schedule) error {
	res, err := s.db.ExecContext(ctx, `UPDATE schedules SET title = ?, task = ?, kind = ?, at = ?, every_ms = ?, cron = ?, timezone = ?,
		event = ?, event_label = ?, target = ?, session = ?, model = ?, effort = ?, precheck = ?, grace_minutes = ?, paused = ?, next_run = ?, updated_at = ?, quiet_if_nothing = ? WHERE id = ? AND project = ?`,
		sc.Title, sc.Task, sc.Kind, msOrZero(sc.At), sc.Every.Milliseconds(), sc.Cron, sc.Timezone,
		sc.Event, sc.EventLabel, sc.Target, sc.Session, sc.Model, sc.Effort, sc.Precheck, int64(sc.Grace/time.Minute), sc.Paused, msOrZero(sc.NextRun), sc.UpdatedAt.UnixMilli(), sc.QuietIfNothing, sc.ID, sc.Project)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("schedule %s: %w", sc.ID, ErrNotFound)
	}
	return nil
}

// DeleteSchedule removes a schedule and its runs.
func (s *Store) DeleteSchedule(ctx context.Context, project, id string) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM schedules WHERE id = ? AND project = ?`, id, project)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("schedule %s: %w", id, ErrNotFound)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schedule_runs WHERE schedule = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schedule_events WHERE schedule = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Schedule is one of a project's schedules.
func (s *Store) Schedule(ctx context.Context, project, id string) (Schedule, error) {
	list, err := s.querySchedules(ctx, `WHERE id = ? AND project = ?`, id, project)
	if err != nil {
		return Schedule{}, err
	}
	if len(list) == 0 {
		return Schedule{}, fmt.Errorf("schedule %s: %w", id, ErrNotFound)
	}
	return list[0], nil
}

// Schedules lists a project's schedules, oldest first.
func (s *Store) Schedules(ctx context.Context, project string) ([]Schedule, error) {
	return s.querySchedules(ctx, `WHERE project = ? ORDER BY created_at, rowid`, project)
}

// DueSchedules are the schedules, of every project, that should have run by
// now and haven't.
func (s *Store) DueSchedules(ctx context.Context, now time.Time) ([]Schedule, error) {
	return s.querySchedules(ctx, `WHERE paused = 0 AND next_run > 0 AND next_run <= ? ORDER BY next_run`, now.UnixMilli())
}

// NextScheduleTime is when the next schedule of any project runs, and false
// when none will.
func (s *Store) NextScheduleTime(ctx context.Context) (time.Time, bool, error) {
	var next sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT min(next_run) FROM schedules WHERE paused = 0 AND next_run > 0`).Scan(&next); err != nil {
		return time.Time{}, false, err
	}
	if !next.Valid {
		return time.Time{}, false, nil
	}
	return time.UnixMilli(next.Int64), true, nil
}

func (s *Store) querySchedules(ctx context.Context, where string, args ...any) ([]Schedule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM schedules `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Schedule
	for rows.Next() {
		var sc Schedule
		var at, every, grace, next, created, updated int64
		if err := rows.Scan(&sc.ID, &sc.Project, &sc.Title, &sc.Task, &sc.Kind, &at, &every, &sc.Cron, &sc.Timezone, &sc.Event, &sc.EventLabel, &sc.Target,
			&sc.Session, &sc.Model, &sc.Effort, &sc.Precheck, &grace, &sc.Paused, &next, &sc.CreatedBy, &created, &updated, &sc.LeadSession, &sc.QuietIfNothing); err != nil {
			return nil, err
		}
		sc.Grace = time.Duration(grace) * time.Minute
		sc.At, sc.Every, sc.NextRun = msTimeOrZero(at), time.Duration(every)*time.Millisecond, msTimeOrZero(next)
		sc.CreatedAt, sc.UpdatedAt = time.UnixMilli(created), time.UnixMilli(updated)
		out = append(out, sc)
	}
	return out, rows.Err()
}

// ErrScheduleMoved is ClaimScheduleRun's answer when the schedule isn't due
// at the time it was read as due any more: paused, edited, deleted or run by
// somebody else since.
var ErrScheduleMoved = errors.New("the schedule changed before it could run")

// ClaimScheduleRun records that a schedule is running, and moves it on to
// next, in one transaction: a daemon that stops halfway through delivering
// it doesn't run it again. A scheduled run claims only a schedule still due
// at wasDue and not paused; a manual one (wasDue zero) claims it whatever it
// is, and leaves its next run alone.
func (s *Store) ClaimScheduleRun(ctx context.Context, run ScheduleRun, wasDue, next time.Time) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if !wasDue.IsZero() {
		res, err := tx.ExecContext(ctx, `UPDATE schedules SET next_run = ? WHERE id = ? AND project = ? AND next_run = ? AND paused = 0`,
			msOrZero(next), run.Schedule, run.Project, wasDue.UnixMilli())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrScheduleMoved
		}
	} else {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM schedules WHERE id = ? AND project = ?`, run.Schedule, run.Project).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("schedule %s: %w", run.Schedule, ErrNotFound)
		}
	}
	if err := insertScheduleRun(ctx, tx, run); err != nil {
		return err
	}
	return tx.Commit()
}

func insertScheduleRun(ctx context.Context, tx *trace.Tx, run ScheduleRun) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO schedule_runs (id, schedule, project, trigger, due_at, ran_at, late, missed, outcome, agent, job, chat_item, error, event, event_url)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.Schedule, run.Project, run.Trigger, msOrZero(run.DueAt), run.RanAt.UnixMilli(), run.Late, run.Missed,
		run.Outcome, run.Agent, run.Job, run.ChatItem, run.Error, run.Event, run.EventURL)
	return err
}

// ErrEventSeen is ClaimScheduleEvent's answer for an event the trigger has
// seen already: it fired for it, or it was there before the trigger looked.
var ErrEventSeen = errors.New("the trigger has seen this event already")

// ScheduleEventsSeen is whether an event trigger has looked at all yet: its
// first look takes what is already there as seen (MarkScheduleEventsSeen),
// so making one doesn't fire it for every open issue or failing commit.
func (s *Store) ScheduleEventsSeen(ctx context.Context, schedule string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM schedule_events WHERE schedule = ?`, schedule).Scan(&n)
	return n > 0, err
}

// MarkScheduleEventsSeen records events as seen without firing for them, and
// a marker for the look itself, so a trigger whose first look found nothing
// still counts as having looked.
func (s *Store) MarkScheduleEventsSeen(ctx context.Context, project, schedule string, keys []string, now time.Time) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, key := range append([]string{ScheduleEventsLooked}, keys...) {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO schedule_events (schedule, key, project, fired, seen_at) VALUES (?, ?, ?, 0, ?)`,
			schedule, key, project, now.UnixMilli()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ScheduleEventsLooked is the key MarkScheduleEventsSeen records a trigger's
// first look under.
const ScheduleEventsLooked = "~looked"

// ClaimScheduleEvent records that an event trigger fires for the event key,
// and the run that does it, in one transaction: an event it has seen already
// is ErrEventSeen, and nothing is recorded.
func (s *Store) ClaimScheduleEvent(ctx context.Context, run ScheduleRun, key string) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM schedules WHERE id = ? AND project = ? AND paused = 0`, run.Schedule, run.Project).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrScheduleMoved
	}
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO schedule_events (schedule, key, project, fired, seen_at) VALUES (?, ?, ?, 1, ?)`,
		run.Schedule, key, run.Project, run.RanAt.UnixMilli())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrEventSeen
	}
	if err := insertScheduleRun(ctx, tx, run); err != nil {
		return err
	}
	return tx.Commit()
}

// ScheduleEventKeys is every event key a trigger has seen, fired or not.
func (s *Store) ScheduleEventKeys(ctx context.Context, schedule string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key FROM schedule_events WHERE schedule = ? AND key != ?`, schedule, ScheduleEventsLooked)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ForgetScheduleEvents drops events a trigger has seen: those named, or all
// of them, its first look included, when keys is nil (the trigger changed
// what it waits for, and starts again from what is true then). A review
// request that was answered is forgotten, so asking again is a new event.
func (s *Store) ForgetScheduleEvents(ctx context.Context, schedule string, keys []string) error {
	if keys == nil {
		_, err := s.db.ExecContext(ctx, `DELETE FROM schedule_events WHERE schedule = ?`, schedule)
		return err
	}
	for _, k := range keys {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM schedule_events WHERE schedule = ? AND key = ?`, schedule, k); err != nil {
			return err
		}
	}
	return nil
}

// EventSchedules are the event triggers of a project that aren't paused.
func (s *Store) EventSchedules(ctx context.Context, project string) ([]Schedule, error) {
	return s.querySchedules(ctx, `WHERE project = ? AND kind = 'event' AND paused = 0 ORDER BY created_at, rowid`, project)
}

// FinishScheduleRun records how a run went.
func (s *Store) FinishScheduleRun(ctx context.Context, run ScheduleRun) error {
	_, err := s.db.ExecContext(ctx, `UPDATE schedule_runs SET outcome = ?, agent = ?, job = ?, chat_item = ?, error = ? WHERE id = ?`,
		run.Outcome, run.Agent, run.Job, run.ChatItem, run.Error, run.ID)
	return err
}

// SettleScheduleRun records how a run that was ScheduleRunRunning went, and
// says whether it still was: whoever hears of its end first records it. One
// that had nothing to report may yet turn out to have changed something, and
// is then recorded as sent.
func (s *Store) SettleScheduleRun(ctx context.Context, run ScheduleRun) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE schedule_runs SET outcome = ?, chat_item = ?, error = ? WHERE id = ? AND (outcome = ? OR (outcome = ? AND ? = ?))`,
		run.Outcome, run.ChatItem, run.Error, run.ID, ScheduleRunRunning, ScheduleRunNothing, run.Outcome, ScheduleRunSent)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ScheduleRun is one run, of any project.
func (s *Store) ScheduleRun(ctx context.Context, id string) (ScheduleRun, error) {
	runs, err := s.queryScheduleRuns(ctx, `WHERE id = ?`, id)
	if err != nil {
		return ScheduleRun{}, err
	}
	if len(runs) == 0 {
		return ScheduleRun{}, fmt.Errorf("scheduled run %s: %w", id, ErrNotFound)
	}
	return runs[0], nil
}

// RunningScheduleRuns are the runs, of every project, still being done.
func (s *Store) RunningScheduleRuns(ctx context.Context) ([]ScheduleRun, error) {
	return s.queryScheduleRuns(ctx, `WHERE outcome = ? ORDER BY ran_at, rowid`, ScheduleRunRunning)
}

// SetScheduleRunAgent names the agent a run's job created, once it has.
func (s *Store) SetScheduleRunAgent(ctx context.Context, job, agent string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE schedule_runs SET agent = ? WHERE job = ? AND job != ''`, agent, job)
	return err
}

// ScheduleRuns lists a project's runs, newest first: one schedule's when
// schedule isn't empty.
func (s *Store) ScheduleRuns(ctx context.Context, project, schedule string, limit int) ([]ScheduleRun, error) {
	where, args := `WHERE project = ?`, []any{project}
	if schedule != "" {
		where += ` AND schedule = ?`
		args = append(args, schedule)
	}
	return s.queryScheduleRuns(ctx, where+` ORDER BY ran_at DESC, rowid DESC LIMIT ?`, append(args, limit)...)
}

func (s *Store) queryScheduleRuns(ctx context.Context, where string, args ...any) ([]ScheduleRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, schedule, project, trigger, due_at, ran_at, late, missed, outcome, agent, job, chat_item, error, event, event_url
		FROM schedule_runs `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ScheduleRun
	for rows.Next() {
		var r ScheduleRun
		var due, ran int64
		if err := rows.Scan(&r.ID, &r.Schedule, &r.Project, &r.Trigger, &due, &ran, &r.Late, &r.Missed, &r.Outcome, &r.Agent, &r.Job, &r.ChatItem, &r.Error, &r.Event, &r.EventURL); err != nil {
			return nil, err
		}
		r.DueAt, r.RanAt = msTimeOrZero(due), time.UnixMilli(ran)
		out = append(out, r)
	}
	return out, rows.Err()
}
