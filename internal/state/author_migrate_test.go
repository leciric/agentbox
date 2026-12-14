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

// Memories from before authors are guessed on upgrade: what a distillation or
// a compaction wrote names its event, a shared file is an agent's, the user's
// own AgentBox-wide memories are the user's, and the rest the lead's.
func TestMemoryAuthorsAreBackfilledOnUpgrade(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "ADD COLUMN author") })
	if at < 0 {
		t.Fatal("no migration adds memories.author")
	}
	for i, m := range migrations[:at] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", at)); err != nil {
		t.Fatal(err)
	}
	for _, ev := range [][]string{{"ev_d", "memory_consolidated"}, {"ev_c", "conversation_compacted"}, {"ev_x", "pr_opened"}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO events (id, project, agent, session, at, type, payload) VALUES (?, 'pawly', '', '', 1, ?, '{}')`,
			ev[0], ev[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct{ id, project, source, origin, event string }{
		{"mem_distilled", "pawly", "", "", "ev_d"},
		{"mem_compacted", "pawly", "", "", "ev_c"},
		{"mem_shared", "pawly", "repository", "", ""},
		{"mem_users", "*", "", "", ""},
		{"mem_chats", "*", "", "pawly", ""},
		{"mem_lead", "pawly", "", "", ""},
		{"mem_other_event", "pawly", "", "", "ev_x"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO memories (id, project, kind, title, content, importance, created_at, updated_at, source_event_id, source, origin)
			VALUES (?, ?, 'decision', 'A title', '', 3, 1, 1, NULLIF(?, ''), ?, ?)`, row.id, row.project, row.event, row.source, row.origin); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	for id, want := range map[string]string{
		"mem_distilled": "distilled", "mem_compacted": "distilled", "mem_shared": "agent",
		"mem_users": "user", "mem_chats": "lead", "mem_lead": "lead", "mem_other_event": "lead",
	} {
		var author string
		if err := st.DB().QueryRowContext(ctx, `SELECT author FROM memories WHERE id = ?`, id).Scan(&author); err != nil {
			t.Fatal(err)
		}
		if author != want {
			t.Errorf("%s is the %s's after the upgrade, want the %s's", id, author, want)
		}
	}
}
