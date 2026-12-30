package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"

	"golang.org/x/sync/errgroup"
)

// "Ready to review" is the agents whose work is done and waiting for the user
// to look at it: each one that finished, and that the user hasn't marked
// reviewed or dismissed since. A verdict is kept against a fingerprint of the
// work (reviewMark), so an agent that changes again — finishes again, gets new
// commits, has its pull request's checks or conflict fixed — comes back.
//
// Whether an agent has finished at all is finishOf's to say, and only its:
// agent_finished is being reworked, and this list should follow it by
// changing that one function.

// finishOf is the finish "Ready to review" counts: a's newest finished
// event with work to review (reviewable), unless a turn ended differently since — it asked, failed, lost
// its chat or stalled — or a turn of its chat is running now, which means
// it's at work again.
func (s *Server) finishOf(ctx context.Context, a state.Agent) (api.AgentEvent, bool) {
	ev, _, ok := s.finishRead(ctx, a)
	return ev, ok
}

// finishFindings are the latest reviews of a finish, nil for none.
type finishFindings struct {
	review      *api.AgentReview
	adversarial *api.AdversarialReview
}

// finishRead is finishOf with what the finish's reviews found, which are
// among the events it reads.
func (s *Server) finishRead(ctx context.Context, a state.Agent) (api.AgentEvent, finishFindings, bool) {
	if a.IsLead() || s.chat.Busy(a) {
		return api.AgentEvent{}, finishFindings{}, false
	}
	rows, err := s.store.AgentEventsOf(ctx, a.Project, a.Name)
	if err != nil {
		return api.AgentEvent{}, finishFindings{}, false
	}
	// The reviews since the finish, newest first. One of an earlier finish,
	// still being written when the agent finished again, can be among them.
	var reviews []*api.AgentReview
	var adversarials []*api.AdversarialReview
	for _, row := range rows {
		var ev api.AgentEvent
		if json.Unmarshal(row.Data, &ev) != nil {
			continue
		}
		switch ev.Kind {
		case api.AgentReviewed:
			if ev.Review != nil {
				reviews = append(reviews, ev.Review)
			}
		case api.AgentAdversarialReviewed:
			if ev.Adversarial != nil {
				adversarials = append(adversarials, ev.Adversarial)
			}
		case api.AgentFinished:
			var found finishFindings
			if i := slices.IndexFunc(reviews, func(r *api.AgentReview) bool { return r.Finish == ev.ID }); i >= 0 {
				found.review = reviews[i]
			}
			if i := slices.IndexFunc(adversarials, func(r *api.AdversarialReview) bool { return r.Finish == ev.ID }); i >= 0 {
				found.adversarial = adversarials[i]
			}
			return ev, found, reviewable(ev)
		case api.AgentAsking, api.AgentFailed, api.AgentChatLost, api.AgentStalled, api.AgentLimited:
			return api.AgentEvent{}, finishFindings{}, false
		}
	}
	return api.AgentEvent{}, finishFindings{}, false
}

// reviewMark is what a verdict is recorded against, sent to the app as the
// item's Fingerprint and back with the verdict: the finish, where the
// agent's branch is, and its pull request as the cache has it.
type reviewMark struct {
	Finish   string `json:"f"`
	Tip      string `json:"t,omitempty"`
	PR       int    `json:"p,omitempty"`
	PRHead   string `json:"h,omitempty"`
	Failing  bool   `json:"x,omitempty"`
	Conflict bool   `json:"c,omitempty"`
}

func markOf(finish api.AgentEvent, tip string, pr *api.PullRequest) reviewMark {
	m := reviewMark{Finish: finish.ID, Tip: tip}
	if pr != nil {
		m.PR, m.PRHead, m.Failing, m.Conflict = pr.Number, pr.HeadSHA, pr.Checks == "failing", pr.Conflict
	}
	return m
}

func (m reviewMark) String() string {
	data, _ := json.Marshal(m)
	return string(data)
}

