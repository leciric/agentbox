package daemon

import (
	"fmt"
	"net/http"
	"strings"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/pool"
)

// poolBench times what a user waits for with a pool agent, from here: how
// the hub and the agent's runner answer across the network this machine is
// on (pool.Bench). It only reads.
func (s *Server) poolBench(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.PoolBenchRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	name, ok := agent.PoolOf(a)
	m := s.manager(nil)
	if !ok || m.Pools == nil {
		return fmt.Errorf("%s/%s isn't on a pool", a.Project, a.Name)
	}
	if a.PoolPlacement == "" {
		return fmt.Errorf("%s/%s holds no machine on its pool: start it first", a.Project, a.Name)
	}
	c, err := m.Pools.Client(name)
	if err != nil {
		return err
	}
	opts := pool.BenchOptions{Samples: min(max(req.Samples, 0), 50)}
	out := api.PoolBench{Pool: name, Hub: c.Pool.Hub, Ops: benchOps(c.Bench(r.Context(), a.PoolPlacement, opts))}
	if req.Old && !c.Pool.Encrypted() { // an encrypted pool has no old way
		old := *c
		old.NoMux = true
		out.Old = benchOps(old.Bench(r.Context(), a.PoolPlacement, opts))
	}
	return writeJSON(w, http.StatusOK, out)
}

func benchOps(results []pool.BenchResult) []api.PoolBenchOp {
	out := make([]api.PoolBenchOp, 0, len(results))
	for _, r := range results {
		op := api.PoolBenchOp{Op: r.Op, MedianMs: r.Median().Milliseconds(), Bytes: r.Bytes, SamplesMs: []int64{}}
		for _, d := range r.Samples {
			op.SamplesMs = append(op.SamplesMs, d.Milliseconds())
		}
		if r.Err != nil {
			op.Error = strings.TrimSpace(r.Err.Error())
		}
		out = append(out, op)
	}
	return out
}
