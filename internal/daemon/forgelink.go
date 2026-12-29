package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"agentbox/internal/api"
	"agentbox/internal/forge"
	"agentbox/internal/forges"
	"agentbox/internal/github"
	"agentbox/internal/state"
)

// The pull request or issue a link in an agent's terminal names, for the card
// the app shows while the link is pointed at. A terminal prints such links by
// the hundred, so nothing is read until one is hovered, then what the lists
// already hold is used, and the forge is asked at most once per link per
// forgeLinkTTL, whatever it answered.

const (
	// forgeLinkTTL is how long an answer, or a failure, is served again.
	forgeLinkTTL = time.Minute
	// forgeLinkListed is how old the pull request or issue list may be and
	// still answer for an open one. A merged or closed one hardly moves again.
	forgeLinkListed = 5 * time.Minute
	forgeLinksKept  = 200
)

type forgeLinks struct {
	mu      sync.Mutex
	byRef   map[string]forgeLinkEntry
	flights singleflight.Group
}

type forgeLinkEntry struct {
	link api.ForgeLink
	err  error
	at   time.Time
}

func (c *forgeLinks) get(key string, now time.Time) (forgeLinkEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.byRef[key]
	return e, ok && now.Sub(e.at) < forgeLinkTTL
}

func (c *forgeLinks) put(key string, e forgeLinkEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byRef == nil {
		c.byRef = map[string]forgeLinkEntry{}
	}
	if _, ok := c.byRef[key]; !ok && len(c.byRef) >= forgeLinksKept {
		oldest := ""
		for k, v := range c.byRef {
			if oldest == "" || v.at.Before(c.byRef[oldest].at) {
				oldest = k
			}
		}
		delete(c.byRef, oldest)
	}
	c.byRef[key] = e
}

// forgeRef is what a link names. Host and repo are empty for a bare number,
// which is in the project's own repository.
type forgeRef struct {
	host   string
	repo   string
	number int
	isPull bool
}

func (r forgeRef) String() string {
	return fmt.Sprintf("%s/%s %d %t", r.host, r.repo, r.number, r.isPull)
}

var (
	bareRef    = regexp.MustCompile(`^([#!])([1-9][0-9]{0,8})$`)
	gitHubPath = regexp.MustCompile(`^/([\w.-]+/[\w.-]+)/(pull|issues)/([1-9][0-9]{0,8})(?:/.*)?$`)
	gitLabPath = regexp.MustCompile(`^/([\w.-]+(?:/[\w.-]+)+)/-/(merge_requests|issues|work_items)/([1-9][0-9]{0,8})(?:/.*)?$`)
)

// parseForgeRef reads a pull request's or issue's address, "#123" or "!123".
func parseForgeRef(ref string) (forgeRef, bool) {
	if m := bareRef.FindStringSubmatch(ref); m != nil {
		n, _ := strconv.Atoi(m[2])
		return forgeRef{number: n, isPull: m[1] == "!"}, true
	}
	u, err := url.Parse(ref)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return forgeRef{}, false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	m := gitLabPath.FindStringSubmatch(u.Path)
	if host == "github.com" {
		m = gitHubPath.FindStringSubmatch(u.Path)
	}
	if m == nil {
		return forgeRef{}, false
	}
	n, _ := strconv.Atoi(m[3])
	return forgeRef{host: host, repo: m[1], number: n, isPull: m[2] == "pull" || m[2] == "merge_requests"}, true
}

// forgeLink answers GET /v1/projects/{project}/forge-link?ref=…
func (s *Server) forgeLink(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	ref, ok := parseForgeRef(r.URL.Query().Get("ref"))
	if !ok {
		return errors.New("ref is not a pull request or an issue: give its address, or #123")
	}
	key := p.Name + " " + ref.String()
	e, ok := s.forgeLinks.get(key, time.Now())
	if !ok {
		// Shared, so not cut short when the request that started it goes.
		ctx := context.WithoutCancel(r.Context())
		v, _, _ := s.forgeLinks.flights.Do(key, func() (any, error) {
			link, err := s.readForgeLink(ctx, p, ref)
			e := forgeLinkEntry{link: link, err: err, at: time.Now()}
			s.forgeLinks.put(key, e)
			return e, nil
		})
		e = v.(forgeLinkEntry)
	}
	if e.err != nil {
		return e.err
	}
	return writeJSON(w, http.StatusOK, e.link)
}

