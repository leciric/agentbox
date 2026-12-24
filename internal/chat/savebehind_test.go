package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// failingSaves is an idle chat, all of it stored, whose store refuses to store
// or delete items until mend is called. failed counts the saves it refused.
func failingSaves(t *testing.T) (m *Manager, c *conversation, store *state.Store, failed *atomic.Int64, mend func()) {
	t.Helper()
	store = openStore(t)
	m, _ = newManager(t, store, newFakeTool(answerHello))
	failed = &atomic.Int64{}
	m.Logf = func(format string, args ...any) {
		if strings.Contains(fmt.Sprintf(format, args...), "storing the conversation") {
			failed.Add(1)
		}
	}
	if _, err := m.Send(testAgent, "hi"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))
	c = m.existing(testAgent.Ref())
	waitSaved(t, c)
	exec := func(q string) {
		t.Helper()
		if _, err := store.DB().ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER no_insert BEFORE INSERT ON chat_items BEGIN SELECT RAISE(ABORT, 'no space left'); END`)
	exec(`CREATE TRIGGER no_delete BEFORE DELETE ON chat_items BEGIN SELECT RAISE(ABORT, 'no space left'); END`)
	return m, c, store, failed, func() {
		t.Helper()
		exec(`DROP TRIGGER no_insert`)
		exec(`DROP TRIGGER no_delete`)
	}
}

// addNotice adds an item and flushes it, stored before that returns if save.
func addNotice(c *conversation, text string, save bool) *api.ChatItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	it := c.add("notice", "")
	it.Text = text
	c.lastSave = time.Time{} // due
	c.flush(save)
	return it
}

func waitFailed(t *testing.T, failed *atomic.Int64, n int64) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); failed.Load() < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d saves failed, want %d", failed.Load(), n)
		}
	}
}

// storedNotices are the texts of the stored notices, in order.
func storedNotices(t *testing.T, store *state.Store) []string {
	t.Helper()
	rows, err := store.ChatItems(context.Background(), testAgent.Project, testAgent.Name)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, row := range rows {
		var it api.ChatItem
		if err := json.Unmarshal(row.Data, &it); err != nil {
			t.Fatal(err)
		}
		if it.Kind == "notice" {
			texts = append(texts, it.Text)
		}
	}
	return texts
}

func waitStored(t *testing.T, store *state.Store, want ...string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got := storedNotices(t, store)
		if slices.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("stored notices %q, want %q", got, want)
		}
	}
}

// What a save failed to store is stored once the store works again, with
// nothing else happening in the chat.
func TestAFailedSaveIsRetried(t *testing.T) {
	t.Parallel()
	for name, save := range map[string]bool{"behind": false, "before returning": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, c, store, failed, mend := failingSaves(t)
			addNotice(c, "kept", save)
			waitFailed(t, failed, 1)
			mend()
			waitStored(t, store, "kept")
		})
	}
}

// Of an item changed while its save waits to be retried, the newest is what is
// stored, and what came meanwhile is stored too, in the conversation's order.
func TestARetriedSaveKeepsTheNewest(t *testing.T) {
	t.Parallel()
	_, c, store, failed, mend := failingSaves(t)
	first := addNotice(c, "old", false)
	waitFailed(t, failed, 1)
	addNotice(c, "second", true) // fails with "old", and both wait
	c.mu.Lock()
	first.Text = "new"
	c.touch(first)
	c.mu.Unlock()
	mend()
	waitStored(t, store, "new", "second")
	waitSaved(t, c)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.saveFails != 0 || c.retry != nil {
		t.Errorf("after a save that worked: %d failures, retry %v; want none", c.saveFails, c.retry)
	}
}

// A store that goes on failing is tried less and less often, however much the
// chat changes meanwhile.
func TestFailingSavesBackOff(t *testing.T) {
	t.Parallel()
	for fails, want := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
		if got := saveRetryWait(fails); got != want*time.Second {
			t.Errorf("after %d retries it waits %s, want %s", fails, got, want*time.Second)
		}
	}
	_, c, store, failed, mend := failingSaves(t)
	it := addNotice(c, "", false)
	for deadline := time.Now().Add(2500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		c.mu.Lock()
		it.Text += "."
		c.touch(it)
		c.mu.Unlock()
	}
	// At once and after a second; the next is two seconds after that.
	if n := failed.Load(); n > 2 {
		t.Errorf("%d saves tried in 2.5s, want 2", n)
	}
	c.mu.Lock()
	want := it.Text
	c.mu.Unlock()
	mend()
	waitStored(t, store, want)
}

// Closing stores what waits for a retry, without waiting for its time.
func TestCloseStoresWhatWaitsForARetry(t *testing.T) {
	t.Parallel()
	m, c, store, failed, mend := failingSaves(t)
	addNotice(c, "kept", false)
	waitFailed(t, failed, 1)
	mend()
	m.Close()
	if got := storedNotices(t, store); !slices.Equal(got, []string{"kept"}) {
		t.Fatalf("stored notices after Close %q, want the one that waited", got)
	}
}

// A chat with something not stored isn't unloaded: it would be read again
// from the store without it.
func TestUnloadKeepsAChatWaitingToBeStored(t *testing.T) {
	t.Parallel()
	m, c, store, failed, mend := failingSaves(t)
	var ahead atomic.Int64
	c.mu.Lock()
	m.Now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	c.mu.Unlock()
	addNotice(c, "kept", false)
	waitFailed(t, failed, 1)
	c.mu.Lock()
	if c.timer != nil {
		c.flush(false) // nothing but the failed save holds the chat
	}
	c.mu.Unlock()
	ahead.Store(int64(UnloadAfter + time.Minute))
	if n := m.Unload(UnloadAfter); n != 0 {
		t.Fatal("Unload let go of a chat whose save is waiting to be retried")
	}
	mend()
	waitStored(t, store, "kept")
	waitSaved(t, c)
	ahead.Add(int64(UnloadAfter + time.Minute))
	if n := m.Unload(UnloadAfter); n != 1 {
		t.Fatalf("Unload = %d once it was stored; want 1", n)
	}
}

// Nothing of a conversation cleared or forgotten is written back: not what
// waits for a retry, and not what was being stored just then and failed.
func TestNothingIsStoredAfterTheConversationGoes(t *testing.T) {
	t.Parallel()
	for name, going := range map[string]func(*Manager) error{
		"cleared":   func(m *Manager) error { return m.Clear(testAgent) },
		"forgotten": func(m *Manager) error { m.Forget(testAgent.Ref()); return nil },
	} {
		t.Run(name+" while a retry waits", func(t *testing.T) {
			t.Parallel()
			m, c, store, failed, mend := failingSaves(t)
			addNotice(c, "gone", false)
			waitFailed(t, failed, 1)
			mend()
			if err := going(m); err != nil {
				t.Fatal(err)
			}
			time.Sleep(saveInterval + 300*time.Millisecond)
			if got := storedNotices(t, store); len(got) != 0 {
				t.Fatalf("stored %q after the conversation went", got)
			}
		})
		t.Run(name+" while a save fails", func(t *testing.T) {
			t.Parallel()
			m, c, store, failed, mend := failingSaves(t)
			mend()
			ctx := context.Background()
			// Another process's connection: one of the store's own would wait
			// for its write gate, which the save holds.
			var path string
			if err := store.DB().QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
				t.Fatal(err)
			}
			other, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = other.Close() }()
			conn, err := other.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			exec := func(q string) {
				t.Helper()
				if _, err := conn.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			// The save waits for the database, and the conversation goes
			// meanwhile; what the save then finds is a store that refuses it.
			exec("BEGIN IMMEDIATE")
			addNotice(c, "gone", false)
			for c.writing.TryLock() {
				c.writing.Unlock()
				time.Sleep(time.Millisecond)
			}
			went := make(chan error, 1)
			go func() { went <- going(m) }()
			time.Sleep(50 * time.Millisecond)
			exec(`CREATE TRIGGER no_insert BEFORE INSERT ON chat_items BEGIN SELECT RAISE(ABORT, 'no space left'); END`)
			exec("COMMIT")
			waitFailed(t, failed, 1)
			if err := <-went; err != nil {
				t.Fatal(err)
			}
			exec(`DROP TRIGGER no_insert`)
			time.Sleep(saveInterval + 300*time.Millisecond)
			if got := storedNotices(t, store); len(got) != 0 {
				t.Fatalf("stored %q after the conversation went", got)
			}
		})
	}
}

// A quiet scheduled run that fails to be stored is retried like anything else,
// with what Held says by then, and none of it is published meanwhile.
func TestAHeldRunThatFailedToSaveIsRetried(t *testing.T) {
	t.Parallel()
	for name, show := range map[string]bool{"still held": false, "shown before the retry": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var m *Manager
			f := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
				if !strings.Contains(text, "watch CI") {
					return answerHello(f, s, text)
				}
				f.update(s, textChunk("m1", "Looking at CI."))
				f.update(s, nothingCall)
				if err := m.NothingToReport(quietTestLead); err != nil {
					t.Error(err)
				}
				return acp.PromptResponse{StopReason: "end_turn"}
			})
			store := openStore(t)
			var rec *recorded
			var ends chan RunEnd
			m, rec, ends = runManager(t, store, f, false)
			var failed atomic.Int64
			m.Logf = func(format string, args ...any) {
				if strings.Contains(fmt.Sprintf(format, args...), "storing the conversation") {
					failed.Add(1)
				}
			}
			if _, err := m.Send(quietTestLead, "hi"); err != nil {
				t.Fatal(err)
			}
			turnOver(t, m)
			c := m.existing(quietTestLead.Ref())
			waitSaved(t, c)
			exec := func(q string) {
				t.Helper()
				if _, err := store.DB().ExecContext(context.Background(), q); err != nil {
					t.Fatal(err)
				}
			}
			exec(`CREATE TRIGGER no_insert BEFORE INSERT ON chat_items BEGIN SELECT RAISE(ABORT, 'no space left'); END`)
			startRun(t, m, "r1")
			if end := waitEnd(t, ends); !end.Quiet {
				t.Fatalf("end = %+v, want a quiet run", end)
			}
			waitFailed(t, &failed, 1)
			if show {
				m.ShowRun(quietTestLead.Ref())
			}
			exec(`DROP TRIGGER no_insert`)
			waitSaved(t, c)

			c.mu.Lock()
			want := map[string]bool{}
			for _, it := range c.items {
				want[it.ID] = it.Held
			}
			c.mu.Unlock()
			rows, err := store.ChatItems(context.Background(), quietTestLead.Project, quietTestLead.Name)
			if err != nil {
				t.Fatal(err)
			}
			got, chipHeld := map[string]bool{}, false
			for _, row := range rows {
				var it api.ChatItem
				if err := json.Unmarshal(row.Data, &it); err != nil {
					t.Fatal(err)
				}
				got[it.ID] = it.Held
				if it.Kind == "notice" && it.ScheduledRun != nil {
					chipHeld = it.Held
				}
			}
			if len(rows) != len(want) || !maps.Equal(got, want) || chipHeld == show {
				t.Errorf("stored %d items %v, chip held %t; want each once as %v", len(rows), got, chipHeld, want)
			}
			client(t, m, rec) // fails on anything held that was sent
		})
	}
}

// A clear or a rollback the store refuses leaves the conversation as it was,
// and what it had waiting is still stored.
func TestARefusedClearOrRewindKeepsWhatWaits(t *testing.T) {
	t.Parallel()
	for name, try := range map[string]func(*Manager, string) error{
		"clear":  func(m *Manager, _ string) error { return m.Clear(testAgent) },
		"rewind": func(m *Manager, turn string) error { return m.Rewind(testAgent, turn, "", "Rolled back.") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, c, store, failed, mend := failingSaves(t)
			c.mu.Lock()
			turn := c.items[0].ID
			c.mu.Unlock()
			addNotice(c, "kept", false)
			waitFailed(t, failed, 1)
			if err := try(m, turn); err == nil {
				t.Fatal("it worked with a store that refuses it")
			}
			th, err := m.Thread(testAgent)
			if err != nil {
				t.Fatal(err)
			}
			if find(th, "notice", 0).Text != "kept" {
				t.Fatalf("the conversation lost the item: %s", summary(th))
			}
			mend()
			waitStored(t, store, "kept")
		})
	}
}
