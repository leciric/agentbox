package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// The agent queue. A project runs at most so many agents at once
// (state.EffectiveMaxRunning: its own number, else the installation's, 2 by
// default). A create beyond that, from anyone — the API, the command line,
// the app, the project's chat — gets its agent's record, name, title and
// branch at once, but no machine: it waits, "Queued #N", and the daemon
// starts it, the way the create would have, once one of the running ones
// finishes, stops, or waits for review. It is a count, not a memory gate:
// memory is package pressure's, which holds back heavy commands, never agents.
//
// A queued or new agent whose task names files a running agent of the project
// is changing waits behind that agent too, unless the create said
// IgnoreOverlap: two agents editing one file make a conflict for whoever
// merges second.
//
// All of it is off unless Settings → Agents running at once turns it on
// (state.SettingAgentQueue, queueOn): with it off a create starts at once,
// whatever the number says, anything still queued from when it was on starts
// on the queue's next look, and no overlap is scanned for.
//
// The queue is looked at when anything might have made room — an agent's turn
// ended, it stopped or was destroyed, its work was reviewed, a create finished,
// the number changed — and on a timer besides.

// queueInterval is how often the queue is looked at when nothing else asked.
const queueInterval = 30 * time.Second

// queuedRequest is what a queued agent is started from: the create request as
// it was made, and whether the project's chat made it, which the chat is still
// waiting to hear about.
type queuedRequest struct {
	Request api.CreateAgentRequest `json:"request"`
	ByLead  bool                   `json:"byLead,omitempty"`
	// Placed is the request's PlaceNotice, which its own JSON leaves out.
	Placed string `json:"placed,omitempty"`
	// Continues is the request's, which nothing sent may set.
	Continues *api.UntrustedPull `json:"continues,omitempty"`
}

// runQueue is the queue's state that lives only as long as the daemon.
type runQueue struct {
	// admit is held while the queue is looked at and while a create decides
	// whether it queues, so two of them never both take the last place.
	admit sync.Mutex
	kick  chan struct{}

	mu sync.Mutex
	// starting counts, by project, the creates started and not finished:
	// each holds a place before its agent's machine is running.
	starting map[string]int
	// waiting is each queued agent's place and why it waits, by ref.
	waiting map[string]queueWait
	// overlaps are, by ref, the other agents that changed some of the same
	// files (overlapScan).
	overlaps map[string][]api.FileOverlap
	// told is, by pair of refs, the files the project's chat was last told
	// both changed, so it hears of each new overlap once.
	told map[string]string
}

type queueWait struct {
	position int
	why      string
}

func newRunQueue() runQueue {
	return runQueue{
		kick:     make(chan struct{}, 1),
		starting: map[string]int{},
		waiting:  map[string]queueWait{},
		overlaps: map[string][]api.FileOverlap{},
		told:     map[string]string{},
	}
}

// queueOn reports whether the agent queue and the overlap check are turned
// on; off when the setting can't be read, which is what it was before.
func (s *Server) queueOn(ctx context.Context) bool {
	on, err := s.store.Flag(ctx, state.SettingAgentQueue)
	return err == nil && on
}

// forgetOverlaps drops what overlapScan found for project's agents, or every
// project's for "".
func (s *Server) forgetOverlaps(project string) {
	s.queue.mu.Lock()
	for ref := range s.queue.overlaps {
		if project == "" || strings.HasPrefix(ref, project+"/") {
			delete(s.queue.overlaps, ref)
		}
	}
	for key := range s.queue.told {
		if project == "" || strings.HasPrefix(key, project+"/") {
			delete(s.queue.told, key)
		}
	}
	s.queue.mu.Unlock()
}

// kickQueue asks the queue loop to look at the queue now, without waiting for
// it: asks made while it's busy fold into one.
func (s *Server) kickQueue() {
	select {
	case s.queue.kick <- struct{}{}:
	default:
	}
}

