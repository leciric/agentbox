package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// Whether an agent's work goes into "Ready to review" was decided at its
// turn's end only: a finish with nothing to show stayed out for good, even
// when the agent pushed and opened a pull request afterwards — in a turn that
// ended waiting on its CI, say, which is no finish — or met the goal the
// chat set it. Seen with a pool agent whose commits, never pushed, read as
// "changed nothing", then pushed and opened its pull request later.
//
// So two things here. A pool agent's finish counts what it hasn't pushed,
// from its runner (finishChanges), and says so rather than "changed
// nothing". And a finish can be recorded after its turn ended (lateFinish):
// when the PR watch finds an open pull request of an agent whose last finish
// had nothing to review, or an agent's goal is met while it waits on
// background work. That finish goes the way of any (recordFinish): a review
// item of its own, its headline, the chat's notice and the review of the
// work.

// poolWIPTimeout bounds asking a pool agent's runner to push its work in
// progress and fetching it: a finish isn't held up long by a hub that
// doesn't answer.
const poolWIPTimeout = time.Minute

// finishChanges is what a finish counts as a's changes: changesNow, and for a
// pool agent also what it hasn't pushed, which only its runner has. Its
// branch here is what it pushed, so its commits that aren't on GitHub, and
// its files it didn't commit, would read as no change at all.
func (s *Server) finishChanges(ctx context.Context, a state.Agent, onto ...string) api.AgentChanges {
	pushed := s.changesNow(ctx, a, onto...)
	if !onPool(a) || s.poolWIP == nil {
		return pushed
	}
	p, err := s.store.Project(ctx, a.Project)
	if err != nil {
		return pushed
	}
	wctx, cancel := context.WithTimeout(ctx, poolWIPTimeout)
	defer cancel()
	commit, head, err := s.poolWIP(wctx, a)
	if err != nil {
		s.logf("%s: reading what it hasn't pushed from its runner: %v", a.Ref(), err)
		return pushed
	}
	if wip := wipChanges(p.Root, a, commit, head, onto...); wip.Unpushed {
		return wip
	}
	return pushed
}

// wipChanges measures a pool agent's work from commit, its worktree's files
// on head, its HEAD in the pod, both in the repository at root: all of it,
// from where it left its base, Unpushed when its branch here (as it pushed
// it) lacks head or commit's files differ from head's, and Dirty for the
// latter. Nothing readable is no change.
func wipChanges(root string, a state.Agent, commit, head string, onto ...string) api.AgentChanges {
	repo := gitrepo.Repo{Root: root}
	if commit == "" || head == "" {
		return api.AgentChanges{}
	}
	base := gitrepo.DiffBaseAt(root, commit, a.BaseRef, a.BaseCommit, onto...)
	if base == "" {
		return api.AgentChanges{}
	}
	stat, err := gitrepo.DiffRevs(root, base, commit, true)
	if err != nil {
		return api.AgentChanges{}
	}
	out := statOf(stat)
	_, err1 := repo.ResolveCommit(commit)
	_, err2 := repo.ResolveCommit(head)
	out.Dirty = err1 == nil && err2 == nil && !repo.SameTree(commit, head)
	pushed := a.Branch != "" && repo.BranchExists(a.Branch) && repo.IsAncestor(head, "refs/heads/"+a.Branch)
	// Its HEAD is where it started: no commit of its own to push.
	started := head == a.BaseCommit
	out.Unpushed = out.Dirty || (!pushed && !started)
	return out
}

// reviewable reports whether a finish is work to review: something to show
// (outcome done; one from before outcomes has none), and on its branch or in
// a pull request, which is what the review reads. A pool agent's work it
// hasn't pushed isn't, yet: its finish says so, and the push or pull request
// that follows brings it in (lateFinish).
func reviewable(ev api.AgentEvent) bool {
	if ev.Outcome == api.AgentOutcomeIdle {
		return false
	}
	return ev.PR != nil || ev.Changes == nil || !ev.Changes.Unpushed
}

