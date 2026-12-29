package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/forge"
	"agentbox/internal/github"
	"agentbox/internal/state"
)

// The app's pull request view: one pull request, its files, each
// file's diff, and the pictures in its description — everything the user
// would otherwise open GitHub for. Unlike the list (pulls.go) these are read
// when asked, since only one pull request is open at a time.
//
// What it shows comes from the last read (lastreads.go): at once, dated when
// it is old, with a fresh read behind it that an EventPulls naming the pull
// request announces.

// pullFilesTTL is how long a pull request's files, diffs included, stand while
// its head hasn't moved: GitHub has no endpoint for one file's diff, only the
// whole list, so each diff is served from the list the files came from.
const pullFilesTTL = 10 * time.Minute

// pullDetailTTL is how long a pull request read for the view is served again
// without asking GitHub: long enough that the read the app starts when the
// pointer reaches a row is the one the click then shows, short enough that
// checks finishing behind it are seen on the next open. A list read since that
// shows the pull request moved — a new head, a later update — overrides it,
// and so does a merge or a label edit made through the app.
const pullDetailTTL = 30 * time.Second

// pullDetailEndedTTL is pullDetailTTL for a merged or closed pull request,
// which hardly moves again: the view of one left open, re-read every minute,
// was a GitHub call each time for nothing.
const pullDetailEndedTTL = 10 * time.Minute

// keptPullFiles is a pull request's files as they were read.
type keptPullFiles struct {
	Files     []github.PullFile
	Truncated bool
	// Head is the commit the pull request's head was at when they were read,
	// as far as the list knew: while it hasn't moved, neither have they.
	Head string
}

func pullFilesKey(repo github.Repo, number int) string {
	return repo.String() + "#" + strconv.Itoa(number)
}

// pullReread tells the app that a pull request's view, or its files, were read
// again behind an answer.
func (s *Server) pullReread(p state.Project, repo github.Repo, number int) func() {
	return func() {
		s.events.publish(api.EventPulls, api.PullsChange{Project: p.Name, GitHub: repo.String(), Unchanged: true, Number: number})
	}
}

// pullRequestOf resolves the project, its GitHub client and repository, and
// the pull request number from a request's path.
func (s *Server) pullRequestOf(r *http.Request) (state.Project, forge.Forge, github.Repo, int, error) {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return p, nil, github.Repo{}, 0, err
	}
	number := 0
	if n := r.PathValue("number"); n != "" {
		if number, err = strconv.Atoi(n); err != nil || number <= 0 {
			return p, nil, github.Repo{}, 0, fmt.Errorf("invalid pull request number %q", n)
		}
	}
	client, repo, err := s.forgeFor(p)
	if err != nil {
		if errors.Is(err, errNoGitHubToken) {
			return p, client, repo, 0, errors.New("this project has no GitHub token: add one with agentbox auth github")
		}
		return p, client, repo, 0, err
	}
	return p, client, repo, number, nil
}

// pullRequestDetail reads one pull request, with its description, labels and
// check runs, marked with the agent behind it like the list's. One read
// before is answered at once (lastreads.go).
func (s *Server) pullRequestDetail(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	since := s.last.since()
	p, client, repo, number, err := s.pullRequestOf(r)
	if err != nil {
		return err
	}
	got, err := s.readPullDetail(ctx, p, client, repo, number, since)
	if err != nil {
		return err
	}
	pr := got.Value
	out := api.PullRequestDetail{
		PullRequest:  toAPIPullRequests([]github.PullRequest{pr.PullRequest})[0],
		Body:         pr.Body,
		ChangedFiles: pr.ChangedFiles,
		CheckRuns:    []api.PullCheck{},
		FetchedAt:    &got.At, Stale: got.Stale,
	}
	for _, c := range pr.CheckRuns {
		out.CheckRuns = append(out.CheckRuns, api.PullCheck{Name: c.Name, Status: c.Status, Conclusion: c.Conclusion, URL: c.URL})
	}
	s.prWatch.overlay(p.Name, &out.PullRequest)
	s.markForks(ctx, p, client.Kind(), &out.PullRequest)
	out.Agent = agentOfPR(s.agentsOf(ctx, p), pr.HeadBranch, pr.HeadSHA)
	return writeJSON(w, http.StatusOK, out)
}

// readPullDetail is the pull request the view shows, as last read or from
// GitHub. The list's row for it, when the list cache has one, says where its
// head was, so its check runs are read alongside it, and whether it has moved
// since it was read.
func (s *Server) readPullDetail(ctx context.Context, p state.Project, client forge.Forge, repo github.Repo, number, since int) (lastRead[github.PullRequestDetail], error) {
	listed, listedAt := s.listedPullAt(repo, number)
	head := ""
	if listed != nil {
		head = listed.HeadSHA
	}
	return readLast(ctx, s.last, lastAsk[github.PullRequestDetail]{
		kind: lastPull, owner: state.LastReadProject(p.Name), key: pullFilesKey(repo, number), since: since,
		ttl: func(pr github.PullRequestDetail) time.Duration {
			if pr.State != "open" {
				return pullDetailEndedTTL
			}
			return pullDetailTTL
		},
		moved: func(pr github.PullRequestDetail, at time.Time) bool {
			// A list read before the pull request was says nothing of it: the
			// pull request may have been pushed to or merged in between.
			return listed != nil && listedAt.After(at) && (listed.HeadSHA != pr.HeadSHA || listed.State != pr.State ||
				listed.UpdatedAt != nil && pr.UpdatedAt != nil && listed.UpdatedAt.After(*pr.UpdatedAt))
		},
		read: func(ctx context.Context) (github.PullRequestDetail, error) {
			return pullRequestDetailAt(github.WithCaller(ctx, "pull request view"), client, repo, number, head)
		},
		changed: s.pullReread(p, repo, number),
	})
}

