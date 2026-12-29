package daemon

import (
	"context"
	"errors"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/agentrt"
	"agentbox/internal/chat"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// Pool agents keep working while AgentBox is closed. Their chats' adapters
// run detached in their runners (pool.Detached): the daemon keeps each one's
// id there and how far into its output it has read (state.PoolChat), lets
// it go when it stops (chat.Manager.Close), and reattaches to it as it
// starts again (reattachPoolChats), where the conversation takes in what it
// missed as though it were live (chat/adopt.go). An agent whose placement
// has ended, or whose runner no longer has the adapter, is treated as any
// agent after a restart (continueTurns).

// poolChatSaveEvery is how often a detached chat's offset is written down,
// while it moves: what a daemon that crashed, rather than stopped, replays
// a second time.
const poolChatSaveEvery = time.Second

// reattachTries and reattachWait are how a starting daemon tries to reach a
// runner before it takes the adapter for gone: the hub or the mux may be a
// moment coming back.
const (
	reattachTries   = 3
	reattachTimeout = 20 * time.Second
)

var reattachWait = 3 * time.Second

// reattachUnreachable is how long it goes on trying while the hub can't be
// reached at all, which fails at once and so uses up no try: about what three
// tries took when each waited for its own timeout.
var reattachUnreachable = 30 * time.Second

// firstRequestID is where a pool chat's requests start: above those of any
// daemon before this one, whose answers the adapter may still give
// (acp.ConnOptions.FirstID).
func firstRequestID() int64 { return time.Now().UnixMilli() * 1000 }

// launchPoolChat starts a pool agent's adapter detached, as launchChat starts
// any agent's: nil and no error for an agent that isn't on a pool.
func (s *Server) launchPoolChat(ctx context.Context, m *agent.Manager, a state.Agent, status func(string)) (*chat.Process, error) {
	stderr := chat.NewTail()
	d, err := m.ChatStartDetached(ctx, a, status, stderr)
	if errors.Is(err, pool.ErrNotDetachable) {
		s.logf("chat %s: its runner is older than detached chats: it stops with AgentBox", a.Ref())
		return nil, nil
	}
	if d == nil || err != nil {
		return nil, err
	}
	placement := ""
	if mach, ok := s.pools.Machine(a.Instance); ok {
		placement = mach.Placement
	}
	if err := s.store.SavePoolChat(ctx, state.PoolChat{Project: a.Project, Agent: a.Name, Placement: placement, ExecID: d.ID(), UpdatedAt: time.Now()}); err != nil {
		s.logf("chat %s: recording its detached adapter: %v", a.Ref(), err)
	}
	return s.poolChatProcess(a, d, stderr, false), nil
}

// poolChatProcess is d as the chat's adapter, its offset kept in the store
// as it moves.
func (s *Server) poolChatProcess(a state.Agent, d *pool.Detached, stderr interface{ Write([]byte) (int, error) }, adopted bool) *chat.Process {
	proc := chat.StartRemote(d.Stdin, d.Stdout, d, stderr)
	proc.Adopted, proc.FirstID = adopted, firstRequestID()
	// Let go as the daemon stops: where it got to is written down before
	// the store closes behind it.
	proc.Detach = func() {
		d.Detach()
		s.savePoolChatOffset(a, d)
	}
	proc.ExitCause = func(waitErr error) string { return s.chatKilledWhy(a, waitErr) }
	go s.trackPoolChat(a, d)
	return proc
}

func (s *Server) savePoolChatOffset(a state.Agent, d *pool.Detached) {
	if err := s.store.SetPoolChatOutput(context.Background(), a.Project, a.Name, d.ID(), d.Offset(), time.Now()); err != nil {
		s.logf("chat %s: recording how far its adapter's output was read: %v", a.Ref(), err)
	}
}

// trackPoolChat writes d's offset down as it moves, until it ends: kept
// when it was let go (pool.ErrDetached), for the next daemon; forgotten
// otherwise.
func (s *Server) trackPoolChat(a state.Agent, d *pool.Detached) {
	tick := time.NewTicker(poolChatSaveEvery)
	defer tick.Stop()
	id, saved := d.ID(), int64(-1)
	save := func() {
		if at := d.Offset(); at != saved {
			if err := s.store.SetPoolChatOutput(context.Background(), a.Project, a.Name, id, at, time.Now()); err != nil {
				s.logf("chat %s: recording how far its adapter's output was read: %v", a.Ref(), err)
				return
			}
			saved = at
		}
	}
	for {
		select {
		case <-tick.C:
			save()
		case <-d.Done():
			if errors.Is(d.Wait(), pool.ErrDetached) {
				return // Detach wrote it down
			}
			if err := s.store.EndPoolChat(context.Background(), a.Project, a.Name, id); err != nil {
				s.logf("chat %s: forgetting its detached adapter: %v", a.Ref(), err)
			}
			return
		}
	}
}

// expectPoolChats finds the pool agents whose chats an earlier daemon left
// running in their runners, and has the chat keep what they left open as it
// was until reattachPoolChats has been to them. It runs before anything can
// read a conversation; KeepPoolAgents before it.
func (s *Server) expectPoolChats(ctx context.Context) []state.Agent {
	if s.pools == nil {
		return nil
	}
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		s.logf("pool chats: %v", err)
		return nil
	}
	var out []state.Agent
	for _, a := range agents {
		if _, ok := agent.PoolOf(a); !ok || a.IsLead() {
			continue
		}
		rec, err := s.store.PoolChat(ctx, a.Project, a.Name)
		if err != nil {
			continue
		}
		if a.PoolPlacement == "" || rec.Placement != a.PoolPlacement || a.Status != state.AgentReady {
			// Its placement is over: the adapter went with it.
			_ = s.store.EndPoolChat(ctx, a.Project, a.Name, rec.ExecID)
			continue
		}
		s.chat.ExpectAdoption(a.Ref())
		out = append(out, a)
	}
	return out
}

