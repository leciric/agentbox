package daemon

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Every test here runs the planner on a clock of its own, weeks before the
// real one: the daemon's own runner, on the real clock, sees figures long out
// of date and starts nothing.
var quotaNow = time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC) // a Wednesday

type quotaBed struct {
	testDaemon
	// clock is what the daemon reads as the time a create ended.
	clock   *atomic.Int64
	t       *testing.T
	account string
}

// newQuotaBed is a project whose creates work, two at the most, or do as env
// tells fakeIncus.
func newQuotaBed(t *testing.T, req api.QuotaPlanRequest, env map[string]string) quotaBed {
	t.Helper()
	clock := new(atomic.Int64)
	clock.Store(quotaNow.UnixMilli())
	incus := fakeIncus
	if env == nil {
		incus = strings.ReplaceAll(readyTwoAgentsIncus, "ab-hello-stack-", "ab-web-")
	}
	d := startTestDaemon(t, t.TempDir(), incus, testConfig{env: env, setup: func(s *Server) {
		s.quotaClock = func() time.Time { return time.UnixMilli(clock.Load()) }
	}})
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack"), Name: "web"}); err != nil {
		t.Fatal(err)
	}
	leadReadyToChat(t, d, "web")
	d.srv.chat.Launch = (&hangTool{}).launch
	b := quotaBed{testDaemon: d, t: t, clock: clock}
	p, err := d.srv.store.Project(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	if b.account, err = d.srv.manager(nil).ClaudeAccountFor(p, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{Timezone: str("UTC")}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.UpdateProject(ctx, "web", api.UpdateProjectRequest{MaxRunning: new(2)}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.SetQuotaPlan(ctx, "web", req); err != nil {
		t.Fatal(err)
	}
	return b
}

// figures is a reading at a time: the week's use and when it resets, and the
// same for the 5-hour window.
func (b quotaBed) figures(at time.Time, week float64, weekResets time.Time, five float64, fiveResets time.Time) {
	b.t.Helper()
	raw, err := json.Marshal(acp.RateLimit{Status: "allowed", UnifiedWindows: map[string]acp.LimitWindow{
		"seven_day": {Utilization: week, ResetsAt: weekResets.Unix()},
		"five_hour": {Utilization: five, ResetsAt: fiveResets.Unix()},
	}})
	if err != nil {
		b.t.Fatal(err)
	}
	if err := b.srv.store.SetClaudeLimit(context.Background(), b.account, raw, at); err != nil {
		b.t.Fatal(err)
	}
}

func (b quotaBed) mark(texts ...string) {
	b.t.Helper()
	for _, text := range texts {
		todo, err := b.client.AddTodo(context.Background(), "web", text)
		if err != nil {
			b.t.Fatal(err)
		}
		if todo, err = b.client.UpdateTodo(context.Background(), "web", todo.ID, api.TodoRequest{Spare: new(true)}); err != nil || !todo.Spare {
			b.t.Fatalf("marked %+v, %v", todo, err)
		}
	}
}

// plan is the preview at now.
func (b quotaBed) plan(now time.Time) api.QuotaPlan {
	b.t.Helper()
	p, err := b.srv.store.Project(context.Background(), "web")
	if err != nil {
		b.t.Fatal(err)
	}
	out, _, err := b.srv.quotaPlanOf(context.Background(), p, now, true)
	if err != nil {
		b.t.Fatal(err)
	}
	return out
}

// look is the planner's pass at now, with any create it starts over, and
// which todos it has started so far.
func (b quotaBed) look(now time.Time) string {
	b.t.Helper()
	b.clock.Store(now.UnixMilli())
	b.srv.planQuota(context.Background(), now)
	waitFor(b.t, "the start's create to be over", func() bool {
		_, creating := b.srv.quotaCreating.Load("web")
		return !creating
	})
	list, err := b.client.Todos(context.Background(), "web")
	if err != nil {
		b.t.Fatal(err)
	}
	var out []string
	for _, t := range list {
		if t.SpareAt != nil {
			out = append(out, t.Text)
		}
	}
	return strings.Join(out, ", ")
}

func (b quotaBed) wants(now time.Time, started, why string) {
	b.t.Helper()
	if got := b.look(now); got != started {
		b.t.Fatalf("at %s started %q, want %q (%+v)", now, got, started, b.plan(now))
	}
	if got := b.plan(now); got.Why != why {
		b.t.Fatalf("at %s why = %q, want %q (%+v)", now, got.Why, why, got)
	}
}

func TestSpareTodosStartInOrderAsTheWeekEnds(t *testing.T) {
	t.Parallel()
	b := newQuotaBed(t, api.QuotaPlanRequest{On: new(true), BeforeHours: new(12)}, nil)
	resets := quotaNow.Add(24 * time.Hour)
	begins := resets.Add(-12 * time.Hour)
	five := begins.Add(4 * time.Hour)
	b.mark("Tidy the README", "Raise coverage", "Speed up the build")
	if _, err := b.client.AddTodo(context.Background(), "web", "Not marked"); err != nil {
		t.Fatal(err)
	}

	b.wants(quotaNow, "", api.QuotaUnknown)
	b.figures(quotaNow, 0.5, resets, 0.1, five)
	b.wants(quotaNow, "", api.QuotaEarly)
	plan := b.plan(quotaNow)
	if len(plan.Todos) != 3 || !plan.Todos[0].At.Equal(begins) || plan.Todos[1].WaitsForAgent || !plan.Todos[2].WaitsForAgent {
		t.Fatalf("preview %+v", plan)
	}

	b.figures(begins.Add(-time.Minute), 0.5, resets, 0.1, five)
	b.wants(begins, "Tidy the README", api.QuotaFigure)
	// Not a second one on the figure the first was started on.
	b.wants(begins.Add(time.Minute), "Tidy the README", api.QuotaFigure)
	b.figures(begins.Add(2*time.Minute), 0.52, resets, 0.12, five)
	b.look(begins.Add(3 * time.Minute))
	// The project's agent limit holds, though its queue is off.
	b.figures(begins.Add(4*time.Minute), 0.53, resets, 0.13, five)
	b.wants(begins.Add(5*time.Minute), "Tidy the README, Raise coverage", api.QuotaAgents)

	// Its agent is Claude Code, on the account the figures are of.
	list, err := b.client.Todos(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	made, err := b.srv.store.Agent(context.Background(), "web", list[0].Agent)
	if err != nil {
		t.Fatalf("the todo's agent: %v (%+v)", err, list[0])
	}
	if made.AI != "claude" || made.ClaudeAccount != b.account {
		t.Fatalf("agent on %s, account %q; want claude on %q", made.AI, made.ClaudeAccount, b.account)
	}
	// The project's chat was told, where the user sees it.
	lead, err := b.srv.manager(nil).Lead(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	st, err := b.srv.chat.Thread(lead)
	if err != nil {
		t.Fatal(err)
	}
	said := false
	for _, it := range st.Items {
		said = said || !it.Hidden && strings.Contains(it.Text, "Started the todo “Tidy the README” with quota to spare") && strings.Contains(it.Text, "resets on Thursday 5 March at 12:00")
	}
	if !said {
		t.Fatalf("the chat has nothing of it: %+v", st.Items)
	}
}

// A start that fails gives the todo its mark back and holds the planner off
// for a while from when it failed, however long the create took; the chat
// hears of it once, though each retry's error names another agent.
func TestAFailedStartKeepsTheMarkAndWaits(t *testing.T) {
	t.Parallel()
	b := newQuotaBed(t, api.QuotaPlanRequest{On: new(true)}, map[string]string{"COPY_FAILS": "1", "COPY_DELAY": "0.3"})
	b.mark("Tidy the README", "Raise coverage")
	b.figures(quotaNow, 0.5, quotaNow.Add(8*time.Hour), 0.1, quotaNow.Add(time.Hour))
	ctx := context.Background()
	creates := func() (errs []string) {
		jobs, err := b.client.Jobs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if j.Kind == "create" {
				errs = append(errs, j.Error)
			}
		}
		return errs
	}
	// fails looks at at, and waits for the start it makes to have failed, took
	// later.
	fails := func(at time.Time, took time.Duration, nth int) {
		t.Helper()
		b.clock.Store(at.Add(took).UnixMilli())
		b.srv.planQuota(ctx, at)
		if got := creates(); len(got) != nth {
			t.Fatalf("at %s: creates %q, want %d", at, got, nth)
		}
		// Not another while it is being made, past the wait for its figure.
		b.srv.planQuota(ctx, at.Add(quotaSettle+time.Minute))
		if got := creates(); len(got) != nth {
			t.Fatalf("a second start while the first was being made: %q", got)
		}
		waitFor(t, "the start to have failed", func() bool {
			_, creating := b.srv.quotaCreating.Load("web")
			return !creating
		})
		if got := b.look(at.Add(took + 14*time.Minute)); got != "" || len(creates()) != nth {
			t.Fatalf("started %q, creates %q, while held back", got, creates())
		}
		if list, _ := b.client.Todos(ctx, "web"); !list[0].Spare || list[0].Job != "" || !list[1].Spare {
			t.Fatalf("the marks weren't kept: %+v", list)
		}
	}
	fails(quotaNow, 40*time.Minute, 1)
	fails(quotaNow.Add(55*time.Minute), time.Minute, 2)
	if errs := creates(); errs[0] == errs[1] {
		t.Fatalf("both creates failed with %q: the test needs them to differ, as they really do", errs[0])
	}

	lead, err := b.srv.manager(nil).Lead(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	said := func(what string) (n int) {
		th, err := b.srv.chat.Thread(lead)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range th.Items {
			if strings.Contains(it.Text, what) {
				n++
			}
		}
		return n
	}
	if started, failed := said("Started the todo"), said("couldn't be started"); started != 1 || failed != 1 {
		t.Fatalf("the chat heard of %d starts and %d failures, want one of each", started, failed)
	}
	// The next week, it is news again.
	b.figures(quotaNow.Add(7*24*time.Hour), 0.5, quotaNow.Add(7*24*time.Hour+8*time.Hour), 0.1, quotaNow.Add(7*24*time.Hour+time.Hour))
	fails(quotaNow.Add(7*24*time.Hour), time.Minute, 3)
	if failed := said("couldn't be started"); failed != 2 {
		t.Fatalf("the chat heard of %d failures over two weeks, want 2", failed)
	}
}

func TestNothingStartsLateOrPastTheLevel(t *testing.T) {
	t.Parallel()
	b := newQuotaBed(t, api.QuotaPlanRequest{On: new(true), StopPercent: new(80)}, nil)
	b.mark("Tidy the README")
	resets := quotaNow.Add(6 * time.Hour)
	five := quotaNow.Add(2 * time.Hour)

	b.figures(quotaNow, 0.8, resets, 0.1, five)
	b.wants(quotaNow, "", api.QuotaWeek)
	b.figures(quotaNow, 0.5, resets, 0.85, five)
	b.wants(quotaNow, "", api.QuotaFiveHour)
	if at := b.plan(quotaNow).Todos[0].At; at == nil || !at.Equal(five) {
		t.Fatalf("would start at %v, want the 5-hour reset", at)
	}
	// A daemon that was off until after the reset: that week is over.
	b.wants(resets, "", api.QuotaUnknown)
	b.wants(resets.Add(time.Hour), "", api.QuotaUnknown)
	// The 5-hour limit reset, and the week hasn't: it starts.
	b.wants(five, "Tidy the README", api.QuotaNoTodos)
}

func TestAnOldFigureStartsNothing(t *testing.T) {
	t.Parallel()
	b := newQuotaBed(t, api.QuotaPlanRequest{On: new(true)}, nil)
	b.mark("Tidy the README")
	b.figures(quotaNow.Add(-13*time.Hour), 0.5, quotaNow.Add(5*time.Hour), 0.1, quotaNow.Add(-10*time.Hour))
	b.wants(quotaNow, "", api.QuotaUnknown)
	if w := weekOf(b.plan(quotaNow).Limit); w == nil || !w.Old || w.LeftAtReset != nil {
		t.Fatalf("the week reads %+v, want old with nothing forecast", w)
	}
}

func TestQuietHoursAndOff(t *testing.T) {
	t.Parallel()
	b := newQuotaBed(t, api.QuotaPlanRequest{QuietFrom: str("22:00"), QuietTo: str("13:30")}, nil)
	b.mark("Tidy the README")
	resets := quotaNow.Add(5 * time.Hour)
	b.figures(quotaNow, 0.5, resets, 0.1, quotaNow.Add(time.Hour))
	b.wants(quotaNow, "", api.QuotaQuiet)
	b.wants(quotaNow.Add(2*time.Hour), "", api.QuotaReady) // off: it only says what it would do
	if _, err := b.client.SetQuotaPlan(context.Background(), "web", api.QuotaPlanRequest{On: new(true)}); err != nil {
		t.Fatal(err)
	}
	b.wants(quotaNow, "", api.QuotaQuiet)
	b.figures(quotaNow, 0.5, quotaNow.Add(time.Hour), 0.1, quotaNow.Add(time.Hour))
	b.wants(quotaNow, "", api.QuotaNoTime)
	b.figures(quotaNow, 0.5, resets, 0.1, quotaNow.Add(time.Hour))
	b.wants(quotaNow.Add(90*time.Minute), "Tidy the README", api.QuotaNoTodos)
}

func TestQuotaPlanSettingsAreChecked(t *testing.T) {
	t.Parallel()
	d, lead := oneProject(t)
	ctx := context.Background()
	got, err := d.client.QuotaPlan(ctx, "web")
	if want := (api.QuotaPlanSettings{BeforeHours: 24, StopPercent: 95}); err != nil || got.Settings != want {
		t.Fatalf("a new project's plan is %+v, %v; want off, on the defaults", got.Settings, err)
	}
	for _, bad := range []api.QuotaPlanRequest{
		{BeforeHours: new(0)}, {BeforeHours: new(169)}, {StopPercent: new(0)}, {StopPercent: new(101)},
		{QuietFrom: str("22:00")}, {QuietFrom: str("25:00"), QuietTo: str("07:00")}, {QuietFrom: str("07:00"), QuietTo: str("07:00")},
	} {
		if _, err := d.client.SetQuotaPlan(ctx, "web", bad); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	if got, err := lead.LeadQuotaPlan(ctx); err != nil || got.Project != "web" {
		t.Fatalf("the lead reads %+v, %v", got, err)
	}
}

func TestQuietUntil(t *testing.T) {
	t.Parallel()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	at := func(text string) time.Time {
		out, err := time.ParseInLocation("2006-01-02 15:04", text, loc)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, tt := range []struct{ from, to, at, want string }{
		{"09:00", "18:00", "2026-03-04 08:59", ""},
		{"09:00", "18:00", "2026-03-04 09:00", "2026-03-04 18:00"},
		{"09:00", "18:00", "2026-03-04 18:00", ""},
		{"22:00", "07:00", "2026-03-31 23:00", "2026-04-01 07:00"},
		{"22:00", "07:00", "2026-04-01 06:59", "2026-04-01 07:00"},
		{"22:00", "07:00", "2026-04-01 12:00", ""},
		// The clock goes forward at 02:00 that night: still 07:00.
		{"22:00", "07:00", "2026-03-07 23:00", "2026-03-08 07:00"},
		{"", "", "2026-04-01 12:00", ""},
	} {
		until, quiet := quietUntil(api.QuotaPlanSettings{QuietFrom: tt.from, QuietTo: tt.to}, at(tt.at), loc)
		if quiet != (tt.want != "") || quiet && !until.Equal(at(tt.want)) {
			t.Errorf("%s–%s at %s: %v %v, want %q", tt.from, tt.to, tt.at, until, quiet, tt.want)
		}
	}
}

func TestLeftAtReset(t *testing.T) {
	t.Parallel()
	resets := quotaNow.Add(24 * time.Hour)
	week := func(used float64) api.ClaudeLimitWindow {
		return api.ClaudeLimitWindow{Name: "seven_day", Utilization: used, ResetsAt: resets}
	}
	point := func(ago time.Duration, used float64, resets time.Time) state.LimitPoint {
		return state.LimitPoint{Name: "seven_day", At: quotaNow.Add(-ago), Used: used, ResetsAt: resets}
	}
	for _, tt := range []struct {
		name   string
		w      api.ClaudeLimitWindow
		points []state.LimitPoint
		want   float64
	}{
		{"as over the last day", week(0.5), []state.LimitPoint{point(48*time.Hour, 0.1, resets), point(25*time.Hour, 0.3, resets), point(time.Hour, 0.5, resets)}, 0.3},
		{"six days' average, with no history", week(0.6), nil, 0.3},
		{"last week's points don't count", week(0.6), []state.LimitPoint{point(30*time.Hour, 0.9, resets.Add(-7*24*time.Hour))}, 0.3},
		{"never less than none", week(0.95), []state.LimitPoint{point(25*time.Hour, 0.2, resets)}, 0},
		{"the 5-hour window", api.ClaudeLimitWindow{Name: "five_hour", Utilization: 0.4, ResetsAt: quotaNow.Add(3 * time.Hour)}, nil, 0},
		{"too early to tell", api.ClaudeLimitWindow{Name: "seven_day", Utilization: 0.01, ResetsAt: quotaNow.Add(7*24*time.Hour - time.Hour)}, nil, -1},
	} {
		got := leftAtReset(tt.w, tt.points, quotaNow)
		if tt.want < 0 {
			if got != nil {
				t.Errorf("%s: %v left, want unknown", tt.name, *got)
			}
			continue
		}
		if got == nil || math.Abs(*got-tt.want) > 0.001 {
			t.Errorf("%s: %v left, want %v", tt.name, got, tt.want)
		}
	}
}