// movedTo reports whether the work changed between a verdict (then) and now,
// enough to be looked at again: a new finish, new commits, another pull
// request or new commits on it, or its failing checks or conflict fixed. A
// pull request that started failing isn't work to review. Nor is one the
// cache doesn't know yet, as after the daemon restarts: that's no news.
//
// No tip now, when there was one, is no news either: it is what a branch git
// couldn't read looks like (ENFILE once brought back every reviewed agent in
// eight projects at once), and a branch can't lose its commits by moving on.
func (then reviewMark) movedTo(now reviewMark) bool {
	if now.Finish != then.Finish || (now.Tip != then.Tip && now.Tip != "") {
		return true
	}
	if now.PR == 0 {
		return false
	}
	if now.PR != then.PR || now.PRHead != then.PRHead {
		return true
	}
	return (then.Failing && !now.Failing) || (then.Conflict && !now.Conflict)
}

// reviewItems is what of agents, all of project p, finished, each with its
// verdict when the user gave one and the work hasn't moved since: those are
// Reviewed, the rest ready to review. Pull requests come from the project's
// cache, as the fleet's do, so this never waits on GitHub.
//
// With listing, it is the review list, which leaves out an agent the cache
// can't yet say has no merged pull request (pullsEntry.answered): the cache
// was emptied, or never read for its commits. Offered meanwhile, an agent
// whose pull request was merged long ago, only a lookup knows that, came back
// as work to review across every project and vanished again once GitHub
// answered, by which time clicking it opened nothing. The read this starts
// announces itself (EventPulls), and the app reads the list again.
func (s *Server) reviewItems(ctx context.Context, p state.Project, agents []state.Agent, listing bool) []api.ReviewItem {
	var out []api.ReviewItem
	for _, e := range s.liveWork(ctx, p, agents, false, listing) {
		if e.item.Verdict == "" && e.ended {
			// Merged or closed is done with, whoever did it and whenever:
			// never work to review. The PR watch and the startup reconcile
			// free its machine (freeReviewed); one kept for work that is only
			// there stays in the sidebar, not here.
			continue
		}
		out = append(out, e.item)
	}
	return out
}

// liveEntry is one live agent's work, as the review lists and the Work page
// (work.go) read it: its review item, whether it has finished (the item has
// no finish or fingerprint until it has), and whether its pull request was
// merged or closed.
type liveEntry struct {
	agent    state.Agent
	item     api.ReviewItem
	finished bool
	ended    bool
}

