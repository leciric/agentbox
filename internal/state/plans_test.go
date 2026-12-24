package state

import (
	"context"
	"strings"
	"testing"
	"time"
)

// queryPlan is how SQLite would run a query, a step a line.
func queryPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), `EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "\n")
}

// One agent's events are read for every agent of a list (the review and work
// lists), so each read is a search of its own events, not of its project's.
func TestAnAgentsEventsAreOneSearch(t *testing.T) {
	t.Parallel()
	plan := queryPlan(t, openRemoveTest(t), agentEventsOfQuery, "web", "agent-01", keepAgentEvents)
	if !strings.Contains(plan, "agent_events_by_agent (project=? AND agent=?)") || strings.Contains(plan, "TEMP B-TREE") {
		t.Errorf("the plan reads more than the agent's events:\n%s", plan)
	}
}

// jobs only grows, and no question asked of it often reads it all.
func TestJobsAreNotScanned(t *testing.T) {
	t.Parallel()
	s := openRemoveTest(t)
	for _, c := range []struct {
		query, index string
		args         []any
	}{
		{`SELECT ` + jobColumns + ` FROM jobs ` + recentJobs, "jobs_by_time", []any{50}},
		{lastJobQuery, "jobs_by_target (target=?)", []any{"web/agent-01"}},
		{runningJobQuery, "jobs_running (kind=? AND target=?)", []any{"create", "web"}},
	} {
		if plan := queryPlan(t, s, c.query, c.args...); !strings.Contains(plan, c.index) || strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("%s\ndoesn't use %s:\n%s", c.query, c.index, plan)
		}
	}
}

func TestJobActivityFor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := openRemoveTest(t)
	at := func(sec int64) time.Time { return time.Unix(sec, 0) }
	check := func(when string, running bool, last time.Time) {
		t.Helper()
		gotRunning, gotLast, err := s.JobActivityFor(ctx, "web/agent-01")
		if err != nil || gotRunning != running || !gotLast.Equal(last) {
			t.Errorf("%s: JobActivityFor() = %v, %v, %v; want %v, %v", when, gotRunning, gotLast, err, running, last)
		}
	}
	add := func(j Job) {
		t.Helper()
		if err := s.AddJob(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	check("with no jobs", false, time.Time{})
	add(Job{ID: "a", Kind: "start", Target: "web/agent-01", Status: "done", CreatedAt: at(100), FinishedAt: at(160)})
	add(Job{ID: "b", Kind: "start", Target: "web/agent-02", Status: "running", CreatedAt: at(500)})
	check("after one that finished", false, at(160))
	add(Job{ID: "c", Kind: "stop", Target: "web/agent-01", Status: "failed", CreatedAt: at(200)})
	check("after one with no end", false, at(200))
	add(Job{ID: "d", Kind: "start", Target: "web/agent-01", Status: "running", CreatedAt: at(300)})
	check("with one running", true, time.Time{})
	if n, err := s.FailRunningJobs(ctx, "restarted", at(400)); err != nil || n != 2 {
		t.Errorf("FailRunningJobs() = %d, %v, want 2", n, err)
	}
	check("once the daemon restarted", false, at(400))
}

// A page of past agents sums their own turns, not the whole ledger.
func TestArchivedTokensAreLookedUp(t *testing.T) {
	t.Parallel()
	plan := queryPlan(t, openRemoveTest(t), archivedTokensQuery(2), "id-1", "id-2")
	if !strings.Contains(plan, "token_usage_by_agent_id (agent_id=?)") || strings.Contains(plan, "SCAN") {
		t.Errorf("the plan reads the whole ledger:\n%s", plan)
	}
}

// What a peer spent is found from its agents and its messages. The settings
// page asks it of every peer, again and again.
func TestSharePeerTokensDontReadTheLedger(t *testing.T) {
	t.Parallel()
	plan := queryPlan(t, openRemoveTest(t), sharePeerTokensQuery, "peer-1", "peer-1")
	for _, step := range []string{"token_usage_by_agent (project=? AND agent=?)", "chat_items_by_author (author=?)", "token_usage_by_turn (turn=?)"} {
		if !strings.Contains(plan, step) {
			t.Errorf("the plan has no %s:\n%s", step, plan)
		}
	}
	if strings.Contains(plan, "SCAN t\n") || strings.Contains(plan, "SCAN token_usage") || strings.Contains(plan, "SCAN c") {
		t.Errorf("the plan reads a whole table:\n%s", plan)
	}
}
