package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
)

// TestMergeTiming times a Merge the way the app waits on it: the POST, then
// the refetches usePullMerge awaited before the review moved on (the list,
// the fleet and the pull request's detail). GitHub is a stub answering after
// the round trips measured against api.github.com (GET pulls/N 0.32s, its
// check runs 0.42s); the merge itself takes AGENTBOX_TIME_MERGE_MS (1000 by
// default), the one step that can't be measured without merging. Run with
// AGENTBOX_TIME_MERGE=1; it sleeps, so it's skipped otherwise.
func TestMergeTiming(t *testing.T) {
	if os.Getenv("AGENTBOX_TIME_MERGE") == "" {
		t.Skip("AGENTBOX_TIME_MERGE=1 times a merge against a slow GitHub stub")
	}
	mergeMs := 1000
	if v, err := strconv.Atoi(os.Getenv("AGENTBOX_TIME_MERGE_MS")); err == nil {
		mergeMs = v
	}
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)

	var mu sync.Mutex
	merged := map[string]bool{}
	var calls []string
	pr := func(state string) string {
		merged := ""
		if state == "closed" {
			merged = `,"merged_at":"2026-12-08T10:00:00Z"`
		}
		return `{"number":9,"title":"Reminders page","state":"` + state + `"` + merged + `,"draft":false,"html_url":"https://github.com/acme/hello-stack/pull/9","base":{"ref":"main"},"head":{"ref":"agentbox/agent-01","sha":"def"}}`
	}
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		done := merged["9"]
		mu.Unlock()
		state := "open"
		if done {
			state = "closed"
		}
		switch {
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/pulls/9/merge"):
			time.Sleep(time.Duration(mergeMs) * time.Millisecond)
			mu.Lock()
			merged["9"] = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"sha":"m1","merged":true,"message":"Pull Request successfully merged"}`))
		case strings.HasSuffix(r.URL.Path, "/check-runs"):
			time.Sleep(420 * time.Millisecond)
			_, _ = w.Write([]byte(`{"total_count":0,"check_runs":[]}`))
		case r.URL.Path == "/repos/acme/hello-stack/pulls/9":
			time.Sleep(320 * time.Millisecond)
			_, _ = w.Write([]byte(pr(state)))
		case r.URL.Path == "/repos/acme/hello-stack/pulls":
			time.Sleep(320 * time.Millisecond)
			if done {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			_, _ = w.Write([]byte(`[` + pr(state) + `]`))
		case r.URL.Path == "/repos/acme/hello-stack":
			time.Sleep(320 * time.Millisecond)
			_, _ = w.Write([]byte(`{"default_branch":"main","allow_merge_commit":true,"allow_squash_merge":true,"allow_rebase_merge":true,"permissions":{"push":true}}`))
		case r.URL.Path == "/graphql":
			time.Sleep(320 * time.Millisecond)
			_, _ = w.Write([]byte(`{"data":{"repository":{}}}`))
		default:
			time.Sleep(320 * time.Millisecond)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer stub.Close()
	d.setGitHub(t, stub.URL)

	// The app has the list, and the review its pull request, before Merge.
	deadline := time.Now().Add(10 * time.Second)
	for {
		list, err := d.client.ProjectPullRequests(ctx, "hello-stack")
		if err == nil && len(list.PullRequests) == 1 && !list.Refreshing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("list never read: %+v %v", list, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := d.client.PullRequestDetail(ctx, "hello-stack", 9); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	calls = nil
	mu.Unlock()

	start := time.Now()
	if _, err := d.client.MergePullRequest(ctx, "hello-stack", 9, "squash"); err != nil {
		t.Fatal(err)
	}
	post := time.Since(start)
	mu.Lock()
	before := len(calls)
	mu.Unlock()
	var wg sync.WaitGroup
	took := make([]time.Duration, 3)
	for i, read := range []func() error{
		func() error { _, err := d.client.ProjectPullRequests(ctx, "hello-stack"); return err },
		func() error { _, err := d.client.Fleet(ctx, "hello-stack"); return err },
		func() error { _, err := d.client.PullRequestDetail(ctx, "hello-stack", 9); return err },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			at := time.Now()
			if err := read(); err != nil {
				t.Error(err)
			}
			took[i] = time.Since(at)
		}()
	}
	wg.Wait()
	refetch := time.Since(start) - post
	t.Logf("merge %dms: POST %v (%d GitHub calls before its answer); refetches list %v, fleet %v, detail %v; POST+refetches %v",
		mergeMs, post.Round(time.Millisecond), before, took[0].Round(time.Millisecond), took[1].Round(time.Millisecond), took[2].Round(time.Millisecond), (post + refetch).Round(time.Millisecond))
}
