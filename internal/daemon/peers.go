package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/remote"
	"agentbox/internal/state"
)

// A lead directing agents on another machine of its hub account, like T3
// Code's linked environments. Both machines connect to the same hub as
// environments; nothing else is set up, and nothing secret passes through a
// chat.
//
//   - The lead's tools take a machine (agentbox mcp). Its socket's
//     /v1/project/machines/<name>/api/<lead route> comes here (leadOnMachine),
//     which sends the same lead route to that machine through the hub's peer
//     API (hubapi.PeerAPI), with this machine's environment token: the
//     pairing is the authentication.
//   - The hub passes it on only to an environment of the same owner, saying
//     which environment asked (hubapi.HeaderPeer). The other machine checks
//     that against its own list of its owner's machines (checkPeer), finds
//     the project by its repository's URL (peerProjectFor), cloning it the
//     first time an agent is made there, and serves the request with that
//     project's lead routes, as if its own lead had sent it (servePeer).
//   - An agent made that way remembers where it came from (state.PeerAgent),
//     and its notices — finished, a question, failing — go back to the lead
//     that made it (tellLeadAbout, sendPeerEvent), in the session of its chat
//     that did (headerPeerSession), instead of to the project's lead there. This machine keeps what they said (state.RemoteAgent), which
//     the app shows beside the lead and list_agents lists.

// Headers a machine's daemon sends a peer along with a lead route: the
// repository the project is found by, the project's name here, which the
// peer's notices name it by, and the session of its chat the lead is, which
// they go to. The hub passes them through untouched; the peer trusts the
// hub's hubapi.HeaderPeer for who is asking, not these.
const (
	headerPeerRepo    = "X-AgentBox-Peer-Repo"
	headerPeerProject = "X-AgentBox-Peer-Project"
	headerPeerSession = "X-AgentBox-Peer-Session"
)

// peerCacheFor is how long the hub's list of this account's machines is
// trusted before it is asked again.
const peerCacheFor = 20 * time.Second

// peerState is what peers.go keeps.
type peerState struct {
	mu      sync.Mutex
	listed  time.Time
	peers   []hubapi.HubEnvironment
	listErr error
	// cloning holds new projects back while one is cloned for a peer, so
	// two agents asked for at once don't clone the same repository twice.
	cloning sync.Mutex
	// claims guards making and fresh: what a project cloned for a peer
	// needs to be taken back when the creates it was cloned for all fail
	// (claimPeerProject).
	claims sync.Mutex
	// making counts, for each project, the creates a peer's lead has under
	// way in it, and fresh is the projects cloned for a peer in which no
	// agent has been made since.
	making map[string]int
	fresh  map[string]bool
}

// errNoHub is a lead naming a machine on a machine that connects to no hub.
var errNoHub = errors.New("this machine isn't connected to a hub or signed in to AgentBox Connect, so it has no other machines: " +
	"connect both to the same hub account (Settings → Remote) or sign both in to Connect, or leave machine out to work here")

// hubPeers lists the other machines of this machine's hub account, from a
// cache unless fresh is set.
func (s *Server) hubPeers(ctx context.Context, fresh bool) (*remoteConfig, []hubapi.HubEnvironment, error) {
	cfg := s.readRemoteConfig()
	if cfg == nil {
		return nil, nil, errNoHub
	}
	s.peerState.mu.Lock()
	defer s.peerState.mu.Unlock()
	if !fresh && time.Since(s.peerState.listed) < peerCacheFor {
		return cfg, s.peerState.peers, s.peerState.listErr
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	peers, err := remote.Peers(ctx, nil, cfg.Hub, cfg.Token)
	if err != nil {
		err = fmt.Errorf("asking the hub %s for this account's machines: %w", cfg.Hub, err)
	}
	s.peerState.listed, s.peerState.peers, s.peerState.listErr = time.Now(), peers, err
	return cfg, peers, err
}

// findMachine is the machine a lead named, by its name on the hub or its ID,
// and an error the lead can act on when there is none or it is offline.
func (s *Server) findMachine(ctx context.Context, name string) (*remoteConfig, hubapi.HubEnvironment, error) {
	cfg, peers, err := s.hubPeers(ctx, false)
	if err != nil {
		return nil, hubapi.HubEnvironment{}, err
	}
	find := func() (hubapi.HubEnvironment, bool) {
		for _, p := range peers {
			if p.Name == name || p.ID == name {
				return p, true
			}
		}
		return hubapi.HubEnvironment{}, false
	}
	m, ok := find()
	if !ok || !m.Online {
		// Just added, or just back online: the cache is the last to know.
		if cfg, peers, err = s.hubPeers(ctx, true); err != nil {
			return nil, hubapi.HubEnvironment{}, err
		}
		m, ok = find()
	}
	if !ok {
		names := make([]string, 0, len(peers))
		for _, p := range peers {
			names = append(names, p.Name)
		}
		if len(names) == 0 {
			return nil, m, fmt.Errorf("no machine is called %q: this hub account has no other machine; connect one to it first", name)
		}
		return nil, m, fmt.Errorf("no machine is called %q on this hub account; its machines are %s (list_resources machines)", name, strings.Join(names, ", "))
	}
	if !m.Online {
		last := "never"
		if !m.LastSeenAt.IsZero() {
			last = m.LastSeenAt.Format(time.RFC3339)
		}
		return nil, m, fmt.Errorf("%s is offline (last connected: %s), so nothing was sent to it: work here, or wait until it is back", m.Name, last)
	}
	return cfg, m, nil
}

// projectRepo is the URL another machine finds a project by, and clones it
// from: its origin remote's, as that machine can use it (shareableRepo).
func (s *Server) projectRepo(ctx context.Context, project string) (string, error) {
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return "", err
	}
	u, err := gitrepo.RemoteURL(p.Root, "origin")
	if errors.Is(err, gitrepo.ErrNoRemote) || (err == nil && u == "") {
		return "", fmt.Errorf("%s has no origin remote, so another machine can't find or clone it: push it to a git host first", project)
	}
	if err != nil {
		return "", err
	}
	return shareableRepo(u), nil
}

