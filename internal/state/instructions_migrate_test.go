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

// The lead's "Agent preference:" memories, written before instructions had
// a kind of their own, become instructions on upgrade; nothing else changes.
func TestAgentPreferencesBecomeInstructionsOnUpgrade(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "SET kind = 'instruction'") })
	if at < 0 {
		t.Fatal("no migration sets the instruction kind")
	}
	for i, m := range migrations[:at] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", at)); err != nil {
		t.Fatal(err)
	}
	for _, row := range [][]string{
		{"mem_1", "*", "decision", "Agent preference: one agent at a time"},
		{"mem_2", "pawly", "decision", "Agent preference: Sonnet for small fixes"},
		{"mem_3", "pawly", "decision", "Postgres over SQLite"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO memories (id, project, kind, title, content, importance, created_at, updated_at)
			VALUES (?, ?, ?, ?, '', 4, 1, 1)`, row[0], row[1], row[2], row[3]); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	for id, want := range map[string]string{"mem_1": "instruction", "mem_2": "instruction", "mem_3": "decision"} {
		var kind string
		if err := st.DB().QueryRowContext(ctx, `SELECT kind FROM memories WHERE id = ?`, id).Scan(&kind); err != nil {
			t.Fatal(err)
		}
		if kind != want {
			t.Errorf("%s is a %s after the upgrade, want %s", id, kind, want)
		}
	}
}
