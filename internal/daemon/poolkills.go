package daemon

import (
	"context"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

// A pool agent's machine is a runner pod on a Kubernetes node shared with
// other runners, with no memory limit of its own: when the node runs out, the
// kernel's OOM killer takes one of its processes, the agent's work first
// (internal/runner's oomGuard raises it). Its runner counts the kills
// (memory.events' oom_kill) and the likeliest victim in its Usage, which the
// memory watch reads here and tells the agent as it tells one in this VM
// (tellKilled), so the model runs less at once rather than the same again.

// poolKillAge is how old a pod's report may be for the memory watch: the
// usage loop refreshes it anyway, and a kill told a few seconds late still
// comes before the model has run the command again.
const poolKillAge = 4 * time.Second

// poolKills is what the memory watch last read from a pool machine's runner.
type poolKills struct {
	pod   string
	kills int64
}

// onPool is whether instance is a pool agent's machine.
func (s *Server) onPool(instance string) bool {
	if s.isPool != nil {
		return s.isPool(instance)
	}
	return s.poolMachine(instance)
}

// poolReport is a pool machine's latest Usage; ok is false for a machine
// that isn't on a pool, or whose runner didn't answer.
func (s *Server) poolReport(ctx context.Context, instance string) (runnerapi.Usage, bool) {
	if s.poolUsage != nil {
		return s.poolUsage(ctx, instance)
	}
	if !s.poolMachine(instance) {
		return runnerapi.Usage{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	u, err := s.pools.Usage(ctx, instance, poolKillAge)
	return u, err == nil
}

// watchPoolKills reads the OOM kills of each pool agent's runner pod and
// tells the agent of new ones. One at a time: a slow hub skips ticks rather
// than piling them up.
func (s *Server) watchPoolKills(ctx context.Context, agents []state.Agent) {
	if !s.poolWatching.CompareAndSwap(false, true) {
		return
	}
	defer s.poolWatching.Store(false)
	for _, a := range agents {
		u, ok := s.poolReport(ctx, a.Instance)
		if !ok {
			continue
		}
		now := poolKills{pod: u.Limits.Pod, kills: u.OOMKills}
		s.mu.Lock()
		seen, known := s.poolSeen[a.Instance]
		s.poolSeen[a.Instance] = now
		if known && seen.pod != now.pod {
			// A new runner, whose count starts at 0: every kill in it is new.
			seen = poolKills{pod: now.pod}
		}
		rose := known && now.kills > seen.kills
		if rose {
			s.oomAt[a.Instance] = time.Now()
		}
		s.mu.Unlock()
		if !known {
			if now.kills > 0 {
				s.logf("memory: %s: %d of its runner pod's processes had been killed for memory before this daemon first looked", a.Ref(), now.kills)
			}
			continue
		}
		if !rose {
			continue
		}
		n := now.kills - seen.kills
		s.countOOMKills(n)
		k := killCause{pool: true, node: u.Limits.Node, nodeMemory: u.Limits.NodeMemory}
		if v := u.OOMVictim; v != nil && v.Kills == now.kills {
			k.victim = &agent.OOMVictim{Name: v.Name, PID: v.PID, RSS: v.Memory}
		}
		go s.tellKilled(context.WithoutCancel(ctx), a, n, k)
	}
}