// shareableRepo is a remote URL as another machine can clone it. A GitHub
// repository is https://github.com/owner/repo however origin spells it (ssh,
// an SSH Host alias, a token in the URL), so the other machine clones it
// with its own GitHub account. Elsewhere, an SSH Host alias is replaced by
// the host it stands for (gitrepo.SSHHostName), since only this machine's
// ~/.ssh/config has it, and an https URL's credentials stay here. The
// alias's User and Port don't go with it: the other machine's ssh
// configuration has its own.
func shareableRepo(u string) string {
	u = strings.TrimSpace(u)
	if r, err := github.ParseRemote(u); err == nil {
		return "https://github.com/" + r.Owner + "/" + r.Name
	}
	if i := strings.Index(u, "://"); i >= 0 {
		scheme, rest := strings.ToLower(u[:i]), u[i+3:]
		authority, path, _ := strings.Cut(rest, "/")
		user, hostPort := "", authority
		if at := strings.LastIndex(authority, "@"); at >= 0 {
			user, hostPort = authority[:at+1], authority[at+1:]
		}
		switch scheme {
		case "ssh":
			if strings.HasPrefix(hostPort, "[") {
				break // an IPv6 address, never an alias
			}
			host, port, hasPort := strings.Cut(hostPort, ":")
			hostPort = realSSHHost(host)
			if hasPort {
				hostPort += ":" + port
			}
		case "https", "http":
			user = ""
		default:
			return u
		}
		return u[:i+3] + user + hostPort + "/" + path
	}
	// scp-like, git@host:owner/repo, and not a path or a Windows drive (C:)
	if host, path, ok := strings.Cut(u, ":"); ok && len(host) > 1 && !strings.ContainsAny(host, `/\[`) {
		user := ""
		if at := strings.LastIndex(host, "@"); at >= 0 {
			user, host = host[:at+1], host[at+1:]
		}
		return user + realSSHHost(host) + ":" + path
	}
	return u
}

// realSSHHost is the host an SSH alias stands for, as a URL holds it: an
// IPv6 address in brackets, since git takes the first bare colon after the
// host for the end of it.
func realSSHHost(host string) string {
	real := gitrepo.SSHHostName(host)
	if strings.Contains(real, ":") {
		return "[" + real + "]"
	}
	return real
}

// sameRepo reports whether two remote URLs name one repository, however each
// is spelled: https or ssh, with or without a user, ".git" or a trailing
// slash, or through an SSH Host alias of the machine it is read on.
func sameRepo(a, b string) bool {
	return a != "" && repoKey(a) == repoKey(b)
}

// repoKey is a remote URL as host/path, lowercase, with an SSH Host alias
// resolved to its host (shareableRepo): a project's origin here and the URL
// another machine sent for it match however each machine reaches it.
func repoKey(u string) string {
	u = shareableRepo(u)
	if rest, ok := strings.CutPrefix(u, "file://"); ok {
		u = rest
	} else if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
		if at := strings.LastIndex(strings.SplitN(u, "/", 2)[0], "@"); at >= 0 {
			u = u[at+1:]
		}
		if host, rest, ok := strings.Cut(u, "/"); ok {
			if h, _, ok := strings.Cut(host, ":"); ok {
				host = h // a port
			}
			u = host + "/" + rest
		}
	} else if host, rest, ok := strings.Cut(u, ":"); ok && !strings.Contains(host, "/") {
		// scp-like: git@github.com:owner/repo
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		u = host + "/" + rest
	}
	u = strings.TrimSuffix(strings.TrimRight(u, "/"), ".git")
	return strings.ToLower(u)
}

