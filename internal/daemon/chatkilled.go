package daemon

import (
	"fmt"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/state"
)

// Every kill AgentBox causes or sees is logged with its cause. An agent's
// chat that dies of SIGKILL says only "Claude Code exited (exit status 137):
// Killed" (the shell it runs under, in its machine, naming the signal), and
// in a week of logs 15 did with nothing beside them saying why: the lines
// that name a kill for memory are the memory watch's, written seconds later
// and only for a kill it counted (tellKilled), and the thrash kill's
// (watchThrash). So as such a chat exits, chatKilledWhy looks at everything
// the daemon knows right then and the chat logs it (chat.Process.ExitCause),
// whatever it finds, nothing included: "no cause known" with the machine's
// counters is what tells an agent's own `pkill -9 node` from a kill nobody
// counted.

// killNote is a kill of AgentBox's own in a machine: the thrash kill's.
type killNote struct {
	at     time.Time
	victim agent.OOMVictim
	how    string
}

// noteKill remembers that AgentBox killed victim in instance's machine, and
// how, for the chat that exits next to say.
func (s *Server) noteKill(instance string, victim agent.OOMVictim, how string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastKill[instance] = killNote{at: time.Now(), victim: victim, how: how}
	s.oomAt[instance] = time.Now()
}

// wasKilled says whether an adapter's exit (its Wait error) was by SIGKILL.
func wasKilled(waitErr error) bool {
	if waitErr == nil {
		return false
	}
	msg := strings.ToLower(waitErr.Error())
	return strings.Contains(msg, "exit status 137") || strings.Contains(msg, "signal: killed") || strings.Contains(msg, "sigkill")
}

// chatKilledWhy is what the daemon knows about an agent's AI tool having
// been killed (waitErr: exit status 137), for the log: AgentBox stopping its
// machine, AgentBox's thrash kill, the kernel's OOM killer in its machine
// (with the limit the memory watch names after), or nothing, said with what
// its machine's counters read. "" for an exit that wasn't a kill.
func (s *Server) chatKilledWhy(a state.Agent, waitErr error) string {
	if !wasKilled(waitErr) {
		return ""
	}
	if s.stopExpected(a.Ref()) {
		return "AgentBox was stopping its machine on purpose, which ends everything in it"
	}
	s.mu.Lock()
	note, noted := s.lastKill[a.Instance]
	seen, known := s.oomSeen[a.Instance]
	oomAt := s.oomAt[a.Instance]
	s.mu.Unlock()
	if noted && time.Since(note.at) < lostWindow {
		return fmt.Sprintf("AgentBox's own %s kill took `%s` (pid %d, %s) in its machine %s before, for memory",
			note.how, note.victim.Name, note.victim.PID, agent.HumanBytes(note.victim.RSS), time.Since(note.at).Round(time.Second))
	}
	var now agent.MemoryCounts
	read := false
	if s.memoryEvents != nil && a.Instance != "" {
		now, read = s.memoryEvents(a.Instance)
	}
	rose := read && known && now.Kills > seen.Kills
	if rose || (!oomAt.IsZero() && time.Since(oomAt) < lostWindow) {
		what := "a process"
		if s.onPool(a.Instance) {
			// A runner pod: its runner counted the kill (poolkills.go).
			return "the kernel's OOM killer killed " + what + " in its runner pod for its Kubernetes node's memory, in the last " + lostWindow.String()
		}
		if s.oomVictim != nil {
			if v, ok := s.oomVictim(a.Instance); ok {
				what = fmt.Sprintf("`%s` (pid %d, using %s), the last it killed there,", v.Name, v.PID, agent.HumanBytes(v.RSS))
			}
		}
		whose := "the VM's memory, or the limit every agent shares"
		if read && known && now.OwnLimit > seen.OwnLimit {
			whose = fmt.Sprintf("its machine's own limit of %s", agent.HumanBytes(now.Limit))
		}
		return fmt.Sprintf("the kernel's OOM killer killed %s in its machine for %s (oom_kill now %d)", what, whose, now.Kills)
	}
	counters := "its machine's cgroup can't be read (stopped?)"
	if read {
		counters = fmt.Sprintf("its machine's memory.events counts %d oom_kill, none new, and %d times at its own limit of %s",
			now.Kills, now.OwnLimit, agent.HumanBytes(now.Limit))
	}
	return "no cause known to AgentBox: not stopped by it, not its thrash kill, and no kill for memory in its machine in the last " +
		lostWindow.String() + " (" + counters + "); something inside the machine sent SIGKILL, such as a command of the agent's own (pkill, kill -9, a container or test runner cleaning up)"
}
