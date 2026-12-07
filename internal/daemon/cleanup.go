package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// Finished agents are removed on their own ("clean up finished agents",
// state.SettingAutoCleanup, on until somebody turns it off). An agent is one
// task, and its deliverable is its branch: once the branch is merged, its pull
// request merged or closed, or the agent finished having changed nothing, the
// machine and the worktree are only disk and a row in the rail. What decides
// it is written out in removeReason: nothing is removed before it has been
// idle the setting's wait, and work that exists only in the agent —
// uncommitted, or committed and never pushed — is never destroyed by anything
// but a person. Each removal is a notice in the agent's chat, which its
// timeline shows, and the agent can be restored from Past agents
// (restore.go).

// cleanupInterval is how often the daemon looks for agents to remove. A pull
// request merged a few minutes ago is no hurry, and each pass lists every
// project's machines.
const cleanupInterval = 5 * time.Minute

// cleanupDelay holds the first pass back after the daemon starts, so the
// pull request cache has been asked once before anything is judged by it.
const cleanupDelay = time.Minute

// sweepFinishedAgents periodically removes the agents removeReason says are
// done with.
func (s *Server) sweepFinishedAgents(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(cleanupDelay):
	}
	s.removeFinishedAgents(ctx, time.Now())
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.removeFinishedAgents(ctx, time.Now())
		}
	}
}

// cleanupFacts is what removeReason decides from, gathered by
// removeFinishedAgents so that the rules themselves are a plain function.
type cleanupFacts struct {
	// Busy is a chat that is running, starting or waiting on somebody.
	Busy bool
	// Attended is an agent whose activity AgentBox can't see: one worked on
	// its own command line, with its machine running.
	Attended bool
	Dirty    bool
	// Unpushed is a branch with commits that are neither merged, nor on a
	// remote, nor in its pull request's head.
	Unpushed bool
	// Changed is a diff against its base (gitrepo.DiffBase).
	Changed bool
	// Merged is a branch with commits of its own, all of them in the
	// branch it was made from or the project's current one.
	Merged    bool
	PR        *api.PullRequest
	CreatedAt time.Time
	// FinishedAt is when it last genuinely finished a task; nil if it never
	// has. LastActive is its conversation's last movement.
	FinishedAt, LastActive *time.Time
	// IdleSince is when it last did anything at all — a turn, a job, a
	// keystroke in its terminal (autoStopIdleSince) — or was paused.
	IdleSince time.Time
	Branch    string
	BaseRef   string
}

// removeReason says why an agent should be removed now, having been idle
// for at least wait, or "" to keep it.
func removeReason(f cleanupFacts, now time.Time, wait time.Duration) string {
	if f.Busy || f.Attended || f.Dirty || f.Unpushed {
		return ""
	}
	if since := lastMoved(f); since.IsZero() || now.Sub(since) < wait {
		return ""
	}
	if f.Merged {
		return fmt.Sprintf("its branch %s was merged into %s", f.Branch, cmp.Or(f.BaseRef, "the project's branch"))
	}
	if pr := f.PR; pr != nil {
		// A pull request last touched before this agent existed can't be one
		// this agent made, whatever it carries.
		if pr.UpdatedAt != nil && pr.UpdatedAt.Before(f.CreatedAt) {
			return ""
		}
		switch pr.State {
		case "merged", "closed":
			return fmt.Sprintf("its pull request #%d was %s", pr.Number, pr.State)
		}
		return ""
	}
	if f.Changed || f.FinishedAt == nil {
		return ""
	}
	return "it finished with no changes and no pull request"
}

// removeFinishedAgents does one pass over every project, as of now.
func (s *Server) removeFinishedAgents(ctx context.Context, now time.Time) {
	on, wait, err := s.store.AutoCleanup(ctx)
	if err != nil {
		s.logf("remove finished agents: %v", err)
		return
	}
	if !on {
		return
	}
	// Judging an agent asks git about its worktree, and removing one walks
	// it: not while the shared home is short of files (share.go).
	if s.shareBusy() {
		return
	}
	projects, err := s.store.Projects(ctx)
	if err != nil {
		s.logf("remove finished agents: %v", err)
		return
	}
	removed := 0
	for _, p := range projects {
		removed += s.removeFinishedIn(ctx, p, now, wait)
	}
	if removed > 0 {
		s.refreshAgents(ctx)
	}
}

