package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"modernc.org/sqlite"

	"agentbox/internal/api"
	"agentbox/internal/trace"
)

// The copy of state.db made before a migration that changes what's in it.
//
// A migration that fails rolls back whole (migrate), so the copy is for one
// that succeeds and does the wrong thing, or for going back to the AgentBox
// from before it. It sits beside the database as state.db.copy-v<N>, N being
// the schema version it's at, and only the newest is kept.
//
// It is made while holding the database's write lock, in the transaction that
// then migrates: nothing is written between the two, so the copy is exactly
// what was migrated, and a second process opening the database waits, then
// finds it migrated (beginMigration). It is SQLite's online backup, the same
// file page for page, rather than VACUUM INTO, which rebuilds every table and
// index into another one.
//
// When it can't be made, for want of room or any other reason, the migration
// goes ahead without it. Refusing would lock the user out of AgentBox over a
// precaution, on the very disk they'd use AgentBox to clear. It's logged, and
// kept in SettingUncopiedMigration for the app to say until they dismiss it.

// onlyAdds matches a migration that is one statement adding a table, a column
// or an index, which leaves every row as it was.
var onlyAdds = regexp.MustCompile(`(?is)^\s*(CREATE\s+(UNIQUE\s+)?INDEX|CREATE\s+(VIRTUAL\s+)?TABLE|ALTER\s+TABLE\s+\w+\s+ADD\s+COLUMN)\b[^;]*;?\s*$`)

// onlyTrigger matches a migration that is one statement adding a trigger. A
// trigger runs on later writes, not on the rows there are. Its body holds
// statements of its own, so what follows the first END is what tells one
// trigger from one with something after it (addsTrigger).
var (
	onlyTrigger = regexp.MustCompile(`(?is)^\s*CREATE\s+TRIGGER\b.*\bEND\s*;?\s*$`)
	ends        = regexp.MustCompile(`(?i)\bEND\b`)
)

func addsTrigger(migration string) bool {
	return onlyTrigger.MatchString(migration) && len(ends.FindAllString(migration, 2)) == 1
}

// changesData reports whether the database is copied before a migration: any
// that isn't known only to add. One that updates, deletes, drops or rebuilds
// is, and so is whatever nobody thought about, such as several statements in
// one. TestMigrationsThatCopy lists them all.
func changesData(migration string) bool {
	return !onlyAdds.MatchString(migration) && !addsTrigger(migration)
}

const (
	// copySuffix, and the schema version, follow the database's name in its
	// copy's.
	copySuffix = ".copy-v"
	// copyingSuffix follows it in the name of a copy still being made. Only
	// whoever holds the write lock makes one, so one found under that lock is
	// a crash's.
	copyingSuffix = ".copying"
	// copySpare is what must be left free beside the copy and the migration.
	copySpare = 256 << 20
	// copyStep is how many pages are copied at a time: 32 MiB of them.
	copyStep = 8192
	// migrateWait is how long to wait for another process that's migrating
	// the database.
	migrateWait = 10 * time.Minute
)

// waitingNote is how long it waits before the log says it does; a test
// shortens it.
var waitingNote = 2 * time.Second

// UncopiedMigration is the last one, or nil when the last migration to change
// existing data had its copy.
func (s *Store) UncopiedMigration(ctx context.Context) (*api.UncopiedMigration, error) {
	v, err := s.Setting(ctx, SettingUncopiedMigration)
	if err != nil || v == "" {
		return nil, err
	}
	var u api.UncopiedMigration
	if err := json.Unmarshal([]byte(v), &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// beginMigration takes the write lock, waiting for a process that's copying
// and migrating the database already, for longer than an ordinary write does
// (retryBusy): there's no opening the database until it's done.
func (s *Store) beginMigration(ctx context.Context, opts Options) (*trace.Tx, error) {
	note := time.AfterFunc(waitingNote, func() {
		opts.logf("state.db: waiting for another process that's using it, probably another AgentBox daemon updating it")
	})
	defer note.Stop()
	for start := time.Now(); ; {
		tx, err := trace.BeginTx(ctx, s.db)
		if !isBusy(err) || time.Since(start) > migrateWait {
			return tx, err
		}
	}
}

// copyFirst copies the database at path before tx, which holds its write lock,
// migrates it from version. It returns why it couldn't, having logged it.
func (s *Store) copyFirst(ctx context.Context, tx *trace.Tx, path string, version int, opts Options) error {
	start := time.Now()
	to, size, err := s.copyTo(ctx, tx, path, version, opts)
	if err != nil {
		opts.logf("state.db: WARNING: updating it from schema version %d without a copy: %v", version, err)
		return err
	}
	opts.logf("state.db: copied to %s (%s) in %s", to, megabytes(size), time.Since(start).Round(time.Millisecond))
	return nil
}

func (s *Store) copyTo(ctx context.Context, tx *trace.Tx, path string, version int, opts Options) (to string, size int64, err error) {
	partial := path + copyingSuffix
	removePartial := func() {
		for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
			_ = os.Remove(partial + suffix)
		}
	}
	removePartial() // before measuring: a crash's takes room
	var pages, pageSize int64
	if err := tx.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		return "", 0, err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return "", 0, err
	}
	size = pages * pageSize
	if err := roomFor(filepath.Dir(path), size, opts.freeSpace); err != nil {
		return "", 0, err
	}
	opts.logf("state.db: copying it (%s) before an update that changes what's in it", megabytes(size))
	opts.starting("Copying AgentBox's database (" + megabytes(size) + ") before updating it")

	defer func() {
		if err != nil {
			removePartial()
		}
	}()
	// Made here, so that it's nobody else's to read from its first byte.
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	if err := s.backup(ctx, partial); err != nil {
		return "", 0, err
	}
	if err := f.Sync(); err != nil {
		return "", 0, err
	}
	if err := checkCopy(ctx, partial, version, size); err != nil {
		return "", 0, err
	}
	to = fmt.Sprintf("%s%s%d", path, copySuffix, version)
	if err := os.Rename(partial, to); err != nil {
		return "", 0, err
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return "", 0, err
	}
	// Only now that the new one is whole, and on the disk.
	removeCopies(path, to, opts)
	return to, size, nil
}

