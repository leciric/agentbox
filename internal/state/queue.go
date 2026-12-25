package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"agentbox/internal/trace"
)

// The agent queue: agents a project asked for beyond how many it runs at once
// (MaxRunning), each an agents row with status AgentQueued and a row in
// agent_queue with the create request it starts from. The daemon starts them
// in order as running ones finish (package daemon, queue.go). It is a count,
// not a memory gate: memory is the VM's measured pressure's (package
// pressure), which holds back heavy commands, never agents.

// QueuedAgent is one agent waiting in its project's queue.
type QueuedAgent struct {
	Project  string
	Name     string
	Position int // 1 is next, within its project
	// Request is the create request it starts from, as the daemon wrote it:
	// JSON this package never reads.
	Request  []byte
	QueuedAt time.Time
}

// Ref is the agent's project/name.
func (q QueuedAgent) Ref() string { return q.Project + "/" + q.Name }

// Enqueue adds a, whose Status must be AgentQueued, to the end of its
// project's queue, with the request it will be created from.
func (s *Store) Enqueue(ctx context.Context, a Agent, request []byte) error {
	if a.Status != AgentQueued {
		return fmt.Errorf("agent %s: only a queued agent joins the queue", a.Ref())
	}
	if err := s.AddAgent(ctx, a); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_queue (project, name, position, request, queued_at)
		VALUES (?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM agent_queue WHERE project = ?), ?, ?)`,
		a.Project, a.Name, a.Project, string(request), a.CreatedAt.Unix())
	if err != nil {
		_ = s.RemoveAgent(context.WithoutCancel(ctx), a.Project, a.Name)
		return err
	}
	return nil
}

// Queue lists the queued agents of one project, or of every project for "",
// in order: by project, then by place in line.
func (s *Store) Queue(ctx context.Context, project string) ([]QueuedAgent, error) {
	query := `SELECT project, name, position, request, queued_at FROM agent_queue`
	var args []any
	if project != "" {
		query += ` WHERE project = ?`
		args = append(args, project)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY project, position, queued_at, name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []QueuedAgent
	for rows.Next() {
		var q QueuedAgent
		var request string
		var at int64
		if err := rows.Scan(&q.Project, &q.Name, &q.Position, &request, &at); err != nil {
			return nil, err
		}
		q.Request, q.QueuedAt = []byte(request), time.Unix(at, 0)
		out = append(out, q)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Positions are numbered here again from the order alone, so a gap left
	// by an agent that started or was removed never shows as "Queued #3"
	// with only one ahead.
	for i := range out {
		if i == 0 || out[i-1].Project != out[i].Project {
			out[i].Position = 1
		} else {
			out[i].Position = out[i-1].Position + 1
		}
	}
	return out, nil
}

// QueuedRequest is the request a queued agent starts from.
func (s *Store) QueuedRequest(ctx context.Context, project, name string) ([]byte, error) {
	var request string
	err := s.db.QueryRowContext(ctx, `SELECT request FROM agent_queue WHERE project = ? AND name = ?`, project, name).Scan(&request)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%s/%s isn't queued: %w", project, name, ErrNotFound)
	}
	return []byte(request), err
}

// SetQueuedRequest replaces the request a queued agent starts from, as when
// the lead lets it start despite overlapping files.
func (s *Store) SetQueuedRequest(ctx context.Context, project, name string, request []byte) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agent_queue SET request = ? WHERE project = ? AND name = ?`, string(request), project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%s/%s isn't queued: %w", project, name, ErrNotFound)
	}
	return nil
}

