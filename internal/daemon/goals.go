package daemon

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// Agent goals (api.AgentGoal).
//
// A goal the AI tool keeps itself (its own /goal) only shows: package chat
// reads it from the adapter and goalFromTool keeps it, so the agent's row
// and header carry it.
//
// A goal create_agent gives, or one set later on a running agent (setGoal:
// the app, the lead's set_goal, `agentbox goal`), is the daemon's to drive
// (source "agentbox"). The agent is told it with its task, or as a message
// when it is set later. Each time it ends a turn, the daemon
// runs the goal's checks itself — commands that must exit 0 in the agent's
// machine — and, while one fails, sends the
// agent back with what is missing instead of reporting a finish, like the
// "carry on" nudge for a turn that ended waiting on work. It stops when every
// check passes (met: the ordinary finish notice follows), when the agent says
// it is blocked, or when the budget of continuations runs out (blocked: the
// one time a goal counts as needing the user). Uniform for every tool: for
// Claude Code AgentBox doesn't also set its /goal, whose check reads only the
// transcript.
//
// A goal's pull request and CI are not among its checks: pr_open and
// ci_green were removed (removedGoalChecks). They read the pull request
// wrongly often enough to leave agents blocked on goals that were met, and
// added nothing to the pull request watcher, which already sends an agent
// back when its pull request's checks fail or it conflicts.

// goalBlockedLine is how an agent working towards a goal says it can't go on
// without the user: a line of its last message starting "GOAL BLOCKED:".
var goalBlockedLine = regexp.MustCompile(`(?im)^[\s>*_` + "`" + `]*GOAL BLOCKED:?\s*(.*)$`)

// goalOutputTail is how much of a failing check's output, from its end, the
// agent is sent back with and the lead hears: enough for a check script's
// closing summary (scripts/check.sh prints one) to fit.
const goalOutputTail = 1200

// goalCheckTimeout bounds one check: a command. A project's check before
// finishing (finishcheck.go) runs its changed packages' tests, which in a
// slow package alone take minutes.
const goalCheckTimeout = 10 * time.Minute

// goalOf is an agent's goal for the API: nil when it has none.
func (s *Server) goalOf(ctx context.Context, project, name string) *api.AgentGoal {
	g, ok, err := s.store.AgentGoalOf(ctx, project, name)
	if err != nil || !ok {
		return nil
	}
	return &g.AgentGoal
}

// chatGoalOf is chat.Manager.GoalOf.
func (s *Server) chatGoalOf(a state.Agent) (api.AgentGoal, bool) {
	g, ok, err := s.store.AgentGoalOf(context.Background(), a.Project, a.Name)
	if err != nil || !ok {
		return api.AgentGoal{}, false
	}
	return g.AgentGoal, true
}

// goalFromTool is chat.Manager.GoalChanged: the agent's AI tool reported its
// own goal. A goal the daemon drives stays the agent's goal while it is
// active; the tool's is kept otherwise.
func (s *Server) goalFromTool(a state.Agent, g api.AgentGoal) {
	ctx := context.Background()
	if cur, ok, err := s.store.AgentGoalOf(ctx, a.Project, a.Name); err == nil && ok && cur.Source == api.GoalSourceAgentBox && cur.Status == api.GoalActive {
		return
	}
	if err := s.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: g}); err != nil {
		s.logf("%s: keeping its goal: %v", a.Ref(), err)
	}
}

