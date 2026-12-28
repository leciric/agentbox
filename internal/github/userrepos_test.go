package github_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentbox/internal/github"
)

// UserRepos reads the pages GitHub has, up to its limit, and keeps only the
// repositories the account can push to, in GitHub's order.
func TestUserReposKeepsWhatTheAccountCanPushTo(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/repos" || r.URL.Query().Get("sort") != "pushed" {
			t.Errorf("asked %s", r.URL)
		}
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		n := 100
		if page == "2" {
			n = 2
		}
		var repos []string
		for i := range n {
			repos = append(repos, fmt.Sprintf(`{"full_name":"acme/r%s-%d","clone_url":"https://github.com/acme/r%s-%d.git","permissions":{"push":%t}}`, page, i, page, i, i%2 == 0))
		}
		if page == "1" {
			w.Header().Set("Link", `<https://api.github.com/user/repos?per_page=100&page=2>; rel="next", <https://api.github.com/user/repos?per_page=100&page=2>; rel="last"`)
		}
		_, _ = w.Write([]byte("[" + strings.Join(repos, ",") + "]"))
	}))
	defer srv.Close()

	got, err := github.Client{Token: "t", BaseURL: srv.URL}.UserRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pages, ",") != "1,2" {
		t.Errorf("read pages %v, want 1 and 2: the second was the last", pages)
	}
	if len(got) != 51 || got[0].FullName != "acme/r1-0" || got[50].FullName != "acme/r2-0" {
		t.Errorf("got %d repositories, first %+v; want the 51 it can push to, in order", len(got), got[0])
	}
}

// A page says how many there are, which organisations were left out until
// the token is authorised for their single sign-on, and whose app it is.
func TestUserReposPageReadsWhatGitHubSaysBeside(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			t.Error("asked conditionally: a 304 has no Link to read the pages from")
		}
		w.Header().Set("ETag", `"one"`)
		w.Header().Set("Link", `<https://api.github.com/user/repos?page=2&per_page=100>; rel="next", <https://api.github.com/user/repos?page=31&per_page=100>; rel="last"`)
		w.Header().Set("X-GitHub-SSO", "partial-results; organizations=21955855,20582480")
		w.Header().Set("X-OAuth-Client-Id", "abc123")
		_, _ = w.Write([]byte(`[{"full_name":"acme/docs","archived":true,"permissions":{"push":false}}]`))
	}))
	defer srv.Close()
	c := github.Client{Token: "page", BaseURL: srv.URL}
	for range 2 {
		got, err := c.UserReposPage(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		if got.Last != 31 || got.OAuthClient != "abc123" || len(got.SSOOrgs) != 2 || got.SSOOrgs[0] != 21955855 || got.SSOOrgs[1] != 20582480 {
			t.Errorf("got %+v", got)
		}
		if len(got.Repos) != 1 || !got.Repos[0].Archived || got.Repos[0].Permissions.Push {
			t.Errorf("repos = %+v, want the one it can only read", got.Repos)
		}
	}
}
