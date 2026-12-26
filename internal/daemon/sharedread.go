package daemon

import (
	"context"
	"errors"
	"sync"
)

// sharedReads runs one read for everyone who asks for the same thing at about
// the same time. A change in one project makes the app ask for its reviews
// once for each agent on screen, and each answer is dozens of git processes.
//
// A read that is already running may have passed over what changed since it
// started, and it is that change the app is asking about. So whoever arrives
// meanwhile waits for the next read, which all of them share: at most one runs
// and one waits for each key, however many ask.
type sharedReads[T any] struct {
	mu    sync.Mutex
	byKey map[string]*readQueue[T]
}

type readQueue[T any] struct{ running, next *sharedRead[T] }

type sharedRead[T any] struct {
	done   chan struct{}
	joined int // how many wait for it besides who runs it
	value  T
	err    error
}

var errReadInterrupted = errors.New("reading it was interrupted")

// do is read's answer, from a read that started after do was called. Every
// caller gets the same value: it isn't theirs to change. ctx ends the wait for
// somebody else's read, never a read others wait for.
func (s *sharedReads[T]) do(ctx context.Context, key string, read func(context.Context) (T, error)) (T, error) {
	s.mu.Lock()
	if s.byKey == nil {
		s.byKey = map[string]*readQueue[T]{}
	}
	q := s.byKey[key]
	if q == nil {
		q = &readQueue[T]{}
		s.byKey[key] = q
	}
	if q.next != nil {
		r := q.next
		r.joined++
		s.mu.Unlock()
		select {
		case <-r.done:
			return r.value, r.err
		case <-ctx.Done():
			var none T
			return none, ctx.Err()
		}
	}
	r := &sharedRead[T]{done: make(chan struct{}), err: errReadInterrupted}
	before := q.running
	if before == nil {
		q.running = r
	} else {
		q.next = r
	}
	s.mu.Unlock()
	if before != nil {
		<-before.done
		s.mu.Lock()
		q.running, q.next = r, nil
		s.mu.Unlock()
	}
	defer func() {
		s.mu.Lock()
		if q.running == r {
			q.running = nil
		}
		if q.next == nil && q.running == nil {
			delete(s.byKey, key)
		}
		s.mu.Unlock()
		close(r.done)
	}()
	r.value, r.err = read(context.WithoutCancel(ctx))
	return r.value, r.err
}