// checkGoal refuses a goal the daemon could never drive, and fills in its
// budget.
func checkGoal(spec *api.GoalSpec) (*api.GoalSpec, error) {
	if spec == nil {
		return nil, nil
	}
	out := *spec
	out.Objective = strings.TrimSpace(out.Objective)
	if out.Objective == "" {
		return nil, errors.New("a goal needs an objective: what done looks like")
	}
	switch {
	case out.Budget < 0:
		return nil, fmt.Errorf("a goal's budget is %d: it is how many times the agent is sent back, 1 to %d", out.Budget, api.MaxGoalBudget)
	case out.Budget == 0:
		out.Budget = api.DefaultGoalBudget
	case out.Budget > api.MaxGoalBudget:
		return nil, fmt.Errorf("a goal's budget is %d: at most %d", out.Budget, api.MaxGoalBudget)
	}
	out.Checks = nil
	for _, c := range spec.Checks {
		c.Kind, c.Command = strings.TrimSpace(c.Kind), strings.TrimSpace(c.Command)
		c.Met, c.Detail = nil, ""
		switch {
		case c.Kind == api.GoalCheckCommand:
			if c.Command == "" {
				return nil, errors.New("a command check needs its command: a shell line that exits 0 once the goal is met")
			}
		case removedGoalCheck(c.Kind):
			return nil, fmt.Errorf("the goal check %s was removed: AgentBox's pull request watcher already tells the agent when its pull request's checks fail or it conflicts. "+
				"Leave it out, or use a command check (a shell line that exits 0 in the agent's worktree)", c.Kind)
		default:
			return nil, fmt.Errorf("a goal check is %q: the only kind is command, a shell line that exits 0 in the agent's worktree", c.Kind)
		}
		out.Checks = append(out.Checks, c)
	}
	return &out, nil
}

// removedGoalChecks are the check kinds goals had once: the agent's pull
// request open, and its CI green. A goal asking for one is refused
// (checkGoal); one kept from before has them dropped (dropRemovedGoalChecks).
var removedGoalChecks = []string{"pr_open", "ci_green"}

func removedGoalCheck(kind string) bool { return slices.Contains(removedGoalChecks, kind) }

// withoutRemovedChecks is checks less any of a removed kind, and whether it
// had one.
func withoutRemovedChecks(checks []api.GoalCheck) ([]api.GoalCheck, bool) {
	kept := slices.DeleteFunc(slices.Clone(checks), func(c api.GoalCheck) bool { return removedGoalCheck(strings.TrimSpace(c.Kind)) })
	if len(kept) == 0 {
		kept = nil
	}
	return kept, len(kept) != len(checks)
}

// dropRemovedGoalChecks takes the removed checks out of the goals kept from
// before they were, once as the daemon starts. A goal left with no checks is
// cleared, not left to be met by the agent saying so: it was given to be
// checked. A goal blocked only on them (its other checks all passed when
// last run) is cleared too, and its agent no longer reads as needing the
// user. A goal the agent itself said it is blocked on stays blocked, unless
// nothing of it is left to check.
func (s *Server) dropRemovedGoalChecks(ctx context.Context) {
	goals, err := s.store.AgentGoals(ctx)
	if err != nil {
		s.logf("goals: reading them to drop pr_open and ci_green: %v", err)
		return
	}
	for _, stored := range goals {
		kept, had := withoutRemovedChecks(stored.Checks)
		if !had || ctx.Err() != nil {
			continue
		}
		g := stored.AgentGoal
		g.Checks = kept
		blocked := g.Status == api.GoalBlocked
		clearIt := false
		switch g.Status {
		case api.GoalActive:
			clearIt = len(kept) == 0
		case api.GoalBlocked:
			saidSo := strings.HasPrefix(g.LastUnmet, "The agent says: ")
			clearIt = len(kept) == 0 || (!saidSo && !slices.ContainsFunc(kept, func(c api.GoalCheck) bool { return c.Met == nil || !*c.Met }))
		}
		if clearIt {
			g.Status, g.LastUnmet, g.UpdatedAt = api.GoalCleared, "", time.Now()
		}
		if err := s.store.SetAgentGoal(ctx, state.AgentGoal{Project: stored.Project, Agent: stored.Agent, AgentGoal: g}); err != nil {
			s.logf("%s/%s: dropping its goal's removed checks: %v", stored.Project, stored.Agent, err)
			continue
		}
		a, err := s.store.Agent(ctx, stored.Project, stored.Agent)
		if !clearIt || err != nil {
			continue // nothing to show, or no agent to show it to
		}
		if _, err := s.chat.ShowGoal(a, g, api.GoalCleared); err != nil {
			s.logf("%s: showing its goal: %v", a.Ref(), err)
		}
		if blocked {
			s.goalNoLongerAsks(ctx, a, "Its goal's pull request and CI checks were removed from AgentBox")
		}
		s.logf("%s: goal cleared: its pr_open/ci_green checks were removed from AgentBox", a.Ref())
	}
}