// listedPull is the list cache's row for a pull request, nil when it has none.
func (s *Server) listedPull(repo github.Repo, number int) *api.PullRequest {
	pr, _ := s.listedPullAt(repo, number)
	return pr
}

// listedPullAt is listedPull and when the list was read.
func (s *Server) listedPullAt(repo github.Repo, number int) (*api.PullRequest, time.Time) {
	entry, _ := s.pulls.state(repo.String())
	for i := range entry.prs {
		if entry.prs[i].Number == number {
			pr := entry.prs[i]
			return &pr, entry.readAt()
		}
	}
	return nil, time.Time{}
}

// pullRequestFiles lists the files a pull request changes, without their
// diffs, which pullFileDiff serves from the same read.
func (s *Server) pullRequestFiles(w http.ResponseWriter, r *http.Request) error {
	since := s.last.since()
	p, client, repo, number, err := s.pullRequestOf(r)
	if err != nil {
		return err
	}
	got, err := s.readPullFiles(r.Context(), p, client, repo, number, false, since)
	if err != nil {
		return err
	}
	out := api.PullRequestFiles{Files: make([]api.PullFile, len(got.Value.Files)), Truncated: got.Value.Truncated, FetchedAt: &got.At, Stale: got.Stale}
	for i, f := range got.Value.Files {
		out.Files[i] = api.PullFile{
			Path: f.Path, PreviousPath: f.PreviousPath, Status: f.Status,
			Additions: f.Additions, Deletions: f.Deletions, HasDiff: f.Patch != "",
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

// readPullFiles is a pull request's files with their diffs. Read at the head
// the list cache says the pull request is at, they stand for pullFilesTTL;
// otherwise for as long as the pull request's own read does. again waits for
// GitHub to list them again.
func (s *Server) readPullFiles(ctx context.Context, p state.Project, client forge.Forge, repo github.Repo, number int, again bool, since int) (lastRead[keptPullFiles], error) {
	head := ""
	listed, listedAt := s.listedPullAt(repo, number)
	if listed != nil {
		head = listed.HeadSHA
	}
	ask := lastAsk[keptPullFiles]{
		kind: lastPullFiles, owner: state.LastReadProject(p.Name), key: pullFilesKey(repo, number), since: since, force: again,
		// Another head's files aren't this one's: only shown, as old, when
		// GitHub doesn't answer.
		movedWait: lastColdWait,
		ttl: func(f keptPullFiles) time.Duration {
			if head != "" && f.Head == head {
				return pullFilesTTL
			}
			return pullDetailTTL
		},
		moved: func(f keptPullFiles, at time.Time) bool {
			return listedAt.After(at) && head != "" && f.Head != "" && f.Head != head
		},
		read: func(ctx context.Context) (keptPullFiles, error) {
			files, truncated, err := client.PullRequestFiles(github.WithCaller(ctx, "pull request files"), repo, number)
			return keptPullFiles{Files: files, Truncated: truncated, Head: head}, err
		},
		changed: s.pullReread(p, repo, number),
	}
	if again {
		ask.wait = lastColdWait
	}
	return readLast(ctx, s.last, ask)
}

// pullFileDiff is one file's diff, from the files pullRequestFiles read. One
// they don't have may be new since: they are read again before it's refused.
func (s *Server) pullFileDiff(w http.ResponseWriter, r *http.Request) error {
	since := s.last.since()
	p, client, repo, number, err := s.pullRequestOf(r)
	if err != nil {
		return err
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		return errors.New("path is required")
	}
	for _, again := range []bool{false, true} {
		got, err := s.readPullFiles(r.Context(), p, client, repo, number, again, since)
		if err != nil {
			return err
		}
		for _, f := range got.Value.Files {
			if f.Path == path {
				return writeJSON(w, http.StatusOK, api.PullFileDiff{Path: f.Path, Patch: f.Patch, FetchedAt: &got.At, Stale: got.Stale})
			}
		}
		if !got.Stale {
			break
		}
	}
	return fmt.Errorf("pull request #%d changes no %s: %w", number, path, state.ErrNotFound)
}

// pullRequestImage serves a picture from a pull request's description, read
// with the project's GitHub account, which a private repository's
// attachments need; the token itself never leaves the daemon. Only GitHub's
// own hosts are read (github.Client.Image).
func (s *Server) pullRequestImage(w http.ResponseWriter, r *http.Request) error {
	_, client, repo, _, err := s.pullRequestOf(r)
	if err != nil {
		return err
	}
	res, err := client.Image(r.Context(), repo, r.URL.Query().Get("src"))
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
	if res.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// An SVG is an image here, never a page that runs.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, res.Body)
	return nil
}
