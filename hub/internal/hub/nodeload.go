package hub

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"agentbox/hubapi"
)

// Node load: each connected runner reports how busy its node and its own pod
// are (hubapi.PathPoolRunnerLoad), and the hub keeps one sample per node a
// minute in pool_node_load. The hub never asks Kubernetes: a node with no
// runner on it isn't seen.

// NodeLoadSample is one runner's report, for the minute At is in.
type NodeLoadSample struct {
	Node        string
	Placement   string // the runner's, which counts once a minute
	At          time.Time
	CPU, Memory float64 // the node's, 0 to 100 %
	Cores       int
	MemoryBytes int64
	PodCPU      float64 // the runner pod's, in % of one core
	PodMemory   int64
}

// NodeLoadStep is one node's samples in one step of a report's range, added
// up by the database.
type NodeLoadStep struct {
	Node              string
	Step              int64 // the step's index from the range's start
	Samples           int
	MaxCPU, MaxMemory float64
	SumCPU, SumMemory float64
	MaxRunners        int
	SumPodCPU         float64
	SumPodMemory      float64
	Cores             int
	MemoryBytes       int64
}

// NodeLoadStore keeps the nodes' load.
type NodeLoadStore interface {
	// SaveNodeLoad records a runner's sample: the first in its node's minute
	// gives the node's figures, and each runner adds its pod's to the minute
	// once; a runner's second report in a minute (two that straddled one
	// boundary and arrived inside the next) is dropped.
	SaveNodeLoad(ctx context.Context, x NodeLoadSample) error
	// NodePeakAt is the first minute in [from, to) node's cpu (or memory)
	// was value; zero when none was.
	NodePeakAt(ctx context.Context, node string, from, to time.Time, memory bool, value float64) (time.Time, error)
	// NodeLoadSteps adds up the samples in [from, to), per node and per step
	// of step from from; only node's when node isn't "".
	NodeLoadSteps(ctx context.Context, from, to time.Time, step time.Duration, node string) ([]NodeLoadStep, error)
	// FirstNodeLoad is the oldest sample kept; zero when there is none.
	FirstNodeLoad(ctx context.Context) (time.Time, error)
	// PruneNodeLoad deletes the samples before a time.
	PruneNodeLoad(ctx context.Context, before time.Time) error
}

func (s *SQLStore) SaveNodeLoad(ctx context.Context, x NodeLoadSample) error {
	minute := x.At.Truncate(time.Minute)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO pool_node_load_runners (node, at, placement) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`),
		x.Node, millis(minute), x.Placement)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err // this runner reported this minute already
	}
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO pool_node_load (node, at, cpu, memory, cores, memory_bytes, runners, pod_cpu, pod_memory)
		VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)
		ON CONFLICT (node, at) DO UPDATE SET runners = pool_node_load.runners + 1,
			pod_cpu = pool_node_load.pod_cpu + excluded.pod_cpu, pod_memory = pool_node_load.pod_memory + excluded.pod_memory`),
		x.Node, millis(minute), x.CPU, x.Memory, x.Cores, x.MemoryBytes, x.PodCPU, x.PodMemory)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) NodePeakAt(ctx context.Context, node string, from, to time.Time, memory bool, value float64) (time.Time, error) {
	col := "cpu"
	if memory {
		col = "memory"
	}
	var at sql.NullInt64
	err := s.queryRow(ctx, `SELECT MIN(at) FROM pool_node_load WHERE node = ? AND at >= ? AND at < ? AND `+col+` = ?`,
		node, millis(from), millis(to), value).Scan(&at)
	if err != nil || !at.Valid {
		return time.Time{}, err
	}
	return fromMillis(at.Int64), nil
}