// startGoal keeps a new agent's goal and shows it in its chat, and returns
// what its task becomes: the task, with the goal and how it is checked.
func (s *Server) startGoal(ctx context.Context, a state.Agent, spec *api.GoalSpec, task string) string {
	if spec == nil {
		return task
	}
	g := newGoal(*spec, time.Now())
	if g.Checks == nil && len(spec.Checks) > 0 {
		// A task queued before pr_open and ci_green were removed, with no
		// other checks: its goal has nothing left to check.
		return firstMessage(task, nil)
	}
	if err := s.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: g}); err != nil {
		s.logf("%s: keeping its goal: %v", a.Ref(), err)
		return task
	}
	if _, err := s.chat.ShowGoal(a, g, "set"); err != nil {
		s.logf("%s: showing its goal: %v", a.Ref(), err)
	}
	return firstMessage(task, spec)
}

// newGoal is the goal spec asks for, as an agent is given it.
// A task queued before pr_open and ci_green were removed may still name
// them: they are left out.
func newGoal(spec api.GoalSpec, at time.Time) api.AgentGoal {
	checks, _ := withoutRemovedChecks(spec.Checks)
	return api.AgentGoal{
		Objective: spec.Objective, Source: api.GoalSourceAgentBox, Status: api.GoalActive,
		Checks: checks, Budget: spec.Budget, UpdatedAt: at,
	}
}

// firstMessage is what an agent made with task, and the goal spec when it
// has one, is sent first: the task, with the goal and how it is checked.
func firstMessage(task string, spec *api.GoalSpec) string {
	if spec == nil {
		return task
	}
	return strings.TrimSpace(task + "\n\n" + goalBrief(newGoal(*spec, time.Time{})))
}

// goalBrief is what an agent is told of its goal with its task.
func goalBrief(g api.AgentGoal) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[AgentBox: you have a goal: %s", g.Objective)
	if len(g.Checks) > 0 {
		b.WriteString("\nWhen you end a turn, AgentBox checks it itself:")
		for _, c := range g.Checks {
			b.WriteString("\n- " + describeCheck(c))
		}
		b.WriteString("\nWhile a check fails you are sent back with what is missing")
	} else {
		b.WriteString("\nYou are done when you end a turn with it met")
	}
	fmt.Fprintf(&b, ", at most %d times. Only if you can't go on without the user, end your message with a line `GOAL BLOCKED: <what you need>`.]", g.Budget)
	return b.String()
}

func describeCheck(c api.GoalCheck) string {
	return fmt.Sprintf("`%s` exits 0 in your worktree", c.Command)
}

// goalAfterTurn is an agent's turn ending as its goal sees it. It reports
// whether it handled the ending — the agent sent back, or blocked and the
// user told — so the caller reports no finish; false lets the ordinary
// finish go on, the goal met or no goal to drive.
func (s *Server) goalAfterTurn(ctx context.Context, a state.Agent, end chat.TurnEnd) bool {
	stored, ok, err := s.store.AgentGoalOf(ctx, a.Project, a.Name)
	if err != nil || !ok || stored.Source != api.GoalSourceAgentBox || stored.Status != api.GoalActive {
		return false
	}
	g := stored.AgentGoal
	if m := goalBlockedLine.FindStringSubmatch(end.LastMessage); m != nil {
		g.LastUnmet = "The agent says: " + cmp.Or(strings.TrimSpace(m[1]), "it is blocked")
		s.blockGoal(ctx, a, g)
		return true
	}
	missing := s.checkGoalNow(ctx, a, &g)
	if len(missing) == 0 {
		g.Status, g.LastUnmet = api.GoalMet, ""
		s.saveGoal(ctx, a, g, api.GoalMet)
		return false
	}
	g.Checked++
	g.LastUnmet = strings.Join(missing, "; ")
	if g.Continuations >= g.Budget {
		g.LastUnmet = fmt.Sprintf("Sent back %d times and still: %s", g.Continuations, g.LastUnmet)
		s.blockGoal(ctx, a, g)
		return true
	}
	g.Continuations++
	s.saveGoal(ctx, a, g, "checked")
	s.setOutcome(a, "", "")
	// Hidden: the goal row just added says what is missing in the app's
	// words; the prose is for the model.
	if err := s.chat.Notice(a, goalNudge(g, missing), chat.NoticeOptions{Act: true, Hidden: true}); err != nil {
		s.logf("%s: sending it back to its goal: %v", a.Ref(), err)
		return false
	}
	s.logf("%s: goal not met (%s); sent back, %d of %d", a.Ref(), g.LastUnmet, g.Continuations, g.Budget)
	return true
}

