package chv

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"agentbox/internal/api"
)

// The host's last resort (memDecision.Shed): with the host under its floor
// for a few seconds, the supervisor stops an agent, through the daemon's
// API, as any client could:
//
//  1. GET /v1/usage/memory: each agent's machine, what its cgroup holds
//     (api.MemoryUsageAgent.Memory) and whether the daemon knows it to be
//     idle (Idle).
//  2. The idle agent holding the most, running or paused; a busy one, the
//     one holding the most, only when none is idle (shedPick). It was the
//     one holding the most of all, which is usually the one working: its
//     turn was lost while agents nobody was using kept their memory. A
//     daemon from before 2 Dec 2026 says no agent is idle, and gets the
//     old choice. POST /v1/agents/{project}/{agent}/pause first, when it
//     runs, which freezes it at once, so it takes no more while it stops.
//  3. POST /v1/agents/{project}/{agent}/stop?why=…: the daemon stops its chat
//     saying why, and its machine (30 s for the guest's own shutdown, then
//     forced, as a frozen machine can't take the signal), on purpose, so it
//     isn't resumed when the VM next starts.
//
// One agent at a time, memShedEvery apart at the soonest, while the host
// stays under its floor; the memory loop shrinks the VM by what each gives
// back.

// shedWhy is what the agent's chat is told.
const shedWhy = "the agent was stopped because the user's computer was running out of memory"

// shedAgent freezes and stops the agent shedPick names, unless one is being
// stopped already.
func (s *supervisor) shedAgent(ctx context.Context, reason string) {
	if !s.shedding.CompareAndSwap(false, true) {
		return
	}
	defer s.shedding.Store(false)
	s.mu.Lock()
	ready := s.daemonReady
	s.mu.Unlock()
	if !ready {
		s.logf("memory: %s, but the daemon doesn't answer yet: no agent to stop", reason)
		return
	}
	client := s.daemonClient(agentsStopTimeout)
	var usage api.MemoryUsage
	if err := daemonJSON(ctx, client, http.MethodGet, "/v1/usage/memory", &usage); err != nil {
		s.logf("memory: %s, and the daemon can't say which agent holds the most: %v", reason, err)
		return
	}
	a, ok := shedPick(usage.Agents)
	if !ok {
		s.logf("memory: %s, and no agent runs to stop", reason)
		return
	}
	project, name, _ := strings.Cut(a.Ref, "/")
	path := "/v1/agents/" + url.PathEscape(project) + "/" + url.PathEscape(name)
	which := "the most of any idle agent"
	if !a.Idle {
		which = "the most of any agent, none being idle"
	}
	s.logf("memory: %s: stopping %s, which holds %s, %s", reason, a.Ref, gib(a.Memory), which)
	if a.State == "running" {
		if err := daemonJSON(ctx, client, http.MethodPost, path+"/pause", nil); err != nil {
			s.logf("memory: freezing %s before stopping it: %v", a.Ref, err)
		}
	}
	if err := daemonJSON(ctx, client, http.MethodPost, path+"/stop?why="+url.QueryEscape(shedWhy), nil); err != nil {
		s.logf("memory: stopping %s: %v", a.Ref, err)
		return
	}
	s.logf("memory: stopped %s for this machine", a.Ref)
}

// shedPick is the agent to stop for the host: of those running or paused
// and holding memory, the idle one holding the most; with none idle, the
// busy one holding the most.
func shedPick(agents []api.MemoryUsageAgent) (api.MemoryUsageAgent, bool) {
	var held []api.MemoryUsageAgent
	for _, a := range agents {
		if (a.State == "running" || a.State == "paused") && a.Memory > 0 && strings.Contains(a.Ref, "/") {
			held = append(held, a)
		}
	}
	if len(held) == 0 {
		return api.MemoryUsageAgent{}, false
	}
	return slices.MaxFunc(held, func(a, b api.MemoryUsageAgent) int {
		if a.Idle != b.Idle {
			if a.Idle {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.Memory, b.Memory), cmp.Compare(b.Ref, a.Ref))
	}), true
}