// readForgeLink finds the repository ref is in and what the number names. An
// address in another project's repository is read with that project's account;
// one in a repository of no project, with p's, when it is on the same host.
func (s *Server) readForgeLink(ctx context.Context, p state.Project, ref forgeRef) (api.ForgeLink, error) {
	remote, err := s.remoteOf(ctx, p)
	owner := p.Name
	switch {
	case ref.host == "" && err != nil:
		return api.ForgeLink{}, err
	case ref.host == "" || err == nil && ref.in(remote):
	default:
		owner = ""
		projects, listErr := s.store.Projects(ctx)
		if listErr != nil {
			return api.ForgeLink{}, listErr
		}
		for _, other := range projects {
			if r, otherErr := s.remoteOf(ctx, other); other.Name != p.Name && otherErr == nil && ref.in(r) {
				p, remote, owner = other, r, other.Name
				break
			}
		}
		if owner == "" {
			if err != nil || !ref.on(remote) {
				return api.ForgeLink{}, fmt.Errorf("no account of this project reads %s", ref.host)
			}
			remote.Repo = forge.NestedRepo(ref.repo)
		}
	}
	link := api.ForgeLink{Repo: remote.Repo.String(), Number: ref.number, Project: owner}
	if owner != "" && s.listedForgeLink(p, remote, ref, &link) {
		return link, nil
	}
	token, err := s.forgeToken(p, remote, "")
	if err != nil {
		return api.ForgeLink{}, err
	}
	got, err := forges.New(remote, token, s.forgeOptions(ctx)).Lookup(github.WithCaller(ctx, "terminal links"), remote.Repo, ref.number, ref.isPull)
	if err != nil {
		return api.ForgeLink{}, err
	}
	link.Kind = api.ForgeLinkIssue
	if got.IsPull {
		link.Kind = api.ForgeLinkPull
	}
	link.Title, link.State, link.Checks, link.Draft, link.URL, link.Author = got.Title, got.State, got.Checks, got.Draft, got.URL, got.Author
	return link, nil
}

// on is whether the address is on a remote's host. A stored host may have a
// port the address has too.
func (r forgeRef) on(remote forge.Remote) bool { return strings.EqualFold(r.host, remote.Host) }

func (r forgeRef) in(remote forge.Remote) bool {
	return r.on(remote) && strings.EqualFold(r.repo, remote.Repo.String())
}

// listedForgeLink fills link in from the pull request and issue lists the app
// already read, and says whether they had it.
func (s *Server) listedForgeLink(p state.Project, remote forge.Remote, ref forgeRef, link *api.ForgeLink) bool {
	key := remote.Repo.String()
	recent := time.Now().Add(-forgeLinkListed)
	// GitLab's "#5" and "!5" are two things; GitHub's number is one.
	if remote.Kind == forge.GitHub || ref.isPull {
		entry, _ := s.pulls.state(key)
		for _, pr := range entry.prs {
			if pr.Number == ref.number && (pr.State != "open" || entry.at.After(recent)) {
				s.prWatch.overlay(p.Name, &pr)
				link.Kind, link.Title, link.State, link.Checks, link.Draft, link.URL, link.Author = api.ForgeLinkPull, pr.Title, pr.State, pr.Checks, pr.Draft, pr.URL, pr.Author
				return true
			}
		}
	}
	if remote.Kind == forge.GitHub || !ref.isPull {
		issues, _ := peekLast[[]github.Issue](s.last, lastIssues, state.LastReadProject(p.Name), key, recent)
		for _, is := range issues {
			if is.Number == ref.number {
				link.Kind, link.Title, link.State, link.URL, link.Author = api.ForgeLinkIssue, is.Title, "open", is.URL, is.Author
				return true
			}
		}
	}
	return false
}
