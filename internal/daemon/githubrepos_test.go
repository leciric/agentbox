package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/github"
)

func repoNames(repos []github.UserRepo) string {
	var out []string
	for _, r := range repos {
		out = append(out, r.FullName)
	}
	return strings.Join(out, " ")
}

func TestMatchRepos(t *testing.T) {
	t.Parallel()
	repos := []github.UserRepo{
		{FullName: "acme/web-api", Description: "The site's backend"},
		{FullName: "acme/handbook", Description: "How the API team works"},
		{FullName: "me/API"},
		{FullName: "api-guild/docs"},
		{FullName: "me/api-client"},
	}
	for _, c := range []struct{ query, want string }{
		{"", "acme/web-api acme/handbook me/API api-guild/docs me/api-client"},
		{"  ", "acme/web-api acme/handbook me/API api-guild/docs me/api-client"},
		// The name itself, then what starts with it, then names, then descriptions.
		{"api", "me/API api-guild/docs me/api-client acme/web-api acme/handbook"},
		{"ME/api", "me/API me/api-client"},
		{"acme api", "acme/web-api acme/handbook"},
		{"backend acme", "acme/web-api"},
		{"nothing", ""},
	} {
		if got := repoNames(matchRepos(repos, c.query)); got != c.want {
			t.Errorf("matchRepos(%q) = %s, want %s", c.query, got, c.want)
		}
	}
}

func TestMergeReposKeepsOneOfEachNewestFirst(t *testing.T) {
	t.Parallel()
	at := func(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }
	got := mergeRepos(
		[]github.UserRepo{{FullName: "a/new", PushedAt: at(9)}, {FullName: "a/mid", PushedAt: at(5)}},
		[]github.UserRepo{{FullName: "a/mid", PushedAt: at(5)}, {FullName: "a/newer", PushedAt: at(10)}, {FullName: "a/empty"}})
	if names := repoNames(got); names != "a/newer a/new a/mid a/empty" {
		t.Errorf("merged = %s", names)
	}
}

// repoStub is GitHub with pages of a hundred repositories for each token:
// owner/r<page>-<i>, every tenth one read-only.
type repoStub struct {
	pages  map[string]int // by token
	asked  atomic.Int32   // pages read
	hold   chan struct{}  // when set, pages after the first wait for it
	refuse atomic.Int32   // the status every read is refused with
}

func (g *repoStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if code := int(g.refuse.Load()); code != 0 {
		if code == http.StatusForbidden {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
		}
		w.WriteHeader(code)
		return
	}
	if r.URL.Path == "/user/77" {
		_, _ = w.Write([]byte(`{"login":"secretive"}`))
		return
	}
	last, ok := g.pages[token]
	if !ok || r.URL.Path != "/user/repos" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	g.asked.Add(1)
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page > 1 && g.hold != nil {
		<-g.hold
	}
	w.Header().Set("X-OAuth-Client-Id", "app1")
	w.Header().Set("X-GitHub-SSO", "partial-results; organizations=77,78")
	if page < last {
		w.Header().Set("Link", fmt.Sprintf(`<https://api.github.com/user/repos?page=%d>; rel="last"`, last))
	}
	var out []map[string]any
	for i := range 100 {
		name := fmt.Sprintf("%s/r%d-%d", strings.TrimPrefix(token, "ghp_"), page, i)
		out = append(out, map[string]any{"full_name": name, "clone_url": "https://github.com/" + name + ".git",
			"pushed_at":   time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(page*100+i) * time.Hour),
			"permissions": map[string]bool{"push": i%10 != 0}})
	}
	_ = json.NewEncoder(w).Encode(out)
}

