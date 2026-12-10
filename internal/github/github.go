// Package github reads what GitHub knows about a repository's pull
// requests, and can merge one: whether the checks on it are green, whether
// the token can write to the repository, and the actual reason when a merge
// is refused.
//
// It talks to the REST API with the token AgentBox shares, so the host needs no
// `gh` installed. Agents get the same token in their environment and use `gh`
// there; this is only for what AgentBox shows about them.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

// What GitHub's refusals mean, so a caller can tell "you are not this account"
// from "this account isn't in that repository" without reading the message.
// ErrNoRepo, the project having no GitHub repository at all, is in remote.go.
var (
	// ErrBadToken is the token itself being refused (401): revoked, expired,
	// or pasted wrong. Any other account would fail the same way.
	ErrBadToken = errors.New("GitHub refused the token")
	// ErrNoAccess is the token working, but not for this: GitHub answers 404
	// for a private repository the account isn't in — it hides it rather than
	// admitting it exists — and 403 when the account is blocked from it. Both
	// mean the same thing to a user: another account might see it.
	ErrNoAccess = errors.New("this GitHub account can't see it")
	// ErrNoCommit is GitHub not having a commit (422): it was never pushed,
	// which for an agent's newest commit is ordinary rather than a failure.
	ErrNoCommit = errors.New("GitHub has no such commit")
)

// Repo is a GitHub repository, as owner and name. remote.go finds one from a
// git remote.
type Repo struct{ Owner, Name string }

func (r Repo) String() string { return r.Owner + "/" + r.Name }

