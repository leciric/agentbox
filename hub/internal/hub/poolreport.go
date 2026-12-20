package hub

import (
	"cmp"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/hubapi"
)

// The pool's report (hubapi.PathPoolReport): the store picks the placements
// in the range with SQL both databases speak, and buildPoolReport adds them
// up here, so percentiles and the node sweep work the same on either.

// poolReportInput is what buildPoolReport adds up.
type poolReportInput struct {
	Placements []QueuedPlacement
	From, To   time.Time // To exclusive; both at a period's start in Loc
	Loc        *time.Location
	Week       bool
	Now        time.Time
}

// runStart is when a placement's runner first connected, as near as the
// database tells: connected_at is when its tunnel last came up, so a runner
// that dropped and dialed again moved it. A claimed runner connects within
// claimLease of its claim or the claim is taken back, so a connected_at
// later than that is a reconnection, and the claim is the closer start.
func runStart(p Placement) time.Time {
	switch {
	case p.ConnectedAt.IsZero():
		return time.Time{}
	case !p.ClaimedAt.IsZero() && p.ConnectedAt.After(p.ClaimedAt.Add(claimLease)):
		return p.ClaimedAt
	}
	return p.ConnectedAt
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// endOr is when p ended, or now if it hasn't.
func endOr(p Placement, now time.Time) time.Time {
	if p.EndedAt.IsZero() {
		return now
	}
	return p.EndedAt
}

// overlap is how long [a, b) and [c, d) share.
func overlap(a, b, c, d time.Time) time.Duration {
	start, end := a, b
	if c.After(start) {
		start = c
	}
	if d.Before(end) {
		end = d
	}
	return max(0, end.Sub(start))
}

// percentile is the p-th (0 to 1) percentile of sorted values, interpolated
// between the closest ranks; 0 of none.
func percentile(sorted []float64, p float64) float64 {
	switch len(sorted) {
	case 0:
		return 0
	case 1:
		return sorted[0]
	}
	rank := p * float64(len(sorted)-1)
	lo := int(math.Floor(rank))
	if lo >= len(sorted)-1 {
		return sorted[len(sorted)-1]
	}
	return sorted[lo] + (sorted[lo+1]-sorted[lo])*(rank-float64(lo))
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	var sum float64
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

// sortedValues is a map's values, sorted.
func sortedValues(m map[string]float64) []float64 {
	out := make([]float64, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	slices.Sort(out)
	return out
}

// periodStarts are the starts of the days or weeks (from Monday) in [from,
// to), from's own first.
func periodStarts(from, to time.Time, loc *time.Location, week bool) []time.Time {
	t := from.In(loc)
	t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	if week {
		t = t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7))
	}
	var out []time.Time
	for ; t.Before(to); t = next(t, week) {
		out = append(out, t)
	}
	return out
}

func next(t time.Time, week bool) time.Time {
	if week {
		return t.AddDate(0, 0, 7)
	}
	return t.AddDate(0, 0, 1)
}

// periodOf is the index of the period t is in, or -1 outside the range.
func periodOf(starts []time.Time, to, t time.Time) int {
	if len(starts) == 0 || t.Before(starts[0]) || !t.Before(to) {
		return -1
	}
	i, found := slices.BinarySearchFunc(starts, t, func(s, t time.Time) int { return s.Compare(t) })
	if found {
		return i
	}
	return i - 1
}

type agentAcc struct {
	out   hubapi.PoolReportAgent
	runs  []float64
	waits []float64
	last  Placement // its newest placement
}

func buildPoolReport(in poolReportInput) hubapi.PoolReport {
	group := "day"
	if in.Week {
		group = "week"
	}
	rep := hubapi.PoolReport{From: in.From, To: in.To, Group: group, Repos: []hubapi.PoolReportRepo{}, Agents: []hubapi.PoolReportAgent{}}
	starts := periodStarts(in.From, in.To, in.Loc, in.Week)
	if len(starts) > 0 && starts[0].Before(in.From) {
		rep.From = starts[0] // a week starts on its Monday
	}
	from := rep.From
	// Nothing runs after now: the range's end, for run time, is the earlier.
	until := earliest(in.To, in.Now)
	periodEnd := func(i int) time.Time {
		if i+1 < len(starts) {
			return starts[i+1]
		}
		return in.To
	}
	rep.Periods = make([]hubapi.PoolReportPeriod, len(starts))
	for i, s := range starts {
		rep.Periods[i].Start = s
	}
	// Per period: each agent's run time, its newest placement there, and
	// the waits of the runs that connected there.
	periodAgentRun := make([]map[string]float64, len(starts))
	periodAgentLast := make([]map[string]Placement, len(starts))
	periodWaits := make([][]float64, len(starts))
	for i := range starts {
		periodAgentRun[i], periodAgentLast[i] = map[string]float64{}, map[string]Placement{}
	}

	agents := map[string]*agentAcc{}
	repos := map[string]*hubapi.PoolReportRepo{}
	repoAgents := map[string]map[string]bool{}
	var waits []float64
	rep.Durations = make([]int, len(hubapi.PoolReportDurationBins)+1)

	for _, q := range in.Placements {
		p := q.Placement
		end := endOr(p, in.Now)
		a := agents[p.Label]
		if a == nil {
			a = &agentAcc{out: hubapi.PoolReportAgent{Label: p.Label}}
			agents[p.Label] = a
		}
		a.out.Placements++
		if a.last.ID == "" || !p.CreatedAt.Before(a.last.CreatedAt) {
			a.last = p
			a.out.Repo, a.out.Token, a.out.Status = p.Repo, q.TokenLabel, p.Status
		}
		if p.EndedAt.IsZero() || end.After(a.out.LastSeen) {
			a.out.LastSeen = end
		}
		r := repos[p.Repo]
		if r == nil {
			r = &hubapi.PoolReportRepo{Repo: p.Repo}
			repos[p.Repo], repoAgents[p.Repo] = r, map[string]bool{}
		}
		repoAgents[p.Repo][p.Label] = true
		rep.Totals.Placements++

		// Which periods it was in the pool in, and how it ended there.
		for i := range starts {
			if overlap(p.CreatedAt, end, starts[i], periodEnd(i)) > 0 || (p.CreatedAt.Equal(end) && periodOf(starts, in.To, end) == i) {
				if prev, ok := periodAgentLast[i][p.Label]; !ok || !p.CreatedAt.Before(prev.CreatedAt) {
					periodAgentLast[i][p.Label] = p
				}
			}
		}
		// Why its runner left, when it did.
		if p.Status == hubapi.PoolFailed {
			if i := periodOf(starts, in.To, p.EndedAt); i >= 0 {
				rep.Periods[i].Left.Failed++
			}
		}
		if p.Left != "" {
			at := cmp.Or(p.LeftAt, p.EndedAt)
			if i := periodOf(starts, in.To, at); i >= 0 {
				l := &rep.Periods[i].Left
				switch p.Left {
				case hubapi.PoolLeftReleased:
					l.Released++
				case hubapi.PoolLeftIdle:
					l.Idle++
				case hubapi.PoolLeftDraining:
					l.Draining++
					rep.Totals.Preemptions++
				case hubapi.PoolLeftVanished:
					l.Vanished++
				}
			}
		}

		start := runStart(p)
		if start.IsZero() {
			continue
		}
		// A run: its time in the range, by period, and its wait.
		secs := overlap(start, end, from, until).Seconds()
		if i := periodOf(starts, in.To, start); i >= 0 || secs > 0 {
			a.out.Runs++
			r.Runs++
			rep.Totals.Runs++
			a.runs = append(a.runs, secs)
			a.out.RunSeconds += secs
			r.RunSeconds += secs
			rep.Totals.RunSeconds += secs
			full := end.Sub(start).Seconds()
			bin, _ := slices.BinarySearch(hubapi.PoolReportDurationBins, int(math.Ceil(full)))
			rep.Durations[bin]++
		}
		for i := range starts {
			if d := overlap(start, end, starts[i], earliest(periodEnd(i), until)); d > 0 {
				periodAgentRun[i][p.Label] += d.Seconds()
			}
		}
		if i := periodOf(starts, in.To, start); i >= 0 {
			w := max(0, start.Sub(p.CreatedAt).Seconds())
			waits = append(waits, w)
			a.waits = append(a.waits, w)
			periodWaits[i] = append(periodWaits[i], w)
		}
	}

	for i := range rep.Periods {
		per := &rep.Periods[i]
		for _, p := range periodAgentLast[i] {
			switch p.Status {
			case hubapi.PoolReleased:
				per.Agents.Released++
			case hubapi.PoolCancelled:
				per.Agents.Cancelled++
			case hubapi.PoolFailed:
				per.Agents.Failed++
			default:
				per.Agents.Running++
			}
		}
		run := sortedValues(periodAgentRun[i])
		for _, v := range run {
			per.RunSeconds += v
		}
		per.MeanAgent, per.MedianAgent = mean(run), percentile(run, .5)
		slices.Sort(periodWaits[i])
		per.Waits = len(periodWaits[i])
		per.WaitMedian, per.WaitP90 = percentile(periodWaits[i], .5), percentile(periodWaits[i], .9)
	}

	t := &rep.Totals
	t.Agents = len(agents)
	t.Replaces = t.Placements - t.Agents
	var perAgent []float64
	for _, a := range agents {
		a.out.Replaces = a.out.Placements - 1
		if a.out.Runs > 0 {
			perAgent = append(perAgent, a.out.RunSeconds)
			a.out.MeanRun = a.out.RunSeconds / float64(a.out.Runs)
			slices.Sort(a.runs)
			a.out.MedianRun = percentile(a.runs, .5)
		}
		a.out.MeanWait = mean(a.waits)
		rep.Agents = append(rep.Agents, a.out)
	}
	slices.SortFunc(rep.Agents, func(a, b hubapi.PoolReportAgent) int {
		return cmp.Or(cmp.Compare(b.RunSeconds, a.RunSeconds), b.LastSeen.Compare(a.LastSeen), strings.Compare(a.Label, b.Label))
	})
	slices.Sort(perAgent)
	t.MeanAgent, t.MedianAgent, t.P90Agent = mean(perAgent), percentile(perAgent, .5), percentile(perAgent, .9)
	if t.Runs > 0 {
		t.MeanRun = t.RunSeconds / float64(t.Runs)
	}
	slices.Sort(waits)
	t.WaitMedian, t.WaitP90 = percentile(waits, .5), percentile(waits, .9)
	if days := math.Ceil(until.Sub(from).Hours() / 24); days > 0 {
		t.RunSecondsDay = t.RunSeconds / days
	}

	all := make([]hubapi.PoolReportRepo, 0, len(repos))
	for name, r := range repos {
		r.Agents = len(repoAgents[name])
		all = append(all, *r)
	}
	slices.SortFunc(all, func(a, b hubapi.PoolReportRepo) int {
		return cmp.Or(cmp.Compare(b.RunSeconds, a.RunSeconds), cmp.Compare(b.Runs, a.Runs), strings.Compare(a.Repo, b.Repo))
	})
	if len(all) > hubapi.PoolReportTopRepos {
		other := hubapi.PoolReportRepo{}
		for _, r := range all[hubapi.PoolReportTopRepos:] {
			other.Agents += r.Agents
			other.Runs += r.Runs
			other.RunSeconds += r.RunSeconds
		}
		rep.Other = &other
		all = all[:hubapi.PoolReportTopRepos]
	}
	rep.Repos = all

	rep.Hours = concurrency(in.Placements, from, until, in.Now)
	for _, h := range rep.Hours {
		t.PeakNodes, t.PeakRunners = max(t.PeakNodes, h.Nodes), max(t.PeakRunners, h.Runners)
	}
	return rep
}

// concurrency is, for each hour in [from, until), the most runners and the
// most distinct nodes with a runner there were at once. A runner is on its
// node from its claim (its pod is up) to its placement's end; one that
// reported no node counts as a runner only.
func concurrency(placements []QueuedPlacement, from, until, now time.Time) []hubapi.PoolReportHour {
	type event struct {
		at    time.Time
		delta int
		node  string
	}
	var events []event
	for _, q := range placements {
		p := q.Placement
		start := cmp.Or(p.ClaimedAt, p.ConnectedAt)
		if start.IsZero() {
			continue
		}
		end := endOr(p, now)
		if !end.After(start) {
			continue
		}
		events = append(events, event{start, 1, p.RunnerNode}, event{end, -1, p.RunnerNode})
	}
	// Ends first at the same instant: a runner replacing another isn't two.
	slices.SortFunc(events, func(a, b event) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.delta, b.delta)) })

	hours := []hubapi.PoolReportHour{}
	runners, perNode := 0, map[string]int{}
	apply := func(e event) {
		runners += e.delta
		if e.node == "" {
			return
		}
		perNode[e.node] += e.delta
		if perNode[e.node] <= 0 {
			delete(perNode, e.node)
		}
	}
	i := 0
	for ; i < len(events) && !events[i].at.After(from); i++ {
		apply(events[i])
	}
	for h := from; h.Before(until); h = h.Add(time.Hour) {
		end := h.Add(time.Hour)
		peak := hubapi.PoolReportHour{Start: h, Runners: runners, Nodes: len(perNode)}
		for ; i < len(events) && events[i].at.Before(end); i++ {
			apply(events[i])
			peak.Runners, peak.Nodes = max(peak.Runners, runners), max(peak.Nodes, len(perNode))
		}
		hours = append(hours, peak)
	}
	return hours
}