// runAgentQueue is the queue's loop: it starts queued agents when kicked and
// on a timer, which first starts whatever an earlier release left queued.
func (s *Server) runAgentQueue(ctx context.Context) {
	ticker := time.NewTicker(queueInterval)
	defer ticker.Stop()
	for {
		s.admitQueued(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.queue.kick:
		}
	}
}

// startingIn changes how many creates hold a place in project, by delta.
func (s *Server) startingIn(project string, delta int) {
	s.queue.mu.Lock()
	defer s.queue.mu.Unlock()
	s.queue.starting[project] += delta
	if s.queue.starting[project] <= 0 {
		delete(s.queue.starting, project)
	}
}

// holdsPlace reports whether st counts against its project's number: a
// worker whose machine is up (running, or paused by the disk guard, which
// resumes it), or can't be told to be down, and that hasn't finished and is waiting for review. An agent
// being created is counted by its create instead (runQueue.starting).
func (s *Server) holdsPlace(ctx context.Context, st agent.Status) bool {
	if st.IsLead() || st.Status != state.AgentReady {
		return false
	}
	if st.State != "running" && st.State != "paused" && !st.Unreachable {
		return false
	}
	_, finished := s.finishOf(ctx, st.Agent)
	return !finished
}

// projectLoad is what a project runs now: how many places are taken, and the
// agents taking them.
type projectLoad struct {
	max int
	// gates is whether the queue is on: a running agent's files hold back
	// a task that names them.
	gates   bool
	taken   int
	running []agent.Status
}

func (s *Server) loadOf(ctx context.Context, project string) (projectLoad, error) {
	max, err := s.store.EffectiveMaxRunning(ctx, project)
	if err != nil {
		return projectLoad{}, err
	}
	statuses, err := s.manager(nil).List(ctx, project)
	if err != nil {
		return projectLoad{}, err
	}
	l := projectLoad{max: max}
	if l.gates = s.queueOn(ctx); !l.gates {
		// Off: no number holds anything back, nor any file.
		l.max = math.MaxInt
	}
	for _, st := range statuses {
		if s.holdsPlace(ctx, st) {
			l.running = append(l.running, st)
		}
	}
	s.queue.mu.Lock()
	l.taken = len(l.running) + s.queue.starting[project]
	s.queue.mu.Unlock()
	return l, nil
}

// blockedBy is the first running agent changing files task names, with
// those files, or "" for none.
func blockedBy(task string, running []agent.Status) (string, []string) {
	paths := taskPaths(task)
	if len(paths) == 0 {
		return "", nil
	}
	for _, st := range running {
		changed, err := gitrepo.ChangedPaths(st.Worktree, st.BaseCommit)
		if err != nil {
			continue
		}
		if files := pathsMatching(paths, changed); len(files) > 0 {
			return st.Name, files
		}
	}
	return "", nil
}

// admitQueued starts the queued agents that have room, in each project's
// order, and records why the others wait.
func (s *Server) admitQueued(ctx context.Context) {
	s.queue.admit.Lock()
	defer s.queue.admit.Unlock()
	if s.admitLocked(ctx) {
		s.refreshAgents(ctx)
	}
}