// peerProjectFor is this machine's project for a repository, found by its
// origin remote. With clone, a repository no project has is cloned into
// ~/src and added, and cloned reports it; without, it is state.ErrNotFound.
func (s *Server) peerProjectFor(ctx context.Context, repo string, clone bool) (p state.Project, cloned bool, err error) {
	find := func() (state.Project, bool, error) {
		projects, err := s.store.Projects(ctx)
		if err != nil {
			return state.Project{}, false, err
		}
		for _, p := range projects {
			if p.Name == state.HomeProject {
				continue
			}
			if u, err := gitrepo.RemoteURL(p.Root, "origin"); err == nil && sameRepo(u, repo) {
				return p, true, nil
			}
		}
		return state.Project{}, false, nil
	}
	if p, ok, err := find(); err != nil || ok {
		return p, false, err
	}
	if !clone {
		return state.Project{}, false, fmt.Errorf("this machine has no project cloned from %s: create an agent on it first, which clones it: %w", repo, state.ErrNotFound)
	}
	if err := cloneable(repo); err != nil {
		return state.Project{}, false, fmt.Errorf("%w. A path on the other machine can't be cloned here: give the project a remote on a git host", err)
	}
	s.peerState.cloning.Lock()
	defer s.peerState.cloning.Unlock()
	if p, ok, err := find(); err != nil || ok {
		return p, false, err
	}
	name, err := s.projectNameOf(ctx, repo)
	if err != nil {
		return state.Project{}, false, err
	}
	add, err := s.cloneRequest(ctx, repo, api.AddProjectRequest{Name: name})
	if err != nil {
		return state.Project{}, false, err
	}
	if p, err = s.cloneAndAdd(ctx, repo, add, io.Discard); err != nil {
		return state.Project{}, false, err
	}
	s.logf("peers: cloned %s for another machine's lead", repo)
	return p, true, nil
}

// claimPeerProject is peerProjectFor with clone, for a request that goes on to
// make agents in the project: it counts the request as using the project, until
// releasePeerProject. A project cloned for a request that comes to nothing is
// taken back by the last hold to be let go of, and never while another create
// is making an agent in it, which the clone was as much for.
func (s *Server) claimPeerProject(ctx context.Context, repo string) (state.Project, error) {
	ps := &s.peerState
	// Twice is for a clone taken back, by the last request to let go of it,
	// between finding it and counting this request: it is cloned again.
	for range 2 {
		p, cloned, err := s.peerProjectFor(ctx, repo, true)
		if err != nil {
			return state.Project{}, err
		}
		ps.claims.Lock()
		if _, err := s.store.Project(ctx, p.Name); err != nil {
			ps.claims.Unlock()
			if errors.Is(err, state.ErrNotFound) {
				continue
			}
			return state.Project{}, err
		}
		if ps.making == nil {
			ps.making, ps.fresh = map[string]int{}, map[string]bool{}
		}
		ps.making[p.Name]++
		if cloned {
			ps.fresh[p.Name] = true
		}
		ps.claims.Unlock()
		return p, nil
	}
	return state.Project{}, fmt.Errorf("the project cloned from %s was taken back as it was being used: ask again", repo)
}

// holdPeerProject counts one more create making an agent in project, besides
// the request's own: each agent of a group is one.
func (s *Server) holdPeerProject(project string) {
	ps := &s.peerState
	ps.claims.Lock()
	defer ps.claims.Unlock()
	if ps.making == nil {
		ps.making, ps.fresh = map[string]int{}, map[string]bool{}
	}
	ps.making[project]++
}

// releasePeerProject lets go of one hold on project (claimPeerProject,
// holdPeerProject). made says an agent was made in it, which keeps a clone for
// good: it is the user's project from then on. The last hold to be let go of
// on a clone no agent was made in takes it back, unless anything else is in it.
func (s *Server) releasePeerProject(ctx context.Context, project string, made bool) {
	ps := &s.peerState
	// Held throughout, so that a request that found the project just before
	// is counted before the clone goes, or sees it gone and clones it again.
	ps.claims.Lock()
	defer ps.claims.Unlock()
	if made {
		delete(ps.fresh, project)
	}
	if ps.making[project] > 1 {
		ps.making[project]--
		return
	}
	delete(ps.making, project)
	if !ps.fresh[project] {
		return
	}
	delete(ps.fresh, project)
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return
	}
	// An agent, or the project's chat, is somebody's work: the project stays
	// with whatever it holds.
	if agents, err := s.store.Agents(ctx, project); err != nil || len(agents) > 0 {
		return
	}
	s.forgetPeerProject(ctx, p)
}

