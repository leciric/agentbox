package daemon

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/github"

	"golang.org/x/sync/errgroup"
)

// The repositories the Add project dialog and the first run find one in.
//
// GitHub's list of what an account reaches (/user/repos) can't be searched,
// and its search can't be asked for "everything I reach": it takes named
// owners, misses repositories the account is an outside collaborator on, and
// allows 30 requests a minute. So the daemon reads the whole list, a hundred
// a request, keeps it in memory for a while and matches names itself. An
// account with 3,000 repositories costs 30 of the hour's 5,000 requests per
// reading, and nothing per letter typed. The first page, the recently pushed
// ones, is answered as soon as it is there; the rest are read behind it.

const (
	// repoListTTL is how old a list may be before asking for it reads it
	// again, behind the answer. The app has a refresh button for sooner.
	repoListTTL = 10 * time.Minute
	// repoListRetry is how soon a reading that failed is tried again.
	repoListRetry = 15 * time.Second
	// repoListKeep is how long a list nobody asks for is kept.
	repoListKeep = time.Hour
	// repoListTimeout bounds one reading.
	repoListTimeout = 3 * time.Minute
	// repoListPages bounds one reading in requests: 10,000 repositories.
	repoListPages = 100
	// repoListAtOnce is how many pages are read at a time, few enough for
	// GitHub's limit on simultaneous requests.
	repoListAtOnce = 6
	// repoMatchLimit is how many matches one answer carries.
	repoMatchLimit = 50
	// ssoOrgLimit is how many organisations' names are looked up for a hint.
	ssoOrgLimit = 5
)

// errNoGitHubAccount is the first run asking for repositories before any
// GitHub account was added.
var errNoGitHubAccount = errors.New("no GitHub account yet: sign in to GitHub first")

// githubRepos lists the repositories the default GitHub account can push to
// among the most recently pushed, which the native app's first run shows.
func (s *Server) githubRepos(w http.ResponseWriter, r *http.Request) error {
	_, token, err := s.repoAccount("")
	if err != nil {
		return err
	}
	if token == "" {
		return errNoGitHubAccount
	}
	repos, err := s.gitHub(token).UserRepos(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, toAPIRepos(repos))
}

// repoAccount is the stored account to list repositories with, the default
// one for "", and its token: "" when there is none.
func (s *Server) repoAccount(account string) (name, token string, err error) {
	creds := s.manager(nil).Creds
	if account == "" {
		if account, err = creds.DefaultGitHubAccount(); err != nil || account == "" {
			return "", "", err
		}
	}
	token, err = creds.GitHubToken(account)
	return account, token, err
}

func toAPIRepos(repos []github.UserRepo) []api.GitHubRepo {
	out := make([]api.GitHubRepo, 0, len(repos))
	for _, repo := range repos {
		one := api.GitHubRepo{FullName: repo.FullName, Description: repo.Description, Private: repo.Private, CloneURL: repo.CloneURL,
			ReadOnly: !repo.Permissions.Push || repo.Archived, Archived: repo.Archived}
		if !repo.PushedAt.IsZero() {
			one.PushedAt = repo.PushedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, one)
	}
	return out
}

