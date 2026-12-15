package github_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/testutil"
)

// sshStub puts a fake `ssh` on PATH that answers `ssh -G <host>` from hosts,
// the way OpenSSH does, and records every host it is asked about so a test
// can tell what did and didn't shell out. A host it doesn't know resolves to
// itself, as an unaliased host does.
func sshStub(t *testing.T, hosts map[string]string) func() []string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "asked")
	script := "#!/bin/sh\nfor a; do h=$a; done\necho \"$h\" >> " + log + "\ncase \"$h\" in\n"
	for alias, host := range hosts {
		script += fmt.Sprintf("%s) echo 'hostname %s';;\n", alias, host)
	}
	script += "*) echo \"hostname $h\";;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		out, err := os.ReadFile(log)
		if err != nil {
			return nil
		}
		return strings.Fields(string(out))
	}
}

// ParseRemote reads the URL forms git writes, and resolves an SSH host alias
// — `Host github.com-work` in ~/.ssh/config, how people keep two GitHub
// accounts on two keys — to the host it really points at.
func TestParseRemote(t *testing.T) {
	asked := sshStub(t, map[string]string{
		"github.com-work": "github.com",
		"gh-personal":     "github.com",
		"work.github":     "codeberg.org",
		"gh-443":          "ssh.github.com",
	})

	for _, tc := range []struct {
		name   string
		remote string
		want   string // the repository, or "" when the remote isn't one
	}{
		{"canonical https", "https://github.com/acme/pawly.git", "acme/pawly"},
		{"https without .git", "https://github.com/acme/pawly", "acme/pawly"},
		{"https with an embedded token", "https://x-access-token:ghs_secret@github.com/acme/pawly.git", "acme/pawly"},
		{"scp-like", "git@github.com:acme/pawly.git", "acme/pawly"},
		{"scp-like with the newline git leaves on", "git@github.com:acme/pawly\n", "acme/pawly"},
		{"ssh URL", "ssh://git@github.com/acme/pawly.git", "acme/pawly"},
		{"ssh URL with a port", "ssh://git@github.com:22/acme/pawly.git", "acme/pawly"},
		{"a trailing slash and dots in the name", "https://github.com/acme/deep.name.repo/", "acme/deep.name.repo"},
		{"an alias resolving to github.com", "git@github.com-work:acme-work/widget.git", "acme-work/widget"},
		{"an alias that doesn't look like github.com at all", "gh-personal:acme/pawly.git", "acme/pawly"},
		{"an alias resolving elsewhere", "git@work.github:acme/pawly.git", ""},
		{"an alias to GitHub's ssh on port 443", "gh-443:acme/pawly.git", "acme/pawly"},
		{"GitHub's ssh on port 443 itself", "ssh://git@ssh.github.com:443/acme/pawly.git", "acme/pawly"},
		{"an https host, which ssh's aliases don't reach", "https://github.com-work/acme/pawly.git", ""},
		{"another forge", "git@gitlab.com:acme/pawly.git", ""},
		{"a local path", "/srv/git/pawly.git", ""},
		{"no remote at all", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, err := github.ParseRemote(tc.remote)
			if tc.want == "" {
				if !errors.Is(err, github.ErrNoRepo) {
					t.Fatalf("ParseRemote(%q) = %q, %v; want ErrNoRepo", tc.remote, repo, err)
				}
				return
			}
			if err != nil || repo.String() != tc.want {
				t.Fatalf("ParseRemote(%q) = %q, %v; want %q", tc.remote, repo, err, tc.want)
			}
		})
	}

	// The fast path matters: a remote already on github.com is the common
	// case, and it must not pay for a subprocess.
	if slices.Contains(asked(), "github.com") {
		t.Errorf("ssh -G was asked about github.com itself: %v", asked())
	}
}

// An empty origin says so as ErrNoOrigin, which is a different thing from an
// origin pointing somewhere that isn't GitHub.
func TestParseRemoteTellsNoOriginFromNotGitHub(t *testing.T) {
	sshStub(t, nil)
	if _, err := github.ParseRemote("  \n"); !errors.Is(err, github.ErrNoOrigin) {
		t.Errorf("ParseRemote(\"\") = %v, want ErrNoOrigin", err)
	}
	_, err := github.ParseRemote("git@gitlab.com:acme/pawly.git")
	var notGitHub *github.NotGitHubError
	if !errors.As(err, &notGitHub) || errors.Is(err, github.ErrNoOrigin) {
		t.Errorf("ParseRemote(gitlab) = %v, want a NotGitHubError and not ErrNoOrigin", err)
	}
	if notGitHub != nil && notGitHub.Remote != "git@gitlab.com:acme/pawly.git" {
		t.Errorf("Remote = %q, want the origin itself", notGitHub.Remote)
	}
}

