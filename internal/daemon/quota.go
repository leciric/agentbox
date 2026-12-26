package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// The quota planner: what is left of a Claude plan's week is lost when it
// resets, so a project whose user turned this on has its todos marked "run
// when there's quota to spare" started as the reset nears, in the list's
// order, until the week is used to a level the user set.
//
// It has no loop, clock or list of its own. The scheduled tasks' runner
// (schedules.go) looks at it each time it wakes, at least once a minute, and a
// start is a todo's own (handTodo), as from the app. Nothing is planned ahead
// and stored: each look works out from the figures, the clock and the list
// whether one todo may start now. So a daemon that was off catches up on
// nothing: past the reset, the week it had figures for is over, and it knows
// nothing about the next until a chat brings some.
//
// It goes by one account, the one the project's agents use anyway, and starts
// them on that one by name. It never looks for another with more left: the
// providers' terms forbid moving work between accounts at a limit, or don't
// clearly allow it.
//
// One start waits for the figure of the last. A figure only arrives with a
// chat's answer, and several starts on the same one would all go ahead on
// allowance the first may have spent.

// quotaSettle is how long an agent, once made, is waited on for its figure:
// past it, it isn't going to bring one (its chat can't sign in, say).
const quotaSettle = 15 * time.Minute

// quotaRetry is how long a project waits after a start that failed.
const quotaRetry = 15 * time.Minute

// planQuota starts what each project's plan lets start now, at most one todo
// per project and per account.
func (s *Server) planQuota(ctx context.Context, now time.Time) {
	projects, err := s.store.QuotaProjects(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logf("quota planner: %v", err)
		}
		return
	}
	for _, name := range projects {
		if err := s.planQuotaOf(ctx, name, now); err != nil && ctx.Err() == nil {
			s.logf("quota planner: %s: %v", name, err)
		}
	}
}

func (s *Server) planQuotaOf(ctx context.Context, project string, now time.Time) error {
	if _, held := s.quotaHeld(project, now); held {
		return nil
	}
	if _, creating := s.quotaCreating.Load(project); creating {
		return nil // however long it takes: an image may be downloading
	}
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return err
	}
	plan, next, err := s.quotaPlanOf(ctx, p, now, false)
	if err != nil || plan.Why != api.QuotaReady || next == nil {
		return err
	}
	// Claude Code on the very account the figures are of, whatever the
	// project's default tool: it is that account's allowance that is spare.
	// It is the user's start, not the lead's: the lead isn't waiting for it,
	// and a create that failed would wake it for a turn.
	create := api.CreateAgentRequest{AI: "claude", ClaudeAccount: plan.Account}
	// Before the claim takes the mark off, so there is no moment a todo that
	// may get it back looks unmarked (TodoPatch.MarkPending).
	s.quotaCreating.Store(project, next.ID)
	t, job, err := s.handTodo(ctx, *next, create, false, true, now)
	if err != nil {
		s.quotaCreating.Delete(project)
	}
	if errors.Is(err, state.ErrExists) {
		return nil // somebody started or changed it meanwhile
	}
	week := *plan.ResetsAt
	if err != nil {
		s.quotaRefused(ctx, *next, err.Error(), week)
		return nil
	}
	s.logf("quota planner: started todo %s of %s on account %s", t.ID, project, plan.Account)
	notice := quotaNotice(t, plan, s.userLocation(ctx))
	// A retry is said once it has worked: until then the chat has heard that
	// starting fails, and that AgentBox keeps trying.
	retry := s.quotaTold(project, week)
	if !retry {
		s.sayInChat(ctx, project, notice)
	}
	go func() {
		defer s.quotaCreating.Delete(project)
		ctx := s.background()
		s.nameTodoAgent(ctx, project, job.ID)
		j, ok := s.jobs.get(job.ID)
		if !ok {
			return
		}
		switch info := j.snapshot(); info.Status {
		case api.JobSucceeded:
			s.quotaFailed.Delete(project)
			// Its figure is waited for from here, now that it has a chat to
			// bring one.
			if err := s.store.SetSpareAt(ctx, project, job.ID, s.quotaNow()); err != nil {
				s.logf("quota planner: todo %s of %s: %v", next.ID, project, err)
			}
			if retry {
				s.sayInChat(ctx, project, notice)
			}
		case api.JobFailed:
			// Nothing was spent, so the todo gets its mark back, once the
			// project is held back.
			s.quotaRefused(ctx, *next, info.Error, week)
			if err := s.store.ReleaseTodo(ctx, *next, job.ID); err != nil {
				s.logf("quota planner: giving back todo %s of %s: %v", next.ID, project, err)
			}
			s.events.publish(api.EventTodo, api.TodoChange{Project: project})
		}
	}()
	return nil
}

