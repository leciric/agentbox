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

// The pull requests that add migrations, in the order they are in here.
const mainVersion = 438

var extraBlocks = map[string][]string{
	"1186": {`CREATE INDEX chat_items_by_position ON chat_items (project, agent, position)`},
	"1187": {`CREATE TABLE last_reads (
		kind  TEXT NOT NULL,
		owner TEXT NOT NULL,
		key   TEXT NOT NULL,
		at    INTEGER NOT NULL,
		size  INTEGER NOT NULL,
		data  BLOB NOT NULL,
		PRIMARY KEY (kind, owner, key)
	)`},
}

func schemaOf(t *testing.T, st *Store) string {
	t.Helper()
	rows, err := st.db.Query(`SELECT m.type || ' ' || m.name || ' ' || COALESCE((SELECT group_concat(c, ';') FROM (SELECT name || ',' || type || ',' || "notnull" || ',' || COALESCE(dflt_value, '') AS c FROM pragma_table_info(m.name) ORDER BY name)), '')
		FROM sqlite_master m WHERE m.name NOT LIKE 'sqlite_%' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func TestEveryMergeOrderMigrates(t *testing.T) {
	ctx := context.Background()
	saved := migrations
	t.Cleanup(func() { migrations = saved })
	base := slices.Clone(saved[:mainVersion])
	rest := saved[mainVersion:]
	blocks := map[string][]string{"1186": extraBlocks["1186"], "1187": extraBlocks["1187"], "1193": rest[:8], "1192": rest[8:17], "1199": rest[17:21], "1202": rest[21:]}
	if len(blocks["1202"]) != 1 || !strings.Contains(blocks["1192"][8], "archived_agents ADD COLUMN placement") || !strings.Contains(blocks["1199"][0], "fork_pulls") || !strings.Contains(blocks["1193"][0], "agent_events_by_agent") {
		t.Fatalf("the blocks aren't where they were: %d", len(rest))
	}
	dir := t.TempDir()
	old := filepath.Join(dir, "main.db")
	db, err := sql.Open("sqlite", "file:"+old)
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range base {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	for _, q := range []string{
		`INSERT INTO projects (name, root, created_at, placement) VALUES ('shop', '/shop', 1, 'pool:us')`,
		`INSERT INTO projects (name, root, created_at) VALUES ('web', '/web', 1)`,
		`INSERT INTO agents (project, name, instance, ai, autonomous, branch, base_ref, base_commit, worktree, status, created_at, placement)
		 VALUES ('shop', 'agent-01', 'i1', 'claude', 1, 'b', 'main', 'abc', '/w', 'ready', 1, 'pool:us')`,
		`INSERT INTO pool_projects (pool, project) VALUES ('us', 'shop'), ('eu', 'web')`,
		`INSERT INTO chat_items (project, agent, id, position, data) VALUES ('shop', 'agent-01', 'i1', 0, '{}')`,
		fmt.Sprintf("PRAGMA user_version = %d", mainVersion),
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = db.Close()
	names := []string{"1186", "1187", "1192", "1193", "1199", "1202"}
	want, wantPlaces, tried := "", "", 0
	var permute func(done, left []string)
	permute = func(done, left []string) {
		if len(left) > 0 {
			for i := range left {
				permute(append(slices.Clone(done), left[i]), append(slices.Clone(left[:i]), left[i+1:]...))
			}
			return
		}
		path := filepath.Join(dir, "state.db")
		copyFile(t, old, path)
		migrations = slices.Clone(base)
		for i, n := range done {
			migrations = append(migrations, blocks[n]...)
			// Half the orders stop at every merge, as nightlies do; the other
			// half jump from main to the end.
			if tried%2 == 1 && i < len(done)-1 {
				continue
			}
			st, err := OpenWith(path, Options{NoCopy: tried%60 != 0})
			if err != nil {
				t.Fatalf("%v at #%s: %v", done, n, err)
			}
			if i == len(done)-1 {
				if got := schemaOf(t, st); want == "" {
					want = got
				} else if got != want {
					t.Fatalf("%v ends in another schema", done)
				}
				a, err := st.Agent(ctx, "shop", "agent-01")
				if err != nil || a.Placement != "pool:us" || a.Untrusted != nil {
					t.Fatalf("%v: %+v, %v", done, a, err)
				}
				p, err := st.Project(ctx, "shop")
				got := fmt.Sprintf("%+v %v", p.Places, err)
				if wantPlaces == "" {
					wantPlaces = got
				} else if got != wantPlaces {
					t.Fatalf("%v: places %s, want %s", done, got, wantPlaces)
				}
				if err := st.ArchiveAgent(ctx, a, "task", ArchivedPR{}, a.CreatedAt); err != nil {
					t.Fatalf("%v: archiving: %v", done, err)
				}
				if past, err := st.queryArchived(ctx, `SELECT `+archivedSelect+` FROM archived_agents`); err != nil || len(past) != 1 || past[0].Placement != "pool:us" {
					t.Fatalf("%v: the past agent: %+v, %v", done, past, err)
				}
			}
			_ = st.Close()
		}
		tried++
		for _, f := range []string{path, path + "-wal", path + "-shm"} {
			removeQuiet(f)
		}
	}
	permute(nil, names)
	t.Logf("%d orders; %s", tried, wantPlaces)
}