// A token in an origin URL never reaches an error, a log or a response.
// There are real origins of the form https://x-access-token:<token>@…
func TestNotGitHubErrorRedactsCredentials(t *testing.T) {
	sshStub(t, nil)
	_, err := github.ParseRemote("https://x-access-token:ghs_realsecret@gitlab.com/acme/pawly.git")
	var notGitHub *github.NotGitHubError
	if !errors.As(err, &notGitHub) {
		t.Fatalf("ParseRemote() = %v, want a NotGitHubError", err)
	}
	if strings.Contains(err.Error(), "ghs_realsecret") || strings.Contains(notGitHub.Remote, "ghs_realsecret") {
		t.Errorf("error = %q, still carries the token", err)
	}
	if !strings.Contains(notGitHub.Remote, "gitlab.com/acme/pawly.git") {
		t.Errorf("Remote = %q, want the URL itself, minus the password", notGitHub.Remote)
	}
}

// The lookup is cached per host: RepoOf runs on every fleet and pull requests
// poll, and `ssh -G` is cheap but not free.
func TestAnAliasIsResolvedOnce(t *testing.T) {
	asked := sshStub(t, map[string]string{"github.com-cached": "github.com"})
	for range 3 {
		if _, err := github.ParseRemote("git@github.com-cached:acme/pawly.git"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(asked()); n != 1 {
		t.Errorf("ssh -G ran %d times, want 1: the per-host cache isn't holding", n)
	}
}

// Without ssh on PATH an alias is simply not GitHub — what AgentBox did
// before it resolved aliases at all — rather than an error.
func TestAnAliasWithoutSSHFallsBack(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir()) // no ~/.ssh/config to read in ssh's place
	if _, err := github.ParseRemote("git@github.com-nossh:acme/pawly.git"); !errors.Is(err, github.ErrNoRepo) {
		t.Errorf("ParseRemote() = %v, want ErrNoRepo", err)
	}
	if _, err := github.ParseRemote("git@github.com:acme/pawly.git"); err != nil {
		t.Errorf("ParseRemote() = %v, want github.com itself to need no ssh at all", err)
	}
}

// RepoOf reads the checkout's own origin, and tells a checkout with no origin
// from one whose origin isn't GitHub.
func TestRepoOf(t *testing.T) {
	sshStub(t, map[string]string{"github.com-repoof": "github.com"})
	testutil.GitEnv(t)
	root := t.TempDir()
	testutil.Git(t, root, "init", "-q", "-b", "main")

	if _, err := github.RepoOf(root); !errors.Is(err, github.ErrNoOrigin) {
		t.Errorf("RepoOf() with no origin = %v, want ErrNoOrigin", err)
	}
	testutil.Git(t, root, "remote", "add", "origin", "git@github.com-repoof:acme/pawly.git")
	repo, err := github.RepoOf(root)
	if err != nil || repo.String() != "acme/pawly" {
		t.Errorf("RepoOf() = %q, %v; want acme/pawly", repo, err)
	}
	if _, err := github.RepoOf(filepath.Join(root, "gone")); !errors.Is(err, github.ErrNoRepo) {
		t.Errorf("RepoOf() of a missing directory = %v, want ErrNoRepo", err)
	}
	// Git failing to read the remote (ENFILE, EMFILE, anything) says nothing
	// about whether there is one.
	for _, fault := range []error{syscall.ENFILE, syscall.EMFILE, errors.New("fatal: bad config line 1")} {
		undo := gitrepo.FailUnder(root, fault)
		_, err := github.RepoOf(root)
		undo()
		if err == nil || errors.Is(err, github.ErrNoRepo) {
			t.Errorf("RepoOf() with %v = %v, want an error that isn't ErrNoRepo", fault, err)
		}
	}
}

// stub answers the three calls a pull request lookup makes.
func stub(t *testing.T, pulls string, checks string) github.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls"):
			if r.URL.Path != "/repos/acme/pawly/commits/abc/pulls" {
				t.Errorf("asked %s, want the pull requests of commit abc", r.URL.Path)
			}
			if pulls == "" {
				// What GitHub says about a commit that was never pushed.
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"message":"No commit found for SHA: abc"}`))
				return
			}
			_, _ = w.Write([]byte(pulls))
		case strings.Contains(r.URL.Path, "/check-runs"):
			_, _ = w.Write([]byte(checks))
		case r.URL.Path == "/user":
			_, _ = w.Write([]byte(`{"login":"someone"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	return github.Client{Token: "test-token", BaseURL: srv.URL}
}

func TestPullRequestsWithCommit(t *testing.T) {
	ctx := context.Background()
	repo := github.Repo{Owner: "acme", Name: "pawly"}
	const open = `[{"number":7,"title":"Reminders page","state":"open","html_url":"https://github.com/acme/pawly/pull/7","draft":true,"comments":2,"updated_at":"2026-09-14T10:00:00Z","head":{"ref":"feat/reminders","sha":"abc"}}]`

	t.Run("checks all green", func(t *testing.T) {
		prs, err := stub(t, open, `{"total_count":2,"check_runs":[{"status":"completed","conclusion":"success"},{"status":"completed","conclusion":"success"}]}`).
			PullRequestsWithCommit(ctx, repo, "abc")
		if err != nil || len(prs) != 1 {
			t.Fatalf("PullRequestsWithCommit() = %+v, %v", prs, err)
		}
		pr := prs[0]
		if pr.Number != 7 || pr.State != "open" || !pr.Draft || pr.Checks != "passing" || pr.Comments != 2 || pr.HeadSHA != "abc" || pr.HeadBranch != "feat/reminders" {
			t.Errorf("PullRequestsWithCommit() = %+v", pr)
		}
	})

	t.Run("one failure makes it failing", func(t *testing.T) {
		prs, _ := stub(t, open, `{"total_count":2,"check_runs":[{"status":"completed","conclusion":"success"},{"status":"completed","conclusion":"failure"}]}`).
			PullRequestsWithCommit(ctx, repo, "abc")
		if pr := prs[0]; pr.Checks != "failing" {
			t.Errorf("Checks = %q, want failing", pr.Checks)
		}
	})

	t.Run("anything still running is pending", func(t *testing.T) {
		prs, _ := stub(t, open, `{"total_count":2,"check_runs":[{"status":"in_progress"},{"status":"completed","conclusion":"success"}]}`).
			PullRequestsWithCommit(ctx, repo, "abc")
		if pr := prs[0]; pr.Checks != "pending" {
			t.Errorf("Checks = %q, want pending", pr.Checks)
		}
	})

	t.Run("no checks is not a failure", func(t *testing.T) {
		prs, _ := stub(t, open, `{"total_count":0,"check_runs":[]}`).PullRequestsWithCommit(ctx, repo, "abc")
		if pr := prs[0]; pr.Checks != "" {
			t.Errorf("Checks = %q, want empty", pr.Checks)
		}
	})

	t.Run("a merged pull request says so", func(t *testing.T) {
		merged := strings.Replace(open, `"state":"open"`, `"state":"closed","merged_at":"2026-09-14T11:00:00Z"`, 1)
		prs, _ := stub(t, merged, `{"total_count":0}`).PullRequestsWithCommit(ctx, repo, "abc")
		if pr := prs[0]; pr.State != "merged" {
			t.Errorf("State = %q, want merged", pr.State)
		}
	})

	t.Run("a commit with no pull request is not an error", func(t *testing.T) {
		prs, err := stub(t, `[]`, `{}`).PullRequestsWithCommit(ctx, repo, "abc")
		if err != nil || len(prs) != 0 {
			t.Errorf("PullRequestsWithCommit() = %+v, %v; want none, nil", prs, err)
		}
	})

	t.Run("a commit GitHub never saw is not an error", func(t *testing.T) {
		prs, err := stub(t, "", `{}`).PullRequestsWithCommit(ctx, repo, "abc")
		if err != nil || len(prs) != 0 {
			t.Errorf("PullRequestsWithCommit() = %+v, %v; want none, nil", prs, err)
		}
	})

	t.Run("the most recently updated comes first", func(t *testing.T) {
		two := `[{"number":1,"state":"closed","updated_at":"2026-09-01T10:00:00Z","head":{"sha":"old"}},{"number":2,"state":"open","updated_at":"2026-09-20T10:00:00Z","head":{"sha":"abc"}}]`
		prs, _ := stub(t, two, `{"total_count":0}`).PullRequestsWithCommit(ctx, repo, "abc")
		if len(prs) != 2 || prs[0].Number != 2 {
			t.Errorf("PullRequestsWithCommit() = %+v, want #2 first", prs)
		}
	})
}

func TestRefusedTokenSaysWhatToDo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "Bad credentials"})
	}))
	defer srv.Close()
	_, err := github.Client{Token: "stale", BaseURL: srv.URL}.Login(context.Background())
	if err == nil || !strings.Contains(err.Error(), "agentbox auth github") {
		t.Errorf("Login() = %v, want it to name the command that fixes it", err)
	}
}

