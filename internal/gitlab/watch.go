package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"agentbox/internal/forge"

	"golang.org/x/sync/errgroup"
)

// watchPageSize is how many open merge requests one look reads.
const watchPageSize = 50

// WatchPullRequests is one look for the pull request watch. GitHub answers
// it in one GraphQL query; GitLab's REST API takes the list, then each merge
// request on its own for its head pipeline and merge status, then the jobs
// of a failed pipeline to name what failed. Merge requests asked for by
// number that aren't open are read the same way, so the watch learns one
// was merged or closed.
func (c Client) WatchPullRequests(ctx context.Context, repo forge.Repo, numbers []int) (forge.Watch, error) {
	var list []rawMR
	header, err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/merge_requests?state=opened&order_by=updated_at&sort=desc&per_page=%d", project(repo), watchPageSize), nil, &list)
	if err != nil {
		return forge.Watch{}, err
	}
	w := forge.Watch{Asked: map[int]forge.WatchedPR{}, Remaining: -1}
	if n, err := strconv.Atoi(header.Get("RateLimit-Remaining")); err == nil {
		w.Remaining = n
	}
	if secs, err := strconv.ParseInt(header.Get("RateLimit-Reset"), 10, 64); err == nil && secs > 0 {
		w.Reset = time.Unix(secs, 0)
	}
	want := map[int]bool{}
	order := []int{}
	for _, mr := range list {
		want[mr.IID] = true
		order = append(order, mr.IID)
	}
	asked := map[int]bool{}
	for _, n := range numbers {
		asked[n] = true
		if !want[n] {
			want[n] = true
			order = append(order, n)
		}
	}
	read := map[int]forge.WatchedPR{}
	var mu sync.Mutex
	var g errgroup.Group
	g.SetLimit(enrichConcurrency)
	for _, n := range order {
		g.Go(func() error {
			pr, err := c.watched(ctx, repo, n)
			if errors.Is(err, forge.ErrNoAccess) {
				return nil // a number GitLab doesn't know is left out
			}
			if err != nil {
				return err
			}
			mu.Lock()
			read[n] = pr
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return forge.Watch{}, err
	}
	for _, mr := range list {
		if pr, ok := read[mr.IID]; ok && pr.State == "open" {
			w.Open = append(w.Open, pr)
		}
	}
	for n := range asked {
		if pr, ok := read[n]; ok {
			w.Asked[n] = pr
		}
	}
	return w, nil
}

func (c Client) watched(ctx context.Context, repo forge.Repo, number int) (forge.WatchedPR, error) {
	mr, err := c.mr(ctx, repo, number)
	if err != nil {
		return forge.WatchedPR{}, err
	}
	pr := forge.WatchedPR{
		Number: mr.IID, Title: mr.Title, URL: mr.WebURL, State: stateOf(mr.State),
		Draft: mr.Draft || mr.WorkInProgress, HeadSHA: mr.SHA, HeadBranch: mr.SourceBranch,
		BaseBranch: mr.TargetBranch, UpdatedAt: mr.UpdatedAt,
		Mergeable: mergeableOf(mr), Review: reviewOf(mr.DetailedMergeStatus),
	}
	pr.Fork, pr.Head = mr.fork()
	if mr.Author != nil {
		pr.Author = mr.Author.Username
	}
	if mr.HeadPipeline != nil {
		pr.Checks = checksOf(mr.HeadPipeline.Status)
		if pr.Checks == "failing" {
			if jobs, err := c.rawJobs(ctx, repo, mr.HeadPipeline.ID); err == nil {
				for _, j := range jobs {
					if (j.Status == "failed" && !j.AllowFailure) || j.Status == "canceled" {
						pr.Failing = append(pr.Failing, forge.FailingCheck{Name: j.Name, URL: j.WebURL})
					}
				}
			}
			if len(pr.Failing) == 0 {
				pr.Failing = []forge.FailingCheck{{Name: "pipeline", URL: mr.HeadPipeline.WebURL}}
			}
		}
	}
	return pr, nil
}

// mergeableOf reads GitLab's merge status as GitHub's three words. GitLab
// works it out lazily too: unchecked and checking are "unknown".
func mergeableOf(mr rawMR) string {
	switch mr.DetailedMergeStatus {
	case "conflict", "need_rebase":
		return "conflicting"
	case "unchecked", "checking", "preparing", "approvals_syncing", "":
		if mr.HasConflicts {
			return "conflicting"
		}
		return "unknown"
	}
	if mr.HasConflicts {
		return "conflicting"
	}
	return "mergeable"
}

// reviewOf reads the review decision out of the merge status: GitLab's
// approvals are a rule the merge status already applies.
func reviewOf(status string) string {
	switch status {
	case "not_approved":
		return "review_required"
	case "requested_changes":
		return "changes_requested"
	}
	return ""
}