// admitLocked is admitQueued's work, with runQueue.admit held. It reports
// whether anything changed that the app shows.
func (s *Server) admitLocked(ctx context.Context) bool {
	queue, err := s.store.Queue(ctx, "")
	if err != nil {
		s.logf("agent queue: %v", err)
		return false
	}
	waiting := map[string]queueWait{}
	loads := map[string]*projectLoad{}
	for _, q := range queue {
		l, ok := loads[q.Project]
		if !ok {
			got, err := s.loadOf(ctx, q.Project)
			if err != nil {
				s.logf("agent queue: %s: %v", q.Project, err)
				got = projectLoad{max: 0, taken: 1} // nothing starts while it can't be read
			}
			l = &got
			loads[q.Project] = l
		}
		position := len(waitingIn(waiting, q.Project)) + 1
		if l.taken >= l.max {
			waiting[q.Ref()] = queueWait{position, fmt.Sprintf("%d of %d agents running", l.taken, l.max)}
			continue
		}
		var req queuedRequest
		if err := json.Unmarshal(q.Request, &req); err != nil {
			s.logf("agent queue: %s: reading its request: %v", q.Ref(), err)
			waiting[q.Ref()] = queueWait{position, "its request can't be read"}
			continue
		}
		if l.gates && !req.Request.IgnoreOverlap {
			if who, files := blockedBy(req.Request.Task, l.running); who != "" {
				waiting[q.Ref()] = queueWait{position, fmt.Sprintf("waits for %s, which is changing %s", who, fileList(files, 3))}
				continue
			}
		}
		if err := s.startQueuedAgent(ctx, q, req); err != nil {
			s.logf("agent queue: starting %s: %v", q.Ref(), err)
			waiting[q.Ref()] = queueWait{position, "it couldn't be started: " + err.Error()}
			continue
		}
		l.taken++
	}
	s.queue.mu.Lock()
	changed := !mapsEqual(s.queue.waiting, waiting)
	s.queue.waiting = waiting
	s.queue.mu.Unlock()
	return changed || len(queue) != len(waiting)
}

func waitingIn(waiting map[string]queueWait, project string) []string {
	var out []string
	for ref := range waiting {
		if strings.HasPrefix(ref, project+"/") {
			out = append(out, ref)
		}
	}
	return out
}

func mapsEqual(a, b map[string]queueWait) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// startQueuedAgent starts the job that makes a queued agent, and tells the
// project's chat, in one line, that it's on its way.
func (s *Server) startQueuedAgent(ctx context.Context, q state.QueuedAgent, req queuedRequest) error {
	a, err := s.store.Agent(ctx, q.Project, q.Name)
	if err != nil {
		return err
	}
	req.Request.PlaceNotice = req.Placed
	req.Request.Continues = req.Continues
	create := s.createJob(req.Request, req.ByLead, q.Name)
	s.startingIn(q.Project, 1)
	if _, err := s.jobs.start("create", q.Project, func(ctx context.Context, log io.Writer) (any, error) {
		defer func() {
			s.startingIn(q.Project, -1)
			s.kickQueue()
		}()
		s.logf("agent queue: starting %s", q.Ref())
		out, err := create(ctx, log)
		if err != nil {
			// Failing before it left the queue — its tool isn't logged in,
			// the base image went — would fail again every time it was
			// tried, so it goes the way a failed create leaves nothing
			// behind; failing after, the create has removed it.
			if cur, getErr := s.store.Agent(ctx, q.Project, q.Name); getErr == nil && cur.Status == state.AgentQueued {
				_ = s.store.RemoveAgent(context.WithoutCancel(ctx), q.Project, q.Name)
			}
		}
		return out, err
	}); err != nil {
		s.startingIn(q.Project, -1)
		return err
	}
	if req.ByLead {
		s.tellOwner(ctx, a, fmt.Sprintf("Queued agent %s%s is starting: there is room for it now.", q.Name, withTitle(a.Title)), false)
	}
	return nil
}

func withTitle(title string) string {
	if title == "" {
		return ""
	}
	return fmt.Sprintf(" (%q)", title)
}

