package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// PullFork is whose fork a pull request is from. Its code and its words are
// theirs, and an agent made for it is untrusted until the user says otherwise
// (Agent.Untrusted).
type PullFork struct {
	// Repo is the fork's owner/name: empty when it was deleted, and on GitLab,
	// which names it only by a number.
	Repo string `json:"repo,omitempty"`
	// OwnerID and AuthorID are the account numbers of the fork's owner and of
	// who opened the pull request, 0 when the forge didn't say. A login can be
	// renamed and taken by somebody else; these can't.
	OwnerID  int64 `json:"ownerId,omitempty"`
	AuthorID int64 `json:"authorId,omitempty"`
	// Trust is why an agent made for it now would have the project's access,
	// or ForkUntrusted when it wouldn't.
	Trust string `json:"trust"`
	// Moved is whether the user allowed it, and it was pushed to since: what
	// they allowed isn't what it is now.
	Moved bool `json:"moved,omitempty"`
}

// PullFork.Trust.
const (
	ForkUntrusted = "untrusted"
	ForkAllowed   = "allowed" // the user allowed it, at the commit it is at
	ForkAuthor    = "author"  // its author is listed, and the fork is theirs
	ForkOwn       = "own"     // an account AgentBox is signed in to opened it, from its own fork
)

// UntrustedPull is the pull request from a fork an untrusted agent was made
// for.
type UntrustedPull struct {
	Number int    `json:"number"`
	URL    string `json:"url,omitempty"`
	Title  string `json:"title,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Author string `json:"author,omitempty"`
	// Ref is where its commits are in the project's repository, fetched by
	// AgentBox because the agent can't: empty when they couldn't be.
	Ref string `json:"ref,omitempty"`
}

// From is where it is from, in words: "mallory/app, by @mallory".
func (u UntrustedPull) From() string {
	repo := u.Repo
	if repo == "" {
		repo = "a fork"
	}
	if u.Author == "" {
		return repo
	}
	return repo + ", by @" + u.Author
}

// ForkAuthors are the people whose pull requests, from forks of their own, a
// project always allows.
type ForkAuthors struct {
	// Problem is why nobody can be listed in this project ("" when they can):
	// its repository isn't on GitHub, or no account can read it.
	Problem string `json:"problem,omitempty"`
	// Users are matched by ID, as who may steer is, and are a list apart.
	Users []PRSteerUser `json:"users"`
}

// AllowForkPullRequest allows a pull request from a fork at the commit the
// user looked at.
type AllowForkPullRequest struct {
	HeadSHA string `json:"headSha"`
}

func forkAuthorsPath(project string) string {
	return "/v1/projects/" + url.PathEscape(project) + "/fork-authors"
}

// ForkAuthors reads whose pull requests from forks a project always allows.
func (c *Client) ForkAuthors(ctx context.Context, project string) (ForkAuthors, error) {
	var out ForkAuthors
	return out, c.do(ctx, http.MethodGet, forkAuthorsPath(project), nil, &out)
}

// AddForkAuthor lists a GitHub user.
func (c *Client) AddForkAuthor(ctx context.Context, project, login string) (ForkAuthors, error) {
	var out ForkAuthors
	return out, c.do(ctx, http.MethodPost, forkAuthorsPath(project), AddPRSteerUserRequest{Login: login}, &out)
}

// RemoveForkAuthor takes a GitHub user off the list.
func (c *Client) RemoveForkAuthor(ctx context.Context, project string, id int64) (ForkAuthors, error) {
	var out ForkAuthors
	return out, c.do(ctx, http.MethodDelete, forkAuthorsPath(project)+"/"+strconv.FormatInt(id, 10), nil, &out)
}

func forkAllowPath(project string, number int) string {
	return fmt.Sprintf("/v1/projects/%s/pulls/%d/fork-allowed", url.PathEscape(project), number)
}

// AllowForkPull allows a pull request from a fork at headSHA.
func (c *Client) AllowForkPull(ctx context.Context, project string, number int, headSHA string) (PullFork, error) {
	var out PullFork
	return out, c.do(ctx, http.MethodPut, forkAllowPath(project, number), AllowForkPullRequest{HeadSHA: headSHA}, &out)
}

// DisallowForkPull takes that back, for agents made from then on.
func (c *Client) DisallowForkPull(ctx context.Context, project string, number int) (PullFork, error) {
	var out PullFork
	return out, c.do(ctx, http.MethodDelete, forkAllowPath(project, number), nil, &out)
}

// ForkRead is what the daemon found out about the pull request a new agent is
// for (CreateAgentRequest.Fork).
type ForkRead struct {
	Done bool // it has looked
	// Stranger is the pull request, in words, when it is from a fork the user
	// hasn't allowed: the agent will be untrusted, and runs on this computer.
	Stranger string
}
