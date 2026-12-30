package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/naming"
	"agentbox/internal/state"

	"github.com/coder/websocket"
)

// The account's other AgentBox Connect computers, shown by the app as this
// one's own: their agents and, in a synced project, their lead's chat
// sessions sit in this computer's project, and open in the app's own views,
// with every request about them sent there over this computer's Connect
// session with it (connectpeers.go), as shared projects' are sent to their
// owner (shareremote.go). And a whole computer, which the app switches a
// window to as it does to a hub's environment.
//
// Mounted. In a project here, a thing of computer <id> is named "<name>@<id>":
// agent-03@k3j2h1g0f9 (ref pawly/agent-03@k3j2h1g0f9), and a session of its
// lead's chat "<session>@<id>" (ref pawly/lead.<session>@<id>; its main
// session is "main@<id>"). Connect machine ids are lower-case letters and
// digits, and no agent's name or session's id has an "@". mountProxy, in
// front of the socket's API:
//
//   - adds them to GET /v1/agents and GET /v1/projects/{p}/sessions, with
//     api.Agent.Computer and api.LeadSession.Computer set. What is listed
//     is what the computer last answered, read again in the background when
//     older than mountFresh, so a list never waits on another computer;
//     before it first answers, and while it can't be reached, they are made
//     from what this computer already holds: the remote agents its notices
//     and sync keep (state.RemoteAgent), and the synced "lead" records.
//   - sends every route about one of them to its computer, as
//     /lan/peer/api/<route> there with the project and name as it knows
//     them (the project found by its repository, as its lead's routes are),
//     and names them as they are known here in what comes back.
//   - while one is opened, follows that computer's events of the project
//     (/lan/peer/stream?project=), renamed and published here, so its chat
//     streams; until mountIdle after the last request about it.
//   - while the computer can't be reached, answers a chat's read from its last
//     synced copy (the "agent" and "lead" records), and refuses the rest,
//     saying it is offline. Once it is settled that it is off (reach.go), its
//     agents and their reviews are in no list until it is back, and its
//     sessions only in the chat's history (mountsessions.go).
//   - keeps here, and never sends there, what the user drops from the review
//     or removes from this computer (remoteforget.go), and the sessions they
//     close (mountsessions.go).
//
// A whole computer: /v1/connect/machines/{id}/api/<route> is <route> on that
// computer, its events as server-sent events like this daemon's own
// (connectEnvironment); main/connection.ts sends a window's requests there.
//
// The other computer serves /lan/peer/api/, /lan/peer/env/ and
// /lan/peer/stream only for a session the service asked for on behalf of
// one of the account's computers (state.Phone.ConnectMachine), as its lead's
// routes; never a phone's, a QR-paired device's or a share peer's.
//
//   - /lan/peer/api/ is what showing its agents and sessions here needs, and
//     nothing else (connectAgentRoutes): agents, their chats, terminals,
//     files, diffs, desktops, media and reviews, and the project's chat
//     sessions, questions, review list and fleet.
//   - /lan/peer/env/ is the whole computer, for a window switched to it: the
//     user's decision (PR #1075), since both computers are the same
//     person's and the other should feel local, its projects that aren't
//     synced included. Even so it refuses (connectNever) secret values, AI
//     accounts' credentials and logins, Connect sign-in and linking,
//     pairing and sharing invites, minting tokens, debugging, and whatever
//     reads files outside the agents' worktrees.

const (
	// mountSep is between the name of another computer's agent or session
	// and that computer's Connect id.
	mountSep = "@"
	// connectAPIPath is what another computer's agents and sessions are
	// reached under; connectEnvPath the whole of it.
	connectAPIPath = connectPeerPath + "/api"
	connectEnvPath = connectPeerPath + "/env"
	// connectStreamPath is another computer's events.
	connectStreamPath = connectPeerPath + "/stream"
	// mountFresh is how old a computer's list may be before it is read
	// again; mountIdle how long its events are followed after the last
	// request about it; mountDownFor how long one that couldn't be reached
	// is taken for off before it is tried again for a request.
	mountFresh   = 5 * time.Second
	mountIdle    = 3 * time.Minute
	mountDownFor = 15 * time.Second
)

var connectIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// splitMount is a name here split into the name on its computer and that
// computer's id.
func splitMount(name string) (base, machine string, ok bool) {
	i := strings.LastIndex(name, mountSep)
	if i <= 0 {
		return "", "", false
	}
	base, machine = name[:i], name[i+1:]
	if !connectIDPattern.MatchString(machine) {
		return "", "", false
	}
	return base, machine, true
}

// mounts is what this computer keeps of the others' agents and sessions.
type mounts struct {
	mu       sync.Mutex
	lists    map[string]*mountList   // by mountKey
	projects map[string]mountProject // the project's name there, by mountKey
	down     map[string]time.Time    // computers that couldn't be reached, and when
	relays   map[string]*mountRelay  // by mountKey
	fetch    func(m, project string) // tests: replaces refreshMount
}

type mountList struct {
	agents   []api.Agent
	sessions []api.LeadSession
	// What the app counts and lists of them besides: their questions,
	// review items and fleet entries (pull requests, changes), renamed.
	// reviewed is the review list's other half (?reviewed=1), which the Work page shows.
	questions, review, reviewed, fleet []json.RawMessage
	fleetAt                            time.Time
	// pullsAt is when that computer had read fleet's pull requests from
	// GitHub, and pullsStale its word that they may have changed since.
	pullsAt    time.Time
	pullsStale bool
	at         time.Time // when it last answered
	tried      time.Time // when it was last asked
	busy       bool
}

type mountProject struct {
	name string
	at   time.Time
}

type mountRelay struct {
	touched time.Time
	cancel  context.CancelFunc
}

func mountKey(machine, project string) string { return machine + "\x00" + project }

// mountMachine is another computer with something in a project here.
type mountMachine struct {
	ID, Name string
	// Synced says the project is synced with it, which shows its sessions.
	Synced bool
	// Agents are its agents in the project this computer knows of.
	Agents []state.RemoteAgent
}

func (m mountMachine) peer() connect.Peer { return connect.Peer{ID: m.ID, Name: m.Name} }

func (m mountMachine) on(online bool) *api.OnComputer {
	return &api.OnComputer{ID: m.ID, Name: m.Name, Online: online}
}

// mountMachines are the other computers with agents or sessions in project.
func (s *Server) mountMachines(ctx context.Context, project string) []mountMachine {
	if project == "" || strings.Contains(project, remoteSep) || project == state.HomeProject {
		return nil
	}
	var out []mountMachine
	at := map[string]int{}
	get := func(id, name string) *mountMachine {
		i, ok := at[id]
		if !ok {
			i = len(out)
			at[id] = i
			out = append(out, mountMachine{ID: id, Name: cmp.Or(name, id)})
		}
		if name != "" {
			out[i].Name = name
		}
		return &out[i]
	}
	if rows, err := s.store.RemoteAgents(ctx, project); err == nil {
		for _, a := range rows {
			id, ok := strings.CutPrefix(a.MachineID, connectOriginPrefix)
			if !ok || !connectIDPattern.MatchString(id) {
				continue
			}
			m := get(id, a.MachineName)
			if a.Status != state.RemoteRetired && remoteIsAgent(a) {
				m.Agents = append(m.Agents, a)
			}
		}
	}
	if sp, err := s.store.SyncProjectOf(ctx, project); err == nil && sp.Enabled {
		self := s.syncSelf(ctx)
		if peers, err := s.store.SyncPeers(ctx, sp.SyncID); err == nil {
			for _, p := range peers {
				if p.MachineID == "" || p.MachineID == self || !connectIDPattern.MatchString(p.MachineID) {
					continue
				}
				get(p.MachineID, p.Name).Synced = true
			}
		}
	}
	return out
}

// remoteIsAgent says a remote agent row is an agent there, which can be
// listed and opened here. A create that failed there is told back
// (handlers.go) under the name it was asked for, or its title when it had
// none, like "Lampwright third Oath", with no branch: its row says what
// failed among the remote ones, but there is no agent to mount.
func remoteIsAgent(a state.RemoteAgent) bool {
	if naming.Validate("agent", a.Agent, agent.MaxNameLen) != nil {
		return false
	}
	return a.Status != state.RemoteFailed || a.Branch != ""
}

func (s *Server) mountMachine(ctx context.Context, project, id string) (mountMachine, bool) {
	for _, m := range s.mountMachines(ctx, project) {
		if m.ID == id {
			return m, true
		}
	}
	return mountMachine{}, false
}

func (s *Server) mountIsDown(id string) bool {
	s.mounts.mu.Lock()
	defer s.mounts.mu.Unlock()
	at, ok := s.mounts.down[id]
	return ok && time.Since(at) < mountDownFor
}

// mountWasDown says whether computer id was taken for off last time.
func (s *Server) mountWasDown(id string) bool {
	s.mounts.mu.Lock()
	defer s.mounts.mu.Unlock()
	_, ok := s.mounts.down[id]
	return ok
}

// mountReached records whether computer id answered, and reports whether
// that changed. What is asked of it goes by this at once; its agents leave the
// lists only when it stays so (reach.go).
func (s *Server) mountReached(id string, ok bool) bool {
	s.noteReach(connectOriginPrefix+id, ok)
	s.mounts.mu.Lock()
	defer s.mounts.mu.Unlock()
	if s.mounts.down == nil {
		s.mounts.down = map[string]time.Time{}
	}
	_, was := s.mounts.down[id]
	if ok {
		delete(s.mounts.down, id)
		return was
	}
	s.mounts.down[id] = time.Now()
	return !was
}

// mountProjectName is what project is called on computer m, found by its
// repository.
func (s *Server) mountProjectName(ctx context.Context, m mountMachine, project string) (string, error) {
	key := mountKey(m.ID, project)
	s.mounts.mu.Lock()
	p, ok := s.mounts.projects[key]
	s.mounts.mu.Unlock()
	if ok && time.Since(p.at) < 10*time.Minute {
		return p.name, nil
	}
	repo, err := s.projectRepo(ctx, project)
	if err != nil {
		return "", err
	}
	h := http.Header{}
	h.Set(headerPeerRepo, repo)
	var found peerProjectAnswer
	if err := s.connectCall(ctx, m.peer(), http.MethodGet, connectPeerPath+"/project", h, nil, &found); err != nil {
		return "", err
	}
	if !found.Has {
		return "", errConnectAnswer{fmt.Errorf("%s has no project cloned from %s", m.Name, repo)}
	}
	s.mounts.mu.Lock()
	if s.mounts.projects == nil {
		s.mounts.projects = map[string]mountProject{}
	}
	s.mounts.projects[key] = mountProject{name: found.Project, at: time.Now()}
	s.mounts.mu.Unlock()
	return found.Project, nil
}

// mountList is what computer m last listed of project, read again in the
// background when stale. ok is false when it never answered.
func (s *Server) mountListOf(m mountMachine, project string) (mountList, bool) {
	key := mountKey(m.ID, project)
	s.mounts.mu.Lock()
	if s.mounts.lists == nil {
		s.mounts.lists = map[string]*mountList{}
	}
	l := s.mounts.lists[key]
	if l == nil {
		l = &mountList{}
		s.mounts.lists[key] = l
	}
	got, ok := *l, !l.at.IsZero()
	refresh := !l.busy && time.Since(l.tried) >= mountFresh
	if refresh {
		l.busy, l.tried = true, time.Now()
	}
	fetch := s.mounts.fetch
	s.mounts.mu.Unlock()
	if refresh {
		if fetch != nil {
			go fetch(m.ID, project)
		} else {
			go s.refreshMount(m, project)
		}
	}
	return got, ok
}

// refreshMount reads computer m's agents (and sessions, when synced) of
// project, and tells the app when what it shows changed.
func (s *Server) refreshMount(m mountMachine, project string) {
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	key := mountKey(m.ID, project)
	s.mounts.mu.Lock()
	var was mountList
	if l := s.mounts.lists[key]; l != nil {
		was = *l
	}
	s.mounts.mu.Unlock()
	got, err := s.fetchMount(ctx, m, project, was)
	if err == nil {
		s.mounts.mu.Lock()
		rp := s.mounts.projects[mountKey(m.ID, project)].name
		s.mounts.mu.Unlock()
		s.watchMount(m, project, rp)
	}
	s.mounts.mu.Lock()
	l := s.mounts.lists[key]
	if l == nil {
		l = &mountList{}
		s.mounts.lists[key] = l
	}
	l.busy = false
	var changed bool
	if err == nil {
		changed = l.at.IsZero() || !sameJSON(l.agents, got.agents) || !sameJSON(l.sessions, got.sessions) ||
			!sameJSON(l.questions, got.questions) || !sameJSON(l.review, got.review) || !sameJSON(l.reviewed, got.reviewed) || !sameJSON(l.fleet, got.fleet)
		got.at, got.tried = time.Now(), l.tried
		*l = got
	}
	s.mounts.mu.Unlock()
	flipped := s.mountReached(m.ID, err == nil)
	switch {
	case err == nil:
		// After it is known to be back: what it finished meanwhile is seen
		// since then, and is news (api.ReviewItem.Returned).
		s.keepReviews(ctx, m, project, got)
	case connectAnswered(err):
		s.noteReach(connectOriginPrefix+m.ID, true) // on, with nothing of this project to read
	}
	if err != nil && flipped {
		s.logf("connect: %s can't be reached for %s's agents: %v", m.Name, project, err)
	}
	if changed || flipped {
		s.publishMountChange(project, m.ID)
	}
}

// publishMountChange tells the app a project's mounted agents and sessions
// changed: an agent change for a ref it has no agent by makes it read the
// list again (renderer/lib/events.ts).
func (s *Server) publishMountChange(project, machine string) {
	s.publishVia(api.EventAgent, api.AgentChange{Ref: project + "/" + mountSep + machine, State: "unknown"}, machine)
	s.publishVia(api.EventLeadSessions, api.LeadSessionsChange{Project: project}, machine)
	s.publishVia(api.EventRemoteAgents, api.RemoteAgentsChange{Project: project}, machine)
	s.publishVia(api.EventReview, struct{}{}, machine)
}

// viaField marks an event about another computer's agents or sessions,
// published here: one computer's stream never sends it on to another
// (connectPeerStream), or two computers following each other would pass
// it back and forth for ever.
const viaField = "viaComputer"

// publishVia publishes v, marked as about computer machine's.
func (s *Server) publishVia(typ string, v any, machine string) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.events.publish(typ, json.RawMessage(markVia(data, machine)))
}

func markVia(data []byte, machine string) []byte {
	var obj map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if dec.Decode(&obj) != nil || obj == nil {
		return data
	}
	obj[viaField], _ = json.Marshal(machine)
	out, err := json.Marshal(obj)
	if err != nil {
		return data
	}
	return out
}

// isVia says whether an event is about another computer's (markVia).
func isVia(data []byte) bool {
	if !bytes.Contains(data, []byte(`"`+viaField+`"`)) {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil {
		return false
	}
	_, ok := obj[viaField]
	return ok
}

// mountedExtra is what the other computers last listed of project besides
// their agents: pick chooses which. As with the agents, nothing of a computer
// that is off or of an agent removed here.
func (s *Server) mountedExtra(ctx context.Context, project string, pick func(mountList) []json.RawMessage) []json.RawMessage {
	var out []json.RawMessage
	removed := s.removedAgents(ctx, project)
	for _, m := range s.mountMachines(ctx, project) {
		machine := connectOriginPrefix + m.ID
		l, ok := s.mountListOf(m, project)
		if !ok || !s.reachable(ctx, machine) {
			continue
		}
		for _, raw := range pick(l) {
			var x struct {
				Ref string `json:"ref"`
			}
			_ = json.Unmarshal(raw, &x)
			_, name, _ := strings.Cut(x.Ref, "/")
			if _, gone := removed[remoteKey(machine, strings.TrimSuffix(name, mountSep+m.ID))]; !gone {
				out = append(out, raw)
			}
		}
	}
	return out
}

// mountsOnKey marks a request that came in on the socket, whose lists have
// the other computers' agents in them (mountProxy): not one another
// computer sent, which would get its own back.
type mountsOnKey struct{}

func mountsOn(ctx context.Context) bool { return ctx.Value(mountsOnKey{}) != nil }

// mountedReview are the other computers' agents of project that wait for
// review and, for the Work page, the ones reviewed (reviewList sorts them
// out), for a list asked for on the socket. Each is served from what its
// computer last answered, or, before it answers this daemon, from what was
// kept of its last answer (keepReviews). None while its computer is off, nor
// once removed here; one dropped here is dismissed, whatever its computer has.
func (s *Server) mountedReview(ctx context.Context, project string) []api.ReviewItem {
	if !mountsOn(ctx) {
		return nil
	}
	var out []api.ReviewItem
	machines := s.mountMachines(ctx, project)
	if len(machines) == 0 {
		return nil
	}
	removed, reviews := s.removedAgents(ctx, project), s.remoteReviews(ctx, project)
	for _, m := range machines {
		machine := connectOriginPrefix + m.ID
		l, ok := s.mountListOf(m, project)
		reach, since := s.reachOf(ctx, machine)
		if reach != api.ReachOnline {
			continue
		}
		raws := slices.Concat(l.review, l.reviewed)
		if !ok {
			for _, r := range reviews {
				if r.MachineID == machine && r.Item != "" {
					raws = append(raws, json.RawMessage(r.Item))
				}
			}
		}
		on := m.on(!s.mountWasDown(m.ID))
		for _, raw := range raws {
			var it api.ReviewItem
			if json.Unmarshal(raw, &it) != nil {
				continue
			}
			key := remoteKey(machine, strings.TrimSuffix(it.Agent, mountSep+m.ID))
			if _, gone := removed[key]; gone {
				continue
			}
			r := reviews[key]
			it.Computer = on
			it.Returned = !r.SeenAt.IsZero() && r.SeenAt.Before(since.Truncate(time.Millisecond)) && !markIn(r.Mark).movedTo(markIn(it.Fingerprint))
			if it.Verdict == "" && dropped(r, it) {
				at := r.DroppedAt
				it.Verdict, it.ReviewedAt = api.ReviewDismissed, &at
			}
			switch {
			case it.Verdict != "":
				it.Risk = nil
			case it.Risk == nil:
				// Its AgentBox is too old to say: only what the item shows.
				it.Risk = riskOf(riskFactsOf(it, it.PR == nil || it.PR.Watched))
			}
			out = append(out, it)
		}
	}
	return out
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// mountFleet is what is read of another computer's fleet (api.Fleet).
type mountFleet struct {
	Agents         []json.RawMessage `json:"agents"`
	PullsFetchedAt *time.Time        `json:"pullsFetchedAt"`
	PullsStale     bool              `json:"pullsStale"`
}

// took keeps agents, those of f this list shows, as read now. Their pull
// requests are as old as that computer's own read of them.
func (l *mountList) took(f mountFleet, agents []json.RawMessage, now time.Time) {
	l.fleet, l.fleetAt, l.pullsAt, l.pullsStale = agents, now, now, f.PullsStale
	if f.PullsFetchedAt != nil {
		l.pullsAt = *f.PullsFetchedAt
	}
}

func (s *Server) fetchMount(ctx context.Context, m mountMachine, project string, was mountList) (mountList, error) {
	var out mountList
	rp, err := s.mountProjectName(ctx, m, project)
	if err != nil {
		return out, err
	}
	r := mountRenamer{local: project, remote: rp, machine: m.ID, on: m.on(true)}
	get := func(path string, into any) error {
		var raw json.RawMessage
		if err := s.connectCall(ctx, m.peer(), http.MethodGet, connectAPIPath+path, nil, nil, &raw); err != nil {
			return err
		}
		return json.Unmarshal(r.rename(raw), into)
	}
	known := map[string]bool{}
	for _, a := range m.Agents {
		known[a.Agent] = true
	}
	mine := func(ref string) bool {
		_, name, _ := strings.Cut(ref, "/")
		base, _, ok := splitMount(name)
		return ok && (known[base] || m.Synced)
	}
	var all []api.Agent
	if err := get("/v1/agents?project="+url.QueryEscape(rp), &all); err != nil {
		return out, err
	}
	out.agents = []api.Agent{}
	for _, a := range all {
		if a.Project == project && a.Computer != nil && mine(a.Ref) {
			out.agents = append(out.agents, a)
		}
	}
	keep := func(items []json.RawMessage) []json.RawMessage {
		var kept []json.RawMessage
		for _, it := range items {
			var x struct {
				Ref string `json:"ref"`
			}
			if json.Unmarshal(it, &x) == nil && mine(x.Ref) {
				kept = append(kept, it)
			}
		}
		return kept
	}
	base := "/v1/projects/" + url.PathEscape(rp)
	var items []json.RawMessage
	if err := get(base+"/questions", &items); err != nil {
		return out, err
	}
	out.questions = keep(items)
	items = nil
	if err := get(base+"/review", &items); err != nil {
		return out, err
	}
	out.review = keep(items)
	items = nil
	if err := get(base+"/review?reviewed=1", &items); err != nil {
		return out, err
	}
	out.reviewed = keep(items)
	// The fleet measures each agent's changes there: read less often.
	out.fleet, out.fleetAt, out.pullsAt, out.pullsStale = was.fleet, was.fleetAt, was.pullsAt, was.pullsStale
	if time.Since(was.fleetAt) > 30*time.Second {
		var fleet mountFleet
		if err := get(base+"/fleet", &fleet); err == nil {
			out.took(fleet, keep(fleet.Agents), time.Now())
		}
	}
	out.sessions = []api.LeadSession{}
	if m.Synced {
		if err := get(base+"/sessions", &out.sessions); err != nil {
			return out, err
		}
	}
	return out, nil
}

// mountedAgents are the other computers' agents in project, as listed here:
// not those of one that is off, which are the fleet's Away until it is back
// (reach.go), nor those removed here (remoteforget.go).
func (s *Server) mountedAgents(ctx context.Context, project string) []api.Agent {
	var out []api.Agent
	removed := s.removedAgents(ctx, project)
	for _, m := range s.mountMachines(ctx, project) {
		machine := connectOriginPrefix + m.ID
		l, ok := s.mountListOf(m, project)
		if !s.reachable(ctx, machine) {
			continue
		}
		online := !s.mountWasDown(m.ID)
		if ok {
			for _, a := range l.agents {
				if _, gone := removed[remoteKey(machine, strings.TrimSuffix(a.Name, mountSep+m.ID))]; gone {
					continue
				}
				a.Computer = m.on(online)
				out = append(out, a)
			}
			continue
		}
		out = append(out, s.syncedAgents(ctx, project, m, online)...)
	}
	return out
}

// syncedAgents are computer m's agents in project as this computer last
// knew them, before it answers or while it can't be reached.
func (s *Server) syncedAgents(ctx context.Context, project string, m mountMachine, online bool) []api.Agent {
	var out []api.Agent
	for _, a := range m.Agents {
		name := a.Agent + mountSep + m.ID
		st := "stopped"
		if a.Status == "creating" || a.Status == "working" || a.Status == "asking" {
			st = "running"
		}
		out = append(out, api.Agent{
			Ref: project + "/" + name, Project: project, Name: name, Title: a.Title, Branch: a.Branch,
			State: st, CreatedAt: a.UpdatedAt, Computer: m.on(online),
		})
	}
	if sa, ok := s.syncedAgentRecords(ctx, project, m.ID); ok {
		for i := range out {
			base, _, _ := splitMount(out[i].Name)
			if r, ok := sa[base]; ok {
				out[i].AI, out[i].BaseRef, out[i].BaseCommit = r.AI, r.BaseRef, r.BaseCommit
				out[i].Autonomous, out[i].CreatedAt = r.Autonomous, r.CreatedAt
				if out[i].AI != "" {
					out[i].Interface = cmp.Or(r.Interface, "chat")
				}
			}
		}
	}
	return out
}

// syncedAgentRecords are computer m's synced "agent" records of project, by
// the agent's name.
func (s *Server) syncedAgentRecords(ctx context.Context, project, machine string) (map[string]syncAgent, bool) {
	sp, err := s.store.SyncProjectOf(ctx, project)
	if err != nil {
		return nil, false
	}
	recs, err := s.store.SyncRecordsOfOwnerKind(ctx, sp.SyncID, machine, syncKindAgent)
	if err != nil {
		return nil, false
	}
	out := map[string]syncAgent{}
	for _, r := range recs {
		if r.Kind != syncKindAgent || r.Deleted {
			continue
		}
		var a syncAgent
		if json.Unmarshal(r.Body, &a) == nil && a.Name != "" {
			out[a.Name] = a
		}
	}
	return out, true
}

// syncedSessions are computer m's lead sessions as its synced "lead"
// records hold them.
func (s *Server) syncedSessions(ctx context.Context, project string, m mountMachine, online bool) []api.LeadSession {
	sp, err := s.store.SyncProjectOf(ctx, project)
	if err != nil {
		return nil
	}
	recs, err := s.store.SyncRecordsOfOwnerKind(ctx, sp.SyncID, m.ID, syncKindLead)
	if err != nil {
		return nil
	}
	var out []api.LeadSession
	for _, r := range recs {
		if r.Kind != syncKindLead || r.Deleted {
			continue
		}
		var l syncLead
		if json.Unmarshal(r.Body, &l) != nil {
			continue
		}
		session := cmp.Or(api.SessionOfRef(project+"/"+cmp.Or(l.Name, r.Key)), "main")
		ls := api.LeadSession{
			Project: project, ID: session + mountSep + m.ID, Ref: project + "/" + api.LeadName + "." + session + mountSep + m.ID,
			Topic: cmp.Or(l.Topic, session), Chat: "off", Computer: m.on(online),
		}
		ls.ActiveAt = r.UpdatedAt
		ls.CreatedAt = ls.ActiveAt
		out = append(out, ls)
	}
	slices.SortFunc(out, func(a, b api.LeadSession) int { return b.ActiveAt.Compare(a.ActiveAt) })
	return out
}

// syncedChat is the conversation of one of computer m's agents (or, with
// lead, its lead's session) as last synced: what is shown while it can't be
// reached.
func (s *Server) syncedChat(ctx context.Context, project, machine, name string, lead bool) ([]api.ChatItem, error) {
	sp, err := s.store.SyncProjectOf(ctx, project)
	if err != nil {
		return nil, err
	}
	var items []syncItem
	if lead {
		key := api.LeadName
		if name != "main" {
			key += "." + name
		}
		r, err := s.store.SyncRecord(ctx, sp.SyncID, machine, syncKindLead, key)
		if err != nil {
			return nil, err
		}
		var l syncLead
		if err := json.Unmarshal(r.Body, &l); err != nil {
			return nil, err
		}
		items = l.Chat
	} else {
		sa, _ := s.syncedAgentRecords(ctx, project, machine)
		a, ok := sa[name]
		if !ok {
			return nil, state.ErrNotFound
		}
		items = a.Chat
	}
	out := make([]api.ChatItem, 0, len(items))
	for _, it := range items {
		var ci api.ChatItem
		if json.Unmarshal(it.Data, &ci) == nil {
			out = append(out, ci)
		}
	}
	return out, nil
}

// offlineSession is the session of a chat shown from what its computer last
// synced: off, with nothing to set.
func offlineSession() api.ChatSession {
	return api.ChatSession{State: api.ChatOff, Options: []api.ChatOption{}, Commands: []api.ChatCommand{}}
}

// mountRenamer names another computer's agents and sessions of a project as
// they are known here, and back.
type mountRenamer struct {
	local, remote, machine string
	on                     *api.OnComputer
}

// localName is a name there, here: the main session's "lead" is
// "lead.main", so that its ref names a session as every other's does.
func (m mountRenamer) localName(base string) string {
	if base == api.LeadName {
		base = api.LeadName + ".main"
	}
	return base + mountSep + m.machine
}

// remoteName is a name here, there.
func (m mountRenamer) remoteName(name string) string {
	base := strings.TrimSuffix(name, mountSep+m.machine)
	if base == api.LeadName+".main" {
		return api.LeadName
	}
	return base
}

func (m mountRenamer) rename(data []byte) []byte {
	if len(data) == 0 || (data[0] != '{' && data[0] != '[') {
		return data
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return data
	}
	out, err := json.Marshal(m.renameValue(v))
	if err != nil {
		return data
	}
	return out
}

// renameRef is a ref there ("pawly/agent-03", "pawly/agent-03/…"), here.
func (m mountRenamer) renameRef(s string) (string, string, bool) {
	rest, ok := strings.CutPrefix(s, m.remote+"/")
	if !ok || rest == "" {
		return s, "", false
	}
	base, tail, _ := strings.Cut(rest, "/")
	if tail != "" {
		tail = "/" + tail
	}
	if strings.Contains(base, mountSep) {
		return s, "", false
	}
	return m.local + "/" + m.localName(base) + tail, base, true
}

func (m mountRenamer) renameValue(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = m.renameValue(x[i])
		}
	case map[string]any:
		renamed, agentRenamed := "", false
		for k, val := range x {
			str, isStr := val.(string)
			switch {
			case isStr && k == "project" && str == m.remote:
				x[k] = m.local
			case isStr && (k == "ref" || k == "agent" || k == "target"):
				if out, base, ok := m.renameRef(str); ok {
					x[k] = out
					if k == "ref" {
						renamed = base
					}
					agentRenamed = agentRenamed || k == "agent"
				}
			default:
				x[k] = m.renameValue(val)
			}
		}
		// A media item of one of its agents: its id names it there too
		// (mountMediaRoute).
		if kind, _ := x["kind"].(string); agentRenamed && mediaKinds[kind] {
			if id, _ := x["id"].(string); id != "" && !strings.Contains(id, mountSep) {
				x["id"] = id + mountSep + m.machine
			}
		}
		if renamed == "" {
			break
		}
		for _, k := range []string{"name", "agent"} {
			if name, _ := x[k].(string); name == renamed {
				x[k] = m.localName(renamed)
			}
		}
		if _, isQuestion := x["question"]; isQuestion {
			if id, _ := x["id"].(string); id != "" {
				x["id"] = id + mountSep + m.machine
			}
		}
		_, isSession := x["topic"]
		if id, _ := x["id"].(string); isSession && id != "" {
			x["id"] = id + mountSep + m.machine
		}
		_, isAgent := x["worktree"]
		if (isAgent || isSession) && m.on != nil {
			x["computer"] = m.on
		}
	}
	return v
}

// unrename names this computer's names as the other computer knows them, in
// a request's body.
func (m mountRenamer) unrename(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte(`"`+m.local+"/"+api.LeadName+".main"+mountSep+m.machine+`"`), []byte(`"`+m.remote+"/"+api.LeadName+`"`))
	b = bytes.ReplaceAll(b, []byte(`"`+m.local+"/"), []byte(`"`+m.remote+"/"))
	b = bytes.ReplaceAll(b, []byte(`"main`+mountSep+m.machine+`"`), []byte(`"main"`))
	return bytes.ReplaceAll(b, []byte(mountSep+m.machine+`"`), []byte(`"`))
}

// unrenameQuery is a request's query as the other computer knows it.
func (m mountRenamer) unrenameQuery(q url.Values) url.Values {
	out := url.Values{}
	for k, vs := range q {
		for _, v := range vs {
			if k == "session" {
				v = strings.TrimSuffix(v, mountSep+m.machine)
			} else if rest, ok := strings.CutPrefix(v, m.local+"/"); ok && strings.Contains(rest, mountSep+m.machine) {
				base, tail, _ := strings.Cut(rest, "/")
				v = m.remote + "/" + m.remoteName(base)
				if tail != "" {
					v += "/" + tail
				}
			} else if k == "project" && v == m.local {
				v = m.remote
			}
			out.Add(k, v)
		}
	}
	return out
}

// mediaKinds are api.MediaItem's kinds.
var mediaKinds = map[string]bool{"screenshot": true, "recording": true, "report": true, "log": true, "note": true, "file": true}

// mountAgentRoute and mountProjectRoute are the routes about one agent and
// one project; mountSessionRoute a route about one session.
var (
	mountAgentRoute    = regexp.MustCompile(`^/v1/(agents|archived-agents)/([^/]+)/([^/]+)(/.*)?$`)
	mountProjectRoute  = regexp.MustCompile(`^/v1/projects/([^/]+)(/chat(/.*)?)$`)
	mountSessionRoute  = regexp.MustCompile(`^/v1/projects/([^/]+)/sessions/([^/]+)(/.*)?$`)
	mountMediaRoute    = regexp.MustCompile(`^/v1/media/([^/]+)(/.*)?$`)
	mountQuestionRoute = regexp.MustCompile(`^/v1/projects/([^/]+)/questions/([^/]+)(/.*)?$`)
	mountListRoute     = regexp.MustCompile(`^/v1/projects/([^/]+)/(questions|fleet)$`)
)

// mountProxy is the socket's API with the other computers' agents and
// sessions in its projects.
func (s *Server) mountProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if m := mountAgentRoute.FindStringSubmatch(path); m != nil {
			if base, machine, ok := splitMount(m[3]); ok {
				if r.Method == http.MethodPost && m[1] == "agents" && m[4] == "/review" {
					if handled, err := s.dropMounted(w, r, m[2], machine, base); err != nil {
						writeError(w, err)
						return
					} else if handled {
						return
					}
				}
				s.toMount(w, r, m[2], machine, "/v1/"+m[1]+"/{project}/"+url.PathEscape(base)+m[4], false, base)
				return
			}
		}
		if m := mountSessionRoute.FindStringSubmatch(path); m != nil {
			if base, machine, ok := splitMount(m[2]); ok {
				if s.keepMountedSessionHere(w, r, m[1], m[2], m[3]) {
					return
				}
				s.toMount(w, r, m[1], machine, "/v1/projects/{project}/sessions/"+url.PathEscape(base)+m[3], true, base)
				return
			}
		}
		if m := mountMediaRoute.FindStringSubmatch(path); m != nil {
			if base, machine, ok := splitMount(m[1]); ok {
				project := s.mountProjectOf(r.Context(), machine)
				s.toMount(w, r, project, machine, "/v1/media/"+url.PathEscape(base)+m[2], false, base)
				return
			}
		}
		if m := mountQuestionRoute.FindStringSubmatch(path); m != nil {
			if base, machine, ok := splitMount(m[2]); ok {
				s.toMount(w, r, m[1], machine, "/v1/projects/{project}/questions/"+url.PathEscape(base)+m[3], false, base)
				return
			}
		}
		r = r.WithContext(context.WithValue(r.Context(), mountsOnKey{}, true))
		if m := mountListRoute.FindStringSubmatch(path); m != nil && r.Method == http.MethodGet {
			s.withMountedList(w, r, next, m[1], m[2])
			return
		}
		if m := mountProjectRoute.FindStringSubmatch(path); m != nil {
			if base, machine, ok := splitMount(r.URL.Query().Get("session")); ok {
				s.toMount(w, r, m[1], machine, "/v1/projects/{project}"+m[2], true, base)
				return
			}
		}
		switch {
		case r.Method == http.MethodGet && path == "/v1/agents":
			s.withMounted(w, r, next, func(ctx context.Context) []any {
				var out []any
				for _, p := range s.mountProjects(ctx, r.URL.Query().Get("project")) {
					for _, a := range s.mountedAgents(ctx, p) {
						out = append(out, a)
					}
				}
				return out
			})
			return
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/v1/projects/") && strings.HasSuffix(path, "/sessions"):
			project := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/projects/"), "/sessions")
			if !strings.Contains(project, "/") {
				if r.URL.Query().Get("closed") == "true" {
					s.withMountedHistory(w, r, next, project)
					return
				}
				s.withMounted(w, r, next, func(ctx context.Context) []any {
					var out []any
					for _, ls := range s.mountedSessions(ctx, project) {
						out = append(out, ls)
					}
					return out
				})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// mountProjectOf is a project here with something of computer machine in
// it, which a media item (named by its id alone) is reached through.
func (s *Server) mountProjectOf(ctx context.Context, machine string) string {
	for _, p := range s.mountProjects(ctx, "") {
		if _, ok := s.mountMachine(ctx, p, machine); ok {
			return p
		}
	}
	return ""
}

// mountProjects are the projects whose lists get the other computers'
// agents: project, or every project here when "".
func (s *Server) mountProjects(ctx context.Context, project string) []string {
	if project != "" {
		return []string{project}
	}
	ps, err := s.store.Projects(ctx)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

// withMountedList serves a project's questions or fleet with the other
// computers' added.
func (s *Server) withMountedList(w http.ResponseWriter, r *http.Request, next http.Handler, project, what string) {
	pick := func(l mountList) []json.RawMessage { return l.questions }
	if what == "fleet" {
		pick = func(l mountList) []json.RawMessage { return l.fleet }
	}
	extra := s.mountedExtra(r.Context(), project, pick)
	if len(extra) == 0 {
		next.ServeHTTP(w, r)
		return
	}
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		copyRecorded(w, rec)
		return
	}
	if what == "questions" {
		var items []json.RawMessage
		if json.Unmarshal(rec.Body.Bytes(), &items) != nil {
			copyRecorded(w, rec)
			return
		}
		_ = writeJSON(w, http.StatusOK, append(items, extra...))
		return
	}
	var fleet map[string]json.RawMessage
	var agents []json.RawMessage
	if json.Unmarshal(rec.Body.Bytes(), &fleet) != nil || json.Unmarshal(fleet["agents"], &agents) != nil && fleet["agents"] != nil {
		copyRecorded(w, rec)
		return
	}
	fleet["agents"], _ = json.Marshal(append(agents, extra...))
	_ = writeJSON(w, http.StatusOK, fleet)
}

// withMounted serves a list with what more adds to it.
func (s *Server) withMounted(w http.ResponseWriter, r *http.Request, next http.Handler, more func(context.Context) []any) {
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, r)
	var items []json.RawMessage
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &items) != nil {
		copyRecorded(w, rec)
		return
	}
	extra := more(r.Context())
	if len(extra) == 0 {
		copyRecorded(w, rec)
		return
	}
	for _, x := range extra {
		b, _ := json.Marshal(x)
		items = append(items, b)
	}
	_ = writeJSON(w, http.StatusOK, items)
}

// errMountOffline is a request about another computer's agent or session
// while it can't be reached.
type errMountOffline struct{ name string }

func (e errMountOffline) Error() string {
	return e.name + " is offline: what it last synced shows, read-only, until it is back"
}

// toMount sends a request about computer machine's agent or session in
// project to it. route is the route there, with "{project}" for the
// project's name there; base is the agent's or session's name there.
func (s *Server) toMount(w http.ResponseWriter, r *http.Request, project, machine, route string, session bool, base string) {
	ctx := r.Context()
	m, ok := s.mountMachine(ctx, project, machine)
	if !ok {
		writeError(w, fmt.Errorf("%s/%s: no computer of this AgentBox Connect account has it in %s: %w", project, base+mountSep+machine, project, state.ErrNotFound))
		return
	}
	offline := func() {
		if r.Method == http.MethodGet && (strings.HasSuffix(route, "/chat") || (session && strings.HasSuffix(route, "/{project}/chat"))) {
			items, err := s.syncedChat(ctx, project, m.ID, base, session)
			if err == nil {
				ref := project + "/" + base + mountSep + m.ID
				if session {
					ref = project + "/" + api.LeadName + "." + base + mountSep + m.ID
				}
				// Options and commands as [], never null, as every chat's session
				// is sent (chat.go): the app reads them without a check.
				thread := api.ChatThread{Agent: ref, Session: offlineSession(), Items: items}
				if limit, _ := strconv.Atoi(r.URL.Query().Get("limit")); limit > 0 && len(thread.Items) > limit && r.URL.Query().Get("before") == "" {
					thread.Items, thread.Older = thread.Items[len(thread.Items)-limit:], true
				}
				_ = writeJSON(w, http.StatusOK, thread)
				return
			}
		}
		if r.Method == http.MethodGet && !session && strings.Count(route, "/") == 4 {
			// The agent itself, as last known.
			for _, a := range s.syncedAgents(ctx, project, m, false) {
				if a.Name == base+mountSep+m.ID {
					_ = writeJSON(w, http.StatusOK, a)
					return
				}
			}
		}
		_ = writeJSON(w, http.StatusServiceUnavailable, api.Error{Error: errMountOffline{m.Name}.Error()})
	}
	if s.mountIsDown(m.ID) {
		offline()
		return
	}
	rp, err := s.mountProjectName(ctx, m, project)
	if err != nil {
		if errors.As(err, new(errConnectOff)) {
			s.mountReached(m.ID, false)
			s.publishMountChange(project, m.ID)
			offline()
			return
		}
		writeError(w, err)
		return
	}
	rn := mountRenamer{local: project, remote: rp, machine: m.ID, on: m.on(true)}
	sess, err := s.connectSession(ctx, m.peer())
	if err != nil {
		if errors.As(err, new(errConnectOff)) || !s.connectLinked(ctx) {
			s.mountReached(m.ID, false)
			offline()
			return
		}
		writeError(w, err)
		return
	}
	s.touchMount(m, project, rp)
	target, err := url.Parse(sess.Origin + connectAPIPath + strings.Replace(route, "{project}", url.PathEscape(rp), 1))
	if err != nil {
		writeError(w, err)
		return
	}
	target.RawQuery = rn.unrenameQuery(r.URL.Query()).Encode()
	var body []byte
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		if body, err = io.ReadAll(io.LimitReader(r.Body, 96<<20)); err != nil {
			writeError(w, err)
			return
		}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			body = rn.unrename(body)
		}
	}
	s.connectReverseProxy(w, r, target, sess, body, m, func(raw []byte) []byte { return rn.rename(raw) }, offline)
}

// connectReverseProxy sends r to target over session sess with computer m,
// passing streams and WebSocket upgrades on, with JSON answers through
// rename when given. offline answers when m can't be reached.
func (s *Server) connectReverseProxy(w http.ResponseWriter, r *http.Request, target *url.URL, sess connectPeer, body []byte, m mountMachine, rename func([]byte) []byte, offline func()) {
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = target
			pr.Out.Host = target.Host
			for _, h := range []string{"Cookie", "Origin", "Referer", "Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-Dest"} {
				pr.Out.Header.Del(h)
			}
			pr.Out.Header.Set("Authorization", "Bearer "+sess.Token)
			if body != nil {
				pr.Out.Body = io.NopCloser(bytes.NewReader(body))
				pr.Out.ContentLength = int64(len(body))
				pr.Out.Header.Set("Content-Length", strconv.Itoa(len(body)))
			}
		},
		Transport:     s.connectHTTP().Transport,
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				// The session it ended: asked for again next time.
				s.endConnectSession(context.WithoutCancel(r.Context()), m.ID, sess)
			case http.StatusBadGateway, http.StatusServiceUnavailable, 530:
				if resp.Header.Get("Content-Type") != "application/json" {
					return errConnectOff{m.Name, fmt.Errorf("its address answered %d", resp.StatusCode)}
				}
			}
			s.mountReached(m.ID, true)
			if rename == nil || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
				return nil
			}
			raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
			_ = resp.Body.Close()
			if err != nil {
				return err
			}
			out := rename(raw)
			resp.Body = io.NopCloser(bytes.NewReader(out))
			resp.ContentLength = int64(len(out))
			resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			s.mountReached(m.ID, false)
			if offline != nil {
				offline()
				return
			}
			_ = writeJSON(w, http.StatusBadGateway, api.Error{Error: fmt.Sprintf("%s can't be reached: %v", m.Name, err)})
		},
	}
	rp.ServeHTTP(w, r)
}

// touchMount follows computer m's events of project (rp there) while
// something of it is open here, until mountIdle after the last request.
func (s *Server) touchMount(m mountMachine, project, rp string) {
	s.followMount(m, project, rp, false)
}

// watchMount follows the events that move what the app counts of computer
// m's agents in project, all the while the app lists them (mountWatchIdle
// after it last did): their state, the state of their chats (not what they
// say), their questions, reviews and notifications (?lite=1).
func (s *Server) watchMount(m mountMachine, project, rp string) {
	s.followMount(m, project, rp, true)
}

const mountWatchIdle = 10 * time.Minute

func (s *Server) followMount(m mountMachine, project, rp string, lite bool) {
	key := mountKey(m.ID, project)
	if lite {
		key = "lite\x00" + key
	}
	s.mounts.mu.Lock()
	if s.mounts.relays == nil {
		s.mounts.relays = map[string]*mountRelay{}
	}
	rl := s.mounts.relays[key]
	start := rl == nil
	if start {
		rl = &mountRelay{}
		s.mounts.relays[key] = rl
	}
	rl.touched = time.Now()
	s.mounts.mu.Unlock()
	if start {
		go s.relayMount(m, project, rp, key, rl, lite)
	}
}

// fullRelay says whether project's events on computer m are followed whole
// now, which a lite relay then leaves to it.
func (s *Server) fullRelay(machine, project string) bool {
	s.mounts.mu.Lock()
	defer s.mounts.mu.Unlock()
	return s.mounts.relays[mountKey(machine, project)] != nil
}

func (s *Server) relayMount(m mountMachine, project, rp, key string, rl *mountRelay, lite bool) {
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	defer func() {
		s.mounts.mu.Lock()
		if s.mounts.relays[key] == rl {
			delete(s.mounts.relays, key)
		}
		s.mounts.mu.Unlock()
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mounts.mu.Lock()
	rl.cancel = cancel
	s.mounts.mu.Unlock()
	rn := mountRenamer{local: project, remote: rp, machine: m.ID, on: m.on(true)}
	idleAfter := mountIdle
	query := "?project=" + url.QueryEscape(rp)
	if lite {
		idleAfter, query = mountWatchIdle, query+"&lite=1"
	}
	idle := func() bool {
		s.mounts.mu.Lock()
		defer s.mounts.mu.Unlock()
		return time.Since(rl.touched) > idleAfter
	}
	wait := time.Second
	for ctx.Err() == nil && !idle() {
		err := s.followConnectEvents(ctx, m.peer(), query, idle, func(ev api.Event) {
			if ev.Type == api.EventLAN || ev.Type == api.EventShare {
				return
			}
			// A notification comes once, by the lite relay; the rest of the
			// project's events by the whole one while it runs.
			notice := ev.Type == api.EventNotification
			switch {
			case lite && notice:
			case lite:
				if s.fullRelay(m.ID, project) {
					return
				}
			case notice:
				return
			}
			data := rn.rename(ev.Data)
			if ev.Type == api.EventLeadSessionStatus {
				// Its own sessions: the list here is this computer's with
				// every other's (mountSessionStatus).
				s.mountSessionStatus(m, project, data)
				return
			}
			s.events.publish(ev.Type, json.RawMessage(markVia(data, m.ID)))
		})
		if err != nil && ctx.Err() == nil {
			if s.mountReached(m.ID, false) {
				s.publishMountChange(project, m.ID)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, 15*time.Second)
	}
}

// followConnectEvents reads computer p's event stream (query on
// /lan/peer/stream) until it ends, stop says so, or ctx ends.
func (s *Server) followConnectEvents(ctx context.Context, p connect.Peer, query string, stop func() bool, each func(api.Event)) error {
	sess, err := s.connectSession(ctx, p)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, strings.Replace(sess.Origin, "http", "ws", 1)+connectStreamPath+query, &websocket.DialOptions{
		HTTPClient: s.connectHTTP(),
		HTTPHeader: http.Header{"Authorization": {"Bearer " + sess.Token}},
	})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			s.endConnectSession(ctx, p.ID, sess)
		}
		return fmt.Errorf("%s's events: %w", p.Name, err)
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(32 << 20)
	for {
		if stop != nil && stop() {
			return nil
		}
		rctx, rcancel := context.WithTimeout(ctx, remoteSilence)
		_, data, err := conn.Read(rctx)
		rcancel()
		if err != nil {
			return err
		}
		var ev api.Event
		if json.Unmarshal(data, &ev) != nil || ev.Type == "" || ev.Type == shareBeat {
			continue
		}
		s.mountReached(p.ID, true)
		each(ev)
	}
}

// connectEnvironment answers /v1/connect/machines/{id}/api/{route...}: the
// route on that computer, for a window switched to it.
func (s *Server) connectEnvironment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, linked, err := s.findConnectMachine(ctx, r.PathValue("id"))
	if !linked {
		writeError(w, errConnectNotLinked)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	route := "/" + r.PathValue("route")
	if r.Method == http.MethodGet && route == "/v1/events" {
		s.connectEnvironmentEvents(w, r, p)
		return
	}
	sess, err := s.connectSession(ctx, p)
	if err != nil {
		_ = writeJSON(w, http.StatusBadGateway, api.Error{Error: err.Error()})
		return
	}
	target, err := url.Parse(sess.Origin + connectEnvPath + route)
	if err != nil {
		writeError(w, err)
		return
	}
	target.RawQuery = r.URL.RawQuery
	s.connectReverseProxy(w, r, target, sess, nil, mountMachine{ID: p.ID, Name: p.Name}, nil, nil)
}

// connectEnvironmentEvents is computer p's event stream as server-sent
// events, as this daemon's own (eventStream).
func (s *Server) connectEnvironmentEvents(w http.ResponseWriter, r *http.Request, p connect.Peer) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, errors.New("streaming isn't supported on this connection"))
		return
	}
	ctx := r.Context()
	// Reached first, so a computer that is off is an error the app shows,
	// not a stream that says nothing.
	if _, err := s.connectSession(ctx, p); err != nil {
		_ = writeJSON(w, http.StatusBadGateway, api.Error{Error: err.Error()})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	var mu sync.Mutex
	done := make(chan error, 1)
	go func() {
		done <- s.followConnectEvents(ctx, p, "", nil, func(ev api.Event) {
			data, _ := json.Marshal(ev)
			mu.Lock()
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
			flusher.Flush()
			mu.Unlock()
		})
	}()
	keepalive := time.NewTicker(cmp.Or(s.keepalive, 15*time.Second))
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			// Ended: the app connects again, as to a daemon that restarted.
			return
		case <-keepalive.C:
			mu.Lock()
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
			mu.Unlock()
		}
	}
}

// connectNever is what another computer of the account never reaches
// here, through either path, by group: what the refusal says, and the
// routes, matched against "METHOD /path".
var connectNever = []struct {
	what string
	re   *regexp.Regexp
}{
	{"secrets", regexp.MustCompile(`^\S+ (/v1/secrets|.*/secrets)(/|$)`)},
	{"AI accounts' credentials and logins", regexp.MustCompile(`^\S+ (/v1/auth(/|$)|.*/(credentials?|browser-cookies)(/|$))`)},
	{"the AgentBox Connect sign-in and linking", regexp.MustCompile(`^\S+ /v1/connect(/|$)`)},
	{"pairing and sharing", regexp.MustCompile(`^\S+ /v1/(lan|share|remote|paired-leads)(/|$)`)},
	{"minting tokens", regexp.MustCompile(`^\S+ /v1/pools(/|$)`)},
	{"debugging", regexp.MustCompile(`^\S+ /(debug|v1/diagnostics|v1/processes)(/|$)`)},
	{"files outside the agents' worktrees", regexp.MustCompile(`^(POST /v1/projects$|\S+ /v1/projects/(clone|layout)|\S+ /v1/projects/[^/]+/files|\S+ /v1/(transfer|migration|skills/(scan|import)|reports)|GET /v1/preview)(/|$)`)},
}