// liveWork is the work of agents, all of project p: the finished ones only,
// or with unfinished every worker, at work or not. With listing, an agent
// whose pull request the cache can't yet answer for is unknown (see
// reviewItems).
func (s *Server) liveWork(ctx context.Context, p state.Project, agents []state.Agent, unfinished, listing bool) []liveEntry {
	var kept []state.Agent
	finishes := map[string]api.AgentEvent{}
	findings := map[string]finishFindings{}
	for _, a := range agents {
		if a.Status == state.AgentDestroying || a.IsLead() {
			continue // a past agent in a moment
		}
		ev, found, ok := s.finishRead(ctx, a)
		if ok {
			finishes[a.Name], findings[a.Name] = ev, found
		}
		if ok || unfinished {
			kept = append(kept, a)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	// An agent is unknown when what its item is made of can't be read now:
	// its branches (git failing), or, for the list, whether its work has a
	// pull request (#447). An unknown agent is shown as it was last read in
	// full, for the same finish, or not at all: a read error never adds an
	// item, nor brings one back that the user reviewed.
	_, entry, heads, _, err := s.projectPulls(p, kept)
	var prs map[string]*api.PullRequest
	unknown := map[string]bool{}
	switch {
	case err == nil:
		prs = entry.byAgent(heads)
		for _, h := range heads {
			if h.failed || (listing && !entry.answered(h)) {
				unknown[h.agent] = true
			}
		}
	case pullsAbsent(err):
		// No GitHub to ask: the branches alone.
		heads = agentHeads(p.Root, kept)
		unknown = unreadHeads(heads)
	default:
		for _, a := range kept {
			unknown[a.Name] = true
		}
	}
	// An agent with several branches has moved when any of them has: its
	// tips, first branch first, which for one branch is that branch's tip.
	tips := make(map[string]string, len(heads))
	for _, h := range heads {
		if tips[h.agent] != "" && h.tip != "" {
			tips[h.agent] += ","
		}
		tips[h.agent] += h.tip
	}
	// What each finished one has changed is measured now, not read from its
	// finish: a count taken then predates whatever it took in from main or
	// pushed since, and one an older daemon took was measured from a base far
	// behind main (gitrepo.DiffBase).
	var done, pooled []state.Agent
	for _, a := range kept {
		if _, ok := finishes[a.Name]; ok && onPool(a) {
			// Its worktree is in its pod: its branch here is what it pushed.
			pooled = append(pooled, a)
			continue
		}
		if _, ok := finishes[a.Name]; ok && a.Worktree != "" {
			if _, err := os.Stat(a.Worktree); err == nil {
				done = append(done, a)
			}
		}
	}
	// nil for one that couldn't be read: unknown, not none.
	changes := map[string]*api.AgentChanges{}
	measure := polledChanges
	if len(done) > 0 {
		// A finished agent is most often stopped: measured once, not on
		// every poll of the review list and the Work page.
		measure = s.polledChangesIn(ctx, p.Name)
	}
	for i, c := range agentChanges(done, prs, measure) {
		if changesKnown(done[i]) {
			changes[done[i].Name] = &c
		} else {
			changes[done[i].Name] = nil
		}
	}
	for i, c := range agentChanges(pooled, prs, func(a state.Agent, onto ...string) api.AgentChanges { return branchChanges(p.Root, a, onto...) }) {
		changes[pooled[i].Name] = &c
	}
	marks := s.mergeMarks(ctx, p.Name)
	// Each review's title and description, made once (reviewheadline.go).
	headlines, headlinesErr := s.store.ReviewHeadlines(ctx, p.Name)
	if headlinesErr != nil {
		s.logf("reading %s's review titles: %v", p.Name, headlinesErr)
	}
	out := make([]liveEntry, 0, len(kept))
	for _, a := range kept {
		ev, finished := finishes[a.Name]
		if c, ok := changes[a.Name]; ok {
			ev.Changes = c
		} else if ev.FlaggedUnread && ev.Changes != nil && ev.Changes.Files == 0 {
			// Not here to measure, and its finish couldn't read it either.
			ev.Changes = nil
		}
		e := liveEntry{agent: a, finished: finished}
		if finished && unknown[a.Name] {
			known, ok := s.knownReviewOf(a.Ref(), ev.ID)
			if !ok {
				if !unfinished {
					continue
				}
				// The Work page still lists it, as work whose finish isn't read.
				e.finished = false
				e.item = api.ReviewItem{Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title, Branch: a.Branch, BaseRef: a.BaseRef, AI: a.AI}
				out = append(out, e)
				continue
			}
			e.item, e.ended = known.item, known.ended
			e.item.BaseRef = a.BaseRef
		} else {
			pr := prs[a.Name]
			s.prWatch.overlay(p.Name, pr)
			e.ended = prEnded(pr, a)
			e.item = api.ReviewItem{Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title, Branch: branchOf(heads, a, pr), BaseRef: a.BaseRef, AI: a.AI, PR: pr}
			if !finished {
				// At work, fixing what its merge when green waits on, say.
				markItem(&e.item, marks)
				out = append(out, e)
				continue
			}
			mark := markOf(ev, tips[a.Name], pr)
			if pr == nil {
				e.item.PR = ev.PR
			}
			e.item.Summary, e.item.Changes, e.item.FinishedAt, e.item.Fingerprint = ev.Summary, ev.Changes, ev.At, mark.String()
			if !unknown[a.Name] {
				s.rememberReview(a.Ref(), ev.ID, e.item, e.ended)
			}
		}
		markItem(&e.item, marks)
		var proof *caseProof
		if e.finished {
			// Its case at a glance, for its latest finish (reviewcase.go).
			e.item.Case, proof = s.glanceOf(ctx, a, ev)
			// Back from a Send back with work the user hasn't opened yet.
			if round, _, ok := s.roundOf(ctx, a, ev.ID); ok && round.Seen != ev.ID {
				e.item.Updated = true
			}
		}
		r, ok, err := s.store.AgentReviewOf(ctx, a.Project, a.Name)
		if err != nil {
			continue // its verdict unread, it may well be one the user gave
		}
		if ok {
			var then, mark reviewMark
			if json.Unmarshal([]byte(r.Fingerprint), &then) == nil && json.Unmarshal([]byte(e.item.Fingerprint), &mark) == nil && !then.movedTo(mark) {
				at := r.At
				e.item.Verdict, e.item.ReviewedAt = r.Verdict, &at
				e.item.MachineKept = r.Verdict == api.ReviewReviewed && s.isMachineKept(a.Ref())
			}
		}
		if m := e.item.MergeWhenGreen; m != nil && m.Error == "" && e.item.Verdict == "" {
			// Resolved to merge when green, it is out of the review for good
			// while the mark is armed, however its work moves as the agent
			// fixes checks and conflicts: it comes back only if the mark is
			// given up or cancelled (mergewhengreen.go).
			at := m.At
			e.item.Verdict, e.item.ReviewedAt = api.ReviewReviewed, &at
		}
		if e.finished && e.item.Verdict == "" && !e.ended {
			// Checks GitHub hasn't confirmed for a while are unknown, not
			// what they were (pullsEntry.old).
			prRead := !unknown[a.Name] && (e.item.PR == nil || prs[a.Name] != nil && !entry.old(s.pulls.now()))
			e.item.Risk = riskHere(e.item, ev, findings[a.Name], proof, onPool(a), prRead, s.prWatch.isFlaky(p.Name, e.item.PR))
		}
		if h, ok := headlines[a.Name]; ok {
			e.item.Headline = headlineOf(h)
		} else if headlinesErr == nil && e.finished && e.item.Verdict == "" && !e.ended {
			// An open review from before headlines, or one whose making
			// failed: made now, and shown from the next read.
			s.backfillHeadline(a, e.item)
		}
		out = append(out, e)
	}
	return out
}

// knownReview is an agent's review item, before its verdict, as last read
// with everything it is made of readable: what the review list shows of it
// while some of that can't be read.
type knownReview struct {
	finish string // the finish it was read for; another finish is other work
	item   api.ReviewItem
	ended  bool // its pull request was merged or closed
}

func (s *Server) rememberReview(ref, finish string, item api.ReviewItem, ended bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reviewKnown == nil {
		s.reviewKnown = map[string]knownReview{}
	}
	s.reviewKnown[ref] = knownReview{finish: finish, item: item, ended: ended}
}

// knownReviewOf is what rememberReview last kept of ref, if it was for this
// finish.
func (s *Server) knownReviewOf(ref, finish string) (knownReview, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.reviewKnown[ref]
	return k, ok && k.finish == finish
}

// branchOf is the branch of a's that pr, its pull request, came from: a
// follow-up's own branch rather than the one a was made with.
func branchOf(heads []agentHead, a state.Agent, pr *api.PullRequest) string {
	if pr != nil {
		for _, h := range heads {
			if h.agent == a.Name && h.claims(*pr) {
				return h.branch
			}
		}
	}
	return a.Branch
}

// reviewedLimit is how many reviewed agents the unpaged Reviewed list keeps.
const reviewedLimit = 50

// reviewPageMax is the most items a page holds, whatever ?limit= asks.
const reviewPageMax = 200

// reviewKeyOf is what a review list sorts by when it is newest first: the
// finish of what's ready to review, the verdict of what's reviewed. What's
// ready to review is by risk unless the user chose newest (revieworder.go).
func reviewKeyOf(i api.ReviewItem) int64 {
	if i.Verdict != "" && i.ReviewedAt != nil {
		return i.ReviewedAt.UnixNano()
	}
	return i.FinishedAt.UnixNano()
}

// reviewList is the answer to both review routes: what's ready to review, by
// risk or newest finish first (reviewOrder), or with ?reviewed=1 what the user
// already reviewed or dismissed, the latest verdict first. With ?limit= it is
// a page of that (ReviewPage), after ?cursor=; without, every item as a plain
// list, the reviewed ones capped at reviewedLimit.
func (s *Server) reviewList(w http.ResponseWriter, r *http.Request, items []api.ReviewItem) error {
	q := r.URL.Query()
	reviewed := q.Get("reviewed") != ""
	limit := 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return errors.New("limit must be a positive number")
		}
		limit = min(n, reviewPageMax)
	}
	out := []api.ReviewItem{}
	for _, i := range items {
		if (i.Verdict != "") == reviewed {
			out = append(out, i)
		}
	}
	order := ""
	if !reviewed {
		kept, err := s.reviewOrder(r.Context(), r)
		if err != nil {
			return err
		}
		order = orderOfCursor(q.Get("cursor"), kept)
	}
	if order == api.ReviewByRisk {
		total := len(out)
		page, next, err := pageByRisk(out, func(i api.ReviewItem) api.ReviewItem { return i }, q.Get("cursor"), limit)
		switch {
		case err != nil:
			return err
		case limit == 0:
			return writeJSON(w, http.StatusOK, page)
		}
		return writeJSON(w, http.StatusOK, api.ReviewPage{Items: page, Next: next, Total: total, Order: order})
	}
	// The ref breaks a tie, so a cursor always names one place in the list.
	slices.SortStableFunc(out, func(a, b api.ReviewItem) int {
		return cmp.Or(cmp.Compare(reviewKeyOf(b), reviewKeyOf(a)), cmp.Compare(a.Ref, b.Ref))
	})
	if limit == 0 {
		if reviewed && len(out) > reviewedLimit {
			out = out[:reviewedLimit]
		}
		return writeJSON(w, http.StatusOK, out)
	}
	page := api.ReviewPage{Total: len(out), Order: order}
	if cursor := q.Get("cursor"); cursor != "" {
		at, ref, ok := strings.Cut(cursor, ":")
		key, err := strconv.ParseInt(at, 10, 64)
		if !ok || err != nil {
			return fmt.Errorf("cursor %q isn't one this list gave", cursor)
		}
		// Whatever left the list since (reviewed, merged) doesn't move the
		// place: it is the first item sorting after the cursor.
		out = slices.DeleteFunc(out, func(i api.ReviewItem) bool {
			return cmp.Or(cmp.Compare(reviewKeyOf(i), key), cmp.Compare(ref, i.Ref)) >= 0
		})
	}
	if len(out) > limit {
		last := out[limit-1]
		page.Next = fmt.Sprintf("%d:%s", reviewKeyOf(last), last.Ref)
		out = out[:limit]
	}
	page.Items = out
	return writeJSON(w, http.StatusOK, page)
}

