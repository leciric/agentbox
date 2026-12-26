package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A project's todo list (state/todos.go): the user's in the app, the lead's
// through its todos tool, the same routes for both. A todo can be handed to
// a new agent, whose task is its text.

// maxTodo is how long a todo's text may be: a line or a short paragraph,
// though one handed to an agent is its whole task.
const maxTodo = 4000

func toAPITodo(t state.Todo) api.Todo {
	out := api.Todo{
		ID: t.ID, Project: t.Project, Text: t.Text, Done: t.Done, Position: t.Position, Job: t.Job, Agent: t.Agent,
		CreatedBy: t.CreatedBy, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Spare: t.Spare,
	}
	if strings.HasPrefix(out.Job, todoClaim) {
		// A start's claim, for the moment before its job exists: not a job
		// anyone can look up.
		out.Job = ""
	}
	if !t.DoneAt.IsZero() {
		at := t.DoneAt
		out.DoneAt = &at
	}
	if !t.SpareAt.IsZero() {
		at := t.SpareAt
		out.SpareAt = &at
	}
	return out
}

func todoText(p *string) (string, error) {
	text := strings.TrimSpace(*p)
	switch {
	case text == "":
		return "", errors.New("a todo needs its text: what is to be done")
	case len([]rune(text)) > maxTodo:
		return "", fmt.Errorf("a todo is at most %d characters", maxTodo)
	}
	return text, nil
}

// spareAllowed refuses a mark that isn't the user's or their chat's to make: a
// marked todo starts an agent later, from nobody's request, so a paired
// AgentBox would get one its slots don't count. A phone is refused by
// lanBodies.
func spareAllowed(ctx context.Context, req api.TodoRequest) error {
	if _, peer := sharePeerFrom(ctx); peer && req.Spare != nil && *req.Spare {
		return shareRefused{what: "mark a todo to run when there's quota to spare, which only the owner does: start it instead"}
	}
	return nil
}

// keepsMarked says whoever ctx is from may not change what a todo marked to
// run starts, its text or its being open (state.TodoPatch.KeepRun): that
// decides an agent nobody asks for then. A paired AgentBox may not, as its
// slots wouldn't count the agent, nor may a phone that can't start agents.
// The owner and their chat may.
func (s *Server) keepsMarked(ctx context.Context) (bool, error) {
	if _, peer := sharePeerFrom(ctx); peer {
		return true, nil
	}
	if !fromPhone(ctx) {
		return false, nil
	}
	phones, err := s.store.Phones(ctx)
	if err != nil {
		return false, err
	}
	id, _ := ctx.Value(lanPhoneKey{}).(string)
	may := slices.ContainsFunc(phones, func(p state.Phone) bool { return p.ID == id && p.Can(state.PhoneScopeAgents) })
	return !may, nil
}

// todoChanged tells the app the project's list changed, and records what
// happened to it in the project's history; a reorder isn't history.
func (s *Server) todoChanged(ctx context.Context, t state.Todo, event string) {
	s.events.publish(api.EventTodo, api.TodoChange{Project: t.Project})
	if event != "" {
		s.captureEvent(ctx, t.Project, t.Agent, event, map[string]any{"todo": t.ID, "text": t.Text, "by": t.CreatedBy}, "")
	}
}

func (s *Server) listTodos(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	return s.writeTodos(w, r.Context(), project)
}

func (s *Server) writeTodos(w http.ResponseWriter, ctx context.Context, project string) error {
	list, err := s.store.Todos(ctx, project)
	if err != nil {
		return err
	}
	out := make([]api.Todo, 0, len(list))
	for _, t := range list {
		out = append(out, toAPITodo(t))
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) addTodo(createdBy string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.store.Project(r.Context(), r.PathValue("project"))
		if err != nil {
			return err
		}
		var req api.TodoRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		if req.Text == nil {
			req.Text = new(string)
		}
		text, err := todoText(req.Text)
		if err != nil {
			return err
		}
		if err := spareAllowed(r.Context(), req); err != nil {
			return err
		}
		now := nowMilli()
		t := state.Todo{ID: newID(), Project: p.Name, Text: text, CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now}
		if req.Done != nil && *req.Done {
			t.Done, t.DoneAt = true, now
		}
		t.Spare = req.Spare != nil && *req.Spare
		if t, err = s.store.AddTodo(r.Context(), t); err != nil {
			return err
		}
		s.todoChanged(r.Context(), t, "todo_added")
		return writeJSON(w, http.StatusCreated, toAPITodo(t))
	}
}