// PullRequest is what AgentBox shows about a pull request.
type PullRequest struct {
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	State     string     `json:"state"`  // open, closed or merged
	Checks    string     `json:"checks"` // passing, failing, pending, or "" when there are none
	URL       string     `json:"url"`
	Draft     bool       `json:"draft,omitempty"`
	Additions int        `json:"additions,omitempty"`
	Deletions int        `json:"deletions,omitempty"`
	Comments  int        `json:"comments,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	// CreatedAt is when it was opened; only PullRequestsFrom reads it.
	CreatedAt *time.Time `json:"createdAt,omitempty"`
	// BaseBranch and HeadBranch are what it would merge into, and its own
	// branch.
	BaseBranch string `json:"baseBranch,omitempty"`
	HeadBranch string `json:"headBranch,omitempty"`
	// Fork is set when its head branch lives in another repository (a fork,
	// or one since deleted): that branch is not one of this repository's, so
	// nothing can stand on it.
	Fork bool `json:"fork,omitempty"`
	// HeadSHA is the commit its branch is at, which is what ties it to an
	// agent: the branch it was pushed to can be called anything.
	HeadSHA string `json:"headSha,omitempty"`
	// Author is who opened it: their GitHub login, and avatar when GitHub
	// sent one. Empty when GitHub reports no user for it, which happens for a
	// pull request whose account was since deleted.
	Author       string `json:"author,omitempty"`
	AuthorAvatar string `json:"authorAvatar,omitempty"`
	// Labels are the labels on it, in GitHub's order.
	Labels []Label `json:"labels,omitempty"`
}

// Label is one of a repository's labels: its name, its colour as six hex
// digits with no #, and what it is for, when someone said.
type Label struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
}

// rawPR is a pull request as GitHub's API shapes it, whichever endpoint sent
// it. The list endpoint leaves Additions, Deletions and Comments at zero;
// only the single pull request endpoint fills them in.
type rawPR struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	HTMLURL   string    `json:"html_url"`
	Draft     bool      `json:"draft"`
	Comments  int       `json:"comments"`
	Additions int       `json:"additions"`
	Deletions int       `json:"deletions"`
	UpdatedAt time.Time `json:"updated_at"`
	CreatedAt time.Time `json:"created_at"`
	MergedAt  *string   `json:"merged_at"`
	Labels    []Label   `json:"labels"`
	User      *struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	} `json:"user"`
	Base struct {
		Ref  string   `json:"ref"`
		Repo *rawRepo `json:"repo"`
	} `json:"base"`
	Head struct {
		Ref  string   `json:"ref"`
		SHA  string   `json:"sha"`
		Repo *rawRepo `json:"repo"` // null once its fork is deleted
	} `json:"head"`
}

type rawRepo struct {
	FullName string `json:"full_name"`
}

// fork reports whether the head branch is in another repository than the base.
func (pr rawPR) fork() bool {
	return pr.Head.Repo == nil || (pr.Base.Repo != nil && !strings.EqualFold(pr.Head.Repo.FullName, pr.Base.Repo.FullName))
}

func (pr rawPR) pullRequest() PullRequest {
	out := PullRequest{
		Number: pr.Number, Title: pr.Title, State: pr.State, URL: pr.HTMLURL,
		Draft: pr.Draft, Comments: pr.Comments, Additions: pr.Additions, Deletions: pr.Deletions,
		UpdatedAt: &pr.UpdatedAt, BaseBranch: pr.Base.Ref, HeadBranch: pr.Head.Ref, Fork: pr.fork(), HeadSHA: pr.Head.SHA,
		Labels: pr.Labels,
	}
	if pr.User != nil {
		out.Author, out.AuthorAvatar = pr.User.Login, pr.User.AvatarURL
	}
	if pr.MergedAt != nil && *pr.MergedAt != "" {
		out.State = "merged"
	}
	return out
}

// Client reads the GitHub API with AgentBox's shared token.
type Client struct {
	Token string
	HTTP  *http.Client
	// BaseURL is the API root; tests point it at a stub.
	BaseURL string
}

const defaultBaseURL = "https://api.github.com"

// apiRoot is where the API lives. AGENTBOX_GITHUB_API points it somewhere else,
// which is how the demo runs point at a stub instead of the real GitHub.
func apiRoot() string {
	if base := strings.TrimRight(os.Getenv("AGENTBOX_GITHUB_API"), "/"); base != "" {
		return base
	}
	return defaultBaseURL
}

// do sends a request and decodes its JSON response. A nil body sends none; a
// nil out discards the response instead of decoding it.
func (c Client) do(ctx context.Context, method, path string, body, out any) error {
	data, _, err := c.send(ctx, method, path, body)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// get is do with no body, for the common read.
func (c Client) get(ctx context.Context, path string, out any) error {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// apiError turns a non-2xx response into an error that says what went wrong,
// using GitHub's own message when it sent one — a merge conflict, a check
// that hasn't passed, a missing review — not just the status code. The status
// also decides which of ErrBadToken and ErrNoAccess it wraps, so a caller can
// say whose problem it is.
func apiError(path string, res *http.Response) error {
	data, _ := io.ReadAll(res.Body)
	return apiErrorOf(path, res, data)
}

// apiErrorOf is apiError for a response whose body has been read already.
func apiErrorOf(path string, res *http.Response, data []byte) error {
	var body struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		// Not every non-2xx response is JSON (a proxy's error page, for
		// example); fall back to the raw body as the message.
		body.Message = strings.TrimSpace(string(data))
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		if body.Message != "" {
			return fmt.Errorf("%w (%s): %s — check agentbox auth github", ErrBadToken, res.Status, body.Message)
		}
		return fmt.Errorf("%w (%s): check agentbox auth github", ErrBadToken, res.Status)
	case res.StatusCode == http.StatusUnprocessableEntity && strings.HasPrefix(body.Message, "No commit found"):
		return fmt.Errorf("%w: %s", ErrNoCommit, body.Message)
	case res.StatusCode == http.StatusForbidden, res.StatusCode == http.StatusNotFound:
		if body.Message != "" {
			return &refusal{fmt.Errorf("%w: %s (%s): %s — check agentbox auth github", ErrNoAccess, path, res.Status, body.Message), body.Message}
		}
		return fmt.Errorf("%w: %s (%s) — check agentbox auth github", ErrNoAccess, path, res.Status)
	case body.Message != "":
		return &StatusError{Code: res.StatusCode, Message: body.Message, err: fmt.Errorf("GitHub %s for %s: %s", res.Status, path, body.Message)}
	default:
		return &StatusError{Code: res.StatusCode, err: fmt.Errorf("GitHub %s for %s", res.Status, path)}
	}
}

// StatusError is any other answer GitHub refused with: its status and its
// own message, for a caller that acts on why (a merge refused for now, or
// for good).
type StatusError struct {
	Code    int
	Message string
	err     error
}

func (e *StatusError) Error() string { return e.err.Error() }

// refusal is a 403 or 404 with GitHub's own reason, kept apart so a caller
// whose read just worked can say the reason without "can't see it".
type refusal struct {
	err    error
	reason string
}

func (r *refusal) Error() string { return r.err.Error() }
func (r *refusal) Unwrap() error { return r.err }

// Refused is GitHub's own reason for a 403 or 404, or "" for any other error.
// After a read of the same repository worked, a refusal is about what the
// account may do — add a label only maintainers may — not about seeing it.
func Refused(err error) string {
	var r *refusal
	if errors.As(err, &r) {
		return r.reason
	}
	return ""
}

// Login is the account the token belongs to, for the Setup page.
func (c Client) Login(ctx context.Context) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	if err := c.get(ctx, "/user", &user); err != nil {
		return "", err
	}
	return user.Login, nil
}

// PullRequestsWithCommit returns the repository's pull requests whose branch
// carries commit, most recently updated first, or none when GitHub has never
// seen the commit. It is how an agent's pull request is found when the list
// page doesn't carry it: by what the agent committed, not by a branch name,
// since an agent's work gets pushed under whatever name suits it.
func (c Client) PullRequestsWithCommit(ctx context.Context, repo Repo, commit string) ([]PullRequest, error) {
	var list []rawPR
	path := fmt.Sprintf("/repos/%s/%s/commits/%s/pulls",
		url.PathEscape(repo.Owner), url.PathEscape(repo.Name), url.PathEscape(commit))
	if err := c.get(ctx, path, &list); err != nil {
		if errors.Is(err, ErrNoCommit) {
			return nil, nil
		}
		return nil, err
	}
	slices.SortStableFunc(list, func(a, b rawPR) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	out := make([]PullRequest, 0, len(list))
	for _, raw := range list {
		item := raw.pullRequest()
		if raw.Head.SHA != "" {
			item.Checks = c.checks(ctx, repo, raw.Head.SHA)
		}
		out = append(out, item)
	}
	return out, nil
}

// pullRequestPageSize bounds how many of a repository's most recently moved
// closed and merged pull requests PullRequests returns.
const pullRequestPageSize = 30

// openPageSize is GitHub's largest page; openPageLimit stops a runaway
// repository from paging forever (5,000 open pull requests).
const (
	openPageSize  = 100
	openPageLimit = 50
)

// openPullRequests reads every open pull request, page by page.
func (c Client) openPullRequests(ctx context.Context, repo Repo) ([]rawPR, error) {
	var all []rawPR
	for page := 1; page <= openPageLimit; page++ {
		var list []rawPR
		path := fmt.Sprintf("/repos/%s/%s/pulls?state=open&sort=updated&direction=desc&per_page=%d&page=%d",
			url.PathEscape(repo.Owner), url.PathEscape(repo.Name), openPageSize, page)
		if err := c.get(ctx, path, &list); err != nil {
			return nil, err
		}
		all = append(all, list...)
		if len(list) < openPageSize {
			break
		}
	}
	return all, nil
}

// PullRequests lists a repository's pull requests, most recently updated
// first: every open one, however long ago it moved, and the most recently
// updated closed and merged ones. Open ones are enriched with
// their checks, comment count and diff size, which the list endpoint doesn't
// carry, from one GraphQL query; closed and
// merged ones keep whatever the list already had, since nobody is about to
// act on their history.
func (c Client) PullRequests(ctx context.Context, repo Repo) ([]PullRequest, error) {
	var open, closed []rawPR
	var openErr, closedErr error
	var lg errgroup.Group
	lg.Go(func() error {
		open, openErr = c.openPullRequests(ctx, repo)
		return nil
	})
	lg.Go(func() error {
		path := fmt.Sprintf("/repos/%s/%s/pulls?state=closed&sort=updated&direction=desc&per_page=%d",
			url.PathEscape(repo.Owner), url.PathEscape(repo.Name), pullRequestPageSize)
		closedErr = c.get(ctx, path, &closed)
		return nil
	})
	_ = lg.Wait()
	if err := errors.Join(openErr, closedErr); err != nil {
		return nil, err
	}
	list := append(open, closed...)
	// A pull request that closed between the two reads is in both, and one
	// that moved while the pages were read can be on two of them.
	seen := map[int]bool{}
	list = slices.DeleteFunc(list, func(raw rawPR) bool {
		dup := seen[raw.Number]
		seen[raw.Number] = true
		return dup
	})
	slices.SortStableFunc(list, func(a, b rawPR) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	out := make([]PullRequest, len(list))
	var numbers []int
	for i, raw := range list {
		out[i] = raw.pullRequest()
		if out[i].State == "open" {
			numbers = append(numbers, out[i].Number)
		}
	}
	// What the list endpoint leaves out — checks, diff size, comments — was
	// two more REST calls per open pull request, on every re-read: a project
	// with twenty open pull requests spent forty-odd of the account's 5,000 an
	// hour every half a minute the app was open. One GraphQL query reads it
	// for all of them. It never fails the list: a pull request whose checks
	// couldn't be read is still worth listing.
	if stats, err := c.openStats(ctx, repo, numbers); err == nil {
		for i := range out {
			if st, ok := stats[out[i].Number]; ok {
				out[i].Checks, out[i].Additions, out[i].Deletions, out[i].Comments = st.checks, st.additions, st.deletions, st.comments
			}
		}
	}
	return out, nil
}

// statsPerQuery bounds how many pull requests one openStats query asks for.
const statsPerQuery = 100

type prStats struct {
	checks                         string
	additions, deletions, comments int
}

// openStats reads the checks, diff size and comment count of the pull
// requests numbered, in one GraphQL query per hundred.
func (c Client) openStats(ctx context.Context, repo Repo, numbers []int) (map[int]prStats, error) {
	out := map[int]prStats{}
	for len(numbers) > 0 {
		batch := numbers[:min(len(numbers), statsPerQuery)]
		numbers = numbers[len(batch):]
		var b strings.Builder
		b.WriteString("query($owner: String!, $name: String!) {\n  repository(owner: $owner, name: $name) {\n")
		for _, n := range batch {
			fmt.Fprintf(&b, "    pr%d: pullRequest(number: %d) { additions deletions comments { totalCount } commits(last: 1) { nodes { commit { statusCheckRollup { state } } } } }\n", n, n)
		}
		b.WriteString("  }\n}\n")
		var res struct {
			Data struct {
				Repository map[string]*struct {
					Additions int `json:"additions"`
					Deletions int `json:"deletions"`
					Comments  struct {
						TotalCount int `json:"totalCount"`
					} `json:"comments"`
					Commits struct {
						Nodes []struct {
							Commit struct {
								Rollup *struct {
									State string `json:"state"`
								} `json:"statusCheckRollup"`
							} `json:"commit"`
						} `json:"nodes"`
					} `json:"commits"`
				} `json:"repository"`
			} `json:"data"`
		}
		if _, err := c.graphQL(ctx, map[string]any{
			"query":     b.String(),
			"variables": map[string]string{"owner": repo.Owner, "name": repo.Name},
		}, &res); err != nil {
			return nil, err
		}
		for _, n := range batch {
			pr := res.Data.Repository["pr"+strconv.Itoa(n)]
			if pr == nil {
				continue
			}
			st := prStats{additions: pr.Additions, deletions: pr.Deletions, comments: pr.Comments.TotalCount}
			if nodes := pr.Commits.Nodes; len(nodes) > 0 && nodes[0].Commit.Rollup != nil {
				st.checks = rollupWord(nodes[0].Commit.Rollup.State)
			}
			out[n] = st
		}
	}
	return out, nil
}

// PullRequestByNumber reads one pull request fresh, for a check right before
// merging it: whether it's still open, and not a draft.
func (c Client) PullRequestByNumber(ctx context.Context, repo Repo, number int) (*PullRequest, error) {
	var raw rawPR
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), number)
	if err := c.get(ctx, path, &raw); err != nil {
		return nil, err
	}
	out := raw.pullRequest()
	if raw.Head.SHA != "" {
		out.Checks = c.checks(ctx, repo, raw.Head.SHA)
	}
	return &out, nil
}

// checks folds a commit's check runs into one word. It never fails the call:
// a pull request with unknown checks is still worth showing.
func (c Client) checks(ctx context.Context, repo Repo, sha string) string {
	runs, err := c.checkRuns(ctx, repo, sha)
	if err != nil {
		return ""
	}
	return foldChecks(runs)
}

// RepoInfo is what a repository allows: whether the token can push to it,
// and so merge into it, when GitHub says so, and which merge methods it
// accepts.
type RepoInfo struct {
	DefaultBranch string
	// CanPush is whether the token can push to this repository. CanPushKnown
	// is false when GitHub didn't say so — some fine-grained and GitHub App
	// tokens omit the field — in which case CanPush isn't meaningful.
	CanPush          bool
	CanPushKnown     bool
	AllowMergeCommit bool
	AllowSquashMerge bool
	AllowRebaseMerge bool
}

// Info reads what a repository allows a merge to do.
func (c Client) Info(ctx context.Context, repo Repo) (RepoInfo, error) {
	var out struct {
		DefaultBranch    string `json:"default_branch"`
		AllowMergeCommit bool   `json:"allow_merge_commit"`
		AllowSquashMerge bool   `json:"allow_squash_merge"`
		AllowRebaseMerge bool   `json:"allow_rebase_merge"`
		Permissions      *struct {
			Push bool `json:"push"`
		} `json:"permissions"`
	}
	path := fmt.Sprintf("/repos/%s/%s", url.PathEscape(repo.Owner), url.PathEscape(repo.Name))
	if err := c.get(ctx, path, &out); err != nil {
		return RepoInfo{}, err
	}
	info := RepoInfo{
		DefaultBranch:    out.DefaultBranch,
		AllowMergeCommit: out.AllowMergeCommit,
		AllowSquashMerge: out.AllowSquashMerge,
		AllowRebaseMerge: out.AllowRebaseMerge,
	}
	if out.Permissions != nil {
		info.CanPush, info.CanPushKnown = out.Permissions.Push, true
	}
	return info, nil
}

// MergeMethod is how a pull request's commits join its base branch.
type MergeMethod string

const (
	MergeCommit MergeMethod = "merge"
	MergeSquash MergeMethod = "squash"
	MergeRebase MergeMethod = "rebase"
)

// Valid reports whether m is one of the merge methods GitHub accepts.
func (m MergeMethod) Valid() bool {
	switch m {
	case MergeCommit, MergeSquash, MergeRebase:
		return true
	}
	return false
}

// Merge merges a pull request. GitHub explains why when it refuses: a merge
// conflict, a required check that hasn't passed, a missing review, a
// protected branch, or a token without write access. GitHub also refuses a
// draft, or one closed or merged already (405), and, with sha, one whose head
// is no longer sha (409): what the user saw is what is merged.
func (c Client) Merge(ctx context.Context, repo Repo, number int, method MergeMethod, sha string) error {
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/merge", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), number)
	body := struct {
		MergeMethod string `json:"merge_method,omitempty"`
		SHA         string `json:"sha,omitempty"`
	}{MergeMethod: string(method), SHA: sha}
	return c.do(ctx, http.MethodPut, path, body, nil)
}

// ClosePullRequest closes a pull request without merging it.
func (c Client) ClosePullRequest(ctx context.Context, repo Repo, number int) error {
	body := struct {
		State string `json:"state"`
	}{State: "closed"}
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), number), body, nil)
}

// labelPages bounds how many pages of 100 Labels reads: a repository with more
// than 500 labels shows its first 500.
const labelPages = 5

// Labels lists a repository's labels, for picking one to put on a pull
// request.
func (c Client) Labels(ctx context.Context, repo Repo) ([]Label, error) {
	out := []Label{}
	for page := 1; page <= labelPages; page++ {
		var list []Label
		path := fmt.Sprintf("/repos/%s/%s/labels?per_page=100&page=%d", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), page)
		if err := c.get(ctx, path, &list); err != nil {
			return nil, err
		}
		out = append(out, list...)
		if len(list) < 100 {
			break
		}
	}
	return out, nil
}

// PullRequestLabels reads the labels on a pull request fresh. GitHub keeps a
// pull request's labels on the issue behind it, so that is what is read.
func (c Client) PullRequestLabels(ctx context.Context, repo Repo, number int) ([]Label, error) {
	out := []Label{}
	path := fmt.Sprintf("/repos/%s/%s/issues/%d/labels?per_page=100", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), number)
	return out, c.get(ctx, path, &out)
}

// SetPullRequestLabels replaces a pull request's labels with names, and
// returns them as GitHub now has them. Replacing the whole set, rather than
// adding and removing one by one, makes taking off a label someone else
// already took off a no-op rather than a 404.
func (c Client) SetPullRequestLabels(ctx context.Context, repo Repo, number int, names []string) ([]Label, error) {
	if names == nil {
		names = []string{}
	}
	body := struct {
		Labels []string `json:"labels"`
	}{Labels: names}
	out := []Label{}
	path := fmt.Sprintf("/repos/%s/%s/issues/%d/labels", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), number)
	return out, c.do(ctx, http.MethodPut, path, body, &out)
}

// PullRequestsOnto lists the open pull requests whose base is branch: the
// ones stacked on it, which merging the pull request from branch leaves
// pointing at a branch that is done.
func (c Client) PullRequestsOnto(ctx context.Context, repo Repo, branch string) ([]PullRequest, error) {
	var list []rawPR
	path := fmt.Sprintf("/repos/%s/%s/pulls?state=open&base=%s&per_page=%d",
		url.PathEscape(repo.Owner), url.PathEscape(repo.Name), url.QueryEscape(branch), openPageSize)
	if err := c.get(ctx, path, &list); err != nil {
		return nil, err
	}
	out := make([]PullRequest, len(list))
	for i, pr := range list {
		out[i] = pr.pullRequest()
	}
	return out, nil
}

// PullRequestsFrom lists the pull requests, open or not, whose head is
// branch in the repository itself (not a fork's branch of that name), most
// recently opened first. It is how an agent's pull request is found when
// its commits can't be: a pool agent's branch that never came back to this
// machine, say.
func (c Client) PullRequestsFrom(ctx context.Context, repo Repo, branch string) ([]PullRequest, error) {
	var list []rawPR
	path := fmt.Sprintf("/repos/%s/%s/pulls?state=all&head=%s&sort=created&direction=desc&per_page=%d",
		url.PathEscape(repo.Owner), url.PathEscape(repo.Name), url.QueryEscape(repo.Owner+":"+branch), pullRequestPageSize)
	if err := c.get(ctx, path, &list); err != nil {
		return nil, err
	}
	out := make([]PullRequest, 0, len(list))
	for _, raw := range list {
		if raw.Head.Ref != branch || raw.fork() {
			continue
		}
		item := raw.pullRequest()
		if !raw.CreatedAt.IsZero() {
			created := raw.CreatedAt
			item.CreatedAt = &created
		}
		out = append(out, item)
	}
	return out, nil
}

// Retarget points a pull request at another base branch.
func (c Client) Retarget(ctx context.Context, repo Repo, number int, base string) error {
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), number)
	body := struct {
		Base string `json:"base"`
	}{Base: base}
	return c.do(ctx, http.MethodPatch, path, body, nil)
}

// UserRepo is a repository the token's account can push to (UserRepos).
type UserRepo struct {
	FullName    string    `json:"full_name"`
	Description string    `json:"description"`
	Private     bool      `json:"private"`
	PushedAt    time.Time `json:"pushed_at"`
	CloneURL    string    `json:"clone_url"`
	Permissions struct {
		Push bool `json:"push"`
	} `json:"permissions"`
}

// userRepoPages is how many pages of a hundred UserRepos reads: the
// repositories someone works on are the recently pushed ones, and a list
// longer than this is searched by name, not scrolled.
const userRepoPages = 3

// UserRepos lists the repositories the token's account owns, collaborates on
// or reaches through an organisation and can push to, most recently pushed
// first: what someone might make their first project of.
func (c Client) UserRepos(ctx context.Context) ([]UserRepo, error) {
	var out []UserRepo
	for page := 1; page <= userRepoPages; page++ {
		var batch []UserRepo
		path := fmt.Sprintf("/user/repos?affiliation=owner,collaborator,organization_member&sort=pushed&per_page=100&page=%d", page)
		if err := c.get(ctx, path, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			if r.Permissions.Push {
				out = append(out, r)
			}
		}
		if len(batch) < 100 {
			break
		}
	}
	return out, nil
}