func (s *Server) removeFinishedIn(ctx context.Context, p state.Project, now time.Time, wait time.Duration) int {
	m := s.manager(s.cfg.Log)
	statuses, err := m.List(ctx, p.Name)
	if err != nil {
		s.logf("remove finished agents in %s: %v", p.Name, err)
		return 0
	}
	var candidates []agent.Status
	var agents []state.Agent
	for _, st := range statuses {
		if st.IsLead() || st.Status != state.AgentReady || st.Branch == "" {
			continue
		}
		candidates = append(candidates, st)
		agents = append(agents, st.Agent)
	}
	if len(candidates) == 0 {
		return 0
	}
	prs, unread, err := s.knownPulls(p, agents)
	if err != nil {
		if !errors.Is(err, errPullsUnread) {
			s.logf("remove finished agents in %s: %v", p.Name, err)
		}
		return 0
	}
	repo, err := gitrepo.Open(p.Root)
	if err != nil {
		return 0
	}
	finished, err := s.lastFinished(ctx, p.Name)
	if err != nil {
		s.logf("remove finished agents in %s: %v", p.Name, err)
		return 0
	}
	waiting, err := s.waitingAgents(ctx, p.Name)
	if err != nil {
		s.logf("remove finished agents in %s: %v", p.Name, err)
		return 0
	}

	removed := 0
	for _, st := range candidates {
		if unread[st.Name] {
			s.logf("keeping %s for now: its branch can't be read", st.Ref())
			continue
		}
		f, err := s.cleanupFactsOf(ctx, m, repo, st, prs[st.Name], finished, waiting[st.Name], now, false)
		if err != nil {
			s.logf("keeping %s for now: %v", st.Ref(), err)
			continue
		}
		reason := removeReason(f, now, wait)
		if reason == "" {
			continue
		}
		// What was read above is up to several seconds old, and read in bulk:
		// read it all again, this agent alone, right before doing what can't
		// be undone, and keep it on any error or any other answer.
		if again, err := s.recheckRemoval(ctx, m, repo, st, f.PR, now, wait); err != nil || again != reason {
			if err == nil {
				err = fmt.Errorf("a fresh look says %q", cmp.Or(again, "keep it"))
			}
			s.logf("not removing %s (%s): %v", st.Ref(), reason, err)
			continue
		}
		s.logf("removing %s: %s", st.Ref(), reason)
		if err := s.destroyAgentNow(ctx, m, st.Agent, agent.DestroyOptions{PR: archivedPR(f.PR)}); err != nil {
			s.logf("removing %s: %v", st.Ref(), err)
			continue
		}
		s.captureEvent(ctx, st.Project, st.Name, "agent_retired", map[string]any{"how": "auto", "branch": st.Branch, "reason": reason}, "")
		s.noteLifecycle(ctx, st.Project, st.Name, api.ChatLifecycleRemoved, fmt.Sprintf(
			"Removed by automatic cleanup: %s, and it had been idle %s. Its branch, chat and media are kept: restore it from Past agents, or with agentbox restore %s.",
			reason, idleDurationWords(now.Sub(lastMoved(f))), st.Ref()))
		removed++
	}
	return removed
}

// errPullsUnread is a project whose pull requests haven't been read yet, or
// whose last read failed: unknown until the next one.
var errPullsUnread = errors.New("its pull requests haven't been read yet")

// knownPulls is each agent's pull request as the cache has it, for a pass
// that destroys by what it finds. It never waits for GitHub: the cache
// refreshes itself behind it, so a pull request merged since the last refresh
// is caught by the next pass. It is the agent's by its commits, whatever
// branch they were pushed to. A project with no GitHub has none (nil, no
// error); one whose pull requests can't be read now — git failing, GitHub not
// answering or never asked yet — is an error, as "no pull request" is half of
// a reason to remove. unread is the agents whose branches git couldn't read.
func (s *Server) knownPulls(p state.Project, agents []state.Agent) (prs map[string]*api.PullRequest, unread map[string]bool, err error) {
	_, entry, heads, _, err := s.projectPulls(p, agents)
	switch {
	case err != nil && pullsAbsent(err):
		return nil, nil, nil
	case err != nil:
		return nil, nil, fmt.Errorf("its pull requests can't be read: %w", err)
	case entry.listErr.failed():
		return nil, nil, fmt.Errorf("%w: GitHub didn't answer", errPullsUnread)
	case entry.at.IsZero():
		return nil, nil, errPullsUnread
	}
	return entry.byAgent(heads), unreadHeads(heads), nil
}

