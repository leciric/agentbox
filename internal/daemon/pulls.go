package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"agentbox/internal/api"
	"agentbox/internal/forge"
	"agentbox/internal/forges"
	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// gitHub is a GitHub client with token, on the API root the daemon was given,
// for what only GitHub accounts do: checking whose a token is.
func (s *Server) gitHub(token string) github.Client {
	return github.Client{Token: token, BaseURL: s.cfg.GitHubAPI}
}

const (
	// pullsTTL is how old a repository's answer may be before the next
	// request starts a refresh behind it.
	pullsTTL = 30 * time.Second
	// pullsBranchTTL is how long a lookup of an agent the list page had no
	// pull request for is believed. A pull request opened later arrives in
	// the list itself, which is sorted by when each last moved, so this only
	// holds answers about agents whose pull request is older than the whole
	// page. A new commit on the agent's branch is a new lookup.
	pullsBranchTTL = 10 * time.Minute
	// pullsLookupKeep is how long a lookup no refresh asked about again is
	// kept: the agents that finished are asked about whenever the review list
	// is read, so this only lets go of the tips of agents long gone.
	pullsLookupKeep = 24 * time.Hour
	// pullsFetchTimeout bounds one background refresh.
	pullsFetchTimeout = 60 * time.Second
	// pullsBranchLookups is how many per-agent lookups run at once.
	pullsBranchLookups = 4
	// agentCommitsLimit is how many of an agent's own commits are read to
	// recognise its pull request by: plenty for one branch's work, and a bound
	// on an agent whose base went missing.
	agentCommitsLimit = 200
	// pullsLookupCommits is how many of an agent's newest commits a lookup
	// asks GitHub about, newest first, before deciding it has no pull request:
	// an agent often commits again after its work was pushed, and GitHub has
	// never heard of those.
	pullsLookupCommits = 3
)

// agentHead is what recognises an agent's pull request: the commits the agent
// made, not the name of a branch. The branch an agent works on is its own,
// but its work reaches GitHub under whatever name whoever pushed it chose —
// feat/…, fix/…, anything — so a pull request is the agent's when its head is
// one of the agent's own commits. That also keeps an old pull request from a
// branch whose name is being reused off an agent that never made its commits.
//
// An agent may have more than one branch: told to open a follow-up pull
// request, it switches to a new branch in its worktree. The daemon never sees
// that happen — the push and `gh pr create` go from its machine straight to
// GitHub — but the worktree's reflog keeps it, so each branch the agent made
// there is a head of its own (gitrepo.CheckedOutSince), its first branch first.
type agentHead struct {
	agent  string
	branch string
	tip    string   // where the branch is; "" when it has none, or hasn't moved from where the agent started
	own    []string // the agent's own commits, newest first: on the branch, not on where it started or its base branch
	// failed is git failing to read the branch (ENFILE, say): tip and own
	// are then unknown, not empty, and nothing is to be decided from them.
	failed bool
}

// unreadHeads is the agents any of whose heads git couldn't read.
func unreadHeads(heads []agentHead) map[string]bool {
	out := map[string]bool{}
	for _, h := range heads {
		if h.failed {
			out[h.agent] = true
		}
	}
	return out
}

func (h agentHead) owns(sha string) bool {
	return sha != "" && slices.Contains(h.own, sha)
}

// claims reports whether a pull request is this agent's: its head is the
// agent's branch, or exactly where the agent's branch is. A commit in the
// agent's history says nothing: an agent that took in newer main carries the
// heads of pull requests that were merged into it.
func (h agentHead) claims(pr api.PullRequest) bool { return h.claimsHead(pr.HeadBranch, pr.HeadSHA) }

func (h agentHead) claimsHead(branch, sha string) bool {
	return (h.branch != "" && branch == h.branch) || (h.tip != "" && sha == h.tip)
}

// agentHeads reads each worker agent's commits from the project's repository,
// a few at a time: one head per branch, each agent's first branch first. Every
// poll of a project's fleet and reviews asks, so a branch costs a git process
// only when it, or what it's compared with, has moved (ownCommits).
func agentHeads(root string, agents []state.Agent) []agentHead {
	type job struct {
		a      state.Agent
		branch string
		failed bool
	}
	var jobs []job
	for _, a := range agents {
		if a.IsLead() || a.Branch == "" {
			continue
		}
		// Its other branches unread, its first is all there is to go by,
		// and that is known to be partial.
		branches, err := agentBranches(a, agents)
		for _, branch := range branches {
			jobs = append(jobs, job{a, branch, err != nil})
		}
	}
	out := make([]agentHead, len(jobs))
	if len(jobs) == 0 {
		return out
	}
	refs, err := gitrepo.ReadRefs(root)
	if err != nil || refs.Rewritten(root) {
		refs = nil // each branch is asked for by name
	}
	var g errgroup.Group
	g.SetLimit(changesConcurrency)
	for i, j := range jobs {
		g.Go(func() error {
			out[i] = agentHeadOf(root, j.a, j.branch, refs)
			out[i].failed = out[i].failed || j.failed
			return nil
		})
	}
	_ = g.Wait()
	return out
}

// agentBranches is every branch of a's: the one it was made with, then the
// ones it made in its worktree since, newest first. A branch that is its base
// or another of agents' own isn't one of its, whoever checked it out. With
// an error the others couldn't be read, and the first is still there.
func agentBranches(a state.Agent, agents []state.Agent) ([]string, error) {
	out := []string{a.Branch}
	if a.Worktree == "" {
		return out, nil
	}
	others, err := gitrepo.CheckedOutSince(a.Worktree, a.CreatedAt)
	for _, branch := range others {
		if branch == a.Branch || branch == a.BaseRef || slices.ContainsFunc(agents, func(o state.Agent) bool { return o.Branch == branch }) {
			continue
		}
		out = append(out, branch)
	}
	return out, err
}

// ownCommits is the last answer for each branch, by its repository, name and
// the commit its agent started from.
var ownCommits sync.Map // ownCommitsKey → ownCommitsRead

type ownCommitsKey struct{ root, branch, base string }

type ownCommitsRead struct {
	of  string // the commits it was worked out from, which settle it
	own []string
	// byName is a branch git has to be asked for by name: one of the commits
	// isn't in the repository.
	byName bool
}

