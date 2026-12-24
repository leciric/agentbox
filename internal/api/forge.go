package api

import "time"

// GitLabHost is one GitLab host AgentBox has a token for: gitlab.com or a
// self-hosted GitLab. Agents of a project whose origin is on it get the token
// as GITLAB_TOKEN, as they get GH_TOKEN, and AgentBox reads its merge
// requests with it.
type GitLabHost struct {
	Host string `json:"host"`
	// Login is the GitLab user the token belongs to, checked when it was saved.
	Login   string    `json:"login,omitempty"`
	SavedAt time.Time `json:"savedAt"`
}

// GitLabTokenRequest stores a token for a GitLab host. The token is checked
// against the host before it is kept.
type GitLabTokenRequest struct {
	Host  string `json:"host"`
	Token string `json:"token"`
}

// SelfForge is the forge an agent's project is on, as `agentbox pr` names it:
// Forge is github or gitlab, Noun what it calls a pull request, Repo the
// repository's path there, and Branch the agent's own branch.
type SelfForge struct {
	Forge  string `json:"forge"`
	Host   string `json:"host"`
	Repo   string `json:"repo"`
	Noun   string `json:"noun"`
	Branch string `json:"branch"`
}

// SelfPullRequest is one pull request, as `agentbox pr view`, `status` and
// `checks` show it: the one asked for by number, or the agent's own, found by
// its commits. PullRequest is nil when the agent has none yet.
type SelfPullRequest struct {
	SelfForge
	PullRequest *PullRequestDetail `json:"pullRequest,omitempty"`
}

// CreatePullRequestRequest is `agentbox pr create`. Head is the branch with
// the work, the agent's own when empty; Base what it merges into, the
// repository's default branch when empty. Attachments are files the body
// refers to by their path, uploaded to the forge and the references pointed
// at the uploads.
type CreatePullRequestRequest struct {
	Title       string                  `json:"title"`
	Body        string                  `json:"body,omitempty"`
	Head        string                  `json:"head,omitempty"`
	Base        string                  `json:"base,omitempty"`
	Draft       bool                    `json:"draft,omitempty"`
	Attachments []PullRequestAttachment `json:"attachments,omitempty"`
}

// PullRequestAttachment is a file for a pull request's description: Path is
// how the body refers to it (as in ![alt](/tmp/shot.png)), Data its bytes.
type PullRequestAttachment struct {
	Path string `json:"path"`
	Alt  string `json:"alt,omitempty"`
	Data []byte `json:"data"`
}

// PullRequestComment is one comment in a pull request's conversation (a
// GitLab merge request's note), oldest first.
type PullRequestComment struct {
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

// PullRequestComments is `agentbox pr comments`.
type PullRequestComments struct {
	SelfForge
	Number   int                  `json:"number"`
	Comments []PullRequestComment `json:"comments"`
}

// AddPullRequestCommentRequest is `agentbox pr comment`: Number 0 is the
// agent's own pull request.
type AddPullRequestCommentRequest struct {
	Number int    `json:"number,omitempty"`
	Body   string `json:"body"`
}

// ErrorAttachmentsUnsupported is the Code of CreatePullRequestRequest
// refusing attachments on a forge AgentBox can't upload to (GitHub, whose
// attachments only gh uploads): `agentbox pr create` hands the same request
// to gh there.
const ErrorAttachmentsUnsupported = "attachments-unsupported"