// reportRange is the range and grouping a report's query asks for.
type reportRange struct {
	from, to time.Time
	loc      *time.Location
	week     bool
}

// parseReportRange reads from, to, tz and group (hubapi.PathPoolReport).
func parseReportRange(q interface{ Get(string) string }, now time.Time) (reportRange, error) {
	var r reportRange
	if v := q.Get("tz"); v != "" {
		mins, err := strconv.Atoi(v)
		if err != nil || mins < -14*60 || mins > 14*60 {
			return r, httpError{http.StatusBadRequest, "tz is the offset from UTC in minutes, like -180"}
		}
		r.loc = time.FixedZone("", mins*60)
	} else {
		r.loc = time.UTC
	}
	switch q.Get("group") {
	case "", "day":
	case "week":
		r.week = true
	default:
		return r, httpError{http.StatusBadRequest, "group is day or week"}
	}
	// A date is its day's start; "to" as a date takes its whole day in.
	parse := func(name string, end bool) (time.Time, error) {
		v := q.Get(name)
		if v == "" {
			return time.Time{}, nil
		}
		if t, err := time.ParseInLocation(time.DateOnly, v, r.loc); err == nil {
			if end {
				t = t.AddDate(0, 0, 1)
			}
			return t, nil
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return t, httpError{http.StatusBadRequest, name + " is a date (2026-12-01) or an RFC 3339 time"}
		}
		return t, nil
	}
	var err error
	if r.from, err = parse("from", false); err != nil {
		return r, err
	}
	if r.to, err = parse("to", true); err != nil {
		return r, err
	}
	if r.to.IsZero() {
		today := now.In(r.loc)
		r.to = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, r.loc).AddDate(0, 0, 1)
	}
	if r.from.IsZero() {
		r.from = r.to.AddDate(0, 0, -30)
	}
	if starts := periodStarts(r.from, r.to, r.loc, r.week); len(starts) > 0 {
		r.from = starts[0]
	}
	if !r.from.Before(r.to) {
		return r, httpError{http.StatusBadRequest, "from is before to"}
	}
	if r.to.Sub(r.from) > hubapi.PoolReportMaxDays*24*time.Hour {
		return r, httpError{http.StatusBadRequest, fmt.Sprintf("the range is at most %d days", hubapi.PoolReportMaxDays)}
	}
	return r, nil
}