// projectReview is GET /v1/projects/{project}/review: the project's agents
// ready to review or reviewed (reviewList).
func (s *Server) projectReview(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, err := s.store.Project(ctx, r.PathValue("project"))
	if err != nil {
		return err
	}
	items, err := s.projectReviewItems(ctx, p)
	if err != nil {
		return err
	}
	// And the other Connect computers' agents in it (connectview.go).
	items = append(items, s.mountedReview(ctx, p.Name)...)
	return s.reviewList(w, r, items)
}

// projectsConcurrency bounds how many projects are read at once.
const projectsConcurrency = 8

// allReview is GET /v1/review: every project's agents ready to review
// or reviewed (reviewList).
func (s *Server) allReview(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	projects, err := s.store.Projects(ctx)
	if err != nil {
		return err
	}
	// Each project's git reads are independent: run them side by side, and
	// join them in project order so the list doesn't depend on who finished
	// first.
	per := make([][]api.ReviewItem, len(projects))
	errs := make([]error, len(projects))
	var g errgroup.Group
	g.SetLimit(projectsConcurrency)
	for i, p := range projects {
		g.Go(func() error {
			per[i], errs[i] = s.projectReviewItems(ctx, p)
			return nil
		})
	}
	_ = g.Wait()
	var items []api.ReviewItem
	for i := range projects {
		if errs[i] != nil {
			return errs[i]
		}
		items = append(items, per[i]...)
		items = append(items, s.mountedReview(ctx, projects[i].Name)...)
	}
	return s.reviewList(w, r, items)
}

