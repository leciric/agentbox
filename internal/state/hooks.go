package state

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Agent lifecycle hooks: a call to one of a project's connectors' tools, made
// by the daemon before an agent is created or after it is retired
// (internal/daemon/hooks.go). This is only what was asked for and what came of
// each call.

// The events a hook runs on.
const (
	HookBeforeCreate = "before_create"
	HookAfterRetire  = "after_retire"
)

// Hook is one of a project's lifecycle hooks.
type Hook struct {
	ID      string
	Project string
	// Name is unique in its project, and is how the templates of the
	// agent's after_retire hooks read this one's result: before.<name>.
	Name  string
	Event string
	// Connector and Tool are what is called; Arguments the JSON template its
	// arguments are rendered from (internal/hooks).
	Connector string
	Tool      string
	Arguments string
	// Required, on a before_create hook, makes its failure refuse the create.
	Required bool
	// When is its condition on the agent's hook variables (internal/hooks
	// .Runs): "" always, "vars.<name>" only when that one isn't empty,
	// "!vars.<name>" only when it is. A hook it skips records no run.
	When string
	// Timeout is how long one call may take; zero for the default.
	Timeout   time.Duration
	CreatedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// HookRun is one call a hook made.
type HookRun struct {
	ID      int64
	Project string
	Hook    string
	// HookName is the hook's name when it ran.
	HookName string
	Event    string
	// Agent is the agent it ran for; for a test, the sample's name.
	Agent string
	// Test is a run from the lead's test action: a dry run, or a real call
	// for a sample agent. Tests are never read as an agent's results.
	Test bool
	OK   bool
	// Error is why it failed; empty when OK. A dry run that rendered is OK
	// with no Result.
	Error string
	// Arguments is what it was called with, rendered.
	Arguments string
	// Result is the tool's text, ResultJSON its structured content, or its
	// text when that is JSON, for templates to reach into.
	Result     string
	ResultJSON string
	At         time.Time
	Duration   time.Duration
	// Pending, on a run claimed (ClaimHookRun) but not yet finished, is what
	// the daemon needs to make it, opaque here; "" once it is finished.
	// Pending runs are no hook's last run, aren't counted and aren't an
	// agent's results.
	Pending string
	// Started, on a pending run, is one whose call began (StartHookRun).
	Started bool
}

const hookColumns = `id, project, name, event, connector, tool, arguments, required, timeout_s, created_by, created_at, updated_at, run_when`

// AddHook stores a new hook. A name already used in its project is ErrExists.
func (s *Store) AddHook(ctx context.Context, h Hook) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO hooks (`+hookColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		h.ID, h.Project, h.Name, h.Event, h.Connector, h.Tool, h.Arguments, h.Required, int64(h.Timeout/time.Second),
		h.CreatedBy, h.CreatedAt.UnixMilli(), h.UpdatedAt.UnixMilli(), h.When)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return fmt.Errorf("hook %q: %w", h.Name, ErrExists)
	}
	return err
}

// UpdateHook rewrites a hook: everything but its project and when it was made.
func (s *Store) UpdateHook(ctx context.Context, h Hook) error {
	res, err := s.db.ExecContext(ctx, `UPDATE hooks SET name = ?, event = ?, connector = ?, tool = ?, arguments = ?, required = ?,
		timeout_s = ?, updated_at = ?, run_when = ? WHERE id = ? AND project = ?`,
		h.Name, h.Event, h.Connector, h.Tool, h.Arguments, h.Required, int64(h.Timeout/time.Second), h.UpdatedAt.UnixMilli(), h.When, h.ID, h.Project)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("hook %q: %w", h.Name, ErrExists)
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("hook %s: %w", h.ID, ErrNotFound)
	}
	return nil
}

// DeleteHook removes a hook. Its runs stay: an agent's after_retire hooks
// still read what it returned when the agent was made.
func (s *Store) DeleteHook(ctx context.Context, project, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM hooks WHERE id = ? AND project = ?`, id, project)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("hook %s: %w", id, ErrNotFound)
	}
	return nil
}

// Hook finds one of a project's hooks by its id or its name.
func (s *Store) Hook(ctx context.Context, project, idOrName string) (Hook, error) {
	list, err := s.queryHooks(ctx, `WHERE project = ? AND (id = ? OR name = ?)`, project, idOrName, idOrName)
	if err != nil {
		return Hook{}, err
	}
	if len(list) == 0 {
		return Hook{}, fmt.Errorf("hook %s: %w", idOrName, ErrNotFound)
	}
	return list[0], nil
}

// Hooks lists a project's hooks, oldest first; one event's when event isn't
// empty. That order is the order they run in.
func (s *Store) Hooks(ctx context.Context, project, event string) ([]Hook, error) {
	if event != "" {
		return s.queryHooks(ctx, `WHERE project = ? AND event = ? ORDER BY created_at, rowid`, project, event)
	}
	return s.queryHooks(ctx, `WHERE project = ? ORDER BY created_at, rowid`, project)
}

func (s *Store) queryHooks(ctx context.Context, where string, args ...any) ([]Hook, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+hookColumns+` FROM hooks `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Hook
	for rows.Next() {
		var h Hook
		var timeout, created, updated int64
		if err := rows.Scan(&h.ID, &h.Project, &h.Name, &h.Event, &h.Connector, &h.Tool, &h.Arguments, &h.Required, &timeout,
			&h.CreatedBy, &created, &updated, &h.When); err != nil {
			return nil, err
		}
		h.Timeout = time.Duration(timeout) * time.Second
		h.CreatedAt, h.UpdatedAt = time.UnixMilli(created), time.UnixMilli(updated)
		out = append(out, h)
	}
	return out, rows.Err()
}