// reattachPoolChats reattaches to the adapters of agents, which
// expectPoolChats found, all at once, and answers the refs whose chats it
// took on. The rest are settled as after any restart.
func (s *Server) reattachPoolChats(ctx context.Context, agents []state.Agent) map[string]bool {
	var mu sync.Mutex
	adopted := map[string]bool{}
	var wg sync.WaitGroup
	for _, a := range agents {
		wg.Go(func() {
			if s.reattachPoolChat(ctx, a) {
				mu.Lock()
				adopted[a.Ref()] = true
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return adopted
}

func (s *Server) reattachPoolChat(ctx context.Context, a state.Agent) bool {
	rec, err := s.store.PoolChat(ctx, a.Project, a.Name)
	if err != nil {
		s.chat.GiveUpAdoption(a)
		return false
	}
	stderr := chat.NewTail()
	var d *pool.Detached
	giveUp := time.Now().Add(reattachUnreachable)
	for try := 0; ; try++ {
		actx, cancel := context.WithTimeout(ctx, reattachTimeout)
		d, err = s.pools.Reattach(actx, a.Instance, rec.ExecID, rec.OutputAt, stderr)
		cancel()
		if errors.Is(err, agentrt.ErrUnreachable) && ctx.Err() == nil && time.Now().Before(giveUp) {
			try--
		} else if err == nil || errors.Is(err, pool.ErrNoDetached) || try >= reattachTries-1 {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(reattachWait):
		}
	}
	if err != nil {
		s.logf("chat %s: its adapter in the runner couldn't be reattached to: %v", a.Ref(), err)
		_ = s.store.EndPoolChat(ctx, a.Project, a.Name, rec.ExecID)
		s.chat.GiveUpAdoption(a)
		return false
	}
	if gap := d.Gap(); gap > 0 {
		s.logf("chat %s: %d bytes of what its adapter said while AgentBox was away were no longer kept", a.Ref(), gap)
	}
	running, err := s.chat.Adopt(a, s.poolChatProcess(a, d, stderr, true))
	if err != nil {
		s.logf("chat %s: taking its adapter back: %v", a.Ref(), err)
		return false
	}
	s.logf("chat %s: reattached to its adapter in its runner (a turn running: %t)", a.Ref(), running)
	if running {
		s.agentBack(a.Ref())
	}
	return true
}