// branchCommits is gitrepo.BranchCommits for a's branch, not a git process
// when nothing it depends on has moved since the last.
func branchCommits(root string, a state.Agent, branch string, refs gitrepo.Refs, not []string) (tip string, own []string, err error) {
	if refs == nil || !refs.Current(root, branch) {
		return gitrepo.BranchCommits(root, branch, agentCommitsLimit, not...)
	}
	if tip = refs["refs/heads/"+branch]; tip == "" {
		return "", nil, nil // the branch is gone
	}
	var hashes []string
	if a.BaseCommit != "" {
		hashes = append(hashes, a.BaseCommit)
	}
	if a.BaseRef != "" && a.BaseRef != branch {
		base := refs.Resolve(a.BaseRef)
		if base == "" {
			tip = "" // git may know it by more than these refs
		}
		hashes = append(append(hashes, base), refs.OnRemotes(a.BaseRef)...)
	}
	if tip == "" {
		return gitrepo.BranchCommits(root, branch, agentCommitsLimit, not...)
	}
	key, of := ownCommitsKey{root, branch, a.BaseCommit}, tip+" "+strings.Join(hashes, " ")
	if last, ok := ownCommits.Load(key); ok && last.(ownCommitsRead).of == of {
		if last := last.(ownCommitsRead); !last.byName {
			return tip, last.own, nil
		}
		return gitrepo.BranchCommits(root, branch, agentCommitsLimit, not...)
	}
	if own, err = gitrepo.CommitsNotOn(root, tip, agentCommitsLimit, hashes...); err != nil {
		// The commit it started from may not be here, and come later: by name,
		// git leaves it out, and the answer isn't kept.
		ownCommits.Store(key, ownCommitsRead{of: of, byName: true})
		return gitrepo.BranchCommits(root, branch, agentCommitsLimit, not...)
	}
	ownCommits.Store(key, ownCommitsRead{of: of, own: own})
	return tip, own, nil
}

// agentHeadOf reads one of a's branches, refs being the repository's, or nil
// to ask git for this branch alone.
func agentHeadOf(root string, a state.Agent, branch string, refs gitrepo.Refs) agentHead {
	h := agentHead{agent: a.Name, branch: branch}
	var not []string
	if a.BaseCommit != "" {
		not = append(not, a.BaseCommit)
	}
	// The base branch as it is now, too: an agent that rebased onto a newer
	// main doesn't own what it picked up, pull requests merged in included.
	// And every remote's copy of it, as last fetched: what is already on
	// origin/main is never the agent's own, even when the local main is
	// behind it — an agent made from a stale main that caught up with
	// origin's would otherwise own every pull request merged in between.
	if a.BaseRef != "" && a.BaseRef != branch {
		not = append(not, a.BaseRef)
		if a.BaseRef != "HEAD" {
			not = append(not, "--glob=refs/remotes/*/"+a.BaseRef)
		}
	}
	tip, own, err := branchCommits(root, a, branch, refs, not)
	if err != nil {
		h.failed = true
		return h
	}
	h.tip, h.own = tip, own
	if tip == a.BaseCommit && len(own) == 0 {
		h.tip = "" // it hasn't moved: there is nothing of its own to find
	}
	return h
}

// pullsCache keeps what GitHub said about a repository — its pull requests,
// what the account may merge, and the pull request of an agent branch the
// list page didn't carry — and hands out whatever it holds at once.
//
// Both the Pull requests tab and the fleet read it, and both poll, while
// GitHub takes hundreds of milliseconds to answer: a list a few seconds old,
// on screen now, is worth more than a fresh one behind a spinner
// (D54). A stale entry is
// refreshed in the background, one refresh at a time per repository, and the
// refresh announces itself when something moved.
type pullsCache struct {
	mu        sync.Mutex
	ttl       time.Duration // how old an answer may be before it's refreshed
	branchTTL time.Duration // how long a per-branch answer is believed
	byRepo    map[string]pullsEntry
	fetching  map[string]bool
	// gen counts how often a merge overtook a repository's answer, so a
	// refresh that was in flight over it doesn't put the pre-merge list back.
	gen map[string]int
	// projects are the projects each repository was read for, so search can
	// look through what the cache holds without asking git for every
	// project's origin again.
	projects map[string][]string
	// edits serialises label edits per repository: each reads a pull
	// request's labels and writes the whole set back, so two at once would
	// lose one.
	edits map[string]*sync.Mutex
	now   func() time.Time
	// looked is the projects and repositories whose copy on disk was looked for.
	looked map[string]*sync.Once
}

type pullsEntry struct {
	prs           []api.PullRequest
	canMerge      bool
	canMergeKnown bool
	mergeMethods  []string
	// listErr is why the pull requests couldn't be read; infoErr is why the
	// repository's merge settings couldn't be. They are kept apart because
	// the fleet only shows pull requests and never merges: a token that can
	// list but not read the repository is not the fleet's problem. Each keeps
	// what kind of failure it was as well as its text, so a repository this
	// account can't see is still told from a token GitHub refused after the
	// answer has been through the cache.
	listErr pullsErr
	infoErr pullsErr
	at      time.Time // when GitHub answered; zero means it never has
	// listedAt is when prs were read, when that was before at: GitHub's
	// rate limit refused the read at at, and the list read before is kept.
	listedAt time.Time
	// stale is set when a merge made through AgentBox overtook the answer:
	// it's still served, so no list empties while GitHub is re-read, but
	// the next request re-reads it whatever its age.
	stale bool
	// restored is what an earlier daemon read (lastreads.go): GitHub hasn't
	// answered this one yet. at is zero until it was asked, and listedAt says
	// when it was read. Only what is for showing sees it
	// (projectPullsShown); everyone else gets known's.
	restored bool
	// revoked is the list refused to this account after it could be read:
	// what was read is dropped, and agents' pull requests are unknown.
	revoked bool
	// every is how often the list is read again now: the TTL, stretched while
	// the account's budget is low (claimSlowed).
	every time.Duration
	// lookups holds what a lookup found for an agent the list page had no
	// pull request for, by the commit its branch was at — including that it
	// found nothing, so an agent whose work was never pushed isn't one GitHub
	// call per refresh. A new commit is a new key, and a new lookup.
	lookups map[string]lookedUp
}

type lookedUp struct {
	prs    []api.PullRequest // the pull requests carrying the commit named in via, most recently updated first
	via    string
	at     time.Time
	failed bool // the lookup failed; believed enough not to retry until the next refresh
}

func newPullsCache() *pullsCache {
	return &pullsCache{
		ttl: pullsTTL, branchTTL: pullsBranchTTL,
		byRepo: map[string]pullsEntry{}, fetching: map[string]bool{}, gen: map[string]int{},
		projects: map[string][]string{}, edits: map[string]*sync.Mutex{}, now: time.Now, looked: map[string]*sync.Once{},
	}
}

// state is what the cache holds for a repository, fresh or not, and whether a
// refresh is running behind it.
func (c *pullsCache) state(key string) (pullsEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byRepo[key], c.fetching[key]
}