const hookRunColumns = `id, project, hook, hook_name, event, agent, test, ok, error, arguments, result, result_json, at, duration_ms, pending, started`

// AddHookRun records one call a hook made, and returns its id.
func (s *Store) AddHookRun(ctx context.Context, r HookRun) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO hook_runs (project, hook, hook_name, event, agent, test, ok, error, arguments, result, result_json, at, duration_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Project, r.Hook, r.HookName, r.Event, r.Agent, r.Test, r.OK, r.Error, r.Arguments, r.Result, r.ResultJSON,
		r.At.UnixMilli(), r.Duration.Milliseconds())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ClaimHookRun stores r, which carries Pending, as the one run of its hook for
// its agent and event, unless that agent already has one, pending or not:
// what keeps an after_retire hook to at most one run per agent. claimed is
// false when it had one, and id the new row's otherwise.
func (s *Store) ClaimHookRun(ctx context.Context, r HookRun) (id int64, claimed bool, err error) {
	if r.Pending == "" {
		return 0, false, fmt.Errorf("claiming %s's run for %s: nothing pending", r.HookName, r.Agent)
	}
	// One statement, so two retirings of the same agent can't both claim it.
	res, err := s.db.ExecContext(ctx, `INSERT INTO hook_runs (project, hook, hook_name, event, agent, test, ok, error, arguments, result, result_json, at, duration_ms, pending)
		SELECT ?, ?, ?, ?, ?, 0, 0, '', '', '', '', ?, 0, ?
		WHERE NOT EXISTS (SELECT 1 FROM hook_runs WHERE project = ? AND agent = ? AND event = ? AND hook = ? AND test = 0)`,
		r.Project, r.Hook, r.HookName, r.Event, r.Agent, r.At.UnixMilli(), r.Pending,
		r.Project, r.Agent, r.Event, r.Hook)
	if err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, false, nil
	}
	id, err = res.LastInsertId()
	return id, err == nil, err
}

// StartHookRun marks a claimed run's call as begun: a daemon that stops
// before FinishHookRun leaves it pending and started, and the next one
// doesn't make it again.
func (s *Store) StartHookRun(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE hook_runs SET started = 1 WHERE id = ? AND pending != ''`, id)
	return err
}

// FinishHookRun writes what a claimed run (r.ID) did over it, and so ends its
// being pending.
func (s *Store) FinishHookRun(ctx context.Context, r HookRun) error {
	res, err := s.db.ExecContext(ctx, `UPDATE hook_runs SET hook_name = ?, ok = ?, error = ?, arguments = ?, result = ?, result_json = ?, at = ?, duration_ms = ?, pending = ''
		WHERE id = ?`,
		r.HookName, r.OK, r.Error, r.Arguments, r.Result, r.ResultJSON, r.At.UnixMilli(), r.Duration.Milliseconds(), r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("hook run %d: %w", r.ID, ErrNotFound)
	}
	return nil
}

// PendingHookRuns are every project's runs claimed but not finished, oldest
// first: the ones a daemon that stopped didn't get to make.
func (s *Store) PendingHookRuns(ctx context.Context) ([]HookRun, error) {
	return s.queryHookRuns(ctx, `WHERE pending != '' ORDER BY id`)
}

// AgentHookRuns are the runs an agent's hooks of one event made for it,
// oldest first; tests and pending runs are left out.
func (s *Store) AgentHookRuns(ctx context.Context, project, agent, event string) ([]HookRun, error) {
	return s.queryHookRuns(ctx, `WHERE project = ? AND agent = ? AND event = ? AND test = 0 AND pending = '' ORDER BY id`, project, agent, event)
}

// LastHookRuns is each of a project's hooks' newest run, by hook id.
func (s *Store) LastHookRuns(ctx context.Context, project string) (map[string]HookRun, error) {
	list, err := s.queryHookRuns(ctx, `WHERE id IN (SELECT max(id) FROM hook_runs WHERE project = ? AND pending = '' GROUP BY hook)`, project)
	if err != nil {
		return nil, err
	}
	out := make(map[string]HookRun, len(list))
	for _, r := range list {
		out[r.Hook] = r
	}
	return out, nil
}

// HookRunCounts is how many times each of a project's hooks ran, tests left
// out, and how many of those failed, by hook id.
func (s *Store) HookRunCounts(ctx context.Context, project string) (runs, failed map[string]int, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT hook, count(*), sum(ok = 0) FROM hook_runs WHERE project = ? AND test = 0 AND pending = '' GROUP BY hook`, project)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	runs, failed = map[string]int{}, map[string]int{}
	for rows.Next() {
		var hook string
		var n, bad int
		if err := rows.Scan(&hook, &n, &bad); err != nil {
			return nil, nil, err
		}
		runs[hook], failed[hook] = n, bad
	}
	return runs, failed, rows.Err()
}

func (s *Store) queryHookRuns(ctx context.Context, where string, args ...any) ([]HookRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+hookRunColumns+` FROM hook_runs `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []HookRun
	for rows.Next() {
		var r HookRun
		var at, ms int64
		if err := rows.Scan(&r.ID, &r.Project, &r.Hook, &r.HookName, &r.Event, &r.Agent, &r.Test, &r.OK, &r.Error,
			&r.Arguments, &r.Result, &r.ResultJSON, &at, &ms, &r.Pending, &r.Started); err != nil {
			return nil, err
		}
		r.At, r.Duration = time.UnixMilli(at), time.Duration(ms)*time.Millisecond
		out = append(out, r)
	}
	return out, rows.Err()
}
