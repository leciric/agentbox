package state

import (
	"context"
	"path/filepath"
	"testing"
)

// Three computers: A writes, B pulls from A, then A is off and C catches up
// from B alone, getting A's latest version of each record, its tombstones
// included, and nothing twice.
func TestSyncCatchesUpThroughAnotherComputer(t *testing.T) {
	ctx := context.Background()
	open := func(name string) *Store {
		s, err := Open(filepath.Join(t.TempDir(), name+".db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	a, b, c := open("a"), open("b"), open("c")
	const id = "sync_1"
	write := func(kind, key, body string, deleted bool) {
		t.Helper()
		seq, err := a.NextSyncSeq(ctx, id, "A")
		if err != nil {
			t.Fatal(err)
		}
		if err := a.PutSyncRecords(ctx, []SyncRecord{{SyncID: id, Owner: "A", Kind: kind, Key: key, Seq: seq, Body: []byte(body), Deleted: deleted}}); err != nil {
			t.Fatal(err)
		}
	}
	// pull copies what from has past to's vector, a page at a time.
	pull := func(from, to *Store, limit int) {
		t.Helper()
		for {
			have, err := to.SyncVector(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			recs, more, err := from.SyncRecordsAfter(ctx, id, have, limit, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			if err := to.PutSyncRecords(ctx, recs); err != nil {
				t.Fatal(err)
			}
			if !more {
				return
			}
		}
	}
	write("notes", "", "v1", false)
	write("agent", "ag1", "working", false)
	write("agent", "ag2", "x", false)
	pull(a, b, 2)
	write("notes", "", "v2", false)
	write("agent", "ag2", "", true)
	pull(a, b, 1)
	// A is off now: C has nothing and asks B.
	pull(b, c, 1)
	got := func(s *Store, kind, key string) SyncRecord {
		r, err := s.SyncRecord(ctx, id, "A", kind, key)
		if err != nil {
			t.Fatalf("%s %s: %v", kind, key, err)
		}
		return r
	}
	if r := got(c, "notes", ""); string(r.Body) != "v2" || r.Seq != 4 {
		t.Fatalf("C's notes: %q at %d", r.Body, r.Seq)
	}
	if r := got(c, "agent", "ag2"); !r.Deleted {
		t.Fatal("C missed ag2's tombstone")
	}
	if r := got(c, "agent", "ag1"); string(r.Body) != "working" {
		t.Fatalf("C's ag1: %q", r.Body)
	}
	v, _ := c.SyncVector(ctx, id)
	if v["A"] != 5 {
		t.Fatalf("C's vector: %v", v)
	}
	// An older version never replaces a newer one.
	if err := c.PutSyncRecords(ctx, []SyncRecord{{SyncID: id, Owner: "A", Kind: "notes", Seq: 1, Body: []byte("v1")}}); err != nil {
		t.Fatal(err)
	}
	if r := got(c, "notes", ""); string(r.Body) != "v2" {
		t.Fatalf("an old version won: %q", r.Body)
	}
	if recs, more, _ := b.SyncRecordsAfter(ctx, id, v, 10, 1<<20); len(recs) != 0 || more {
		t.Fatalf("B had more for C: %d %v", len(recs), more)
	}
}