func (s *Server) poolReport(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolAdmin(r); err != nil {
		return err
	}
	q := r.URL.Query()
	now := time.Now()
	rng, err := parseReportRange(q, now)
	if err != nil {
		return err
	}
	f := PoolReportFilter{From: rng.from, To: rng.to}
	for name, dst := range map[string]*string{
		"repo": &f.Repo, "agent": &f.Label, "token": &f.TokenID, "status": &f.Status,
		"left": &f.Left, "node": &f.Node, "arch": &f.Arch, "version": &f.Version, "pool": &f.Pool,
	} {
		*dst = maxLen(q.Get(name), 500)
	}
	if f.Status != "" && !hubapi.PoolEnded(f.Status) {
		return httpError{http.StatusBadRequest, "status is released, cancelled or failed"}
	}
	switch f.Left {
	case "", hubapi.PoolLeftReleased, hubapi.PoolLeftIdle, hubapi.PoolLeftDraining, hubapi.PoolLeftVanished, hubapi.PoolFailed:
	default:
		return httpError{http.StatusBadRequest, "left is released, idle, draining, vanished or failed"}
	}
	placements, err := s.Store.ReportPlacements(r.Context(), f)
	if err != nil {
		return err
	}
	in := poolReportInput{Placements: placements, From: rng.from, To: rng.to, Loc: rng.loc, Week: rng.week, Now: now}
	rep := buildPoolReport(in)
	rep.Pools = poolsReport(in, s.pools())
	if rep.Options, err = s.Store.ReportOptions(r.Context(), rng.from, rng.to); err != nil {
		return err
	}
	if first, err := s.Store.FirstNodeReport(r.Context()); err != nil {
		return err
	} else if !first.IsZero() {
		rep.NodesSince = &first
	}
	step := loadStep(rng.from, rng.to)
	steps, err := s.Store.NodeLoadSteps(r.Context(), rng.from, rng.to, step, f.Node)
	if err != nil {
		return err
	}
	rep.NodeLoad = buildNodeLoad(steps, rng.from, step)
	if err := s.peakMinutes(r.Context(), &rep.NodeLoad); err != nil {
		return err
	}
	if first, err := s.Store.FirstNodeLoad(r.Context()); err != nil {
		return err
	} else if !first.IsZero() {
		rep.NodeLoad.Since = &first
	}
	rep.KeptDays, rep.MaxRunners, rep.MaxNodes = s.keptDays(), s.poolMax(), s.poolMaxNodes()
	return writeJSON(w, http.StatusOK, rep)
}

