package trace

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The steps of a create account for its whole time: side by side they are
// counted once, what follows the agent's start isn't counted, and a gap no
// step covers is said.
func TestCreates(t *testing.T) {
	at := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	span := func(id, parent, name string, start, took float64, attrs map[string]any) Span {
		return Span{ID: id, Parent: parent, Name: name, Start: at.Add(time.Duration(start * float64(time.Millisecond))), DurationMS: took, Attrs: attrs}
	}
	got := Creates([]Span{
		// Written as they end: children before their parents.
		span("c1", "s2", "incus config device add", 1100, 1000, map[string]any{"device": "agentbox"}),
		span("c2", "s2", "incus query", 1000, 3, nil),
		span("s1", "job", "create: worktree", 0, 900, map[string]any{"agent": "p/agent-01"}),
		span("s2", "job", "create: in-agent API", 1000, 1200, nil),
		span("s3", "job", "create: brief", 1100, 500, nil),
		span("job", "", "job create", 0, 2500, map[string]any{"target": "p"}),
		span("s4", "job", "created: browser", 2400, 4000, nil),
		span("other", "", "job destroy", 0, 10, nil),
		span("job2", "", "job create", 9000, 10, nil),
	})
	if len(got) != 2 || !got[0].Start.After(got[1].Start) {
		t.Fatalf("Creates() = %+v, want both, newest first", got)
	}
	c := got[1]
	if c.Agent != "p/agent-01" || c.Project != "p" || c.DurationMS != 2500 {
		t.Errorf("create = %+v", c)
	}
	var names []string
	for _, s := range c.Steps {
		names = append(names, s.Name)
	}
	if len(names) != 4 || names[0] != "worktree" || names[1] != "in-agent API" || names[2] != "brief" || names[3] != "browser" {
		t.Errorf("steps = %v", names)
	}
	if c.Steps[2].After || !c.Steps[3].After {
		t.Errorf("only the browser came after the agent began: %+v", c.Steps)
	}
	if calls := c.Steps[1].Calls; len(calls) != 1 || calls[0].Name != "incus config device add agentbox" || calls[0].StartMS != 1100 {
		t.Errorf("calls = %+v, want the device and not the short query", calls)
	}
	if c.UntracedMS != 400 { // 900–1000 and 2200–2500
		t.Errorf("untraced = %v, want 400", c.UntracedMS)
	}
	if got[0].UntracedMS != 10 {
		t.Errorf("a create with no steps has %v untraced, want all of it", got[0].UntracedMS)
	}
}

func TestStepRecordsWhatItRan(t *testing.T) {
	dir := t.TempDir()
	rec, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	SetDefault(rec)
	t.Cleanup(func() { SetDefault(nil) })
	ctx, job := Start(context.Background(), "job create", "target", "p")
	if err := Step(ctx, "machine", "p/agent-01", func(ctx context.Context) error {
		if !Within(ctx) {
			t.Error("Within() is false inside a step")
		}
		return errors.New("no room")
	}); err == nil {
		t.Error("Step() lost its error")
	}
	job.End(nil)
	SetDefault(nil)
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	spans, err := Read(dir, SpansFile, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	got := Creates(spans)
	if len(got) != 1 || len(got[0].Steps) != 1 || got[0].Steps[0].Error != "no room" || got[0].Agent != "p/agent-01" {
		t.Errorf("Creates() = %+v", got)
	}
}
