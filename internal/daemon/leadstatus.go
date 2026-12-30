package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/singleflight"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/incus"
	"agentbox/internal/state"
)

// How a project's agents stand, for the side responder's answers in its
// lead's chat (statusFacts): "how are the agents doing?".
//
// Everything comes from what the daemon already holds — its records, the
// chats, the pull request watch and cache as last read, what another computer
// last listed — plus git on the worktrees of this machine's agents. Nothing
// here refreshes GitHub or another computer, runs in a machine or wakes one,
// and what isn't known is said to be unknown rather than left out: a missing
// diff would read as "no changes".
//
// The agents that need the user come first, then those working, then the
// finished ones with an open pull request, each in full while there is room;
// every other agent gets a line, and those there is no room for are counted.

const (
	// leadAgentCap is the most one agent takes, in bytes, and leadFullRoom
	// what the agents given in full take together: about ten at their
	// longest. The rest of chat.StatusLeadFacts is for the others' lines.
	leadAgentCap = 950
	leadFullRoom = 10000
	// leadDiffWait is how long the worktrees' diffs are waited for, all
	// together, and leadDiffs how many are read at once, whoever asks.
	leadDiffWait = 3 * time.Second
	leadDiffs    = 4
	// leadListWait is how long listing the machines may take.
	leadListWait = 3 * time.Second
)

// leadRank is where an agent goes in the snapshot.
type leadRank int

const (
	rankNeedsUser leadRank = iota
	rankWorking
	rankOpenPR
	rankRest
)

// leadAgent is one agent of the snapshot.
type leadAgent struct {
	name, title string
	where       string // the pool or computer it runs on; "" for this machine
	state       string
	kind        string // state in a word, for the count
	rank        leadRank
	last        time.Time
	question    string
	chat        chat.Glance
	diff        string
	prs         []leadPR
	openPR      bool
}

// leadPR is a pull request in words: a line of its own, and a few words for
// an agent that gets a single line. short is "" for one not known.
type leadPR struct{ line, short string }

// leadStatusFacts is how project's agents stand now, in at most
// chat.StatusLeadFacts bytes.
func (s *Server) leadStatusFacts(ctx context.Context, project string) string {
	now := time.Now()
	return renderLeadAgents(s.leadAgents(ctx, project, now, measureForStatus), now)
}

// diffReader reads the changes of an agent of this machine, onto its pull
// request's base when given one.
type diffReader func(st agent.Status, onto ...string) (api.AgentChanges, error)

func (s *Server) leadAgents(ctx context.Context, project string, now time.Time, read diffReader) []leadAgent {
	listCtx, cancel := context.WithTimeout(ctx, leadListWait)
	defer cancel()
	statuses, err := s.manager(nil).List(incus.Light(listCtx), project)
	if err != nil {
		// Incus isn't answering: the agents are still known, only not which
		// of their machines run.
		agents, err := s.store.Agents(ctx, project)
		if err != nil {
			return nil
		}
		for _, a := range agents {
			st := agent.Status{Agent: a}
			switch a.Status {
			case state.AgentDestroying:
				continue
			case state.AgentQueued:
				st.State = state.AgentQueued
			case state.AgentCreating:
				st.State = "initializing"
			}
			statuses = append(statuses, st)
		}
	}
	statuses = slices.DeleteFunc(statuses, func(st agent.Status) bool { return st.IsLead() })

	questions := map[string]state.Question{}
	if open, err := s.store.Questions(ctx, project, true); err == nil {
		for _, q := range open {
			if prev, ok := questions[q.Agent]; q.Waiting() && (!ok || q.CreatedAt.After(prev.CreatedAt)) {
				questions[q.Agent] = q
			}
		}
	}
	prs := s.leadPulls(ctx, project)

	out := make([]leadAgent, len(statuses))
	onto := make([][]string, len(statuses))
	for i, st := range statuses {
		info := s.agentInfo(st)
		la := &out[i]
		*la = leadAgent{name: st.Name, title: st.Title, chat: s.chat.Glance(ctx, st.Agent)}
		q, asked := questions[st.Name]
		la.stand(info, asked, now)
		if asked {
			la.question = fmt.Sprintf("Open question (%s, %s): %s", chat.Ago(now, q.CreatedAt), askedOf(q.Status), headWords(q.Text, 240))
		}
		la.last = la.chat.Last
		if p, ok := s.chat.Progress(info.Ref); ok && p.LastProgress.After(la.last) {
			la.last = p.LastProgress
		}
		la.prs, la.openPR, onto[i] = prs.of(st.Agent, now)
		if pool, ok := agent.PoolOf(st.Agent); ok {
			la.where = "in the pool " + pool
			la.diff = "not known here: its worktree is in its pool"
		}
	}
	readDiffs(ctx, statuses, onto, out, read)
	out = append(out, s.leadRemoteAgents(ctx, project, prs, now)...)
	for i := range out {
		if out[i].rank == rankRest && out[i].openPR {
			out[i].rank = rankOpenPR
		}
	}
	slices.SortStableFunc(out, func(a, b leadAgent) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), b.last.Compare(a.last))
	})
	return out
}

