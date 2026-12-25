package daemon

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"agentbox/internal/api"
)

func TestParseForgeRef(t *testing.T) {
	t.Parallel()
	for ref, want := range map[string]forgeRef{
		"#123": {number: 123},
		"!7":   {number: 7, isPull: true},
		"https://github.com/acme/app/pull/12/files?w=1#diff":        {"github.com", "acme/app", 12, true},
		"https://www.github.com/acme/app/issues/3":                  {"github.com", "acme/app", 3, false},
		"https://gitlab.com/group/sub/app/-/merge_requests/5/diffs": {"gitlab.com", "group/sub/app", 5, true},
		"https://git.example.com:8443/group/app/-/issues/9#note_1":  {"git.example.com:8443", "group/app", 9, false},
	} {
		if got, ok := parseForgeRef(ref); !ok || got != want {
			t.Errorf("parseForgeRef(%q) = %+v, %t, want %+v", ref, got, ok, want)
		}
	}
	for _, ref := range []string{
		"", "123", "#0", "#12a", "https://github.com/acme/app", "https://github.com/acme/app/pull/new/main",
		"https://evil.example/acme/app/pull/12", "https://github.com@evil.example/acme/app/pull/12",
		"file:///acme/app/pull/12", "javascript:alert(1)", "https://github.com/acme/app/pull/12345678901234567890",
	} {
		if got, ok := parseForgeRef(ref); ok {
			t.Errorf("parseForgeRef(%q) = %+v, want none", ref, got)
		}
	}
}

// Links in a terminal are hovered again and again: the lists the app already
// read answer first, and GitHub is asked once per link, found or not.
func TestForgeLinkAsksGitHubOncePerLink(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	var lookups atomic.Int32
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/graphql":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "issueOrPullRequest") {
				_, _ = w.Write([]byte(`{"data":{}}`))
				return
			}
			lookups.Add(1)
			switch {
			case strings.Contains(string(body), `"number":9`) && strings.Contains(string(body), `"name":"hello-stack"`):
				_, _ = w.Write([]byte(`{"data":{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","number":9,"title":"Reminders page","state":"OPEN","url":"https://github.com/acme/hello-stack/pull/9","author":{"login":"ana"},"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}}}}}`))
			case strings.Contains(string(body), `"name":"other"`):
				_, _ = w.Write([]byte(`{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","number":4,"title":"Slow","state":"CLOSED","url":"https://github.com/acme/other/issues/4"}}}}`))
			default:
				_, _ = w.Write([]byte(`{"data":{"repository":{"issueOrPullRequest":null}},"errors":[{"type":"NOT_FOUND","message":"Could not resolve"}]}`))
			}
		case r.URL.Path == "/repos/acme/hello-stack/issues":
			_, _ = w.Write([]byte(`[{"number":5,"title":"Listed","state":"open","html_url":"https://github.com/acme/hello-stack/issues/5"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer stub.Close()
	d.setGitHub(t, stub.URL)

	for _, ref := range []string{"#9", "#9", "#9"} {
		got, err := d.client.ForgeLink(ctx, "hello-stack", ref)
		if err != nil {
			t.Fatal(err)
		}
		want := api.ForgeLink{Kind: api.ForgeLinkPull, Repo: "acme/hello-stack", Number: 9, Title: "Reminders page", State: "open", Checks: "failing", Author: "ana", URL: "https://github.com/acme/hello-stack/pull/9", Project: "hello-stack"}
		if got != want {
			t.Errorf("%s = %+v, want %+v", ref, got, want)
		}
	}
	if n := lookups.Load(); n != 1 {
		t.Errorf("GitHub was asked %d times for one link, want once", n)
	}

	// Another repository: read with this project's account, but no project here shows it.
	other, err := d.client.ForgeLink(ctx, "hello-stack", "https://github.com/acme/other/issues/4")
	if err != nil || other.Kind != api.ForgeLinkIssue || other.State != "closed" || other.Project != "" {
		t.Errorf("another repository's issue = %+v, %v", other, err)
	}

	lookups.Store(0)
	for range 2 {
		if _, err := d.client.ForgeLink(ctx, "hello-stack", "#404"); err == nil {
			t.Error("#404 was found")
		}
		if _, err := d.client.ForgeLink(ctx, "hello-stack", "https://gitlab.com/acme/app/-/issues/1"); err == nil {
			t.Error("an address on a host with no account was read")
		}
	}
	if n := lookups.Load(); n != 1 {
		t.Errorf("GitHub was asked %d times for a number it doesn't have, want once", n)
	}

	// An issue on the list the app read is answered from it.
	if _, err := d.client.ProjectIssues(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	lookups.Store(0)
	if got, err := d.client.ForgeLink(ctx, "hello-stack", "#5"); err != nil || got.Title != "Listed" || got.Kind != api.ForgeLinkIssue {
		t.Errorf("a listed issue = %+v, %v", got, err)
	}
	if n := lookups.Load(); n != 0 {
		t.Errorf("GitHub was asked %d times for a listed issue", n)
	}
}
