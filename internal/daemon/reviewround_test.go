package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// Round two: the user sends work back with a note, the agent answers it,
// replaces its after and commits again, and finishes. The review then shows
// what changed since the verdict: the commit and the interdiff, the note
// with its answer, round one's after against round two's, and the y mark
// on the claim nothing touched carried over.
func TestRoundTwoShowsWhatChangedSinceTheVerdict(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	a, err := w.srv.store.Agent(ctx, "hello-stack", "agent-02")
	if err != nil {
		t.Fatal(err)
	}
	commit := func(file, content, msg string) string {
		if err := os.WriteFile(filepath.Join(a.Worktree, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		testutil.Git(t, a.Worktree, "add", file)
		testutil.Git(t, a.Worktree, "commit", "--quiet", "-m", msg)
		return testutil.Git(t, a.Worktree, "rev-parse", "HEAD")
	}
	addMedia := func(id, name string, at time.Time) {
		m := state.Media{ID: id, Project: a.Project, Agent: a.Name, Kind: agent.MediaScreenshot, Name: name, File: id + ".png", Source: "agent", Meta: "{}", CreatedAt: at}
		if err := w.srv.store.AddMedia(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Now().Add(-time.Hour)
	commit("tabs.go", "package app\n", "feat: tabs")
	tip := commit("save.go", "package app\n", "feat: save")
	addMedia("tabs-b", "tabs-before", t0)
	addMedia("tabs-a1", "tabs-after", t0.Add(time.Second))
	addMedia("save-a", "save-after", t0.Add(2*time.Second))
	addMedia("save-b", "save-before", t0.Add(3*time.Second))
	w.srv.record(ctx, finishedEvent(a, api.AgentChanges{}, nil, "Tabs and saving.", t0.Add(time.Minute)))
	first := w.srv.latestFinish(ctx, a)

	// Round one: tabs is wrong, save is right.
	c, err := w.client.ReviewCase(ctx, a.Ref())
	if err != nil || len(c.Claims) != 2 {
		t.Fatalf("round one's case = %+v (%v)", c, err)
	}
	ids := map[string]string{}
	for _, cl := range c.Claims {
		ids[cl.Text] = cl.ID
	}
	tabs, save := ids["Tabs"], ids["Save"]
	if tabs == "" || save == "" {
		t.Fatalf("claims = %+v", c.Claims)
	}
	for id, m := range map[string]string{tabs: "n", save: "y"} {
		if err := w.client.MarkCase(ctx, a.Ref(), api.CaseMarkRequest{Finish: first, Claim: id, Mark: m}); err != nil {
			t.Fatal(err)
		}
	}
	note, err := w.client.AddReviewNote(ctx, a.Ref(), api.AddReviewNoteRequest{Target: api.ReviewTargetMedia, Media: "tabs-a1", Body: "They still clip."})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := w.client.ReviewRound(ctx, a.Ref()); err != nil || r != nil {
		t.Fatalf("before any Send back, round = %+v (%v)", r, err)
	}
	fingerprint := fmt.Sprintf(`{"f":%q,"t":%q}`, first, tip)
	if _, err := w.client.RequestChanges(ctx, a.Ref(), api.RequestChangesRequest{Fingerprint: fingerprint, Notes: []int64{note.ID}}); err != nil {
		t.Fatal(err)
	}
	if r, err := w.client.ReviewRound(ctx, a.Ref()); err != nil || r != nil {
		t.Fatalf("while it works on it, round = %+v (%v)", r, err)
	}

	// The agent at work: it answers, deletes its old after (kept, as round
	// one saw it), records again, commits.
	self := func(*http.Request) (state.Agent, error) { return a, nil }
	answer := w.srv.answerNote(self)
	post := func(id, body string) error {
		r := httptest.NewRequest(http.MethodPost, "/v1/self/review-notes/"+id+"/answer", bytes.NewBufferString(body))
		r.SetPathValue("id", id)
		return answer(httptest.NewRecorder(), r)
	}
	if err := post("999", `{"answer":"done"}`); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("answering a note it wasn't sent = %v", err)
	}
	if err := post(fmt.Sprint(note.ID), `{"answer":" "}`); err == nil {
		t.Error("answered with nothing")
	}
	if err := post(fmt.Sprint(note.ID), `{"answer":"Labels wrap now."}`); err != nil {
		t.Fatal(err)
	}
	del := w.srv.selfDeleteMedia(self)
	r := httptest.NewRequest(http.MethodDelete, "/v1/self/media/tabs-a1", nil)
	r.SetPathValue("id", "tabs-a1")
	if err := del(httptest.NewRecorder(), r); err != nil {
		t.Fatal(err)
	}
	items, _ := w.srv.store.Media(ctx, a.Project, a.Name)
	for _, it := range items {
		if it.ID == "tabs-a1" {
			t.Error("the superseded after is still in the agent's media")
		}
	}
	if it, err := w.srv.store.MediaItem(ctx, "tabs-a1"); err != nil || !it.Superseded {
		t.Errorf("the superseded after = %+v (%v), want kept", it, err)
	}
	if err := del(httptest.NewRecorder(), r); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("deleting it again = %v, want not found", err)
	}
	addMedia("tabs-a2", "tabs-after", time.Now())
	commit("tabs.go", "package app\n\n// wraps\n", "fix: tabs wrap")
	w.srv.record(ctx, finishedEvent(a, api.AgentChanges{}, nil, "Tabs wrap.", time.Now()))

	round, err := w.client.ReviewRound(ctx, a.Ref())
	if err != nil || round == nil {
		t.Fatalf("round two = %+v (%v)", round, err)
	}
	if round.Round != 2 || round.Tip != tip || len(round.Commits) != 1 || round.Commits[0].Subject != "fix: tabs wrap" || round.Rewritten {
		t.Errorf("round two = %+v", round)
	}
	if strings.Join(round.Files, ",") != "tabs.go" || round.Insertions != 2 {
		t.Errorf("files since = %v +%d", round.Files, round.Insertions)
	}
	if len(round.Notes) != 1 || round.Notes[0].Answer != "Labels wrap now." || round.Notes[0].AnsweredAt == nil {
		t.Errorf("notes = %+v", round.Notes)
	}
	if len(round.Evidence) != 1 || round.Same != 1 {
		t.Fatalf("evidence = %+v, same %d", round.Evidence, round.Same)
	}
	if e := round.Evidence[0]; e.Name != "tabs" || e.Before == nil || e.Before.ID != "tabs-a1" || e.After == nil || e.After.ID != "tabs-a2" {
		t.Errorf("tabs across rounds = %+v", e)
	}
	// It is Updated in the list until the user opens it.
	updated := func() bool {
		p, err := w.srv.store.Project(ctx, a.Project)
		if err != nil {
			t.Fatal(err)
		}
		items := w.srv.reviewItems(ctx, p, []state.Agent{a}, false)
		return len(items) == 1 && items[0].Updated
	}
	if !updated() {
		t.Error("round two isn't Updated")
	}
	if err := w.client.SeeRound(ctx, a.Ref()); err != nil {
		t.Fatal(err)
	}
	if updated() {
		t.Error("round two is still Updated once seen")
	}
	diff, err := w.client.DiffSinceVerdict(ctx, a.Ref())
	if err != nil || !strings.Contains(diff, "+// wraps") || strings.Contains(diff, "save.go") {
		t.Errorf("interdiff = %q (%v)", diff, err)
	}

	// Save was right and nothing touched it: its y stays. Tabs was wrong:
	// it says so, and waits for a mark.
	c, err = w.client.ReviewCase(ctx, a.Ref())
	if err != nil {
		t.Fatal(err)
	}
	for _, cl := range c.Claims {
		switch cl.ID {
		case save:
			if cl.Mark != "y" || !cl.Carried || cl.Was != "y" {
				t.Errorf("save in round two = %+v, want its y carried", cl)
			}
		case tabs:
			if cl.Mark != "" || cl.Carried || cl.Was != "n" {
				t.Errorf("tabs in round two = %+v, want was n and unmarked", cl)
			}
		}
	}
	// A mark in round two is its own.
	second := w.srv.latestFinish(ctx, a)
	if err := w.client.MarkCase(ctx, a.Ref(), api.CaseMarkRequest{Finish: second, Claim: save, Mark: "n"}); err != nil {
		t.Fatal(err)
	}
	c, _ = w.client.ReviewCase(ctx, a.Ref())
	for _, cl := range c.Claims {
		if cl.ID == save && (cl.Mark != "n" || cl.Carried) {
			t.Errorf("save marked again = %+v", cl)
		}
	}
}

func TestClaimTouched(t *testing.T) {
	cl := api.CaseClaim{Files: []string{"a.go"}, Evidence: []api.CaseEvidence{{Media: "m1"}}}
	for _, tc := range []struct {
		seen    []string
		changed map[string]bool
		want    bool
	}{
		{[]string{"m1"}, map[string]bool{"b.go": true}, false},
		{[]string{"m1"}, map[string]bool{"a.go": true}, true},
		{[]string{"m0"}, map[string]bool{}, true},
		{[]string{"m1"}, map[string]bool{"*": true}, true},
	} {
		if got := claimTouched(cl, tc.seen, tc.changed); got != tc.want {
			t.Errorf("claimTouched(%v, %v) = %v, want %v", tc.seen, tc.changed, got, tc.want)
		}
	}
}
