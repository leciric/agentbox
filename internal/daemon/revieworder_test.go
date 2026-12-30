package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/execfiles"
	"agentbox/internal/state"
)

// Both lists of what's ready to review, the review's and the Work page's, are
// by risk until the user chooses newest first; a list begun in one order goes
// on in it, and the reviewed keep theirs.
func TestReviewOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var agents []state.Agent
	for i := range 4 {
		a := addAgent(t, d, repo, "hello-stack", fmt.Sprintf("agent-%02d", i+1), "Task")
		ev := finishedEvent(a, api.AgentChanges{}, nil, "Done.", now.Add(-time.Duration(i)*time.Minute))
		if i == 2 {
			ev.Flagged = []api.FlaggedFile{{Path: ".github/workflows/ci.yml", Kind: string(execfiles.CI)}}
		}
		ev = d.srv.record(ctx, ev)
		if i == 3 {
			d.srv.record(ctx, api.AgentEvent{Project: a.Project, Agent: a.Name, Ref: a.Ref(), Kind: api.AgentReviewed, At: now,
				Review: &api.AgentReview{Verdict: api.AgentReviewProblems, Problems: []string{"one"}, Finish: ev.ID}})
			d.srv.record(ctx, api.AgentEvent{Project: a.Project, Agent: a.Name, Ref: a.Ref(), Kind: api.AgentAdversarialReviewed, At: now,
				Adversarial: &api.AdversarialReview{Verdict: api.AdversarialFail, Finish: "another"}})
		}
		agents = append(agents, a)
	}
	reviewed := func(query string) ([]string, api.ReviewPage) {
		var page api.ReviewPage
		getJSON(t, d, "/v1/review?"+query, &page)
		var out []string
		for _, i := range page.Items {
			out = append(out, i.Agent)
		}
		return out, page
	}
	worked := func(query string) ([]string, api.WorkPage) {
		var page api.WorkPage
		getJSON(t, d, "/v1/work?filter=review&"+query, &page)
		var out []string
		for _, i := range page.Items {
			out = append(out, i.Item.Agent)
		}
		return out, page
	}
	risk, newest := []string{"agent-03", "agent-04", "agent-01", "agent-02"}, []string{"agent-01", "agent-02", "agent-03", "agent-04"}
	got, page := reviewed("limit=20")
	if !slices.Equal(got, risk) || page.Order != api.ReviewByRisk {
		t.Fatalf("by default = %v %q, want %v by risk", got, page.Order, risk)
	}
	for i, want := range []string{"ciFiles", "problems", "clear", "clear"} {
		if why := reasonCodes(page.Items[i].Risk); why != want {
			t.Errorf("%s ranks for %q, want %q", page.Items[i].Agent, why, want)
		}
	}
	if got, page := worked("limit=20"); !slices.Equal(got, risk) || page.Order != api.ReviewByRisk {
		t.Errorf("the Work page's To review = %v %q, want %v by risk", got, page.Order, risk)
	}
	var plain []api.ReviewItem
	getJSON(t, d, "/v1/review", &plain)
	if len(plain) != 4 || plain[0].Agent != "agent-03" {
		t.Errorf("the plain list = %+v", plain)
	}
	if got, page := reviewed("limit=20&order=newest"); !slices.Equal(got, newest) || page.Order != api.ReviewNewest {
		t.Errorf("order=newest = %v %q", got, page.Order)
	}

	// Two lists begun by risk, and then the user switches.
	_, first := reviewed("limit=3")
	_, firstWork := worked("limit=3")
	if err := d.client.SetReviewOrder(ctx, api.ReviewNewest); err != nil {
		t.Fatal(err)
	}
	if got, page := reviewed("limit=3&cursor=" + url.QueryEscape(first.Next)); !slices.Equal(got, risk[3:]) || page.Order != api.ReviewByRisk || page.Next != "" {
		t.Errorf("a list by risk went on with %v %q", got, page.Order)
	}
	if got, page := worked("limit=3&cursor=" + url.QueryEscape(firstWork.Next)); !slices.Equal(got, risk[3:]) || page.Total != 4 || page.Next != "" {
		t.Errorf("the Work page's went on with %v of %d", got, page.Total)
	}
	if got, page := reviewed("limit=20"); !slices.Equal(got, newest) || page.Order != api.ReviewNewest || page.Items[2].Risk == nil {
		t.Errorf("once newest is chosen = %v %q", got, page.Order)
	}
	if got, page := worked("limit=20"); !slices.Equal(got, newest) || page.Order != api.ReviewNewest {
		t.Errorf("the Work page once newest is chosen = %v %q", got, page.Order)
	}
	if err := d.client.SetReviewOrder(ctx, "safest"); err == nil {
		t.Error("an order that isn't one was taken")
	}

	// The reviewed stay by verdict, the latest first, whatever the order.
	if err := d.client.SetReviewOrder(ctx, api.ReviewByRisk); err != nil {
		t.Fatal(err)
	}
	for _, a := range []state.Agent{agents[2], agents[0]} {
		if err := d.client.Review(ctx, a.Ref(), api.ReviewRequest{Verdict: api.ReviewDismissed}); err != nil {
			t.Fatal(err)
		}
	}
	got, page = reviewed("limit=20&reviewed=1")
	if !slices.Equal(got, []string{"agent-01", "agent-03"}) || page.Order != "" || page.Items[0].Risk != nil {
		t.Errorf("reviewed = %v %q", got, page.Order)
	}
}

