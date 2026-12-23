package daemon

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// waiting is how many reads of key run and wait.
func (s *sharedReads[T]) waiting(key string) (running, next bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.byKey[key]
	return q != nil && q.running != nil, q != nil && q.next != nil
}

// However many ask while a read runs, one more read answers all of them, and
// it starts after they asked: what changed before they did is in it.
func TestSharedReadsAnswerEveryoneWithOneMoreRead(t *testing.T) {
	t.Parallel()
	var reads sharedReads[int64]
	var changed, ran atomic.Int64
	release := make(chan struct{})
	read := func(context.Context) (int64, error) {
		saw := changed.Load()
		if ran.Add(1) == 1 {
			<-release
		}
		return saw, nil
	}
	first := make(chan int64, 1)
	go func() { v, _ := reads.do(context.Background(), "p", read); first <- v }()
	waitFor(t, "the first read to run", func() bool { return ran.Load() == 1 })

	changed.Store(1)
	const askers = 40
	var asking, wg sync.WaitGroup
	stale := atomic.Int64{}
	asking.Add(askers)
	for range askers {
		wg.Go(func() {
			asking.Done()
			if v, err := reads.do(context.Background(), "p", read); v != 1 || err != nil {
				stale.Add(1)
			}
		})
	}
	asking.Wait()
	waitFor(t, "a read to wait", func() bool { _, next := reads.waiting("p"); return next })
	time.Sleep(20 * time.Millisecond) // for the last of them to join it
	// Another key's reads don't wait for this one's.
	if v, err := reads.do(context.Background(), "other", func(context.Context) (int64, error) { return 7, nil }); v != 7 || err != nil {
		t.Errorf("another key's read = %d, %v", v, err)
	}
	close(release)
	wg.Wait()
	if v := <-first; v != 0 {
		t.Errorf("the first read = %d, want what there was when it started", v)
	}
	if stale.Load() != 0 {
		t.Errorf("%d callers got an answer from before they asked", stale.Load())
	}
	if n := ran.Load(); n != 2 {
		t.Errorf("%d reads for %d callers, want 2", n, askers+1)
	}
	if len(reads.byKey) != 0 {
		t.Errorf("%d keys are kept with nobody reading", len(reads.byKey))
	}
}

// A caller that leaves stops waiting, and the read goes on for the others,
// also when it was the one that started it. A read that fails, or panics,
// leaves nobody waiting.
func TestSharedReadsOutliveACallerAndAFailure(t *testing.T) {
	t.Parallel()
	var reads sharedReads[string]
	release, started := make(chan struct{}), make(chan struct{})
	gone, leave := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() {
		_, err := reads.do(gone, "p", func(ctx context.Context) (string, error) {
			close(started)
			<-release
			return "", ctx.Err()
		})
		got <- err
	}()
	<-started
	broken := errors.New("git failed")
	second := make(chan error, 1)
	go func() {
		_, err := reads.do(context.Background(), "p", func(context.Context) (string, error) { return "", broken })
		second <- err
	}()
	waitFor(t, "the second read to wait", func() bool { _, next := reads.waiting("p"); return next })
	if _, err := reads.do(func() context.Context { c, cancel := context.WithCancel(context.Background()); cancel(); return c }(), "p", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a caller that left got %v", err)
	}
	leave()
	close(release)
	if err := <-got; err != nil {
		t.Errorf("the read of a caller that left was cancelled: %v", err)
	}
	if err := <-second; !errors.Is(err, broken) {
		t.Errorf("the second read = %v, want its own error", err)
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = reads.do(context.Background(), "p", func(context.Context) (string, error) { panic("boom") })
	}()
	if v, err := reads.do(context.Background(), "p", func(context.Context) (string, error) { return "fine", nil }); v != "fine" || err != nil {
		t.Errorf("a read after a panic = %q, %v", v, err)
	}
}
