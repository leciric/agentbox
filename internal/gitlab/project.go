package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agentbox/internal/forge"
)

// developerAccess is GitLab's Developer role, the least that can push.
const developerAccess = 30

// Info reads what a project allows a merge to do. GitLab sets the merge
// method per project, so "merge" is always offered and means whichever it
// is; squashing is offered unless the project forbids it.
func (c Client) Info(ctx context.Context, repo forge.Repo) (forge.RepoInfo, error) {
	type access struct {
		AccessLevel int `json:"access_level"`
	}
	var out struct {
		DefaultBranch string `json:"default_branch"`
		MergeMethod   string `json:"merge_method"`
		SquashOption  string `json:"squash_option"`
		Permissions   *struct {
			ProjectAccess *access `json:"project_access"`
			GroupAccess   *access `json:"group_access"`
		} `json:"permissions"`
	}
	if err := c.get(ctx, project(repo), &out); err != nil {
		return forge.RepoInfo{}, err
	}
	info := forge.RepoInfo{
		DefaultBranch:    out.DefaultBranch,
		AllowMergeCommit: true,
		AllowSquashMerge: out.SquashOption != "never",
	}
	if p := out.Permissions; p != nil && (p.ProjectAccess != nil || p.GroupAccess != nil) {
		level := 0
		for _, a := range []*access{p.ProjectAccess, p.GroupAccess} {
			if a != nil && a.AccessLevel > level {
				level = a.AccessLevel
			}
		}
		info.CanPush, info.CanPushKnown = level >= developerAccess, true
	}
	return info, nil
}

// Merge merges a merge request, squashing it for MergeSquash. GitLab says
// why when it refuses (405 or 406): a draft, a conflict, a pipeline that
// must succeed first, a missing approval. A sha, when given, is the head it
// must still be at: GitLab refuses the merge if the branch moved.
func (c Client) Merge(ctx context.Context, repo forge.Repo, number int, method forge.MergeMethod, sha string) error {
	if method == forge.MergeRebase {
		return fmt.Errorf("GitLab merges with the project's own merge method; rebase isn't one a merge can choose: %w", forge.ErrUnsupported)
	}
	body := struct {
		Squash bool   `json:"squash"`
		SHA    string `json:"sha,omitempty"`
	}{method == forge.MergeSquash, sha}
	_, err := c.do(ctx, http.MethodPut, c.mrPath(repo, number)+"/merge", body, nil)
	return err
}

const labelPages = 5

// Labels lists a project's labels, its groups' included.
func (c Client) Labels(ctx context.Context, repo forge.Repo) ([]forge.Label, error) {
	out := []forge.Label{}
	for page := 1; page <= labelPages; page++ {
		var list []rawLabel
		if err := c.get(ctx, fmt.Sprintf("%s/labels?per_page=100&page=%d", project(repo), page), &list); err != nil {
			return nil, err
		}
		for _, r := range list {
			out = append(out, r.label())
		}
		if len(list) < 100 {
			break
		}
	}
	return out, nil
}

// colour fills in labels' colours from the project's, since the single merge
// request route names them only.
func (c Client) colour(ctx context.Context, repo forge.Repo, names []forge.Label) []forge.Label {
	all, err := c.Labels(ctx, repo)
	if err != nil {
		return names
	}
	byName := map[string]forge.Label{}
	for _, l := range all {
		byName[l.Name] = l
	}
	out := make([]forge.Label, 0, len(names))
	for _, l := range names {
		if full, ok := byName[l.Name]; ok {
			l = full
		}
		out = append(out, l)
	}
	return out
}

// PullRequestLabels reads a merge request's labels fresh.
func (c Client) PullRequestLabels(ctx context.Context, repo forge.Repo, number int) ([]forge.Label, error) {
	raw, err := c.mr(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	return c.colour(ctx, repo, raw.Labels), nil
}

// SetPullRequestLabels replaces a merge request's labels with names.
func (c Client) SetPullRequestLabels(ctx context.Context, repo forge.Repo, number int, names []string) ([]forge.Label, error) {
	body := struct {
		Labels string `json:"labels"`
	}{strings.Join(names, ",")}
	var raw rawMR
	if _, err := c.do(ctx, http.MethodPut, c.mrPath(repo, number), body, &raw); err != nil {
		return nil, err
	}
	return c.colour(ctx, repo, raw.Labels), nil
}

type rawNote struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	System    bool      `json:"system"`
	CreatedAt time.Time `json:"created_at"`
	Author    *struct {
		Username string `json:"username"`
	} `json:"author"`
}

func (n rawNote) comment(webURL string) forge.Comment {
	out := forge.Comment{ID: n.ID, Body: n.Body, CreatedAt: n.CreatedAt}
	if n.Author != nil {
		out.Author = n.Author.Username
	}
	if webURL != "" {
		out.URL = fmt.Sprintf("%s#note_%d", webURL, n.ID)
	}
	return out
}

const notePages = 10