// PullRequests lists a repository's pull requests in one call, and enriches
// only the open ones with what the list endpoint doesn't carry — checks, diff
// size and comment count — in one GraphQL query rather than two REST calls
// each. A closed one is left as the list has it, since nobody is about to act
// on its history.
func TestPullRequestsListsAndEnrichesOnlyOpenOnes(t *testing.T) {
	ctx := context.Background()
	repo := github.Repo{Owner: "acme", Name: "pawly"}
	const openList = `[
		{"number":9,"title":"Open one","state":"open","html_url":"https://github.com/acme/pawly/pull/9","draft":false,"updated_at":"2026-09-15T10:00:00Z","base":{"ref":"main"},"head":{"ref":"agentbox/agent-02","sha":"def"}}
	]`
	const closedList = `[
		{"number":7,"title":"Merged one","state":"closed","merged_at":"2026-09-14T11:00:00Z","html_url":"https://github.com/acme/pawly/pull/7","base":{"ref":"main"},"head":{"ref":"agentbox/agent-01","sha":"abc"}}
	]`
	var sawDetail, sawChecksForClosed bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/pawly/pulls":
			if r.URL.Query().Get("state") == "open" {
				_, _ = w.Write([]byte(openList))
			} else {
				_, _ = w.Write([]byte(closedList))
			}
		case "/graphql":
			body, _ := io.ReadAll(r.Body)
			sawDetail = strings.Contains(string(body), "pr9: pullRequest(number: 9)")
			sawChecksForClosed = strings.Contains(string(body), "number: 7")
			_, _ = w.Write([]byte(`{"data":{"repository":{"pr9":{"additions":12,"deletions":3,"comments":{"totalCount":4},"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}}}}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	prs, err := github.Client{Token: "test-token", BaseURL: srv.URL}.PullRequests(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 {
		t.Fatalf("PullRequests() = %d pull requests, want 2", len(prs))
	}
	open := prs[0]
	if open.Number != 9 || open.Checks != "passing" || open.Additions != 12 || open.Deletions != 3 || open.Comments != 4 {
		t.Errorf("open pull request = %+v", open)
	}
	if open.BaseBranch != "main" || open.HeadBranch != "agentbox/agent-02" {
		t.Errorf("open pull request branches = %+v", open)
	}
	if !sawDetail {
		t.Error("never fetched the open pull request's detail")
	}
	merged := prs[1]
	if merged.Number != 7 || merged.State != "merged" || merged.Checks != "" || merged.Additions != 0 {
		t.Errorf("merged pull request = %+v, want no enrichment", merged)
	}
	if sawChecksForClosed {
		t.Error("fetched checks for a closed pull request")
	}
}

// Info reports whether the token can push, when GitHub says so, and which
// merge methods the repository accepts.
func TestInfoReportsPushAccessAndMergeMethods(t *testing.T) {
	ctx := context.Background()
	repo := github.Repo{Owner: "acme", Name: "pawly"}

	t.Run("known", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"default_branch":"main","allow_merge_commit":true,"allow_squash_merge":true,"allow_rebase_merge":false,"permissions":{"push":true}}`))
		}))
		defer srv.Close()
		info, err := github.Client{Token: "test-token", BaseURL: srv.URL}.Info(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		if !info.CanPush || !info.CanPushKnown || info.DefaultBranch != "main" {
			t.Errorf("Info() = %+v", info)
		}
		if !info.AllowMergeCommit || !info.AllowSquashMerge || info.AllowRebaseMerge {
			t.Errorf("Info() merge methods = %+v", info)
		}
	})

	t.Run("unknown when GitHub omits permissions", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"default_branch":"main"}`))
		}))
		defer srv.Close()
		info, err := github.Client{Token: "test-token", BaseURL: srv.URL}.Info(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		if info.CanPushKnown {
			t.Errorf("Info() = %+v, want CanPushKnown false without a permissions field", info)
		}
	})
}

// Merge sends the chosen method, and surfaces GitHub's own reason when it
// refuses: a conflict, a missing review, a protected branch.
func TestMerge(t *testing.T) {
	ctx := context.Background()
	repo := github.Repo{Owner: "acme", Name: "pawly"}

	t.Run("success sends the merge method", func(t *testing.T) {
		var gotMethod, gotSHA string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPut {
				t.Errorf("method = %s, want PUT", r.Method)
			}
			var body struct {
				MergeMethod string `json:"merge_method"`
				SHA         string `json:"sha"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotMethod, gotSHA = body.MergeMethod, body.SHA
			_, _ = w.Write([]byte(`{"sha":"abc","merged":true,"message":"Pull Request successfully merged"}`))
		}))
		defer srv.Close()
		err := github.Client{Token: "test-token", BaseURL: srv.URL}.Merge(ctx, repo, 9, github.MergeSquash, "head1")
		if err != nil {
			t.Fatal(err)
		}
		if gotMethod != "squash" {
			t.Errorf("merge_method = %q, want squash", gotMethod)
		}
		if gotSHA != "head1" {
			t.Errorf("sha = %q, want the head the user saw", gotSHA)
		}
	})

	t.Run("refusal explains why", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "At least 1 approving review is required by reviewers with write access."})
		}))
		defer srv.Close()
		err := github.Client{Token: "test-token", BaseURL: srv.URL}.Merge(ctx, repo, 9, github.MergeCommit, "")
		if err == nil || !strings.Contains(err.Error(), "approving review") {
			t.Errorf("Merge() = %v, want GitHub's own reason", err)
		}
	})

	t.Run("a token without write access says so", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "Resource not accessible by personal access token"})
		}))
		defer srv.Close()
		err := github.Client{Token: "read-only", BaseURL: srv.URL}.Merge(ctx, repo, 9, github.MergeCommit, "")
		if err == nil || !strings.Contains(err.Error(), "not accessible") || !strings.Contains(err.Error(), "agentbox auth github") {
			t.Errorf("Merge() = %v, want the token's own reason and the fix", err)
		}
	})
}