// searchGitHubRepos answers GET /v1/github/repos/search. What stops GitHub
// from being read is part of the answer rather than an error, since a list
// read before it is still worth showing.
func (s *Server) searchGitHubRepos(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	asked := strings.TrimSpace(q.Get("account"))
	if err := s.checkGitHubAccount(asked); err != nil {
		return err
	}
	account, token, err := s.repoAccount(asked)
	if err != nil {
		return err
	}
	if token == "" {
		return writeJSON(w, http.StatusOK, api.GitHubRepoSearch{Account: account, Repos: []api.GitHubRepo{},
			Error: &api.GitHubError{Kind: api.GitHubNoAccount, Message: errNoGitHubAccount.Error(), Account: account}})
	}
	login, _ := s.manager(nil).Creds.GitHubLogin(account)
	// The reading outlives the dialog's first question, and serves the next
	// ones, so it runs on the daemon's context rather than the request's, and
	// Run waits for it.
	run := s.background()
	list, err := s.repoLists.get(r.Context(), s.gitHub(token), q.Get("refresh") != "", func(read func(context.Context)) bool {
		if run.Err() != nil {
			return false // stopping: Run may be waiting already
		}
		s.bgChecks.Go(func() { read(run) })
		return true
	})
	if err != nil {
		return err
	}
	matched := matchRepos(list.repos, q.Get("q"))
	out := api.GitHubRepoSearch{
		Account: account, Login: login,
		Repos: toAPIRepos(matched[:min(len(matched), repoMatchLimit)]), Matches: len(matched),
		Read: len(list.repos), Reading: list.reading, Truncated: list.truncated,
		SSOOrgs: list.ssoOrgs, SSOUnnamed: list.ssoUnnamed,
		FineGrained: strings.HasPrefix(token, "github_pat_"),
	}
	if list.oauthClient != "" {
		out.AccessURL = "https://github.com/settings/connections/applications/" + list.oauthClient
	}
	if failed := newPullsErr(list.err); failed.failed() {
		out.Error = &api.GitHubError{Kind: failed.kind, Message: failed.message, Account: account, Login: login}
		if failed.resetAt != 0 {
			at := time.Unix(failed.resetAt, 0)
			out.Error.ResetAt = &at
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

// matchRepos is the repositories whose name (owner/name) or description has
// every word of query, whatever the case: those whose own name starts with
// it first, then those with it in their name, then the rest, each most
// recently pushed first, as repos is.
func matchRepos(repos []github.UserRepo, query string) []github.UserRepo {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return repos
	}
	const ranks = 4
	var by [ranks][]github.UserRepo
	for _, r := range repos {
		if rank := repoRank(r, words); rank < ranks {
			by[rank] = append(by[rank], r)
		}
	}
	return slices.Concat(by[:]...)
}

// repoRank is how well a repository matches, 0 the best and 4 not at all.
func repoRank(r github.UserRepo, words []string) int {
	full := strings.ToLower(r.FullName)
	_, name, _ := strings.Cut(full, "/")
	all := func(text string) bool {
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
	}
	switch {
	case len(words) == 1 && (name == words[0] || full == words[0]):
		return 0
	case len(words) == 1 && (strings.HasPrefix(name, words[0]) || strings.HasPrefix(full, words[0])):
		return 1
	case all(full):
		return 2
	case all(full + " " + strings.ToLower(r.Description)):
		return 3
	}
	return 4
}

// repoLists is each account's repositories as last read, by the fingerprint
// of its token, so another login for the same account starts afresh.
type repoLists struct {
	mu sync.Mutex
	by map[string]*repoList
}

// repoList is one account's repositories, most recently pushed first. Its
// slices are replaced, never changed, so a copy of it can be read unlocked.
type repoList struct {
	repos       []github.UserRepo
	truncated   bool
	ssoOrgs     []string
	ssoUnnamed  int
	oauthClient string
	err         error // why the last reading stopped

	reading bool
	first   chan struct{} // closed once the reading has something to show, or ended
	readAt  time.Time     // when the last reading ended
	whole   bool          // whether repos is a whole reading's, not what one got to
	used    time.Time
}

func (l *repoList) stale(now time.Time) bool {
	if l.err != nil {
		return now.Sub(l.readAt) > repoListRetry
	}
	return now.Sub(l.readAt) > repoListTTL
}

// get is the list for c's token as it is now, having started reading it when
// it is missing, old or refresh asks. It waits only when there is nothing to
// show yet, for the first page. start runs a reading in the background, or
// says it can't.
func (ls *repoLists) get(ctx context.Context, c github.Client, refresh bool, start func(read func(context.Context)) bool) (repoList, error) {
	key := github.Fingerprint(c.Token)
	now := time.Now()
	ls.mu.Lock()
	for k, l := range ls.by {
		if k != key && !l.reading && now.Sub(l.used) > repoListKeep {
			delete(ls.by, k)
		}
	}
	l := ls.by[key]
	if l == nil {
		l = &repoList{}
		if ls.by == nil {
			ls.by = map[string]*repoList{}
		}
		ls.by[key] = l
	}
	l.used = now
	if !l.reading && (refresh || l.stale(now)) {
		// The reading takes ls.mu only once it has a page, after this lets go.
		first := make(chan struct{})
		if start(func(ctx context.Context) { ls.read(ctx, c, l, first) }) {
			l.reading, l.first = true, first
		}
	}
	first, wait := l.first, l.reading && len(l.repos) == 0
	ls.mu.Unlock()
	if wait {
		select {
		case <-first:
		case <-ctx.Done():
			return repoList{}, ctx.Err()
		}
	}
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return *l, nil
}

// read reads every page into l: the first alone, which says how many there
// are, then the rest a few at a time. A first reading shows what it has as it
// goes; a later one replaces the list when it is done, and leaves it as it
// was when it fails.
func (ls *repoLists) read(ctx context.Context, c github.Client, l *repoList, first chan struct{}) {
	ctx, cancel := context.WithTimeout(github.WithCaller(ctx, "repositories"), repoListTimeout)
	defer cancel()
	var opened sync.Once
	open := func() { opened.Do(func() { close(first) }) }

	var mu sync.Mutex
	var got []github.UserRepo
	add := func(repos []github.UserRepo) {
		mu.Lock()
		defer mu.Unlock()
		got = mergeRepos(got, repos)
		ls.mu.Lock()
		if !l.whole && len(got) > len(l.repos) {
			l.repos = got
		}
		ls.mu.Unlock()
	}

	page, err := c.UserReposPage(ctx, 1)
	var orgs []string
	if err == nil {
		add(page.Repos)
		open()
		// One page failing stops the others: they would fail the same way.
		g, ctx := errgroup.WithContext(ctx)
		g.SetLimit(repoListAtOnce)
		for n := 2; n <= min(page.Last, repoListPages); n++ {
			g.Go(func() error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				next, err := c.UserReposPage(ctx, n)
				if err != nil {
					return err
				}
				add(next.Repos)
				return nil
			})
		}
		err = g.Wait()
	}
	if err == nil {
		for _, id := range page.SSOOrgs[:min(len(page.SSOOrgs), ssoOrgLimit)] {
			if login, err := c.LoginOf(ctx, id); err == nil && login != "" {
				orgs = append(orgs, login)
			}
		}
	}

	ls.mu.Lock()
	l.reading, l.readAt, l.err = false, time.Now(), err
	if err == nil {
		l.repos, l.whole = got, true
		l.truncated = page.Last > repoListPages
		l.ssoOrgs, l.ssoUnnamed, l.oauthClient = orgs, len(page.SSOOrgs)-len(orgs), page.OAuthClient
	}
	ls.mu.Unlock()
	open()
}

// mergeRepos is a and b as one new list, most recently pushed first. A push
// while the pages are read moves a repository from one to another, so one
// may come twice.
func mergeRepos(a, b []github.UserRepo) []github.UserRepo {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]github.UserRepo, 0, len(a)+len(b))
	for _, r := range slices.Concat(a, b) {
		if !seen[r.FullName] {
			seen[r.FullName] = true
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b github.UserRepo) int {
		return cmp.Or(b.PushedAt.Compare(a.PushedAt), strings.Compare(a.FullName, b.FullName))
	})
	return out
}
