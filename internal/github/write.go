package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"agentbox/internal/forge"
)

// What `agentbox pr` and the forge layer need beyond what AgentBox showed
// before: opening a pull request, its conversation, and issues.

// CreatePullRequest opens a pull request. An empty Base is the repository's
// default branch, which GitHub requires named, so it is read first.
func (c Client) CreatePullRequest(ctx context.Context, repo Repo, pr forge.NewPullRequest) (PullRequest, error) {
	base := pr.Base
	if base == "" {
		info, err := c.Info(ctx, repo)
		if err != nil {
			return PullRequest{}, err
		}
		base = info.DefaultBranch
	}
	body := struct {
		Title string `json:"title"`
		Body  string `json:"body,omitempty"`
		Head  string `json:"head"`
		Base  string `json:"base"`
		Draft bool   `json:"draft,omitempty"`
	}{pr.Title, pr.Body, pr.Head, base, pr.Draft}
	var raw rawPR
	path := fmt.Sprintf("/repos/%s/%s/pulls", url.PathEscape(repo.Owner), url.PathEscape(repo.Name))
	if err := c.do(ctx, http.MethodPost, path, body, &raw); err != nil {
		return PullRequest{}, err
	}
	return raw.pullRequest(), nil
}

type rawComment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
	User      *struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (r rawComment) comment() forge.Comment {
	out := forge.Comment{ID: r.ID, Body: r.Body, URL: r.HTMLURL, CreatedAt: r.CreatedAt}
	if r.User != nil {
		out.Author = r.User.Login
	}
	return out
}

// commentPages bounds how many pages of 100 Comments reads.
const commentPages = 10

// Comments is a pull request's conversation, oldest first: GitHub keeps it on
// the issue behind the pull request. Review comments on lines of the diff
// are not in it.
func (c Client) Comments(ctx context.Context, repo Repo, number int) ([]forge.Comment, error) {
	out := []forge.Comment{}
	for page := 1; page <= commentPages; page++ {
		var list []rawComment
		path := fmt.Sprintf("/repos/%s/%s/issues/%d/comments?per_page=100&page=%d", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), number, page)
		if err := c.get(ctx, path, &list); err != nil {
			return nil, err
		}
		for _, r := range list {
			out = append(out, r.comment())
		}
		if len(list) < 100 {
			break
		}
	}
	return out, nil
}

// AddComment comments on a pull request.
func (c Client) AddComment(ctx context.Context, repo Repo, number int, body string) (forge.Comment, error) {
	var raw rawComment
	path := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", url.PathEscape(repo.Owner), url.PathEscape(repo.Name), number)
	err := c.do(ctx, http.MethodPost, path, struct {
		Body string `json:"body"`
	}{body}, &raw)
	return raw.comment(), err
}

// CreateIssue opens an issue.
func (c Client) CreateIssue(ctx context.Context, repo Repo, issue forge.NewIssue) (Issue, error) {
	body := struct {
		Title  string   `json:"title"`
		Body   string   `json:"body,omitempty"`
		Labels []string `json:"labels,omitempty"`
	}{issue.Title, issue.Body, issue.Labels}
	var raw rawIssue
	path := fmt.Sprintf("/repos/%s/%s/issues", url.PathEscape(repo.Owner), url.PathEscape(repo.Name))
	if err := c.do(ctx, http.MethodPost, path, body, &raw); err != nil {
		return Issue{}, err
	}
	return raw.issue(), nil
}
