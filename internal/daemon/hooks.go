package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connectors"
	"agentbox/internal/hooks"
	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// Agent lifecycle hooks: the project's lead asks for a call to one of the
// project's connectors' tools before each agent is created (before_create:
// open a ticket) or after it is retired (after_retire: close it), with
// arguments rendered from the agent's facts (internal/hooks).
//
// before_create runs inside the create job, once the agent's name and branch
// are chosen and before anything is made for it (agent.CreateOptions
// .BeforeCreate), so every way of making an agent — the lead's create_agent
// and fan_out, the app, the command line, a schedule — runs them. after_retire
// runs from agentRetired, which every retiring that stops or destroys an
// agent goes through, in the background: nothing waits on it. Its runs are
// claimed first (hook_runs, pending), so a daemon that stops before making
// them leaves them for the next one to make when it starts.
//
// A failed hook is recorded, shown on the agent (an AgentHookFailed event)
// and told to the lead in a line; the agent carries on. Only a before_create
// hook marked required refuses the create, with its error.
//
// Each before_create run is kept per agent (hook_runs), and is what that
// agent's after_retire hooks read as before.<hook>.
//
// The agent's creator may give its hooks variables (CreateAgentRequest
// .HookVars, kept on the agent), read as {{vars.<name>}} in both events. A
// hook's When tests one of them, so a before_create hook that makes a board
// card can be skipped for a task that has one: a skipped hook records no run,
// and its before.<hook> is absent (ok false).

const (
	defaultHookTimeout = 30 * time.Second
	maxHookTimeout     = 5 * time.Minute
	// maxHookResult is how much of a tool's result is kept.
	maxHookResult = 64 << 10
)

// hookToolCall calls a connector's tool; the daemon's own is the connector
// service's CallTool, with the project's credentials. A test replaces it.
type hookToolCall func(ctx context.Context, c state.Connector, tool string, args json.RawMessage) (connectors.ToolResult, error)

func (s *Server) callHookTool(ctx context.Context, c state.Connector, tool string, args json.RawMessage) (connectors.ToolResult, error) {
	if s.hookCall != nil {
		return s.hookCall(ctx, c, tool, args)
	}
	return s.connectors.CallTool(ctx, c, "", tool, args)
}

// hookConnector is the project's connector of that name, as its agents get
// it: its own, or an AgentBox-wide one.
func (s *Server) hookConnector(ctx context.Context, project, name string) (state.Connector, error) {
	found, err := s.store.ProjectConnectors(ctx, project)
	if err != nil {
		return state.Connector{}, err
	}
	var names []string
	for _, c := range found {
		if c.Name == name {
			if !c.Enabled {
				return state.Connector{}, fmt.Errorf("the connector %s is turned off in this project", name)
			}
			return c, nil
		}
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		return state.Connector{}, fmt.Errorf("this project has no connector %s, and no connectors at all", name)
	}
	return state.Connector{}, fmt.Errorf("this project has no connector %s: it has %s", name, strings.Join(names, ", "))
}

// runHook renders a hook's arguments from f and, unless dry, calls its tool.
// The run it returns isn't stored.
func (s *Server) runHook(ctx context.Context, h state.Hook, f hooks.Facts, dry bool) state.HookRun {
	run := state.HookRun{Project: h.Project, Hook: h.ID, HookName: h.Name, Event: h.Event, Agent: f.Agent, At: time.Now()}
	defer func() { run.Duration = time.Since(run.At) }()
	args, err := hooks.Render(h.Arguments, f)
	if err != nil {
		run.Error = err.Error()
		return run
	}
	run.Arguments = string(args)
	if dry {
		run.OK = true
		return run
	}
	c, err := s.hookConnector(ctx, h.Project, h.Connector)
	if err != nil {
		run.Error = err.Error()
		return run
	}
	timeout := h.Timeout
	if timeout <= 0 {
		timeout = defaultHookTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := s.callHookTool(callCtx, c, h.Tool, args)
	switch {
	case errors.Is(callCtx.Err(), context.DeadlineExceeded):
		run.Error = fmt.Sprintf("%s's %s took longer than %s", h.Connector, h.Tool, timeout)
		return run
	case err != nil:
		run.Error = err.Error()
		return run
	}
	text := res.Text()
	if len(text) > maxHookResult {
		text = text[:maxHookResult]
	}
	run.Result = text
	if j := hooks.ResultJSON(res.StructuredContent, text); len(j) <= maxHookResult {
		run.ResultJSON = string(j)
	}
	if res.IsError {
		run.Error = strings.TrimSpace(text)
		if run.Error == "" {
			run.Error = h.Tool + " answered with an error"
		}
		return run
	}
	run.OK = true
	return run
}

// keepHookRun stores a run, and when it failed for an agent says so where
// the agent is shown and to the lead, in a line.
func (s *Server) keepHookRun(ctx context.Context, run state.HookRun, a state.Agent, carriesOn string) {
	if _, err := s.store.AddHookRun(ctx, run); err != nil {
		s.logf("hooks: keeping %s's run for %s: %v", run.HookName, a.Ref(), err)
	}
	s.hookRunKept(ctx, run, a, carriesOn)
}

// hookRunKept says a run was kept, and when it failed for an agent says so
// where the agent is shown and to the lead.
func (s *Server) hookRunKept(ctx context.Context, run state.HookRun, a state.Agent, carriesOn string) {
	s.events.publish(api.EventHooks, api.ScheduleChange{Project: run.Project})
	if run.OK || run.Test {
		return
	}
	s.logf("hooks: %s (%s) failed for %s: %s", run.HookName, run.Event, a.Ref(), run.Error)
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title, Kind: api.AgentHookFailed,
		Summary: fmt.Sprintf("Hook %s (%s) failed: %s", run.HookName, run.Event, hookOneLine(run.Error)), At: time.Now(),
	})
	s.tellLead(ctx, a.Project, fmt.Sprintf("The %s hook %s failed for %s (%s): %s. %s",
		run.Event, run.HookName, a.Name, a.Title, hookOneLine(run.Error), carriesOn), false)
}

func hookOneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

// beforeCreate is the project's before_create hooks for one create, for
// agent.CreateOptions.BeforeCreate. They run at the same time — none can read
// another's result — so the create waits for the slowest, not for all of them
// in turn; their runs are kept for the agent in the hooks' order. A required
// one's failure refuses the create (the first to fail, by its error), and
// cuts short the others still running.
func (s *Server) beforeCreate(req api.CreateAgentRequest) func(context.Context, state.Agent) error {
	return func(ctx context.Context, a state.Agent) error {
		list, err := s.store.Hooks(ctx, a.Project, state.HookBeforeCreate)
		if err != nil {
			return err
		}
		list = slices.DeleteFunc(list, func(h state.Hook) bool { return !hooks.Runs(h.When, req.HookVars) })
		if len(list) == 0 {
			return nil
		}
		f := hooks.Facts{
			Project: a.Project, Agent: a.Name, Title: a.Title, Task: strings.TrimSpace(req.Task), Branch: a.Branch,
			AI: a.AI, Event: hooks.BeforeCreate, Vars: req.HookVars, Model: s.startingModel(ctx, a, req.Model),
		}
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		runs := make([]state.HookRun, len(list))
		// failed is the required hook whose failure, first, refused the
		// create; the runs it cut short say so.
		var mu sync.Mutex
		failed := -1
		var wg sync.WaitGroup
		for i, h := range list {
			wg.Go(func() {
				run := s.runHook(runCtx, h, f, false)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case run.OK:
				case failed < 0 && h.Required:
					failed = i
					cancel()
				case failed >= 0:
					run.Error = fmt.Sprintf("cut short when the required hook %s failed: %s", list[failed].Name, run.Error)
				}
				runs[i] = run
			})
		}
		wg.Wait()
		keep := context.WithoutCancel(ctx)
		if failed >= 0 {
			// Kept, for each hook's last run, but not shown on an agent
			// that now won't be made: the create's own error says it.
			for _, run := range runs {
				if _, err := s.store.AddHookRun(keep, run); err != nil {
					s.logf("hooks: keeping %s's run for %s: %v", run.HookName, a.Ref(), err)
				}
			}
			s.events.publish(api.EventHooks, api.ScheduleChange{Project: a.Project})
			return fmt.Errorf("the required before_create hook %s failed: %s", list[failed].Name, runs[failed].Error)
		}
		for _, run := range runs {
			s.keepHookRun(keep, run, a, "The agent was created anyway.")
		}
		return nil
	}
}

// startingModel is the model a new agent starts on, for {{model}}: the one
// its create asked for, else its project's or the installation's default
// (agent.Manager.StartingModel).
func (s *Server) startingModel(ctx context.Context, a state.Agent, asked *string) string {
	if asked != nil && strings.TrimSpace(*asked) != "" {
		return strings.TrimSpace(*asked)
	}
	p, err := s.store.Project(ctx, a.Project)
	if err != nil {
		return ""
	}
	model, err := s.manager(io.Discard).StartingModel(ctx, p, a.AI, nil)
	if err != nil {
		s.logf("hooks: %s's model: %v", a.Ref(), err)
	}
	return model
}

// agentRetired records an agent being retired — how (stop or destroy) and
// why — and runs the project's after_retire hooks for it in the background.
// Pausing isn't retiring: the agent carries on where it was.
func (s *Server) agentRetired(ctx context.Context, a state.Agent, how, reason string) {
	payload := map[string]any{"how": how, "branch": a.Branch}
	if reason != "" {
		payload["reason"] = reason
	}
	s.captureEvent(ctx, a.Project, a.Name, "agent_retired", payload, "")
	if how == api.RetirePause || a.IsLead() || a.Status == state.AgentQueued {
		return
	}
	ctx = context.WithoutCancel(ctx)
	claims := s.claimAfterRetire(ctx, a, how, reason)
	if len(claims) == 0 {
		return
	}
	s.hookRuns.Go(func() { s.afterRetire(ctx, a, how, reason, claims) })
}

// retiredHook is what a claimed after_retire run keeps (HookRun.Pending) to
// be made by a daemon that starts after this one stopped: the agent may be
// gone by then.
type retiredHook struct {
	Title  string            `json:"title,omitempty"`
	Branch string            `json:"branch,omitempty"`
	AI     string            `json:"ai,omitempty"`
	Vars   map[string]string `json:"vars,omitempty"`
	How    string            `json:"how"`
	Reason string            `json:"reason,omitempty"`
}

// claimAfterRetire claims the runs of the project's after_retire hooks for a
// retired agent, each at most once (an agent stopped and later destroyed has
// them run when it is stopped), before any of them is made: a daemon that
// stops first makes them when it starts again (resumeHookRuns).
func (s *Server) claimAfterRetire(ctx context.Context, a state.Agent, how, reason string) []state.HookRun {
	list, err := s.store.Hooks(ctx, a.Project, state.HookAfterRetire)
	if err != nil || len(list) == 0 {
		return nil
	}
	pending, err := json.Marshal(retiredHook{Title: a.Title, Branch: a.Branch, AI: a.AI, Vars: a.HookVars, How: how, Reason: reason})
	if err != nil {
		return nil
	}
	var claims []state.HookRun
	for _, h := range list {
		if !hooks.Runs(h.When, a.HookVars) {
			continue
		}
		run := state.HookRun{Project: a.Project, Hook: h.ID, HookName: h.Name, Event: h.Event, Agent: a.Name, At: time.Now(), Pending: string(pending)}
		id, claimed, err := s.store.ClaimHookRun(ctx, run)
		if err != nil {
			s.logf("hooks: claiming %s's run for %s: %v", h.Name, a.Ref(), err)
			continue
		}
		if claimed {
			run.ID = id
			claims = append(claims, run)
		}
	}
	return claims
}

// afterRetire makes an agent's claimed after_retire runs, in turn.
func (s *Server) afterRetire(ctx context.Context, a state.Agent, how, reason string, claims []state.HookRun) {
	f := s.retiredFacts(ctx, a, how, reason)
	for _, claim := range claims {
		var run state.HookRun
		h, err := s.store.Hook(ctx, a.Project, claim.Hook)
		switch {
		case errors.Is(err, state.ErrNotFound):
			run = claim
			run.Error = "the hook was deleted before it ran"
		case err != nil:
			run = claim
			run.Error = err.Error()
		default:
			if err := s.store.StartHookRun(ctx, claim.ID); err != nil {
				s.logf("hooks: starting %s's run for %s: %v", h.Name, a.Ref(), err)
			}
			run = s.runHook(ctx, h, f, false)
		}
		run.ID = claim.ID
		if err := s.store.FinishHookRun(ctx, run); err != nil {
			s.logf("hooks: keeping %s's run for %s: %v", run.HookName, a.Ref(), err)
		}
		s.hookRunKept(ctx, run, a, "")
	}
}

// resumeHookRuns makes the after_retire runs a daemon claimed but stopped
// before making. A run whose call had begun isn't made again — the call may
// have been made — and is kept as failed, saying so.
func (s *Server) resumeHookRuns(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	pending, err := s.store.PendingHookRuns(ctx)
	if err != nil {
		s.logf("hooks: pending runs: %v", err)
		return
	}
	type agentKey struct{ project, agent string }
	var order []agentKey
	byAgent := map[agentKey][]state.HookRun{}
	for _, run := range pending {
		var r retiredHook
		if err := json.Unmarshal([]byte(run.Pending), &r); err != nil || run.Started {
			a := state.Agent{Project: run.Project, Name: run.Agent, Title: r.Title}
			run.Error = "AgentBox stopped during the call, which may or may not have been made: it isn't made again"
			if err != nil {
				run.Error = "what it was to run with couldn't be read: " + err.Error()
			}
			run.At = time.Now()
			if err := s.store.FinishHookRun(ctx, run); err != nil {
				s.logf("hooks: keeping %s's run for %s: %v", run.HookName, a.Ref(), err)
			}
			s.hookRunKept(ctx, run, a, "")
			continue
		}
		k := agentKey{run.Project, run.Agent}
		if _, ok := byAgent[k]; !ok {
			order = append(order, k)
		}
		byAgent[k] = append(byAgent[k], run)
	}
	for _, k := range order {
		claims := byAgent[k]
		var r retiredHook
		_ = json.Unmarshal([]byte(claims[0].Pending), &r)
		a := state.Agent{Project: k.project, Name: k.agent, Title: r.Title, Branch: r.Branch, AI: r.AI, HookVars: r.Vars}
		s.logf("hooks: making %d after_retire run(s) for %s that a stopped daemon left", len(claims), a.Ref())
		s.hookRuns.Go(func() { s.afterRetire(ctx, a, r.How, r.Reason, claims) })
	}
}

// retiredFacts are what after_retire hooks know of an agent: its own, the
// task and model it was made with, its pull request, and what its
// before_create hooks returned.
func (s *Server) retiredFacts(ctx context.Context, a state.Agent, how, reason string) hooks.Facts {
	f := hooks.Facts{
		Project: a.Project, Agent: a.Name, Title: a.Title, Branch: a.Branch, AI: a.AI,
		Event: hooks.AfterRetire, How: how, Reason: reason, Vars: a.HookVars,
	}
	var pr state.ArchivedPR
	if arch, err := s.store.ArchivedAgentByName(ctx, a.Project, a.Name); err == nil {
		f.Task, pr = arch.Task, arch.PR
	}
	if events, err := s.memory().Events(ctx, a.Project, memory.EventFilter{Agent: a.Name, Types: []string{"agent_created"}, Limit: 1}); err == nil && len(events) > 0 {
		var created struct{ Task, Model string }
		if json.Unmarshal(events[0].Payload, &created) == nil {
			if f.Task == "" {
				f.Task = created.Task
			}
			f.Model = created.Model
		}
	}
	if f.Model == "" {
		// Made before the event kept the default it started on: its chat's,
		// while it has one.
		if stored, err := s.store.Chat(ctx, a.Project, a.Name); err == nil {
			f.Model = stored.Options["model"]
		}
	}
	if pr.Number == 0 && a.Branch != "" {
		lookup, cancel := context.WithTimeout(ctx, 15*time.Second)
		if found := s.prFor(lookup, a); found != nil {
			pr = archivedPR(found)
		}
		cancel()
	}
	if pr.Number != 0 {
		f.PR = &hooks.PR{URL: pr.URL, Number: pr.Number, Title: pr.Title, State: pr.State}
	}
	f.Before = s.beforeResults(ctx, a.Project, a.Name)
	return f
}

// beforeResults is what an agent's before_create hooks returned, by hook
// name.
func (s *Server) beforeResults(ctx context.Context, project, agent string) map[string]hooks.Result {
	runs, err := s.store.AgentHookRuns(ctx, project, agent, state.HookBeforeCreate)
	if err != nil {
		return nil
	}
	out := map[string]hooks.Result{}
	for _, r := range runs {
		out[r.HookName] = hooks.Result{OK: r.OK, Error: r.Error, Text: r.Result, JSON: json.RawMessage(r.ResultJSON)}
	}
	return out
}

// The routes, the same for the user under /v1/projects/{project} and the
// lead under /v1/project.
func (s *Server) hookRoutes(prefix, createdBy string, handle func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	handle("GET "+prefix+"/hooks", s.listHooks)
	handle("POST "+prefix+"/hooks", s.addHook(createdBy))
	handle("PATCH "+prefix+"/hooks/{id}", s.updateHook)
	handle("DELETE "+prefix+"/hooks/{id}", s.removeHook)
	handle("POST "+prefix+"/hooks/{id}/test", s.testHook)
}

func (s *Server) listHooks(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, err := s.store.Project(ctx, r.PathValue("project"))
	if err != nil {
		return err
	}
	list, err := s.store.Hooks(ctx, p.Name, "")
	if err != nil {
		return err
	}
	last, err := s.store.LastHookRuns(ctx, p.Name)
	if err != nil {
		return err
	}
	runs, failed, err := s.store.HookRunCounts(ctx, p.Name)
	if err != nil {
		return err
	}
	out := make([]api.Hook, 0, len(list))
	for _, h := range list {
		a := toAPIHook(h)
		if run, ok := last[h.ID]; ok {
			ar := toAPIHookRun(run, false)
			a.LastRun = &ar
		}
		a.Runs, a.Failed = runs[h.ID], failed[h.ID]
		a.Warning = s.hookWarning(ctx, h)
		out = append(out, a)
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) addHook(createdBy string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.store.Project(r.Context(), r.PathValue("project"))
		if err != nil {
			return err
		}
		var req api.HookRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		now := nowMilli()
		h := state.Hook{ID: newID(), Project: p.Name, Arguments: "{}", CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now}
		if req.Name == nil || req.Event == nil || req.Connector == nil || req.Tool == nil {
			return errors.New("a hook needs a name, an event, a connector and a tool")
		}
		if err := s.applyHookRequest(r.Context(), &h, req); err != nil {
			return err
		}
		if err := s.store.AddHook(r.Context(), h); err != nil {
			return err
		}
		s.hookChanged(r.Context(), h, "hook_added")
		out := toAPIHook(h)
		out.Warning = s.hookWarning(r.Context(), h)
		return writeJSON(w, http.StatusCreated, out)
	}
}