// quotaNow is when a start's create ended, which may be long after the look
// that began it. Tests that give the planner a clock set quotaClock to it.
func (s *Server) quotaNow() time.Time {
	if s.quotaClock != nil {
		return s.quotaClock()
	}
	return time.Now()
}

// quotaFailure is why a project's last start failed, when it did, and the
// weekly reset it was for.
type quotaFailure struct {
	why  string
	at   time.Time
	week time.Time
}

// quotaRefused holds a project's planner back for a while, from now, after a
// start of t failed. It is nearly always the machine's trouble (no room on the
// disk, no base image), which every other todo would meet too.
//
// The chat is told the first time only, until a start works, the plan changes
// or the week is over. The error doesn't say whether it is the same trouble:
// it names the agent, which is another each time.
func (s *Server) quotaRefused(ctx context.Context, t state.Todo, why string, week time.Time) {
	told := s.quotaTold(t.Project, week)
	s.quotaFailed.Store(t.Project, quotaFailure{why: why, at: s.quotaNow(), week: week})
	s.logf("quota planner: starting todo %s of %s: %s", t.ID, t.Project, why)
	if told {
		return
	}
	s.sayInChat(ctx, t.Project, fmt.Sprintf("The todo “%s” couldn't be started with quota to spare: %s. It keeps its mark, and AgentBox tries again every %d minutes until the weekly reset.",
		titleFrom(t.Text), strings.TrimRight(why, ". \n"), int(quotaRetry.Minutes())))
}

// quotaTold reports whether project's chat has heard that starts fail in the
// week that ends at week, whose reset can read a little differently each time.
func (s *Server) quotaTold(project string, week time.Time) bool {
	was, _ := s.quotaFailed.Load(project)
	f, ok := was.(quotaFailure)
	return ok && f.week.Sub(week).Abs() < time.Hour
}

// quotaHeld is the failure project's planner is held back by at now, if any.
func (s *Server) quotaHeld(project string, now time.Time) (quotaFailure, bool) {
	was, _ := s.quotaFailed.Load(project)
	f, ok := was.(quotaFailure)
	return f, ok && now.Sub(f.at) < quotaRetry
}

// quotaNotice is what the project's chat shows of a start.
func quotaNotice(t state.Todo, plan api.QuotaPlan, loc *time.Location) string {
	used := ""
	if w := weekOf(plan.Limit); w != nil {
		used = fmt.Sprintf(" %.0f%% of it was used, and no more todos start past %d%%.", w.Utilization*100, plan.Settings.StopPercent)
	}
	return fmt.Sprintf("Started the todo “%s” with quota to spare: the weekly allowance of the Claude account %s resets on %s.%s",
		titleFrom(t.Text), plan.Account, plan.ResetsAt.In(loc).Format("Monday 2 January at 15:04"), used)
}

// sayInChat shows text in the project's chat, for the user as much as the
// lead, without starting a turn.
func (s *Server) sayInChat(ctx context.Context, project, text string) {
	lead, err := s.leadOf(ctx, project, "", eventTopic(text), true)
	if err == nil {
		err = s.chat.Notice(lead, text, chat.NoticeOptions{})
	}
	if err != nil {
		s.logf("telling %s's chat: %v", project, err)
	}
}

func weekOf(limit *api.ClaudeLimit) *api.ClaudeLimitWindow { return windowOf(limit, sevenDay) }

func windowOf(limit *api.ClaudeLimit, name string) *api.ClaudeLimitWindow {
	if limit == nil {
		return nil
	}
	for i := range limit.Windows {
		if limit.Windows[i].Name == name {
			return &limit.Windows[i]
		}
	}
	return nil
}

