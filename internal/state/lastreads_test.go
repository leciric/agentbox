package state

import (
	"context"
	"errors"
	"math/rand"
	"testing"
	"time"
)

func (s *Store) lastReadKeys(t *testing.T) map[LastReadKey]bool {
	t.Helper()
	rows, err := s.db.Query(`SELECT kind, owner, key FROM last_reads`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[LastReadKey]bool{}
	for rows.Next() {
		var k LastReadKey
		if err := rows.Scan(&k.Kind, &k.Owner, &k.Key); err != nil {
			t.Fatal(err)
		}
		out[k] = true
	}
	return out
}

// What is kept is bounded: the newest few of an owner's, none too large, and
// so much in all.
func TestLastReadsAreBounded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := openRemoveTest(t)
	for _, name := range []string{"a", "b", "c", "d"} {
		if err := st.AddProject(ctx, Project{Name: name, Root: "/src/" + name, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	at := time.UnixMilli(1_700_000_000_000)
	key := func(owner, k string) LastReadKey { return LastReadKey{"files", LastReadProject(owner), k} }
	big := make([]byte, 6000) // random, so it doesn't compress
	rand.New(rand.NewSource(1)).Read(big)
	save := func(k LastReadKey, n int, data []byte) {
		t.Helper()
		if err := st.saveLastRead(ctx, k, at.Add(time.Duration(n)*time.Second), data, 2, 5000, 10_000); err != nil {
			t.Fatal(err)
		}
	}
	save(key("a", "1"), 1, []byte("one"))
	save(key("a", "2"), 2, []byte("two"))
	save(key("a", "3"), 3, []byte("three"))
	got := st.lastReadKeys(t)
	if len(got) != 2 || got[key("a", "1")] {
		t.Errorf("kept %v, want the newest two", got)
	}
	data, when, err := st.LastRead(ctx, key("a", "3"))
	if err != nil || string(data) != "three" || !when.Equal(at.Add(3*time.Second)) {
		t.Errorf("LastRead = %q, %v, %v", data, when, err)
	}

	// Too large to keep: and the older copy, now known to be wrong, goes too.
	save(key("a", "3"), 4, big)
	if _, _, err := st.LastRead(ctx, key("a", "3")); !errors.Is(err, ErrNotFound) {
		t.Errorf("a read too large to keep left %v", err)
	}

	// Past the total, the oldest go, whoever's.
	save(key("b", "1"), 5, big[:4000])
	save(key("c", "1"), 6, big[:4000])
	save(key("d", "1"), 7, big[:4000])
	got = st.lastReadKeys(t)
	if len(got) != 2 || !got[key("c", "1")] || !got[key("d", "1")] {
		t.Errorf("past the total, kept %v, want c's and d's", got)
	}
}

// A project's reads go with it, and a paired AgentBox's with the pairing.
func TestLastReadsGoWithTheirOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := openRemoveTest(t)
	for _, name := range []string{"pawly", "pawly2"} {
		if err := st.AddProject(ctx, Project{Name: name, Root: "/src/" + name, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddShareRemote(ctx, ShareRemote{ID: "r1", Name: "Alice", URL: "https://a", Token: []byte("sealed"), Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	owners := []string{LastReadProject("pawly"), LastReadProject("pawly2"), LastReadRemote("r1"), LastReadConnect}
	for _, o := range owners {
		if err := st.SaveLastRead(ctx, LastReadKey{"x", o, "k"}, time.Now(), []byte(`{}`), 1); err != nil {
			t.Fatal(err)
		}
	}
	want := func(left ...string) {
		t.Helper()
		got := st.lastReadKeys(t)
		if len(got) != len(left) {
			t.Errorf("kept %v, want only %v's", got, left)
		}
		for _, o := range left {
			if !got[LastReadKey{"x", o, "k"}] {
				t.Errorf("%s's read is gone", o)
			}
		}
	}
	if err := st.RemoveProject(ctx, "pawly"); err != nil {
		t.Fatal(err)
	}
	want(owners[1:]...)
	if err := st.RemoveShareRemote(ctx, "r1"); err != nil {
		t.Fatal(err)
	}
	want(owners[1], owners[3])
	// A read that ends after its owner was removed isn't kept.
	for _, o := range []string{owners[0], owners[2]} {
		if err := st.SaveLastRead(ctx, LastReadKey{"x", o, "k"}, time.Now(), []byte(`{}`), 1); err != nil {
			t.Fatal(err)
		}
	}
	want(owners[1], owners[3])
	if err := st.ForgetLastReads(ctx, LastReadProjects); err != nil {
		t.Fatal(err)
	}
	want(owners[3])
}

// A pairing whose last reads can't be deleted stays, so removing it can be
// asked for again.
func TestRemoveShareRemoteIsAllOrNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := openRemoveTest(t)
	if err := st.AddShareRemote(ctx, ShareRemote{ID: "r1", Name: "Alice", URL: "https://a", Token: []byte("sealed"), Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	k := LastReadKey{"remote", LastReadRemote("r1"), ""}
	if err := st.SaveLastRead(ctx, k, time.Now(), []byte(`{}`), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`CREATE TRIGGER stuck BEFORE DELETE ON last_reads BEGIN SELECT RAISE(ABORT, 'stuck'); END`); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveShareRemote(ctx, "r1"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("removing it with its reads stuck = %v", err)
	}
	if _, err := st.db.Exec(`DROP TRIGGER stuck`); err != nil {
		t.Fatal(err)
	}
	if err := st.RemoveShareRemote(ctx, "r1"); err != nil {
		t.Fatalf("asked for again: %v", err)
	}
	if got := st.lastReadKeys(t); len(got) != 0 {
		t.Errorf("kept %v", got)
	}
}