func TestMergeMethodValid(t *testing.T) {
	for method, want := range map[github.MergeMethod]bool{
		github.MergeCommit: true, github.MergeSquash: true, github.MergeRebase: true, "rewrite-history": false, "": false,
	} {
		if got := method.Valid(); got != want {
			t.Errorf("%q.Valid() = %v, want %v", method, got, want)
		}
	}
}

// What GitHub answers decides what a caller can say about it: 401 is the
// token, 404 and 403 are this account not being able to see the repository —
// GitHub hides a private repository rather than admitting it exists — and a
// rate limit is neither, since waiting fixes it and changing account doesn't.
func TestRefusalsAreToldApartByStatus(t *testing.T) {
	ctx := context.Background()
	repo := github.Repo{Owner: "acme", Name: "app"}
	for _, tc := range []struct {
		name      string
		status    int
		message   string
		rateLimit bool
		want      error
	}{
		{name: "a revoked token", status: http.StatusUnauthorized, message: "Bad credentials", want: github.ErrBadToken},
		{name: "a private repository of another org", status: http.StatusNotFound, message: "Not Found", want: github.ErrNoAccess},
		{name: "a repository the account is blocked from", status: http.StatusForbidden, message: "Resource not accessible by personal access token", want: github.ErrNoAccess},
		{name: "a rate limit", status: http.StatusForbidden, message: "API rate limit exceeded", rateLimit: true},
		{name: "anything else", status: http.StatusInternalServerError, message: "Server Error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.rateLimit {
					w.Header().Set("X-RateLimit-Remaining", "0")
				}
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": tc.message})
			}))
			defer srv.Close()
			_, err := github.Client{Token: "test-token", BaseURL: srv.URL}.PullRequests(ctx, repo)
			if err == nil {
				t.Fatal("PullRequests() = nil, want an error")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("PullRequests() = %v, want it to wrap %v", err, tc.want)
			}
			if tc.want == nil && (errors.Is(err, github.ErrNoAccess) || errors.Is(err, github.ErrBadToken)) {
				t.Errorf("PullRequests() = %v, want it to blame neither the token nor the account", err)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("PullRequests() = %v, want GitHub's own message in it", err)
			}
		})
	}
}

