package chat

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/state"
)

// A message that comes once the daemon is stopping starts no AI tool: Close
// has passed, and nothing would ever stop it.
func TestNothingStartsOnceClosing(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newFakeTool(answerHello)
	m, _ := newManager(t, store, f)
	var launched atomic.Int32
	m.Launch = func(ctx context.Context, a state.Agent, log func(string)) (*Process, error) {
		launched.Add(1)
		return f.launch(ctx, a, log)
	}
	m.Close()
	if _, err := m.Send(testAgent, "Late news."); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { m.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("a chat still runs after Close")
	}
	if n := launched.Load(); n != 0 {
		t.Errorf("%d AI tools started after Close", n)
	}
}