// trackPeerCreate counts the create job j, which a peer's lead started in
// project, as using it until the job is over, and takes back a project cloned
// for it when the job fails and nothing else is in the project. A daemon that
// stops first leaves the clone as it is.
func (s *Server) trackPeerCreate(jobID, project string) {
	s.holdPeerProject(project)
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		made := true // not known: the project stays
		if j, ok := s.jobs.get(jobID); ok {
			if info, err := j.follow(ctx, math.MaxInt, func(string) error { return nil }); err == nil {
				made = info.Status == api.JobSucceeded
			}
		}
		s.releasePeerProject(context.WithoutCancel(ctx), project, made)
	}()
}

// forgetPeerProject takes back a project cloned for requests that all failed
// (releasePeerProject), so a refusal leaves nothing behind.
func (s *Server) forgetPeerProject(ctx context.Context, p state.Project) {
	s.stopLeadAPI(p.Name)
	if err := s.store.RemoveProject(ctx, p.Name); err != nil {
		s.logf("peers: taking back the project %s: %v", p.Name, err)
		return
	}
	_ = os.RemoveAll(p.Root)
	s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name, Removed: true})
}

// leadMachines answers GET /v1/project/machines: the account's other
// machines, and whether each has the project.
func (s *Server) leadMachines(w http.ResponseWriter, r *http.Request) error {
	shared := s.shareMachines(r.Context(), r.PathValue("project"))
	// The account's other AgentBox Connect computers (connectlead.go).
	connected, err := s.connectMachines(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	shared = append(shared, connected...)
	cfg, peers, err := s.hubPeers(r.Context(), true)
	if errors.Is(err, errNoHub) && (len(shared) > 0 || s.connectLinked(r.Context())) {
		return writeMachines(w, shared)
	}
	if err != nil {
		return err
	}
	repo, repoErr := s.projectRepo(r.Context(), r.PathValue("project"))
	out := make([]api.Machine, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		out[i] = api.Machine{ID: p.ID, Name: p.Name, Online: p.Online, Hostname: p.Hostname, From: api.MachineFromHub}
		switch {
		case !p.Online:
			continue
		case repoErr != nil:
			out[i].Error = repoErr.Error()
			continue
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			var found peerProjectAnswer
			if err := s.peerCall(ctx, cfg, p.ID, http.MethodGet, "/v1/peer/project", r.PathValue("project"), repo, nil, &found); err != nil {
				out[i].Error = err.Error()
				return
			}
			out[i].HasProject, out[i].Project = found.Has, found.Project
		})
	}
	wg.Wait()
	return writeMachines(w, append(shared, out...))
}

// writeMachines answers with machines, each saying its state.
func writeMachines(w http.ResponseWriter, machines []api.Machine) error {
	for i := range machines {
		machines[i].State = api.MachineState(machines[i])
	}
	if machines == nil {
		machines = []api.Machine{}
	}
	return writeJSON(w, http.StatusOK, machines)
}

// peerProjectAnswer is GET /v1/peer/project's answer.
type peerProjectAnswer struct {
	Has     bool   `json:"has"`
	Project string `json:"project,omitempty"`
}

// peerCall sends one request to a peer through the hub and reads its JSON
// answer into out.
func (s *Server) peerCall(ctx context.Context, cfg *remoteConfig, peer, method, route, project, repo string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, remote.PeerURL(cfg.Hub, peer)+route, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(headerPeerProject, project)
	req.Header.Set(headerPeerRepo, repo)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		var e api.Error
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("the other machine answered %s", resp.Status)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// leadOnMachine answers /v1/project/machines/{machine}/api/{path...}: the
// lead route after api/, sent to that machine through the hub, its answer
// passed back as it is.
func (s *Server) leadOnMachine(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	route := "/" + r.PathValue("path")
	// A paired AgentBox's computer, which the project is shared with
	// (sharemachines.go), before the hub's machines.
	if p, sm, ok, err := s.shareMachineFor(r.Context(), project, r.PathValue("machine")); ok {
		if err != nil {
			return err
		}
		if !peerLeadRoute(r.Method, route) {
			return fmt.Errorf("%s %s can't be sent to another machine", r.Method, route)
		}
		return s.leadOnShareMachine(w, r, p, sm, route)
	} else if err != nil {
		return err
	}
	cfg, m, err := s.findMachine(r.Context(), r.PathValue("machine"))
	if err != nil {
		// A computer of this AgentBox Connect account (connectlead.go), when
		// no hub machine is called that or the hub's is offline.
		cp, linked, cerr := s.findConnectMachine(r.Context(), r.PathValue("machine"))
		switch {
		case linked && cerr == nil:
			return s.leadOnConnectMachine(w, r, project, route, cp)
		case linked && errors.Is(err, errNoHub):
			return cerr
		}
		return err
	}
	repo, err := s.projectRepo(r.Context(), project)
	if err != nil {
		return err
	}
	if !peerLeadRoute(r.Method, route) {
		return fmt.Errorf("%s %s can't be sent to another machine", r.Method, route)
	}
	target, err := url.Parse(remote.PeerURL(cfg.Hub, m.ID))
	if err != nil {
		return err
	}
	asked := askedRetire(r, route)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = target.Scheme, target.Host, target.Host
			pr.Out.URL.Path, pr.Out.URL.RawPath = target.Path+route, ""
			pr.Out.Header.Set("Authorization", "Bearer "+cfg.Token)
			pr.Out.Header.Set(headerPeerProject, project)
			pr.Out.Header.Set(headerPeerRepo, repo)
			pr.Out.Header.Set(headerPeerSession, sessionFrom(r))
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode == http.StatusOK && r.Method == http.MethodPost && route == "/v1/project/retire" {
				s.noteRemoteRetired(resp, project, m, asked)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeError(w, fmt.Errorf("couldn't reach %s through the hub (%v): it may not have got the request; list_agents with machine says what it has", m.Name, err))
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	proxy.ServeHTTP(w, r)
	return nil
}

// noteRemoteRetired records the agents a peer's retire answer says it
// retired, leaving the answer to be read again.
//
// A destroyed agent is forgotten, not kept as a "retired" row nothing would
// ever delete; so is one that was asked for but isn't on the peer any more.
// asked is who the request named (askedRetire). Stopped and paused ones stay
// listed, as done.
func (s *Server) noteRemoteRetired(resp *http.Response, project string, m hubapi.HubEnvironment, asked []string) {
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(data))
	if err != nil {
		return
	}
	var result api.RetireResult
	if json.Unmarshal(data, &result) != nil {
		return
	}
	ctx := context.WithoutCancel(resp.Request.Context())
	changed := len(result.Retired) > 0
	for _, a := range result.Retired {
		if result.How == api.RetirePause || result.How == api.RetireStop {
			// Back in seconds; told again if it works.
			_ = s.store.SaveRemoteAgent(ctx, state.RemoteAgent{
				Project: project, MachineID: m.ID, MachineName: m.Name, Agent: a.Name, Status: state.RemoteDone, Summary: "retired (" + result.How + ")", UpdatedAt: time.Now(),
			})
			continue
		}
		_ = s.store.RemoveRemoteAgent(ctx, project, m.ID, a.Name)
	}
	// Named, but neither retired nor skipped: the peer doesn't have it.
	answered := map[string]bool{}
	for _, a := range append(append([]api.RetiredAgent{}, result.Retired...), result.Skipped...) {
		answered[a.Name] = true
	}
	if known, err := s.store.RemoteAgents(ctx, project); err == nil {
		for _, name := range asked {
			if answered[name] {
				continue
			}
			for _, k := range known {
				if k.MachineID == m.ID && k.Agent == name {
					_ = s.store.RemoveRemoteAgent(ctx, project, m.ID, name)
					changed = true
				}
			}
		}
	}
	if changed {
		s.events.publish(api.EventRemoteAgents, api.RemoteAgentsChange{Project: project})
	}
}

// askedRetire is who a retire request names, read without using it up.
func askedRetire(r *http.Request, route string) []string {
	if r.Method != http.MethodPost || route != "/v1/project/retire" || r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	r.Body = io.NopCloser(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return askedRetireBody(data)
}

func askedRetireBody(data []byte) []string {
	var req api.RetireRequest
	if json.Unmarshal(data, &req) != nil {
		return nil
	}
	return req.Agents
}

// peerLeadRoutes are the lead routes another machine's lead may send here:
// those its tools take a machine on. The rest — notes, memory, skills,
// schedules, accounts — are this machine's own lead's.
var peerLeadRoutes = func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, pattern := range []string{
		"GET /v1/project/agents",
		"POST /v1/project/agents",
		"GET /v1/project/archived-agents",
		"GET /v1/project/agents/{agent}/chat",
		"POST /v1/project/agents/{agent}/chat/messages",
		"PUT /v1/project/agents/{agent}/goal",
		"DELETE /v1/project/agents/{agent}/goal",
		"GET /v1/project/agents/{agent}/diff",
		"POST /v1/project/agents/{agent}/run",
		"POST /v1/project/retire",
		"POST /v1/project/copy",
		"GET /v1/project/questions",
		"POST /v1/project/questions/{id}/answer",
		"POST /v1/project/questions/{id}/escalate",
	} {
		mux.Handle(pattern, http.NotFoundHandler())
	}
	return mux
}()

// peerLeadRoute reports whether a lead route may be sent to another machine.
func peerLeadRoute(method, route string) bool {
	r, err := http.NewRequest(method, "http://agentbox"+route, nil)
	if err != nil {
		return false
	}
	_, pattern := peerLeadRoutes.Handler(r)
	return pattern != ""
}

// hubHandler serves the hub's tunnel: what a device sends, as remoteHandler
// does, and what another machine of the account sends (servePeer), which
// the hub marks as a peer's.
func (s *Server) hubHandler() http.Handler {
	devices := s.remoteHandler()
	// What an app paired over MCP calls (remotemcp.go) is served here and
	// nowhere else: the hub is the only caller that can say which pairing a
	// call came with, so the path doesn't exist on the socket or for phones.
	routes, touch := s.routes(), &remoteMCPTouch{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == hubapi.EnvironmentMCPPath {
			s.serveRemoteMCP(w, r, routes, touch)
			return
		}
		if r.Header.Get(hubapi.HeaderPeer) != "" {
			if err := s.servePeer(w, r); err != nil {
				writeError(w, err)
			}
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/peer/") {
			_ = writeJSON(w, http.StatusForbidden, api.Error{Error: "only another machine of this hub account reaches " + r.URL.Path})
			return
		}
		devices.ServeHTTP(w, r)
	})
}