// Labels reads every page of a repository's labels, the list carries each pull
// request's labels, and SetPullRequestLabels replaces the whole set on the
// issue behind the pull request, an empty set as [] rather than null.
func TestLabels(t *testing.T) {
	t.Parallel()
	var put []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/acme/x/labels" && r.URL.Query().Get("page") == "1":
			var page []string
			for i := range 100 {
				page = append(page, fmt.Sprintf(`{"name":"l%d","color":"ededed"}`, i))
			}
			_, _ = w.Write([]byte("[" + strings.Join(page, ",") + "]"))
		case r.URL.Path == "/repos/acme/x/labels" && r.URL.Query().Get("page") == "2":
			_, _ = w.Write([]byte(`[{"name":"nightly","color":"5319e7","description":"Every night"}]`))
		case r.URL.Path == "/repos/acme/x/pulls":
			_, _ = w.Write([]byte(`[{"number":1,"state":"closed","labels":[{"name":"ci:full","color":"0e8a16"}],"head":{"sha":"a"}}]`))
		case r.URL.Path == "/repos/acme/x/issues/1/labels" && r.Method == http.MethodPut:
			var body struct {
				Labels []string `json:"labels"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Labels == nil {
				t.Errorf("PUT body: labels %v, err %v", body.Labels, err)
			}
			put = body.Labels
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Errorf("unexpected call %s %s", r.Method, r.URL)
		}
	}))
	defer srv.Close()
	c := github.Client{BaseURL: srv.URL}
	repo := github.Repo{Owner: "acme", Name: "x"}
	ctx := context.Background()

	labels, err := c.Labels(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(labels) != 101 || labels[100] != (github.Label{Name: "nightly", Color: "5319e7", Description: "Every night"}) {
		t.Errorf("Labels() = %d labels, last %+v", len(labels), labels[len(labels)-1])
	}
	prs, err := c.PullRequests(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := []github.Label{{Name: "ci:full", Color: "0e8a16"}}; !slices.Equal(prs[0].Labels, want) {
		t.Errorf("PullRequests() labels = %+v, want %+v", prs[0].Labels, want)
	}
	if got, err := c.SetPullRequestLabels(ctx, repo, 1, nil); err != nil || got == nil || len(put) != 0 {
		t.Errorf("SetPullRequestLabels(nil) = %v, %v; sent %v", got, err, put)
	}
}

// Every open pull request is listed, however long ago it moved, while closed
// and merged ones are one bounded page.
func TestPullRequestsPagesThroughEveryOpenOne(t *testing.T) {
	const open, closed = 250, 40
	item := func(n int, state string, day int) string {
		return fmt.Sprintf(`{"number":%d,"state":%q,"updated_at":"2026-%02d-%02dT10:00:00Z","user":{"login":"me"},"head":{"ref":"b%d","sha":"s%d"}}`,
			n, state, 1+day/28, 1+day%28, n, n)
	}
	var mu sync.Mutex
	var closedPages int
	var perPage []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/repos/acme/pawly/pulls" && q.Get("state") == "open":
			n, _ := strconv.Atoi(q.Get("per_page"))
			page, _ := strconv.Atoi(q.Get("page"))
			mu.Lock()
			perPage = append(perPage, q.Get("page"))
			mu.Unlock()
			var items []string
			for i := (page - 1) * n; i < min(page*n, open); i++ {
				items = append(items, item(i+1, "open", 300-i))
			}
			_, _ = w.Write([]byte("[" + strings.Join(items, ",") + "]"))
		case r.URL.Path == "/repos/acme/pawly/pulls" && q.Get("state") == "closed":
			mu.Lock()
			closedPages++
			mu.Unlock()
			var items []string
			for i := 0; i < closed; i++ {
				items = append(items, item(1000+i, "closed", 300-i))
			}
			n, _ := strconv.Atoi(q.Get("per_page"))
			_, _ = w.Write([]byte("[" + strings.Join(items[:min(n, closed)], ",") + "]"))
		case r.URL.Path == "/graphql":
			_, _ = w.Write([]byte(`{"data":{"repository":{}}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	prs, err := github.Client{Token: "test-token", BaseURL: srv.URL}.PullRequests(context.Background(), github.Repo{Owner: "acme", Name: "pawly"})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	var nOpen, nClosed int
	for _, pr := range prs {
		if seen[pr.Number] {
			t.Errorf("#%d listed twice", pr.Number)
		}
		seen[pr.Number] = true
		if pr.State == "open" {
			nOpen++
		} else {
			nClosed++
		}
	}
	if nOpen != open {
		t.Errorf("%d open pull requests listed, want all %d", nOpen, open)
	}
	if nClosed != 30 || closedPages != 1 {
		t.Errorf("%d closed ones from %d reads, want one page of 30", nClosed, closedPages)
	}
	if len(perPage) != 3 {
		t.Errorf("open pages read = %v, want 3", perPage)
	}
	if !slices.IsSortedFunc(prs, func(a, b github.PullRequest) int { return b.UpdatedAt.Compare(*a.UpdatedAt) }) {
		t.Error("not most recently updated first")
	}
}

func TestStackedPullRequests(t *testing.T) {
	ctx := context.Background()
	repo := github.Repo{Owner: "acme", Name: "pawly"}
	var patched struct {
		path, base string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if got := r.URL.Query().Get("base"); got != "agentbox/parent" || r.URL.Query().Get("state") != "open" {
				t.Errorf("query = %s, want the open ones onto agentbox/parent", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`[{"number":15,"state":"open","base":{"ref":"agentbox/parent"},"head":{"ref":"agentbox/child","sha":"c1"}}]`))
		case http.MethodPatch:
			var body struct {
				Base string `json:"base"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			patched.path, patched.base = r.URL.Path, body.Base
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	c := github.Client{Token: "test-token", BaseURL: srv.URL}
	prs, err := c.PullRequestsOnto(ctx, repo, "agentbox/parent")
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 1 || prs[0].Number != 15 || prs[0].HeadBranch != "agentbox/child" || prs[0].BaseBranch != "agentbox/parent" {
		t.Fatalf("PullRequestsOnto = %+v", prs)
	}
	if err := c.Retarget(ctx, repo, 15, "main"); err != nil {
		t.Fatal(err)
	}
	if patched.path != "/repos/acme/pawly/pulls/15" || patched.base != "main" {
		t.Errorf("Retarget sent %+v", patched)
	}
}

// PullRequestsFrom asks for the branch as owner:branch, open or not, and
// keeps only pull requests whose head really is that branch in the
// repository itself: a fork's branch of the same name isn't it.
func TestPullRequestsFrom(t *testing.T) {
	ctx := context.Background()
	var query url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/pawly/pulls" {
			http.NotFound(w, r)
			return
		}
		query = r.URL.Query()
		_, _ = w.Write([]byte(`[
{"number":9,"title":"Fork's","state":"open","created_at":"2026-12-10T12:00:00Z","updated_at":"2026-12-10T12:00:00Z","base":{"ref":"master","repo":{"full_name":"acme/pawly"}},"head":{"ref":"agentbox/fix","sha":"f1","repo":{"full_name":"someone/pawly"}}},
{"number":8,"title":"Ours","state":"open","html_url":"https://github.com/acme/pawly/pull/8","created_at":"2026-12-10T11:00:00Z","updated_at":"2026-12-10T11:30:00Z","base":{"ref":"master","repo":{"full_name":"acme/pawly"}},"head":{"ref":"agentbox/fix","sha":"a1","repo":{"full_name":"acme/pawly"}}},
{"number":3,"title":"Another branch","state":"closed","created_at":"2026-12-01T11:00:00Z","updated_at":"2026-12-01T11:30:00Z","base":{"ref":"master","repo":{"full_name":"acme/pawly"}},"head":{"ref":"agentbox/fixed","sha":"b1","repo":{"full_name":"acme/pawly"}}}
]`))
	}))
	t.Cleanup(srv.Close)
	c := github.Client{Token: "t", BaseURL: srv.URL}
	prs, err := c.PullRequestsFrom(ctx, github.Repo{Owner: "acme", Name: "pawly"}, "agentbox/fix")
	if err != nil {
		t.Fatal(err)
	}
	if query.Get("head") != "acme:agentbox/fix" || query.Get("state") != "all" {
		t.Errorf("asked with %v", query)
	}
	if len(prs) != 1 || prs[0].Number != 8 || prs[0].HeadSHA != "a1" || prs[0].CreatedAt == nil || !prs[0].CreatedAt.Equal(time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)) {
		t.Errorf("PullRequestsFrom() = %+v", prs)
	}
}