func startRepoStub(t *testing.T, g *repoStub, accounts map[string]string) testDaemon {
	t.Helper()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	d.setGitHub(t, srv.URL)
	creds := credentials.Store{Dir: d.paths.Credentials()}
	for name, token := range accounts {
		if err := creds.SaveGitHubToken(name, token); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// wholeSearch asks until the account's repositories are all read.
func wholeSearch(t *testing.T, d testDaemon, account, query string) api.GitHubRepoSearch {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		got, err := d.client.SearchGitHubRepos(context.Background(), account, query, false)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Reading {
			return got
		}
	}
	t.Fatal("still reading the repositories")
	return api.GitHubRepoSearch{}
}

// The recently pushed repositories are there before the rest are read, and
// typing then finds one far past them, without asking GitHub again.
func TestSearchGitHubReposFindsEveryOne(t *testing.T) {
	t.Parallel()
	g := &repoStub{pages: map[string]int{"ghp_me": 7}, hold: make(chan struct{})}
	d := startRepoStub(t, g, map[string]string{"": "ghp_me"})
	first, err := d.client.SearchGitHubRepos(context.Background(), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Reading || first.Read != 100 || len(first.Repos) != repoMatchLimit || first.Repos[0].FullName != "me/r1-0" {
		t.Errorf("first answer: reading %t, read %d, %d repos", first.Reading, first.Read, len(first.Repos))
	}
	close(g.hold)
	got := wholeSearch(t, d, "", "R7-90")
	if got.Read != 700 || got.Matches != 1 || got.Repos[0].FullName != "me/r7-90" || !got.Repos[0].ReadOnly {
		t.Errorf("search = %+v, want the read-only me/r7-90 of 700", got)
	}
	if !slices.Equal(got.SSOOrgs, []string{"secretive"}) || got.SSOUnnamed != 1 {
		t.Errorf("hidden organisations = %v and %d more, want secretive and 1", got.SSOOrgs, got.SSOUnnamed)
	}
	if got.AccessURL != "https://github.com/settings/connections/applications/app1" {
		t.Errorf("AccessURL = %q", got.AccessURL)
	}
	if n := g.asked.Load(); n != 7 {
		t.Errorf("read %d pages, want 7: the searches ask nothing", n)
	}
	if _, err := d.client.SearchGitHubRepos(context.Background(), "", "", true); err != nil {
		t.Fatal(err)
	}
	wholeSearch(t, d, "", "")
	if n := g.asked.Load(); n != 14 {
		t.Errorf("read %d pages after a refresh, want 14", n)
	}
}

// Each account finds its own, and one that isn't stored is refused.
func TestSearchGitHubReposUsesTheAccountAsked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startRepoStub(t, &repoStub{pages: map[string]int{"ghp_me": 1, "ghp_work": 1}}, map[string]string{"home": "ghp_me", "work": "ghp_work"})
	got := wholeSearch(t, d, "work", "r1-5")
	if got.Account != "work" || len(got.Repos) == 0 || got.Repos[0].FullName != "work/r1-5" {
		t.Errorf("work's search = %+v", got)
	}
	if _, err := d.client.SearchGitHubRepos(ctx, "other", "", false); err == nil {
		t.Error("searched with an account that isn't stored")
	}
}

// What stops GitHub from being read is said in the answer, beside the
// repositories read before it, and never with the token.
func TestSearchGitHubReposSaysWhatStopsIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := &repoStub{pages: map[string]int{"ghp_me": 2}}
	d := startRepoStub(t, g, nil)
	got, err := d.client.SearchGitHubRepos(ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Error == nil || got.Error.Kind != api.GitHubNoAccount || got.Repos == nil {
		t.Errorf("with no account: %+v", got)
	}
	creds := credentials.Store{Dir: d.paths.Credentials()}
	if err := creds.SaveGitHubToken("", "ghp_expired"); err != nil {
		t.Fatal(err)
	}
	if got = wholeSearch(t, d, "", ""); got.Error == nil || got.Error.Kind != api.GitHubBadToken || strings.Contains(got.Error.Message, "ghp_") {
		t.Errorf("with an expired login: %+v", got.Error)
	}
	if err := creds.SaveGitHubToken("", "ghp_me"); err != nil {
		t.Fatal(err)
	}
	if got = wholeSearch(t, d, "", ""); got.Error != nil || got.Read != 200 {
		t.Fatalf("after signing in again: read %d, %+v", got.Read, got.Error)
	}
	g.refuse.Store(http.StatusForbidden)
	if _, err := d.client.SearchGitHubRepos(ctx, "", "", true); err != nil {
		t.Fatal(err)
	}
	got = wholeSearch(t, d, "", "")
	if got.Error == nil || got.Error.Kind != api.GitHubRateLimited || got.Error.ResetAt == nil || got.Read != 200 {
		t.Errorf("rate limited: read %d, %+v; want the 200 read before it", got.Read, got.Error)
	}
}

// A daemon that stops takes a reading that is still going with it, rather
// than leaving it to ask GitHub on.
func TestStoppingEndsAReadingOfTheRepositories(t *testing.T) {
	t.Parallel()
	g := &repoStub{pages: map[string]int{"ghp_me": 7}, hold: make(chan struct{})}
	d := startRepoStub(t, g, map[string]string{"": "ghp_me"})
	t.Cleanup(func() { close(g.hold) }) // before the stub closes, which waits for its pages
	first, err := d.client.SearchGitHubRepos(context.Background(), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Reading {
		t.Fatal("the reading ended before the daemon was stopped")
	}
	d.stop()
	ls := &d.srv.repoLists
	ls.mu.Lock()
	defer ls.mu.Unlock()
	for _, l := range ls.by {
		if l.reading || !errors.Is(l.err, context.Canceled) {
			t.Errorf("after the stop: reading %t, error %v; want it cancelled and over", l.reading, l.err)
		}
	}
}
