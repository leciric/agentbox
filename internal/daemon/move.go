package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// "Continue on another machine": an agent moved, with its work and its
// conversation, between this machine and a pool (agent.Manager.Move). The
// agent stays the same agent — the same row, chat, timeline, pull request
// watch, review and notices — so nothing of those has to follow it; only its
// machine is swapped. The daemon's half is the chat around it: its turn ended
// before the machine is frozen, messages held while it moves, and afterwards
// either the session resumed there (Claude Code, whose session file came
// along) or a new one told the conversation (movedChats), and a turn the
// move cut short carried on.

// move is POST /v1/agents/{project}/{agent}/move, and the lead's
// /v1/project/agents/{agent}/move (move_agent).
func (s *Server) move(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	var req api.MoveRequest
	if errors.Is(err, state.ErrNotFound) {
		// One of the user's other computers' agents, carried on here.
		if rerr := readJSON(r, &req); rerr != nil {
			return rerr
		}
		if handled, cerr := s.startContinueHere(w, r, r.PathValue("project"), r.PathValue("agent"), req.To); handled {
			return cerr
		}
	}
	if err != nil {
		return err
	}
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.To == "" {
		return fmt.Errorf("say where to move %s: \"local\", \"pool:<name>\" or a paired AgentBox", a.Ref())
	}
	if err := s.diskRefusal("moving " + a.Ref()); err != nil {
		return err
	}
	if c, err := s.moveTarget(req.To); err != nil {
		return err
	} else if c != nil {
		return s.startMoveToPeer(w, r, a, c)
	}
	// What can be refused before its turn is ended is refused now.
	if _, err := s.manager(nil).CheckMove(r.Context(), a, req.To); err != nil {
		return err
	}
	return s.startJob(w, "move", a.Ref(), func(ctx context.Context, log io.Writer) (any, error) {
		return s.moveAgent(ctx, log, a.Project, a.Name, req.To)
	})
}

// moveAgent moves project/name to the placement to, as a job writing to log.
func (s *Server) moveAgent(ctx context.Context, log io.Writer, project, name, to string) (api.MoveResult, error) {
	a, err := s.store.Agent(ctx, project, name)
	if err != nil {
		return api.MoveResult{}, err
	}
	ref := a.Ref()
	if !s.startMoving(ref) {
		return api.MoveResult{}, fmt.Errorf("%s is moving already", ref)
	}
	defer s.doneMoving(ref)
	// Stops of it wait for the move, and its AI tool exiting is no crash.
	done := s.markStopping(ref)
	defer done()
	s.expectStop(ref)
	midTurn := s.chat.Busy(a)
	from := agent.PlacementName(agent.PlacementOf(a))
	where := agent.PlacementName(to)
	s.chat.Stop(ref, "the agent is moving to "+where)
	s.wakeIdle(ref)
	if _, onPool := agent.PoolOf(a); onPool {
		// Its machine here is made from the base image.
		if err := s.awaitImage(ctx, log); err != nil {
			s.agentBack(ref)
			return api.MoveResult{}, err
		}
	}

	m := s.manager(log)
	res, err := m.Move(ctx, a, to)
	if moved, rerr := s.store.Agent(context.WithoutCancel(ctx), project, name); rerr == nil {
		a = moved
	}
	s.agentBack(ref)
	s.refreshAgents(ctx)
	if err != nil {
		_ = s.chat.Notice(a, fmt.Sprintf("Moving the agent to %s failed, so it stays on %s, stopped: %v", where, from, err), chat.NoticeOptions{})
		if rerr := s.chat.Release(a); rerr != nil {
			s.logf("%s: handing over what was held for it: %v", ref, rerr)
		}
		return api.MoveResult{}, err
	}
	s.countFeature(api.FeatureAgentMove)
	if !res.SessionCarried {
		s.mu.Lock()
		if s.movedChats == nil {
			s.movedChats = map[string]bool{}
		}
		s.movedChats[ref] = true
		s.mu.Unlock()
	}
	if err := s.serveAgentAPI(a.Instance); err != nil {
		s.logf("%s: serving its in-agent API: %v", ref, err)
	}
	s.touchIdle(ref)
	summary := fmt.Sprintf("Moved from %s to %s", from, where)
	s.captureEvent(ctx, a.Project, a.Name, "agent_moved", map[string]any{
		"from": res.From, "to": res.To, "head": res.Head, "wip": res.WIP, "session_carried": res.SessionCarried, "mid_turn": midTurn,
	}, "")
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: ref, Title: a.Title,
		Kind: api.AgentMoved, Summary: summary, At: time.Now(),
	})
	out := api.MoveResult{From: res.From, To: res.To, Head: res.Head, WIP: res.WIP, SessionCarried: res.SessionCarried}
	if midTurn {
		resumed, err := s.chat.ResumeMoved(a, where)
		if err != nil {
			s.logf("chat %s: resuming its turn on %s: %v", ref, where, err)
		}
		out.Resumed = resumed
	} else {
		_ = s.chat.Notice(a, movedNotice(from, where, res.SessionCarried), chat.NoticeOptions{})
	}
	if err := s.chat.Release(a); err != nil {
		s.logf("%s: handing over what was held for it: %v", ref, err)
	}
	if out.Agent, err = s.describe(ctx, a); err != nil {
		return out, err
	}
	return out, nil
}

// movedNotice is what an agent's chat says once it has moved.
func movedNotice(from, to string, carried bool) string {
	session := "Its AI tool's session came along and resumes."
	if !carried {
		session = "Its AI tool starts a new session there, told the conversation so far."
	}
	return fmt.Sprintf("You were moved from %s to %s. Your branch and your worktree, uncommitted changes and untracked files included, came along. %s "+
		"Running processes, Docker containers, anything outside the worktree, and the desktop didn't: start again what you need.", from, to, session)
}

// startMoving marks ref as moving, unless it is already.
func (s *Server) startMoving(ref string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.moving[ref] {
		return false
	}
	if s.moving == nil {
		s.moving = map[string]bool{}
	}
	s.moving[ref] = true
	return true
}

func (s *Server) doneMoving(ref string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.moving, ref)
}

// isMoving is whether ref's machine is being moved.
func (s *Server) isMoving(ref string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.moving[ref]
}

// takeMovedChat reports, once, whether ref's chat is to start a new session
// told the conversation: it moved, and its session didn't come along.
func (s *Server) takeMovedChat(ref string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	moved := s.movedChats[ref]
	delete(s.movedChats, ref)
	return moved
}
