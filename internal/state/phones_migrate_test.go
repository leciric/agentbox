package state

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A phone paired before a scope existed doesn't get it: one from before
// scopes, one with what pairing gave and one the user let merge can all still
// do just what they could, and none may create agents.
func TestPhonesPairedBeforeAgentsScopeDoNotGetIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	at := slices.IndexFunc(migrations, func(q string) bool { return strings.HasPrefix(q, "ALTER TABLE phones ADD COLUMN scopes") })
	if at < 0 {
		t.Fatal("no migration gives phones scopes")
	}
	run := func(qs ...string) {
		t.Helper()
		for _, q := range qs {
			if _, err := db.ExecContext(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	run(migrations[:at]...)
	run(`INSERT INTO phones (id, name, token_hash, created_at) VALUES ('old', 'Old', 'h1', 1)`)
	run(migrations[at])
	run(`INSERT INTO phones (id, name, token_hash, created_at, scopes) VALUES ('paired', 'Paired', 'h2', 2, 'read,chat,answer,todos')`,
		`INSERT INTO phones (id, name, token_hash, created_at, scopes) VALUES ('merger', 'Merger', 'h3', 3, 'read,chat,answer,todos,merge')`)
	run(migrations[at+1:]...)

	phones, err := (&Store{db: db}).Phones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range phones {
		got[p.ID] = strings.Join(p.Scopes, ",")
		if p.Can(PhoneScopeAgents) {
			t.Errorf("%s may create agents after the migration", p.ID)
		}
	}
	for id, want := range map[string]string{"old": "read,chat,answer", "paired": "read,chat,answer,todos", "merger": "read,chat,answer,todos,merge"} {
		if got[id] != want {
			t.Errorf("%s's scopes = %q, want %q", id, got[id], want)
		}
	}
}