// createOrQueue starts the job that makes the agent req asks for, or, when its
// project already runs as many agents as it may, when others are queued ahead
// of it, or when its task names files a running agent is changing, queues it.
func (s *Server) createOrQueue(ctx context.Context, req api.CreateAgentRequest, byLead bool) (api.Job, error) {
	s.queue.admit.Lock()
	defer s.queue.admit.Unlock()
	// Whatever has room starts first: a place that came free a moment ago is
	// the next queued agent's, not this one's.
	changed := s.admitLocked(ctx)
	l, err := s.loadOf(ctx, req.Project)
	if err != nil {
		return api.Job{}, err
	}
	why := ""
	queued, err := s.store.Queue(ctx, req.Project)
	if err != nil {
		return api.Job{}, err
	}
	switch {
	case l.taken >= l.max:
		why = fmt.Sprintf("%d of %d agents running", l.taken, l.max)
	case l.gates && len(queued) > 0 && !s.allBlockedByFiles(queued):
		why = "others are queued ahead of it"
	case l.gates && !req.IgnoreOverlap:
		if who, files := blockedBy(req.Task, l.running); who != "" {
			why = fmt.Sprintf("waits for %s, which is changing %s", who, fileList(files, 3))
		}
	}
	if why == "" {
		if changed {
			s.refreshAgents(ctx)
		}
		s.startingIn(req.Project, 1)
		create := s.createJob(req, byLead, "")
		j, err := s.launchJob("create", req.Project, func(ctx context.Context, log io.Writer) (any, error) {
			defer func() {
				s.startingIn(req.Project, -1)
				s.kickQueue()
			}()
			return create(ctx, log)
		})
		if err != nil {
			s.startingIn(req.Project, -1)
			s.releaseShareSlot(req.ShareHold)
		}
		return j, err
	}
	// A paired AgentBox's slot isn't held while the agent waits: the hold
	// never outlives a request (it isn't saved with the queued one).
	s.releaseShareSlot(req.ShareHold)
	return s.enqueueAgent(ctx, req, byLead, why)
}

// allBlockedByFiles reports whether every one of queued waits only for a
// running agent's files, so a new agent with room may go past them.
func (s *Server) allBlockedByFiles(queued []state.QueuedAgent) bool {
	s.queue.mu.Lock()
	defer s.queue.mu.Unlock()
	for _, q := range queued {
		if !strings.HasPrefix(s.queue.waiting[q.Ref()].why, "waits for ") {
			return false
		}
	}
	return true
}

// enqueueAgent queues the agent req asks for, and answers with a job that has
// already done so, so every caller waits for a queued agent the way it waits
// for any other: the job's result is the agent, in state "queued".
func (s *Server) enqueueAgent(ctx context.Context, req api.CreateAgentRequest, byLead bool, why string) (api.Job, error) {
	request, err := json.Marshal(queuedRequest{Request: req, ByLead: byLead, Placed: req.PlaceNotice, Continues: req.Continues})
	if err != nil {
		return api.Job{}, err
	}
	var connectors []string
	if req.Connectors != nil {
		connectors = append([]string{}, *req.Connectors...)
	}
	a, err := s.manager(nil).Enqueue(ctx, req.Project, agent.CreateOptions{
		Name:             req.Name,
		Branch:           req.Branch,
		Title:            req.Title,
		AI:               req.AI,
		Interface:        req.Interface,
		Autonomous:       req.Autonomous == nil || *req.Autonomous,
		Model:            req.Model,
		Effort:           req.Effort,
		From:             req.From,
		ClaudeAccount:    req.ClaudeAccount,
		CodexAccount:     req.CodexAccount,
		OpenCodeAccounts: req.OpenCodeAccounts,
		CursorAccount:    req.CursorAccount,
		GitHubAccount:    req.GitHubAccount,
		FinishNotice:     req.FinishNotice,
		Connectors:       connectors,
		Task:             strings.TrimSpace(req.Task),
	}, request)
	if err != nil {
		return api.Job{}, err
	}
	s.captureEvent(ctx, a.Project, a.Name, "agent_queued", map[string]any{"title": a.Title, "task": strings.TrimSpace(req.Task), "branch": a.Branch, "why": why}, "")
	s.logf("agent queue: %s queued: %s", a.Ref(), why)
	// Its place in line, for the answer below and the sidebar.
	s.admitLocked(ctx)
	s.refreshAgents(ctx)
	info, err := s.describe(ctx, a)
	if err != nil {
		return api.Job{}, err
	}
	j, err := s.jobs.start("queue", req.Project, func(_ context.Context, log io.Writer) (any, error) {
		_, _ = fmt.Fprintln(log, placedLine(req))
		return info, nil
	})
	if err != nil {
		return api.Job{}, err
	}
	// It has nothing left to do: answer with it done, and the queued agent in
	// its result, so a caller can say where in line it is without asking.
	return j.follow(ctx, 0, func(string) error { return nil })
}

