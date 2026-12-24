package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// Places (state/places.go, api/places.go): where agents can run, which of
// them each account profile lets its projects use, and one list of them all.
//
//   - What a project may use is checked where agents are made: by the agent
//     manager for this computer and pools (placementFor, CheckMove, Fork,
//     Arrive), by checkCreate before a job starts, and by leadOnMachine for
//     another computer. A paired AgentBox isn't a place: whether its computer
//     takes a project's agents is said where the project is shared with it.
//   - A project whose default is another computer has its new agents sent
//     there as the lead's machine parameter does (createAgentFrom). What
//     needs the agent here, like a group or a schedule, says it can't.
//   - A computer that makes an agent for another's lead makes it on itself or
//     its own pool, never on a third (checkCreate), so two computers that are
//     each other's default don't pass it back and forth.

// placesTimeout is how long each other computer and hub is given to answer
// GET /v1/places, and placeLoadFor how long its answer is kept, so a page
// that polls doesn't ask them all each time.
const (
	placesTimeout = 4 * time.Second
	placeLoadFor  = 15 * time.Second
)

// placeComputer is another computer of the user's: a Connect one or a hub's.
type placeComputer struct {
	api.Place
	connect *connect.Peer // nil for a hub's
	hubID   string
}

// placeComputers are the user's other computers, each as a place without its
// load, and what couldn't be listed.
func (s *Server) placeComputers(ctx context.Context) (out []placeComputer, errs []error) {
	peers, linked, err := s.connectComputerList(ctx, false)
	if linked && err != nil {
		errs = append(errs, err)
	}
	for _, p := range peers {
		c := placeComputer{connect: &p, Place: api.Place{
			ID: api.PlaceMachinePrefix + connectOriginPrefix + p.ID, Kind: api.PlaceKindComputer, Name: cmp.Or(p.Name, p.Hostname, p.ID),
			From: api.MachineFromConnect, Hostname: p.Hostname, Version: p.Version, State: api.PlaceOffline,
		}}
		if p.LastSeenAt > 0 {
			c.LastSeenAt = time.Unix(p.LastSeenAt, 0)
		}
		out = append(out, c)
	}
	_, hub, err := s.hubPeers(ctx, false)
	if err != nil && !errors.Is(err, errNoHub) {
		errs = append(errs, err)
	}
	for _, p := range hub {
		c := placeComputer{hubID: p.ID, Place: api.Place{
			ID: api.PlaceMachinePrefix + p.ID, Kind: api.PlaceKindComputer, Name: cmp.Or(p.Name, p.Hostname, p.ID),
			From: api.MachineFromHub, Hostname: p.Hostname, Version: p.Version, State: api.PlaceOffline, LastSeenAt: p.LastSeenAt,
		}}
		if p.Online {
			c.State = api.PlaceOnline
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b placeComputer) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, errs
}

// placeCalled is a place in a sentence, a computer by its name when known.
func (s *Server) placeCalled(ctx context.Context, id string) string {
	if strings.HasPrefix(id, state.PlaceMachinePrefix) {
		computers, _ := s.placeComputers(ctx)
		for _, c := range computers {
			if c.ID == id {
				return "the computer " + c.Name
			}
		}
	}
	return state.PlaceWords(id)
}

// resolvePlace is the id of the place named: an id, or as a person or a chat
// says it, "this computer", a pool's name or a computer's. It must be
// connected, unless known has it already: a list that names one gone since is
// saved again as it was.
func (s *Server) resolvePlace(ctx context.Context, named string, known []string) (string, error) {
	named = strings.TrimSpace(named)
	if slices.Contains(known, named) {
		return named, nil
	}
	switch strings.ToLower(named) {
	case state.PlaceLocal, "this computer", "here":
		return state.PlaceLocal, nil
	}
	pools, err := pool.Load(s.poolsPath())
	if err != nil {
		return "", err
	}
	var found, ids []string
	for _, p := range pools {
		id := state.PlacePoolPrefix + p.Name
		ids = append(ids, id)
		if named == id || named == p.Name {
			found = append(found, id)
		}
	}
	if strings.HasPrefix(named, state.PlacePoolPrefix) && len(found) == 0 {
		return "", fmt.Errorf("no pool is connected as %q (connected: %s)", strings.TrimPrefix(named, state.PlacePoolPrefix), cmp.Or(strings.Join(ids, ", "), "none"))
	}
	if !strings.HasPrefix(named, state.PlacePoolPrefix) {
		computers, errs := s.placeComputers(ctx)
		for _, c := range computers {
			ids = append(ids, c.Name)
			if c.ID == named || state.PlaceMachinePrefix+named == c.ID || strings.EqualFold(c.Name, named) {
				found = append(found, c.ID)
			}
		}
		if len(found) == 0 && len(errs) > 0 {
			return "", fmt.Errorf("looking for the computer %q: %w", named, errors.Join(errs...))
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no place is called %q: use local, %s", named, cmp.Or(strings.Join(ids, ", "), "or connect a computer or a pool first"))
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%q is more than one place: use one of the ids %s", named, strings.Join(found, ", "))
}

// placesChange checks the places a request names and gathers them as a
// state.PlacesChange. have is what is chosen now.
func (s *Server) placesChange(ctx context.Context, have state.Places, all *bool, allowed *[]string, def *string) (state.PlacesChange, error) {
	change := state.PlacesChange{AllComputers: all}
	known := append(slices.Clone(have.Allowed), have.Default)
	if allowed != nil {
		ids := make([]string, len(*allowed))
		for i, named := range *allowed {
			var err error
			if ids[i], err = s.resolvePlace(ctx, named, known); err != nil {
				return change, err
			}
		}
		change.Allowed = &ids
	}
	if def != nil {
		id, err := s.resolvePlace(ctx, *def, known)
		if err != nil {
			return change, err
		}
		change.Default = &id
	}
	return change, nil
}

// placesFixed refuses choosing places on an AgentBox server, which has one.
func (s *Server) placesFixed() error {
	if !s.onServer() {
		return nil
	}
	return s.notOnServer(api.ServerFeaturePlacement, "Choosing where agents run", "")
}

// updateProfilePlaces applies UpdateAccountProfileRequest.Places.
func (s *Server) updateProfilePlaces(ctx context.Context, id int64, req api.UpdateProfilePlaces) error {
	if err := s.placesFixed(); err != nil {
		return err
	}
	a, err := s.store.AccountProfile(ctx, id)
	if err != nil {
		return err
	}
	change, err := s.placesChange(ctx, a.Places, req.AllComputers, req.Allowed, req.Default)
	if err != nil {
		return err
	}
	return s.store.SetAccountProfilePlaces(ctx, id, change)
}

// updateProjectPlaces applies UpdateProjectRequest.Places.
func (s *Server) updateProjectPlaces(ctx context.Context, p *state.Project, req api.UpdateProjectPlaces) error {
	if err := s.placesFixed(); err != nil {
		return err
	}
	change, err := s.placesChange(ctx, p.Places, req.AllComputers, req.Allowed, req.Default)
	if err != nil {
		return err
	}
	if err := s.store.SetProjectPlaces(ctx, p.Name, state.ProjectPlacesChange{PlacesChange: change, OwnPlaces: req.OwnAllowed, OwnDefault: req.OwnDefault}); err != nil {
		return err
	}
	*p, err = s.store.Project(ctx, p.Name)
	s.profilesChanged()
	return err
}

// profilesChanged has the apps read the profiles, the places and the projects
// again.
func (s *Server) profilesChanged() { s.events.publish(api.EventProfiles, struct{}{}) }

// apiProfilePlaces and apiProjectPlaces are a profile's and a project's places
// as the API has them. An AgentBox server's are its one pool, whatever is
// stored.
func (s *Server) apiProfilePlaces(p state.Places) api.ProfilePlaces {
	if s.onServer() {
		return api.ProfilePlaces{Allowed: []string{s.serverPlacement()}, Default: s.serverPlacement()}
	}
	return api.ProfilePlaces{AllComputers: p.AllComputers, Allowed: nonNil(p.Allowed), Default: p.Default}
}

func (s *Server) apiProjectPlaces(p state.Project) api.ProjectPlaces {
	if s.onServer() {
		return api.ProjectPlaces{Allowed: []string{s.serverPlacement()}, Default: s.serverPlacement()}
	}
	return api.ProjectPlaces{AllComputers: p.Places.AllComputers, Allowed: nonNil(p.Places.Allowed), Default: p.Places.Default,
		OwnAllowed: p.OwnPlaces, OwnDefault: p.OwnDefaultPlace, Problem: p.PlaceProblem()}
}

// defaultMachine is the other computer p's new agents go to by default, as
// CreateAgentRequest.Machine names it; "" when it is this one or a pool.
func defaultMachine(p state.Project) string {
	if machine, ok := strings.CutPrefix(p.Places.Default, state.PlaceMachinePrefix); ok {
		return machine
	}
	return ""
}

// goesToDefaultMachine reports whether req, which names no place, is for the
// computer its project's new agents go to by default.
func (s *Server) goesToDefaultMachine(ctx context.Context, req *api.CreateAgentRequest) bool {
	if req.Placement != "" || req.Machine != "" || req.OriginID != "" || s.onServer() {
		return false
	}
	p, err := s.store.Project(ctx, req.Project)
	if err != nil {
		return false // checkCreate says so
	}
	req.Machine = defaultMachine(p)
	return req.Machine != ""
}

// checkMachinePlace refuses a create sent to another computer that project's
// places don't allow. id is that computer's api.Machine.ID and name its name.
func (s *Server) checkMachinePlace(ctx context.Context, project, id, name string) error {
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return err
	}
	return p.CheckPlace(state.PlaceMachinePrefix+id, "the computer "+name)
}

// makesAgent is a lead route that makes an agent, or a group of them.
func makesAgent(method, route string) bool {
	return method == http.MethodPost && (route == "/v1/project/agents" || route == "/v1/project/groups")
}

// listPlaces answers GET /v1/places.
func (s *Server) listPlaces(w http.ResponseWriter, r *http.Request) error {
	out, err := s.places(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) places(ctx context.Context) (api.Places, error) {
	out := api.Places{Places: []api.Place{}, Errors: []string{}}
	profiles, err := s.store.AccountProfiles(ctx)
	if err != nil {
		return out, err
	}
	projects, err := s.store.Projects(ctx)
	if err != nil {
		return out, err
	}
	pools, err := pool.Load(s.poolsPath())
	if err != nil {
		return out, err
	}

	var wg sync.WaitGroup
	hubs := make([]api.Place, 0, 1)
	hubOf := func(hub string) *api.Place {
		id := "hub:" + hubHost(hub)
		i := slices.IndexFunc(hubs, func(h api.Place) bool { return h.ID == id })
		if i < 0 {
			hubs = append(hubs, api.Place{ID: id, Kind: api.PlaceKindHub, Name: hubHost(hub), URL: hub, Profiles: []api.PlaceProfile{}, Projects: []api.PlaceProject{}, Pools: []api.PlacePool{}})
			i = len(hubs) - 1
		}
		return &hubs[i]
	}
	infos := make([]api.Pool, len(pools))
	for i, p := range pools {
		infos[i] = api.Pool{Name: p.Name, Hub: p.Hub}
		wg.Go(func() { s.poolInfo(ctx, p, &infos[i]) })
	}

	var computers []placeComputer
	if !s.onServer() {
		var errs []error
		computers, errs = s.placeComputers(ctx)
		for _, err := range errs {
			out.Errors = append(out.Errors, err.Error())
		}
		here := api.Place{ID: api.PlaceLocal, Kind: api.PlaceKindComputer, Name: s.shareName(ctx), Self: true, Version: Version, State: api.PlaceOnline, CanOpen: true}
		computers = slices.Insert(computers, 0, placeComputer{Place: here})
	}
	for i := range computers {
		wg.Go(func() { s.placeState(ctx, &computers[i]) })
	}
	wg.Wait()

	known := map[string]bool{}
	for _, c := range computers {
		c.Profiles, c.Projects = placeUsers(c.ID, profiles, projects)
		c.Pools = []api.PlacePool{}
		known[c.ID] = true
		out.Places = append(out.Places, c.Place)
	}
	for _, p := range infos {
		h := hubOf(p.Hub)
		row := api.PlacePool{ID: api.PlacePoolPrefix + p.Name, Name: p.Name, HubPool: p.HubPool, State: api.PlaceOnline, Error: p.InfoError, Info: p.Info}
		if p.InfoError != "" {
			row.State = api.PlaceOffline
		}
		if p.Info != nil {
			row.Load = &api.PlaceLoad{Running: p.Info.Running, Queued: p.Info.Queued, Max: p.Info.MaxRunners}
		}
		row.Profiles, row.Projects = placeUsers(row.ID, profiles, projects)
		known[row.ID] = true
		h.Pools = append(h.Pools, row)
	}
	for _, h := range hubs {
		h.State, h.Error = api.PlaceOffline, h.Pools[0].Error
		if slices.ContainsFunc(h.Pools, func(p api.PlacePool) bool { return p.State == api.PlaceOnline }) {
			h.State, h.Error, h.CanOpen = api.PlaceOnline, "", true
		}
		h.Load = hubLoad(h.Pools)
		out.Places = append(out.Places, h)
	}
	if !s.onServer() {
		out.Places = append(out.Places, gonePlaces(known, profiles, projects)...)
	}
	return out, nil
}

// hubLoad is a hub's pools' load together, nil when none is known.
func hubLoad(pools []api.PlacePool) *api.PlaceLoad {
	var sum *api.PlaceLoad
	unlimited := false
	for _, p := range pools {
		if p.Load == nil {
			unlimited = true // what it may run isn't known
			continue
		}
		if sum == nil {
			sum = &api.PlaceLoad{}
		}
		sum.Running += p.Load.Running
		sum.Queued += p.Load.Queued
		sum.Max += p.Load.Max
		unlimited = unlimited || p.Load.Max == 0
	}
	if sum != nil && unlimited {
		sum.Max = 0
	}
	return sum
}

// placeUsers are the profiles that allow a place, and the projects that
// choose places themselves and may use it.
func placeUsers(id string, profiles []state.AccountProfile, projects []state.Project) ([]api.PlaceProfile, []api.PlaceProject) {
	by, own := []api.PlaceProfile{}, []api.PlaceProject{}
	for _, a := range profiles {
		if a.Places.Allows(id) {
			by = append(by, api.PlaceProfile{ID: a.ID, Name: a.Name, Default: a.Places.Default == id})
		}
	}
	for _, p := range projects {
		if (p.OwnPlaces && p.Places.Allows(id)) || (p.OwnDefaultPlace && p.Places.Default == id) {
			own = append(own, api.PlaceProject{Name: p.Name, Default: p.Places.Default == id})
		}
	}
	return by, own
}

// gonePlaces are the places profiles and projects still name that aren't
// among known: listed so that they can be taken out.
func gonePlaces(known map[string]bool, profiles []state.AccountProfile, projects []state.Project) []api.Place {
	var ids []string
	for _, a := range profiles {
		ids = append(append(ids, a.Places.Allowed...), a.Places.Default)
	}
	for _, p := range projects {
		if p.OwnPlaces || p.OwnDefaultPlace {
			ids = append(append(ids, p.Places.Allowed...), p.Places.Default)
		}
	}
	slices.Sort(ids)
	var out []api.Place
	for _, id := range slices.Compact(ids) {
		if known[id] || id == "" {
			continue
		}
		by, own := placeUsers(id, profiles, projects)
		if name, ok := strings.CutPrefix(id, state.PlacePoolPrefix); ok {
			// Which hub it was behind went with it.
			out = append(out, api.Place{ID: "hub:gone:" + name, Kind: api.PlaceKindHub, Name: name, State: api.PlaceGone, Profiles: []api.PlaceProfile{}, Projects: []api.PlaceProject{},
				Pools: []api.PlacePool{{ID: id, Name: name, State: api.PlaceGone, Profiles: by, Projects: own}}})
			continue
		}
		out = append(out, api.Place{ID: id, Kind: api.PlaceKindComputer, Name: strings.TrimPrefix(id, state.PlaceMachinePrefix), State: api.PlaceGone,
			Profiles: by, Projects: own, Pools: []api.PlacePool{}})
	}
	return out
}

func hubHost(hub string) string {
	if u, err := url.Parse(hub); err == nil && u.Host != "" {
		return strings.ToLower(u.Host)
	}
	return hub
}

// placeLoads keeps what the other computers said of their load.
type placeLoads struct {
	mu   sync.Mutex
	byID map[string]placeAnswer
}

type placeAnswer struct {
	state, err, code string
	load             *api.PlaceLoad
	at               time.Time
}

// placeState fills in whether a computer is on, its load, and whether it can
// be opened. A Connect computer this one has no session with isn't asked: a
// list must not have it ask its user to approve this one. Whether it was seen
// lately says if it is on.
func (s *Server) placeState(ctx context.Context, c *placeComputer) {
	if c.Self {
		c.Load = s.placeLoadHere(ctx)
		return
	}
	defer func() { c.CanOpen = c.State == api.PlaceOnline }()
	if c.connect == nil && c.State != api.PlaceOnline {
		return
	}
	if c.connect != nil {
		if _, have := s.connectPeers(ctx)[c.connect.ID]; !have {
			switch code := s.connectApproval(c.connect.ID); {
			case code != "":
				c.State, c.ApprovalCode = api.PlaceApproval, code
			case time.Since(c.LastSeenAt) < 2*s.connect.every:
				c.State = api.PlaceOnline
			}
			return
		}
	}
	l := &s.placeLoads
	l.mu.Lock()
	a, ok := l.byID[c.ID]
	l.mu.Unlock()
	if !ok || time.Since(a.at) > placeLoadFor {
		a = s.askPlaceLoad(ctx, c)
		if ctx.Err() == nil {
			l.mu.Lock()
			if l.byID == nil {
				l.byID = map[string]placeAnswer{}
			}
			l.byID[c.ID] = a
			l.mu.Unlock()
		}
	}
	c.State, c.Error, c.ApprovalCode, c.Load = a.state, a.err, a.code, a.load
}

func (s *Server) askPlaceLoad(ctx context.Context, c *placeComputer) placeAnswer {
	ctx, cancel := context.WithTimeout(ctx, placesTimeout)
	defer cancel()
	a := placeAnswer{state: api.PlaceOnline, at: time.Now()}
	var load api.PlaceLoad
	if c.connect == nil {
		cfg := s.readRemoteConfig()
		if cfg == nil {
			return a
		}
		// The hub says it is on; one from before places just can't say more.
		if err := s.peerCall(ctx, cfg, c.hubID, http.MethodGet, "/v1/peer/load", "", "", nil, &load); err == nil {
			a.load = &load
		}
		return a
	}
	switch err := s.connectCall(ctx, *c.connect, http.MethodGet, connectPeerPath+"/load", nil, nil, &load); {
	case err == nil:
		a.load = &load
	case connectAnswered(err):
	default:
		if a.code = s.connectApproval(c.connect.ID); a.code != "" {
			a.state = api.PlaceApproval
			break
		}
		a.state, a.err = api.PlaceOffline, err.Error()
		if errors.As(err, new(errConnectOff)) {
			a.err = "off, or AgentBox isn't running there"
		}
	}
	return a
}

// connectApproval is the code computer id waits to have approved there, ""
// when it doesn't.
func (s *Server) connectApproval(id string) string {
	s.connect.mu.Lock()
	defer s.connect.mu.Unlock()
	if b, ok := s.connect.peerWaits[id]; ok && time.Now().Unix() < b.ExpiresAt {
		return b.ApprovalCode
	}
	return ""
}

// placeLoadHere is this computer's load: the agents whose machines run on it,
// those queued, and its memory. A pool's are the pool's.
func (s *Server) placeLoadHere(ctx context.Context) *api.PlaceLoad {
	mem := readMemInfo()
	load := &api.PlaceLoad{MemoryTotal: mem["MemTotal"], MemoryAvailable: mem["MemAvailable"]}
	statuses, err := s.manager(nil).List(ctx, "")
	if err != nil {
		return load
	}
	for _, st := range statuses {
		switch {
		case st.IsLead() || strings.HasPrefix(st.Placement, state.PlacePoolPrefix):
		case st.State == "running":
			load.Running++
		case st.Status == state.AgentQueued:
			load.Queued++
		}
	}
	return load
}

// createOnDefaultMachine sends a create to the computer its project's new
// agents go to by default, and says in the reply that it went there: whoever
// asked named no computer.
func (s *Server) createOnDefaultMachine(w http.ResponseWriter, r *http.Request, req api.CreateAgentRequest) error {
	rec := httptest.NewRecorder()
	if err := s.createAgentOnMachine(rec, r, req); err != nil {
		return err
	}
	var j api.Job
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &j) != nil {
		copyRecorded(w, rec)
		return nil
	}
	j.Machine = req.Machine
	j.Notice = strings.TrimSpace(j.Notice + fmt.Sprintf(" It is made on %s, where this project's new agents go by default.",
		s.placeCalled(r.Context(), state.PlaceMachinePrefix+req.Machine)))
	return writeJSON(w, http.StatusAccepted, j)
}
