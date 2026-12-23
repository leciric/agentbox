package state

import (
	"context"
	"sync"
	"testing"
)

// readAtOnce has readers read at the same time, rounds times over.
func readAtOnce(tb testing.TB, s *Store, readers, rounds int) {
	tb.Helper()
	var wg sync.WaitGroup
	for range readers {
		wg.Go(func() {
			for range rounds {
				if _, err := s.Projects(context.Background()); err != nil {
					tb.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
}

// A dozen requests reading at once reuse their connections: opening one reads
// the schema and sets every pragma, which costs more than most queries.
func TestConnectionsAreKeptBetweenBursts(t *testing.T) {
	t.Parallel()
	s := openRemoveTest(t)
	readAtOnce(t, s, 12, 50)
	st := s.db.Stats()
	if st.MaxIdleClosed != 0 {
		t.Errorf("%d connections were closed only to be opened again", st.MaxIdleClosed)
	}
}

func BenchmarkReadsAtOnce(b *testing.B) {
	s, err := Open(b.TempDir() + "/state.db")
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	b.ResetTimer()
	readAtOnce(b, s, 12, b.N)
}
