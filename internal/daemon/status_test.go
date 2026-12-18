package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/state"
)

// What the side responder's snapshot gets from the daemon: the agent's pull
// request as the watch last read it, nobody else's, and nothing for a lead.
func TestStatusFacts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	at := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for _, w := range []state.PRWatch{
		{Project: "p", Number: 12, Agent: "a1", Checks: "failing", Review: "changes_requested", Conflict: true, UpdatedAt: at},
		{Project: "p", Number: 13, Agent: "a2", Checks: "passing", UpdatedAt: at},
	} {
		if err := st.SavePRWatch(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{store: st}
	got := s.statusFacts(ctx, state.Agent{Project: "p", Name: "a1"})
	want := "Pull request #12: checks failing, review changes requested, conflicts with its base (as of 2026-12-17 12:00 UTC)"
	if !strings.Contains(got, want) || strings.Contains(got, "#13") {
		t.Errorf("facts = %q, want %q and not a2's", got, want)
	}
	if got := s.statusFacts(ctx, state.Agent{Project: "p", Name: "a1", Role: state.RoleLead}); got != "" {
		t.Errorf("a lead's facts = %q", got)
	}
	if got := lastLines("a\nb\nc\nd", 2); got != "(2 more files)\nc\nd" {
		t.Errorf("lastLines = %q", got)
	}
}
