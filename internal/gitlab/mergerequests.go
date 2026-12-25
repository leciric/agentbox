package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"agentbox/internal/forge"

	"golang.org/x/sync/errgroup"
)

// rawMR is a merge request as GitLab's API shapes it. The list leaves
// head_pipeline, has_conflicts' freshness and changes_count out; only the
// single merge request route fills them in.
type rawMR struct {
	IID                 int        `json:"iid"`
	Title               string     `json:"title"`
	Description         string     `json:"description"`
	State               string     `json:"state"` // opened, closed, merged or locked
	WebURL              string     `json:"web_url"`
	Draft               bool       `json:"draft"`
	WorkInProgress      bool       `json:"work_in_progress"`
	UserNotesCount      int        `json:"user_notes_count"`
	UpdatedAt           time.Time  `json:"updated_at"`
	MergedAt            *time.Time `json:"merged_at"`
	ClosedAt            *time.Time `json:"closed_at"`
	TargetBranch        string     `json:"target_branch"`
	SourceBranch        string     `json:"source_branch"`
	SHA                 string     `json:"sha"`
	Labels              labels     `json:"labels"`
	HasConflicts        bool       `json:"has_conflicts"`
	DetailedMergeStatus string     `json:"detailed_merge_status"`
	ChangesCount        string     `json:"changes_count"`
	// The two differ for a merge request from a fork; the source is null once
	// the fork is deleted.
	SourceProjectID *int64 `json:"source_project_id"`
	TargetProjectID int64  `json:"target_project_id"`
	Author          *struct {
		ID        int64  `json:"id"`
		Username  string `json:"username"`
		AvatarURL string `json:"avatar_url"`
	} `json:"author"`
	HeadPipeline *pipeline `json:"head_pipeline"`
}

type pipeline struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	WebURL string `json:"web_url"`
}

// labels reads a merge request's labels, which GitLab sends as names, or as
// objects with with_labels_details.
type labels []forge.Label

func (l *labels) UnmarshalJSON(data []byte) error {
	var names []string
	if err := json.Unmarshal(data, &names); err == nil {
		*l = make(labels, 0, len(names))
		for _, n := range names {
			*l = append(*l, forge.Label{Name: n})
		}
		return nil
	}
	var full []rawLabel
	if err := json.Unmarshal(data, &full); err != nil {
		return err
	}
	*l = make(labels, 0, len(full))
	for _, r := range full {
		*l = append(*l, r.label())
	}
	return nil
}

type rawLabel struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

func (r rawLabel) label() forge.Label {
	return forge.Label{Name: r.Name, Color: strings.TrimPrefix(r.Color, "#"), Description: r.Description}
}

func stateOf(s string) string {
	switch s {
	case "opened":
		return "open"
	case "merged":
		return "merged"
	default: // closed, locked
		return "closed"
	}
}

// fork is whether the source branch is in another project, and who opened it.
// GitLab names that project only by its number, which would take another
// request to look up, so neither its path nor its owner is known.
func (mr rawMR) fork() (bool, forge.ForkHead) {
	if mr.TargetProjectID == 0 || (mr.SourceProjectID != nil && *mr.SourceProjectID == mr.TargetProjectID) {
		return false, forge.ForkHead{}
	}
	var h forge.ForkHead
	if mr.Author != nil {
		h.AuthorID = mr.Author.ID
	}
	return true, h
}

func (mr rawMR) pullRequest() forge.PullRequest {
	out := forge.PullRequest{
		Number: mr.IID, Title: mr.Title, State: stateOf(mr.State), URL: mr.WebURL,
		Draft: mr.Draft || mr.WorkInProgress, Comments: mr.UserNotesCount, UpdatedAt: &mr.UpdatedAt,
		BaseBranch: mr.TargetBranch, HeadBranch: mr.SourceBranch, HeadSHA: mr.SHA,
		Labels: mr.Labels,
	}
	out.Fork, out.Head = mr.fork()
	if mr.Author != nil {
		out.Author, out.AuthorAvatar = mr.Author.Username, mr.Author.AvatarURL
	}
	if mr.HeadPipeline != nil {
		out.Checks = checksOf(mr.HeadPipeline.Status)
	}
	return out
}