// StartQueued takes a queued agent out of the queue as it starts being made:
// its row becomes a with status AgentCreating, the machine's columns filled
// in. It fails with ErrNotFound when the agent isn't queued any more, so two
// starts of the same agent can't both go ahead.
func (s *Store) StartQueued(ctx context.Context, a Agent) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM agent_queue WHERE project = ? AND name = ?`, a.Project, a.Name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%s isn't queued: %w", a.Ref(), ErrNotFound)
	}
	connectors, err := connectorLimit(a.Connectors)
	if err != nil {
		return err
	}
	untrusted, err := untrustedColumn(a.Untrusted)
	if err != nil {
		return err
	}
	res, err = tx.ExecContext(ctx, `UPDATE agents SET instance = ?, ai = ?, autonomous = ?, branch = ?, base_ref = ?, base_commit = ?,
		worktree = ?, status = ?, source = ?, title = ?, claude_account = ?, interface = ?, github_account = ?, finish_notice = ?, connectors = ?,
		codex_account = ?, opencode_accounts = ?, cursor_account = ?, gemini_account = ?, copilot_account = ?, placement = ?, untrusted = ?, no_files = ?
		WHERE project = ? AND name = ? AND status = ?`,
		a.Instance, a.AI, a.Autonomous, a.Branch, a.BaseRef, a.BaseCommit, a.Worktree, AgentCreating, a.Source, a.Title,
		a.ClaudeAccount, a.Interface, a.GitHubAccount, a.FinishNotice, connectors,
		a.CodexAccount, a.OpenCodeAccounts.String(), a.CursorAccount, a.GeminiAccount, a.CopilotAccount, a.Placement, untrusted, a.NoFiles, a.Project, a.Name, AgentQueued)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%s isn't queued: %w", a.Ref(), ErrNotFound)
	}
	return tx.Commit()
}

// How many agents a project runs at once before new ones queue.
const (
	// DefaultMaxRunning is the installation's number when nobody chose one.
	DefaultMaxRunning = 2
	// MaxMaxRunning is the most either setting takes.
	MaxMaxRunning = 64
)

// CheckMaxRunning refuses a number of agents at once outside 1..MaxMaxRunning.
func CheckMaxRunning(n int) error {
	if n < 1 || n > MaxMaxRunning {
		return fmt.Errorf("agents running at once is %d: use 1 to %d", n, MaxMaxRunning)
	}
	return nil
}

// MaxRunning reads SettingMaxRunning, the installation's number of agents a
// project runs at once: DefaultMaxRunning when it was never set, or holds
// something that isn't one.
func (s *Store) MaxRunning(ctx context.Context) (int, error) {
	raw, err := s.Setting(ctx, SettingMaxRunning)
	if err != nil {
		return DefaultMaxRunning, err
	}
	n, convErr := strconv.Atoi(raw)
	if convErr != nil || CheckMaxRunning(n) != nil {
		return DefaultMaxRunning, nil
	}
	return n, nil
}

// SetMaxRunning stores the installation's number of agents a project runs at
// once.
func (s *Store) SetMaxRunning(ctx context.Context, n int) error {
	if err := CheckMaxRunning(n); err != nil {
		return err
	}
	return s.SetSetting(ctx, SettingMaxRunning, strconv.Itoa(n))
}

// ProjectMaxRunning is the project's own number of agents at once, 0 when it
// follows the installation's.
func (s *Store) ProjectMaxRunning(ctx context.Context, name string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT max_running FROM projects WHERE name = ?`, name).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return n, err
}

// ProjectListing is what the projects list shows of a project that isn't in
// its Project: each is kept somewhere of its own.
type ProjectListing struct {
	MaxRunning  int   // ProjectMaxRunning
	PRSteering  bool  // PRSteering's On
	IconVersion int64 // ProjectIconVersion
}

// ProjectListings reads every project's, by name, or only that of the one
// named: one query, where the list, which the app polls, asked four of each.
func (s *Store) ProjectListings(ctx context.Context, name string) (map[string]ProjectListing, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.name, p.max_running,
			EXISTS (SELECT 1 FROM pr_steering t WHERE t.project = p.name),
			coalesce((SELECT i.updated_at FROM project_icons i WHERE i.project = p.name), 0)
		FROM projects p WHERE ? IN ('', p.name)`, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ProjectListing{}
	for rows.Next() {
		var name string
		var l ProjectListing
		if err := rows.Scan(&name, &l.MaxRunning, &l.PRSteering, &l.IconVersion); err != nil {
			return nil, err
		}
		out[name] = l
	}
	return out, rows.Err()
}

// SetProjectMaxRunning sets the project's own number of agents at once, 0 to
// follow the installation's.
func (s *Store) SetProjectMaxRunning(ctx context.Context, name string, n int) error {
	if n != 0 {
		if err := CheckMaxRunning(n); err != nil {
			return err
		}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET max_running = ? WHERE name = ?`, n, name)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// EffectiveMaxRunning is how many agents the project runs at once: its own
// number, else the installation's.
func (s *Store) EffectiveMaxRunning(ctx context.Context, project string) (int, error) {
	own, err := s.ProjectMaxRunning(ctx, project)
	if err != nil {
		return 0, err
	}
	if own > 0 {
		return own, nil
	}
	return s.MaxRunning(ctx)
}