// connectAgentRoutes are the routes of /lan/peer/api/: those showing
// another computer's agents and sessions in a project here sends
// (mountProxy).
var connectAgentRoutes = []*regexp.Regexp{
	regexp.MustCompile(`^GET /v1/agents$`),
	regexp.MustCompile(`^\S+ /v1/(agents|archived-agents)/[^/]+/[^/]+(/.*)?$`),
	regexp.MustCompile(`^GET /v1/projects/[^/]+/(questions|review|fleet|sessions)$`),
	regexp.MustCompile(`^\S+ /v1/projects/[^/]+/(questions|sessions)/[^/]+(/.*)?$`),
	regexp.MustCompile(`^\S+ /v1/projects/[^/]+/chat(/.*)?$`),
	regexp.MustCompile(`^(GET|PATCH|DELETE) /v1/media/[^/]+(/(file|thumb|steps))?$`),
}

// connectRefusal is why another computer can't send method route here,
// through /lan/peer/api/ (whole false) or /lan/peer/env/; "" when it can.
func connectRefusal(method, route string, whole bool) string {
	line := method + " " + route
	for _, n := range connectNever {
		if n.re.MatchString(line) {
			return fmt.Sprintf("another computer of this AgentBox Connect account can't reach %s here (%s %s)", n.what, method, route)
		}
	}
	if !strings.HasPrefix(route, "/v1/") || strings.Contains(route, "/../") || strings.HasSuffix(route, "/..") || strings.Contains(route, "//") {
		return "no such route"
	}
	if whole {
		return ""
	}
	for _, re := range connectAgentRoutes {
		if re.MatchString(line) {
			return ""
		}
	}
	return fmt.Sprintf("another computer of this AgentBox Connect account reaches only its agents and chats here, not %s %s", method, route)
}

// connectPeerServeEnv serves a window switched to this computer from another
// one of the account, overviews of what it may read included.
func (s *Server) connectPeerServeEnv(w http.ResponseWriter, r *http.Request, route string) {
	r2 := r.Clone(r.Context())
	r2.URL.Path, r2.URL.RawPath = route, ""
	offersOverview(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.connectPeerServeAPI(w, r, r.URL.Path, true)
	})).ServeHTTP(w, r2)
}

// connectPeerServeAPI serves another computer of this account route, one
// of the app's: one of connectAgentRoutes, or with whole any but
// connectNever's.
func (s *Server) connectPeerServeAPI(w http.ResponseWriter, r *http.Request, route string, whole bool) {
	if why := connectRefusal(r.Method, route, whole); why != "" {
		_ = writeJSON(w, http.StatusForbidden, api.Error{Error: why})
		return
	}
	s.lan.mu.Lock()
	if s.lan.api == nil {
		s.lan.api = s.routes()
	}
	routes := s.lan.api
	s.lan.mu.Unlock()
	r2 := r.Clone(r.Context())
	r2.URL.Path, r2.URL.RawPath = route, ""
	r2.Header.Del("Authorization")
	routes.ServeHTTP(w, r2)
}

// connectPeerStream is this computer's events for another of the account's,
// as a WebSocket: every event, or with ?project= only that project's.
func (s *Server) connectPeerStream(w http.ResponseWriter, r *http.Request) {
	if statuses, err := s.manager(nil).List(r.Context(), ""); err == nil {
		s.publishAgentChanges(statuses)
	}
	events, unsubscribe := s.events.subscribe()
	defer unsubscribe()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	ctx := conn.CloseRead(r.Context())
	project := r.URL.Query().Get("project")
	wants := func(ev api.Event) bool {
		if ev.Type == api.EventLAN || ev.Type == api.EventShare || ev.Type == shareNameEventType || ev.Type == shareLeadEvent || ev.Type == shareNoticeEvent {
			return false
		}
		if isVia(ev.Data) {
			return false
		}
		return project == "" || eventProject(ev.Data) == project
	}
	// lite is what moves the counts only: a chat event's session, not its
	// items, which a chat open there asks for whole.
	lite := r.URL.Query().Get("lite") == "1"
	slim := func(ev api.Event) (api.Event, bool) {
		if ev.Type == api.EventLeadSessionStatus {
			return ownSessionStatus(ev)
		}
		if !lite || ev.Type != api.EventChat {
			return ev, true
		}
		var ce api.ChatEvent
		if json.Unmarshal(ev.Data, &ce) != nil || ce.Session == nil {
			return ev, false
		}
		ce.Item, ce.Append = nil, nil
		data, err := json.Marshal(ce)
		if err != nil {
			return ev, false
		}
		ev.Data = data
		return ev, true
	}
	send := func(ev api.Event) error {
		data, _ := json.Marshal(ev)
		wctx, cancel := context.WithTimeout(ctx, shareWriteTimeout)
		defer cancel()
		return conn.Write(wctx, websocket.MessageText, data)
	}
	for _, change := range s.agentStates() {
		data, _ := json.Marshal(change)
		if ev := (api.Event{Type: api.EventAgent, Time: time.Now(), Data: data}); wants(ev) && send(ev) != nil {
			return
		}
	}
	keepalive := time.NewTicker(cmp.Or(s.keepalive, 15*time.Second))
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-keepalive.C:
			if send(api.Event{Type: shareBeat, Time: time.Now(), Data: json.RawMessage(`{}`)}) != nil {
				return
			}
		case ev := <-events:
			if !wants(ev) {
				continue
			}
			if ev, ok := slim(ev); ok && send(ev) != nil {
				return
			}
		}
	}
}

// mountSessionStatus takes computer m's open sessions of project, as its
// status event listed them, and tells the app the whole list here.
func (s *Server) mountSessionStatus(m mountMachine, project string, data []byte) {
	var change api.LeadSessionStatusChange
	if json.Unmarshal(data, &change) != nil {
		return
	}
	s.mounts.mu.Lock()
	if l := s.mounts.lists[mountKey(m.ID, project)]; l != nil && !l.at.IsZero() {
		l.sessions = change.Sessions
	}
	s.mounts.mu.Unlock()
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	list, err := s.apiSessions(ctx, project, false)
	if err != nil {
		return
	}
	list = append(list, s.mountedSessions(ctx, project)...)
	s.publishVia(api.EventLeadSessionStatus, api.LeadSessionStatusChange{Project: project, Sessions: list}, m.ID)
}

// ownSessionStatus is a session status event with only this computer's own
// sessions, as another computer is sent it.
func ownSessionStatus(ev api.Event) (api.Event, bool) {
	var change api.LeadSessionStatusChange
	if json.Unmarshal(ev.Data, &change) != nil {
		return ev, false
	}
	own := change.Sessions[:0]
	for _, ls := range change.Sessions {
		if ls.Computer == nil {
			own = append(own, ls)
		}
	}
	change.Sessions = own
	data, err := json.Marshal(change)
	if err != nil {
		return ev, false
	}
	ev.Data = data
	return ev, true
}

// stopMountRelays stops following every other computer's events.
func (s *Server) stopMountRelays() {
	s.mounts.mu.Lock()
	defer s.mounts.mu.Unlock()
	for key, rl := range s.mounts.relays {
		if rl.cancel != nil {
			rl.cancel()
		}
		delete(s.mounts.relays, key)
	}
}