// checksOf folds a pipeline's status into the forge's one word. A pipeline
// waiting on a manual job, or skipped, has no verdict to give.
func checksOf(status string) string {
	switch status {
	case "success":
		return "passing"
	case "failed", "canceled", "canceling":
		return "failing"
	case "created", "waiting_for_resource", "preparing", "pending", "running", "scheduled", "waiting_for_callback":
		return "pending"
	default: // manual, skipped, ""
		return ""
	}
}

func (c Client) mrPath(repo forge.Repo, number int) string {
	return fmt.Sprintf("%s/merge_requests/%d", project(repo), number)
}

func (c Client) mr(ctx context.Context, repo forge.Repo, number int) (rawMR, error) {
	var raw rawMR
	return raw, c.get(ctx, c.mrPath(repo, number), &raw)
}

const (
	openPageSize      = 100
	openPageLimit     = 50
	closedPageSize    = 30
	enrichConcurrency = 8
)

func (c Client) list(ctx context.Context, repo forge.Repo, query string) ([]rawMR, error) {
	var list []rawMR
	return list, c.get(ctx, project(repo)+"/merge_requests?"+query, &list)
}

func (c Client) openMRs(ctx context.Context, repo forge.Repo) ([]rawMR, error) {
	var all []rawMR
	for page := 1; page <= openPageLimit; page++ {
		list, err := c.list(ctx, repo, fmt.Sprintf("state=opened&order_by=updated_at&sort=desc&with_labels_details=true&per_page=%d&page=%d", openPageSize, page))
		if err != nil {
			return nil, err
		}
		all = append(all, list...)
		if len(list) < openPageSize {
			break
		}
	}
	return all, nil
}

