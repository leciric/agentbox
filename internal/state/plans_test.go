package state

import (
	"context"
	"strings"
	"testing"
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
