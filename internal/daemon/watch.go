package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
)

// watch publishes agent state changes and resource samples, but only while
// someone is subscribed to the event stream: the app always is.
//
// Each tick is one listing of Incus's instances, which the usage is measured
// against the last tick's and the agents' states are read from. It used to be
// four a tick: one for the states, two a second apart for the usage, and one
// more for the agents' CPU shares, whether anything had changed or not. With the
// app open that was two full listings a second, every instance's state
// gathered by Incus and decoded here, for the daemon's whole life: most of
// its CPU when nothing else happens.
func (s *Server) watch(ctx context.Context) {
	ticker := time.NewTicker(watchEvery)
	defer ticker.Stop()
	var last *agent.UsageSample
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if s.events.subscribers() == 0 {
			last = nil // a rate over the time nobody watched isn't worth showing
			continue
		}
		last = s.watchOnce(ctx, last)
	}
}

// watchEvery is how often watch looks.
const watchEvery = 2 * time.Second

// watchedUsage is what watch last measured, for who asks for the same.
type watchedUsage struct {
	at     time.Time
	host   agent.HostUsage
	agents []agent.AgentUsage
}

// usageOver is every agent's use, measured over interval: at once when watch
// has just measured it over as long or longer, as it does while an app is
// connected. Measuring it takes the interval itself, and two listings of
// Incus's machines.
func (s *Server) usageOver(ctx context.Context, interval time.Duration) (agent.HostUsage, []agent.AgentUsage, error) {
	if u := s.watched.Load(); u != nil && interval <= watchEvery && time.Since(u.at) < watchEvery+watchEvery/2 {
		return u.host, u.agents, nil
	}
	return s.manager(nil).Usage(ctx, interval)
}

// watchOnce is one of watch's ticks, measured from last (nil: over a second),
// and returns what the next one measures from.
func (s *Server) watchOnce(ctx context.Context, last *agent.UsageSample) *agent.UsageSample {
	m := s.manager(nil)
	host, usage, now, err := m.UsageSince(ctx, last)
	if err != nil {
		s.refreshAgents(ctx)
		return nil
	}
	if statuses, err := m.ListFrom(ctx, now.Instances); err == nil {
		s.publishAgentChanges(statuses)
	}
	s.watched.Store(&watchedUsage{at: time.Now(), host: host, agents: usage})
	s.events.publish(api.EventUsage, toAPIUsage(host, usage))
	return now
}

// refreshAgents publishes an event for every agent whose state changed.
func (s *Server) refreshAgents(ctx context.Context) {
	if s.events.subscribers() == 0 {
		return
	}
	statuses, err := s.manager(nil).List(ctx, "")
	if err != nil {
		return
	}
	s.publishAgentChanges(statuses)
}

// refreshAgentsBehind is refreshAgents for a request the user is waiting
// on: listing every machine again is Incus's slowest answer, and the reply
// doesn't need it, as the app hears what changed as events. Several asked
// for at once make one more listing, not one each.
func (s *Server) refreshAgentsBehind() {
	s.watched.Store(nil) // what somebody just changed isn't in it
	s.refreshAgain.Store(true)
	if !s.refreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		for {
			for s.refreshAgain.Swap(false) {
				s.refreshAgents(s.background())
			}
			s.refreshing.Store(false)
			// One asked for as this one finished would be lost: it runs now.
			if !s.refreshAgain.Load() || !s.refreshing.CompareAndSwap(false, true) {
				return
			}
		}
	}()
}

// agentRemoved tells the app an agent is gone from the live ones — it is a
// past agent now — without waiting for the next look at every agent.
func (s *Server) agentRemoved(ref string) {
	s.forgetActivity(ref)
	s.watched.Store(nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.lastStates, ref)
	s.events.publish(api.EventAgent, api.AgentChange{Ref: ref, Removed: true})
}