// quotaPlanOf works out p's plan as of now, whether it is on or not, and the
// todo it would start this moment, when Why is QuotaReady. Without preview it
// stops as soon as nothing can start, before it lists the project's machines,
// which the planner would otherwise ask for every minute of the week.
func (s *Server) quotaPlanOf(ctx context.Context, p state.Project, now time.Time, preview bool) (api.QuotaPlan, *state.Todo, error) {
	fail := func(err error) (api.QuotaPlan, *state.Todo, error) { return api.QuotaPlan{}, nil, err }
	plan, err := s.store.QuotaPlan(ctx, p.Name)
	if err != nil {
		return fail(err)
	}
	out := api.QuotaPlan{Project: p.Name, Settings: toQuotaSettings(plan), Todos: []api.QuotaTodo{}}
	mgr := s.manager(nil)

	todos, err := s.store.Todos(ctx, p.Name)
	if err != nil {
		return fail(err)
	}
	todos = slices.DeleteFunc(todos, func(t state.Todo) bool {
		return !t.Spare || t.Done || s.todoTaken(ctx, t, now) != nil
	})

	account, accountErr := mgr.ClaudeAccountFor(p, "")
	if accountErr != nil {
		out.Why, out.Detail = api.QuotaNoAccount, accountErr.Error()
	} else {
		out.Account = account
		if out.Limit, err = s.quotaLimit(ctx, account, now); err != nil {
			return fail(err)
		}
		last, err := s.lastSpareStart(ctx, mgr, account)
		if err != nil {
			return fail(err)
		}
		quotaGate(&out, last, now, s.userLocation(ctx))
	}

	if !preview && (len(todos) == 0 || out.Why != api.QuotaReady) {
		return out, nil, nil
	}

	if out.MaxRunning, err = s.store.EffectiveMaxRunning(ctx, p.Name); err != nil {
		return fail(err)
	}
	load, err := s.loadOf(ctx, p.Name)
	if err != nil {
		if !preview {
			return fail(err)
		}
		// The plan still shows, and can be turned off, when the machines
		// can't be listed.
		previewTodos(&out, todos, nil, now, s.userLocation(ctx))
		if out.Why == api.QuotaReady || out.Why == api.QuotaAgents {
			out.Why, out.Detail = api.QuotaMachines, err.Error()
		}
		return out, nil, nil
	}
	queued, err := s.store.Queue(ctx, p.Name)
	if err != nil {
		return fail(err)
	}
	// The project's number holds here even with the agent queue off, when
	// loadOf's doesn't: nobody is watching these start. An agent queued for a
	// place has it before a todo does.
	out.Running = load.taken + len(queued)
	next := previewTodos(&out, todos, load.running, now, s.userLocation(ctx))
	return out, next, nil
}