// cleanupFactsOf reads what removeReason decides st from, pr being its pull
// request as the caller found it. Any read that fails is an error, never a
// "no": no changes, nothing uncommitted and nothing unpushed are each a
// reason to remove. fresh reads its worktree again whatever was kept, for
// the check right before removing; the pass itself takes a stopped agent's
// kept measurement (changesFor), so it doesn't sweep every stopped worktree
// every 5 minutes.
func (s *Server) cleanupFactsOf(ctx context.Context, m *agent.Manager, repo gitrepo.Repo, st agent.Status, pr *api.PullRequest, finished map[string]time.Time, question bool, now time.Time, fresh bool) (cleanupFacts, error) {
	measure := changesFor
	if fresh {
		measure = freshChanges
	}
	changes, err := measure(st)
	if err != nil {
		return cleanupFacts{}, fmt.Errorf("its changes can't be read: %w", err)
	}
	busy, _, last, _ := s.idleOf(ctx, st, changes)
	since, working := s.autoStopIdleSince(ctx, m, st, question, now)
	f := cleanupFacts{
		Busy:       busy || working,
		IdleSince:  since,
		Branch:     st.Branch,
		BaseRef:    st.BaseRef,
		Attended:   st.Interface == state.InterfaceCLI && st.State == "running",
		Dirty:      changes.Dirty,
		Changed:    changes.Files > 0,
		PR:         pr,
		CreatedAt:  st.CreatedAt,
		LastActive: last,
	}
	if at, ok := finished[st.Name]; ok {
		f.FinishedAt = &at
	}
	if f.Unpushed, err = unpushed(repo, st.Agent, pr); err != nil {
		return cleanupFacts{}, fmt.Errorf("its branch can't be read: %w", err)
	}
	f.Merged = branchMerged(repo, st.Agent)
	return f, nil
}

// branchMerged reports whether a's branch has commits of its own and every
// one of them is in the branch it was made from or the project's current
// one, here or on a remote: merged without a pull request, or with one
// GitHub hasn't told of.
func branchMerged(repo gitrepo.Repo, a state.Agent) bool {
	tip, err := repo.BranchTip(a.Branch)
	if err != nil || tip == "" || tip == a.BaseCommit {
		return false
	}
	return repo.MergedInto(a.Branch, a.BaseRef, repo.CurrentBranch())
}

// lastMoved is when an agent removeReason judged last did anything.
func lastMoved(f cleanupFacts) time.Time {
	since := f.IdleSince
	for _, at := range []*time.Time{f.FinishedAt, f.LastActive} {
		if at != nil && at.After(since) {
			since = *at
		}
	}
	return since
}

// waitingAgents are the agents of project with a question waiting on
// somebody's answer, which keeps them from being idle.
func (s *Server) waitingAgents(ctx context.Context, project string) (map[string]bool, error) {
	questions, err := s.store.Questions(ctx, project, true)
	if err != nil {
		return nil, err
	}
	waiting := make(map[string]bool, len(questions))
	for _, q := range questions {
		if q.Waiting() {
			waiting[q.Agent] = true
		}
	}
	return waiting, nil
}

// recheckRemoval is removeReason for st again from fresh reads of its record,
// its finish, its branch and its worktree, with the pull request the pass
// found (the cache's, which a GitHub hiccup can't empty: #447).
func (s *Server) recheckRemoval(ctx context.Context, m *agent.Manager, repo gitrepo.Repo, st agent.Status, pr *api.PullRequest, now time.Time, wait time.Duration) (string, error) {
	a, err := s.store.Agent(ctx, st.Project, st.Name)
	if err != nil {
		return "", err
	}
	if a.Status != state.AgentReady || a.Branch != st.Branch || a.Worktree != st.Worktree {
		return "", nil // it moved on since the pass listed it
	}
	fresh := st
	fresh.Agent = a
	finished, err := s.lastFinished(ctx, a.Project)
	if err != nil {
		return "", err
	}
	waiting, err := s.waitingAgents(ctx, a.Project)
	if err != nil {
		return "", err
	}
	f, err := s.cleanupFactsOf(ctx, m, repo, fresh, pr, finished, waiting[a.Name], now, true)
	if err != nil {
		return "", err
	}
	return removeReason(f, now, wait), nil
}

