package gitlab_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentbox/internal/forge"
	"agentbox/internal/gitlab"
	"agentbox/internal/gitlab/gitlabtest"
)

var repo = forge.Repo{Owner: "acme/platform", Name: "app"}

func fake(t *testing.T) (*gitlabtest.Server, gitlab.Client) {
	t.Helper()
	s := gitlabtest.New("acme/platform/app")
	t.Cleanup(s.Close)
	return s, gitlab.Client{Host: "gitlab.example.com", Token: s.Token, BaseURL: s.API()}
}

func TestLoginAndBadToken(t *testing.T) {
	s, c := fake(t)
	login, err := c.Login(context.Background())
	if err != nil || login != "agent" {
		t.Fatalf("Login = %q, %v", login, err)
	}
	c.Token = "wrong"
	_, err = c.Login(context.Background())
	if !errors.Is(err, forge.ErrBadToken) || !errors.Is(err, gitlab.ErrBadToken) {
		t.Fatalf("a refused token: %v", err)
	}
	_ = s
}

func TestNestedGroupProjectIsEscaped(t *testing.T) {
	s, c := fake(t)
	if _, err := c.Info(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	if s.Requests["GET /api/v4/projects/acme%2Fplatform%2Fapp"] != 1 {
		t.Fatalf("requests: %v", s.Requests)
	}
	_, err := c.Info(context.Background(), forge.Repo{Owner: "acme", Name: "other"})
	if !errors.Is(err, forge.ErrNoAccess) || gitlab.Refused(err) != "404 Project Not Found" {
		t.Fatalf("an unknown project: %v", err)
	}
}

func TestPullRequestsMapMergeRequests(t *testing.T) {
	s, c := fake(t)
	s.Add(&gitlabtest.MR{Title: "Old fix", State: "merged", Source: "fix"})
	s.Add(&gitlabtest.MR{Title: "Draft: New thing", Source: "agentbox/agent-1", SHA: "abc",
		Labels: []string{"bug"}, Pipeline: &gitlabtest.Pipeline{ID: 9, Status: "running"},
		Notes: []gitlabtest.Note{{ID: 1, Body: "hi"}, {ID: 2, Body: "added 1 commit", System: true}}})
	s.Add(&gitlabtest.MR{Title: "Red", Source: "red", Pipeline: &gitlabtest.Pipeline{ID: 10, Status: "failed"}})
	prs, err := c.PullRequests(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 3 {
		t.Fatalf("got %d: %+v", len(prs), prs)
	}
	byTitle := map[string]forge.PullRequest{}
	for _, pr := range prs {
		byTitle[pr.Title] = pr
	}
	draft := byTitle["Draft: New thing"]
	if draft.Number != 2 || draft.State != "open" || !draft.Draft || draft.Checks != "pending" ||
		draft.HeadBranch != "agentbox/agent-1" || draft.BaseBranch != "main" || draft.HeadSHA != "abc" ||
		draft.Comments != 1 || draft.Author != "agent" || len(draft.Labels) != 1 || draft.Labels[0].Name != "bug" {
		t.Fatalf("draft: %+v", draft)
	}
	if byTitle["Red"].Checks != "failing" || byTitle["Old fix"].State != "merged" || byTitle["Old fix"].Checks != "" {
		t.Fatalf("%+v", byTitle)
	}
	if prs[0].Title != "Red" {
		t.Fatalf("not newest first: %+v", prs[0])
	}
}

func TestPullRequestsWithCommit(t *testing.T) {
	s, c := fake(t)
	s.Add(&gitlabtest.MR{Title: "Mine", Source: "x", SHA: "tip", Commits: []string{"older"}, Pipeline: &gitlabtest.Pipeline{ID: 3, Status: "success"}})
	prs, err := c.PullRequestsWithCommit(context.Background(), repo, "older")
	if err != nil || len(prs) != 1 || prs[0].Checks != "passing" {
		t.Fatalf("%+v, %v", prs, err)
	}
	prs, err = c.PullRequestsWithCommit(context.Background(), repo, "never-pushed")
	if err != nil || prs != nil {
		t.Fatalf("an unknown commit: %+v, %v", prs, err)
	}
}

func TestDetailJobsAndFiles(t *testing.T) {
	s, c := fake(t)
	s.ProjectLabels = []gitlabtest.Label{{Name: "bug", Color: "d73a4a"}}
	s.Add(&gitlabtest.MR{Title: "T", Description: "Body", Source: "x", Labels: []string{"bug"},
		Pipeline: &gitlabtest.Pipeline{ID: 4, Status: "failed", Jobs: []gitlabtest.Job{
			{Name: "test", Status: "failed"}, {Name: "lint", Status: "failed", AllowFailure: true},
			{Name: "build", Status: "success"}, {Name: "deploy", Status: "manual"}}},
		Files: []gitlabtest.File{
			{OldPath: "a.go", NewPath: "a.go", Diff: "@@ -1 +1,2 @@\n-a\n+b\n+c\n"},
			{OldPath: "", NewPath: "new.go", Diff: "@@ -0,0 +1 @@\n+x\n"},
			{OldPath: "old.go", NewPath: "moved.go"},
		}})
	d, err := c.PullRequestDetail(context.Background(), repo, 1)
	if err != nil {
		t.Fatal(err)
	}
	if d.Body != "Body" || d.Checks != "failing" || d.ChangedFiles != 3 || d.Labels[0].Color != "d73a4a" {
		t.Fatalf("%+v", d)
	}
	want := map[string]string{"test": "failure", "lint": "neutral", "build": "success", "deploy": "skipped"}
	for _, run := range d.CheckRuns {
		if run.Status != "completed" || want[run.Name] != run.Conclusion {
			t.Fatalf("job %+v", run)
		}
	}
	files, truncated, err := c.PullRequestFiles(context.Background(), repo, 1)
	if err != nil || truncated || len(files) != 3 {
		t.Fatalf("%+v %v %v", files, truncated, err)
	}
	if files[0].Additions != 2 || files[0].Deletions != 1 || files[1].Status != "added" ||
		files[2].Status != "renamed" || files[2].PreviousPath != "old.go" {
		t.Fatalf("%+v", files)
	}
}

func TestCreateCommentAndMerge(t *testing.T) {
	s, c := fake(t)
	ctx := context.Background()
	pr, err := c.CreatePullRequest(ctx, repo, forge.NewPullRequest{Title: "Add GitLab", Body: "why", Head: "agentbox/gl", Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 1 || pr.Title != "Draft: Add GitLab" || !pr.Draft || pr.BaseBranch != "main" {
		t.Fatalf("%+v", pr)
	}
	if _, err := c.CreatePullRequest(ctx, repo, forge.NewPullRequest{Title: "again", Head: "agentbox/gl"}); err == nil ||
		!strings.Contains(err.Error(), "Another open merge request already exists") {
		t.Fatalf("a second for the same branch: %v", err)
	}
	if _, err := c.AddComment(ctx, repo, 1, "Ready for review"); err != nil {
		t.Fatal(err)
	}
	comments, err := c.Comments(ctx, repo, 1)
	if err != nil || len(comments) != 1 || comments[0].Body != "Ready for review" || !strings.Contains(comments[0].URL, "#note_") {
		t.Fatalf("%+v %v", comments, err)
	}
	if err := c.Merge(ctx, repo, 1, forge.MergeRebase, ""); !errors.Is(err, forge.ErrUnsupported) {
		t.Fatalf("rebase: %v", err)
	}
	s.MRs[1].Pipeline = &gitlabtest.Pipeline{ID: 5, Status: "running"}
	if err := c.Merge(ctx, repo, 1, forge.MergeSquash, ""); err == nil || !strings.Contains(err.Error(), "405") {
		t.Fatalf("merging before the pipeline passed: %v", err)
	}
	s.MRs[1].Pipeline.Status = "success"
	if err := c.Merge(ctx, repo, 1, forge.MergeSquash, ""); err != nil {
		t.Fatal(err)
	}
	if got := s.MR(1); got.State != "merged" || !got.Squashed {
		t.Fatalf("%+v", got)
	}
}

func TestInfo(t *testing.T) {
	s, c := fake(t)
	info, err := c.Info(context.Background(), repo)
	if err != nil || !info.CanPush || !info.CanPushKnown || info.DefaultBranch != "main" || !info.AllowSquashMerge || info.AllowRebaseMerge {
		t.Fatalf("%+v %v", info, err)
	}
	s.AccessLevel, s.SquashOption = 20, "never"
	info, _ = c.Info(context.Background(), repo)
	if info.CanPush || info.AllowSquashMerge {
		t.Fatalf("a reporter: %+v", info)
	}
}

func TestLabels(t *testing.T) {
	s, c := fake(t)
	s.ProjectLabels = []gitlabtest.Label{{Name: "bug", Color: "ff0000"}, {Name: "ui", Color: "00ff00"}}
	s.Add(&gitlabtest.MR{Title: "T", Source: "x"})
	got, err := c.SetPullRequestLabels(context.Background(), repo, 1, []string{"bug", "ui"})
	if err != nil || len(got) != 2 || got[1].Color != "00ff00" {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = c.PullRequestLabels(context.Background(), repo, 1)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = c.SetPullRequestLabels(context.Background(), repo, 1, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("clearing: %+v %v", got, err)
	}
}

func TestIssues(t *testing.T) {
	s, c := fake(t)
	ctx := context.Background()
	is, err := c.CreateIssue(ctx, repo, forge.NewIssue{Title: "Flaky", Body: "sometimes", Labels: []string{"ci"}})
	if err != nil || is.Number != 1 || is.State != "open" || is.Labels[0].Name != "ci" || is.Body != "sometimes" {
		t.Fatalf("%+v %v", is, err)
	}
	s.Issues = append(s.Issues, &gitlabtest.Issue{IID: 2, Title: "Other", Notes: []gitlabtest.Note{{ID: 1, Body: "me too", Author: "ana"}, {ID: 2, Body: "closed via !3", System: true}}})
	list, err := c.Issues(ctx, repo, "")
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	list, err = c.Issues(ctx, repo, "ci")
	if err != nil || len(list) != 1 || list[0].Title != "Flaky" {
		t.Fatalf("by label: %+v %v", list, err)
	}
	one, comments, err := c.Issue(ctx, repo, 2)
	if err != nil || one.Comments != 1 || len(comments) != 1 || comments[0].Author != "ana" {
		t.Fatalf("%+v %+v %v", one, comments, err)
	}
	if _, _, err := c.Issue(ctx, repo, 9); !errors.Is(err, forge.ErrNoAccess) {
		t.Fatalf("a missing issue: %v", err)
	}
}

// GitLab numbers merge requests and issues apart: a link says which it means.
func TestLookupTellsAMergeRequestFromAnIssue(t *testing.T) {
	s, c := fake(t)
	s.Add(&gitlabtest.MR{Title: "Red", Source: "red", Pipeline: &gitlabtest.Pipeline{ID: 10, Status: "failed"}})
	if _, err := c.CreateIssue(context.Background(), repo, forge.NewIssue{Title: "Slow"}); err != nil {
		t.Fatal(err)
	}
	mr, err := c.Lookup(context.Background(), repo, 1, true)
	if err != nil || !mr.IsPull || mr.Title != "Red" || mr.State != "open" || mr.Checks != "failing" {
		t.Errorf("merge request = %+v, %v", mr, err)
	}
	is, err := c.Lookup(context.Background(), repo, 1, false)
	if err != nil || is.IsPull || is.Title != "Slow" || is.State != "open" {
		t.Errorf("issue = %+v, %v", is, err)
	}
	if _, err := c.Lookup(context.Background(), repo, 99, true); !errors.Is(err, forge.ErrNoAccess) {
		t.Errorf("an unknown merge request: %v", err)
	}
}

func TestWatch(t *testing.T) {
	s, c := fake(t)
	s.Add(&gitlabtest.MR{Title: "Conflicted", Source: "a", MergeStatus: "conflict", HasConflicts: true})
	s.Add(&gitlabtest.MR{Title: "Failing", Source: "b", MergeStatus: "not_approved",
		Pipeline: &gitlabtest.Pipeline{ID: 7, Status: "failed", Jobs: []gitlabtest.Job{{Name: "unit", Status: "failed"}, {Name: "lint", Status: "failed", AllowFailure: true}}}})
	s.Add(&gitlabtest.MR{Title: "Done", Source: "c", State: "merged"})
	w, err := c.WatchPullRequests(context.Background(), repo, []int{3, 99})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Open) != 2 || w.Remaining != 1999 {
		t.Fatalf("%+v", w)
	}
	byNumber := map[int]forge.WatchedPR{}
	for _, pr := range w.Open {
		byNumber[pr.Number] = pr
	}
	if byNumber[1].Mergeable != "conflicting" || byNumber[2].Mergeable != "mergeable" || byNumber[2].Review != "review_required" {
		t.Fatalf("%+v", byNumber)
	}
	if f := byNumber[2].Failing; byNumber[2].Checks != "failing" || len(f) != 1 || f[0].Name != "unit" {
		t.Fatalf("failing: %+v", byNumber[2])
	}
	if done, ok := w.Asked[3]; !ok || done.State != "merged" || len(w.Asked) != 1 {
		t.Fatalf("asked: %+v", w.Asked)
	}
}

func TestStates(t *testing.T) {
	s, c := fake(t)
	s.Add(&gitlabtest.MR{Title: "Merged", Source: "a", State: "merged"})
	s.Add(&gitlabtest.MR{Title: "Open", Source: "a"})
	byNumber, byBranch, err := c.PullRequestStates(context.Background(), repo, []int{1, 42}, []string{"a"})
	if err != nil || len(byNumber) != 1 || byNumber[1].State != "merged" || len(byBranch["a"]) != 2 {
		t.Fatalf("%+v %+v %v", byNumber, byBranch, err)
	}
}

func TestRateLimitAndMessages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "limited") {
			w.Header().Set("RateLimit-Reset", "1900000000")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":{"base":["Branch cannot be merged"]}}`))
	}))
	defer srv.Close()
	c := gitlab.Client{BaseURL: srv.URL}
	_, err := c.Info(context.Background(), forge.Repo{Owner: "limited", Name: "x"})
	var limited *forge.RateLimitError
	if !errors.As(err, &limited) || !errors.Is(err, forge.ErrRateLimited) || limited.Until.Unix() != 1900000000 || !strings.HasPrefix(err.Error(), "GitLab's rate limit") {
		t.Fatalf("%v", err)
	}
	_, err = c.Info(context.Background(), repo)
	if err == nil || !strings.Contains(err.Error(), "base [Branch cannot be merged]") {
		t.Fatalf("%v", err)
	}
}

func TestDefaultAPIRoot(t *testing.T) {
	var got string
	c := gitlab.Client{Host: "gitlab.example.com", HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		got = r.URL.String()
		return nil, errors.New("stop")
	})}}
	_, _ = c.Login(context.Background())
	if got != "https://gitlab.example.com/api/v4/user" {
		t.Fatalf("%s", got)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
