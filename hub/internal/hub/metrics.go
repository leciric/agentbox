package hub

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"agentbox/hubapi"
)

// MetricsHandler serves the agent pool's metrics in Prometheus' text format
// at /metrics. It isn't on the hub's own handler: agentbox-hub serves it on
// its own address (--metrics-listen), off by default, so a hub behind a
// public ingress never shows it there. It needs no sign-in; it says only
// counts, no names.
//
// Counts come from the placements the hub keeps: with a retention
// (PoolRetention) they drop as old ones are pruned, which Prometheus reads
// as a counter reset.
func (s *Server) MetricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		body, err := s.metrics(r)
		if err != nil {
			s.logRequestErr(r, "serving metrics: %v", err)
			http.Error(w, "the hub can't read its database", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(body))
	})
	return mux
}

func (s *Server) metrics(r *http.Request) (string, error) {
	totals, err := s.Store.PoolTotals(r.Context())
	if err != nil {
		return "", err
	}
	now, err := s.poolNow(r.Context())
	if err != nil {
		return "", err
	}
	var b strings.Builder
	metric := func(name, kind, help string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

	metric("agentbox_pool_placements_ended_total", "counter", "Placements that ended, by status.")
	for _, st := range []string{hubapi.PoolReleased, hubapi.PoolCancelled, hubapi.PoolFailed} {
		fmt.Fprintf(&b, "agentbox_pool_placements_ended_total{status=%q} %d\n", st, totals.Ended[st])
	}
	metric("agentbox_pool_runner_left_total", "counter", "Runners that left their placement, by why (draining is mostly a spot eviction).")
	reasons := []string{hubapi.PoolLeftReleased, hubapi.PoolLeftIdle, hubapi.PoolLeftDraining, hubapi.PoolLeftVanished}
	for k := range totals.Left {
		if !slices.Contains(reasons, k) {
			reasons = append(reasons, k)
		}
	}
	for _, k := range reasons {
		fmt.Fprintf(&b, "agentbox_pool_runner_left_total{reason=%q} %d\n", k, totals.Left[k])
	}
	metric("agentbox_pool_runs_total", "counter", "Placements whose runner connected, and that ended.")
	fmt.Fprintf(&b, "agentbox_pool_runs_total %d\n", totals.Runs)
	metric("agentbox_pool_run_seconds_total", "counter", "Run time of the runs that ended, from their runner connecting to their end.")
	fmt.Fprintf(&b, "agentbox_pool_run_seconds_total %s\n", num(totals.RunSeconds))
	metric("agentbox_pool_queue_wait_seconds", "histogram", "Time from a placement's queueing to its runner connecting.")
	for i, le := range WaitBuckets {
		fmt.Fprintf(&b, "agentbox_pool_queue_wait_seconds_bucket{le=%q} %d\n", num(le), totals.WaitCounts[i])
	}
	fmt.Fprintf(&b, "agentbox_pool_queue_wait_seconds_bucket{le=\"+Inf\"} %d\n", totals.Waits)
	fmt.Fprintf(&b, "agentbox_pool_queue_wait_seconds_sum %s\n", num(totals.WaitSeconds))
	fmt.Fprintf(&b, "agentbox_pool_queue_wait_seconds_count %d\n", totals.Waits)

	metric("agentbox_pool_runners", "gauge", "Placements now, by state: queued (no runner yet), starting (claimed, not connected), running (connected).")
	fmt.Fprintf(&b, "agentbox_pool_runners{state=\"queued\"} %d\n", now.Queued)
	fmt.Fprintf(&b, "agentbox_pool_runners{state=\"starting\"} %d\n", now.Starting)
	fmt.Fprintf(&b, "agentbox_pool_runners{state=\"running\"} %d\n", now.Running)
	metric("agentbox_pool_nodes", "gauge", "Distinct Kubernetes nodes the connected runners report being on.")
	fmt.Fprintf(&b, "agentbox_pool_nodes %d\n", now.Nodes)
	if max := s.poolMax(); max > 0 {
		metric("agentbox_pool_max_runners", "gauge", "The most runner pods the pool runs at once, as the hub was told.")
		fmt.Fprintf(&b, "agentbox_pool_max_runners %d\n", max)
	}
	// The same, by named pool (pools.go).
	metric("agentbox_pool_pool_runners", "gauge", "Placements now, by pool and state, as agentbox_pool_runners.")
	for _, p := range now.Pools {
		for _, st := range []struct {
			name string
			n    int
		}{{"queued", p.Queued}, {"starting", p.Starting}, {"running", p.Running}} {
			fmt.Fprintf(&b, "agentbox_pool_pool_runners{pool=%q,state=%q} %d\n", p.Name, st.name, st.n)
		}
	}
	metric("agentbox_pool_pool_nodes", "gauge", "Distinct Kubernetes nodes the connected runners of each pool report being on.")
	for _, p := range now.Pools {
		fmt.Fprintf(&b, "agentbox_pool_pool_nodes{pool=%q} %d\n", p.Name, p.Nodes)
	}
	return b.String(), nil
}