// poolsReport splits a report's placements by pool: each pool the hub
// serves, in its order, then the others any placement was in, by name.
// Each pool's figures are its own report's totals.
func poolsReport(in poolReportInput, pools []HubPool) []hubapi.PoolReportPool {
	byPool := map[string][]QueuedPlacement{}
	for _, q := range in.Placements {
		name := poolOr(q.Pool)
		byPool[name] = append(byPool[name], q)
	}
	var others []string
	for name := range byPool {
		if !slices.ContainsFunc(pools, func(p HubPool) bool { return p.Name == name }) {
			others = append(others, name)
		}
	}
	slices.Sort(others)
	for _, name := range others {
		pools = append(pools, HubPool{Name: name})
	}
	out := make([]hubapi.PoolReportPool, 0, len(pools))
	for i, hp := range pools {
		in := in
		in.Placements = byPool[hp.Name]
		r := buildPoolReport(in)
		p := hubapi.PoolReportPool{Name: hp.Name, Configured: i < len(pools)-len(others), PoolDescriptor: hp.PoolDescriptor,
			Agents: r.Totals.Agents, Placements: r.Totals.Placements, Runs: r.Totals.Runs, RunSeconds: r.Totals.RunSeconds,
			PeakRunners: r.Totals.PeakRunners, PeakNodes: r.Totals.PeakNodes}
		for _, h := range r.Hours {
			p.NodeHours += h.Nodes
		}
		if hp.Cost != nil {
			p.Cost = float64(p.NodeHours) * hp.Cost.SpotPerHour
		}
		out = append(out, p)
	}
	return out
}