// restore puts what an earlier daemon read of a repository in the cache, load
// reading it from disk, unless GitHub has answered by now. Whoever asks while
// it loads waits for it: answered without, it would show nothing, and a refresh
// it started would put its own failure where the copy goes.
func (c *pullsCache) restore(project, key string, load func() (pullsEntry, bool)) {
	k := project + " " + key
	c.mu.Lock()
	once := c.looked[k]
	if once == nil {
		once = &sync.Once{}
		c.looked[k] = once
	}
	c.mu.Unlock()
	once.Do(func() {
		e, ok := load()
		c.mu.Lock()
		defer c.mu.Unlock()
		// Not when everything was forgotten meanwhile (reset).
		if _, has := c.byRepo[key]; ok && !has && c.looked[k] == once {
			e.stale, e.restored = true, true
			c.byRepo[key] = e
		}
	})
}

// readFor records that key is project's repository.
func (c *pullsCache) readFor(key, project string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.projects[key], project) {
		c.projects[key] = append(c.projects[key], project)
	}
}

// forget drops a removed project: what is read later for another project on
// the same repository isn't kept, or announced, for it any more.
func (c *pullsCache) forget(project string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, projects := range c.projects {
		left := slices.DeleteFunc(slices.Clone(projects), func(p string) bool { return p == project })
		if len(left) == 0 {
			delete(c.projects, key)
		} else {
			c.projects[key] = left
		}
	}
}

// known is every pull request the cache holds, by the project it was read for.
func (c *pullsCache) known() map[string][]api.PullRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string][]api.PullRequest{}
	for key, projects := range c.projects {
		for _, project := range projects {
			out[project] = append(out[project], c.byRepo[key].prs...)
		}
	}
	return out
}

// claim marks a refresh as started when one is wanted and none is running,
// and returns the generation to hand back to finish. A refresh is wanted when
// nothing is cached, when what is cached is older than the TTL, or when an
// agent has commits that a working answer says nothing about — a new agent,
// or one that pushed again, shouldn't wait out the TTL to learn it has a pull
// request.
func (c *pullsCache) claim(key string, heads []agentHead) (int, bool) {
	return c.claimSlowed(key, heads, 1)
}

// claimSlowed is claim with both TTLs stretched by slowdown: the account's
// budget is running low (github.Client.Slowdown), and the list is re-read
// less often until it fills up again.
func (c *pullsCache) claimSlowed(key string, heads []agentHead, slowdown float64) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.byRepo[key]
	ttl := time.Duration(float64(c.ttl) * max(slowdown, 1))
	if ok {
		e.every = ttl
		c.byRepo[key] = e
	}
	if c.fetching[key] {
		return 0, false
	}
	branchTTL := time.Duration(float64(c.branchTTL) * max(slowdown, 1))
	// An entry whose list failed is only retried on the TTL: an unknown
	// branch must never turn a broken GitHub into a call per request.
	if ok && !e.stale && c.now().Sub(e.at) < ttl && (e.listErr.failed() || e.knows(heads, c.now(), branchTTL)) {
		return 0, false
	}
	c.fetching[key] = true
	return c.gen[key], true
}

// finish stores a refresh's answer, and reports whether it was stored and
// whether anything a client can see moved. An answer for a generation the
// cache has moved past — a merge or a label edit overtook it while the refresh
// was in flight — is dropped.
func (c *pullsCache) finish(key string, gen int, e pullsEntry) (entry pullsEntry, stored, changed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.fetching, key)
	if c.gen[key] != gen {
		return pullsEntry{}, false, false
	}
	e.at = c.now()
	before, had := c.byRepo[key]
	e.every = before.every
	c.byRepo[key] = e
	// A stale answer was being served as "reading GitHub": the read that
	// replaces it is news even when GitHub agrees with it.
	return e, true, !had || before.stale || !before.same(e)
}

// merged records that a pull request of a repository was merged, and makes
// the cache ignore any refresh already in flight for it. What it holds stays:
// dropping it answered the app's refetch after a merge with an empty list, as
// though nothing had ever been read, and emptied the Pull requests tab and
// every agent's pull request badge until GitHub was read again. It is marked
// stale instead, so the next request re-reads GitHub behind it, and the one
// pull request is marked merged on it, which the merge has just proved.
func (c *pullsCache) merged(key string, number int) {
	c.edit(key, number, true, func(pr *api.PullRequest) { pr.State = "merged" })
}

// labelled records a pull request's labels as GitHub answered an edit of
// them. Nothing else about the repository moved, so it isn't marked stale;
// only a refresh in flight, which may have read the labels before the edit,
// is ignored.
func (c *pullsCache) labelled(key string, number int, labels []api.Label) {
	c.edit(key, number, false, func(pr *api.PullRequest) { pr.Labels = labels })
}

// edit changes one pull request of what the cache holds for a repository, on
// what AgentBox itself just did to it, and makes the cache ignore any refresh
// already in flight, which read GitHub before the change.
func (c *pullsCache) edit(key string, number int, stale bool, change func(*api.PullRequest)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen[key]++
	e, ok := c.byRepo[key]
	if !ok {
		return
	}
	// e.prs is shared with whoever is reading it, so the change goes on a copy.
	e.prs = slices.Clone(e.prs)
	for i := range e.prs {
		if e.prs[i].Number == number {
			change(&e.prs[i])
		}
	}
	e.stale = e.stale || stale
	c.byRepo[key] = e
}

// invalidate marks what the cache holds for a repository stale, so the next
// request re-reads GitHub whatever its age: something outside AgentBox moved
// it, or the user asked.
func (c *pullsCache) invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.byRepo[key]; ok {
		e.stale = true
		c.byRepo[key] = e
	}
}

// reposOf is the repositories the cache read for a project.
func (c *pullsCache) reposOf(project string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for key, projects := range c.projects {
		if slices.Contains(projects, project) {
			out = append(out, key)
		}
	}
	return out
}

// projectsOf is the projects a repository was read for.
func (c *pullsCache) projectsOf(key string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.projects[key])
}

// editing locks a repository's label edits; the caller unlocks.
func (c *pullsCache) editing(key string) *sync.Mutex {
	c.mu.Lock()
	m, ok := c.edits[key]
	if !ok {
		m = &sync.Mutex{}
		c.edits[key] = m
	}
	c.mu.Unlock()
	m.Lock()
	return m
}

// reset forgets everything, for when the GitHub account behind it changed:
// what the old token could see says nothing about what the new one can.
func (c *pullsCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.byRepo {
		c.gen[key]++
	}
	for key := range c.fetching {
		if _, ok := c.byRepo[key]; !ok {
			c.gen[key]++
		}
	}
	clear(c.byRepo)
	clear(c.looked)
}

// known is e for whoever acts on it: without what only an earlier daemon
// read, as though GitHub had never answered.
func (e pullsEntry) known() pullsEntry {
	if !e.restored {
		return e
	}
	return pullsEntry{at: e.at, listErr: e.listErr, infoErr: e.infoErr, stale: e.stale}
}

