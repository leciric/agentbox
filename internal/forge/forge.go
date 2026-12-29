// Package forge is what AgentBox needs from wherever a project's repository
// is hosted: its pull requests (GitLab's merge requests), their checks
// (GitLab's pipelines), merging one, its issues, the comments on a pull
// request, whose token it is, and which repository a git remote points at.
//
// The daemon talks to a Forge and never to one host's API directly.
// internal/github is the GitHub implementation, internal/gitlab the GitLab
// one, and internal/forges picks between them from a project's remote. The
// types here are the ones internal/github has always used (it aliases them),
// so its behaviour and its callers' did not change when the interface came in
// front of it.
//
// A Forge is bound to one host and one token: a GitLab client for
// gitlab.example.com never reads gitlab.com. Repo is the repository on that
// host, as owner and name; GitLab's owner can be a nested group path
// (group/subgroup).
package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Kind is which forge software a host runs.
type Kind string

const (
	GitHub Kind = "github"
	GitLab Kind = "gitlab"
	// Bitbucket is Bitbucket Cloud. Nothing implements it yet; it is named so
	// the remote parsing and the API can say "not yet" rather than "unknown".
	Bitbucket Kind = "bitbucket"
)

// Name is how a person would write the kind.
func (k Kind) Name() string {
	switch k {
	case GitLab:
		return "GitLab"
	case Bitbucket:
		return "Bitbucket"
	default:
		return "GitHub"
	}
}

// Noun is what the kind calls a pull request.
func (k Kind) Noun() string {
	if k == GitLab {
		return "merge request"
	}
	return "pull request"
}

// Repo is a repository on a forge, as owner and name.
type Repo struct{ Owner, Name string }

func (r Repo) String() string { return r.Owner + "/" + r.Name }

// Remote is a repository and where it lives: which forge, on which host.
type Remote struct {
	Kind Kind
	Host string
	Repo Repo
}

// Forge is one host's API, with one token.
type Forge interface {
	// Kind is the software the host runs.
	Kind() Kind
	// Login is the user the token belongs to.
	Login(ctx context.Context) (string, error)

	// PullRequests lists a repository's pull requests, most recently updated
	// first: every open one, and the most recently closed and merged.
	PullRequests(ctx context.Context, repo Repo) ([]PullRequest, error)
	// PullRequestsWithCommit is the pull requests whose branch carries commit,
	// or none when the forge has never seen it.
	PullRequestsWithCommit(ctx context.Context, repo Repo, commit string) ([]PullRequest, error)
	// PullRequestByNumber reads one fresh, with its checks.
	PullRequestByNumber(ctx context.Context, repo Repo, number int) (*PullRequest, error)
	// PullRequestDetail reads one with its description and every check.
	PullRequestDetail(ctx context.Context, repo Repo, number int) (PullRequestDetail, error)
	// PullRequestFiles is the files one changes, with their diffs.
	PullRequestFiles(ctx context.Context, repo Repo, number int) ([]PullFile, bool, error)
	// PullRequestStates is where the numbered pull requests, and those of the
	// branches, stand.
	PullRequestStates(ctx context.Context, repo Repo, numbers []int, branches []string) (map[int]PRState, map[string][]PRState, error)
	// WatchPullRequests is one look for the pull request watch: open ones,
	// with whether they conflict, their checks and their review.
	WatchPullRequests(ctx context.Context, repo Repo, numbers []int) (Watch, error)
	// CreatePullRequest opens one.
	CreatePullRequest(ctx context.Context, repo Repo, pr NewPullRequest) (PullRequest, error)

	// Info is what the repository allows a merge to do.
	Info(ctx context.Context, repo Repo) (RepoInfo, error)
	// Merge merges a pull request, with the forge's own reason when refused.
	Merge(ctx context.Context, repo Repo, number int, method MergeMethod, sha string) error

	// Labels, PullRequestLabels and SetPullRequestLabels read and set labels.
	Labels(ctx context.Context, repo Repo) ([]Label, error)
	PullRequestLabels(ctx context.Context, repo Repo, number int) ([]Label, error)
	SetPullRequestLabels(ctx context.Context, repo Repo, number int, names []string) ([]Label, error)

	// Comments is the conversation on a pull request, oldest first, without
	// the forge's own system notes; AddComment adds to it.
	Comments(ctx context.Context, repo Repo, number int) ([]Comment, error)
	AddComment(ctx context.Context, repo Repo, number int, body string) (Comment, error)

	// Issues lists open issues, most recently updated first, only those
	// carrying label when one is given; Issue reads one with its comments,
	// refusing a pull request's number; CreateIssue opens one.
	Issues(ctx context.Context, repo Repo, label string) ([]Issue, error)
	Issue(ctx context.Context, repo Repo, number int) (Issue, []IssueComment, error)
	CreateIssue(ctx context.Context, repo Repo, issue NewIssue) (Issue, error)

	// Lookup is what a number names, read in one request, for a link that is
	// pointed at: a pull request with its checks, or an issue. isPull says
	// which one is meant where the forge numbers them apart (GitLab); GitHub
	// numbers them together and answers with whichever it is.
	Lookup(ctx context.Context, repo Repo, number int, isPull bool) (Reference, error)

	// Image fetches an image a pull request's description links to, with the
	// token when the forge hosts it. ErrUnsupported when the forge has none.
	Image(ctx context.Context, repo Repo, src string) (*http.Response, error)
}

// What a forge's refusals mean, so a caller can tell "you are not this
// account" from "this account isn't in that repository" without reading the
// message. Each implementation keeps errors of its own, with its own words,
// that match these with errors.Is (Sentinel).
var (
	// ErrBadToken is the token itself refused (401).
	ErrBadToken = errors.New("the forge refused the token")
	// ErrNoAccess is the token working, but not for this (403 or 404).
	ErrNoAccess = errors.New("this account can't see it")
	// ErrNoCommit is the forge not having a commit: it was never pushed.
	ErrNoCommit = errors.New("the forge has no such commit")
	// ErrRateLimited is what a RateLimitError matches.
	ErrRateLimited = errors.New("rate limited")
	// ErrUnsupported is something this forge can't do (yet).
	ErrUnsupported = errors.New("not supported on this forge")
)

// Sentinel is an error with its own message that errors.Is also matches
// against kind, so github.ErrBadToken still reads "GitHub refused the token"
// while a caller holding only a Forge checks forge.ErrBadToken.
func Sentinel(message string, kind error) error { return &sentinel{message, kind} }

type sentinel struct {
	message string
	kind    error
}

func (s *sentinel) Error() string        { return s.message }
func (s *sentinel) Is(target error) bool { return target == s.kind }

// RateLimitError is a forge saying to slow down. Until is when it's worth
// asking again.
type RateLimitError struct {
	Until   time.Time
	Message string
	// Forge names whose limit it is; "" is GitHub, whose limit this was first.
	Forge string
	// Low is a caller holding a background read back itself, with the budget
	// not spent but nearly.
	Low bool
}

func (e *RateLimitError) Error() string {
	who := e.Forge
	if who == "" {
		who = "GitHub"
	}
	if who == "GitHub" {
		return fmt.Sprintf("GitHub's rate limit for this account: %s; AgentBox reads GitHub again at %s", e.Message, e.Until.Local().Format("15:04"))
	}
	return fmt.Sprintf("%s's rate limit: %s (until %s)", who, e.Message, e.Until.Format(time.RFC3339))
}

func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimited }
