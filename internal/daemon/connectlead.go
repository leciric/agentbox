package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/state"
)

// A lead directing agents on the account's other AgentBox Connect computers,
// as it does on a hub's machines (peers.go), over the session this computer
// keeps with each (connectpeers.go) instead of through a hub.
//
//   - The lead names a Connect computer as it names a hub machine: machine
//     on its tools, agent-03@<name>. leadOnMachine falls to it when no hub
//     machine has the name, and sends the lead route to that computer's
//     /lan/peer/lead/<route> with the session's token (leadOnConnectMachine).
//     list_resources machines lists the computers (connectMachines), each
//     asked whether it has the project, so one that is off says so.
//   - The other computer serves it (connectPeerAPI) only for a session the
//     service asked for on behalf of one of the account's computers
//     (state.Phone.ConnectMachine), sent as a Bearer token over its Connect
//     tunnel: phones, browsers and QR-paired devices get nothing here. Only
//     the routes create, tell, read, retire and list need, and answering the
//     questions their agents ask, reach it (connectLeadRoutes).
//   - The project has to be there already, cloned from the same repository:
//     a create on a computer that hasn't it is refused, saying so. Nothing
//     is cloned or synced for a Connect computer.
//   - Its agents remember who made them (state.PeerAgent, OriginID
//     "connect:<id>"), and their notices go back to that computer's lead
//     over this computer's own session with it (deliverConnectEvent),
//     kept there as remote agents (state.RemoteAgent) as a hub peer's are.

const (
	// connectOriginPrefix marks a Connect computer: in a remote agent's
	// MachineID on the lead's computer, and in a peer agent's OriginID on the
	// computer it runs on, before the other's Connect id.
	connectOriginPrefix = "connect:"
	// connectMachineDevice is how the service names a computer asking for a
	// session with another (connect/src/index.ts, machineClientId).
	connectMachineDevice = "machine_"
	// connectPeerPath is what a computer's lead reaches another under.
	connectPeerPath = "/lan/peer"
)

// connectLeadRoutes are the lead routes another Connect computer's lead may
// send here: fewer than a hub peer's (peerLeadRoutes), only what list_agents,
// create_agent, tell_agent, read_agent and retire_agent use, and answering
// the questions the agents it made ask, which its notices bring it.
var connectLeadRoutes = func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, pattern := range []string{
		"GET /v1/project/agents",
		"POST /v1/project/agents",
		"GET /v1/project/archived-agents",
		"GET /v1/project/agents/{agent}/chat",
		"POST /v1/project/agents/{agent}/chat/messages",
		"GET /v1/project/agents/{agent}/diff",
		"POST /v1/project/retire",
		"GET /v1/project/questions",
		"POST /v1/project/questions/{id}/answer",
	} {
		mux.Handle(pattern, http.NotFoundHandler())
	}
	return mux
}()

// connectLeadRoute reports whether a lead route may be sent to a Connect
// computer.
func connectLeadRoute(method, route string) bool {
	r, err := http.NewRequest(method, "http://agentbox"+route, nil)
	if err != nil {
		return false
	}
	_, pattern := connectLeadRoutes.Handler(r)
	return pattern != ""
}

// connectComputers is what this computer keeps of the account's others: the
// service's list, trusted for peerCacheFor.
type connectComputers struct {
	mu     sync.Mutex
	listed time.Time
	peers  []connect.Peer
	err    error
}

// connectComputerList lists the account's other computers, from a cache
// unless fresh. linked is false when this computer isn't signed in.
func (s *Server) connectComputerList(ctx context.Context, fresh bool) (peers []connect.Peer, linked bool, err error) {
	c, linked, err := s.connectInfo(ctx)
	if !linked {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	l := &s.connectList
	l.mu.Lock()
	defer l.mu.Unlock()
	if !fresh && time.Since(l.listed) < peerCacheFor {
		return l.peers, true, l.err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	peers, err = s.connectClient(c).Peers(ctx)
	if err != nil {
		err = fmt.Errorf("asking AgentBox Connect for this account's other computers: %w", err)
	}
	l.listed, l.peers, l.err = time.Now(), peers, err
	return peers, true, err
}

// findConnectMachine is the account's other computer a lead named, by its
// name or Connect id. linked is false when this computer isn't signed in to
// Connect, and then nothing else is said.
func (s *Server) findConnectMachine(ctx context.Context, name string) (connect.Peer, bool, error) {
	if id, ok := strings.CutPrefix(name, connectOriginPrefix); ok {
		name = id // the app names it by its ID (api.Machine)
	}
	find := func(peers []connect.Peer) (connect.Peer, bool) {
		for _, p := range peers {
			if p.Name == name || p.ID == name {
				return p, true
			}
		}
		for _, p := range peers {
			if strings.EqualFold(p.Name, name) {
				return p, true
			}
		}
		return connect.Peer{}, false
	}
	peers, linked, err := s.connectComputerList(ctx, false)
	if !linked {
		return connect.Peer{}, false, nil
	}
	if p, ok := find(peers); ok && err == nil {
		return p, true, nil
	}
	// Just linked: the cache is the last to know.
	if peers, _, err = s.connectComputerList(ctx, true); err != nil {
		return connect.Peer{}, true, err
	}
	if p, ok := find(peers); ok {
		return p, true, nil
	}
	if len(peers) == 0 {
		return connect.Peer{}, true, fmt.Errorf("no computer is called %q: this AgentBox Connect account has no other computer; sign another in to it first", name)
	}
	names := make([]string, len(peers))
	for i, p := range peers {
		names[i] = p.Name
	}
	return connect.Peer{}, true, fmt.Errorf("no computer is called %q on this AgentBox Connect account; its other computers are %s (list_resources machines)", name, strings.Join(names, ", "))
}

// connectHTTP is the client this computer reaches the others with.
func (s *Server) connectHTTP() *http.Client {
	if s.connect.http != nil {
		return s.connect.http
	}
	return http.DefaultClient
}

// errConnectOff is a Connect computer that couldn't be reached.
type errConnectOff struct {
	name  string
	cause error
}

func (e errConnectOff) Error() string {
	return fmt.Sprintf("%s is off, or AgentBox isn't running there (%v), so nothing was sent to it: work here, or wait until it is back", e.name, e.cause)
}

func (e errConnectOff) Unwrap() error { return e.cause }

// connectSession is this computer's session with p, opened if it has none.
// One that waits for approval on p, or can't be opened, is an error the lead
// can act on.
func (s *Server) connectSession(ctx context.Context, p connect.Peer) (connectPeer, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	open, err := s.openConnectPeer(ctx, p.ID)
	switch {
	case err != nil && (errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "can't be reached")):
		return connectPeer{}, errConnectOff{p.Name, err}
	case err != nil:
		return connectPeer{}, fmt.Errorf("opening %s through AgentBox Connect: %w", p.Name, err)
	case open.ApprovalCode != "":
		return connectPeer{}, fmt.Errorf("%s asks for new devices to be approved: approve %s there, in Settings → Connect, then ask again", p.Name, open.ApprovalCode)
	}
	return connectPeer{Origin: open.URL, Token: open.Token}, nil
}

// headerNotAComputer marks a refusal of a session that isn't known to be one
// of the account's computers'.
const headerNotAComputer = "X-AgentBox-Not-A-Computer"

// endConnectSession ends this computer's session with computer id, there
// (/lan/unpair) and here, so the next request asks for a new one.
func (s *Server) endConnectSession(ctx context.Context, id string, sess connectPeer) {
	if req, err := http.NewRequestWithContext(ctx, http.MethodPost, sess.Origin+"/lan/unpair", nil); err == nil {
		req.Header.Set("Authorization", "Bearer "+sess.Token)
		if resp, err := s.connectHTTP().Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}
	peers := s.connectPeers(ctx)
	if p, ok := peers[id]; ok && p.Token == sess.Token {
		delete(peers, id)
		_ = s.saveConnectPeers(ctx, peers)
	}
}

// connectDo sends one request to p over this computer's session with it,
// opening it first, and once more with a new session when p ended the one it
// had. The answer is the computer's, whatever its status.
func (s *Server) connectDo(ctx context.Context, p connect.Peer, method, path string, header http.Header, body []byte) (*http.Response, error) {
	for try := 0; ; try++ {
		sess, err := s.connectSession(ctx, p)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, sess.Origin+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		for k, v := range header {
			req.Header[k] = v
		}
		req.Header.Set("Authorization", "Bearer "+sess.Token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := s.connectHTTP().Do(req)
		if err != nil {
			return nil, errConnectOff{p.Name, err}
		}
		switch {
		case resp.StatusCode == http.StatusForbidden && resp.Header.Get(headerNotAComputer) != "" && try == 0:
			// A session from before p recorded which computer asked for
			// it: ended here and there, and a new one asked for.
			_ = resp.Body.Close()
			s.endConnectSession(ctx, p.ID, sess)
			continue
		case resp.StatusCode == http.StatusUnauthorized && try == 0:
			// Ended since it was opened, by another request replacing it say:
			// connectSession finds that out, or the one that took its place.
			_ = resp.Body.Close()
			continue
		case resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == 530:
			_ = resp.Body.Close()
			return nil, errConnectOff{p.Name, fmt.Errorf("its address answered %d", resp.StatusCode)}
		case resp.StatusCode/100 == 2 && !isJSON(resp) && resp.StatusCode != http.StatusNoContent:
			// Its phone page: an AgentBox from before this.
			_ = resp.Body.Close()
			return nil, errConnectAnswer{fmt.Errorf("%s runs an AgentBox (%s) that can't take agents from another computer's lead: update it", p.Name, orUnknown(p.Version))}
		}
		return resp, nil
	}
}

func isJSON(resp *http.Response) bool {
	t, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return t == "application/json"
}

func orUnknown(v string) string {
	if v == "" {
		return "an older version"
	}
	return v
}

// connectCall is connectDo with a JSON body and answer.
func (s *Server) connectCall(ctx context.Context, p connect.Peer, method, path string, header http.Header, body, out any) error {
	var data []byte
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			return err
		}
	}
	resp, err := s.connectDo(ctx, p, method, path, header, data)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	got, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		var e api.Error
		if json.Unmarshal(got, &e) == nil && e.Error != "" {
			return errConnectAnswer{errors.New(e.Error)}
		}
		return errConnectAnswer{fmt.Errorf("%s answered %s", p.Name, resp.Status)}
	}
	if out != nil && len(got) > 0 {
		return json.Unmarshal(got, out)
	}
	return nil
}

// connectMachines are the account's other Connect computers for
// list_resources machines, each asked whether it has project; one that is
// off says so. None when this computer isn't signed in to Connect.
func (s *Server) connectMachines(ctx context.Context, project string) ([]api.Machine, error) {
	peers, linked, err := s.connectComputerList(ctx, true)
	if !linked {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	repo, repoErr := s.projectRepo(ctx, project)
	out := make([]api.Machine, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		out[i] = api.Machine{ID: connectOriginPrefix + p.ID, Name: p.Name, Hostname: p.Hostname, From: api.MachineFromConnect}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			var found peerProjectAnswer
			h := http.Header{}
			h.Set(headerPeerRepo, repo)
			err := s.connectCall(ctx, p, http.MethodGet, connectPeerPath+"/project", h, nil, &found)
			var off errConnectOff
			switch {
			case errors.As(err, &off):
				out[i].Error = "off, or AgentBox isn't running there"
				return
			case err != nil:
				out[i].Online, out[i].Error = true, err.Error()
				return
			}
			out[i].Online = true
			if repoErr != nil {
				out[i].Error = repoErr.Error()
				return
			}
			out[i].HasProject, out[i].Project = found.Has, found.Project
		})
	}
	wg.Wait()
	return out, nil
}

// leadOnConnectMachine sends a lead route to a Connect computer and passes
// its answer back as it is.
func (s *Server) leadOnConnectMachine(w http.ResponseWriter, r *http.Request, project, route string, p connect.Peer) error {
	if !connectLeadRoute(r.Method, route) {
		return fmt.Errorf("%s %s can't be sent to %s, a computer of this AgentBox Connect account: only listing, creating, telling, reading and retiring agents can", r.Method, route, p.Name)
	}
	if makesAgent(r.Method, route) {
		if err := s.checkSentCreate(r, project, connectOriginPrefix+p.ID, p.Name); err != nil {
			return err
		}
	}
	repo, err := s.projectRepo(r.Context(), project)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return err
	}
	h := http.Header{}
	h.Set(headerPeerProject, project)
	h.Set(headerPeerRepo, repo)
	h.Set(headerPeerSession, sessionFrom(r))
	path := connectPeerPath + "/lead" + route
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	resp, err := s.connectDo(r.Context(), p, r.Method, path, h, body)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK && r.Method == http.MethodPost && route == "/v1/project/retire" {
		s.noteRemoteRetired(resp, project, hubapi.HubEnvironment{ID: connectOriginPrefix + p.ID, Name: p.Name}, askedRetireBody(body))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		// Its refusal, saying which computer refused.
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var e api.Error
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = "answered " + resp.Status
		}
		return writeJSON(w, resp.StatusCode, api.Error{Error: p.Name + ": " + e.Error})
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 64<<20))
	return nil
}

// connectPeerAPI serves another computer of this AgentBox Connect account:
// whether it has a project, the notices of the agents its lead made here,
// and the lead routes its lead sends (connectLeadRoutes). Only a session the
// service asked for on that computer's behalf, as a Bearer token, gets in.
func (s *Server) connectPeerAPI(w http.ResponseWriter, r *http.Request, addr string) {
	if _, bearer := lanBearer(r); !bearer {
		writeLANError(w, http.StatusForbidden, "only another computer of this AgentBox Connect account reaches "+r.URL.Path)
		return
	}
	p, ok := s.lanPhoneOf(w, r, addr)
	if !ok {
		return
	}
	if p.ConnectMachine == "" {
		// A phone's, or a computer's from before sessions said whose they
		// are: that computer ends it and asks for a new one (connectDo).
		w.Header().Set(headerNotAComputer, "1")
		writeLANError(w, http.StatusForbidden, "only another computer of this AgentBox Connect account reaches "+r.URL.Path)
		return
	}
	if err := s.serveConnectPeer(w, r, p); err != nil {
		writeError(w, err)
	}
}

func (s *Server) serveConnectPeer(w http.ResponseWriter, r *http.Request, p state.Phone) error {
	peer := hubapi.HubEnvironment{ID: connectOriginPrefix + p.ConnectMachine, Name: p.Name}
	repo := r.Header.Get(headerPeerRepo)
	path := strings.TrimPrefix(r.URL.Path, connectPeerPath)
	switch {
	case r.Method == http.MethodGet && path == "/project":
		found, err := s.connectProjectFor(r.Context(), repo)
		if errors.Is(err, state.ErrNotFound) {
			return writeJSON(w, http.StatusOK, peerProjectAnswer{})
		} else if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, peerProjectAnswer{Has: true, Project: found.Name})
	case r.Method == http.MethodGet && path == "/load":
		return writeJSON(w, http.StatusOK, s.placeLoadHere(r.Context()))
	case r.Method == http.MethodPost && path == "/events":
		return s.peerEventIn(w, r, peer)
	case strings.HasPrefix(path, "/api/"):
		// The app on that computer, showing this one's agents and sessions
		// (connectview.go).
		s.connectPeerServeAPI(w, r, strings.TrimPrefix(path, "/api"), false)
		return nil
	case strings.HasPrefix(path, "/env/"):
		// A window there switched to this computer.
		s.connectPeerServeEnv(w, r, strings.TrimPrefix(path, "/env"))
		return nil
	case r.Method == http.MethodGet && path == "/stream":
		s.connectPeerStream(w, r)
		return nil
	}
	route, ok := strings.CutPrefix(path, "/lead")
	if !ok || !connectLeadRoute(r.Method, route) {
		return writeJSON(w, http.StatusForbidden, api.Error{Error: fmt.Sprintf("another computer's lead can't send %s %s here", r.Method, route)})
	}
	if repo == "" {
		return errors.New("the other computer didn't say which repository the project is")
	}
	proj, err := s.connectProjectFor(r.Context(), repo)
	if errors.Is(err, state.ErrNotFound) {
		return fmt.Errorf("it has no project cloned from %s, so nothing was done there: add the project on it first, from the same repository. "+
			"AgentBox doesn't copy projects between the account's computers", repo)
	} else if err != nil {
		return err
	}
	if r.Method == http.MethodPost && route == "/v1/project/agents" {
		var req api.CreateAgentRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		req.Project = proj.Name
		req.OriginID, req.OriginName, req.OriginProject = peer.ID, peer.Name, r.Header.Get(headerPeerProject)
		req.OriginSession = r.Header.Get(headerPeerSession)
		j, err := s.createAgentJob(r.Context(), req, true)
		if err != nil {
			return err
		}
		s.logf("connect: %s's lead (%s) is creating an agent in %s here", peer.Name, req.OriginProject, proj.Name)
		return writeJSON(w, http.StatusAccepted, j)
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path, r2.URL.RawPath = route, ""
	s.leadRoutes(proj.Name, "").ServeHTTP(w, r2)
	return nil
}

