package daemon

import (
	"context"
	"io"
	"testing"

	"agentbox/internal/api"
)

// The fleet shows the agents being made in its project: the jobs of that kind
// and target that still run, newest first, and no others.
func TestJobsRunning(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	js := d.srv.jobs
	release := make(chan struct{})
	run := func(kind, target string, fn func(context.Context, io.Writer) (any, error)) string {
		t.Helper()
		j, err := js.start(kind, target, fn)
		if err != nil {
			t.Fatal(err)
		}
		return j.snapshot().ID
	}
	wait := func(context.Context, io.Writer) (any, error) { <-release; return nil, nil }
	first := run("create", "web", wait)
	second := run("create", "web", wait)
	run("create", "other", wait)
	run("destroy", "web", wait)
	ended := run("create", "web", func(context.Context, io.Writer) (any, error) { return nil, nil })
	waitFor(t, "a job to end", func() bool { j, ok := js.get(ended); return ok && j.snapshot().Status != api.JobRunning })

	got := js.running("create", "web")
	if len(got) != 2 || got[0].ID != second || got[1].ID != first {
		t.Errorf("running() = %+v, want %s then %s", got, second, first)
	}
	if none := js.running("create", "nobody"); none == nil || len(none) != 0 {
		t.Errorf("running() with none = %#v, want an empty list", none)
	}
	close(release)
	waitFor(t, "the jobs to end", func() bool { return len(js.running("create", "web")) == 0 })
}