// unpushed reports whether any of an agent's branches has commits that exist
// only in this repository: not merged into the project's branch, not on a
// remote, and not in the head of its pull request as GitHub last saw it. An
// error is a branch git couldn't read, whose commits may be anywhere.
func unpushed(repo gitrepo.Repo, a state.Agent, pr *api.PullRequest) (bool, error) {
	branches, err := agentBranches(a, nil)
	if err != nil {
		return false, err
	}
	for _, branch := range branches {
		on := a
		on.Branch = branch
		if out, err := branchUnpushed(repo, on, pr); out || err != nil {
			return out, err
		}
	}
	return false, nil
}

// branchUnpushed is unpushed for a.Branch alone. A git command failing past
// the tip only makes it look unpushed, which keeps the agent.
func branchUnpushed(repo gitrepo.Repo, a state.Agent, pr *api.PullRequest) (bool, error) {
	tip, err := repo.BranchTip(a.Branch)
	if err != nil {
		return false, err
	}
	if tip == "" {
		return false, nil // no branch left, so nothing on it to lose
	}
	if repo.Pushed(tip) || agent.BranchDisposable(repo, a) {
		return false, nil
	}
	return pr == nil || pr.HeadSHA == "" || !repo.IsAncestor(tip, pr.HeadSHA), nil
}

// lastFinished is when each of a project's agents last genuinely finished,
// from the events the rail's threads are made of.
func (s *Server) lastFinished(ctx context.Context, project string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	events, err := s.store.AgentEvents(ctx, project)
	if err != nil {
		return nil, err
	}
	for _, row := range events { // newest first
		if _, seen := out[row.Agent]; seen {
			continue
		}
		var ev api.AgentEvent
		if json.Unmarshal(row.Data, &ev) == nil && ev.Kind == api.AgentFinished {
			out[row.Agent] = row.CreatedAt
		}
	}
	return out, nil
}

// destroyAgentNow stops what the daemon runs for an agent and destroys it,
// the one sequence every destroy goes through — by hand, retired, or removed
// here. The caller records why.
//
// The agent is archived with its pull request, read while its branch and
// worktree are still there to find it by (prFor); a caller that already has
// it passes it in opts.PR.
//
// Once begun it runs to the end whoever asked: a request whose client gave
// up mustn't stop it between deleting the machine and archiving the agent.
func (s *Server) destroyAgentNow(ctx context.Context, m *agent.Manager, a state.Agent, opts agent.DestroyOptions) error {
	ctx = context.WithoutCancel(ctx)
	// The app moves it to Past agents when it hears it was removed, which is
	// the moment it is archived, not once its worktree is deleted too.
	opts.Archived = func() { s.agentRemoved(a.Ref()) }
	if opts.PR.Number == 0 && a.Status != state.AgentQueued {
		lookup, cancel := context.WithTimeout(ctx, 15*time.Second)
		if pr := s.prFor(lookup, a); pr != nil {
			opts.PR = archivedPR(pr)
		}
		cancel()
	}
	// The machine goes before its chat is stopped: an open turn dies with it,
	// which is the destroy's doing, not a failure.
	s.expectStop(a.Ref())
	if err := m.Destroy(ctx, a, opts); err != nil {
		s.agentBack(a.Ref())
		return err
	}
	s.chat.Stop(a.Ref(), "the agent was destroyed")
	s.removeActiveAgent(ctx, a.Project, a.Name)
	s.chat.Forget(a.Ref())
	s.disks.forget(a.Ref())
	s.dropHeavy(a.Ref())
	s.stopAgentAPI(a.Instance)
	s.iosUnforward(a)
	s.removeBrowserSockets(a.Instance)
	s.trim.Kick()
	return nil
}

// archivedPR is a pull request as an archived agent keeps it; nil is none.
func archivedPR(pr *api.PullRequest) state.ArchivedPR {
	if pr == nil {
		return state.ArchivedPR{}
	}
	return state.ArchivedPR{Number: pr.Number, Title: pr.Title, URL: pr.URL, State: pr.State}
}
