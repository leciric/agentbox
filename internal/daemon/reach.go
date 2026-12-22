package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/state"
)

// Which other computers can be reached, for what is listed of their agents:
// an agent of one that is off is in no list, count or review until it is
// back, only in the fleet's Away (Past agents). One answer for the three
// kinds of machine a remote agent's MachineID names, each heard of in its own
// way:
//
//   - "connect:<id>", a computer of the AgentBox Connect account: whatever is
//     sent to it (mountReached, syncWith), else a probe;
//   - "share:<id>", a paired AgentBox's: its connection, while it lasts;
//   - anything else, a machine of the hub's account: the hub's list.
//
// A machine is off only once it hasn't answered for reachGrace and a last try
// failed too, so a computer that restarts or loses its network for a moment
// leaves its agents where they are. What was settled is kept in a setting: a
// daemon that starts goes on from it, rather than show the agents of a
// computer that is off, or hide those of one that is on, until each is heard
// of. Before a machine's first answer ever it is unknown, and its agents wait.

const (
	// reachGrace is how long a machine may not answer before it is off, and
	// reachFresh how old its last word may be before it is asked again for a
	// list.
	reachGrace = time.Minute
	reachFresh = 20 * time.Second
)

type reachState struct {
	mu       sync.Mutex
	loaded   bool
	machines map[string]*machineReach
	grace    time.Duration                                  // tests: in place of reachGrace
	probe    func(ctx context.Context, machine string) bool // tests: in place of probeReach
}

// machineReach is one machine's. The exported part is what the setting keeps.
type machineReach struct {
	// Online is as settled, at Since; a machine not settled yet has no Since.
	Online bool      `json:"online"`
	Since  time.Time `json:"since"`
	// failing is when it first didn't answer since it last did, and heard
	// when it was last asked or heard from.
	failing, heard time.Time
	asking         bool
}

// machine is id's, the setting read first. The caller holds s.reach.mu.
func (s *Server) reachLocked(ctx context.Context, id string) *machineReach {
	r := &s.reach
	if !r.loaded {
		r.loaded = true
		raw, _ := s.store.Setting(ctx, state.SettingRemoteReach)
		_ = json.Unmarshal([]byte(raw), &r.machines)
	}
	if r.machines == nil {
		r.machines = map[string]*machineReach{}
	}
	m := r.machines[id]
	if m == nil {
		m = &machineReach{}
		r.machines[id] = m
	}
	return m
}

// saveReachLocked keeps what is settled.
func (s *Server) saveReachLocked(ctx context.Context) {
	settled := map[string]*machineReach{}
	for id, m := range s.reach.machines {
		if !m.Since.IsZero() {
			settled[id] = m
		}
	}
	raw, _ := json.Marshal(settled)
	if err := s.store.SetSetting(ctx, state.SettingRemoteReach, string(raw)); err != nil && ctx.Err() == nil {
		s.logf("keeping which computers can be reached: %v", err)
	}
}

func (s *Server) bgCtx() context.Context {
	if s.runCtx != nil {
		return s.runCtx
	}
	return context.Background()
}

// reachOf is where a remote agent's machine stands (api.Reach*), and since
// when. It answers from what is known, and asks again in the background when
// that is old.
func (s *Server) reachOf(ctx context.Context, machine string) (string, time.Time) {
	if id, ok := strings.CutPrefix(machine, shareOriginPrefix); ok {
		s.noteReach(machine, s.shareMachine(id) != nil)
	}
	s.reach.mu.Lock()
	defer s.reach.mu.Unlock()
	m := s.reachLocked(ctx, machine)
	if !m.asking && time.Since(m.heard) > reachFresh {
		m.asking, m.heard = true, time.Now()
		go s.askReach(machine)
	}
	switch {
	case m.Since.IsZero():
		return api.ReachUnknown, time.Time{}
	case m.Online:
		return api.ReachOnline, m.Since
	}
	return api.ReachOffline, m.Since
}

// reachable says the agents of machine are listed.
func (s *Server) reachable(ctx context.Context, machine string) bool {
	r, _ := s.reachOf(ctx, machine)
	return r == api.ReachOnline
}

func (s *Server) askReach(machine string) {
	ok := s.tryReach(machine)
	s.reach.mu.Lock()
	s.reachLocked(s.bgCtx(), machine).asking = false
	s.reach.mu.Unlock()
	s.noteReach(machine, ok)
}