// projectReviewItems is every agent of p that finished, ready to review or
// reviewed. The app asks for both, for the project and for each agent on
// screen, all at once when something moves: they share one read.
func (s *Server) projectReviewItems(ctx context.Context, p state.Project) ([]api.ReviewItem, error) {
	items, err := s.reviewReads.do(ctx, p.Name, func(ctx context.Context) ([]api.ReviewItem, error) {
		return s.readProjectReviewItems(ctx, p)
	})
	return slices.Clone(items), err
}

func (s *Server) readProjectReviewItems(ctx context.Context, p state.Project) ([]api.ReviewItem, error) {
	if s.prReconciling(p.Name) {
		// Not before GitHub was asked what was merged while the daemon was
		// down (prreconcile.go): the list would offer every one of those.
		return nil, nil
	}
	agents, err := s.store.Agents(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	return s.reviewItems(ctx, p, agents, true), nil
}

// reviewAgent is POST /v1/agents/{project}/{agent}/review: the user reviewed
// or dismissed an agent's work, the work they saw by its fingerprint, so a
// change that landed while they looked still brings it back. With none, it
// is the work as it is now.
func (s *Server) reviewAgent(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := s.agentFromPath(r)
	if errors.Is(err, state.ErrNotFound) {
		return s.reviewPastAgent(w, r)
	}
	if err != nil {
		return err
	}
	var req api.ReviewRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Verdict != api.ReviewReviewed && req.Verdict != api.ReviewDismissed {
		return fmt.Errorf("verdict must be %q or %q", api.ReviewReviewed, api.ReviewDismissed)
	}
	fingerprint := req.Fingerprint
	if fingerprint == "" {
		p, err := s.store.Project(ctx, a.Project)
		if err != nil {
			return err
		}
		items := s.reviewItems(ctx, p, []state.Agent{a}, false)
		if len(items) == 0 {
			return fmt.Errorf("%s hasn't finished", a.Ref())
		}
		fingerprint = items[0].Fingerprint
	} else if json.Unmarshal([]byte(fingerprint), &reviewMark{}) != nil {
		return fmt.Errorf("fingerprint %q isn't one this list gave", fingerprint)
	}
	// Reviewed and retire: work only its machine holds is said first, and
	// nothing is recorded until the user, told, asks again with Force.
	retire := req.Retire && req.Verdict == api.ReviewReviewed
	var pr *api.PullRequest
	unsafe := ""
	if retire {
		pr = s.prFor(ctx, a)
		unsafe = s.unsafeToFree(ctx, a, pr)
		if unsafe != "" && !req.Force {
			return writeJSON(w, http.StatusOK, api.ReviewResult{Unsafe: unsafe})
		}
	}
	if err := s.store.SetAgentReview(ctx, state.AgentReview{
		Project: a.Project, Agent: a.Name, Verdict: req.Verdict, Fingerprint: fingerprint, At: time.Now(),
	}); err != nil {
		return err
	}
	s.events.publish(api.EventReview, a.Project)
	// A verdict can free a place in the queue (an agent at work again that
	// is retired now); the queue looks either way.
	s.kickQueue()
	if req.Verdict != api.ReviewReviewed {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if !retire {
		s.freeReviewed(ctx, a, "marked reviewed", nil)
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if unsafe == "" {
		// Nothing would be lost: freed as Mark reviewed frees it.
		s.freeReviewed(ctx, a, "marked reviewed and retired", pr)
		_, err := s.store.Agent(ctx, a.Project, a.Name)
		return writeJSON(w, http.StatusOK, api.ReviewResult{Retired: errors.Is(err, state.ErrNotFound)})
	}
	retired, err := s.stopReviewed(ctx, a, unsafe)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.ReviewResult{Retired: retired})
}

// stopReviewed retires a, reviewed, whose work is only on its machine
// (unsafe says what), after the user was told: as retire with stop, its
// worktree and branch kept, so nothing is lost. A machine that isn't running
// has nothing to stop; an agent still in a turn is left to finish it.
func (s *Server) stopReviewed(ctx context.Context, a state.Agent, unsafe string) (bool, error) {
	if a.IsLead() || s.chatBusy(a.Ref()) {
		return false, nil
	}
	m := s.manager(s.cfg.Log)
	statuses, err := m.List(ctx, a.Project)
	if err != nil {
		return false, err
	}
	for _, st := range statuses {
		if st.Name != a.Name {
			continue
		}
		if st.Unreachable {
			return false, nil // it may be running, and can't be stopped now
		}
		if st.State != "running" {
			return true, nil
		}
		if err := s.retireOne(ctx, m, st.Agent, api.RetireStop); err != nil {
			return false, err
		}
		s.logf("%s: marked reviewed and retired over %s; machine stopped, worktree and branch kept", a.Ref(), unsafe)
		s.countFeature(api.FeatureAgentRetire)
		s.recordAgentFinished(ctx, st.Agent, "retired")
		s.refreshAgentsBehind()
		return true, nil
	}
	return false, nil
}

// reviewPastAgent is reviewAgent for an agent that is no longer live: merging
// its pull request from the review freed its machine (freeReviewed), so it is
// a past agent by the time the app saves the verdict. The verdict is kept
// against the fingerprint the user saw; with none there is nothing to compare
// and the work is already done with, so it succeeds without writing.
func (s *Server) reviewPastAgent(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	project, name := r.PathValue("project"), r.PathValue("agent")
	if _, err := s.store.ArchivedAgentByName(ctx, project, name); err != nil {
		return err
	}
	var req api.ReviewRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Verdict != api.ReviewReviewed && req.Verdict != api.ReviewDismissed {
		return fmt.Errorf("verdict must be %q or %q", api.ReviewReviewed, api.ReviewDismissed)
	}
	if req.Fingerprint != "" {
		if json.Unmarshal([]byte(req.Fingerprint), &reviewMark{}) != nil {
			return fmt.Errorf("fingerprint %q isn't one this list gave", req.Fingerprint)
		}
		if err := s.store.SetAgentReview(ctx, state.AgentReview{
			Project: project, Agent: name, Verdict: req.Verdict, Fingerprint: req.Fingerprint, At: time.Now(),
		}); err != nil {
			return err
		}
		s.events.publish(api.EventReview, project)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// requestChanges is POST /v1/agents/{project}/{agent}/request-changes: the
// user looked at an agent's work and wants something changed. The text goes
// to the agent the way the lead's tell_agent sends it (tellAgent, which
// wakes a stopped machine), and is recorded as the verdict "changes" on the
// work they saw: the agent leaves Ready to review while it works, the app
// shows what was asked (Agent.ChangesRequested), and its next finish is new
// work, back on the list.
func (s *Server) requestChanges(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.RequestChangesRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	text := strings.TrimSpace(req.Text)
	notes, err := s.draftNotes(ctx, a, req.Notes)
	if err != nil {
		return err
	}
	if text == "" && len(notes) == 0 {
		return errors.New("say what to change")
	}
	fingerprint := req.Fingerprint
	if fingerprint == "" {
		p, err := s.store.Project(ctx, a.Project)
		if err != nil {
			return err
		}
		if items := s.reviewItems(ctx, p, []state.Agent{a}, false); len(items) > 0 {
			fingerprint = items[0].Fingerprint
		}
	} else if json.Unmarshal([]byte(fingerprint), &reviewMark{}) != nil {
		return fmt.Errorf("fingerprint %q isn't one this list gave", fingerprint)
	}
	media := map[string]state.Media{}
	if slices.ContainsFunc(notes, func(n state.ReviewNote) bool { return n.Target == api.ReviewTargetMedia }) {
		items, err := s.store.Media(ctx, a.Project, a.Name)
		if err != nil {
			return err
		}
		for _, it := range items {
			media[it.ID] = it
		}
	}
	// Made before anything is recorded: the slowest part, a recording's
	// frame taken with ffmpeg.
	pictures, images := s.notePictures(ctx, a, notes, media)
	s.setFreeWhenIdle(a.Ref(), false) // it has work to do again
	// Recorded first, so the agent is never back in Ready to review on the
	// work the user just turned down while the message is on its way.
	now, asked := time.Now(), notesSummary(text, notes, media)
	if err := s.store.SetAgentReview(ctx, state.AgentReview{
		Project: a.Project, Agent: a.Name, Verdict: api.ReviewChanges, Fingerprint: fingerprint, Note: asked, At: now,
	}); err != nil {
		return err
	}
	// Before the agent hears of it, and starts deleting what it will record
	// again: round two compares with what the user saw (reviewround.go).
	if err := s.keepRound(ctx, a, fingerprint, asked, notes, now); err != nil {
		s.logf("%s: keeping its review round: %v", a.Ref(), err)
	}
	t, err := s.tellAgent(ctx, a, changesMessage(text, notes, media, pictures), images...)
	s.events.publish(api.EventReview, a.Project)
	if err != nil {
		return err
	}
	// Sent once the agent has them: on failure they stay drafts, to send again.
	if err := s.markNotesSent(ctx, a, notes); err != nil {
		return err
	}
	s.refreshAgentsBehind()
	return writeJSON(w, http.StatusAccepted, api.TellResult{ChatItem: t.item, Woke: t.woke})
}

// declineAgent is POST /v1/agents/{project}/{agent}/decline: the user refuses
// the agent's work from the review, and it all goes. Its open pull request is
// closed on GitHub, the review is recorded as declined (on the work they saw)
// and the agent is destroyed with its worktree and its branch, whatever they
// hold. Its media stays, as in any destroy. With no open pull request the
// first step is skipped and the rest still happens.
//
// The pull request is closed first: when GitHub refuses (no token, no write
// access) nothing else has changed and the user can try again. Destroying
// is the one step that can't be undone, so it comes last.
func (s *Server) declineAgent(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.DeclineRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	p, err := s.store.Project(ctx, a.Project)
	if err != nil {
		return err
	}
	fingerprint := req.Fingerprint
	if fingerprint == "" {
		if items := s.reviewItems(ctx, p, []state.Agent{a}, false); len(items) > 0 {
			fingerprint = items[0].Fingerprint
		}
	} else if json.Unmarshal([]byte(fingerprint), &reviewMark{}) != nil {
		return fmt.Errorf("fingerprint %q isn't one this list gave", fingerprint)
	}
	var closed *api.PullRequest
	if pr := s.prFor(ctx, a); pr != nil && pr.State == "open" {
		client, repo, err := s.forgeFor(p)
		if err != nil {
			return noGitHubToken(err)
		}
		if err := closePullRequest(ctx, client, repo, pr.Number); err != nil {
			return fmt.Errorf("closing pull request #%d: %w", pr.Number, err)
		}
		pr.State = "closed"
		closed = pr
		s.pulls.invalidate(repo.String())
	}
	s.setFreeWhenIdle(a.Ref(), false)
	if err := s.store.SetAgentReview(ctx, state.AgentReview{
		Project: a.Project, Agent: a.Name, Verdict: api.ReviewDeclined, Fingerprint: fingerprint, At: time.Now(),
	}); err != nil {
		return err
	}
	s.captureEvent(ctx, a.Project, a.Name, "review_declined", map[string]any{"pr_closed": closed != nil}, "")
	s.events.publish(api.EventReview, a.Project)
	opts := agent.DestroyOptions{Force: true, DeleteBranch: true}
	if closed != nil {
		opts.PR = archivedPR(closed)
	}
	if err := s.destroyAgentNow(ctx, s.manager(s.cfg.Log), a, opts); err != nil {
		return fmt.Errorf("declined, but deleting %s failed: %w", a.Ref(), err)
	}
	s.recordAgentFinished(ctx, a, "declined")
	s.refreshAgents(ctx)
	return writeJSON(w, http.StatusOK, api.DeclineResult{PR: closed})
}

// changesMessage is what an agent is told when the user asks for changes
// from the review: what they wrote, then their notes on the diff, on its
// media (with the pictures attached, pictures says which) and on the claims
// of its case.
func changesMessage(text string, notes []state.ReviewNote, media map[string]state.Media, pictures map[int64]notePicture) string {
	var parts []string
	if text != "" {
		parts = append(parts, text)
	}
	var onDiff, onMedia, onClaims []state.ReviewNote
	for _, n := range notes {
		switch n.Target {
		case api.ReviewTargetMedia:
			onMedia = append(onMedia, n)
		case api.ReviewTargetClaim:
			onClaims = append(onClaims, n)
		default:
			onDiff = append(onDiff, n)
		}
	}
	if len(onDiff) > 0 {
		parts = append(parts, "Notes on lines of your diff:\n\n"+notesText(onDiff))
	}
	if len(onMedia) > 0 {
		parts = append(parts, "Notes on your media (each picture is the spot the note is on, outlined in red):\n\n"+mediaNotesText(onMedia, media, pictures))
	}
	if len(onClaims) > 0 {
		parts = append(parts, "Notes on your claims:\n\n"+claimNotesText(onClaims))
	}
	answer := ""
	if len(notes) > 0 {
		answer = "Answer each note with what you did about it (agentbox review answer <note> \"<what you did>\"), before you finish: the user reads the answers beside their notes. "
	}
	return "The user reviewed your work and asks for changes:\n\n" + strings.Join(parts, "\n\n") +
		"\n\nMake them on the same branch, update the pull request, and finish as before. " + answer +
		"Delete media the changes outdate (agentbox media rm <id>) and record it again under the same names. " +
		"Before you finish, say what you changed for this request in the review's title and description: " +
		`agentbox review headline --title "<short phrase>" --description "<one sentence of what you changed since the request>"; the review shows it in place of the old one.`
}

// changesRequested is what the user asked a working agent to change from the
// review, while its chat is still on it: once the turn ends the agent is
// done, asking or stopped, and the request is behind it.
func (s *Server) changesRequested(ctx context.Context, project, name, chatState string) string {
	switch chatState {
	case "running", "starting", "waiting":
	default:
		return ""
	}
	r, ok, err := s.store.AgentReviewOf(ctx, project, name)
	if err != nil || !ok || r.Verdict != api.ReviewChanges {
		return ""
	}
	return r.Note
}
