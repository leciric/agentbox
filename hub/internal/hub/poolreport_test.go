package hub

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
)

// put stores p as it is, with every time it has: how a test makes the past.
func put(t *testing.T, s Store, p Placement) Placement {
	t.Helper()
	if p.ID == "" {
		p.ID = newID("plc_")
	}
	if p.IdempotencyKey == "" {
		p.IdempotencyKey = p.ID
	}
	pushed := 0
	if p.LeftPushed {
		pushed = 1
	}
	if _, err := s.(*SQLStore).exec(context.Background(), `INSERT INTO pool_placements (id, token_id, idempotency_key, label, repo, branch, from_ref, from_commit, status,
		runner, runner_version, runner_arch, runner_token_hash, attempts, error, created_at, claimed_at, connected_at, ended_at, left_reason, left_pushed, left_at, runner_node)
		VALUES (?, ?, ?, ?, ?, '', '', '', ?, ?, ?, ?, '', 0, '', ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.TokenID, p.IdempotencyKey, p.Label, p.Repo, p.Status, p.Runner, p.RunnerVersion, p.RunnerArch,
		millis(p.CreatedAt), millis(p.ClaimedAt), millis(p.ConnectedAt), millis(p.EndedAt), p.Left, pushed, millis(p.LeftAt), p.RunnerNode); err != nil {
		t.Fatal(err)
	}
	return p
}

// run is a placement queued at created, whose runner on node claimed it
// wait later (and connected then), and that ended after lasting d, as
// status with left.
func run(label, repo, node string, created time.Time, wait, d time.Duration, status, left string) Placement {
	p := Placement{TokenID: "tok_a", Label: label, Repo: repo, Status: status, Left: left, RunnerNode: node, RunnerArch: "arm64", RunnerVersion: "1.2.0", CreatedAt: created}
	if wait >= 0 {
		p.Runner = "pod-" + label
		p.ClaimedAt, p.ConnectedAt = created.Add(wait), created.Add(wait)
	}
	if status != hubapi.PoolClaimed && status != hubapi.PoolQueued {
		p.EndedAt = created.Add(max(wait, 0) + d)
		if left != "" {
			p.LeftAt = p.EndedAt
		}
	}
	return p
}

func TestPercentile(t *testing.T) {
	for _, tc := range []struct {
		v    []float64
		p    float64
		want float64
	}{
		{nil, .5, 0},
		{[]float64{7}, .9, 7},
		{[]float64{1, 2, 3, 4}, .5, 2.5},
		{[]float64{1, 2, 3, 4, 5}, .5, 3},
		{[]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, .9, 9.1},
		{[]float64{10, 20}, 1, 20},
		{[]float64{10, 20}, 0, 10},
	} {
		if got := percentile(tc.v, tc.p); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("percentile(%v, %v) = %v, want %v", tc.v, tc.p, got, tc.want)
		}
	}
}

// TestPoolReportAddsUpAgents: an agent's re-places add up to one agent, run
// time is cut to the range, waits and outcomes land in their days.
func TestPoolReportAddsUpAgents(t *testing.T) {
	day := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	h := time.Hour
	placements := []QueuedPlacement{
		// a: preempted after 2 h on day 1, re-placed, ran 1 h more and was released.
		{Placement: run("a", "r1", "n1", day.Add(10*h), time.Minute, 2*h, hubapi.PoolReleased, hubapi.PoolLeftDraining)},
		{Placement: run("a", "r1", "n2", day.Add(12*h+time.Minute), 3*time.Minute, h, hubapi.PoolReleased, hubapi.PoolLeftIdle)},
		// b: began the day before the range; only its 2 h inside count.
		{Placement: run("b", "r2", "n1", day.Add(-3*h), 0, 5*h, hubapi.PoolReleased, hubapi.PoolLeftReleased)},
		// c: cancelled while queued on day 2: placed, never ran.
		{Placement: run("c", "r1", "", day.Add(30*h), -1, 10*time.Minute, hubapi.PoolCancelled, "")},
		// d: still running on day 2, since 4 h before now.
		{Placement: run("d", "r3", "n2", day.Add(40*h), 5*time.Minute, 0, hubapi.PoolClaimed, "")},
	}
	now := day.Add(44*h + 5*time.Minute)
	rep := buildPoolReport(poolReportInput{Placements: placements, From: day, To: day.AddDate(0, 0, 2), Loc: time.UTC, Now: now})

	tot := rep.Totals
	if tot.Agents != 4 || tot.Placements != 5 || tot.Runs != 4 || tot.Replaces != 1 || tot.Preemptions != 1 {
		t.Errorf("counts = %+v", tot)
	}
	// a 3 h, b 2 h, d 4 h.
	if tot.RunSeconds != 9*3600 || tot.RunSecondsDay != 9*3600/2 {
		t.Errorf("run time = %v (%v a day)", tot.RunSeconds, tot.RunSecondsDay)
	}
	if tot.MeanAgent != 3*3600 || tot.MedianAgent != 3*3600 || math.Abs(tot.P90Agent-3.8*3600) > 1e-6 || tot.MeanRun != 9*3600/4 {
		t.Errorf("per agent = %+v", tot)
	}
	// Waits in range: a's 1 and 3 min, d's 5 min (b's run began before it).
	if tot.WaitMedian != 180 || math.Abs(tot.WaitP90-(180+.8*120)) > 1e-6 {
		t.Errorf("waits = %v, %v", tot.WaitMedian, tot.WaitP90)
	}
	// No two runs overlap: a's second began 3 min after its first ended.
	if tot.PeakRunners != 1 || tot.PeakNodes != 1 {
		t.Errorf("peaks = %d runners, %d nodes", tot.PeakRunners, tot.PeakNodes)
	}

	if len(rep.Periods) != 2 {
		t.Fatalf("periods = %d", len(rep.Periods))
	}
	d1, d2 := rep.Periods[0], rep.Periods[1]
	if d1.Agents != (hubapi.PoolReportOutcomes{Released: 2}) || d2.Agents != (hubapi.PoolReportOutcomes{Cancelled: 1, Running: 1}) {
		t.Errorf("agents by day = %+v, %+v", d1.Agents, d2.Agents)
	}
	if d1.RunSeconds != 5*3600 || d1.MeanAgent != 2.5*3600 || d1.MedianAgent != 2.5*3600 || d2.RunSeconds != 4*3600 {
		t.Errorf("run time by day = %+v / %+v", d1, d2)
	}
	if d1.Left != (hubapi.PoolReportLeft{Released: 1, Idle: 1, Draining: 1}) || d2.Left != (hubapi.PoolReportLeft{}) {
		t.Errorf("left by day = %+v, %+v", d1.Left, d2.Left)
	}
	if d1.Waits != 2 || d1.WaitMedian != 120 || d2.Waits != 1 || d2.WaitMedian != 300 {
		t.Errorf("waits by day = %+v / %+v", d1, d2)
	}

	if len(rep.Agents) != 4 {
		t.Fatalf("agents = %+v", rep.Agents)
	}
	if got := rep.Agents[0]; got.Label != "d" || got.Status != hubapi.PoolClaimed || !got.LastSeen.Equal(now) {
		t.Errorf("first agent = %+v", got)
	}
	a := rep.Agents[1]
	if a.Label != "a" || a.Placements != 2 || a.Runs != 2 || a.Replaces != 1 || a.RunSeconds != 3*3600 || a.MeanRun != 1.5*3600 || a.MedianRun != 1.5*3600 || a.MeanWait != 120 {
		t.Errorf("a = %+v", a)
	}
	if c := rep.Agents[3]; c.Label != "c" || c.Runs != 0 || c.RunSeconds != 0 || c.Status != hubapi.PoolCancelled {
		t.Errorf("c = %+v", c)
	}
	// 1 h, 2 h, d's 4 h so far, and b's 5 h (in full, not cut).
	if want := []int{0, 0, 0, 1, 1, 1, 1, 0, 0}; !reflect.DeepEqual(rep.Durations, want) {
		t.Errorf("durations = %v, want %v", rep.Durations, want)
	}
	if len(rep.Repos) != 3 || rep.Repos[0].Repo != "r3" || rep.Repos[1] != (hubapi.PoolReportRepo{Repo: "r1", Agents: 2, Runs: 2, RunSeconds: 3 * 3600}) || rep.Other != nil {
		t.Errorf("repos = %+v", rep.Repos)
	}
}

// TestPoolReportConcurrency: the hourly peaks of runners and of distinct
// nodes, swept from the runners' claims to their ends.
func TestPoolReportConcurrency(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	m := time.Minute
	p := func(node string, from, to time.Duration) QueuedPlacement {
		return QueuedPlacement{Placement: Placement{Status: hubapi.PoolReleased, RunnerNode: node, ClaimedAt: t0.Add(from), ConnectedAt: t0.Add(from), EndedAt: t0.Add(to)}}
	}
	placements := []QueuedPlacement{
		p("n1", -30*m, 20*m), // from before the range
		p("n1", 10*m, 70*m),
		p("n2", 15*m, 25*m),   // n2 only in the first hour
		p("", 30*m, 40*m),     // a runner that didn't say its node
		p("n2", 120*m, 150*m), // one replacing the next, at the same instant:
		p("n2", 150*m, 170*m), // never two at once
		{Placement: Placement{Status: hubapi.PoolQueued}},                                                // never claimed
		{Placement: Placement{Status: hubapi.PoolClaimed, RunnerNode: "n3", ClaimedAt: t0.Add(200 * m)}}, // running now
	}
	got := concurrency(placements, t0, t0.Add(4*time.Hour), t0.Add(230*m))
	want := []hubapi.PoolReportHour{
		{Start: t0, Runners: 3, Nodes: 2},
		{Start: t0.Add(time.Hour), Runners: 1, Nodes: 1},
		{Start: t0.Add(2 * time.Hour), Runners: 1, Nodes: 1},
		{Start: t0.Add(3 * time.Hour), Runners: 1, Nodes: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("concurrency =\n%+v\nwant\n%+v", got, want)
	}
}

func TestPoolReportWeeksAndRange(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC) // a Monday
	get := func(q string) (reportRange, error) {
		v, _ := url.ParseQuery(q)
		return parseReportRange(v, now)
	}
	r, err := get("")
	if err != nil || !r.to.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)) || !r.from.Equal(r.to.AddDate(0, 0, -30)) {
		t.Errorf("default = %+v, %v", r, err)
	}
	// Brazil's evening is the next day in UTC: tz keeps it on its own day.
	r, err = get("from=2026-12-01&to=2026-12-03&tz=-180")
	if err != nil || r.from.UTC() != time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC) || r.to.UTC() != time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC) {
		t.Errorf("dates in UTC-3 = %v to %v, %v", r.from.UTC(), r.to.UTC(), err)
	}
	// A week starts on its Monday.
	r, err = get("from=2026-12-03&to=2026-12-09&group=week")
	if err != nil || !r.week || r.from != time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) {
		t.Errorf("weeks = %+v, %v", r, err)
	}
	if n := len(periodStarts(r.from, r.to, r.loc, true)); n != 2 {
		t.Errorf("weeks = %d", n)
	}
	// The console's shortcuts: Today and Yesterday are one day, from and to
	// the same date; 7 to 90 days end today.
	for _, c := range []struct {
		q        string
		from, to time.Time
	}{
		{"from=2026-12-07&to=2026-12-07", time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)},
		{"from=2026-12-06&to=2026-12-06&tz=-180", time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC), time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)},
		{"from=2026-12-01&to=2026-12-07", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)},
		{"from=2026-09-09&to=2026-12-07", time.Date(2026, 9, 9, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)},
	} {
		r, err := get(c.q)
		if err != nil || !r.from.Equal(c.from) || !r.to.Equal(c.to) {
			t.Errorf("%s = %v to %v, %v", c.q, r.from.UTC(), r.to.UTC(), err)
		}
	}
	if r, _ := get("from=2026-09-09&to=2026-12-07"); len(periodStarts(r.from, r.to, r.loc, false)) != 90 {
		t.Error("90 days aren't 90 periods")
	}
	for _, q := range []string{"group=month", "tz=x", "from=yesterday", "from=2026-12-05&to=2026-12-01", "from=2020-01-01"} {
		if _, err := get(q); err == nil {
			t.Errorf("%s: no error", q)
		}
	}
}

// TestPoolStoreReport: what the report reads, filtered by the database on
// both stores.
func TestPoolStoreReport(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		day := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
		h := time.Hour
		if err := s.CreatePoolToken(ctx, PoolToken{ID: "tok_a", Kind: hubapi.PoolTokenUser, Label: "ana", TokenHash: "ha", CreatedAt: day}); err != nil {
			t.Fatal(err)
		}
		if first, err := s.FirstNodeReport(ctx); err != nil || !first.IsZero() {
			t.Fatalf("first node of none = %v, %v", first, err)
		}
		before := put(t, s, run("old", "r1", "", day.Add(-50*h), 0, h, hubapi.PoolReleased, hubapi.PoolLeftIdle)) // ended before the range
		across := put(t, s, run("a", "r1", "", day.Add(-2*h), time.Minute, 3*h, hubapi.PoolReleased, hubapi.PoolLeftDraining))
		inside := put(t, s, run("a", "r1", "n1", day.Add(2*h), time.Minute, h, hubapi.PoolReleased, hubapi.PoolLeftIdle))
		failed := put(t, s, run("b", "r2", "n2", day.Add(3*h), time.Minute, h, hubapi.PoolFailed, ""))
		bob := run("c", "r2", "n1", day.Add(4*h), time.Minute, 0, hubapi.PoolClaimed, "") // running
		bob.TokenID, bob.RunnerArch, bob.RunnerVersion = "tok_b", "amd64", "1.3.0"
		running := put(t, s, bob)
		put(t, s, run("late", "r1", "", day.Add(30*h), 0, h, hubapi.PoolReleased, "")) // after the range

		ids := func(f PoolReportFilter) []string {
			t.Helper()
			f.From, f.To = day, day.Add(24*h)
			got, err := s.ReportPlacements(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			out := []string{}
			for _, p := range got {
				out = append(out, p.ID)
			}
			return out
		}
		for _, tc := range []struct {
			f    PoolReportFilter
			want []string
		}{
			{PoolReportFilter{}, []string{across.ID, inside.ID, failed.ID, running.ID}},
			{PoolReportFilter{Repo: "r2"}, []string{failed.ID, running.ID}},
			{PoolReportFilter{Label: "a"}, []string{across.ID, inside.ID}},
			{PoolReportFilter{TokenID: "tok_b"}, []string{running.ID}},
			{PoolReportFilter{Status: hubapi.PoolFailed}, []string{failed.ID}},
			{PoolReportFilter{Left: hubapi.PoolLeftDraining}, []string{across.ID}},
			{PoolReportFilter{Left: hubapi.PoolFailed}, []string{failed.ID}},
			{PoolReportFilter{Node: "n1"}, []string{inside.ID, running.ID}},
			{PoolReportFilter{Arch: "amd64"}, []string{running.ID}},
			{PoolReportFilter{Version: "1.2.0", Repo: "r1"}, []string{across.ID, inside.ID}},
			{PoolReportFilter{Repo: "r9"}, []string{}},
		} {
			if got := ids(tc.f); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%+v = %v, want %v", tc.f, got, tc.want)
			}
		}
		got, err := s.ReportPlacements(ctx, PoolReportFilter{From: day, To: day.Add(24 * h), Label: "a"})
		if err != nil || got[0].TokenLabel != "ana" || got[0].Left != hubapi.PoolLeftDraining || !got[0].ConnectedAt.Equal(across.ConnectedAt) {
			t.Errorf("a placement = %+v, %v", got, err)
		}

		opts, err := s.ReportOptions(ctx, day, day.Add(24*h))
		want := hubapi.PoolReportOptions{
			Repos: []string{"r1", "r2"}, Nodes: []string{"n1", "n2"}, Arches: []string{"amd64", "arm64"}, Versions: []string{"1.2.0", "1.3.0"}, Pools: []string{"default"},
			Tokens: []hubapi.PoolReportTokenID{{ID: "tok_b", Label: ""}, {ID: "tok_a", Label: "ana"}},
		}
		if err != nil || !reflect.DeepEqual(opts, want) {
			t.Errorf("options = %+v, %v\nwant %+v", opts, err, want)
		}
		if first, err := s.FirstNodeReport(ctx); err != nil || !first.Equal(inside.ClaimedAt) {
			t.Errorf("first node = %v, %v; want %v", first, err, inside.ClaimedAt)
		}

		// The metrics' totals: every placement kept.
		tot, err := s.PoolTotals(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if tot.Ended[hubapi.PoolReleased] != 4 || tot.Ended[hubapi.PoolFailed] != 1 || tot.Left[hubapi.PoolLeftIdle] != 2 || tot.Left[hubapi.PoolLeftDraining] != 1 {
			t.Errorf("ended = %v, left = %v", tot.Ended, tot.Left)
		}
		// Ended runs: old 1 h, across 3 h, inside 1 h, failed 1 h, late 1 h.
		if tot.Runs != 5 || tot.RunSeconds != 7*3600 {
			t.Errorf("runs = %d, %v s", tot.Runs, tot.RunSeconds)
		}
		// Waits: 0 for old and late, 1 min for the 4 others.
		if tot.Waits != 6 || tot.WaitSeconds != 4*60 || !reflect.DeepEqual(tot.WaitCounts, []int{2, 2, 2, 6, 6, 6, 6, 6, 6}) {
			t.Errorf("waits = %d, %v s, %v", tot.Waits, tot.WaitSeconds, tot.WaitCounts)
		}
		_ = before
	})
}

// TestPoolRetention: by default the hub forgets no placement, so the report
// sees every one and a retry with an old key still finds its placement;
// with a retention, upkeep prunes what ended before it.
func TestPoolRetention(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h, owner := adminHub(t, s)
		p, _ := h.place(h.token, "old")
		if code := status(h.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil)); code != http.StatusOK {
			t.Fatalf("ending = %d", code)
		}
		old := time.Now().Add(-100 * 24 * time.Hour)
		h.sql(`UPDATE pool_placements SET created_at = ?, ended_at = ? WHERE id = ?`, millis(old), millis(old.Add(time.Hour)), p.ID)
		_ = h.do("GET", hubapi.PathPoolStats, owner, nil).Body.Close() // runs upkeep
		if again, code := h.place(h.token, "old"); code != http.StatusOK || again.ID != p.ID {
			t.Errorf("the same key after 100 days = %d, %s; want %s", code, again.ID, p.ID)
		}
		page := decode[hubapi.PoolHistory](t, h.do("GET", hubapi.PathPoolHistory, owner, nil), 200)
		if page.Total != 1 || page.KeptDays != 0 {
			t.Errorf("history = %+v", page)
		}

		h.server.PoolRetention = 90 * 24 * time.Hour
		h.sql(`SELECT 1`) // and upkeep may run again
		_ = h.do("GET", hubapi.PathPoolStats, owner, nil).Body.Close()
		page = decode[hubapi.PoolHistory](t, h.do("GET", hubapi.PathPoolHistory, owner, nil), 200)
		if page.Total != 0 || page.KeptDays != 90 {
			t.Errorf("history with 90 days kept = %+v", page)
		}
		// Too short a retention still keeps a day.
		h.server.PoolRetention = time.Minute
		if got := h.server.keptDays(); got != 1 {
			t.Errorf("kept days of a minute = %d", got)
		}
	})
}

func TestPoolReportEndpoint(t *testing.T) {
	h, owner := adminHub(t, nil)
	h.server.PoolMax = 10
	someone := h.signIn("someone@example.com")
	if code := status(h.do("GET", hubapi.PathPoolReport, someone, nil)); code != http.StatusForbidden {
		t.Errorf("as someone else = %d", code)
	}
	if code := status(h.do("GET", hubapi.PathPoolReport, h.token, nil)); code != http.StatusUnauthorized {
		t.Errorf("with a pool token = %d", code)
	}
	running, _ := h.place(h.token, "running")
	session, _, err := h.fakeRunner(h.claimOn("pod-1", "node-1").RunnerToken)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	h.waitStatus(running.ID, hubapi.PoolConnected)
	h.place(h.token, "queued")

	rep := decode[hubapi.PoolReport](t, h.do("GET", hubapi.PathPoolReport+"?group=day", owner, nil), 200)
	if rep.Totals.Agents != 2 || rep.Totals.Runs != 1 || rep.Totals.PeakRunners != 1 || rep.Totals.PeakNodes != 1 || rep.MaxRunners != 10 || rep.NodesSince == nil {
		t.Errorf("report = %+v", rep.Totals)
	}
	if len(rep.Periods) != 30 || len(rep.Agents) != 2 || len(rep.Options.Nodes) != 1 || rep.Options.Tokens[0].Label != "ana" {
		t.Errorf("report: %d periods, agents %+v, options %+v", len(rep.Periods), rep.Agents, rep.Options)
	}
	rep = decode[hubapi.PoolReport](t, h.do("GET", hubapi.PathPoolReport+"?agent=agentbox/queued", owner, nil), 200)
	if rep.Totals.Agents != 1 || rep.Totals.Runs != 0 || rep.Agents[0].Status != hubapi.PoolQueued {
		t.Errorf("one agent = %+v", rep.Totals)
	}
	for _, q := range []string{"?status=queued", "?left=bored", "?group=year", "?from=x"} {
		if code := status(h.do("GET", hubapi.PathPoolReport+q, owner, nil)); code != http.StatusBadRequest {
			t.Errorf("report%s = %d", q, code)
		}
	}

	// The console has a Report tab beside History.
	resp := h.do("GET", "/hub/agents?tab=report", owner, nil)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), `id="tab-report"`) {
		t.Error("the agents page has no report tab")
	}

	// And the metrics, on their own handler.
	rec := &recorder{header: http.Header{}}
	req, _ := http.NewRequest("GET", "/metrics", nil)
	h.server.MetricsHandler().ServeHTTP(rec, req)
	for _, want := range []string{
		`agentbox_pool_runners{state="running"} 1`, `agentbox_pool_runners{state="queued"} 1`, "agentbox_pool_nodes 1",
		"agentbox_pool_max_runners 10", `agentbox_pool_pool_runners{pool="default",state="running"} 1`, `agentbox_pool_pool_nodes{pool="default"} 1`, `agentbox_pool_queue_wait_seconds_bucket{le="+Inf"} 1`, "agentbox_pool_runs_total 0",
		`agentbox_pool_placements_ended_total{status="released"} 0`, "# TYPE agentbox_pool_run_seconds_total counter",
	} {
		if !strings.Contains(rec.body.String(), want) {
			t.Errorf("metrics lack %q:\n%s", want, rec.body.String())
		}
	}
}

type recorder struct {
	header http.Header
	code   int
	body   strings.Builder
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *recorder) WriteHeader(code int)        { r.code = code }
