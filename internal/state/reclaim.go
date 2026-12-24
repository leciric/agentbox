package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Giving disk space back.
//
// SQLite keeps the pages that deleting and packing free, and uses them again:
// the file never shrinks by itself. A database made since this was written has
// auto_vacuum on, and GiveBackSpace cuts its free pages off the end of the
// file, a few at a time. One from before can't do that until it is rebuilt
// whole, by VACUUM, which also closes the gaps inside pages. That holds the
// write lock from beginning to end and needs room for two more copies, so it
// is only ever done when the user asks (Reclaim).

// giveBackPages is how many pages GiveBackSpace moves at a time, a few
// milliseconds of the write lock, and keepPages how many free ones it leaves
// for what is written next.
const (
	giveBackPages = 256
	keepPages     = 2560
)

// GiveBackSpace gives the database's free pages back to the disk, if it is one
// that can, calling pause between steps as PackChat does. It returns how many
// bytes the file will be shorter by, once the WAL is checkpointed.
func (s *Store) GiveBackSpace(ctx context.Context, pause func(took time.Duration) error) (int64, error) {
	var mode int
	if err := s.db.QueryRowContext(ctx, "PRAGMA auto_vacuum").Scan(&mode); err != nil || mode != autoVacuumIncremental {
		return 0, err
	}
	var given int64
	for was := (Space{}); ; {
		now, err := s.Space(ctx)
		if err != nil {
			return given, err
		}
		given += max(0, was.Bytes-now.Bytes)
		was = now
		if now.Free < (keepPages+giveBackPages)*now.page {
			return given, nil
		}
		start := time.Now()
		if _, err := s.db.ExecContext(ctx, fmt.Sprintf("PRAGMA incremental_vacuum(%d)", giveBackPages)); err != nil {
			return given, err
		}
		if err := pause(time.Since(start)); err != nil {
			return given, err
		}
	}
}

const autoVacuumIncremental = 2

// Space is how much of the disk the database takes, and what Reclaim would
// give back.
type Space struct {
	Bytes int64 // the database's size
	Free  int64 // of it, in free pages: at least what Reclaim gives back
	// Needed is the free disk space Reclaim needs while it runs, and
	// Available what there is.
	Needed, Available int64
	// Itself says the database gives space back by itself, so that Reclaim is
	// only for the gaps inside pages.
	Itself bool

	page int64 // a page's size
}

// Space measures the database, without reading through it.
func (s *Store) Space(ctx context.Context) (Space, error) {
	var pages, free, size int64
	var mode int
	for q, to := range map[string]any{"page_count": &pages, "freelist_count": &free, "page_size": &size, "auto_vacuum": &mode} {
		if err := s.db.QueryRowContext(ctx, "PRAGMA "+q).Scan(to); err != nil {
			return Space{}, err
		}
	}
	available, err := s.freeSpace(filepath.Dir(s.path))
	if err != nil {
		return Space{}, fmt.Errorf("measuring the free space beside the database: %w", err)
	}
	return Space{
		Bytes: pages * size, Free: free * size,
		// The rebuilt database is written to a temporary file, then to the
		// WAL, and only then over the old one.
		Needed: 2*(pages-free)*size + copySpare, Available: available,
		Itself: mode == autoVacuumIncremental, page: size,
	}, nil
}

// ErrReclaiming is Reclaim asked for while it runs.
var ErrReclaiming = errors.New("AgentBox's database is being rebuilt already")

// Reclaiming says whether Reclaim is running.
func (s *Store) Reclaiming() bool { return s.reclaiming.Load() }

// NoRoomError is Reclaim without the disk space it needs.
type NoRoomError struct{ Space }

func (e NoRoomError) Error() string {
	return fmt.Sprintf("rebuilding AgentBox's database takes %s of free disk space for a while, and there are %s", megabytes(e.Needed), megabytes(e.Available))
}