func askedOf(status string) string {
	if status == state.QuestionEscalated {
		return "waiting for the user's answer"
	}
	return "waiting for the lead's answer"
}

// stand works out an agent's state from what the app shows of it (agentTone
// is the same reading for a phone's counts).
func (la *leadAgent) stand(a api.Agent, asked bool, now time.Time) {
	set := func(rank leadRank, kind, state string) { la.rank, la.kind, la.state = rank, kind, state }
	idleMachine := a.State == "stopped" || a.State == "paused"
	ended := map[bool]string{true: ", its machine " + a.State}[idleMachine]
	switch {
	case a.State == state.AgentQueued:
		why := cmp.Or(a.Waiting, "waiting for its turn")
		if a.QueuePosition > 0 {
			why = fmt.Sprintf("number %d in the queue, %s", a.QueuePosition, why)
		}
		set(rankWorking, "queued", "queued, not started: "+headWords(why, 160))
	case a.State == "initializing" || a.PoolQueue != nil:
		set(rankWorking, "starting", "starting: its machine is being made")
	case a.State == "incomplete":
		set(rankNeedsUser, "broken", "broken: making it was interrupted")
	case asked:
		set(rankNeedsUser, "waiting on a question", "waiting on a question")
	case a.Chat == api.ChatWaiting:
		set(rankNeedsUser, "waiting on a permission", "waiting on a permission request: "+headWords(cmp.Or(la.chat.Permission, "see its chat"), 160))
	case a.Chat == api.ChatRunning && a.StalledSince != nil:
		set(rankNeedsUser, "stalled", "stalled: its turn is running, but nothing has come of it since "+chat.Ago(now, *a.StalledSince))
	case a.Chat == api.ChatRunning || a.Chat == api.ChatStarting:
		set(rankWorking, "working", "working")
	case a.Chat == api.ChatReady && len(a.Background) > 0:
		set(rankWorking, "working", "waiting on background work it left running: "+headWords(strings.Join(a.Background, "; "), 160))
	case a.Outcome == api.AgentOutcomeResuming && a.State != "paused":
		set(rankWorking, "working", "resuming its turn after AgentBox restarted")
	case a.Outcome == api.AgentOutcomeLimited && a.OutcomeUntil != nil:
		set(rankWorking, "waiting on a usage limit", fmt.Sprintf("waiting on its AI tool's usage limit; it resumes by itself in %s", shortDuration(max(a.OutcomeUntil.Sub(now), time.Minute))))
	case a.Outcome == api.AgentOutcomeLimited:
		set(rankNeedsUser, "waiting on a usage limit", "waiting on its AI tool's usage limit; it won't resume by itself")
	case a.Outcome == api.AgentOutcomeAsking:
		set(rankNeedsUser, "waiting on a question", "ended its turn on a question"+ended)
		la.question = "Open question (waiting for an answer): " + headWords(cmp.Or(a.OutcomeNote, "see its chat"), 240)
	case !idleMachine && (a.Chat == api.ChatError || a.Outcome == api.AgentOutcomeFailed):
		set(rankNeedsUser, "failed", "stopped mid-work on an error: "+headWords(cmp.Or(a.OutcomeNote, "see its chat"), 200))
	case a.State == "missing" && a.Placement == "" && a.Computer == nil:
		set(rankNeedsUser, "broken", "broken: its machine is missing")
	case a.Outcome == api.AgentOutcomeDone:
		set(rankRest, "finished", "finished"+ended)
	case idleMachine:
		set(rankRest, "stopped", a.State)
	case a.Interface == state.InterfaceCLI:
		set(rankRest, "in its terminal", "running in its terminal, where AgentBox can't tell what it is doing")
	default:
		set(rankRest, "idle", "idle")
	}
}

// ---------------------------------------------------------------- the diffs