func (s *SQLStore) NodeLoadSteps(ctx context.Context, from, to time.Time, step time.Duration, node string) ([]NodeLoadStep, error) {
	where, args := `at >= ? AND at < ?`, []any{millis(from), millis(to)}
	if node != "" {
		where += ` AND node = ?`
		args = append(args, node)
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT node, (at - ?) / ? AS step, COUNT(*), MAX(cpu), MAX(memory), SUM(cpu), SUM(memory),
		MAX(runners), SUM(pod_cpu), SUM(pod_memory), MAX(cores), MAX(memory_bytes)
		FROM pool_node_load WHERE `+where+` GROUP BY node, step ORDER BY node, step`),
		append([]any{millis(from), step.Milliseconds()}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []NodeLoadStep
	for rows.Next() {
		var x NodeLoadStep
		var podMem sql.NullFloat64
		if err := rows.Scan(&x.Node, &x.Step, &x.Samples, &x.MaxCPU, &x.MaxMemory, &x.SumCPU, &x.SumMemory,
			&x.MaxRunners, &x.SumPodCPU, &podMem, &x.Cores, &x.MemoryBytes); err != nil {
			return nil, err
		}
		x.SumPodMemory = podMem.Float64
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *SQLStore) FirstNodeLoad(ctx context.Context) (time.Time, error) {
	var first sql.NullInt64
	if err := s.queryRow(ctx, `SELECT MIN(at) FROM pool_node_load`).Scan(&first); err != nil {
		return time.Time{}, err
	}
	return fromMillis(first.Int64), nil
}

func (s *SQLStore) PruneNodeLoad(ctx context.Context, before time.Time) error {
	if _, err := s.exec(ctx, `DELETE FROM pool_node_load_runners WHERE at < ?`, millis(before)); err != nil {
		return err
	}
	_, err := s.exec(ctx, `DELETE FROM pool_node_load WHERE at < ?`, millis(before))
	return err
}

// runnerLoad records a connected runner's report of its node's and its pod's
// load (hubapi.PathPoolRunnerLoad), on the node it claimed with.
func (s *Server) runnerLoad(w http.ResponseWriter, r *http.Request) error {
	token := bearer(r)
	if !strings.HasPrefix(token, hubapi.RunnerTokenPrefix) {
		return httpError{http.StatusUnauthorized, "send the runner token your claim answered"}
	}
	p, err := s.Store.PlacementByRunner(r.Context(), hashToken(token))
	if errors.Is(err, ErrNotFound) {
		return httpError{http.StatusUnauthorized, "unknown runner token"}
	} else if err != nil {
		return err
	}
	var req hubapi.PoolRunnerLoad
	if err := readJSON(r, &req); err != nil {
		return err
	}
	pct := func(v float64) bool { return !math.IsNaN(v) && v >= 0 && v <= 100 }
	if !pct(req.NodeCPU) || !pct(req.NodeMemory) || math.IsNaN(req.PodCPU) || req.PodCPU < 0 || req.PodMemory < 0 {
		return httpError{http.StatusBadRequest, "nodeCPU and nodeMemory are 0 to 100, podCPU and podMemory at least 0"}
	}
	// A runner that said no node (an older chart), or a placement it no
	// longer holds, has nothing to file it under.
	if p.RunnerNode == "" || p.Status != hubapi.PoolClaimed {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	err = s.Store.SaveNodeLoad(r.Context(), NodeLoadSample{
		Node: p.RunnerNode, Placement: p.ID, At: time.Now(), CPU: req.NodeCPU, Memory: req.NodeMemory,
		Cores: max(0, req.NodeCores), MemoryBytes: max(0, req.NodeMemoryBytes), PodCPU: req.PodCPU, PodMemory: req.PodMemory,
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// loadStep is how much of a report's range each point of a node's load
// covers: a few hundred points at most across the chart.
func loadStep(from, to time.Time) time.Duration {
	switch d := to.Sub(from); {
	case d <= 2*24*time.Hour:
		return 10 * time.Minute
	case d <= 31*24*time.Hour:
		return time.Hour
	default:
		return 6 * time.Hour
	}
}

// peakMinutes narrows each node's peaks from their step to the minute.
func (s *Server) peakMinutes(ctx context.Context, nl *hubapi.PoolReportNodeLoad) error {
	step := time.Duration(nl.Step) * time.Second
	for i := range nl.Nodes {
		n := &nl.Nodes[i]
		for _, pk := range []struct {
			at     *time.Time
			value  float64
			memory bool
		}{{&n.PeakCPUAt, n.PeakCPU, false}, {&n.PeakMemoryAt, n.PeakMemory, true}} {
			at, err := s.Store.NodePeakAt(ctx, n.Node, *pk.at, pk.at.Add(step), pk.memory, pk.value)
			if err != nil {
				return err
			}
			if !at.IsZero() {
				*pk.at = at
			}
		}
	}
	return nil
}

// buildNodeLoad adds the database's steps up per node: peaks and means over
// the range, and a point per step that had a sample. A peak's time is its
// step's start, which peakMinutes narrows to the minute.
func buildNodeLoad(steps []NodeLoadStep, from time.Time, step time.Duration) hubapi.PoolReportNodeLoad {
	out := hubapi.PoolReportNodeLoad{Step: int(step / time.Second), Nodes: []hubapi.PoolReportNode{}}
	type acc struct {
		n                              hubapi.PoolReportNode
		sumCPU, sumMem, podCPU, podMem float64
	}
	nodes := map[string]*acc{}
	var order []string
	for _, x := range steps {
		a := nodes[x.Node]
		if a == nil {
			a = &acc{n: hubapi.PoolReportNode{Node: x.Node, Points: []hubapi.PoolReportLoadPoint{}}}
			nodes[x.Node] = a
			order = append(order, x.Node)
		}
		start := from.Add(time.Duration(x.Step) * step)
		a.n.Samples += x.Samples
		a.sumCPU += x.SumCPU
		a.sumMem += x.SumMemory
		a.podCPU += x.SumPodCPU
		a.podMem += x.SumPodMemory
		if x.MaxCPU > a.n.PeakCPU || a.n.PeakCPUAt.IsZero() {
			a.n.PeakCPU, a.n.PeakCPUAt = x.MaxCPU, start
		}
		if x.MaxMemory > a.n.PeakMemory || a.n.PeakMemoryAt.IsZero() {
			a.n.PeakMemory, a.n.PeakMemoryAt = x.MaxMemory, start
		}
		a.n.PeakRunners = max(a.n.PeakRunners, x.MaxRunners)
		if x.Cores > 0 {
			a.n.Cores = x.Cores
		}
		if x.MemoryBytes > 0 {
			a.n.MemoryBytes = x.MemoryBytes
		}
		a.n.Points = append(a.n.Points, hubapi.PoolReportLoadPoint{Start: start, CPU: x.MaxCPU, Memory: x.MaxMemory})
	}
	round := func(v float64) float64 { return math.Round(v*10) / 10 }
	for _, name := range order {
		a := nodes[name]
		if a.n.Samples > 0 {
			k := float64(a.n.Samples)
			a.n.MeanCPU, a.n.MeanMemory = round(a.sumCPU/k), round(a.sumMem/k)
			a.n.MeanPodCPU, a.n.MeanPodMemory = round(a.podCPU/k), int64(a.podMem/k)
		}
		slices.SortFunc(a.n.Points, func(p, q hubapi.PoolReportLoadPoint) int { return p.Start.Compare(q.Start) })
		out.Nodes = append(out.Nodes, a.n)
	}
	slices.SortFunc(out.Nodes, func(a, b hubapi.PoolReportNode) int {
		return cmp.Or(cmp.Compare(b.PeakCPU, a.PeakCPU), cmp.Compare(b.PeakMemory, a.PeakMemory), strings.Compare(a.Node, b.Node))
	})
	return out
}