// Reclaim rebuilds the database without its free pages and the gaps in the
// others, and makes it one that gives space back by itself. It returns its
// size before and after.
//
// Until it ends every write waits, and reads go on: they see the database as
// it was. It is all or nothing: one that fails, or that the daemon's end cuts
// short, leaves the database as it was.
func (s *Store) Reclaim(ctx context.Context) (before, after int64, err error) {
	if !s.reclaiming.CompareAndSwap(false, true) {
		return 0, 0, ErrReclaiming
	}
	defer s.reclaiming.Store(false)

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = conn.Close() }()
	// The gate, for all of it: the rowids are compared from before the
	// rebuild to after it.
	var h *hold
	if err := conn.Raw(func(driverConn any) (err error) {
		c := driverConn.(*gatedConn)
		if h, err = c.gate.acquire(ctx); err == nil {
			c.tx = h
			c.gate.rebuilding.Store(true)
		}
		return err
	}); err != nil {
		return 0, 0, err
	}
	defer func() {
		_ = conn.Raw(func(driverConn any) error {
			c := driverConn.(*gatedConn)
			c.gate.rebuilding.Store(false)
			c.tx = nil
			h.release()
			return nil
		})
	}()

	space, err := s.Space(ctx)
	if err != nil {
		return 0, 0, err
	}
	if space.Available < space.Needed {
		return 0, 0, NoRoomError{space}
	}
	rowids, err := contentRowids(ctx, conn)
	if err != nil {
		return 0, 0, err
	}
	// SQLite's own choice for its temporary file can be a tmpfs, which is
	// memory. The pragma is the whole process's, so it is put back.
	dir := strings.ReplaceAll(filepath.Dir(s.path), "'", "''")
	if _, err := conn.ExecContext(ctx, "PRAGMA temp_store_directory = '"+dir+"'"); err != nil {
		return 0, 0, err
	}
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA temp_store_directory = ''") }()
	if _, err := conn.ExecContext(ctx, "PRAGMA auto_vacuum = incremental"); err != nil {
		return 0, 0, err
	}
	if err := retryBusy(ctx, func() error { _, err := conn.ExecContext(ctx, "VACUUM"); return err }); err != nil {
		return 0, 0, fmt.Errorf("rebuilding the database: %w", err)
	}
	// Done, whatever becomes of ctx now.
	ctx = context.WithoutCancel(ctx)
	kept, err := contentRowids(ctx, conn)
	if err != nil {
		return 0, 0, err
	}
	for table, was := range rowids {
		if kept[table] == was {
			continue
		}
		s.gate.log("sqlite: rebuilding %s's search index: the rows it points at were renumbered", table)
		for _, q := range reindex(table) {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return 0, 0, fmt.Errorf("rebuilding %s's search index: %w", table, err)
			}
		}
	}
	// The new database is in the WAL: this puts it over the old one, and cuts
	// the file. With a reader in the way it is the background checkpoints
	// that finish.
	var a, b, c int
	_ = conn.QueryRowContext(ctx, checkpointPragma+`(TRUNCATE)`).Scan(&a, &b, &c)
	now, err := s.Space(ctx)
	return space.Bytes, now.Bytes, err
}

// searchedTables are the tables with a search index that points at their rows
// by rowid, and the index of each.
var searchedTables = map[string]string{
	"chat_items": "chat_items_fts", "memories": "memories_fts", "events": "events_fts", "agent_reports": "reports_fts",
}

// reindex makes a table's search index again. chat_items' leaves out what
// isn't searched, as its triggers do, where FTS5's own rebuild would put a row
// in for each item.
func reindex(table string) []string {
	if table == "chat_items" {
		return []string{
			`INSERT INTO chat_items_fts (chat_items_fts) VALUES ('delete-all')`,
			`INSERT INTO chat_items_fts (rowid, search_text) SELECT rowid, search_text FROM chat_items WHERE search_text IS NOT NULL`,
		}
	}
	index := searchedTables[table]
	return []string{`INSERT INTO ` + index + ` (` + index + `) VALUES ('rebuild')`}
}

// contentRowids is a checksum of each of searchedTables' ids and rowids, which
// renumbering the rows changes. VACUUM may renumber the rows of a table
// without an INTEGER PRIMARY KEY, which these are. It doesn't, as SQLite
// stands, for one with an index, but its documentation promises nothing.
func contentRowids(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (map[string]string, error) {
	out := map[string]string{}
	for table := range searchedTables {
		var sum string
		// Integer arithmetic, kept small enough to never overflow.
		if err := q.QueryRowContext(ctx, `SELECT count(*) || ':' || coalesce(sum((rowid % 1000003) * (unicode(id) + 31 * unicode(substr(id, -1)) + 1)), 0) || ':' || coalesce(max(rowid), 0) FROM `+table).Scan(&sum); err != nil {
			return nil, fmt.Errorf("reading %s's rows: %w", table, err)
		}
		out[table] = sum
	}
	return out, nil
}