// statusDiffs keeps a worktree git is slow on from being read again by every
// question: the next one waits, as briefly, on the read that is running.
var statusDiffs singleflight.Group

// statusSlots bounds the reads themselves, not who waits for them: one git
// hangs on keeps its slot until git gives up.
var statusSlots = make(chan struct{}, leadDiffs)

// readForStatus is read once there is a slot for it, while ctx lasts. A
// worktree that is gone, or went meanwhile, is fs.ErrNotExist: measureWith
// calls that no changes.
func readForStatus(ctx context.Context, st agent.Status, onto []string, read diffReader) (api.AgentChanges, error) {
	select {
	case statusSlots <- struct{}{}:
		defer func() { <-statusSlots }()
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		return api.AgentChanges{}, err
	}
	if _, err := os.Stat(st.Worktree); err != nil {
		return api.AgentChanges{}, err
	}
	out, err := read(st, onto...)
	if err == nil && out == (api.AgentChanges{}) {
		_, err = os.Stat(st.Worktree)
	}
	return out, err
}

// measureForStatus reads st's changes: a stopped agent's as last measured
// while nothing moved (stoppedChanges), any other's now.
func measureForStatus(st agent.Status, onto ...string) (api.AgentChanges, error) {
	if machineIdle(st) {
		return stoppedChanges(st.Agent, st.StartedAt, onto...)
	}
	markRan(st.Worktree)
	return measureChanges(st.Agent, onto...)
}

// readDiffs fills in the diffs of this machine's agents, a few at a time,
// and gives up on those that take longer than leadDiffWait.
func readDiffs(ctx context.Context, statuses []agent.Status, onto [][]string, out []leadAgent, read diffReader) {
	ctx, cancel := context.WithTimeout(ctx, leadDiffWait)
	defer cancel()
	var wg sync.WaitGroup
	for i, st := range statuses {
		if out[i].diff != "" {
			continue // a pool's: none here to read
		}
		if st.Worktree == "" || st.BaseCommit == "" {
			out[i].diff = "not known: it has no worktree yet"
			continue
		}
		wg.Go(func() {
			out[i].diff = "not known: it couldn't be read in time"
			// What the diff is measured from is in the key: a restack moves
			// it, and the read before it is no answer.
			key := strings.Join(append([]string{st.Worktree, st.BaseRef, st.BaseCommit}, onto[i]...), "\x00")
			for ctx.Err() == nil {
				got := statusDiffs.DoChan(key, func() (any, error) { return readForStatus(ctx, st, onto[i], read) })
				select {
				case r := <-got:
					switch {
					case errors.Is(r.Err, context.DeadlineExceeded), errors.Is(r.Err, context.Canceled):
						// The question that started the read ran out of time
						// before it got a slot. This one asks again while it
						// has some left.
						continue
					case errors.Is(r.Err, fs.ErrNotExist):
						out[i].diff = "not known: its worktree is missing"
					case r.Err != nil:
						out[i].diff = "not known: git couldn't read its worktree"
					default:
						out[i].diff = diffWords(r.Val.(api.AgentChanges)) + " (read now)"
					}
					return
				case <-ctx.Done():
				}
			}
		})
	}
	wg.Wait()
}

func diffWords(c api.AgentChanges) string {
	if c.Files == 0 && !c.Dirty {
		return "no changes"
	}
	files := "files"
	if c.Files == 1 {
		files = "file"
	}
	out := fmt.Sprintf("%d %s, +%d -%d", c.Files, files, c.Insertions, c.Deletions)
	if c.Dirty {
		out += ", some of it uncommitted"
	}
	return out
}

// ---------------------------------------------------------------- pull requests

// leadPulls is a project's pull requests as last read from GitHub.
type leadPulls struct {
	watches []state.PRWatch
	prs     []api.PullRequest
	at      time.Time // when prs were read; zero when never, or unknown
	old     bool      // they may well have changed since (pullsEntry.old)
}

func (s *Server) leadPulls(ctx context.Context, project string) leadPulls {
	var p leadPulls
	p.watches, _ = s.store.PRWatches(ctx, project)
	// The cache as it is (projectPulls would refresh it), for the repository
	// the project has now.
	proj, err := s.store.Project(ctx, project)
	if err != nil {
		return p
	}
	r, err := s.remoteOf(ctx, proj)
	if err != nil {
		return p
	}
	e, _ := s.pulls.state(r.Repo.String())
	p.prs = e.prs
	if !e.listErr.failed() || !e.listedAt.IsZero() {
		p.at = e.readAt()
		p.old = e.old(s.pulls.now())
	}
	return p
}

