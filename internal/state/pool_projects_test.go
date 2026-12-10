package state

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A pool serves no project until it is chosen, so the migration that brings
// the lists in gives each pool the projects already placed on it, and those
// with an agent on it, and no other.
func TestPoolProjectsMigrationKeepsWhatIsPlaced(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	at := slices.IndexFunc(migrations, func(q string) bool { return strings.HasPrefix(q, "CREATE TABLE pool_projects") })
	if at < 0 {
		t.Fatal("no migration creates pool_projects")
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
	run(`INSERT INTO projects (name, root, created_at, placement) VALUES ('app', '/a', 0, 'pool:aks'), ('web', '/w', 0, ''), ('cli', '/c', 0, '')`,
		`INSERT INTO agents (project, name, instance, ai, autonomous, branch, base_ref, base_commit, worktree, status, created_at, placement)
			VALUES ('web', 'agent-01', 'i1', 'claude', 0, 'b1', 'main', 'c', '/w1', 'ready', 0, 'pool:gke'),
			       ('cli', 'agent-02', 'i2', 'claude', 0, 'b2', 'main', 'c', '/w2', 'ready', 0, '')`)
	run(migrations[at:]...)

	st := &Store{db: db}
	got, err := st.PoolProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string][]string{"aks": {"app"}, "gke": {"web"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("pool projects after the migration = %v, want %v", got, want)
	}
	if ok, _ := st.PoolAllows(ctx, "aks", "cli"); ok {
		t.Error("a pool serves a project nothing placed on it")
	}
	if err := st.SetPoolProjects(ctx, "aks", []string{"web", "cli", "web"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.PoolProjects(ctx); !slices.Equal(got["aks"], []string{"cli", "web"}) {
		t.Errorf("after SetPoolProjects: %v", got)
	}
}