// goalWhileWaiting is a turn that ended on background work it left running
// (verdictBackground) as an AgentBox goal sees it: not a finish, so the
// agent isn't sent back — the work's end wakes it, and that turn is judged
// as ever — but its goal is still checked, or an agent that always leaves
// something running (a dev server, a watch, a background subagent) would
// keep its goal at 0 of its budget, never met and never blocked. A goal
// with no checks is met by the agent finishing, which this isn't. A woken
// turn that ends waiting again — a monitor's every line — isn't checked
// again: the turn that started the wait was. It reports whether the goal is
// now blocked (the agent asks the user, and nothing more is to be said), and
// whether it is met now, which makes the work one to review (lateFinish).
func (s *Server) goalWhileWaiting(ctx context.Context, a state.Agent, end chat.TurnEnd) (blocked, met bool) {
	stored, ok, err := s.store.AgentGoalOf(ctx, a.Project, a.Name)
	if err != nil || !ok || stored.Source != api.GoalSourceAgentBox || stored.Status != api.GoalActive {
		return false, false
	}
	g := stored.AgentGoal
	if m := goalBlockedLine.FindStringSubmatch(end.LastMessage); m != nil {
		g.LastUnmet = "The agent says: " + cmp.Or(strings.TrimSpace(m[1]), "it is blocked")
		s.blockGoal(ctx, a, g)
		return true, false
	}
	if len(g.Checks) == 0 || (end.Woken && s.isToldWaiting(a)) {
		return false, false
	}
	missing := s.checkGoalNow(ctx, a, &g)
	if len(missing) == 0 {
		g.Status, g.LastUnmet = api.GoalMet, ""
		s.saveGoal(ctx, a, g, api.GoalMet)
		return false, true
	}
	g.Checked++
	g.LastUnmet = strings.Join(missing, "; ")
	s.saveGoal(ctx, a, g, "checked")
	return false, false
}

// checkGoalNow runs g's checks, recording how each went and when on g, and
// returns what is missing. Checks have time of their own: a command may
// take minutes, longer than the finish it decides is given.
func (s *Server) checkGoalNow(ctx context.Context, a state.Agent, g *api.AgentGoal) []string {
	checks, cancel := context.WithTimeout(context.WithoutCancel(ctx), goalCheckTimeout+time.Minute)
	defer cancel()
	missing := s.runGoalChecks(checks, a, g)
	g.UpdatedAt = time.Now()
	return missing
}

// goalNudge is what an agent is sent back with.
func goalNudge(g api.AgentGoal, missing []string) string {
	return fmt.Sprintf("[AgentBox: your goal isn't met yet: %s\nStill missing:\n- %s\n"+
		"Carry on until it is (continuation %d of %d). If you are waiting on CI or other work, wait for it in this turn with one blocking command (`gh pr checks <n> --watch`). "+
		"Only if you can't go on without the user, end your message with a line `GOAL BLOCKED: <what you need>`.]",
		g.Objective, strings.Join(missing, "\n- "), g.Continuations, g.Budget)
}

// blockGoal stops driving a goal that can't be met without the user, and
// tells them: it is the agent asking.
func (s *Server) blockGoal(ctx context.Context, a state.Agent, g api.AgentGoal) {
	note := goalBlockedNote + g.LastUnmet
	// The agent is asking before its goal reads blocked: whoever sees the
	// goal blocked (the app, a test) sees it asking too, not the outcome of
	// the turn before.
	s.markToldWaiting(a, false)
	s.setOutcome(a, api.AgentOutcomeAsking, note)
	g.Status, g.UpdatedAt = api.GoalBlocked, time.Now()
	s.saveGoal(ctx, a, g, api.GoalBlocked)
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title,
		Kind: api.AgentAsking, Outcome: api.AgentOutcomeAsking, Summary: note, At: time.Now(),
	})
	s.tellLeadAbout(ctx, a, fmt.Sprintf("[AgentBox: %s (%s) is blocked on its goal %q and is waiting: %s. "+
		"Tell it what it needs with tell_agent(%q), or ask the user if only they know.]",
		a.Name, titleOrNone(a.Title), g.Objective, g.LastUnmet, a.Name),
		chat.NoticeOptions{Act: s.leadIsWaiting(a)}, peerEvent{Status: state.RemoteAsking, Summary: note})
}