// age is how old prs are.
func (p leadPulls) age(now time.Time) string {
	if p.at.IsZero() {
		return "an earlier read, the last one failed"
	}
	return chat.Ago(now, p.at)
}

// of is a's pull requests in words, open ones first: those the watch follows
// for it, and otherwise the one from its branch. open says one is, and onto
// is the branch the first would merge into.
func (p leadPulls) of(a state.Agent, now time.Time) (lines []leadPR, open bool, onto []string) {
	type known struct {
		pr  api.PullRequest
		age string
		old bool
	}
	var watched []known
	for _, w := range p.watches {
		if w.Agent != a.Name || (w.AgentID != "" && a.ID != "" && w.AgentID != a.ID) {
			continue
		}
		pr := api.PullRequest{Number: w.Number, State: "open"}
		if i := slices.IndexFunc(p.prs, func(pr api.PullRequest) bool { return pr.Number == w.Number }); i >= 0 {
			pr = p.prs[i]
		}
		if pr.State == "closed" && p.at.Before(w.UpdatedAt) {
			pr.State = "open" // reopened; a merge can't be
		}
		age, old := p.age(now), p.old || p.at.IsZero()
		if pr.State == "open" {
			open, age, old = true, chat.Ago(now, w.UpdatedAt), now.Sub(w.UpdatedAt) >= lastOld
			pr.Checks, pr.Review, pr.Conflict = w.Checks, w.Review, w.Conflict
		}
		watched = append(watched, known{pr, age, old})
	}
	if len(watched) > 0 {
		// The watch goes by number, and keeps a merged one until its next look.
		slices.SortStableFunc(watched, func(a, b known) int {
			switch aOpen, bOpen := a.pr.State == "open", b.pr.State == "open"; {
			case aOpen == bOpen:
				return 0
			case aOpen:
				return -1
			}
			return 1
		})
		for _, k := range watched {
			lines = append(lines, prWords(k.pr, true, k.age, k.old))
		}
		return lines, open, prBase(&watched[0].pr)
	}
	var found *api.PullRequest
	for i := range p.prs {
		if pr := &p.prs[i]; a.Branch != "" && !pr.Fork && pr.HeadBranch == a.Branch && laterPR(pr, found) {
			found = pr
		}
	}
	switch {
	case found != nil:
		return []leadPR{prWords(*found, false, p.age(now), p.old || p.at.IsZero())}, found.State == "open", prBase(found)
	case p.at.IsZero():
		return []leadPR{{line: "Pull request: not known, GitHub's list couldn't be read or hasn't been yet"}}, false, nil
	}
	return nil, false, nil
}

// prWords is a pull request in a line. watched says its review and conflict
// were read; the list it comes from otherwise has only its checks. old has its
// short form say its age too, but for a merge, which stands.
func prWords(pr api.PullRequest, watched bool, age string, old bool) leadPR {
	out := fmt.Sprintf("Pull request #%d", pr.Number)
	if pr.Title != "" {
		out += fmt.Sprintf(" %q", headWords(pr.Title, 80))
	}
	st := pr.State
	if pr.Draft && st == "open" {
		st = "open as a draft"
	}
	short := fmt.Sprintf("pull request #%d %s", pr.Number, st)
	out += ": " + st
	if pr.State == "open" {
		standing := prStanding(pr.Checks, pr.Review, pr.Conflict)
		short, out = short+", "+standing, out+", "+standing
		if !watched && !pr.Watched {
			out += ", review and conflicts not known"
		}
	}
	if old && pr.State != "merged" {
		short += " (as of " + age + ")"
	}
	return leadPR{out + " (as of " + age + ")", short}
}

// ---------------------------------------------------------------- other computers

