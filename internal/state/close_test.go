package state

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Close returns once nothing uses the database any more: a query still running
// writes files beside it, in a directory that may be on its way out.
func TestCloseWaitsForConnectionsInUse(t *testing.T) {
	t.Parallel()
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case <-closed:
		t.Error("Close returned with a connection in use")
	case <-time.After(200 * time.Millisecond):
	}
	_ = conn.Close()
	select {
	case err := <-closed:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Minute):
		t.Error("Close didn't return once nothing used the database")
	}
	if n := s.db.Stats().OpenConnections; n != 0 {
		t.Errorf("%d connections open after Close", n)
	}
}