// goalBlockedNote starts the note an agent blocked on its goal asks with
// (blockGoal).
const goalBlockedNote = "Goal blocked: "

// goalNoLongerAsks ends the asking a blocked goal left: an agent whose goal
// is cleared or met isn't waiting on the user for it any more, and still
// read as needing them until its next turn or its machine stopped. The turn
// that asked ended the agent's work, so it reads as finished — done when it
// has something to show, which also puts it in review — and is recorded so,
// or a daemon started later would read the question back from the events.
// An agent asking about something else, or already back at work, is left as
// it is.
func (s *Server) goalNoLongerAsks(ctx context.Context, a state.Agent, why string) {
	o := s.outcomeOf(ctx, a.Project, a.Ref())
	if o.kind != api.AgentOutcomeAsking || !strings.HasPrefix(o.note, goalBlockedNote) || s.chat.Busy(a) {
		return
	}
	var changes api.AgentChanges
	if !onPool(a) { // its worktree is in its runner pod, not here
		changes = changesOf(a)
	}
	read, cancel := context.WithTimeout(ctx, 30*time.Second)
	pr := s.prFor(read, a)
	cancel()
	ev := finishedEvent(a, changes, pr, why+".", time.Now())
	ev.Outcome = api.AgentOutcomeIdle
	if shows(changes, pr) {
		ev.Outcome = api.AgentOutcomeDone
	}
	s.setOutcome(a, ev.Outcome, "")
	s.record(ctx, ev)
}

// saveGoal keeps g and adds its row to the agent's chat.
func (s *Server) saveGoal(ctx context.Context, a state.Agent, g api.AgentGoal, event string) {
	if err := s.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: g}); err != nil {
		s.logf("%s: keeping its goal: %v", a.Ref(), err)
	}
	if _, err := s.chat.ShowGoal(a, g, event); err != nil {
		s.logf("%s: showing its goal: %v", a.Ref(), err)
	}
}

// runGoalChecks runs g's checks, recording how each went on it, and returns
// what is missing: nothing when every one passed.
func (s *Server) runGoalChecks(ctx context.Context, a state.Agent, g *api.AgentGoal) []string {
	var missing []string
	for i := range g.Checks {
		c := &g.Checks[i]
		if c.Kind != api.GoalCheckCommand {
			continue // removed, and dropped as the daemon started
		}
		met, detail := s.goalCommand(ctx, a, c.Command)
		c.Met, c.Detail = &met, detail
		if !met {
			missing = append(missing, describeCheck(*c)+": "+detail)
		}
	}
	return missing
}

// goalCommand runs a command check in the agent's worktree.
func (s *Server) goalCommand(ctx context.Context, a state.Agent, command string) (bool, string) {
	run, cancel := context.WithTimeout(ctx, goalCheckTimeout)
	defer cancel()
	var out bytes.Buffer
	err := s.manager(nil).Exec(run, a, command, nil, &out, &out)
	tail := strings.TrimSpace(out.String())
	if len(tail) > goalOutputTail {
		tail = "…" + tail[len(tail)-goalOutputTail:]
	}
	if err == nil {
		return true, "exited 0"
	}
	if tail != "" {
		return false, fmt.Sprintf("failed (%v): %s", err, tail)
	}
	return false, fmt.Sprintf("failed: %v", err)
}