// leadRemoteAgents are project's agents on other computers, from what each
// last listed or sent; nothing is asked of them now.
func (s *Server) leadRemoteAgents(ctx context.Context, project string, prs leadPulls, now time.Time) []leadAgent {
	var out []leadAgent
	listed, listedAt := map[string]int{}, map[string]time.Time{}
	removed := s.removedAgents(ctx, project)
	for _, m := range s.mountMachines(ctx, project) {
		s.mounts.mu.Lock()
		var l mountList
		if held := s.mounts.lists[mountKey(m.ID, project)]; held != nil {
			l = *held
		}
		s.mounts.mu.Unlock()
		questions := map[string]api.Question{}
		for _, raw := range l.questions {
			var q api.Question
			if json.Unmarshal(raw, &q) == nil && (q.Status == state.QuestionPending || q.Status == state.QuestionEscalated) {
				questions[q.Agent] = q
			}
		}
		fleet := map[string]api.FleetAgent{}
		for _, raw := range l.fleet {
			var f api.FleetAgent
			if json.Unmarshal(raw, &f) == nil {
				fleet[f.Name] = f
			}
		}
		for _, a := range l.agents {
			key := remoteKey(connectOriginPrefix+m.ID, strings.TrimSuffix(a.Name, mountSep+m.ID))
			if _, gone := removed[key]; gone {
				continue
			}
			la := leadAgent{name: a.Name, title: a.Title, where: s.onComputer(m.ID, m.Name) + ", as it last said " + chat.Ago(now, l.at)}
			q, asked := questions[a.Name]
			la.stand(a, asked, now)
			if asked {
				la.question = fmt.Sprintf("Open question (%s, %s): %s", chat.Ago(now, q.CreatedAt), askedOf(q.Status), headWords(q.Question, 240))
			}
			la.diff = "not known here: its worktree is on that computer"
			if f, ok := fleet[a.Name]; ok {
				if f.LastActive != nil {
					la.last = *f.LastActive
				}
				if f.Changes.Files > 0 {
					la.diff = diffWords(f.Changes) + " (as that computer said " + chat.Ago(now, l.fleetAt) + ")"
				}
				if f.PR != nil {
					la.prs, la.openPR = []leadPR{prWords(*f.PR, false, chat.Ago(now, l.pullsAt), l.pullsStale || now.Sub(l.pullsAt) >= lastOld)}, f.PR.State == "open"
				}
			}
			if la.prs == nil {
				la.prs, la.openPR, _ = prs.of(state.Agent{Name: a.Name, Branch: a.Branch}, now)
			}
			listed[key], listedAt[key] = len(out), l.at
			out = append(out, la)
		}
	}
	rows, _ := s.store.RemoteAgents(ctx, project)
	for _, r := range rows {
		if !remoteIsAgent(r) {
			continue // a create that failed there: no agent came of it
		}
		key := remoteKey(r.MachineID, r.Agent)
		said := chat.Glance{Said: r.Summary, SaidAt: r.UpdatedAt}
		if i, ok := listed[key]; ok {
			out[i].chat = said
			if r.UpdatedAt.After(out[i].last) {
				out[i].last = r.UpdatedAt
			}
			if r.UpdatedAt.After(listedAt[key]) {
				out[i].remoteStand(r.Status) // newer than what was listed
				out[i].question = ""
			}
			continue
		}
		if _, gone := removed[key]; gone || r.Status == state.RemoteRetired {
			continue
		}
		la := leadAgent{
			name: r.Agent, title: r.Title, last: r.UpdatedAt, chat: said,
			where: s.onComputer(strings.TrimPrefix(r.MachineID, connectOriginPrefix), r.MachineName) + ", as it last said " + chat.Ago(now, r.UpdatedAt),
			diff:  "not known here: its worktree is on that computer",
		}
		la.remoteStand(r.Status)
		la.prs, la.openPR, _ = prs.of(state.Agent{Name: r.Agent + mountSep + r.MachineID, Branch: r.Branch}, now)
		if r.PRURL != "" && (len(la.prs) == 0 || la.prs[0].short == "") {
			said := "ull request " + r.PRURL + ", its state not known here"
			la.prs = []leadPR{{"P" + said, "p" + said}}
		}
		out = append(out, la)
	}
	return out
}

// remoteStand is stand for an agent on another computer, from the status its
// last notice gave.
func (la *leadAgent) remoteStand(status string) {
	switch status {
	case state.RemoteCreating:
		la.rank, la.kind, la.state = rankWorking, "starting", "starting"
	case state.RemoteWorking:
		la.rank, la.kind, la.state = rankWorking, "working", "working"
	case state.RemoteAsking:
		la.rank, la.kind, la.state = rankNeedsUser, "waiting on a question", "waiting on a question"
	case state.RemoteFailed:
		la.rank, la.kind, la.state = rankNeedsUser, "failed", "stopped mid-work on an error"
	case state.RemoteRetired:
		la.rank, la.kind, la.state = rankRest, "retired", "retired"
	default:
		la.rank, la.kind, la.state = rankRest, "finished", "finished"
	}
}