func (s *Server) updateTodo(w http.ResponseWriter, r *http.Request) error {
	var req api.TodoRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := spareAllowed(r.Context(), req); err != nil {
		return err
	}
	if req.Spare != nil && *req.Spare {
		// Marked, it would start again by itself once that agent is gone.
		t, err := s.store.TodoByID(r.Context(), r.PathValue("project"), r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := s.todoTaken(r.Context(), t, time.Now()); err != nil {
			return err
		}
	}
	keep, err := s.keepsMarked(r.Context())
	if err != nil {
		return err
	}
	starting, _ := s.quotaCreating.Load(r.PathValue("project"))
	patch := state.TodoPatch{Done: req.Done, Spare: req.Spare, KeepRun: keep, MarkPending: starting == r.PathValue("id")}
	if req.Text != nil {
		text, err := todoText(req.Text)
		if err != nil {
			return err
		}
		patch.Text = &text
	}
	t, flipped, err := s.store.PatchTodo(r.Context(), r.PathValue("project"), r.PathValue("id"), patch, nowMilli())
	if err != nil {
		if errors.Is(err, state.ErrTodoMarked) {
			if _, peer := sharePeerFrom(r.Context()); peer {
				return shareRefused{what: "change the text of, or reopen, a todo marked to run when there's quota to spare"}
			}
			return fmt.Errorf("%w. Do it on your computer, or let this phone start agents under Phone in AgentBox's settings", err)
		}
		return err
	}
	event := ""
	switch {
	case flipped && t.Done:
		event = "todo_done"
	case flipped:
		event = "todo_reopened"
	}
	s.todoChanged(r.Context(), t, event)
	return writeJSON(w, http.StatusOK, toAPITodo(t))
}

func (s *Server) removeTodo(w http.ResponseWriter, r *http.Request) error {
	t, err := s.store.TodoByID(r.Context(), r.PathValue("project"), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.store.DeleteTodo(r.Context(), t.Project, t.ID); err != nil {
		return err
	}
	s.todoChanged(r.Context(), t, "")
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) reorderTodos(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	var req api.TodoOrder
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := s.store.ReorderTodos(r.Context(), project, req.IDs); err != nil {
		if errors.Is(err, state.ErrTodoOrder) {
			return fmt.Errorf("%w: %w", err, state.ErrExists)
		}
		return err
	}
	s.todoChanged(r.Context(), state.Todo{Project: project}, "")
	return s.writeTodos(w, r.Context(), project)
}

// startTodo hands a todo to a new agent: its text is the agent's task
// (unless the request words it otherwise, TodoStartRequest.Task), its
// first line the agent's title. A todo already with an agent that is still
// there, or whose agent is still being made, is refused; one whose agent
// failed to start, or is gone, can be started again.
//
// Two starts at once make one agent: each claims the todo with a compare and
// swap on the job and agent it read (state.ClaimTodo) before it creates
// anything, and only one claim lands.
func (s *Server) startTodo(byLead bool) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		var req api.TodoStartRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		t, err := s.store.TodoByID(ctx, r.PathValue("project"), r.PathValue("id"))
		if err != nil {
			return err
		}
		task := t.Text
		if strings.TrimSpace(req.Task) != "" {
			if task, err = todoText(&req.Task); err != nil {
				return err
			}
		}
		create := api.CreateAgentRequest{Task: task, AI: req.AI, Model: req.Model, Effort: req.Effort}
		t, job, err := s.handTodo(ctx, t, create, byLead, false, time.Now())
		if err != nil {
			return err
		}
		go s.nameTodoAgent(s.background(), t.Project, job.ID)
		return writeJSON(w, http.StatusAccepted, api.TodoStart{Todo: toAPITodo(t), Job: job})
	}
}

