package forge

import "time"

// PullRequest is what AgentBox shows about a pull request (a GitLab merge
// request: Number is its iid, the number people write as !12).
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
	// Head is whose repository that is, read for a fork's.
	Head ForkHead `json:"-"`
	// HeadSHA is the commit its branch is at, which is what ties it to an
	// agent: the branch it was pushed to can be called anything.
	HeadSHA string `json:"headSha,omitempty"`
	// Author is who opened it: their login, and avatar when the forge sent
	// one. Empty when the forge reports no user for it, which happens for a
	// pull request whose account was since deleted.
	Author       string `json:"author,omitempty"`
	AuthorAvatar string `json:"authorAvatar,omitempty"`
	// Labels are the labels on it, in the forge's order.
	Labels []Label `json:"labels,omitempty"`
}

// ForkHead is whose code and words a pull request from a fork carries. The
// account numbers are what tells people apart: a login can be renamed, and then
// taken by somebody else.
type ForkHead struct {
	// Repo is the fork's owner/name, "" when it was deleted or the forge
	// didn't name it.
	Repo string
	// OwnerID is the account the fork belongs to, and AuthorID the one that
	// opened the pull request: 0 when the forge didn't say, or the account is
	// gone.
	OwnerID  int64
	AuthorID int64
}

// Label is one of a repository's labels: its name, its colour as six hex
// digits with no #, and what it is for, when someone said.
type Label struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
}

// PullRequestDetail is one pull request as the app's pull request view shows
// it: what the list carries (labels included), and its description and every
// check run on its head, which the list leaves out.
type PullRequestDetail struct {
	PullRequest
	Body         string
	CheckRuns    []CheckRun
	ChangedFiles int
}

// CheckRun is one check on a commit (a GitLab pipeline's job). Status is
// queued, in_progress or completed; Conclusion, once it has completed, is
// success, failure, neutral, cancelled, skipped, timed_out or
// action_required.
type CheckRun struct {
	Name, Status, Conclusion, URL string
}

// FoldChecks folds check runs into one word: passing, failing, pending, or ""
// when there are none.
func FoldChecks(runs []CheckRun) string {
	if len(runs) == 0 {
		return ""
	}
	state := "passing"
	for _, run := range runs {
		switch {
		case run.Status != "completed":
			return "pending"
		case run.Conclusion == "failure", run.Conclusion == "timed_out", run.Conclusion == "cancelled":
			state = "failing"
		}
	}
	return state
}

// Reference is a pull request or an issue in brief: what a link to one shows
// when it's pointed at (Forge.Lookup). Draft and Checks are a pull request's.
type Reference struct {
	IsPull bool
	Number int
	Title  string
	State  string // open or closed; a pull request also merged
	Checks string // passing, failing, pending, or "" when there are none
	Draft  bool
	URL    string
	Author string
}

// PullFile is one file a pull request changes. Patch is its unified diff,
// without the file header; left out for a binary file and for a diff too big
// to send.
type PullFile struct {
	Path, PreviousPath, Status string // Status: added, removed, modified, renamed, copied, changed, unchanged
	Additions, Deletions       int
	Patch                      string
}

// PRState is where one pull request stands, for something that only needs to
// know whether it is over: the daemon closing the memories that wait on it.
type PRState struct {
	Number     int
	Title      string
	State      string // open, closed or merged
	HeadBranch string
	// ClosedAt is when it was merged or closed; zero while it is open.
	ClosedAt time.Time
}

// WatchedPR is a pull request as the watch sees it.
type WatchedPR struct {
	Number     int
	Title      string
	URL        string
	State      string // open, closed or merged
	Draft      bool
	HeadSHA    string
	HeadBranch string
	BaseBranch string
	Fork       bool // its head branch is in another repository
	Head       ForkHead
	UpdatedAt  time.Time
	// Mergeable is the forge's word on whether it merges into its base
	// cleanly: mergeable, conflicting, or unknown while it is still working it
	// out, which it does lazily after the base or the head moves.
	Mergeable string
	// Checks folds every check and commit status on its head into one word:
	// passing, failing, pending, or "" when there are none.
	Checks string
	// Failing names the checks that failed, with where to read them.
	Failing []FailingCheck
	// Review is the review decision: approved, changes_requested,
	// review_required, or "" when the repository asks for no review.
	Review string
	// Author is who opened it, CreatedAt when; ReviewRequested is every
	// user a review is asked of now, by login (teams aren't listed).
	Author          string
	CreatedAt       time.Time
	ReviewRequested []string
	// Comments is its newest comments, oldest first: read only for a pull
	// request asked for by number, when the look asks for them.
	Comments []WatchedComment
}

// FailingCheck is one failing check on a pull request's head.
type FailingCheck struct {
	Name string
	URL  string
}