func (s *Server) updateHook(w http.ResponseWriter, r *http.Request) error {
	h, err := s.store.Hook(r.Context(), r.PathValue("project"), r.PathValue("id"))
	if err != nil {
		return err
	}
	var req api.HookRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := s.applyHookRequest(r.Context(), &h, req); err != nil {
		return err
	}
	h.UpdatedAt = nowMilli()
	if err := s.store.UpdateHook(r.Context(), h); err != nil {
		return err
	}
	s.hookChanged(r.Context(), h, "hook_changed")
	out := toAPIHook(h)
	out.Warning = s.hookWarning(r.Context(), h)
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) removeHook(w http.ResponseWriter, r *http.Request) error {
	h, err := s.store.Hook(r.Context(), r.PathValue("project"), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.store.DeleteHook(r.Context(), h.Project, h.ID); err != nil {
		return err
	}
	s.hookChanged(r.Context(), h, "hook_removed")
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) hookChanged(ctx context.Context, h state.Hook, event string) {
	s.events.publish(api.EventHooks, api.ScheduleChange{Project: h.Project})
	s.captureEvent(ctx, h.Project, "", event, map[string]any{
		"hook": h.ID, "name": h.Name, "event": h.Event, "connector": h.Connector, "tool": h.Tool, "required": h.Required,
	}, "")
}

// applyHookRequest sets what req changes on h, and checks the result.
func (s *Server) applyHookRequest(ctx context.Context, h *state.Hook, req api.HookRequest) error {
	if req.Name != nil {
		h.Name = strings.TrimSpace(*req.Name)
	}
	if req.Event != nil {
		h.Event = strings.TrimSpace(*req.Event)
	}
	if req.Connector != nil {
		h.Connector = strings.TrimSpace(*req.Connector)
	}
	if req.Tool != nil {
		h.Tool = strings.TrimSpace(*req.Tool)
	}
	if req.Arguments != nil {
		h.Arguments = strings.TrimSpace(*req.Arguments)
		if h.Arguments == "" {
			h.Arguments = "{}"
		}
	}
	if req.Required != nil {
		h.Required = *req.Required
	}
	if req.When != nil {
		h.When = strings.TrimSpace(*req.When)
	}
	if req.TimeoutSeconds != nil {
		h.Timeout = time.Duration(*req.TimeoutSeconds) * time.Second
	}

	if err := hooks.CheckName(h.Name); err != nil {
		return err
	}
	if !slices.Contains(hooks.Events, h.Event) {
		return fmt.Errorf("unknown event %q: use before_create or after_retire", h.Event)
	}
	if h.Tool == "" {
		return errors.New("name the connector's tool to call")
	}
	if _, err := s.hookConnector(ctx, h.Project, h.Connector); err != nil {
		return err
	}
	used, err := hooks.Check(h.Arguments)
	if err != nil {
		return err
	}
	if err := hooks.CheckWhen(h.When); err != nil {
		return err
	}
	if h.Event == hooks.BeforeCreate {
		for _, name := range used {
			if hooks.AfterRetireOnly(name) {
				return fmt.Errorf("{{%s}} only has a value after the agent is retired: a before_create hook can't use it", name)
			}
		}
	}
	if h.Required && h.Event != hooks.BeforeCreate {
		return errors.New("only a before_create hook can be required: an after_retire one runs once the agent is already retired")
	}
	if h.Timeout < 0 || h.Timeout > maxHookTimeout {
		return fmt.Errorf("the timeout must be between 1 and %d seconds; 0 is the default, %d", int(maxHookTimeout/time.Second), int(defaultHookTimeout/time.Second))
	}
	return nil
}

// testHook tries a hook on a sample agent: it renders the arguments, and
// with Call makes the real call, kept as a test run.
func (s *Server) testHook(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	h, err := s.store.Hook(ctx, r.PathValue("project"), r.PathValue("id"))
	if err != nil {
		return err
	}
	var req api.HookTestRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	f, sample, err := s.sampleFacts(ctx, h, req)
	if err != nil {
		return err
	}
	warning := s.hookWarning(ctx, h)
	if !hooks.Runs(h.When, f.Vars) {
		return writeJSON(w, http.StatusOK, api.HookRun{Hook: h.ID, Name: h.Name, Event: h.Event, Agent: sample.Name, Test: true, DryRun: !req.Call, OK: true, Skipped: true, At: time.Now(), Warning: warning})
	}
	run := s.runHook(ctx, h, f, !req.Call)
	if req.Call {
		run.Test = true
		if _, err := s.store.AddHookRun(ctx, run); err != nil {
			return err
		}
		s.events.publish(api.EventHooks, api.ScheduleChange{Project: h.Project})
	}
	run.Agent = sample.Name
	out := toAPIHookRun(run, !req.Call)
	out.Warning = warning
	return writeJSON(w, http.StatusOK, out)
}

// sampleFacts are what a test renders a hook with: a real agent's when req
// names one (and that agent's before_create results), else made-up ones,
// with req's fields over them.
func (s *Server) sampleFacts(ctx context.Context, h state.Hook, req api.HookTestRequest) (hooks.Facts, state.Agent, error) {
	sample := state.Agent{Project: h.Project, Name: "agent-sample", Title: "Sample agent", AI: "claude", Branch: "agentbox/sample-agent"}
	task := "The task the agent would be given."
	var f hooks.Facts
	if req.Agent != "" {
		if a, err := s.store.Agent(ctx, h.Project, req.Agent); err == nil {
			sample = a
		} else if arch, err := s.store.ArchivedAgentByName(ctx, h.Project, req.Agent); err == nil {
			sample = state.Agent{Project: h.Project, Name: arch.Name, Title: arch.Title, AI: arch.AI, Branch: arch.Branch}
		} else {
			return f, sample, fmt.Errorf("this project has no agent %s, now or in the past", req.Agent)
		}
	}
	if req.Agent != "" {
		f = s.retiredFacts(ctx, sample, api.RetireDestroy, "retired")
		if h.Event == hooks.BeforeCreate {
			f = hooks.Facts{Project: f.Project, Agent: f.Agent, Title: f.Title, Task: f.Task, Branch: f.Branch, Model: f.Model, AI: f.AI, Vars: f.Vars}
		}
		f.Event = h.Event
	} else {
		f = hooks.Facts{Project: h.Project, Agent: sample.Name, Title: sample.Title, Task: task, Branch: sample.Branch, AI: sample.AI, Event: h.Event}
		if h.Event == hooks.AfterRetire {
			f.How, f.Reason = api.RetireDestroy, "retired"
		}
	}
	if req.Title != "" {
		f.Title = req.Title
	}
	if req.Task != "" {
		f.Task = req.Task
	}
	if req.Branch != "" {
		f.Branch = req.Branch
	}
	if req.Model != "" {
		f.Model = req.Model
	}
	if len(req.Vars) > 0 {
		if err := hooks.CheckVars(req.Vars); err != nil {
			return f, sample, err
		}
		vars := maps.Clone(f.Vars)
		if vars == nil {
			vars = map[string]string{}
		}
		maps.Copy(vars, req.Vars)
		f.Vars = vars
	}
	if h.Event == hooks.AfterRetire {
		if req.How != "" {
			f.How = req.How
		}
		if req.PRURL != "" || req.PRNumber != 0 {
			f.PR = &hooks.PR{URL: req.PRURL, Number: req.PRNumber, State: api.PRStateOpen}
		}
		if len(req.Before) > 0 && f.Before == nil {
			f.Before = map[string]hooks.Result{}
		}
		for name, text := range req.Before {
			f.Before[name] = hooks.Result{OK: true, Text: text, JSON: hooks.ResultJSON(nil, text)}
		}
	}
	return f, sample, nil
}

// hookWarning is why h's calls will fail as things stand, though it may be
// kept: its connector is gone, turned off or not signed in (a connector
// that is signed in later needs no change to the hook). "" for none.
func (s *Server) hookWarning(ctx context.Context, h state.Hook) string {
	c, err := s.hookConnector(ctx, h.Project, h.Connector)
	if err != nil {
		return err.Error() + ": its calls fail until it has"
	}
	if s.connectors == nil {
		return ""
	}
	status, why := s.connectors.Status(ctx, c, "")
	switch status {
	case api.ConnectorConnected:
		return ""
	case api.ConnectorDisconnected:
		return fmt.Sprintf("the connector %s isn't connected: nobody has signed in to it yet, and its calls fail until somebody does", c.Name)
	case api.ConnectorConnecting:
		return fmt.Sprintf("the connector %s isn't connected yet: a sign-in is waiting on the browser, and its calls fail until it is finished", c.Name)
	}
	return fmt.Sprintf("the connector %s can't be used: %s; its calls fail until that is fixed", c.Name, cmp.Or(why, status))
}

func toAPIHook(h state.Hook) api.Hook {
	timeout := h.Timeout
	if timeout <= 0 {
		timeout = defaultHookTimeout
	}
	return api.Hook{
		ID: h.ID, Project: h.Project, Name: h.Name, Event: h.Event, Connector: h.Connector, Tool: h.Tool,
		Arguments: h.Arguments, Required: h.Required, When: h.When, TimeoutSeconds: int(timeout / time.Second),
		CreatedBy: h.CreatedBy, CreatedAt: h.CreatedAt, UpdatedAt: h.UpdatedAt,
	}
}

func toAPIHookRun(r state.HookRun, dry bool) api.HookRun {
	return api.HookRun{
		Hook: r.Hook, Name: r.HookName, Event: r.Event, Agent: r.Agent, Test: r.Test || dry, DryRun: dry, OK: r.OK,
		Error: r.Error, Arguments: r.Arguments, Result: r.Result, At: r.At, DurationMs: r.Duration.Milliseconds(),
	}
}