// old says what e holds may well have changed since: GitHub hasn't answered
// for a while, or can't.
func (e pullsEntry) old(now time.Time) bool {
	at := e.readAt()
	return !at.IsZero() && (e.restored || e.listErr.failed() || now.Sub(at) >= oldAfter(e.every))
}

// knows reports whether the entry can answer for every one of these agents:
// either the list page carries a pull request of its, or a lookup of where
// its branch is still stands.
func (e pullsEntry) knows(heads []agentHead, now time.Time, lookupTTL time.Duration) bool {
	for _, h := range heads {
		if h.tip == "" || e.listed(h) != nil {
			continue
		}
		if l, ok := e.lookups[h.tip]; ok && now.Sub(l.at) < lookupTTL {
			continue
		}
		return false
	}
	return true
}

// answered reports whether the entry can say if h has a pull request: GitHub
// answered, and either h's work is on the list page or a lookup asked about
// its tip. With the list refused, what is served is all there is to go by.
// A head git couldn't read has no tip to ask about, and no answer.
func (e pullsEntry) answered(h agentHead) bool {
	if e.at.IsZero() || h.failed || e.revoked {
		return false
	}
	if h.tip == "" || e.listErr.failed() || e.listed(h) != nil {
		return true
	}
	_, ok := e.lookups[h.tip]
	return ok
}

// listed is the agent's pull request from the list page, if it carries one.
// The list is sorted by when each pull request last moved, so an agent with
// several gets the open one that moved last, or the one that moved last when
// none is open: a follow-up stacked on a merged one carries its commits too.
func (e pullsEntry) listed(h agentHead) *api.PullRequest {
	var out *api.PullRequest
	for i := range e.prs {
		if h.claims(e.prs[i]) {
			if e.prs[i].State == "open" {
				return &e.prs[i]
			}
			if out == nil {
				out = &e.prs[i]
			}
		}
	}
	return out
}

// found is the agent's pull request from a lookup, if one found it.
func (e pullsEntry) found(h agentHead) *api.PullRequest {
	l, ok := e.lookups[h.tip]
	if !ok || h.tip == "" {
		return nil
	}
	for i := range l.prs {
		if h.claims(l.prs[i]) {
			return &l.prs[i]
		}
	}
	return nil
}

// byAgent is each agent's pull request, the list first and the lookups behind
// it. An agent with a branch of its own for each of several pull requests gets
// the one that matters now (laterPR). The values are copies: the entry itself
// is shared with whoever else is reading the cache.
func (e pullsEntry) byAgent(heads []agentHead) map[string]*api.PullRequest {
	out := make(map[string]*api.PullRequest, len(heads))
	for _, h := range heads {
		pr := e.listed(h)
		if pr == nil {
			pr = e.found(h)
		}
		if pr != nil && laterPR(pr, out[h.agent]) {
			c := *pr
			out[h.agent] = &c
		}
	}
	return out
}

// laterPR reports whether pr, one of an agent's pull requests, is the one to
// show and judge it by over another, than: an open one over one merged or
// closed, which is done with, then the one that moved last, then the one
// opened last. While any is open the agent isn't done (prEnded).
func laterPR(pr, than *api.PullRequest) bool {
	switch {
	case than == nil:
		return true
	case (pr.State == "open") != (than.State == "open"):
		return pr.State == "open"
	case pr.UpdatedAt != nil && than.UpdatedAt != nil && !pr.UpdatedAt.Equal(*than.UpdatedAt):
		return pr.UpdatedAt.After(*than.UpdatedAt)
	}
	return pr.Number > than.Number
}

// readAt is when the pull requests e holds were read from GitHub, zero when
// they never were.
func (e pullsEntry) readAt() time.Time {
	if !e.listedAt.IsZero() || e.listErr.failed() {
		return e.listedAt
	}
	return e.at
}

// same reports whether two answers say the same thing, ignoring when they
// were read: an event is only worth sending when something moved.
func (e pullsEntry) same(o pullsEntry) bool {
	if e.listErr != o.listErr || e.infoErr != o.infoErr || e.restored != o.restored {
		return false
	}
	if e.canMerge != o.canMerge || e.canMergeKnown != o.canMergeKnown || !slices.Equal(e.mergeMethods, o.mergeMethods) {
		return false
	}
	if !slices.EqualFunc(e.prs, o.prs, samePullRequest) {
		return false
	}
	if len(e.lookups) != len(o.lookups) {
		return false
	}
	for tip, l := range e.lookups {
		other, ok := o.lookups[tip]
		if !ok || l.via != other.via || !slices.EqualFunc(l.prs, other.prs, samePullRequest) {
			return false
		}
	}
	return true
}

