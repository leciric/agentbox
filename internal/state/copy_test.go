package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every migration that has the database copied first (changesData), by its
// number. A migration you append that only adds a table, a column, an index or a
// trigger needs nothing here. Any other is copied for by default, and fails this test
// until its number is on the list: the copy takes the daemon some seconds and
// as much disk as the database, once, on every user's machine, so check that
// it is needed, and write one that isn't as statements of their own.
func TestMigrationsThatCopy(t *testing.T) {
	want := []int{
		79, 81, 87, 89, 90, 91, 92, 96, 98, 99, 100, 107, 108, 113, 123,
		141, 145, 146, 147, 148, 149, 150, 151, 152, 153,
		190, 191, 193, 209, 220, 226, 229, 232, 234, 235, 259, 270, 294, 295, 316, 323, 331, 333, 368,
		376, 377, 378, 379, 380, 381, 382, 383, 384, 385, 386, 388, 391, 392, 393, 394, 397, 406, 412, 454, 455, 466,
	}
	var got []int
	for i, m := range migrations {
		if changesData(m) {
			got = append(got, i+1)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("migrations that copy the database first:\n got %v\nwant %v", got, want)
	}
}

func TestChangesData(t *testing.T) {
	for m, want := range map[string]bool{
		"CREATE TABLE a (x INTEGER)":                                  false,
		"\n\tcreate table IF NOT EXISTS a (x INTEGER);\n":             false,
		"CREATE UNIQUE INDEX a_x ON a (x)":                            false,
		"CREATE VIRTUAL TABLE f USING fts5(x)":                        false,
		"ALTER TABLE a ADD COLUMN y TEXT NOT NULL DEFAULT ''":         false,
		"ALTER TABLE a DROP COLUMN y":                                 true,
		"ALTER TABLE a RENAME TO b":                                   true,
		"UPDATE a SET x = 1":                                          true,
		"DELETE FROM a":                                               true,
		"DROP TABLE a":                                                true,
		"INSERT INTO b SELECT * FROM a":                               true,
		"CREATE TABLE b (x INTEGER); INSERT INTO b SELECT x FROM a":   true,
		"ALTER TABLE a ADD COLUMN y TEXT; UPDATE a SET y = x":         true,
		"WITH old AS (SELECT 1) DELETE FROM a":                        true,
		"-- a comment nobody taught it\nCREATE TABLE b (x INTEGER)\n": true,
		"CREATE TRIGGER t AFTER DELETE ON a BEGIN DELETE FROM b; END": false,
		"CREATE TRIGGER t AFTER DELETE ON a BEGIN DELETE FROM b; END; DELETE FROM a; CREATE TRIGGER u AFTER DELETE ON a BEGIN DELETE FROM b; END": true,
		"CREATE TRIGGER t AFTER DELETE ON a BEGIN DELETE FROM b; END; DELETE FROM a":                                                              true,
		"": true,
	} {
		if got := changesData(m); got != want {
			t.Errorf("changesData(%q) = %v, want %v", m, got, want)
		}
	}
}

// migrateWith appends migrations for the rest of the test.
func migrateWith(t *testing.T, more ...string) {
	t.Helper()
	saved := migrations
	t.Cleanup(func() { migrations = saved })
	migrations = append(slices.Clone(saved), more...)
}

const changing = `UPDATE settings SET value = 'after' WHERE key = 'probe'`

// oldDB is a database at the current version, with a setting changing changes.
func oldDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := OpenWith(path, Options{Logf: failOnCopy(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(context.Background(), "probe", "before"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func failOnCopy(t *testing.T) func(string, ...any) {
	return func(format string, args ...any) {
		if line := fmt.Sprintf(format, args...); strings.Contains(line, "cop") {
			t.Errorf("a copy was made, or tried: %s", line)
		}
	}
}

// probe is the setting in the database at path, and its schema version.
func probe(t *testing.T, path string) (string, int) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var value, integrity string
	var version int
	if err := db.QueryRow(`SELECT value FROM settings WHERE key = 'probe'`).Scan(&value); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("%s: integrity_check: %q, %v", path, integrity, err)
	}
	return value, version
}

// besides is what's in the database's directory but its own files.
func besides(t *testing.T, path string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !slices.Contains([]string{"state.db", "state.db-wal", "state.db-shm"}, e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestCopiesBeforeAMigrationThatChangesData(t *testing.T) {
	path := oldDB(t)
	version := len(migrations)
	name := fmt.Sprintf("state.db.copy-v%d", version)
	// An older copy, a crash's partial one, and a file that's neither's.
	for _, f := range []string{"state.db.copy-v7", "state.db.copying", "state.db.copying-journal", "state.db.copy-vault"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), f), []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// What was committed but is still only in the write-ahead log is copied too.
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`UPDATE settings SET value = 'just before' WHERE key = 'probe'`); err != nil {
		t.Fatal(err)
	}

	migrateWith(t, `CREATE TABLE copy_probe (x INTEGER)`, changing)
	var log, starting []string
	s, err := OpenWith(path, Options{
		Logf:     func(format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) },
		Starting: func(what string) { starting = append(starting, what) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if u, err := s.UncopiedMigration(context.Background()); u != nil || err != nil {
		t.Errorf("UncopiedMigration = %+v, %v, want none", u, err)
	}
	if got := besides(t, path); !slices.Equal(got, []string{name, "state.db.copy-vault"}) {
		t.Fatalf("beside the database: %q (log %q)", got, log)
	}
	if value, v := probe(t, path); value != "after" || v != version+2 {
		t.Errorf("the database has %q at version %d", value, v)
	}
	copied := filepath.Join(filepath.Dir(path), name)
	if info, err := os.Stat(copied); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the copy's mode: %v, %v", info.Mode(), err)
	}
	if value, v := probe(t, copied); value != "just before" || v != version {
		t.Errorf("the copy has %q at version %d, want it as it was at %d", value, v, version)
	}
	if len(log) != 3 || !strings.Contains(log[1], copied) {
		t.Errorf("log = %q", log)
	}
	if len(starting) != 2 || !strings.HasPrefix(starting[0], "Copying AgentBox's database (") {
		t.Errorf("starting = %q", starting)
	}
}

func TestNoCopyWhenAMigrationOnlyAdds(t *testing.T) {
	path := oldDB(t)
	migrateWith(t, `CREATE TABLE copy_probe (x INTEGER)`, `ALTER TABLE copy_probe ADD COLUMN y INTEGER`)
	s, err := OpenWith(path, Options{Logf: failOnCopy(t)})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if got := besides(t, path); got != nil {
		t.Errorf("beside the database: %q", got)
	}
}

// Without room for a copy the database is migrated all the same, the older
// copy stays, and the store says so until a later migration has its copy.
func TestMigratesWithoutACopyAndSaysSo(t *testing.T) {
	ctx := context.Background()
	path := oldDB(t)
	older := filepath.Join(filepath.Dir(path), "state.db.copy-v7")
	if err := os.WriteFile(older, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	migrateWith(t, changing)
	var log []string
	s, err := OpenWith(path, Options{
		Logf: func(format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) },
		free: func(string) (int64, error) { return 100 << 20, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.UncopiedMigration(ctx)
	if err != nil || u == nil || !strings.Contains(u.Reason, "100 MB free") || time.Since(u.At) > time.Minute {
		t.Errorf("UncopiedMigration = %+v, %v", u, err)
	}
	_ = s.Close()
	if value, _ := probe(t, path); value != "after" {
		t.Errorf("the database has %q: it wasn't migrated", value)
	}
	if got := besides(t, path); !slices.Equal(got, []string{"state.db.copy-v7"}) {
		t.Errorf("beside the database: %q", got)
	}
	if !strings.Contains(strings.Join(log, "\n"), "WARNING: updating it") {
		t.Errorf("log = %q", log)
	}

	migrateWith(t, changing)
	s, err = OpenWith(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if u, err := s.UncopiedMigration(ctx); u != nil || err != nil {
		t.Errorf("after a copied migration, UncopiedMigration = %+v, %v", u, err)
	}
}

// A copy that fails part of the way leaves nothing behind.
func TestAFailedCopyLeavesNothing(t *testing.T) {
	path := oldDB(t)
	// The copy's name is taken by a directory, so the rename fails.
	name := fmt.Sprintf("state.db.copy-v%d", len(migrations))
	if err := os.MkdirAll(filepath.Join(filepath.Dir(path), name, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	migrateWith(t, changing)
	s, err := OpenWith(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if u, err := s.UncopiedMigration(context.Background()); err != nil || u == nil {
		t.Errorf("UncopiedMigration = %+v, %v, want the rename's failure", u, err)
	}
	if got := besides(t, path); !slices.Equal(got, []string{name}) {
		t.Errorf("beside the database: %q", got)
	}
}

func TestRoomFor(t *testing.T) {
	free := func(n int64) func(string) (int64, error) { return func(string) (int64, error) { return n, nil } }
	const gb = 1 << 30
	if err := roomFor("/x", gb, free(2*gb+copySpare)); err != nil {
		t.Error(err)
	}
	if err := roomFor("/x", gb, free(2*gb+copySpare-1)); err == nil {
		t.Error("a copy that leaves no room for the migration was let through")
	}
	failed := errors.New("no such disk")
	if err := roomFor("/x", 1, func(string) (int64, error) { return 0, failed }); !errors.Is(err, failed) {
		t.Errorf("err = %v", err)
	}
}

// Several openings at once make one copy between them, of the database as it
// was, and all of them get it migrated. The first is held up while it has the
// lock well past writeRetry, as a copy of a large database would hold it.
func TestOpeningAtOnceCopiesOnce(t *testing.T) {
	oldBusy, oldRetry, oldNote := busyTimeout, writeRetry, waitingNote
	t.Cleanup(func() { busyTimeout, writeRetry, waitingNote = oldBusy, oldRetry, oldNote })
	busyTimeout, writeRetry, waitingNote = 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	path := oldDB(t)
	version := len(migrations)
	migrateWith(t, changing)
	var mu sync.Mutex
	copies, waited := 0, 0
	var hold sync.Once
	opts := Options{
		Logf: func(format string, args ...any) {
			line := fmt.Sprintf(format, args...)
			mu.Lock()
			defer mu.Unlock()
			if strings.Contains(line, "copied to") {
				copies++
			}
			if strings.Contains(line, "waiting for another process") {
				waited++
			}
		},
		Starting: func(string) { hold.Do(func() { time.Sleep(600 * time.Millisecond) }) },
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			s, err := OpenWith(path, opts)
			if err != nil {
				t.Error(err)
				return
			}
			_ = s.Close()
		})
	}
	wg.Wait()
	if copies != 1 || waited == 0 {
		t.Errorf("%d copies made, and %d openings waited, want 1 and some", copies, waited)
	}
	copied := fmt.Sprintf("state.db.copy-v%d", version)
	if got := besides(t, path); !slices.Equal(got, []string{copied}) {
		t.Errorf("beside the database: %q", got)
	}
	if value, v := probe(t, filepath.Join(filepath.Dir(path), copied)); value != "before" || v != version {
		t.Errorf("the copy has %q at version %d", value, v)
	}
}