// roomFor says why there isn't room in dir for a copy of size bytes. The
// migration may write as much again to the write-ahead log, when it rebuilds a
// large table, and the copy must not be what makes it run out.
func roomFor(dir string, size int64, freeSpace func(string) (int64, error)) error {
	free, err := freeSpace(dir)
	if err != nil {
		return fmt.Errorf("measuring the free space in %s: %w", dir, err)
	}
	if need := 2*size + copySpare; free < need {
		return fmt.Errorf("%s has %s free, and copying it safely takes %s", dir, megabytes(free), megabytes(need))
	}
	return nil
}

// backup copies the database into the file at to, which is empty, on a
// connection of its own: it reads what was last committed, which stays so
// while the caller holds the write lock.
func (s *Store) backup(ctx context.Context, to string) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	return conn.Raw(func(driverConn any) (err error) {
		// SQLite's own connection, under the gate that the caller holds.
		c, ok := driverConn.(*gatedConn).conn.(interface {
			NewBackup(dst string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the SQLite driver makes no backups")
		}
		// No journal and no syncs of SQLite's own: a copy cut short is thrown
		// away, and a whole one is synced before it gets its name.
		b, err := c.NewBackup("file:" + to + "?_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)")
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, b.Finish()) }()
		for more := true; more; {
			if err := ctx.Err(); err != nil {
				return err
			}
			if more, err = b.Step(copyStep); err != nil {
				return err
			}
		}
		return nil
	})
}

// checkCopy makes sure a finished copy is all there and opens as a database at
// version. immutable keeps SQLite from making files beside it.
func checkCopy(ctx context.Context, path string, version int, size int64) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() != size {
		return fmt.Errorf("the copy is %d bytes, not the %d there are", info.Size(), size)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var got int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&got); err != nil {
		return fmt.Errorf("reading the copy: %w", err)
	}
	if got != version {
		return fmt.Errorf("the copy is at schema version %d, not %d", got, version)
	}
	return nil
}

// removeCopies removes the database's copies but keep.
func removeCopies(path, keep string, opts Options) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		opts.logf("state.db: looking for older copies: %v", err)
		return
	}
	for _, e := range entries {
		version, ok := strings.CutPrefix(e.Name(), filepath.Base(path)+copySuffix)
		if !ok || version == "" || strings.Trim(version, "0123456789") != "" || e.Name() == filepath.Base(keep) {
			continue
		}
		if err := os.Remove(filepath.Join(filepath.Dir(path), e.Name())); err != nil {
			opts.logf("state.db: removing the older copy: %v", err)
		}
	}
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

// noteCopy keeps, in the migration's own transaction, that it had no copy and
// why, or forgets the last one that hadn't.
func noteCopy(ctx context.Context, tx *trace.Tx, failed error) error {
	if failed == nil {
		// Emptied, not deleted: moving to a VM compares how many settings
		// there were (Compare).
		_, err := tx.ExecContext(ctx, `UPDATE settings SET value = '' WHERE key = ?`, SettingUncopiedMigration)
		return err
	}
	v, err := json.Marshal(api.UncopiedMigration{At: time.Now().UTC(), Reason: failed.Error()})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, SettingUncopiedMigration, string(v))
	return err
}

func megabytes(n int64) string {
	if n < 10<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d MB", n>>20)
}
