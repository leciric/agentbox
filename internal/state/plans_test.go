package state

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/hatch"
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

// A project's artifacts are a search of the calls that made them, not a read
// of every item of its chats.
func TestPageCallsAreIndexed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := openRemoveTest(t)
	plan := queryPlan(t, s, `SELECT agent, id, position, data, coalesce(pack, 0) FROM chat_items WHERE `+pageCallsWhere, "web")
	if !strings.Contains(plan, "chat_items_pages (project=?)") || strings.Contains(plan, "TEMP B-TREE") {
		t.Errorf("the plan reads the project's chats:\n%s", plan)
	}

	call := func(id string, position int64, kind, name, title string) ChatItem {
		data, err := json.Marshal(api.ChatItem{ID: id, Kind: kind, Text: "about publish_page", Tool: &api.ChatTool{Name: name, Title: title, Output: "publish_page"}})
		if err != nil {
			t.Fatal(err)
		}
		return ChatItem{ID: id, Position: position, Data: data}
	}
	for agent, items := range map[string][]ChatItem{
		"lead": {
			call("updated", 3, "tool", "mcp__hatch__update_page", "Update"),
			call("published", 1, "tool", "mcp__hatch__"+hatch.Publish, "Publish"),
			call("by-title", 2, "tool", "", "hatch_"+strings.ToUpper(hatch.Update)),
			call("said", 4, "assistant", "publish_page", ""),
			call("another", 5, "tool", "publishXpage", "publish_page of a site"),
			{ID: "not JSON", Position: 6, Data: []byte("publish_page")},
		},
		"agent-01": {call("agents", 0, "tool", "hatch."+hatch.Publish, "")},
	} {
		if err := s.SaveChatItems(ctx, "web", agent, items); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveChatItems(ctx, "other", "lead", []ChatItem{call("elsewhere", 0, "tool", "publish_page", "")}); err != nil {
		t.Fatal(err)
	}
	// A call that gets its name as it goes on is one from then.
	if err := s.SaveChatItems(ctx, "web", "agent-02", []ChatItem{call("named-later", 0, "tool", "", "")}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveChatItems(ctx, "web", "agent-02", []ChatItem{call("named-later", 0, "tool", "publish_page", "")}); err != nil {
		t.Fatal(err)
	}
	calls, err := s.PageCalls(ctx, "web")
	var got []string
	for _, c := range calls {
		got = append(got, c.Agent+" "+c.ID)
	}
	want := []string{"agent-01 agents", "agent-02 named-later", "lead published", "lead by-title", "lead updated"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("PageCalls() = %q, %v; want %q", got, err, want)
	}
}

// A synced project asks for every live chat's fingerprint twice a minute.
func TestChatFingerprint(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := openRemoveTest(t)
	if plan := queryPlan(t, s, chatFingerprintQuery, "web", "lead"); !strings.Contains(plan, "chat_items_shown (project=? AND agent=?)") {
		t.Errorf("the plan doesn't use chat_items_shown:\n%s", plan)
	}
	save := func(id string, position int64, data string) {
		t.Helper()
		if err := s.SaveChatItems(ctx, "web", "lead", []ChatItem{{ID: id, Position: position, Data: []byte(data)}}); err != nil {
			t.Fatal(err)
		}
	}
	last := ""
	changed := func(what string, want bool) {
		t.Helper()
		fp, err := s.ChatFingerprint(ctx, "web", "lead")
		if err != nil || (fp != last) != want {
			t.Errorf("after %s the fingerprint went from %q to %q, %v; want a change: %v", what, last, fp, err, want)
		}
		last = fp
	}
	changed("nothing", true)
	save("a", 0, `{"id":"a","kind":"user","text":"hello"}`)
	changed("a message", true)
	save("b", 1, `{"id":"b","kind":"notice","text":"nothing to report","held":true}`)
	changed("a held item", false)
	save("a", 0, `{"id":"a","kind":"user","text":"hello, you"}`)
	changed("a longer message", true)
	save("a", 0, `{"id":"a","kind":"user","text":"hellö, you"}`)
	changed("as many characters in more bytes", true)
	save("b", 1, `{"id":"b","kind":"notice","text":"something to report"}`)
	changed("a held item that shows after all", true)
	if err := s.SaveChatItems(ctx, "web", "agent-01", []ChatItem{{ID: "c", Data: []byte(`{"id":"c"}`)}}); err != nil {
		t.Fatal(err)
	}
	changed("another chat's item", false)
}
