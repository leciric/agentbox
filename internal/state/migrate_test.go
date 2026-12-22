package state

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An upgrade that fails part of the way through leaves the database at the
// version it started from, with none of the upgrade's earlier migrations
// applied: the pending migrations run as one transaction.
func TestFailedUpgradeRollsBackWhole(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	start := len(migrations) - 1
	for i, m := range migrations[:start] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", start)); err != nil {
		t.Fatal(err)
	}

	saved := migrations
	t.Cleanup(func() { migrations = saved })
	migrations = append(append([]string(nil), saved...),
		`CREATE TABLE upgrade_probe (x INTEGER)`,
		`THIS IS NOT SQL`)

	if st, err := Open(path); err == nil {
		_ = st.Close()
		t.Fatal("Open succeeded with a broken migration")
	}

	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != start {
		t.Errorf("user_version = %d after a failed upgrade, want %d", version, start)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name = 'upgrade_probe'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("a migration before the failed one stayed applied")
	}
}

// TestNameReuseMigrationCleansUpOrphans upgrades a database that predates
// #name-reuse's migration and has, from before removeChat and
// CancelQuestions ran on every removal, chat and question rows left behind
// by agents that no longer exist. The migration must clean those up without
// touching the rows of agents that do.
func TestNameReuseMigrationCleansUpOrphans(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	// Stop just short of the name-reuse set's id backfill, not of the very
	// end: everything appended since doesn't touch what it does, and is
	// found by its text so that appending more doesn't move it.
	start := migrationIndex(t, "UPDATE agents SET id = lower(hex(randomblob(16))) WHERE id = ''")
	for i, m := range migrations[:start] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", start)); err != nil {
		t.Fatal(err)
	}

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO projects (name, root, created_at) VALUES ('pawly', '/src/pawly', 0)`)
	exec(`INSERT INTO agents (project, name, instance, ai, autonomous, branch, base_ref, base_commit, worktree, status, created_at)
		VALUES ('pawly', 'agent-01', 'ab-pawly-agent-01', 'claude', 0, 'agentbox/agent-01', 'main', 'abc', '/w/agent-01', 'ready', 0)`)

	// agent-01 still exists: its rows must survive.
	exec(`INSERT INTO chats (project, agent, session_id) VALUES ('pawly', 'agent-01', 'sess-01')`)
	exec(`INSERT INTO chat_items (project, agent, id, position, data) VALUES ('pawly', 'agent-01', 'i1', 0, '{}')`)
	exec(`INSERT INTO agent_events (id, project, agent, created_at, data) VALUES ('e1', 'pawly', 'agent-01', 0, '{}')`)
	exec(`INSERT INTO questions (id, project, agent, text, status, created_at) VALUES ('q1', 'pawly', 'agent-01', 'q?', 'pending', 0)`)

	// agent-99 is gone: its leftover rows are orphans.
	exec(`INSERT INTO chats (project, agent, session_id) VALUES ('pawly', 'agent-99', 'sess-99')`)
	exec(`INSERT INTO chat_items (project, agent, id, position, data) VALUES ('pawly', 'agent-99', 'i2', 0, '{}')`)
	exec(`INSERT INTO agent_events (id, project, agent, created_at, data) VALUES ('e2', 'pawly', 'agent-99', 0, '{}')`)
	exec(`INSERT INTO questions (id, project, agent, text, status, created_at) VALUES ('q2', 'pawly', 'agent-99', 'q?', 'pending', 0)`)
	exec(`INSERT INTO questions (id, project, agent, text, status, created_at, answered_at) VALUES ('q3', 'pawly', 'agent-99', 'q?', 'answered', 0, 1)`)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	for _, table := range []string{"chats", "chat_items", "agent_events"} {
		var n int
		if err := st.db.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE agent = 'agent-99'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s: %d orphaned rows for agent-99 left after migrating", table, n)
		}
		if err := st.db.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE agent = 'agent-01'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("%s: agent-01's own row was removed too", table)
		}
	}

	var status string
	if err := st.db.QueryRowContext(ctx, `SELECT status FROM questions WHERE id = 'q1'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "pending" {
		t.Errorf("agent-01's pending question is now %q", status)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT status FROM questions WHERE id = 'q2'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != QuestionCancelled {
		t.Errorf("agent-99's pending question is now %q, want %q", status, QuestionCancelled)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT status FROM questions WHERE id = 'q3'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "answered" {
		t.Errorf("agent-99's already-answered question is now %q, want it left alone", status)
	}

	var id string
	if err := st.db.QueryRowContext(ctx, `SELECT id FROM agents WHERE project = 'pawly' AND name = 'agent-01'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Error("agent-01's row got no id from the migration")
	}
}

// migrationIndex is the position of the one migration containing text: what a
// test that stops short of a past migration counts from, rather than from the
// end, which moves every time one is appended.
func migrationIndex(t *testing.T, text string) int {
	t.Helper()
	found := -1
	for i, m := range migrations {
		if strings.Contains(m, text) {
			if found >= 0 {
				t.Fatalf("migrations %d and %d both contain %q", found, i, text)
			}
			found = i
		}
	}
	if found < 0 {
		t.Fatalf("no migration contains %q", text)
	}
	return found
}

// Remote agents kept as "retired" before destroyed ones were forgotten are
// dropped by the upgrade; the others stay.
func TestUpgradeDropsRetiredRemoteAgents(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	start := slices.Index(migrations, `DELETE FROM remote_agents WHERE status = 'retired'`)
	if start < 0 {
		t.Fatal("no migration drops the retired remote agents")
	}
	for i, m := range migrations[:start] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", start)); err != nil {
		t.Fatal(err)
	}
	for _, a := range [][2]string{{"agent-10", RemoteRetired}, {"agent-11", RemoteDone}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO remote_agents (project, machine_id, machine_name, agent, status, updated_at) VALUES ('p', 'm', 'vps', ?, ?, 1)`, a[0], a[1]); err != nil {
			t.Fatal(err)
		}
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	got, err := st.RemoteAgents(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Agent != "agent-11" {
		t.Errorf("RemoteAgents = %+v, want only agent-11", got)
	}
}

// Creates that failed on another computer, kept as agents there, are dropped
// by the upgrade; an agent that failed isn't, nor one a create left behind.
func TestUpgradeDropsFailedCreatesElsewhere(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	start := slices.Index(migrations, failedCreates)
	if start < 0 {
		t.Fatal("no migration drops the failed creates")
	}
	for i, m := range migrations[:start] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", start)); err != nil {
		t.Fatal(err)
	}
	const nothing = ` is not a commit in /home/u/riftbound. Nothing was created, so trying again is safe.`
	for _, a := range []struct{ agent, title, branch, status, summary string }{
		{"Fix #123 smoke failure (SafetyNet)", "Fix #123 smoke failure (SafetyNet)", "", RemoteFailed, `create_agent failed: "0123"` + nothing},
		{"Lampwright third Oath", "Lampwright third Oath", "", RemoteFailed, `create_agent failed: "0123" is not a commit in /home/u/a/long/pa…`},
		{"agent-20", "Failed", "agentbox/agent-20", RemoteFailed, "the tests don't pass"},
		{"agent-21", "Asked for again", "agentbox/agent-21", RemoteFailed, "create_agent failed: agent-21 already exists. Nothing was created, so trying again is safe."},
		{"agent-22", "Half made", "", RemoteFailed, "create_agent failed: boom. p/agent-22 still exists: retire it rather than create the agent again."},
		{"agent-23", "Cut short", "", RemoteFailed, "create_agent failed: boom, at length…"},
		{"agent-24", "No branch heard", "", RemoteFailed, "its AI tool failed"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO remote_agents (project, machine_id, machine_name, agent, title, branch, status, summary, updated_at) VALUES ('p', 'connect:m', 'pc', ?, ?, ?, ?, ?, 1)`,
			a.agent, a.title, a.branch, a.status, a.summary); err != nil {
			t.Fatal(err)
		}
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	got, err := st.RemoteAgents(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range got {
		names = append(names, a.Agent)
	}
	if want := []string{"agent-20", "agent-21", "agent-22", "agent-23", "agent-24"}; !slices.Equal(names, want) {
		t.Errorf("kept %q, want %q", names, want)
	}
}