// WatchedComment is one comment on a watched pull request, for steering its
// agent (internal/daemon/prsteer.go): in its conversation, a review's own
// text, or on a line of the diff.
type WatchedComment struct {
	// Key names it for good: what it is and the forge's number for it.
	Key  string
	URL  string
	Body string
	// Path and Line are where on the diff it was left, "" and 0 elsewhere.
	Path string
	Line int
	// Author is the account's login, AuthorID its numeric id, and Person
	// whether it is somebody's account rather than a bot's, an
	// organization's or a deleted one.
	Author   string
	AuthorID int64
	Person   bool
	// Mine is whether the account whose token read it wrote it.
	Mine bool
	// Edited is whether its text was ever changed, by anybody who may.
	Edited bool
	// Hidden is whether somebody minimized it, or it isn't published yet.
	Hidden bool
	// ByEmail is whether it was sent as a reply to a notification email,
	// which anybody that email was forwarded to can do in the account's name.
	ByEmail   bool
	CreatedAt time.Time
}

// Watch is what one look at a repository found.
type Watch struct {
	// Open is every open pull request on the first page, most recently
	// updated first.
	Open []WatchedPR
	// Asked is each pull request asked for by number, whatever state it is
	// in: how the watch learns one it follows was merged or closed. A number
	// the forge doesn't know is left out.
	Asked map[int]WatchedPR
	// Events is what the watch's event options asked for besides; nil when
	// they didn't.
	Events *RepoEvents
	// Remaining and Reset are what is left of the account's budget, and when
	// it fills up again; Remaining is -1 when the forge didn't say.
	Remaining int
	Reset     time.Time
	// At is the forge's own clock as it answered, zero when it didn't say.
	At time.Time
}

// RepoInfo is what a repository allows: whether the token can push to it,
// and so merge into it, when the forge says so, and which merge methods it
// accepts.
type RepoInfo struct {
	DefaultBranch string
	// CanPush is whether the token can push to this repository. CanPushKnown
	// is false when the forge didn't say so, in which case CanPush isn't
	// meaningful.
	CanPush          bool
	CanPushKnown     bool
	AllowMergeCommit bool
	AllowSquashMerge bool
	AllowRebaseMerge bool
}

// MergeMethod is how a pull request's commits join its base branch.
type MergeMethod string

const (
	MergeCommit MergeMethod = "merge"
	MergeSquash MergeMethod = "squash"
	MergeRebase MergeMethod = "rebase"
)

// Valid reports whether m is one of the merge methods AgentBox knows.
func (m MergeMethod) Valid() bool {
	switch m {
	case MergeCommit, MergeSquash, MergeRebase:
		return true
	}
	return false
}

// NewPullRequest is a pull request to open: Head is the branch with the work,
// Base what it merges into ("" for the repository's default branch).
type NewPullRequest struct {
	Title string
	Body  string
	Head  string
	Base  string
	Draft bool
}

// Comment is one comment in a pull request's or an issue's conversation.
type Comment struct {
	ID        int64     `json:"id"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
	URL       string    `json:"url,omitempty"`
	// Review is the verdict of a review's own text: approved,
	// changes_requested, commented or dismissed; "" for any other comment.
	Review string `json:"review,omitempty"`
	// Path and Line are where on the diff a review's comment was left.
	Path string `json:"path,omitempty"`
	Line int    `json:"line,omitempty"`
}

// Issue is one of a repository's issues, as the Issues tab and an agent's
// task show it. Number is GitLab's iid.
type Issue struct {
	Number       int
	Title        string
	Body         string
	URL          string
	State        string // open or closed
	Author       string
	AuthorAvatar string
	Labels       []Label
	Comments     int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// IssueComment is one comment on an issue, oldest first.
type IssueComment struct {
	Author    string
	Body      string
	CreatedAt time.Time
}

// NewIssue is an issue to open.
type NewIssue struct {
	Title  string
	Body   string
	Labels []string
}

// RepoEvents is what a look with the watch's event options read.
type RepoEvents struct {
	// Viewer is the login of the account the repository is read with.
	Viewer string
	// DefaultBranch is the repository's default branch, and Head its newest
	// commit: "" when the repository is empty.
	DefaultBranch string
	Head          Commit
	// Issues are the open issues with one of the watch's labels, most
	// recently updated first.
	Issues []WatchedIssue
}

// Commit is a commit with its checks, folded as WatchedPR.Checks is.
type Commit struct {
	SHA      string
	URL      string
	Headline string
	Checks   string
	Failing  []FailingCheck
}

// WatchedIssue is an open issue as a look sees it.
type WatchedIssue struct {
	Number    int
	Title     string
	URL       string
	Author    string
	Body      string
	Labels    []string
	CreatedAt time.Time
}
