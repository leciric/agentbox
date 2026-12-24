package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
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
	// A review's: when it was submitted, and its verdict.
	SubmittedAt time.Time `json:"submitted_at"`
	State       string    `json:"state"`
	// A comment's on the diff.
	Path string `json:"path"`
	Line int    `json:"line"`
	User *struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (r rawComment) comment() forge.Comment {
	out := forge.Comment{ID: r.ID, Body: r.Body, URL: r.HTMLURL, CreatedAt: r.CreatedAt, Path: r.Path, Line: r.Line}
	if !r.SubmittedAt.IsZero() {
		out.CreatedAt, out.Review = r.SubmittedAt, strings.ToLower(r.State)
	}
	if r.User != nil {
		out.Author = r.User.Login
	}
	return out
}

// commentPages bounds how many pages of 100 Comments reads.
const commentPages = 10

// Comments is what was said on a pull request, oldest first: its conversation,
// which GitHub keeps on the issue behind it, its reviews, and their comments
// on lines of the diff.
func (c Client) Comments(ctx context.Context, repo Repo, number int) ([]forge.Comment, error) {
	base := fmt.Sprintf("/repos/%s/%s", url.PathEscape(repo.Owner), url.PathEscape(repo.Name))
	out := []forge.Comment{}
	for _, path := range []string{
		fmt.Sprintf("%s/issues/%d/comments", base, number),
		fmt.Sprintf("%s/pulls/%d/reviews", base, number),
		fmt.Sprintf("%s/pulls/%d/comments", base, number),
	} {
		for page := 1; page <= commentPages; page++ {
			var list []rawComment
			if err := c.get(ctx, fmt.Sprintf("%s?per_page=100&page=%d", path, page), &list); err != nil {
				return nil, err
			}
			for _, r := range list {
				// A review with nothing to say is its comments', or a bare
				// approval, which is still worth a line. A pending one is a
				// draft of the token's own account.
				if r.State == "PENDING" || (r.State == "COMMENTED" && strings.TrimSpace(r.Body) == "") {
					continue
				}
				out = append(out, r.comment())
			}
			if len(list) < 100 {
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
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
