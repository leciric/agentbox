package daemon

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"sync"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// fakeJobStore is a jobStore whose FinishJob blocks until the test releases
// it, so a test can observe exactly what is (and isn't) visible while a
// job's terminal write is still in flight.
type fakeJobStore struct {
	releaseFinish  chan struct{}
	finishCalled   chan struct{}
	finishReturned chan struct{}

	mu   sync.Mutex
	jobs map[string]state.Job
}

func newFakeJobStore() *fakeJobStore {
	return &fakeJobStore{
		releaseFinish:  make(chan struct{}),
		finishCalled:   make(chan struct{}),
		finishReturned: make(chan struct{}),
		jobs:           map[string]state.Job{},
	}
}

func (s *fakeJobStore) AddJob(ctx context.Context, j state.Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs[j.ID] = j
	return nil
}

func (s *fakeJobStore) FinishJob(ctx context.Context, j state.Job) error {
	close(s.finishCalled)
	<-s.releaseFinish
	s.mu.Lock()
	s.jobs[j.ID] = j
	s.mu.Unlock()
	close(s.finishReturned)
	return nil
}

func (s *fakeJobStore) Job(ctx context.Context, id string) (state.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok {
		return state.Job{}, errors.New("job not found")
	}
	return j, nil
}

func (s *fakeJobStore) Jobs(ctx context.Context, limit int) ([]state.Job, error) { return nil, nil }

// TestJobFinishIsDurableBeforeVisible pins the ordering that
// TestFailedCreateJobRollsBack caught broken: a job's terminal status must
// not become visible in memory (via snapshot, and so via the API and events)
// until it has actually been written to the store. Without that ordering, a
// daemon restart right after a job fails or succeeds could bring it back
// looking like it's still running, forever.
func TestJobFinishIsDurableBeforeVisible(t *testing.T) {
	t.Parallel()
	store := newFakeJobStore()
	js := newJobs(context.Background(), store, newBroker())

	fnReturned := make(chan struct{})
	j, err := js.start("create", "x", func(ctx context.Context, log io.Writer) (any, error) {
		defer close(fnReturned)
		return nil, errors.New("simulated failure")
	})
	if err != nil {
		t.Fatal(err)
	}

	<-fnReturned
	<-store.finishCalled

	// The store write is blocked: nothing should show this job as finished
	// yet. This isn't a timing check — commitFinish is sequenced strictly
	// after FinishJob returns in the same goroutine, so if FinishJob hasn't
	// returned, the in-memory status is guaranteed to still be "running".
	if info := j.snapshot(); info.Status != api.JobRunning {
		t.Fatalf("job visible as %q before its store write returned", info.Status)
	}
	select {
	case <-store.finishReturned:
		t.Fatal("store.FinishJob returned before the test released it")
	default:
	}

	close(store.releaseFinish)
	<-store.finishReturned

	waitFor(t, "the job to finish", func() bool { return j.snapshot().Status != api.JobRunning })
	info := j.snapshot()
	if info.Status != api.JobFailed || info.Error != "simulated failure" {
		t.Fatalf("job after finishing = %+v", info)
	}
	record, err := store.Job(context.Background(), info.ID)
	if err != nil || record.Status != api.JobFailed {
		t.Fatalf("stored job = %+v, %v", record, err)
	}
}

// A finished job lets its log go from memory, and its log is read from the
// store from then on.
func TestFinishedJobLogComesFromTheStoreOnceDropped(t *testing.T) {
	t.Parallel()
	store := newFakeJobStore()
	close(store.releaseFinish)
	js := newJobs(context.Background(), store, newBroker())
	j, err := js.start("create", "x", func(ctx context.Context, log io.Writer) (any, error) {
		_, _ = io.WriteString(log, "one\ntwo\n")
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the job to finish", func() bool { return j.snapshot().Done() })
	j.dropLog()
	if lines, kept := j.keptLog(); kept || lines != nil {
		t.Fatalf("keptLog() after dropLog = %q, %v; want nothing", lines, kept)
	}
	info, lines, err := js.lookup(context.Background(), j.snapshot().ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Status != api.JobSucceeded || len(lines) != 2 || lines[0] != "one" || lines[1] != "two" {
		t.Fatalf("lookup() = %+v, %q; want the stored log", info, lines)
	}
}

// A finished job leaves memory once its log does, except the newest of its
// kind: every job a daemon ever ran used to stay in it for its life.
func TestFinishedJobsLeaveMemory(t *testing.T) {
	t.Parallel()
	store, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	js := newJobs(context.Background(), store, newBroker())
	run := func(kind string) *job {
		j, err := js.start(kind, "x", func(context.Context, io.Writer) (any, error) { return "made", nil })
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the job to finish", func() bool { return j.snapshot().Done() })
		return j
	}
	var old []*job
	for range 50 {
		old = append(old, run("create"))
	}
	build := run("image-build")
	for _, j := range append(old, build) {
		js.drop(j)
	}
	js.mu.Lock()
	n := len(js.byID)
	js.mu.Unlock()
	if n != 2 {
		t.Fatalf("%d jobs in memory after 51 finished and were dropped; want the newest create and the build", n)
	}
	if got, ok := js.get(build.snapshot().ID); !ok || got.snapshot().Status != api.JobSucceeded {
		t.Fatal("the newest job of its kind left memory")
	}
	if info, _, err := js.lookup(context.Background(), old[0].snapshot().ID); err != nil || info.Status != api.JobSucceeded {
		t.Fatalf("a dropped job isn't read from the store: %+v, %v", info, err)
	}
	// The next of its kind lets the one kept for being the newest go.
	next := run("image-build")
	if _, ok := js.get(build.snapshot().ID); ok {
		t.Fatal("an older build stayed once a newer one started")
	}
	if _, ok := js.get(next.snapshot().ID); !ok {
		t.Fatal("a running job isn't in memory")
	}
}

// A job's context names it, which is how what it makes says which job to
// cancel (api.Agent.CreateJob), and cancelling that job ends it cancelled.
func TestJobContextNamesTheJob(t *testing.T) {
	t.Parallel()
	store := newFakeJobStore()
	close(store.releaseFinish)
	js := newJobs(context.Background(), store, newBroker())
	if id := jobOf(context.Background()); id != "" {
		t.Fatalf("jobOf outside a job = %q", id)
	}
	seen := make(chan string, 1)
	j, err := js.start("create", "x", func(ctx context.Context, log io.Writer) (any, error) {
		seen <- jobOf(ctx)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if id := <-seen; id != j.snapshot().ID {
		t.Fatalf("jobOf in the job = %q; want %q", id, j.snapshot().ID)
	}
	j.cancel()
	waitFor(t, "the job to finish", func() bool { return j.snapshot().Done() })
	if st := j.snapshot().Status; st != api.JobCancelled {
		t.Fatalf("a cancelled job is %s", st)
	}
}