func (s *Server) tryReach(machine string) bool {
	ctx, cancel := context.WithTimeout(s.bgCtx(), 20*time.Second)
	defer cancel()
	if s.reach.probe != nil {
		return s.reach.probe(ctx, machine)
	}
	return s.probeReach(ctx, machine)
}

// probeReach asks whether machine can be reached now.
func (s *Server) probeReach(ctx context.Context, machine string) bool {
	if id, ok := strings.CutPrefix(machine, shareOriginPrefix); ok {
		return s.shareMachine(id) != nil
	}
	if id, ok := strings.CutPrefix(machine, connectOriginPrefix); ok {
		var found peerProjectAnswer
		return connectAnswered(s.connectCall(ctx, connect.Peer{ID: id, Name: id}, http.MethodGet, connectPeerPath+"/project", nil, nil, &found))
	}
	_, peers, err := s.hubPeers(ctx, false)
	if err != nil {
		return false
	}
	for _, p := range peers {
		if p.ID == machine {
			return p.Online
		}
	}
	return false
}

// errConnectAnswer is a Connect computer's own refusal: it is on.
type errConnectAnswer struct{ error }

func (e errConnectAnswer) Unwrap() error { return e.error }

// connectAnswered says err is no error, or one the computer itself answered.
func connectAnswered(err error) bool {
	return err == nil || errors.As(err, new(errConnectAnswer))
}

// noteReach records whether machine answered just now. Answering, it is
// online at once; not, it is off once it has been silent for the grace
// period (settleReach).
func (s *Server) noteReach(machine string, ok bool) {
	ctx, now := s.bgCtx(), time.Now()
	s.reach.mu.Lock()
	m := s.reachLocked(ctx, machine)
	m.heard = now
	if ok {
		m.failing = time.Time{}
		back := !m.Online
		if back {
			m.Online, m.Since = true, now
			s.saveReachLocked(ctx)
		}
		s.reach.mu.Unlock()
		if back {
			s.logf("%s can be reached", machine)
			s.publishReach(machine)
		}
		return
	}
	defer s.reach.mu.Unlock()
	if !m.failing.IsZero() || (!m.Online && !m.Since.IsZero()) {
		return // counted already, or off already
	}
	m.failing = now
	grace := s.reach.grace
	if grace == 0 {
		grace = reachGrace
	}
	time.AfterFunc(grace, func() { s.settleReach(machine, now) })
}

// settleReach calls machine off when it hasn't answered since failing, asked
// a last time: one failure nobody followed up on isn't a computer that is off.
func (s *Server) settleReach(machine string, failing time.Time) {
	ctx := s.bgCtx()
	silent := func() bool {
		return ctx.Err() == nil && s.reachLocked(ctx, machine).failing.Equal(failing)
	}
	s.reach.mu.Lock()
	still := silent()
	s.reach.mu.Unlock()
	if !still {
		return
	}
	if s.tryReach(machine) {
		s.noteReach(machine, true)
		return
	}
	s.reach.mu.Lock()
	if !silent() {
		s.reach.mu.Unlock()
		return
	}
	m := s.reachLocked(ctx, machine)
	m.failing, m.Online, m.Since = time.Time{}, false, time.Now()
	s.saveReachLocked(ctx)
	s.reach.mu.Unlock()
	s.logf("%s can't be reached: its agents are out of the lists until it is back", machine)
	s.publishReach(machine)
}

// publishReach tells the app that machine's agents came or went, in every
// project that has some.
func (s *Server) publishReach(machine string) {
	ctx := s.bgCtx()
	projects, err := s.store.Projects(ctx)
	if err != nil {
		return
	}
	for _, p := range projects {
		if id, ok := strings.CutPrefix(machine, connectOriginPrefix); ok {
			if _, has := s.mountMachine(ctx, p.Name, id); has {
				s.publishMountChange(p.Name, id)
			}
			continue
		}
		rows, err := s.store.RemoteAgents(ctx, p.Name)
		if err != nil {
			continue
		}
		for _, a := range rows {
			if a.MachineID == machine {
				s.events.publish(api.EventRemoteAgents, api.RemoteAgentsChange{Project: p.Name})
				break
			}
		}
	}
}