func (s *Server) onComputer(id, name string) string {
	where := "on the computer " + cmp.Or(name, id)
	if s.mountWasDown(id) {
		where += ", which can't be reached now"
	}
	return where
}

// ---------------------------------------------------------------- the words

// label is an agent's title and name.
func (la leadAgent) label() string {
	if la.title == "" {
		return la.name
	}
	return fmt.Sprintf("%q (%s)", headWords(la.title, 100), la.name)
}

// full is an agent in full, what matters most first, so that a cut takes the
// end of what it said.
func (la leadAgent) full(now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- %s: %s", la.label(), la.state)
	if la.where != "" {
		fmt.Fprintf(&b, "; it runs %s", la.where)
	}
	if !la.last.IsZero() {
		fmt.Fprintf(&b, "; last did something %s", chat.Ago(now, la.last))
	}
	b.WriteString("\n")
	line := func(s string) {
		if s != "" {
			b.WriteString("  " + s + "\n")
		}
	}
	line(la.question)
	for i, pr := range la.prs {
		if i == 2 {
			line(fmt.Sprintf("(%d more pull requests)", len(la.prs)-i))
			break
		}
		line(pr.line)
	}
	line("Diff: " + la.diff)
	if la.chat.Doing != "" {
		line(fmt.Sprintf("Doing now (started %s): %s", chat.Ago(now, la.chat.DoingAt), headWords(la.chat.Doing, 140)))
	}
	if la.chat.Step != "" && la.rank == rankWorking {
		line("On its todo list: " + headWords(la.chat.Step, 120))
	}
	if la.chat.Said != "" {
		line(fmt.Sprintf("Said last (%s): %s", chat.Ago(now, la.chat.SaidAt), headWords(la.chat.Said, 280)))
	}
	return cutBytes(b.String(), leadAgentCap)
}

// brief is an agent in a line.
func (la leadAgent) brief(now time.Time) string {
	out := "- " + la.label() + ": " + headWords(la.state, 60)
	if !la.last.IsZero() {
		out += ", " + chat.Ago(now, la.last)
	}
	if len(la.prs) > 0 && la.prs[0].short != "" {
		out += "; " + la.prs[0].short
	}
	return cutBytes(out+"\n", 260)
}

// cutBytes keeps s to max bytes, ending on a whole line's break.
func cutBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	i := max - len("…\n")
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "…\n"
}

// renderLeadAgents puts the agents, in their order, in chat.StatusLeadFacts
// bytes: in full while leadFullRoom lasts, then a line each, then a count.
func renderLeadAgents(agents []leadAgent, now time.Time) string {
	if len(agents) == 0 {
		return "The project has no agents now."
	}
	ranks := map[leadRank]int{}
	for _, la := range agents {
		ranks[la.rank]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d agents, read now: %d need the user or the lead, %d working or about to, %d finished or idle with an open pull request, %d others.\n",
		len(agents), ranks[rankNeedsUser], ranks[rankWorking], ranks[rankOpenPR], ranks[rankRest])

	titles := map[leadRank]string{
		rankNeedsUser: "Need the user, or an answer from the lead", rankWorking: "Working, or about to", rankOpenPR: "Finished or idle, with an open pull request",
	}
	at, shown := leadRank(-1), 0
	for _, la := range agents {
		if la.rank == rankRest {
			break
		}
		entry := la.full(now)
		if la.rank != at {
			entry = "\n### " + titles[la.rank] + "\n" + entry
		}
		if b.Len()+len(entry) > leadFullRoom {
			break
		}
		at = la.rank
		b.WriteString(entry)
		shown++
	}
	rest := agents[shown:]
	if len(rest) == 0 {
		return b.String()
	}
	b.WriteString("\n### The others, in short\n")
	const countRoom = 300 // for the count of those that don't fit
	for len(rest) > 0 {
		line := rest[0].brief(now)
		if b.Len()+len(line) > chat.StatusLeadFacts-countRoom {
			break
		}
		b.WriteString(line)
		rest = rest[1:]
	}
	if len(rest) > 0 {
		kinds := map[string]int{}
		var order []string
		for _, la := range rest {
			if kinds[la.kind]++; kinds[la.kind] == 1 {
				order = append(order, la.kind)
			}
		}
		for i, k := range order {
			order[i] = fmt.Sprintf("%d %s", kinds[k], k)
		}
		b.WriteString(cutBytes(fmt.Sprintf("And %d more, not listed here: %s.\n", len(rest), strings.Join(order, ", ")), countRoom))
	}
	return b.String()
}