// PullRequests lists every open merge request and the most recently updated
// closed and merged ones. Open ones are read one by one for their head
// pipeline, which the list leaves out.
func (c Client) PullRequests(ctx context.Context, repo forge.Repo) ([]forge.PullRequest, error) {
	var open, recent []rawMR
	var openErr, recentErr error
	var lg errgroup.Group
	lg.Go(func() error { open, openErr = c.openMRs(ctx, repo); return nil })
	lg.Go(func() error {
		recent, recentErr = c.list(ctx, repo, fmt.Sprintf("state=all&order_by=updated_at&sort=desc&with_labels_details=true&per_page=%d", closedPageSize))
		return nil
	})
	_ = lg.Wait()
	if err := errors.Join(openErr, recentErr); err != nil {
		return nil, err
	}
	list := append(open, recent...)
	seen := map[int]bool{}
	list = slices.DeleteFunc(list, func(mr rawMR) bool {
		dup := seen[mr.IID]
		seen[mr.IID] = true
		return dup
	})
	slices.SortStableFunc(list, func(a, b rawMR) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	out := make([]forge.PullRequest, len(list))
	var g errgroup.Group
	g.SetLimit(enrichConcurrency)
	for i, mr := range list {
		out[i] = mr.pullRequest()
		if out[i].State != "open" {
			continue
		}
		g.Go(func() error {
			// Never a reason to fail the list: one whose pipeline couldn't be
			// read is still worth showing.
			if full, err := c.mr(ctx, repo, mr.IID); err == nil && full.HeadPipeline != nil {
				out[i].Checks = checksOf(full.HeadPipeline.Status)
			}
			return nil
		})
	}
	_ = g.Wait()
	return out, nil
}

// PullRequestsWithCommit is the merge requests whose branch carries commit,
// most recently updated first, or none when GitLab has never seen it.
func (c Client) PullRequestsWithCommit(ctx context.Context, repo forge.Repo, commit string) ([]forge.PullRequest, error) {
	var list []rawMR
	path := fmt.Sprintf("%s/repository/commits/%s/merge_requests", project(repo), url.PathEscape(commit))
	if err := c.get(ctx, path, &list); err != nil {
		if strings.Contains(Refused(err), "Commit Not Found") {
			return nil, nil
		}
		return nil, err
	}
	slices.SortStableFunc(list, func(a, b rawMR) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	out := make([]forge.PullRequest, 0, len(list))
	for _, mr := range list {
		pr := mr.pullRequest()
		if pr.State == "open" {
			if full, err := c.mr(ctx, repo, mr.IID); err == nil && full.HeadPipeline != nil {
				pr.Checks = checksOf(full.HeadPipeline.Status)
			}
		}
		out = append(out, pr)
	}
	return out, nil
}

// PullRequestByNumber reads one merge request fresh, with its pipeline.
func (c Client) PullRequestByNumber(ctx context.Context, repo forge.Repo, number int) (*forge.PullRequest, error) {
	raw, err := c.mr(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	pr := raw.pullRequest()
	return &pr, nil
}

// PullRequestDetail reads one merge request with its description and its
// head pipeline's jobs as check runs.
func (c Client) PullRequestDetail(ctx context.Context, repo forge.Repo, number int) (forge.PullRequestDetail, error) {
	raw, err := c.mr(ctx, repo, number)
	if err != nil {
		return forge.PullRequestDetail{}, err
	}
	out := forge.PullRequestDetail{PullRequest: raw.pullRequest(), Body: raw.Description}
	// changes_count is a string, and "1000+" past GitLab's limit.
	_, _ = fmt.Sscanf(strings.TrimSuffix(raw.ChangesCount, "+"), "%d", &out.ChangedFiles)
	if raw.HeadPipeline != nil {
		if runs, err := c.jobs(ctx, repo, raw.HeadPipeline.ID); err == nil {
			out.CheckRuns = runs
		}
	}
	if len(raw.Labels) > 0 {
		out.Labels = c.colour(ctx, repo, raw.Labels)
	}
	return out, nil
}

type rawJob struct {
	Name         string `json:"name"`
	Stage        string `json:"stage"`
	Status       string `json:"status"`
	WebURL       string `json:"web_url"`
	AllowFailure bool   `json:"allow_failure"`
}

// checkRun maps a job onto GitHub's status and conclusion: a job that may
// fail is neutral when it does, as GitLab shows it (a warning, not a red X).
func (j rawJob) checkRun() forge.CheckRun {
	run := forge.CheckRun{Name: j.Name, URL: j.WebURL, Status: "completed"}
	switch j.Status {
	case "success":
		run.Conclusion = "success"
	case "failed":
		run.Conclusion = "failure"
		if j.AllowFailure {
			run.Conclusion = "neutral"
		}
	case "canceled", "canceling":
		run.Conclusion = "cancelled"
	case "skipped", "manual":
		run.Conclusion = "skipped"
	case "running":
		run.Status, run.Conclusion = "in_progress", ""
	default: // created, pending, preparing, scheduled, waiting_for_resource
		run.Status, run.Conclusion = "queued", ""
	}
	return run
}

func (c Client) rawJobs(ctx context.Context, repo forge.Repo, pipelineID int64) ([]rawJob, error) {
	var jobs []rawJob
	path := fmt.Sprintf("%s/pipelines/%d/jobs?per_page=100", project(repo), pipelineID)
	return jobs, c.get(ctx, path, &jobs)
}

func (c Client) jobs(ctx context.Context, repo forge.Repo, pipelineID int64) ([]forge.CheckRun, error) {
	jobs, err := c.rawJobs(ctx, repo, pipelineID)
	if err != nil {
		return nil, err
	}
	out := make([]forge.CheckRun, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.checkRun())
	}
	return out, nil
}

const diffPages = 30

// PullRequestFiles is the files a merge request changes, with their diffs.
// GitLab sends a diff without its file header, as GitHub does, and no line
// counts, which are counted here.
func (c Client) PullRequestFiles(ctx context.Context, repo forge.Repo, number int) ([]forge.PullFile, bool, error) {
	files := []forge.PullFile{}
	for page := 1; page <= diffPages; page++ {
		var list []struct {
			OldPath     string `json:"old_path"`
			NewPath     string `json:"new_path"`
			Diff        string `json:"diff"`
			NewFile     bool   `json:"new_file"`
			RenamedFile bool   `json:"renamed_file"`
			DeletedFile bool   `json:"deleted_file"`
		}
		path := fmt.Sprintf("%s/diffs?per_page=100&page=%d", c.mrPath(repo, number), page)
		if err := c.get(ctx, path, &list); err != nil {
			return nil, false, err
		}
		for _, f := range list {
			pf := forge.PullFile{Path: f.NewPath, Status: "modified", Patch: f.Diff}
			switch {
			case f.NewFile:
				pf.Status = "added"
			case f.DeletedFile:
				pf.Status = "removed"
			case f.RenamedFile:
				pf.Status, pf.PreviousPath = "renamed", f.OldPath
			}
			for _, line := range strings.Split(f.Diff, "\n") {
				switch {
				case strings.HasPrefix(line, "+"):
					pf.Additions++
				case strings.HasPrefix(line, "-"):
					pf.Deletions++
				}
			}
			files = append(files, pf)
		}
		if len(list) < 100 {
			return files, false, nil
		}
	}
	return files, true, nil
}

// statesPerBranch bounds the merge requests read for each branch.
const statesPerBranch = 5

// PullRequestStates is where the numbered merge requests, and the latest of
// each branch's, stand. A number GitLab doesn't know is left out.
func (c Client) PullRequestStates(ctx context.Context, repo forge.Repo, numbers []int, branches []string) (map[int]forge.PRState, map[string][]forge.PRState, error) {
	byNumber, byBranch := map[int]forge.PRState{}, map[string][]forge.PRState{}
	for _, n := range numbers {
		raw, err := c.mr(ctx, repo, n)
		if errors.Is(err, forge.ErrNoAccess) {
			continue // gone, or never there
		}
		if err != nil {
			return nil, nil, err
		}
		byNumber[n] = raw.state()
	}
	for _, branch := range branches {
		list, err := c.list(ctx, repo, fmt.Sprintf("state=all&order_by=updated_at&sort=desc&per_page=%d&source_branch=%s", statesPerBranch, url.QueryEscape(branch)))
		if err != nil {
			return nil, nil, err
		}
		for _, raw := range list {
			byBranch[branch] = append(byBranch[branch], raw.state())
		}
	}
	return byNumber, byBranch, nil
}

func (mr rawMR) state() forge.PRState {
	s := forge.PRState{Number: mr.IID, Title: mr.Title, State: stateOf(mr.State), HeadBranch: mr.SourceBranch}
	switch {
	case mr.MergedAt != nil:
		s.ClosedAt = *mr.MergedAt
	case mr.ClosedAt != nil && s.State != "open":
		s.ClosedAt = *mr.ClosedAt
	}
	return s
}

// CreatePullRequest opens a merge request. GitLab marks a draft by its title.
func (c Client) CreatePullRequest(ctx context.Context, repo forge.Repo, pr forge.NewPullRequest) (forge.PullRequest, error) {
	base := pr.Base
	if base == "" {
		info, err := c.Info(ctx, repo)
		if err != nil {
			return forge.PullRequest{}, err
		}
		base = info.DefaultBranch
	}
	title := pr.Title
	if pr.Draft && !strings.HasPrefix(strings.ToLower(title), "draft:") {
		title = "Draft: " + title
	}
	body := struct {
		SourceBranch string `json:"source_branch"`
		TargetBranch string `json:"target_branch"`
		Title        string `json:"title"`
		Description  string `json:"description,omitempty"`
	}{pr.Head, base, title, pr.Body}
	var raw rawMR
	if _, err := c.do(ctx, http.MethodPost, project(repo)+"/merge_requests", body, &raw); err != nil {
		return forge.PullRequest{}, err
	}
	return raw.pullRequest(), nil
}