// forgetActivity drops what was kept of a removed agent's last activity,
// which nothing reads once it's gone and nothing else ever let go of.
func (s *Server) forgetActivity(ref string) {
	s.terminalMu.Lock()
	delete(s.terminalActivity, ref)
	s.terminalMu.Unlock()
	if s.idle != nil {
		s.idle.mu.Lock()
		delete(s.idle.touched, ref)
		s.idle.mu.Unlock()
	}
}

// publishAgentChanges publishes an event for every agent whose state changed.
func (s *Server) publishAgentChanges(statuses []agent.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, st := range statuses {
		change := api.AgentChange{Ref: st.Ref(), State: st.State, IP: st.IP, Memory: s.memoryHold(st.Ref()), Reclaimed: s.reclaimedOf(st.Ref(), st.State), Hold: holdOf(st.Agent, st.State), WaitingForImage: s.agentsOnImage[st.Ref()], PoolQueue: toAPIPoolQueue(st.PoolQueue), PoolRunner: toAPIPoolRunner(st.PoolRunner), Unreachable: st.Unreachable}
		info := api.Agent{Ref: change.Ref, State: change.State}
		s.queueInfo(&info)
		change.QueuePosition, change.Waiting, change.Overlaps = info.QueuePosition, info.Waiting, info.Overlaps
		seen[change.Ref] = true
		if !sameChange(s.lastStates[change.Ref], change) {
			s.lastStates[change.Ref] = change
			s.events.publish(api.EventAgent, change)
		}
	}
	for ref := range s.lastStates {
		if !seen[ref] {
			delete(s.lastStates, ref)
			s.events.publish(api.EventAgent, api.AgentChange{Ref: ref, Removed: true})
		}
	}
}

// agentStates returns the last known state of every agent, sorted by ref.
func (s *Server) agentStates() []api.AgentChange {
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := make([]api.AgentChange, 0, len(s.lastStates))
	for _, change := range s.lastStates {
		changes = append(changes, change)
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Ref < changes[j].Ref })
	return changes
}

// eventStream serves the event stream as server-sent events. A new subscriber
// first gets the current state of every agent.
//
// ?ping=1 makes its keepalive an event, "ping", rather than a comment, which
// a browser's EventSource never shows the page: the phone's web app
// (desktop/src/renderer/web/reconnect.ts) tells a stream that went silent,
// after the phone slept or a tunnel dropped, from one with nothing to say.
func (s *Server) eventStream(w http.ResponseWriter, r *http.Request) error {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return errors.New("streaming isn't supported on this connection")
	}
	// Agent states aren't tracked while nobody is subscribed. Bring them up to
	// date before subscribing, so the next check doesn't report them again.
	statuses, err := s.manager(nil).List(r.Context(), "")
	if err == nil {
		s.publishAgentChanges(statuses)
	}
	phone := fromPhone(r.Context())
	// ?resume=1 is the desktop app's: it is told each event's id, and one that
	// comes back is given what it missed (broker.resume). Not a phone's, whose
	// stream leaves events out and says so nowhere.
	resumes := !phone && r.URL.Query().Get(api.EventsResume) == "1"
	var since []api.Event
	var events <-chan api.Event
	var at string
	var resumed bool
	var unsubscribe func()
	if resumes {
		since, events, at, resumed, unsubscribe = s.events.resume(r.Header.Get("Last-Event-ID"))
	} else {
		events, unsubscribe = s.events.subscribe()
	}
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	if resumed {
		w.Header().Set(api.EventsResumed, "1")
	}
	w.WriteHeader(http.StatusOK)
	// ?lean=1 is the phone app's: a chat event's item comes Lean, as its
	// pages do, without the tool output a running agent updates many times
	// a minute.
	lean := r.URL.Query().Get("lean") == "1"
	// ?slim=1 is the phone app's too: a chat event's session leaves out its
	// options and commands when they are what this stream last sent for that
	// chat. The phone keeps the ones it holds. They are most of a session (a
	// Claude Code chat's slash commands are over 10 KB) and came again with
	// every change of state, most of what a turn sent a phone.
	var slim *sessionSlimmer
	if r.URL.Query().Get("slim") == "1" {
		slim = &sessionSlimmer{sent: map[string]sentSession{}}
	}
	send := func(ev api.Event) {
		if phone {
			var ok bool
			if ev, ok = phoneEvent(ev); !ok {
				return
			}
		}
		if lean && ev.Type == api.EventChat {
			ev = leanChatEvent(ev)
		}
		if slim != nil && ev.Type == api.EventChat {
			ev = slim.event(ev)
		}
		data, _ := json.Marshal(ev)
		if resumes && ev.Seq != 0 {
			_, _ = fmt.Fprintf(w, "id: %s\n", s.events.eventID(ev.Seq))
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
		flusher.Flush()
	}
	_, _ = fmt.Fprint(w, ": connected\n\n")
	for _, ev := range since {
		send(ev)
	}
	// What a resumed stream missed says where each agent stands already.
	if err == nil && !resumed {
		for _, change := range s.agentStates() {
			data, _ := json.Marshal(change)
			send(api.Event{Type: api.EventAgent, Time: time.Now(), Data: data})
		}
	}
	if resumes && !resumed {
		// Where it is before its first event, for a stream that breaks by
		// then. After the agents' states, which have no id: one that breaks
		// among them hasn't got them all, and starts over.
		_, _ = fmt.Fprintf(w, "id: %s\n\n", at)
	}
	flusher.Flush()

	beat := ": keepalive\n\n"
	if r.URL.Query().Get("ping") == "1" {
		beat = "event: ping\ndata: {}\n\n"
	}
	keepalive := time.NewTicker(cmp.Or(s.keepalive, 15*time.Second))
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, beat)
			flusher.Flush()
		case ev := <-events:
			send(ev)
			// The app polls little of what events carry, so a stream that
			// lost some of them ends: the app comes back for those it
			// missed, or, without ?resume=1, reads everything again. A
			// phone's goes on, as a slow link would lose more by starting
			// over each time.
			if !phone && s.events.missed(events) {
				s.logf("events: a client fell behind; ending its stream, for it to come back for what it missed")
				return nil
			}
		}
	}
}