// queueInfo fills in a's place in the queue and why it waits, and the files
// it shares with other agents.
func (s *Server) queueInfo(info *api.Agent) {
	s.queue.mu.Lock()
	defer s.queue.mu.Unlock()
	if w, ok := s.queue.waiting[info.Ref]; ok && info.State == state.AgentQueued {
		info.QueuePosition, info.Waiting = w.position, w.why
	}
	info.Overlaps = s.queue.overlaps[info.Ref]
}

// queuedAgent is POST /v1/agents/{project}/{agent}/queue: it changes a queued
// agent, today only to let it start despite overlapping files.
func (s *Server) queuedAgent(w http.ResponseWriter, r *http.Request) error {
	var req api.QueuedAgentRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	return s.setIgnoreOverlap(w, r, r.PathValue("project"), r.PathValue("agent"), req.IgnoreOverlap)
}

func (s *Server) setIgnoreOverlap(w http.ResponseWriter, r *http.Request, project, name string, ignore bool) error {
	ctx := r.Context()
	raw, err := s.store.QueuedRequest(ctx, project, name)
	if err != nil {
		return err
	}
	var q queuedRequest
	if err := json.Unmarshal(raw, &q); err != nil {
		return fmt.Errorf("reading %s/%s's request: %w", project, name, err)
	}
	q.Request.IgnoreOverlap = ignore
	raw, err = json.Marshal(q)
	if err != nil {
		return err
	}
	if err := s.store.SetQueuedRequest(ctx, project, name, raw); err != nil {
		return err
	}
	s.admitQueued(ctx)
	a, err := s.store.Agent(ctx, project, name)
	if err != nil {
		return err
	}
	info, err := s.describe(ctx, a)
	if errors.Is(err, state.ErrNotFound) {
		return writeJSON(w, http.StatusOK, api.Agent{Ref: a.Ref(), Project: project, Name: name})
	}
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

// The paths a task names: words with a slash in them, or that end in a file
// extension, as a person or the lead writes them — `internal/x.go`,
// desktop/src/, README.md, x.go:42.
var (
	pathWord   = regexp.MustCompile("[^\\s`'\"()\\[\\]{}<>,;]+")
	pathExt    = regexp.MustCompile(`^[A-Za-z0-9_.@+-]+\.[A-Za-z][A-Za-z0-9]{0,7}$`)
	lineSuffix = regexp.MustCompile(`(:\d+)+$`)
	notAPath   = map[string]bool{"e.g": true, "i.e": true, "etc": true, "vs": true, "and/or": true}
)

// taskPaths are the paths task names, each once.
func taskPaths(task string) []string {
	var out []string
	seen := map[string]bool{}
	for _, word := range pathWord.FindAllString(task, -1) {
		word = strings.TrimRight(word, ".:!?*")
		word = lineSuffix.ReplaceAllString(word, "")
		word = strings.TrimPrefix(strings.TrimPrefix(word, "./"), "/")
		if word == "" || strings.Contains(word, "://") || strings.ContainsAny(word, "$@=") || notAPath[strings.ToLower(word)] {
			continue
		}
		if !strings.Contains(strings.TrimSuffix(word, "/"), "/") && !pathExt.MatchString(word) {
			continue
		}
		if !strings.ContainsFunc(word, func(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }) {
			continue // 1.2, 3/4
		}
		if !seen[word] {
			seen[word] = true
			out = append(out, word)
		}
	}
	return out
}

// pathsMatching is the files of changed that one of paths names: the file
// itself, a directory it is in, or, for a path with no directory, a file of
// that name anywhere.
func pathsMatching(paths, changed []string) []string {
	var out []string
	for _, file := range changed {
		for _, p := range paths {
			dir := strings.TrimSuffix(p, "/")
			if file == p || strings.HasPrefix(file, dir+"/") || strings.HasSuffix(file, "/"+p) {
				out = append(out, file)
				break
			}
		}
	}
	return out
}

// fileList names files, at most n of them and how many more.
func fileList(files []string, n int) string {
	if len(files) <= n {
		return strings.Join(files, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(files[:n], ", "), len(files)-n)
}

// overlapScan looks at which live agents of project changed the same files,
// each since its own start commit, records it for both agents, and tells the
// project's chat of each overlap, or file, it hasn't heard of. It is cheap —
// two git calls an agent — and runs when an agent's turn ends.
func (s *Server) overlapScan(ctx context.Context, project string) {
	if !s.queueOn(ctx) {
		return
	}
	agents, err := s.store.Agents(ctx, project)
	if err != nil {
		return
	}
	type changes struct {
		a     state.Agent
		files []string
	}
	var all []changes
	for _, a := range agents {
		if a.IsLead() || a.Status != state.AgentReady || a.BaseCommit == "" {
			continue
		}
		files, err := gitrepo.ChangedPaths(a.Worktree, a.BaseCommit)
		if err != nil || len(files) == 0 {
			continue
		}
		all = append(all, changes{a, files})
	}
	found := map[string][]api.FileOverlap{}
	type pair struct {
		a, b  state.Agent
		files []string
	}
	var pairs []pair
	for i := range all {
		for j := i + 1; j < len(all); j++ {
			shared := intersect(all[i].files, all[j].files)
			if len(shared) == 0 {
				continue
			}
			x, y := all[i].a, all[j].a
			found[x.Ref()] = append(found[x.Ref()], api.FileOverlap{Agent: y.Name, Files: shared})
			found[y.Ref()] = append(found[y.Ref()], api.FileOverlap{Agent: x.Name, Files: shared})
			pairs = append(pairs, pair{x, y, shared})
		}
	}
	var tell []string
	s.queue.mu.Lock()
	for ref := range s.queue.overlaps {
		if strings.HasPrefix(ref, project+"/") {
			delete(s.queue.overlaps, ref)
		}
	}
	for ref, o := range found {
		s.queue.overlaps[ref] = o
	}
	live := map[string]bool{}
	for _, p := range pairs {
		key := p.a.Ref() + "|" + p.b.Ref()
		live[key] = true
		was := s.queue.told[key]
		now := strings.Join(p.files, "\n")
		if was == now || containsAll(strings.Split(was, "\n"), p.files) {
			continue
		}
		s.queue.told[key] = now
		tell = append(tell, fmt.Sprintf("%s%s and %s%s both changed %s.", p.a.Name, withTitle(p.a.Title), p.b.Name, withTitle(p.b.Title), fileList(p.files, 8)))
	}
	for key := range s.queue.told {
		if strings.HasPrefix(key, project+"/") && !live[key] {
			delete(s.queue.told, key)
		}
	}
	s.queue.mu.Unlock()
	if len(tell) > 0 {
		s.tellLead(ctx, project, "File overlap: "+strings.Join(tell, " ")+
			" Whoever merges second will have a conflict to resolve: consider telling one of them to leave those files alone, or to wait for the other's pull request.", false)
	}
	s.refreshAgents(ctx)
}

func intersect(a, b []string) []string {
	var out []string
	for _, f := range a {
		if _, ok := slices.BinarySearch(b, f); ok {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

func containsAll(have, want []string) bool {
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

// startQueuedNow starts queued agent a at once, whatever its project runs and
// whatever files it waits on.
func (s *Server) startQueuedNow(ctx context.Context, a state.Agent) error {
	s.queue.admit.Lock()
	defer s.queue.admit.Unlock()
	raw, err := s.store.QueuedRequest(ctx, a.Project, a.Name)
	if err != nil {
		return err
	}
	var req queuedRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return fmt.Errorf("reading %s's request: %w", a.Ref(), err)
	}
	if err := s.startQueuedAgent(ctx, state.QueuedAgent{Project: a.Project, Name: a.Name, Request: raw}, req); err != nil {
		return err
	}
	s.admitLocked(ctx)
	return nil
}