// quotaLimit is an account's newest figures, with what they say of now; nil
// when it has had none.
func (s *Server) quotaLimit(ctx context.Context, account string, now time.Time) (*api.ClaudeLimit, error) {
	readings, err := s.store.ClaudeLimits(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range readings {
		if r.Account != account {
			continue
		}
		if limit, ok := toClaudeLimit(r, false); ok {
			s.forecast(ctx, &limit, now)
			return &limit, nil
		}
	}
	return nil, nil
}

// lastSpareStart is when the planner last started a todo on account, in any
// project.
func (s *Server) lastSpareStart(ctx context.Context, mgr *agent.Manager, account string) (time.Time, error) {
	starts, err := s.store.SpareStarts(ctx)
	if err != nil {
		return time.Time{}, err
	}
	var last time.Time
	for project, at := range starts {
		if !at.After(last) {
			continue
		}
		p, err := s.store.Project(ctx, project)
		if err != nil {
			continue
		}
		if own, err := mgr.ClaudeAccountFor(p, ""); err == nil && own == account {
			last = at
		}
	}
	return last, nil
}

// quotaGate says what the account's figures and the clock have against a
// start now: out.Why, QuotaReady for nothing, and when each stretch begins
// and ends. last is the planner's last start on the account.
func quotaGate(out *api.QuotaPlan, last, now time.Time, loc *time.Location) {
	why := func(word string, until time.Time, window string) {
		out.Why, out.Window = word, window
		if !until.IsZero() {
			out.Until = &until
		}
	}
	stop := float64(out.Settings.StopPercent) / 100
	week := weekOf(out.Limit)
	if week != nil && now.Before(week.ResetsAt) {
		resets, begins := week.ResetsAt, week.ResetsAt.Add(-time.Duration(out.Settings.BeforeHours)*time.Hour)
		out.ResetsAt, out.BeginsAt = &resets, &begins
	}
	if week == nil || week.Old {
		why(api.QuotaUnknown, time.Time{}, "")
		return
	}
	five := windowOf(out.Limit, fiveHour)
	// A refusal, or paying past the plan, may have been over the 5-hour
	// window, and ends with it.
	if (out.Limit.Status == "rejected" || out.Limit.UsingOverage) && (five == nil || now.Before(five.ResetsAt)) {
		why(api.QuotaSpent, time.Time{}, "")
		return
	}
	// Any weekly limit counts, a model's own too: which one an agent spends
	// depends on what it runs, and it may change that.
	for _, w := range out.Limit.Windows {
		if isWeekly(w.Name) && !w.Old && w.Utilization >= stop {
			why(api.QuotaWeek, w.ResetsAt, w.Label)
			return
		}
	}
	if now.Before(*out.BeginsAt) {
		why(api.QuotaEarly, *out.BeginsAt, "")
		return
	}
	if until, quiet := quietUntil(out.Settings, now, loc); quiet {
		why(api.QuotaQuiet, until, "")
		return
	}
	// An old figure still counts here: a window only fills up until it resets.
	if fiveHourFull(five, stop, now) {
		why(api.QuotaFiveHour, five.ResetsAt, five.Label)
		return
	}
	if last.After(out.Limit.At) && now.Sub(last) < quotaSettle {
		why(api.QuotaFigure, time.Time{}, "")
		return
	}
	why(api.QuotaReady, time.Time{}, "")
}

func fiveHourFull(five *api.ClaudeLimitWindow, stop float64, at time.Time) bool {
	return five != nil && at.Before(five.ResetsAt) && five.Utilization >= stop
}

// quotaStart is the first moment from now on that a todo may start, as far as
// the clock and the 5-hour limit go; false when there is none before the
// reset.
func quotaStart(out *api.QuotaPlan, now time.Time, loc *time.Location) (time.Time, bool) {
	switch out.Why {
	case api.QuotaNoAccount, api.QuotaUnknown, api.QuotaSpent, api.QuotaWeek:
		return time.Time{}, false
	}
	at := now
	if out.BeginsAt.After(at) {
		at = *out.BeginsAt
	}
	five, stop := windowOf(out.Limit, fiveHour), float64(out.Settings.StopPercent)/100
	// Each can push it into the other, but the 5-hour limit only once.
	for range 3 {
		if until, quiet := quietUntil(out.Settings, at, loc); quiet {
			at = until
		}
		if fiveHourFull(five, stop, at) {
			at = five.ResetsAt
		}
	}
	return at, at.Before(*out.ResetsAt)
}

// previewTodos lists the marked todos and when each would start, says so in
// out.Why when it is the list or the project's agents that are in the way,
// and returns the one to start now, if any may.
func previewTodos(out *api.QuotaPlan, todos []state.Todo, running []agent.Status, now time.Time, loc *time.Location) *state.Todo {
	at, ok := quotaStart(out, now, loc)
	room := out.MaxRunning - out.Running
	var next *state.Todo
	for i, t := range todos {
		q := api.QuotaTodo{ID: t.ID, Text: t.Text, Position: t.Position}
		if ok {
			when := at
			q.At = &when
		}
		q.Behind, _ = blockedBy(t.Text, running)
		switch {
		case q.Behind != "":
			// The agent queue would hold it back, maybe past the reset.
		case room > 0:
			room--
			if next == nil {
				next = &todos[i]
			}
		default:
			q.WaitsForAgent = true
		}
		out.Todos = append(out.Todos, q)
	}
	switch {
	case len(todos) == 0 && out.Why != api.QuotaNoAccount:
		out.Why, out.Until, out.Window = api.QuotaNoTodos, nil, ""
	case (out.Why == api.QuotaEarly || out.Why == api.QuotaQuiet || out.Why == api.QuotaFiveHour) && !ok:
		out.Why, out.Until, out.Window = api.QuotaNoTime, nil, ""
	case out.Why == api.QuotaReady && out.Running >= out.MaxRunning:
		out.Why = api.QuotaAgents
	case out.Why == api.QuotaReady && next == nil:
		out.Why = api.QuotaFiles
	}
	if out.Why != api.QuotaReady {
		return nil
	}
	return next
}

// quietUntil reports whether at falls in the plan's quiet hours, and when
// they end. They are read on the user's clock, so they keep their place in
// the day when it changes for summer.
func quietUntil(set api.QuotaPlanSettings, at time.Time, loc *time.Location) (time.Time, bool) {
	from, err1 := time.Parse(clockTime, set.QuietFrom)
	to, err2 := time.Parse(clockTime, set.QuietTo)
	if err1 != nil || err2 != nil {
		return time.Time{}, false
	}
	at = at.In(loc)
	minutes := func(t time.Time) int { return t.Hour()*60 + t.Minute() }
	now, begin, end := minutes(at), minutes(from), minutes(to)
	day := at.Day()
	switch {
	case begin < end:
		if now < begin || now >= end {
			return time.Time{}, false
		}
	case now >= begin: // past midnight, before it
		day++
	case now >= end:
		return time.Time{}, false
	}
	return time.Date(at.Year(), at.Month(), day, to.Hour(), to.Minute(), 0, 0, loc), true
}

const clockTime = "15:04"

func toQuotaSettings(p state.QuotaPlan) api.QuotaPlanSettings {
	return api.QuotaPlanSettings{On: p.On, BeforeHours: p.BeforeHours, StopPercent: p.StopPercent, QuietFrom: p.QuietFrom, QuietTo: p.QuietTo}
}

func (s *Server) getQuotaPlan(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	return s.writeQuotaPlan(w, r.Context(), p)
}

func (s *Server) writeQuotaPlan(w http.ResponseWriter, ctx context.Context, p state.Project) error {
	out, _, err := s.quotaPlanOf(ctx, p, time.Now(), true)
	if err != nil {
		return err
	}
	if _, creating := s.quotaCreating.Load(p.Name); creating && out.Why == api.QuotaReady {
		out.Why = api.QuotaFigure
	}
	if f, held := s.quotaHeld(p.Name, time.Now()); held && out.Settings.On && (out.Why == api.QuotaReady || out.Why == api.QuotaMachines) {
		until := f.at.Add(quotaRetry)
		out.Why, out.Detail, out.Until = api.QuotaFailed, f.why, &until
	}
	return writeJSON(w, http.StatusOK, out)
}

// setQuotaPlan changes a project's plan. Only the user does: the lead's shell
// reaches this socket too, and this is leave to spend their plan unasked.
func (s *Server) setQuotaPlan(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if s.fromLead(ctx) {
		return errors.New("only the user changes when todos start on spare quota, in the app's Todos tab or their own terminal: ask them to")
	}
	p, err := s.store.Project(ctx, r.PathValue("project"))
	if err != nil {
		return err
	}
	var req api.QuotaPlanRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	plan, err := s.store.QuotaPlan(ctx, p.Name)
	if err != nil {
		return err
	}
	if err := applyQuotaRequest(&plan, req); err != nil {
		return err
	}
	if err := s.store.SetQuotaPlan(ctx, p.Name, plan); err != nil {
		return err
	}
	s.quotaFailed.Delete(p.Name)
	s.events.publish(api.EventTodo, api.TodoChange{Project: p.Name})
	s.kickSchedules()
	return s.writeQuotaPlan(w, ctx, p)
}

func applyQuotaRequest(plan *state.QuotaPlan, req api.QuotaPlanRequest) error {
	if req.On != nil {
		plan.On = *req.On
	}
	if req.BeforeHours != nil {
		if *req.BeforeHours < 1 || *req.BeforeHours > 7*24 {
			return errors.New("it may begin 1 to 168 hours before the weekly reset")
		}
		plan.BeforeHours = *req.BeforeHours
	}
	if req.StopPercent != nil {
		if *req.StopPercent < 1 || *req.StopPercent > 100 {
			return errors.New("the level to stop at is 1 to 100 percent")
		}
		plan.StopPercent = *req.StopPercent
	}
	if req.QuietFrom == nil && req.QuietTo == nil {
		return nil
	}
	for _, f := range []struct {
		from *string
		into *string
	}{{req.QuietFrom, &plan.QuietFrom}, {req.QuietTo, &plan.QuietTo}} {
		if f.from == nil {
			continue
		}
		text := strings.TrimSpace(*f.from)
		if text != "" {
			t, err := time.Parse(clockTime, text)
			if err != nil {
				return fmt.Errorf("quiet hours are times like 22:00, not %q", text)
			}
			text = t.Format(clockTime)
		}
		*f.into = text
	}
	switch {
	case (plan.QuietFrom == "") != (plan.QuietTo == ""):
		return errors.New("quiet hours need both a start and an end")
	case plan.QuietFrom != "" && plan.QuietFrom == plan.QuietTo:
		return errors.New("quiet hours can't start and end at the same time")
	}
	return nil
}
