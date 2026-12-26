package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// oldStore is a store on a database as they were made before auto_vacuum.
func oldStore(t *testing.T, opts Options) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "it's here", "state.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE x (y); DROP TABLE x`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	opts.NoCopy = true
	s, err := OpenWith(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// fill gives s chats, and deletes most of what it wrote.
func fill(t *testing.T, s *Store) []ChatItem {
	t.Helper()
	ctx := context.Background()
	if err := s.AddProject(ctx, Project{Name: "shop", Root: "/src/shop"}); err != nil {
		t.Fatal(err)
	}
	items := pastItems(t)
	pastAgent(t, s, "agent-01", items)
	var many []map[string]any
	for i := range 6000 {
		many = append(many, map[string]any{"id": fmt.Sprint("m", i), "kind": "tool", "tool": map[string]any{"title": "x", "status": "completed", "output": long(i)}})
	}
	if err := s.SaveChatItems(ctx, "shop", "live", chatRows(t, many...)); err != nil {
		t.Fatal(err)
	}
	pastAgent(t, s, "agent-02", items)
	if err := s.TruncateChatItems(ctx, "shop", "live", 10); err != nil {
		t.Fatal(err)
	}
	return items
}

func TestReclaimRebuildsAnOldDatabase(t *testing.T) {
	ctx := context.Background()
	s := oldStore(t, Options{})
	items := fill(t, s)
	packAll(t, s)
	if given, err := s.GiveBackSpace(ctx, never); err != nil || given != 0 {
		t.Errorf("an old database gave back %d, %v", given, err)
	}
	was, err := s.Space(ctx)
	if err != nil || was.Itself || was.Free < 10<<20 || was.Available == 0 {
		t.Fatalf("Space = %+v, %v", was, err)
	}

	before, after, err := s.Reclaim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before != was.Bytes || after > before-was.Free {
		t.Errorf("Reclaim = %d to %d, with %d free", before, after, was.Free)
	}
	if info, err := os.Stat(s.path); err != nil || info.Size() != after {
		t.Errorf("the file is %d bytes, %v; want %d", info.Size(), err, after)
	}
	if now, err := s.Space(ctx); err != nil || !now.Itself || now.Free != 0 {
		t.Errorf("Space = %+v, %v; want one that gives back by itself", now, err)
	}
	whole(t, s, "agent-01", items)
	whole(t, s, "agent-02", items)
	searchable(t, s)
	if ids := searchIDs(t, s, ChatSearch{Query: "pelican", Archived: true}); len(ids) != 4 {
		t.Errorf("search finds %v", ids)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(s.path), "*etilqs*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// Writes wait for Reclaim, however long it takes, and reads don't.
func TestWritesWaitForReclaim(t *testing.T) {
	ctx := context.Background()
	s := oldStore(t, Options{})
	fill(t, s)
	done := make(chan error, 1)
	go func() { _, _, err := s.Reclaim(ctx); done <- err }()
	for !s.gate.rebuilding.Load() {
		time.Sleep(time.Millisecond)
	}
	if _, _, err := s.Reclaim(ctx); !errors.Is(err, ErrReclaiming) {
		t.Errorf("a second one = %v", err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if err := s.SetSetting(ctx, fmt.Sprint("k", i), "v"); err != nil {
				t.Errorf("a write failed: %v", err)
			}
		})
	}
	if items, err := s.ChatItems(ctx, "shop", "agent-01"); err != nil || len(items) == 0 {
		t.Errorf("a read = %d items, %v", len(items), err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	for i := range 8 {
		if v, err := s.Setting(ctx, fmt.Sprint("k", i)); err != nil || v != "v" {
			t.Errorf("k%d = %q, %v", i, v, err)
		}
	}
}

// A writer gives up on the gate after gateWait, but not while Reclaim has it.
func TestGateIsPatientWithReclaim(t *testing.T) {
	wait := gateWait
	gateWait = 5 * time.Millisecond
	t.Cleanup(func() { gateWait = wait })
	ctx := context.Background()
	g := newWriteGate()
	held, err := g.acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g.rebuilding.Store(true)
	got := make(chan *hold, 1)
	go func() {
		h, _ := g.acquire(ctx)
		got <- h
	}()
	select {
	case <-got:
		t.Fatal("it went ahead without waiting")
	case <-time.After(20 * gateWait):
	}
	held.release()
	if h := <-got; !h.gated {
		t.Error("it didn't get the gate")
	}
}

// Were VACUUM to renumber the rows, the search indexes are made again.
func TestReindexAfterRenumbering(t *testing.T) {
	ctx := context.Background()
	s, items := pastStore(t)
	was, err := contentRowids(ctx, s.db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER chat_items_fts_update; UPDATE chat_items SET rowid = 1000 - rowid`); err != nil {
		t.Fatal(err)
	}
	now, err := contentRowids(ctx, s.db)
	if err != nil || now["chat_items"] == was["chat_items"] || now["events"] != was["events"] {
		t.Errorf("rowids %v, were %v: %v", now, was, err)
	}
	var indexes int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE sql LIKE 'CREATE VIRTUAL TABLE%content_rowid=''rowid''%'`).Scan(&indexes); err != nil || indexes != len(searchedTables) {
		t.Errorf("%d search indexes point at rowids, %v; searchedTables has %d", indexes, err, len(searchedTables))
	}
	for table := range searchedTables {
		for _, q := range reindex(table) {
			if _, err := s.db.Exec(q); err != nil {
				t.Errorf("%s: %v", q, err)
			}
		}
	}
	searchable(t, s)
	if ids := searchIDs(t, s, ChatSearch{Query: "pelican", Archived: true}); len(ids) != 2 {
		t.Errorf("search finds %v", ids)
	}
	whole(t, s, "agent-01", items)
}

func TestReclaimNeedsRoom(t *testing.T) {
	ctx := context.Background()
	s := oldStore(t, Options{free: func(string) (int64, error) { return 1 << 20, nil }})
	was, err := s.Space(ctx)
	if err != nil || was.Available != 1<<20 || was.Needed <= was.Bytes {
		t.Fatalf("Space = %+v, %v", was, err)
	}
	var room NoRoomError
	if _, _, err := s.Reclaim(ctx); !errors.As(err, &room) || room.Needed != was.Needed {
		t.Errorf("Reclaim = %v", err)
	}
	if err := s.SetSetting(ctx, "after", "1"); err != nil { // the gate is free again
		t.Error(err)
	}
	if now, _ := s.Space(ctx); now.Itself {
		t.Error("it was rebuilt")
	}
}

// A database made now gives what is freed back by itself, a step at a time.
func TestNewDatabaseGivesSpaceBack(t *testing.T) {
	ctx := context.Background()
	s := openSearchStore(t)
	items := fill(t, s)
	was, err := s.Space(ctx)
	if err != nil || !was.Itself || was.Free < 20<<20 {
		t.Fatalf("Space = %+v, %v", was, err)
	}
	steps := 0
	given, err := s.GiveBackSpace(ctx, func(time.Duration) error { steps++; return nil })
	if err != nil || steps < 2 || given <= 0 {
		t.Fatalf("GiveBackSpace = %d in %d steps, %v", given, steps, err)
	}
	now, err := s.Space(ctx)
	if err != nil || now.Bytes != was.Bytes-given || now.Free >= (keepPages+giveBackPages)*4096 {
		t.Errorf("Space = %+v, %v; was %+v and gave %d", now, err, was, given)
	}
	whole(t, s, "agent-01", items)
	searchable(t, s)
}