func TestFlakyNow(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		w    state.PRWatch
		want bool
	}{
		{"never failed", state.PRWatch{HeadSHA: "a", Checks: "passing"}, false},
		{"failing", state.PRWatch{HeadSHA: "a", FailedSHA: "a", Checks: "failing"}, false},
		{"passes where it failed", state.PRWatch{HeadSHA: "a", FailedSHA: "a", Checks: "passing"}, true},
		{"runs again where it failed", state.PRWatch{HeadSHA: "a", FailedSHA: "a", Checks: "pending"}, true},
		{"fixed by a commit", state.PRWatch{HeadSHA: "b", FailedSHA: "a", Checks: "passing"}, false},
	} {
		if got := flakyNow(tt.w); got != tt.want {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
}

func getJSON(t *testing.T, d testDaemon, path string, into any) {
	t.Helper()
	rec := httptest.NewRecorder()
	d.srv.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
		t.Fatal(err)
	}
}

// Work git can't read, and never could, ranks as unknown and not as no
// changes at all; a worktree removed after a finish that couldn't read it
// either is the same. One that was read keeps its size.
func TestUnreadableWorkIsNotSafe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	for i, spoil := range []func(worktree string) error{
		func(string) error { return nil },
		func(w string) error { return os.Remove(filepath.Join(w, ".git")) },
		os.RemoveAll,
	} {
		a := addAgent(t, d, repo, "hello-stack", fmt.Sprintf("agent-%02d", i+1), "Task")
		if err := spoil(a.Worktree); err != nil {
			t.Fatal(err)
		}
		ev := finishedEvent(a, api.AgentChanges{}, nil, "Done.", time.Now())
		ev.FlaggedUnread = i == 2
		d.srv.record(ctx, ev)
	}
	var page api.ReviewPage
	getJSON(t, d, "/v1/review?limit=20", &page)
	got := map[string]string{}
	for _, i := range page.Items {
		got[i.Agent] = reasonCodes(i.Risk)
		if unread := i.Agent != "agent-01"; unread != (i.Changes == nil) {
			t.Errorf("%s's changes = %+v", i.Agent, i.Changes)
		}
	}
	want := map[string]string{"agent-01": "clear", "agent-02": "noProof unknown(size)", "agent-03": "unknown(files+size) noProof"}
	if !maps.Equal(got, want) {
		t.Errorf("reasons = %v, want %v", got, want)
	}
}

// A review of an earlier finish that arrives late doesn't hide the review of
// the finish the item is about.
func TestLateReviewDoesNotHideThisFinishs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Task")
	now := time.Now()
	fin := d.srv.record(ctx, finishedEvent(a, api.AgentChanges{}, nil, "Done.", now.Add(-3*time.Minute)))
	for i, finish := range []string{fin.ID, "earlier"} {
		at := now.Add(time.Duration(i-2) * time.Minute)
		d.srv.record(ctx, api.AgentEvent{Project: a.Project, Agent: a.Name, Ref: a.Ref(), Kind: api.AgentReviewed, At: at,
			Review: &api.AgentReview{Verdict: api.AgentReviewProblems, Problems: []string{finish}, Finish: finish}})
		d.srv.record(ctx, api.AgentEvent{Project: a.Project, Agent: a.Name, Ref: a.Ref(), Kind: api.AgentAdversarialReviewed, At: at,
			Adversarial: &api.AdversarialReview{Verdict: api.AdversarialFail, Finish: finish}})
	}
	_, found, ok := d.srv.finishRead(ctx, a)
	if !ok || found.review == nil || found.review.Finish != fin.ID || found.adversarial == nil || found.adversarial.Finish != fin.ID {
		t.Errorf("finishRead found %+v, %v; want the reviews of %s", found, ok, fin.ID)
	}
}

// Checks GitHub last said a while ago, or before it stopped answering, rank as
// unknown, not as they were. Once it answers again, though nothing moved, the
// app hears that the order did.
func TestStaleChecksRankAsUnknown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	newOfflineGitHub(t, d).status.Store(http.StatusBadGateway)
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Task")
	d.srv.record(ctx, finishedEvent(a, api.AgentChanges{}, nil, "Done.", time.Now()))
	prs := []api.PullRequest{{Number: 1, State: "open", Checks: "failing", Additions: 1, HeadBranch: a.Branch, HeadSHA: a.BaseCommit}}
	for _, tt := range []struct {
		name  string
		entry pullsEntry
		known bool
	}{
		{"just read", pullsEntry{at: time.Now()}, true},
		{"read a while ago", pullsEntry{at: time.Now().Add(-lastOld)}, false},
		{"GitHub out of reach since", pullsEntry{at: time.Now(), listedAt: time.Now(), listErr: newPullsErr(errors.New("no route to host"))}, false},
	} {
		tt.entry.prs = prs
		d.srv.pulls.mu.Lock()
		d.srv.pulls.byRepo["acme/hello-stack"] = tt.entry
		d.srv.pulls.mu.Unlock()
		var items []api.ReviewItem
		getJSON(t, d, "/v1/review", &items)
		if len(items) != 1 || items[0].Risk == nil {
			t.Fatalf("%s: items = %+v", tt.name, items)
		}
		why := reasonCodes(items[0].Risk)
		if strings.Contains(why, "checksFailing") != tt.known || strings.Contains(why, "checks)") == tt.known {
			t.Errorf("%s: ranks for %q; checks known should be %v", tt.name, why, tt.known)
		}
	}
}