func samePullRequest(a, b api.PullRequest) bool {
	if !sameTime(a.UpdatedAt, b.UpdatedAt) || !slices.Equal(a.Labels, b.Labels) {
		return false
	}
	a.UpdatedAt, b.UpdatedAt = nil, nil
	a.Labels, b.Labels = nil, nil
	return reflect.DeepEqual(a, b) // what is left is plain values
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// projectPulls is what the cache holds for a project's repository right now,
// with a background refresh started behind it when that has gone stale. It
// never waits for GitHub: an empty cache answers empty, refreshing, and the
// event that follows fills it in.
//
// It returns the heads of the agents it was given, which is what its answer is
// matched against; they are only read when there is a repository to read.
func (s *Server) projectPulls(p state.Project, agents []state.Agent) (github.Repo, pullsEntry, []agentHead, bool, error) {
	return s.projectPullsFresh(p, agents, false)
}

// projectPullsFresh is projectPulls, re-reading GitHub behind its answer
// whatever the age of what it has when fresh is set.
func (s *Server) projectPullsFresh(p state.Project, agents []state.Agent, fresh bool) (github.Repo, pullsEntry, []agentHead, bool, error) {
	repo, entry, heads, refreshing, err := s.projectPullsShown(p, agents, fresh)
	return repo, entry.known(), heads, refreshing, err
}

// projectPullsShown is projectPullsFresh for showing them: until GitHub
// answers this daemon, it answers with what the last one read. Nothing may be
// decided from it (pullsEntry.old).
func (s *Server) projectPullsShown(p state.Project, agents []state.Agent, fresh bool) (github.Repo, pullsEntry, []agentHead, bool, error) {
	since := s.last.since()
	client, repo, err := s.forgeFor(p)
	if err != nil {
		return repo, pullsEntry{}, nil, false, err
	}
	heads := agentHeads(p.Root, agents)
	key := repo.String()
	s.pulls.readFor(key, p.Name)
	s.pulls.restore(p.Name, key, func() (pullsEntry, bool) { return s.keptPulls(p.Name, key) })
	if fresh {
		s.pulls.invalidate(key)
	}
	if gen, ok := s.pulls.claimSlowed(key, heads, slowdown(client)); ok {
		s.last.behind.Go(func() { s.refreshPulls(p.Name, client, repo, gen, heads, since) })
	}
	entry, refreshing := s.pulls.state(key)
	return repo, entry, heads, refreshing, nil
}

// refreshPulls re-reads a repository and stores what it finds, announcing it
// on the event stream when something moved, so the app doesn't have to wait
// for its next poll (D15).
func (s *Server) refreshPulls(project string, client forge.Forge, repo github.Repo, gen int, heads []agentHead, since int) {
	key := repo.String()
	before, _ := s.pulls.state(key)
	ctx, cancel := context.WithTimeout(github.InBackground(s.background(), "pulls"), pullsFetchTimeout)
	defer cancel()
	keep := s.keepPulls(key, since)
	entry, stored, changed := s.pulls.finish(key, gen, s.fetchPulls(ctx, client, repo, heads, before))
	if stored {
		keep(entry)
	}
	if !stored {
		// A merge overtook this read, so what it read was dropped. Nothing
		// else will read again until the app next polls, and it is showing
		// the pre-merge list, "reading GitHub", meanwhile: read again now.
		// With the account the project has now, which may be why.
		since = s.last.since()
		p, err := s.store.Project(ctx, project)
		if err == nil {
			var now github.Repo
			if client, now, err = s.forgeFor(p); err == nil && now != repo {
				err = github.ErrNoRepo
			}
		}
		if e, _ := s.pulls.state(key); err == nil && (e.stale || e.at.IsZero()) {
			if gen, ok := s.pulls.claim(key, heads); ok {
				s.refreshPulls(project, client, repo, gen, heads, since)
				return
			}
		}
		// Not read again: whoever was told "refreshing" still hears it ended.
		s.events.publish(api.EventPulls, api.PullsChange{Project: project, GitHub: key, Unchanged: true})
		return
	}
	if !changed {
		// Nothing moved, but the app is showing "refreshing" until it hears
		// so, and without this it heard at its next poll, a minute later:
		// the list looked stuck.
		s.events.publish(api.EventPulls, api.PullsChange{Project: project, GitHub: key, FetchedAt: entry.at, Unchanged: true})
		if before.old(entry.at) {
			// But the review ranked its checks as unknown until now (liveWork).
			for _, name := range s.pulls.projectsOf(key) {
				s.events.publish(api.EventReview, name)
			}
		}
		return
	}
	// Something moved — a pull request opened, pushed to, its checks — so
	// the watch looks now rather than when it next meant to.
	s.prWatch.poke(project)
	// Every project of the repository, as the app reads again only the ones named.
	for _, name := range s.pulls.projectsOf(key) {
		s.events.publish(api.EventPulls, api.PullsChange{Project: name, GitHub: key, FetchedAt: entry.at})
	}
}

// keptPull is what is kept on disk of a repository's pull requests: a
// pullsEntry's answer, by nobody's account.
type keptPull struct {
	PRs           []api.PullRequest
	CanMerge      bool
	CanMergeKnown bool
	MergeMethods  []string
	Lookups       map[string]keptLookup
}

type keptLookup struct {
	PRs []api.PullRequest
	Via string
	At  time.Time
}

// keptPulls is what was last read of a project's repository, from disk.
func (s *Server) keptPulls(project, key string) (pullsEntry, bool) {
	var k keptPull
	at, ok := s.last.load(s.background(), state.LastReadKey{Kind: lastPulls.name, Owner: state.LastReadProject(project), Key: key}, &k)
	if !ok {
		return pullsEntry{}, false
	}
	e := pullsEntry{prs: k.PRs, canMerge: k.CanMerge, canMergeKnown: k.CanMergeKnown, mergeMethods: k.MergeMethods, listedAt: at, lookups: map[string]lookedUp{}}
	for tip, l := range k.Lookups {
		e.lookups[tip] = lookedUp{prs: l.PRs, via: l.Via, at: l.At}
	}
	return e, true
}

// keepPulls is asked before a repository is read, and what it returns keeps
// the answer on disk for each project of the repository, or drops everything
// kept of theirs when the account can't see it any more. since is
// lastReads.since from before that account was looked up.
func (s *Server) keepPulls(key string, since int) func(pullsEntry) {
	projects := s.pulls.projectsOf(key)
	tokens := make([]*lastEntry, len(projects))
	for i, p := range projects {
		tokens[i] = s.last.token(lastPulls, state.LastReadProject(p), key, since)
	}
	return func(e pullsEntry) {
		if e.listErr.revoked() {
			for _, p := range projects {
				s.last.forget(state.LastReadProject(p))
			}
			return
		}
		if e.listErr.failed() {
			return
		}
		k := keptPull{PRs: e.prs, CanMerge: e.canMerge, CanMergeKnown: e.canMergeKnown, MergeMethods: e.mergeMethods, Lookups: map[string]keptLookup{}}
		for tip, l := range e.lookups {
			if !l.failed {
				k.Lookups[tip] = keptLookup{PRs: l.prs, Via: l.via, At: l.at}
			}
		}
		for i, p := range projects {
			s.last.put(lastPulls, state.LastReadProject(p), key, tokens[i], k, e.at)
		}
	}
}

// pullsMoved says a project's pull requests have probably moved on GitHub —
// an agent finished, and has often just pushed or opened one — so what the
// cache holds is re-read on the next request, and the app, told, makes it.
func (s *Server) pullsMoved(project string) {
	for _, key := range s.pulls.reposOf(project) {
		s.pulls.invalidate(key)
		s.events.publish(api.EventPulls, api.PullsChange{Project: project, GitHub: key})
	}
}

// background is the context a refresh runs under: the daemon's own, not the
// request's, which ends the moment the request is answered.
func (s *Server) background() context.Context {
	if s.runCtx != nil {
		return s.runCtx
	}
	return context.Background()
}

// fetchPulls reads a repository's pull requests and merge permissions fresh,
// plus the agents the list page has no pull request for.
func (s *Server) fetchPulls(ctx context.Context, client forge.Forge, repo github.Repo, heads []agentHead, before pullsEntry) pullsEntry {
	// The list and the repository's settings are two independent calls, so
	// they go out together rather than one after the other.
	var prs []github.PullRequest
	var info github.RepoInfo
	var listErr, infoErr error
	var g errgroup.Group
	g.Go(func() error {
		prs, listErr = client.PullRequests(ctx, repo)
		return nil
	})
	g.Go(func() error {
		info, infoErr = client.Info(ctx, repo)
		return nil
	})
	_ = g.Wait()

	var entry pullsEntry
	if listErr != nil {
		entry.listErr = newPullsErr(listErr)
	} else {
		entry.prs = toAPIPullRequests(prs)
	}
	if infoErr != nil {
		entry.infoErr = newPullsErr(infoErr)
		if entry.listErr.failed() {
			entry.canMerge, entry.canMergeKnown, entry.mergeMethods = before.canMerge, before.canMergeKnown, before.mergeMethods
		}
	} else {
		entry.canMerge, entry.canMergeKnown = info.CanPush, info.CanPushKnown
		entry.mergeMethods = mergeMethodsOf(info)
	}

	if entry.listErr.failed() {
		// Don't ask GitHub agent by agent when it just refused the list. What
		// it said last is still served, as a stale answer is: an empty list
		// would have every agent whose pull request was merged look like one
		// that never opened any, back on Ready to review until GitHub answers.
		// The app shows it with when it was read. Not when the account may no
		// longer see them: those go, and the agents' are then unknown.
		if entry.listErr.revoked() {
			entry.revoked = before.revoked || !before.readAt().IsZero()
			return entry
		}
		entry.prs, entry.lookups = before.prs, before.lookups
		entry.listedAt, entry.restored, entry.revoked = before.readAt(), before.restored, before.revoked
		return entry
	}
	// Lookups an earlier daemon made are asked again: they were for showing.
	entry.lookups = s.lookupPulls(ctx, client, repo, heads, entry, before.known().lookups)
	return entry
}

// lookupPulls looks up the agents the list page has no pull request for. The
// list is the most recently updated pull requests, so an agent missing from it
// either has none or has one nobody has touched in a while — either way the
// answer keeps until the agent commits again, and one opened later arrives in
// the list itself.
//
// What it isn't asked about is kept, for up to pullsLookupKeep: a refresh is
// made for some of a project's agents (the cleanup pass reads only the
// running ones, a group only its members), and forgetting the others' answers
// would forget the pull requests, merged long ago, that only a lookup knows,
// bringing every stopped agent behind one back to Ready to review. A lookup
// that fails keeps the answer it had, and is asked again on the next refresh.
func (s *Server) lookupPulls(ctx context.Context, client forge.Forge, repo github.Repo, heads []agentHead, entry pullsEntry, before map[string]lookedUp) map[string]lookedUp {
	now := s.pulls.now()
	out := map[string]lookedUp{}
	for tip, l := range before {
		if now.Sub(l.at) < pullsLookupKeep {
			out[tip] = l
		}
	}
	var ask []agentHead
	for _, h := range heads {
		if h.tip == "" || entry.listed(h) != nil {
			continue
		}
		if l, ok := before[h.tip]; ok && !l.failed && now.Sub(l.at) < s.pulls.branchTTL {
			out[h.tip] = l
			continue
		}
		ask = append(ask, h)
	}
	if len(ask) == 0 {
		return out
	}
	var mu sync.Mutex
	var g errgroup.Group
	g.SetLimit(pullsBranchLookups)
	for _, h := range ask {
		g.Go(func() error {
			l := lookUp(ctx, client, repo, h)
			if had, ok := before[h.tip]; ok && l.failed {
				l = had
				l.failed = true
			}
			l.at = now
			mu.Lock()
			defer mu.Unlock()
			out[h.tip] = l
			return nil
		})
	}
	_ = g.Wait()
	return out
}

// lookUp asks GitHub which pull requests carry the agent's newest commits,
// newest first, and stops at the first commit GitHub has one for: the agent
// may have committed again since its work was pushed, and GitHub knows
// nothing of those.
func lookUp(ctx context.Context, client forge.Forge, repo github.Repo, h agentHead) lookedUp {
	commits := h.own[:min(len(h.own), pullsLookupCommits)]
	if len(commits) == 0 {
		commits = []string{h.tip}
	}
	for _, commit := range commits {
		found, err := client.PullRequestsWithCommit(ctx, repo, commit)
		if err != nil {
			return lookedUp{failed: true}
		}
		l := lookedUp{prs: toAPIPullRequests(found), via: commit}
		if slices.ContainsFunc(l.prs, h.claims) {
			return l
		}
	}
	return lookedUp{}
}

// agentsOf reads the heads of a project's worker agents.
func (s *Server) agentsOf(ctx context.Context, p state.Project) []agentHead {
	agents, err := s.store.Agents(ctx, p.Name)
	if err != nil {
		return nil
	}
	return agentHeads(p.Root, agents)
}

// projectPullRequests lists a project repository's pull requests: every one
// GitHub has, not only the ones with an agent behind them. The ones that do
// are marked with that agent's name, so the tab can jump there — that link is
// the one thing AgentBox uniquely knows. It always says which account it read
// them with, and why it couldn't when it couldn't; a project without a GitHub
// remote has none to read, which is no failure at all, though it still says
// which kind of "no remote" it was.
//
// It answers from the cache and never waits for GitHub: what it sends says
// when it was read and whether a refresh is running behind it.
func (s *Server) projectPullRequests(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	project := r.PathValue("project")
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return err
	}
	account, login := s.githubAccountFor(p)
	out := api.ProjectPullRequests{Project: project, GitHubAccount: account, GitHubLogin: login, PullRequests: []api.PullRequest{}}

	agents, _ := s.store.Agents(ctx, project)
	// ?refresh=1 is the tab's refresh button: re-read GitHub now, not when
	// the cache's answer is old enough.
	repo, entry, heads, refreshing, err := s.projectPullsShown(p, agents, r.URL.Query().Get("refresh") == "1")
	if err != nil {
		out.GitHubError = s.githubErrorFor(p, repo, err)
		out.NoOrigin, out.NonGitHubRemote = remoteProblemOf(err)
		return writeJSON(w, http.StatusOK, out)
	}
	out.GitHub = repo.String()
	out.Refreshing = refreshing
	if at := entry.readAt(); !at.IsZero() {
		out.FetchedAt, out.Stale = &at, entry.old(s.pulls.now())
	}
	// entry.prs is shared with the cache, and with whoever else is reading it,
	// so the agent link goes on a copy rather than mutating it. make+copy,
	// rather than append to a nil slice, keeps an empty result an empty JSON
	// array rather than null.
	if entry.prs != nil {
		out.PullRequests = make([]api.PullRequest, len(entry.prs))
		copy(out.PullRequests, entry.prs)
	}
	out.CanMerge, out.CanMergeKnown, out.MergeMethods = entry.canMerge, entry.canMergeKnown, entry.mergeMethods
	if out.GitHubError = s.githubErrorFrom(p, repo, entry.listErr); out.GitHubError == nil {
		out.GitHubError = s.githubErrorFrom(p, repo, entry.infoErr)
	}
	// Every pull request carrying an agent's commits links to it; one the list
	// only ties to an agent through a lookup — its head has moved past the
	// agent's commits, say, with a fix pushed from somewhere else — does too.
	byNumber := map[int]string{}
	for agent, pr := range entry.byAgent(heads) {
		byNumber[pr.Number] = agent
	}
	// Each one waiting to be merged when green says so, as the review's
	// items do (markItem).
	marks := s.mergeMarks(ctx, project)
	if client, _, err := s.forgeFor(p); err == nil {
		forks := make([]*api.PullRequest, len(out.PullRequests))
		for i := range out.PullRequests {
			forks[i] = &out.PullRequests[i]
		}
		s.markForks(ctx, p, client.Kind(), forks...)
	}
	for i := range out.PullRequests {
		pr := &out.PullRequests[i]
		s.prWatch.overlay(project, pr)
		pr.Agent = byNumber[pr.Number]
		if m, ok := marks[pr.Number]; ok {
			pr.MergeWhenGreen = mergeWhenGreenToAPI(m)
		}
		for _, h := range heads {
			if h.claims(*pr) {
				pr.Agent = h.agent
				break
			}
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

func mergeMethodsOf(info github.RepoInfo) []string {
	var methods []string
	if info.AllowMergeCommit {
		methods = append(methods, string(github.MergeCommit))
	}
	if info.AllowSquashMerge {
		methods = append(methods, string(github.MergeSquash))
	}
	if info.AllowRebaseMerge {
		methods = append(methods, string(github.MergeRebase))
	}
	return methods
}

func toAPIPullRequests(prs []github.PullRequest) []api.PullRequest {
	out := make([]api.PullRequest, len(prs))
	for i, pr := range prs {
		out[i] = api.PullRequest{
			Number: pr.Number, Title: pr.Title, State: pr.State, Checks: pr.Checks, URL: pr.URL,
			Draft: pr.Draft, Additions: pr.Additions, Deletions: pr.Deletions, Comments: pr.Comments,
			UpdatedAt: pr.UpdatedAt, BaseBranch: pr.BaseBranch, HeadBranch: pr.HeadBranch, Fork: pr.Fork, From: pullFork(pr.Fork, pr.Head), HeadSHA: pr.HeadSHA,
			Author: pr.Author, AuthorAvatar: pr.AuthorAvatar, Labels: toAPILabels(pr.Labels),
		}
	}
	return out
}

// toAPILabels converts labels, keeping none as nil, so a pull request with no
// labels compares and encodes the same however it was read.
func toAPILabels(labels []github.Label) []api.Label {
	if len(labels) == 0 {
		return nil
	}
	out := make([]api.Label, len(labels))
	for i, l := range labels {
		out[i] = api.Label{Name: l.Name, Color: l.Color, Description: l.Description}
	}
	return out
}

// mergePullRequest merges one of a project repository's pull requests, only
// at the head the view showed when it says which (MergePullRequestRequest).
func (s *Server) mergePullRequest(w http.ResponseWriter, r *http.Request) error {
	ctx := github.WithCaller(r.Context(), "merge")
	project := r.PathValue("project")
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return err
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		return fmt.Errorf("invalid pull request number %q", r.PathValue("number"))
	}
	var req api.MergePullRequestRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	method := github.MergeMethod(req.Method)
	if method == "" {
		method = github.MergeCommit
	}
	if !method.Valid() {
		return fmt.Errorf("invalid merge method %q: use merge, squash or rebase", req.Method)
	}

	client, repo, err := s.forgeFor(p)
	if err != nil {
		return noGitHubToken(err)
	}
	out, err := s.mergePR(ctx, p, client, repo, number, method, req.HeadSHA)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// mergePR merges a pull request, for the app's Merge and for a merge when
// green (mergewhengreen.go) alike, at headSHA when it is given.
//
// It asks GitHub to merge straight away rather than re-reading the pull
// request first: that read, with its check runs, was two round trips (about
// 0.75s) before the merge even started, and GitHub refuses a draft, a closed
// or an already merged pull request itself, and with headSHA one that moved
// since the user looked. Only a refusal is read further (mergeRefusal), so
// it says what it always said. What the answer and afterMerge need of the
// pull request comes from the list cache, or a read after the answer.
func (s *Server) mergePR(ctx context.Context, p state.Project, client forge.Forge, repo github.Repo, number int, method github.MergeMethod, headSHA string) (api.PullRequest, error) {
	if err := client.Merge(ctx, repo, number, method, headSHA); err != nil {
		if why := mergeRefusal(ctx, client, repo, number, err); why != nil {
			return api.PullRequest{}, why
		}
		s.recordErr(errPRMergeFailed, "", err, repo.Owner, repo.Name)
		return api.PullRequest{}, err
	}
	// Without a row (rare: the view listed it), the answer has no title or
	// branches; the app fills them in from what it showed (usePullMerge).
	out := api.PullRequest{Number: number, HeadSHA: headSHA}
	entry, _ := s.pulls.state(repo.String())
	if listed := s.listedPull(repo, number); listed != nil {
		out = *listed
		if headSHA != "" {
			out.HeadSHA = headSHA
		}
	}
	out.State = "merged"
	s.pulls.merged(repo.String(), number)
	s.last.forgetKey(lastPull, pullFilesKey(repo, number))
	s.countFeature(api.FeaturePullMerge)
	// Merged by hand, it no longer waits to be merged when green.
	if err := s.store.ForgetMergeWhenGreen(ctx, p.Name, number); err != nil {
		s.logf("%s: forgetting #%d's merge when green: %v", p.Name, number, err)
	}
	// The merge is GitHub's and done: the user is told at once. What follows
	// — the event, and freeing the agent behind it, which reads git, stops
	// its chat and deletes its machine and worktree, seconds on a shared home
	// with a big node_modules — runs after the answer, under the daemon's
	// context rather than the request's, which ends with it.
	// freed is the goroutine's own copy: out is being returned meanwhile.
	freed := out
	s.mergeFrees.Go(func() {
		ctx := s.background()
		pr, ok := mergedPR(freed)
		if !ok || entry.old(s.pulls.now()) {
			// Not in the list cache (yet), or it was read a while ago and may
			// have been retargeted since: GitHub says where it was from.
			read, err := client.PullRequestByNumber(github.WithCaller(ctx, "merge"), repo, number)
			if err != nil {
				s.logf("%s: #%d merged; reading it to free its agent: %v", p.Name, number, err)
				return
			}
			pr = *read
			pr.State = "merged"
			if headSHA != "" {
				pr.HeadSHA = headSHA
			}
			freed = toAPIPullRequests([]github.PullRequest{pr})[0]
		}
		s.afterMerge(ctx, p, repo, pr, string(method), freed)
	})
	return out, nil
}

// mergedPR is what afterMerge needs of a merged pull request, from the list
// cache's row for it; false when that has no branch to say whose it was.
func mergedPR(out api.PullRequest) (github.PullRequest, bool) {
	if out.HeadBranch == "" {
		return github.PullRequest{}, false
	}
	return github.PullRequest{
		Number: out.Number, Title: out.Title, State: out.State, URL: out.URL, Draft: out.Draft,
		BaseBranch: out.BaseBranch, HeadBranch: out.HeadBranch, Fork: out.Fork, HeadSHA: out.HeadSHA,
	}, true
}

// mergeRefusal is why GitHub refused a merge in the words AgentBox has always
// used, when the pull request is a draft or no longer open: GitHub's own
// "Pull Request is not mergeable" says neither. It reads the pull request
// only for a refusal that could mean that (405, 409, 422), and answers nil
// for any other, whose own message says it best. The error still unwraps to
// GitHub's, which merge when green reads.
func mergeRefusal(ctx context.Context, client forge.Forge, repo github.Repo, number int, err error) error {
	var refused *github.StatusError
	if !errors.As(err, &refused) {
		return nil
	}
	switch refused.Code {
	case http.StatusMethodNotAllowed, http.StatusConflict, http.StatusUnprocessableEntity:
	default:
		return nil
	}
	pr, rerr := client.PullRequestByNumber(ctx, repo, number)
	switch {
	case rerr != nil:
		return nil
	case pr.State != "open":
		return &mergeRefused{fmt.Sprintf("pull request #%d is %s: nothing to merge", number, pr.State), err}
	case pr.Draft:
		return &mergeRefused{fmt.Sprintf("pull request #%d is a draft: mark it ready for review before merging", number), err}
	case refused.Code == http.StatusConflict:
		return &mergeRefused{fmt.Sprintf("pull request #%d has new commits since you looked: review them and merge again", number), err}
	}
	return nil
}

// mergeRefused is a refused merge said AgentBox's way, unwrapping to
// GitHub's answer.
type mergeRefused struct {
	msg string
	err error
}

func (e *mergeRefused) Error() string { return e.msg }
func (e *mergeRefused) Unwrap() error { return e.err }

// afterMerge records a merge made through the app and frees the agent whose
// pull request it was.
func (s *Server) afterMerge(ctx context.Context, p state.Project, repo github.Repo, pr github.PullRequest, method string, out api.PullRequest) {
	// What stood on it moves first: freeing the agent below may take its
	// branch, the one its children stand on, with it.
	if client, _, err := s.forgeFor(p); err == nil {
		s.restack(ctx, p, client, repo, stackBase{
			Number: pr.Number, URL: pr.URL, State: "merged", Head: pr.HeadBranch, HeadSHA: pr.HeadSHA, Base: pr.BaseBranch, Fork: pr.Fork,
		})
	}
	heads := s.agentsOf(ctx, p)
	by := agentOfPR(heads, pr.HeadBranch, pr.HeadSHA)
	s.captureEvent(ctx, p.Name, by, "pr_merged", map[string]any{
		"number": pr.Number, "url": pr.URL, "branch": pr.HeadBranch, "method": method,
	}, "")
	s.closeAnchoredSoon(p.Name)
	if by == "" {
		return
	}
	// The first pull request of an agent's to land is when the app offers
	// the "Built with AgentBox" footer, once.
	if err := s.store.OfferBuiltWithBadge(ctx); err != nil {
		s.logf("offering the Built with AgentBox badge: %v", err)
	}
	// Not while another of its pull requests is open, as far as the cache
	// knows: the watch frees it when that one ends.
	entry, _ := s.pulls.state(repo.String())
	if other := entry.byAgent(heads)[by]; other != nil && other.State == "open" && other.Number != pr.Number {
		s.logf("%s/%s: its pull request #%d was merged; kept, with #%d still open", p.Name, by, pr.Number, other.Number)
	} else if a, err := s.store.Agent(ctx, p.Name, by); err == nil {
		s.freeReviewed(ctx, a, fmt.Sprintf("its pull request #%d was merged", pr.Number), &out)
	}
}

// projectLabels lists the labels of a project's repository, read with the
// project's GitHub account, for the label picker. It reads GitHub every time:
// it is asked when the picker opens, and the app keeps the answer.
func (s *Server) projectLabels(w http.ResponseWriter, r *http.Request) error {
	ctx := github.WithCaller(r.Context(), "labels")
	p, err := s.store.Project(ctx, r.PathValue("project"))
	if err != nil {
		return err
	}
	client, repo, err := s.forgeFor(p)
	if err != nil {
		return noGitHubToken(err)
	}
	labels, err := client.Labels(ctx, repo)
	if err != nil {
		return err
	}
	out := api.ProjectLabels{Labels: []api.Label{}}
	if l := toAPILabels(labels); l != nil {
		out.Labels = l
	}
	return writeJSON(w, http.StatusOK, out)
}

// editPullRequestLabels puts labels on one of a project repository's pull
// requests and takes others off, with the project's GitHub account, and
// answers with the labels it has now. The labels are read fresh and written
// back whole, one edit per repository at a time, so a label someone else
// changed meanwhile isn't lost, and the cache is told at once, so the list
// shows the edit without a re-read of GitHub.
func (s *Server) editPullRequestLabels(w http.ResponseWriter, r *http.Request) error {
	ctx := github.WithCaller(r.Context(), "labels")
	project := r.PathValue("project")
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return err
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		return fmt.Errorf("invalid pull request number %q", r.PathValue("number"))
	}
	var req api.EditLabelsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	client, repo, err := s.forgeFor(p)
	if err != nil {
		return noGitHubToken(err)
	}
	key := repo.String()
	defer s.pulls.editing(key).Unlock()

	current, err := client.PullRequestLabels(ctx, repo, number)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(current)+len(req.Add))
	for _, l := range current {
		if !slices.Contains(req.Remove, l.Name) {
			names = append(names, l.Name)
		}
	}
	for _, name := range req.Add {
		if name != "" && !slices.Contains(names, name) && !slices.Contains(req.Remove, name) {
			names = append(names, name)
		}
	}
	labels, err := client.SetPullRequestLabels(ctx, repo, number, names)
	if reason := forges.Refused(err); reason != "" {
		// The labels were just read with this account, so it sees the
		// repository: GitHub is refusing the change itself.
		return fmt.Errorf("GitHub refused: %s", reason)
	}
	if err != nil {
		return err
	}
	out := toAPILabels(labels)
	s.pulls.labelled(key, number, out)
	s.last.forgetKey(lastPull, pullFilesKey(repo, number))
	s.events.publish(api.EventPulls, api.PullsChange{Project: project, GitHub: key})
	s.countFeature(api.FeaturePullLabels)
	if out == nil {
		out = []api.Label{}
	}
	return writeJSON(w, http.StatusOK, out)
}

// noGitHubToken turns githubFor's quiet "no token" into the sentence an
// action needs: reading can say nothing, doing something can't.
func noGitHubToken(err error) error {
	if errors.Is(err, errNoGitHubToken) {
		return errors.New("this project has no GitHub token: add one with agentbox auth github")
	}
	return err
}