// handTodo claims t and starts the job that makes its agent, as create says,
// for a start by hand and for the quota planner's (planned). The caller sees
// to nameTodoAgent.
func (s *Server) handTodo(ctx context.Context, t state.Todo, create api.CreateAgentRequest, byLead, planned bool, now time.Time) (state.Todo, api.Job, error) {
	fail := func(err error) (state.Todo, api.Job, error) { return t, api.Job{}, err }
	if err := s.todoTaken(ctx, t, now); err != nil {
		return fail(err)
	}
	now = time.UnixMilli(now.UnixMilli())
	claim := fmt.Sprintf("%s%d-%s", todoClaim, now.UnixMilli(), newID())
	ok, err := s.store.ClaimTodo(ctx, t, claim, planned, now)
	if err != nil {
		return fail(err)
	}
	if !ok {
		return fail(fmt.Errorf("todo %s is being started already: %w", t.ID, state.ErrExists))
	}
	create.Project, create.Title = t.Project, titleFrom(t.Text)
	job, err := s.createAgentJob(ctx, create, byLead)
	if err != nil {
		if rerr := s.store.ReleaseTodo(s.background(), t, claim); rerr != nil {
			s.logf("todos: giving back %s/%s after a failed start: %v", t.Project, t.ID, rerr)
		}
		return fail(err)
	}
	if err := s.store.SetTodoJob(s.background(), t.Project, t.ID, claim, job.ID); err != nil {
		return fail(err)
	}
	if t, err = s.store.TodoByID(ctx, t.Project, t.ID); err != nil {
		return fail(err)
	}
	s.todoChanged(ctx, t, "todo_started")
	return t, job, nil
}

// todoClaim starts the job column of a todo whose start has claimed it and
// not yet made its job, followed by when (Unix ms).
const todoClaim = "claim:"

// staleClaim is how long a claim holds a todo: a start whose daemon died
// between claiming and making its job leaves one behind, which must not keep
// the todo from ever starting again.
const staleClaim = 2 * time.Minute

// todoTaken refuses to start a todo again while what it was handed to is
// still at it.
func (s *Server) todoTaken(ctx context.Context, t state.Todo, now time.Time) error {
	if t.Agent != "" {
		if _, err := s.store.Agent(ctx, t.Project, t.Agent); err == nil {
			return fmt.Errorf("todo %s is %s's already: %w", t.ID, t.Agent, state.ErrExists)
		}
		return nil
	}
	if at, ok := strings.CutPrefix(t.Job, todoClaim); ok {
		ms, _, _ := strings.Cut(at, "-")
		if when, err := strconv.ParseInt(ms, 10, 64); err == nil && now.Sub(time.UnixMilli(when)) < staleClaim {
			return fmt.Errorf("todo %s is being started already: %w", t.ID, state.ErrExists)
		}
		return nil
	}
	if t.Job != "" {
		if j, ok := s.jobs.get(t.Job); ok && !j.snapshot().Done() {
			return fmt.Errorf("todo %s's agent is still being made (job %s): %w", t.ID, t.Job, state.ErrExists)
		}
	}
	return nil
}

// nameTodoAgent waits for a started todo's job and records the agent it made.
func (s *Server) nameTodoAgent(ctx context.Context, project, id string) {
	j, ok := s.jobs.get(id)
	if !ok {
		return
	}
	info, err := j.follow(ctx, 0, func(string) error { return nil })
	if err != nil {
		return
	}
	var made struct {
		Name string `json:"name"`
	}
	if info.Status == api.JobSucceeded && json.Unmarshal(info.Result, &made) == nil && made.Name != "" {
		if ok, err := s.store.SetTodoAgent(ctx, project, id, made.Name); err != nil || !ok {
			return
		}
	}
	// Failed or made: either way the app shows it differently now.
	s.events.publish(api.EventTodo, api.TodoChange{Project: project})
}

func (s *Server) todoCounts(w http.ResponseWriter, r *http.Request) error {
	open, err := s.store.OpenTodoCounts(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.TodoCounts{Open: open})
}

// todoRoutes are the same for the user, under /v1/projects/{project}, and
// for a lead, under /v1/project; only who is recorded as having added one,
// and who started its agent, differ.
func (s *Server) todoRoutes(prefix string, byLead bool, handle func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	createdBy := "user"
	if byLead {
		createdBy = "lead"
	}
	handle("GET "+prefix+"/todos", s.listTodos)
	handle("POST "+prefix+"/todos", s.addTodo(createdBy))
	handle("PUT "+prefix+"/todos/order", s.reorderTodos)
	handle("PATCH "+prefix+"/todos/{id}", s.updateTodo)
	handle("DELETE "+prefix+"/todos/{id}", s.removeTodo)
	handle("POST "+prefix+"/todos/{id}/start", s.startTodo(byLead))
}