// Comments is a merge request's notes, oldest first, without GitLab's system
// notes ("added 1 commit", "changed the description"). Notes on lines of
// the diff are in it, as GitLab lists them together.
func (c Client) Comments(ctx context.Context, repo forge.Repo, number int) ([]forge.Comment, error) {
	raw, err := c.mr(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	out := []forge.Comment{}
	for page := 1; page <= notePages; page++ {
		var list []rawNote
		path := fmt.Sprintf("%s/notes?sort=asc&order_by=created_at&per_page=100&page=%d", c.mrPath(repo, number), page)
		if err := c.get(ctx, path, &list); err != nil {
			return nil, err
		}
		for _, n := range list {
			if !n.System {
				out = append(out, n.comment(raw.WebURL))
			}
		}
		if len(list) < 100 {
			break
		}
	}
	return out, nil
}

// AddComment adds a note to a merge request.
func (c Client) AddComment(ctx context.Context, repo forge.Repo, number int, body string) (forge.Comment, error) {
	var n rawNote
	_, err := c.do(ctx, http.MethodPost, c.mrPath(repo, number)+"/notes", struct {
		Body string `json:"body"`
	}{body}, &n)
	return n.comment(""), err
}

// Lookup reads a merge request, with its pipeline, or an issue: GitLab numbers
// the two apart, and isPull says which one is meant.
func (c Client) Lookup(ctx context.Context, repo forge.Repo, number int, isPull bool) (forge.Reference, error) {
	if isPull {
		raw, err := c.mr(ctx, repo, number)
		if err != nil {
			return forge.Reference{}, err
		}
		pr := raw.pullRequest()
		return forge.Reference{IsPull: true, Number: pr.Number, Title: pr.Title, State: pr.State, Checks: pr.Checks, Draft: pr.Draft, URL: pr.URL, Author: pr.Author}, nil
	}
	var raw rawIssue
	if err := c.get(ctx, fmt.Sprintf("%s/issues/%d", project(repo), number), &raw); err != nil {
		return forge.Reference{}, err
	}
	is := raw.issue()
	return forge.Reference{Number: is.Number, Title: is.Title, State: is.State, URL: is.URL, Author: is.Author}, nil
}

type rawIssue struct {
	IID            int       `json:"iid"`
	Title          string    `json:"title"`
	Description    string    `json:"description"`
	State          string    `json:"state"`
	WebURL         string    `json:"web_url"`
	Labels         labels    `json:"labels"`
	UserNotesCount int       `json:"user_notes_count"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	Author         *struct {
		Username  string `json:"username"`
		AvatarURL string `json:"avatar_url"`
	} `json:"author"`
}

func (r rawIssue) issue() forge.Issue {
	out := forge.Issue{
		Number: r.IID, Title: r.Title, Body: r.Description, URL: r.WebURL, State: stateOf(r.State),
		Labels: r.Labels, Comments: r.UserNotesCount, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.Author != nil {
		out.Author, out.AuthorAvatar = r.Author.Username, r.Author.AvatarURL
	}
	return out
}

const issuePages = 5

// Issues lists a project's open issues, most recently updated first, only
// those carrying label when one is given.
func (c Client) Issues(ctx context.Context, repo forge.Repo, label string) ([]forge.Issue, error) {
	out := []forge.Issue{}
	for page := 1; page <= issuePages; page++ {
		q := url.Values{"state": {"opened"}, "order_by": {"updated_at"}, "sort": {"desc"},
			"with_labels_details": {"true"}, "per_page": {"100"}, "page": {fmt.Sprint(page)}}
		if label != "" {
			q.Set("labels", label)
		}
		var list []rawIssue
		if err := c.get(ctx, project(repo)+"/issues?"+q.Encode(), &list); err != nil {
			return nil, err
		}
		for _, r := range list {
			out = append(out, r.issue())
		}
		if len(list) < 100 {
			break
		}
	}
	return out, nil
}

// Issue reads one issue with its notes, oldest first and without GitLab's
// system notes. GitLab numbers issues and merge requests apart, so a merge
// request's number is simply another issue, or none.
func (c Client) Issue(ctx context.Context, repo forge.Repo, number int) (forge.Issue, []forge.IssueComment, error) {
	var raw rawIssue
	base := fmt.Sprintf("%s/issues/%d", project(repo), number)
	if err := c.get(ctx, base, &raw); err != nil {
		return forge.Issue{}, nil, err
	}
	comments := []forge.IssueComment{}
	if raw.UserNotesCount > 0 {
		var list []rawNote
		if err := c.get(ctx, base+"/notes?sort=asc&order_by=created_at&per_page=100", &list); err != nil {
			return forge.Issue{}, nil, err
		}
		for _, n := range list {
			if n.System {
				continue
			}
			one := forge.IssueComment{Body: n.Body, CreatedAt: n.CreatedAt}
			if n.Author != nil {
				one.Author = n.Author.Username
			}
			comments = append(comments, one)
		}
	}
	return raw.issue(), comments, nil
}

// CreateIssue opens an issue.
func (c Client) CreateIssue(ctx context.Context, repo forge.Repo, issue forge.NewIssue) (forge.Issue, error) {
	body := struct {
		Title       string `json:"title"`
		Description string `json:"description,omitempty"`
		Labels      string `json:"labels,omitempty"`
	}{issue.Title, issue.Body, strings.Join(issue.Labels, ",")}
	var raw rawIssue
	if _, err := c.do(ctx, http.MethodPost, project(repo)+"/issues", body, &raw); err != nil {
		return forge.Issue{}, err
	}
	return raw.issue(), nil
}

// Upload puts a file in the project's uploads, for a description or a note
// to show, and answers the URL to point at: GitLab's project-relative
// /uploads/… path, which it renders in that project's merge requests.
func (c Client) Upload(ctx context.Context, repo forge.Repo, name string, data []byte) (string, error) {
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiRoot()+project(repo)+"/uploads", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		return "", apiError(project(repo)+"/uploads", res)
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.URL, nil
}
