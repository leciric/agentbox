package state

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/trace"
)

// readSpans runs read on a store of 100 settings with a recorder installed,
// and returns the spans of reads it left, having checked that nothing of a
// query is in the file.
func readSpans(t *testing.T, read func(s *Store)) []trace.Span {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.db.Exec(`DELETE FROM settings`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM c WHERE n < 100)
		INSERT INTO settings (key, value) SELECT 'k' || n, n FROM c`); err != nil {
		t.Fatal(err)
	}
	rec, err := trace.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	trace.SetDefault(rec)
	defer trace.SetDefault(nil)
	read(s)
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, trace.SpansFile)); strings.Contains(string(b), "hunter2") || strings.Contains(string(b), "SELECT") {
		t.Errorf("the span file has a query or its arguments: %s", b)
	}
	all, err := trace.Read(dir, trace.SpansFile, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var reads []trace.Span
	for _, sp := range all {
		if strings.HasPrefix(sp.Name, "sqlite read ") {
			reads = append(reads, sp)
		}
	}
	return reads
}

// readSlowly reads up to stop settings, taking longer than SlowRead over the
// first.
func (s *Store) readSlowly(ctx context.Context, stop int) (n int, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT value FROM settings WHERE 'hunter2' = ?`, "hunter2")
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	for n < stop && rows.Next() {
		if n++; n == 1 {
			time.Sleep(trace.SlowRead + 5*time.Millisecond)
		}
	}
	return n, rows.Err()
}

// A slow read has a span that covers reading its rows, to the last one or to
// the close, named after who read and under the span it was part of.
func TestASlowReadHasASpan(t *testing.T) {
	var parent *trace.Live
	spans := readSpans(t, func(s *Store) {
		var ctx context.Context
		ctx, parent = trace.Start(context.Background(), "request")
		for stop, want := range map[int]int{1000: 100, 3: 3} {
			if n, err := s.readSlowly(ctx, stop); n != want || err != nil {
				t.Fatal(n, err)
			}
		}
		parent.End(nil)
	})
	if len(spans) != 2 {
		t.Fatalf("spans = %+v, want two", spans)
	}
	if spans[0].Attrs["rows"].(float64)+spans[1].Attrs["rows"].(float64) != 103 {
		t.Errorf("rows: %v and %v, want 100 and 3", spans[0].Attrs["rows"], spans[1].Attrs["rows"])
	}
	for _, sp := range spans {
		if sp.Name != "sqlite read state.(*Store).readSlowly" || sp.Error != "" || sp.Level != "" || sp.Parent == "" || len(sp.Attrs) != 2 {
			t.Errorf("span = %+v", sp)
		}
		if q, _ := sp.Attrs["queryMs"].(float64); q <= 0 || q >= sp.DurationMS || sp.DurationMS < trace.MS(trace.SlowRead) {
			t.Errorf("span took %v ms, %v ms of them the query: reading the rows wasn't counted", sp.DurationMS, q)
		}
	}
}

const slowQuery = `WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM c WHERE n < 1000000) SELECT max(n) || ? FROM c`

// slowRow reads a single row that takes SQLite a while to work out.
func (s *Store) slowRow(ctx context.Context) (v string, err error) {
	err = s.db.QueryRowContext(ctx, slowQuery, "hunter2").Scan(&v)
	return v, err
}

// slowStatement is slowRow with a prepared statement.
func (s *Store) slowStatement(ctx context.Context) (v string, err error) {
	st, err := s.db.PrepareContext(ctx, slowQuery)
	if err != nil {
		return "", err
	}
	defer func() { _ = st.Close() }()
	err = st.QueryRowContext(ctx, "hunter2").Scan(&v)
	return v, err
}

func TestSlowRowsStatementsAndCancelledReadsHaveSpans(t *testing.T) {
	spans := readSpans(t, func(s *Store) {
		if v, err := s.slowRow(context.Background()); err != nil || v != "1000000hunter2" {
			t.Fatal(v, err)
		}
		if v, err := s.slowStatement(context.Background()); err != nil || v != "1000000hunter2" {
			t.Fatal(v, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), trace.SlowRead+10*time.Millisecond)
		defer cancel()
		if _, err := s.slowRow(ctx); err == nil {
			t.Skip("this machine finished before the deadline")
		}
	})
	if len(spans) != 3 {
		t.Fatalf("spans = %+v, want three", spans)
	}
	for i, name := range []string{"slowRow", "slowStatement", "slowRow"} {
		if sp := spans[i]; sp.Name != "sqlite read state.(*Store)."+name || (sp.Error != "") != (i == 2) {
			t.Errorf("span %d = %+v", i, sp)
		}
	}
}

// Fast reads, a transaction's reads (its own span has them) and checkpoints
// have none.
func TestWhatHasNoReadSpan(t *testing.T) {
	ctx := context.Background()
	spans := readSpans(t, func(s *Store) {
		if _, err := s.Setting(ctx, "k1"); err != nil {
			t.Fatal(err)
		}
		tx, err := trace.BeginTx(ctx, s.db)
		if err != nil {
			t.Fatal(err)
		}
		var v string
		if err := tx.QueryRowContext(ctx, slowQuery, "hunter2").Scan(&v); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		rows, err := s.db.QueryContext(ctx, checkpointPragma+"(PASSIVE)")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(trace.SlowRead + 5*time.Millisecond)
		_ = rows.Close()
	})
	if len(spans) != 0 {
		t.Errorf("spans = %+v", spans)
	}
}