// sameChange reports whether two changes say the same.
func sameChange(a, b api.AgentChange) bool {
	// Deep: its pointers (Memory, PoolQueue, PoolRunner) are compared by
	// what they point to, and Overlaps by its files.
	return reflect.DeepEqual(a, b)
}

// leanChatEvent is a chat event with its item Lean, when it has one.
func leanChatEvent(ev api.Event) api.Event {
	var ce api.ChatEvent
	if json.Unmarshal(ev.Data, &ce) != nil || ce.Item == nil {
		return ev
	}
	it := chat.Lean(*ce.Item)
	ce.Item = &it
	if data, err := json.Marshal(ce); err == nil {
		ev.Data = data
	}
	return ev
}

// sessionSlimmer leaves out of one stream's chat events the session options
// and commands it already sent for that chat (?slim=1).
type sessionSlimmer struct {
	sent map[string]sentSession
}

type sentSession struct{ options, commands string }

func (sl *sessionSlimmer) event(ev api.Event) api.Event {
	var ce struct {
		Agent   string                     `json:"agent"`
		Session map[string]json.RawMessage `json:"session"`
	}
	if json.Unmarshal(ev.Data, &ce) != nil || ce.Session == nil {
		return ev
	}
	last, seen := sl.sent[ce.Agent]
	now := sentSession{options: string(ce.Session["options"]), commands: string(ce.Session["commands"])}
	sl.sent[ce.Agent] = now
	if !seen || (last.options != now.options && last.commands != now.commands) {
		return ev
	}
	var whole map[string]json.RawMessage
	if json.Unmarshal(ev.Data, &whole) != nil {
		return ev
	}
	if last.options == now.options {
		delete(ce.Session, "options")
	}
	if last.commands == now.commands {
		delete(ce.Session, "commands")
	}
	session, err := json.Marshal(ce.Session)
	if err != nil {
		return ev
	}
	whole["session"] = session
	if data, err := json.Marshal(whole); err == nil {
		ev.Data = data
	}
	return ev
}