// errNotPeer is a request from an environment that isn't one of this
// machine's account's.
type errNotPeer struct{ name string }

func (e errNotPeer) Error() string {
	return fmt.Sprintf("the machine %s isn't connected to this machine's hub account, so it can't direct agents here", e.name)
}

// checkPeer refuses a peer that isn't one of the machines the hub lists for
// this machine's own account: the hub already refuses another account's, and
// this is the machine not taking the hub's word for it.
func (s *Server) checkPeer(ctx context.Context, id, name string) error {
	for _, fresh := range []bool{false, true} {
		_, peers, err := s.hubPeers(ctx, fresh)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(peers, func(p hubapi.HubEnvironment) bool { return p.ID == id }) {
			return nil
		}
	}
	return errNotPeer{cmp.Or(name, id)}
}

// servePeer serves another machine of the account: whether it has a
// project, the notices of the agents it made there, and the lead routes its
// lead sends for the project.
func (s *Server) servePeer(w http.ResponseWriter, r *http.Request) error {
	peer := hubapi.HubEnvironment{ID: r.Header.Get(hubapi.HeaderPeer), Name: r.Header.Get(hubapi.HeaderPeerName)}
	if err := s.checkPeer(r.Context(), peer.ID, peer.Name); err != nil {
		var notPeer errNotPeer
		if errors.As(err, &notPeer) {
			s.logf("peers: refused %s %s from %s (%s): not this account's", r.Method, r.URL.Path, peer.Name, peer.ID)
			return writeJSON(w, http.StatusForbidden, api.Error{Error: err.Error()})
		}
		return err
	}
	repo := r.Header.Get(headerPeerRepo)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/peer/project":
		p, _, err := s.peerProjectFor(r.Context(), repo, false)
		if errors.Is(err, state.ErrNotFound) {
			return writeJSON(w, http.StatusOK, peerProjectAnswer{})
		} else if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, peerProjectAnswer{Has: true, Project: p.Name})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/peer/events":
		return s.peerEventIn(w, r, peer)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/peer/share-address":
		// Whether this machine shares projects with one the other has
		// paired, and where it is now (shareaddress.go).
		return s.peerShareAddress(w, r)
	case !peerLeadRoute(r.Method, r.URL.Path):
		return writeJSON(w, http.StatusForbidden, api.Error{Error: fmt.Sprintf("another machine can't send %s %s here", r.Method, r.URL.Path)})
	}
	if repo == "" {
		return errors.New("the other machine didn't say which repository the project is")
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/project/agents" {
		return s.peerCreateAgent(w, r, peer, repo)
	}
	p, _, err := s.peerProjectFor(r.Context(), repo, false)
	if err != nil {
		return err
	}
	s.leadRoutes(p.Name, "").ServeHTTP(w, r)
	return nil
}

// peerCreateAgent makes an agent for another machine's lead, in the project
// cloned from repo, cloning it first if no project here is. A project cloned
// for it is taken back when the create is refused, and when its job fails,
// unless something else is in the project by then (claimPeerProject).
func (s *Server) peerCreateAgent(w http.ResponseWriter, r *http.Request, peer hubapi.HubEnvironment, repo string) error {
	var req api.CreateAgentRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	p, err := s.claimPeerProject(r.Context(), repo)
	if err != nil {
		return err
	}
	// The request's own hold, until its job holds the project in its stead.
	defer s.releasePeerProject(context.WithoutCancel(r.Context()), p.Name, false)
	req.Project = p.Name
	req.OriginID, req.OriginName, req.OriginProject = peer.ID, peer.Name, r.Header.Get(headerPeerProject)
	req.OriginSession = r.Header.Get(headerPeerSession)
	j, err := s.createAgentJob(r.Context(), req, true)
	if err != nil {
		return err
	}
	s.trackPeerCreate(j.ID, p.Name)
	s.logf("peers: %s's lead (%s) is creating an agent in %s here", peer.Name, req.OriginProject, p.Name)
	return writeJSON(w, http.StatusAccepted, j)
}

// peerEvent is what one machine tells another about an agent the other's
// lead made: POST /v1/peer/events.
type peerEvent struct {
	Project string `json:"project"` // the project on the machine told
	Agent   string `json:"agent"`
	Title   string `json:"title,omitempty"`
	Branch  string `json:"branch,omitempty"`
	Status  string `json:"status,omitempty"`
	Summary string `json:"summary,omitempty"`
	PRURL   string `json:"prUrl,omitempty"`
	// Notice is what the lead is told, if anything, and Act whether it
	// starts a turn of the lead's.
	Notice string `json:"notice,omitempty"`
	Act    bool   `json:"act,omitempty"`
	// Session is the session of the project's chat whose lead made the
	// agent, which the notice goes to; "" for the one most recently active.
	Session string `json:"session,omitempty"`
	// Question is the ID of the question an asking agent asked with ask,
	// here: what its user answers it by (sharenotices.go).
	Question string `json:"-"`
}