// latestEnd is how a's newest turn ended, as its events say: a finish, a
// question, a failure, a lost chat, a stall or a limit. ok is false for an
// agent with none of those yet.
func (s *Server) latestEnd(ctx context.Context, a state.Agent) (api.AgentEvent, bool) {
	rows, err := s.store.AgentEventsOf(ctx, a.Project, a.Name)
	if err != nil {
		return api.AgentEvent{}, false
	}
	for _, row := range rows {
		var ev api.AgentEvent
		if json.Unmarshal(row.Data, &ev) != nil {
			continue
		}
		switch ev.Kind {
		case api.AgentFinished, api.AgentAsking, api.AgentFailed, api.AgentChatLost, api.AgentStalled, api.AgentLimited:
			return ev, true
		}
	}
	return api.AgentEvent{}, false
}

// Why a finish was recorded after its turn ended (api.AgentEvent.Late).
const (
	lateGoalMet = "its goal was met"
)

func latePR(pr int) string { return fmt.Sprintf("it opened pull request #%d", pr) }

// lateFinish records a finish of a's after its turn ended, for why, when it
// has work to review now and isn't in "Ready to review" for it: a finish of
// its own with something to show is the newest, or a turn is running, and
// those already decide. afterNothing narrows it to an agent whose newest turn
// ended in a finish with nothing to review, as the PR watch wants: an agent
// that asked or failed is the chat's to see to, and one that never finished
// is at work still. It reports whether it recorded one.
func (s *Server) lateFinish(ctx context.Context, a state.Agent, why string, afterNothing bool) bool {
	if a.IsLead() || a.Status == state.AgentDestroying || a.Status == state.AgentCreating || s.chat.Busy(a) {
		return false
	}
	if _, ok := s.finishOf(ctx, a); ok {
		return false
	}
	if afterNothing {
		last, ok := s.latestEnd(ctx, a)
		if !ok || last.Kind != api.AgentFinished || reviewable(last) {
			return false
		}
	}
	// One at a time per agent: the PR watch and a goal may both find it.
	if _, busy := s.lateFinishing.LoadOrStore(a.Ref(), true); busy {
		return false
	}
	defer s.lateFinishing.Delete(a.Ref())
	pr := s.prFor(ctx, a)
	changes := s.finishChanges(ctx, a, prBase(pr)...)
	if !shows(changes, pr) {
		return false
	}
	ev := finishedEvent(a, changes, pr, s.chat.LastMessage(a), time.Now())
	ev.Late = why
	if !reviewable(api.AgentEvent{Outcome: api.AgentOutcomeDone, PR: pr, Changes: &changes}) {
		return false // still only in its pod: the push or pull request that follows brings it
	}
	// It may have started a turn, or finished one, meanwhile: that decides.
	if s.chat.Busy(a) {
		return false
	}
	if _, ok := s.finishOf(ctx, a); ok {
		return false
	}
	s.logf("%s: recording a finish to review, as %s", a.Ref(), why)
	s.recordFinish(ctx, a, ev)
	return true
}

// lateFinishForPRs is the PR watch's look at the open pull requests it
// found, by agent: an agent whose newest finish had nothing to review gets
// one now (lateFinish), in the background, once per pull request and head.
func (s *Server) lateFinishForPRs(agents []state.Agent, open map[string]api.PullRequest) {
	for _, a := range agents {
		pr, ok := open[a.Name]
		if !ok || a.IsLead() {
			continue
		}
		key := fmt.Sprintf("%d@%s", pr.Number, pr.HeadSHA)
		if prev, ok := s.lateTried.Load(a.Ref()); ok && prev == key {
			continue
		}
		s.lateTried.Store(a.Ref(), key)
		s.finishReviews.Go(func() {
			ctx, cancel := context.WithTimeout(s.background(), 2*poolWIPTimeout)
			defer cancel()
			s.lateFinish(ctx, a, latePR(pr.Number), true)
		})
	}
}

// lateNotice is the first line of a finish recorded after its turn ended.
func lateNotice(ev api.AgentEvent) string {
	return fmt.Sprintf("%s (%s) has work to review since its last finish: %s.", ev.Agent, titleOrNone(ev.Title), strings.TrimSuffix(ev.Late, "."))
}