// setGoalOn sets or changes an existing agent's goal, and sends it to work
// towards it: a working agent reads it mid-turn (its turn's end then checks
// the new goal), an idle or finished one starts a turn on it, its machine
// started first when it was stopped. A new goal starts afresh: its budget is
// all left. Over an active goal the AI tool keeps itself (its own /goal) it
// is AgentBox's that drives the agent from then on (goalFromTool).
func (s *Server) setGoalOn(ctx context.Context, a state.Agent, spec api.GoalSpec) (api.GoalResult, error) {
	checked, err := checkGoal(&spec)
	if err != nil {
		return api.GoalResult{}, err
	}
	// A goal set later keeps the project's check before finishing, which the
	// agent's first goal had (finishcheck.go).
	if a.Untrusted == nil {
		checked = withFinishCheck(checked, s.projectFinishCheck(ctx, a.Project))
	}
	changed := false
	if cur, ok, err := s.store.AgentGoalOf(ctx, a.Project, a.Name); err != nil {
		return api.GoalResult{}, err
	} else if ok && cur.Source == api.GoalSourceAgentBox && cur.Status == api.GoalActive {
		changed = true
	}
	g := api.AgentGoal{
		Objective: checked.Objective, Source: api.GoalSourceAgentBox, Status: api.GoalActive,
		Checks: checked.Checks, Budget: checked.Budget, UpdatedAt: time.Now(),
	}
	if err := s.store.SetAgentGoal(ctx, state.AgentGoal{Project: a.Project, Agent: a.Name, AgentGoal: g}); err != nil {
		return api.GoalResult{}, err
	}
	if _, err := s.chat.ShowGoal(a, g, "set"); err != nil {
		s.logf("%s: showing its goal: %v", a.Ref(), err)
	}
	// Whatever it said last (asking on a blocked goal, finished) is over: it
	// is back at work.
	s.setOutcome(a, "", "")
	text := goalBrief(g)
	if changed {
		text = "[AgentBox: your goal changed; the one before no longer counts.]\n" + text
	}
	t, err := s.tellAgent(ctx, a, text)
	if err != nil {
		return api.GoalResult{Goal: g}, fmt.Errorf("the goal is set, but %s couldn't be told it: %w", a.Name, err)
	}
	told := "turn"
	if t.item.Kind == "aside" {
		told = "aside"
	}
	s.logf("%s: goal set on a running agent (%s)", a.Ref(), told)
	return api.GoalResult{Goal: g, Told: told, Woke: t.woke}, nil
}

// clearGoalOn clears an agent's goal: AgentBox stops checking it, and the
// agent reads that the next time it is written to. An active goal the AI
// tool keeps itself is the tool's to clear, with /goal clear in its chat.
func (s *Server) clearGoalOn(ctx context.Context, a state.Agent) (api.GoalResult, error) {
	cur, ok, err := s.store.AgentGoalOf(ctx, a.Project, a.Name)
	if err != nil {
		return api.GoalResult{}, err
	}
	if !ok || cur.Status == api.GoalCleared {
		return api.GoalResult{}, fmt.Errorf("%s has no goal to clear", a.Name)
	}
	if cur.Source == api.GoalSourceTool && cur.Status == api.GoalActive {
		return api.GoalResult{}, fmt.Errorf("%s's goal is its AI tool's own /goal: send /goal clear in its chat", a.Name)
	}
	g := cur.AgentGoal
	wasActive := g.Status == api.GoalActive
	g.Status, g.UpdatedAt = api.GoalCleared, time.Now()
	s.saveGoal(ctx, a, g, api.GoalCleared)
	if cur.Status == api.GoalBlocked {
		s.goalNoLongerAsks(ctx, a, "Its goal was cleared")
	}
	if wasActive && g.Source == api.GoalSourceAgentBox {
		if err := s.chat.Notice(a, "[AgentBox: your goal was cleared: AgentBox no longer checks it or sends you back to it.]", chat.NoticeOptions{Hidden: true}); err != nil {
			s.logf("%s: telling it its goal was cleared: %v", a.Ref(), err)
		}
	}
	return api.GoalResult{Goal: g}, nil
}

// putGoal is PUT /v1/agents/{project}/{agent}/goal (and the lead's
// /v1/project/agents/{agent}/goal, from which the agent's finish goes to it).
func (s *Server) putGoal(from agentFrom, byLead bool) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		var spec api.GoalSpec
		if err := readJSON(r, &spec); err != nil {
			return err
		}
		if byLead {
			s.leadAsked(a)
		}
		res, err := s.setGoalOn(r.Context(), a, spec)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, res)
	}
}

// deleteGoal is DELETE …/goal: the agent's goal cleared.
func (s *Server) deleteGoal(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		res, err := s.clearGoalOn(r.Context(), a)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, res)
	}
}
