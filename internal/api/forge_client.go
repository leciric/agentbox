package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// SaveGitLabToken stores a token for a GitLab host, after checking it there,
// and answers whose it is.
func (c *Client) SaveGitLabToken(ctx context.Context, host, token string) (string, error) {
	var out struct {
		User string `json:"user"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/auth/gitlab", GitLabTokenRequest{Host: host, Token: token}, &out)
	return out.User, err
}

// RemoveGitLabToken forgets a GitLab host's token.
func (c *Client) RemoveGitLabToken(ctx context.Context, host string) error {
	return c.do(ctx, http.MethodDelete, "/v1/auth/gitlab/"+url.PathEscape(host), nil, nil)
}

// SelfPullRequest is the pull request numbered, or with number 0 the calling
// agent's own, on its project's forge. Inside an agent only.
func (c *Client) SelfPullRequest(ctx context.Context, number int) (SelfPullRequest, error) {
	path := "/v1/self/pr"
	if number > 0 {
		path += "?number=" + strconv.Itoa(number)
	}
	var out SelfPullRequest
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// CreatePullRequest opens a pull request from the calling agent's branch.
func (c *Client) CreatePullRequest(ctx context.Context, req CreatePullRequestRequest) (SelfPullRequest, error) {
	var out SelfPullRequest
	return out, c.do(ctx, http.MethodPost, "/v1/self/pr", req, &out)
}

// PullRequestComments is a pull request's conversation; number 0 is the
// calling agent's own.
func (c *Client) PullRequestComments(ctx context.Context, number int) (PullRequestComments, error) {
	path := "/v1/self/pr/comments"
	if number > 0 {
		path += "?number=" + strconv.Itoa(number)
	}
	var out PullRequestComments
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// AddPullRequestComment comments on a pull request.
func (c *Client) AddPullRequestComment(ctx context.Context, req AddPullRequestCommentRequest) (PullRequestComment, error) {
	var out PullRequestComment
	return out, c.do(ctx, http.MethodPost, "/v1/self/pr/comments", req, &out)
}