// peerEventIn takes a notice about one of the agents this machine's lead
// made on the peer.
func (s *Server) peerEventIn(w http.ResponseWriter, r *http.Request, peer hubapi.HubEnvironment) error {
	var ev peerEvent
	if err := readJSON(r, &ev); err != nil {
		return err
	}
	if _, err := s.store.Project(r.Context(), ev.Project); err != nil {
		return err
	}
	if ev.Agent == "" {
		return errors.New("a notice about no agent")
	}
	if ev.Status == state.RemoteRetired {
		// Destroyed there: forget it rather than list it for ever.
		if err := s.store.RemoveRemoteAgent(r.Context(), ev.Project, peer.ID, ev.Agent); err != nil {
			return err
		}
	} else if err := s.store.SaveRemoteAgent(r.Context(), state.RemoteAgent{
		Project: ev.Project, MachineID: peer.ID, MachineName: peer.Name, Agent: ev.Agent,
		Title: ev.Title, Branch: ev.Branch, Status: ev.Status, Summary: headWords(ev.Summary, 200), PRURL: ev.PRURL, UpdatedAt: time.Now(),
	}); err != nil {
		return err
	}
	s.events.publish(api.EventRemoteAgents, api.RemoteAgentsChange{Project: ev.Project})
	if ev.Notice != "" {
		s.tellSessionOf(r.Context(), ev.Project, ev.Session, remoteNotice(peer.Name, ev.Agent, ev.Notice), chat.NoticeOptions{Act: ev.Act})
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// remoteNotice is a notice about an agent on another machine, as its lead
// reads it.
func remoteNotice(machine, agent, notice string) string {
	return fmt.Sprintf("[On the machine %s] %s\n(%s runs on %s: name it %s@%s to act on it.)", machine, notice, agent, machine, agent, machine)
}

// tellLeadAbout tells the lead about one of its agents: the session of the
// project's chat that made it, or, for an agent another machine's lead made,
// that lead, in its session, with what the notice changes about the agent in
// ev (Status, Summary, PRURL). The person who asked for it in a shared
// project hears it too, in their app (sharenotices.go).
func (s *Server) tellLeadAbout(ctx context.Context, a state.Agent, notice string, opts chat.NoticeOptions, ev peerEvent) {
	origin, err := s.store.PeerAgent(ctx, a.Project, a.Name)
	if err != nil {
		s.tellOwnerOf(ctx, a, notice, opts)
		s.tellAsker(ctx, a, ev)
		return
	}
	ev.Project, ev.Agent, ev.Title, ev.Branch = origin.OriginProject, a.Name, a.Title, a.Branch
	ev.Notice, ev.Act, ev.Session = notice, opts.Act, origin.OriginSession
	s.sendPeerEvent(origin.OriginID, origin.OriginName, ev)
	s.tellGuest(ctx, a, origin, ev)
}

// peerRetries are the waits between tries at telling a machine about its
// lead's agent, which may be offline for a while.
var peerRetries = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute}

// sendPeerEvent tells another machine about an agent its lead made here, in
// the background, trying again while it can't be reached. A machine's events
// go out one at a time, in the order they were sent (peerOutbox): a finish's
// notice and a late wake about it are sent while the agent's action lock is
// held, so a newer finish's notice can't overtake them on the way.
func (s *Server) sendPeerEvent(peerID, peerName string, ev peerEvent) {
	if s.peerEventSent != nil {
		s.peerEventSent(peerID, ev) // a test's: no hub, nothing sent
		return
	}
	if remoteID, ok := strings.CutPrefix(peerID, shareOriginPrefix); ok {
		s.sendShareEvent(peerID, remoteID, ev) // a paired AgentBox's (sharemachines.go)
		return
	}
	if id, ok := strings.CutPrefix(peerID, connectOriginPrefix); ok {
		// A computer of this AgentBox Connect account (connectlead.go).
		s.peerOutbox.send(peerID, func() { s.deliverConnectEvent(id, peerName, ev) })
		return
	}
	s.peerOutbox.send(peerID, func() { s.deliverPeerEvent(peerID, peerName, ev) })
}

// deliverPeerEvent posts ev to peerID through the hub, trying again while it
// can't be reached.
func (s *Server) deliverPeerEvent(peerID, peerName string, ev peerEvent) {
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	var err error
	for i := 0; ; i++ {
		if s.peerPost != nil {
			err = s.peerPost(peerID, ev) // a test's: no hub
		} else if cfg := s.readRemoteConfig(); cfg == nil {
			err = errNoHub
		} else {
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err = s.peerCall(cctx, cfg, peerID, http.MethodPost, "/v1/peer/events", "", "", ev, nil)
			cancel()
		}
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
	s.logf("peers: couldn't tell %s about %s (%s): %v", peerName, ev.Agent, ev.Status, err)
}

// outbox delivers each destination's messages one at a time, in the order
// they were sent, each in the background: one goroutine per destination
// with something waiting, gone once its queue is empty.
type outbox struct {
	mu      sync.Mutex
	pending map[string][]func()
}

func (o *outbox) send(to string, deliver func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.pending == nil {
		o.pending = map[string][]func(){}
	}
	q, running := o.pending[to]
	o.pending[to] = append(q, deliver)
	if !running {
		go o.drain(to)
	}
}

func (o *outbox) drain(to string) {
	for {
		o.mu.Lock()
		q := o.pending[to]
		if len(q) == 0 {
			delete(o.pending, to)
			o.mu.Unlock()
			return
		}
		next := q[0]
		o.pending[to] = q[1:]
		o.mu.Unlock()
		next()
	}
}

// remoteAgents are a project's agents on other machines, for its fleet.
func (s *Server) remoteAgents(ctx context.Context, project string) []api.RemoteAgent {
	rows, err := s.store.RemoteAgents(ctx, project)
	if err != nil {
		s.logf("listing %s's agents on other machines: %v", project, err)
		return nil
	}
	var out []api.RemoteAgent
	asking, _ := sharePeerFrom(ctx)
	for _, a := range rows {
		peer, shared := strings.CutPrefix(a.MachineID, shareOriginPrefix)
		out = append(out, api.RemoteAgent{
			Machine: a.MachineName, MachineID: a.MachineID, Name: a.Agent, Title: a.Title, Branch: a.Branch,
			Status: a.Status, Summary: a.Summary, PRURL: a.PRURL, UpdatedAt: a.UpdatedAt,
			Shared: shared, Here: shared && asking.ID != "" && peer == asking.ID,
			Synced: strings.HasPrefix(a.MachineID, syncConnectPrefix),
		})
	}
	return out
}

// isPeerAgent reports whether another machine's lead made this agent.
func (s *Server) isPeerAgent(ctx context.Context, a state.Agent) bool {
	_, err := s.store.PeerAgent(ctx, a.Project, a.Name)
	return err == nil
}