// connectProjectFor is this computer's project cloned from repo, or
// state.ErrNotFound: never cloned for a Connect computer.
func (s *Server) connectProjectFor(ctx context.Context, repo string) (state.Project, error) {
	if repo == "" {
		return state.Project{}, state.ErrNotFound
	}
	p, _, err := s.peerProjectFor(ctx, repo, false)
	return p, err
}

// deliverConnectEvent tells the Connect computer whose lead made an agent
// about it, over this computer's session with it, trying again while it
// can't be reached (sendPeerEvent).
func (s *Server) deliverConnectEvent(id, name string, ev peerEvent) {
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	p := connect.Peer{ID: id, Name: name}
	var err error
	for i := 0; ; i++ {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = s.connectCall(cctx, p, http.MethodPost, connectPeerPath+"/events", nil, ev, nil)
		cancel()
		if err == nil {
			return
		}
		if i >= len(peerRetries) {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(peerRetries[i]):
		}
	}
	s.logf("connect: couldn't tell %s about %s (%s): %v", name, ev.Agent, ev.Status, err)
}

// createAgentOnMachine is the app's create (POST /v1/agents) with a machine:
// sent to it as the project's lead sends its create_agent there
// (leadOnMachine), so the agent's notices come back to the project's chat.
// When nobody named it (placeNew chose it), the reply is a job here, ended
// already, that says so: what follows the job it is answered finds one.
func (s *Server) createAgentOnMachine(w http.ResponseWriter, r *http.Request, req api.CreateAgentRequest) error {
	machine := strings.TrimSpace(req.Machine)
	if peer, ok := sharePeerFrom(r.Context()); ok && peer.ID != "" {
		return shareRefused{"run agents on this AgentBox's other machines"}
	}
	p, err := s.store.Project(r.Context(), req.Project)
	if err != nil {
		return err
	}
	to := req.Machine
	req.Machine = ""
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	out, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		"/v1/project/machines/"+url.PathEscape(machine)+"/api/v1/project/agents", bytes.NewReader(body))
	if err != nil {
		return err
	}
	out.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.leadRoutes(p.Name, req.LeadSession).ServeHTTP(rec, out)
	var j api.Job
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &j) != nil {
		copyRecorded(w, rec)
		return nil
	}
	j.Machine = to
	if req.PlaceNotice == "" {
		return writeJSON(w, http.StatusAccepted, j)
	}
	said, err := s.jobs.start("create", p.Name, func(_ context.Context, log io.Writer) (any, error) {
		_, _ = fmt.Fprintf(log, "%s Job %s there makes it.\n", req.PlaceNotice, j.ID)
		return nil, nil
	})
	if err == nil {
		var ended api.Job
		if ended, err = said.follow(r.Context(), 0, func(string) error { return nil }); err == nil {
			ended.AI, ended.Machine, ended.Notice = j.AI, j.Machine, strings.TrimSpace(j.Notice+" "+req.PlaceNotice)
			return writeJSON(w, http.StatusAccepted, ended)
		}
	}
	// It is being made all the same: that must not read as a failure.
	s.logf("connect: saying where %s's agent went: %v", p.Name, err)
	return writeJSON(w, http.StatusAccepted, j)
}

// projectMachines answers GET /v1/projects/{project}/machines: the
// project's other machines, as list_resources machines lists them.
func (s *Server) projectMachines(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.store.Project(r.Context(), r.PathValue("project")); err != nil {
		return err
	}
	return s.leadMachines(w, r)
}
