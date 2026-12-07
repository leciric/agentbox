package state

import (
	"context"
	"testing"
	"time"

	"agentbox/internal/api"
)

// A note on media keeps its region and moment, a note on a claim its claim,
// and a note on the diff reads back as one, with no moment.
func TestReviewNotesOnMediaAndClaims(t *testing.T) {
	ctx := context.Background()
	st := openRemoveTest(t)
	at := 3.5
	in := []ReviewNote{
		{Project: "p", Agent: "a", Path: "x.go", Side: "new", Start: 1, End: 2, Body: "diff"},
		{Project: "p", Agent: "a", Target: api.ReviewTargetMedia, Media: "m1", Rect: &api.CaseRect{X: 0.1, Y: 0.2, W: 0.3, H: 0.4}, At: &at, Body: "media"},
		{Project: "p", Agent: "a", Target: api.ReviewTargetClaim, Claim: "c2", ClaimText: "Tabs work", Body: "claim"},
	}
	for _, n := range in {
		if _, err := st.AddReviewNote(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.ReviewNotes(ctx, "p", "a")
	if err != nil || len(got) != 3 {
		t.Fatalf("notes = %v, %v", got, err)
	}
	if got[0].Target != api.ReviewTargetDiff || got[0].At != nil || got[0].Rect != nil {
		t.Errorf("diff note = %+v", got[0])
	}
	if m := got[1]; m.Target != api.ReviewTargetMedia || m.Media != "m1" || m.Rect == nil || *m.Rect != *in[1].Rect || m.At == nil || *m.At != 3.5 {
		t.Errorf("media note = %+v", m)
	}
	if c := got[2]; c.Target != api.ReviewTargetClaim || c.Claim != "c2" || c.ClaimText != "Tabs work" {
		t.Errorf("claim note = %+v", c)
	}
}

// Only an agent's latest case is kept; marks are per finish and claim, ""
// clears one, and removing the agent drops both.
func TestReviewCasesAndMarks(t *testing.T) {
	ctx := context.Background()
	st := openRemoveTest(t)
	if err := st.AddProject(ctx, Project{Name: "p", Root: "/src/p", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewCase(ctx, "p", "a"); err != ErrNotFound {
		t.Fatalf("no case: %v", err)
	}
	for _, f := range []string{"f1", "f2"} {
		c := api.ReviewCase{Finish: f, Source: api.CaseSourceReviewer, Claims: []api.CaseClaim{{ID: "c1", Text: f}}}
		if err := st.SetReviewCase(ctx, "p", "a", c); err != nil {
			t.Fatal(err)
		}
	}
	c, err := st.ReviewCase(ctx, "p", "a")
	if err != nil || c.Finish != "f2" || c.Claims[0].Text != "f2" {
		t.Fatalf("case = %+v, %v", c, err)
	}
	now := time.Now()
	for _, m := range [][3]string{{"f1", "c1", "y"}, {"f2", "c1", "n"}, {"f2", "c2", "y"}, {"f2", "c1", "y"}, {"f2", "c2", ""}} {
		if err := st.SetReviewMark(ctx, "p", "a", m[0], m[1], m[2], now); err != nil {
			t.Fatal(err)
		}
	}
	marks, err := st.ReviewMarks(ctx, "p", "a", "f2")
	if err != nil || len(marks) != 1 || marks["c1"] != "y" {
		t.Fatalf("marks = %v, %v", marks, err)
	}
	if err := st.removeReviewCase(ctx, "p", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewCase(ctx, "p", "a"); err != ErrNotFound {
		t.Errorf("case after removal: %v", err)
	}
	if marks, _ := st.ReviewMarks(ctx, "p", "a", "f1"); len(marks) != 0 {
		t.Errorf("marks after removal: %v", marks)
	}
}
