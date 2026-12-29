package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/github"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// poolsPath is the file of pools this machine may place agents on, beside
// remote.json.
func (s *Server) poolsPath() string { return pool.File(s.cfg.Paths.Config) }

func (s *Server) listPools(w http.ResponseWriter, r *http.Request) error {
	pools, err := pool.Load(s.poolsPath())
	if err != nil {
		return err
	}
	allowed, err := s.store.PoolProjects(r.Context())
	if err != nil {
		return err
	}
	out := make([]api.Pool, len(pools))
	var wg sync.WaitGroup
	for i, p := range pools {
		out[i] = apiPool(p, allowed[p.Name])
		wg.Go(func() { s.poolInfo(r.Context(), p, &out[i]) })
	}
	wg.Wait()
	return writeJSON(w, http.StatusOK, out)
}

// discoverPools lists the pools a hub serves to a pool token, for choosing
// which to connect: nothing is saved.
func (s *Server) discoverPools(w http.ResponseWriter, r *http.Request) error {
	var req api.HubPoolsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	cfg := pool.Config{Name: "discover", Hub: req.Hub, Token: req.Token}
	if err := cfg.Check(); err != nil {
		return err
	}
	if err := checkHubAnswers(r.Context(), cfg.Hub); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	found, err := (&pool.Client{Pool: cfg}).Pools(ctx)
	if errors.Is(err, pool.ErrNoNamedPools) {
		return writeJSON(w, http.StatusOK, api.HubPools{Pools: []api.HubPoolInfo{{}}, Legacy: true})
	}
	if err != nil {
		return err
	}
	out := api.HubPools{Pools: make([]api.HubPoolInfo, len(found))}
	copy(out.Pools, found)
	return writeJSON(w, http.StatusOK, out)
}

// pool is the pool named name, with the projects it serves.
func (s *Server) pool(ctx context.Context, name string) (api.Pool, error) {
	cfg, err := pool.Find(s.poolsPath(), name)
	if err != nil {
		return api.Pool{}, fmt.Errorf("%w: %w", state.ErrNotFound, err)
	}
	allowed, err := s.store.PoolProjects(ctx)
	if err != nil {
		return api.Pool{}, err
	}
	out := apiPool(cfg, allowed[cfg.Name])
	s.poolInfo(ctx, cfg, &out)
	return out, nil
}

func apiPool(p pool.Config, projects []string) api.Pool {
	out := api.Pool{Name: p.Name, Hub: p.Hub, Projects: append([]string{}, projects...), FromAccount: p.Account != ""}
	if err := p.Usable(); err != nil {
		out.Problem = err.Error()
	}
	return out
}

// setPoolKey gives a pool this machine's connect key, or takes away the one it
// has: a pool of the account's comes without, as the key never goes through the
// service or the hub.
func (s *Server) setPoolKey(w http.ResponseWriter, r *http.Request) error {
	var req api.PoolKeyRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	name := r.PathValue("name")
	cfg, err := pool.Find(s.poolsPath(), name)
	if err != nil {
		return fmt.Errorf("%w: %w", state.ErrNotFound, err)
	}
	if cfg.Key = strings.TrimSpace(req.Key); cfg.Key == "" && cfg.Account == "" {
		return errors.New("disconnect the pool, and connect it again without a key, to use it without encryption")
	}
	if err := cfg.Check(); err != nil {
		return err
	}
	if err := s.checkPoolRekey(r.Context(), cfg); err != nil {
		return err
	}
	if err := pool.SetKey(s.poolsPath(), name, cfg.Key); err != nil {
		return err
	}
	s.forgetPoolInfo()
	s.profilesChanged()
	out, err := s.pool(r.Context(), name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// setPoolProjects replaces the projects a pool serves.
func (s *Server) setPoolProjects(w http.ResponseWriter, r *http.Request) error {
	var req api.PoolProjectsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	name := r.PathValue("name")
	if _, err := s.pool(r.Context(), name); err != nil {
		return err
	}
	for _, p := range req.Projects {
		if _, err := s.store.Project(r.Context(), p); err != nil {
			return err
		}
	}
	if err := s.store.SetPoolProjects(r.Context(), name, req.Projects); err != nil {
		return err
	}
	s.profilesChanged()
	out, err := s.pool(r.Context(), name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// allowPoolProject lets one more project onto a pool, as the project's own
// choice (state.AllowPoolProject): its profile's other projects don't get it.
func (s *Server) allowPoolProject(w http.ResponseWriter, r *http.Request) error {
	name, project := r.PathValue("name"), r.PathValue("project")
	if _, err := s.pool(r.Context(), name); err != nil {
		return err
	}
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	if err := s.store.AllowPoolProject(r.Context(), name, project); err != nil {
		return err
	}
	s.profilesChanged()
	out, err := s.pool(r.Context(), name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// disallowPoolProject stops a pool serving a project. What already runs there
// keeps running; nothing new is placed.
func (s *Server) disallowPoolProject(w http.ResponseWriter, r *http.Request) error {
	name, project := r.PathValue("name"), r.PathValue("project")
	if _, err := s.pool(r.Context(), name); err != nil {
		return err
	}
	if err := s.store.DisallowPoolProject(r.Context(), name, project); err != nil {
		return err
	}
	s.profilesChanged()
	out, err := s.pool(r.Context(), name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// connectPool saves a pool after checking that its hub answers.
func (s *Server) connectPool(w http.ResponseWriter, r *http.Request) error {
	var req api.PoolConnectRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	cfg := pool.Config{Name: r.PathValue("name"), Hub: req.Hub, Token: req.Token, HubPool: req.HubPool, Key: req.Key}
	if err := cfg.Check(); err != nil {
		return err
	}
	if err := s.checkPoolRekey(r.Context(), cfg); err != nil {
		return err
	}
	if err := checkHubAnswers(r.Context(), cfg.Hub); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	info, err := (&pool.Client{Pool: cfg}).HubPool(ctx)
	cancel()
	// Only a hub that serves it: a hub older than named pools would put its
	// agents in its one pool, whatever the name.
	if err != nil && cfg.HubPool != "" {
		return err
	}
	if err == nil && info != nil && info.Encrypted && !cfg.Encrypted() {
		return fmt.Errorf("%s is encrypted end to end: connect it with its connect key (abx_ck_…), from whoever runs the pool", cfg.Name)
	}
	// The name stands for another pool from here on: nobody chose to send
	// anything there, so what still goes to it by that name must leave it
	// first, and no profile or project keeps it.
	if had, err := pool.Find(s.poolsPath(), cfg.Name); err == nil && (had.Hub != cfg.Hub || had.HubPool != cfg.HubPool) {
		if err := s.checkPoolUnused(r.Context(), cfg.Name, "connect the other one under another name, or move them off it first"); err != nil {
			return err
		}
		if err := s.store.ForgetPlace(r.Context(), pool.PoolPrefix+cfg.Name); err != nil {
			return err
		}
	}
	if err := pool.Save(s.poolsPath(), cfg); err != nil {
		return err
	}
	s.forgetPoolInfo()
	// It may be one the account brought already, which this one replaces.
	s.useAccountPools()
	s.kickAccountHubs()
	s.profilesChanged()
	out, err := s.pool(r.Context(), cfg.Name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// checkPoolRekey refuses to change the key of a pool while agents hold
// machines on it: those were reached with the key it had, or in the clear, and
// can't be with another. Stopping them saves their work and closes whatever
// is still open to them.
func (s *Server) checkPoolRekey(ctx context.Context, cfg pool.Config) error {
	old, err := pool.Find(s.poolsPath(), cfg.Name)
	if err != nil || old.Key == cfg.Key {
		return nil // a new pool, or the same key
	}
	if old.Encrypted() && !cfg.Encrypted() && cfg.Account == "" {
		return nil // which pool.Save refuses, saying why
	}
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		return err
	}
	var running []string
	for _, a := range agents {
		if a.Placement == pool.PoolPrefix+cfg.Name && a.PoolPlacement != "" {
			running = append(running, a.Ref())
		}
	}
	if len(running) > 0 {
		return fmt.Errorf("agents still run on %s with the key it has now, or none: stop %s, then connect it with the new one", cfg.Name, strings.Join(running, ", "))
	}
	return nil
}

// checkHubAnswers asks a hub for its info, which needs no session.
func checkHubAnswers(ctx context.Context, hub string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hub+hubapi.PathInfo, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s doesn't answer: %w", hub, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s to %s: is that a hub's URL?", hub, resp.Status, hubapi.PathInfo)
	}
	return nil
}

// checkPoolUnused refuses while new agents go to pool name by default, a
// profile's or a project's, or agents are on it. how is what to do about it.
func (s *Server) checkPoolUnused(ctx context.Context, name, how string) error {
	projects, agents, err := s.poolUsers(ctx, name)
	if err != nil {
		return err
	}
	profiles, err := s.store.AccountProfiles(ctx)
	if err != nil {
		return err
	}
	var parts, defaults []string
	for _, a := range profiles {
		if a.Places.Default == pool.PoolPrefix+name {
			defaults = append(defaults, a.Name)
		}
	}
	for _, used := range []struct {
		what string
		by   []string
	}{{"profiles", defaults}, {"projects", projects}, {"agents", agents}} {
		if len(used.by) > 0 {
			parts = append(parts, used.what+" "+strings.Join(used.by, ", "))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return fmt.Errorf("pool %s is still used by %s: %s", name, strings.Join(parts, " and "), how)
}

// disconnectPool forgets a pool, unless a profile, a project or an agent still
// uses it, and takes it out of every profile's and project's places.
func (s *Server) disconnectPool(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	cfg, err := pool.Find(s.poolsPath(), name)
	if err != nil {
		return fmt.Errorf("%w: %w", state.ErrNotFound, err)
	}
	if cfg.Account != "" && !cfg.Gone {
		return fmt.Errorf("the pool %s comes with a hub on your AgentBox Connect account, and would only come back: take the hub off the account, for every computer (agentbox connect hub remove), or leave the pool out of the profiles that shouldn't use it", name)
	}
	if err := s.checkPoolUnused(r.Context(), name, "move them off it first"); err != nil {
		return err
	}
	if _, err := pool.Remove(s.poolsPath(), name); err != nil {
		return err
	}
	if err := s.store.ForgetPlace(r.Context(), pool.PoolPrefix+name); err != nil {
		return err
	}
	s.useAccountPools()
	// Its hub may be on the account too, which brings it back as one of its.
	s.kickAccountHubs()
	s.profilesChanged()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// poolUsers names the projects whose placement is pool name, and the agents
// running on it.
func (s *Server) poolUsers(ctx context.Context, name string) (projects, agents []string, err error) {
	placement := pool.PoolPrefix + name
	ps, err := s.store.Projects(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range ps {
		if p.Placement == placement {
			projects = append(projects, p.Name)
		}
	}
	as, err := s.store.Agents(ctx, "")
	if err != nil {
		return nil, nil, err
	}
	for _, a := range as {
		if a.Placement == placement {
			agents = append(agents, a.Ref())
		}
	}
	return projects, agents, nil
}

// checkPlacement checks the place a project's new agents are to go to by
// default, and returns its id. A pool must be connected, and the project's
// origin on GitHub, which is where a pool's agents clone it from. It is what
// the project's own setting checks: choosing a place there also allows it for
// the project (state.SetProjectPlacement).
func (s *Server) checkPlacement(ctx context.Context, p state.Project, placement string) (string, error) {
	if s.onServer() {
		return s.serverCheckPlacement(placement)
	}
	if strings.HasPrefix(placement, state.PlaceMachinePrefix) {
		return s.resolvePlace(ctx, placement, []string{p.Places.Default})
	}
	name, err := s.checkPool(placement)
	if err != nil {
		return "", err
	}
	if name == "" {
		return pool.Local, nil
	}
	return pool.PoolPrefix + name, onGitHub(p)
}

// checkPool is the pool a placement names, which must be connected; "" for
// this machine.
func (s *Server) checkPool(placement string) (string, error) {
	name, err := pool.ParsePlacement(placement)
	if err != nil || name == "" {
		return "", err
	}
	cfg, err := pool.Find(s.poolsPath(), name)
	if err != nil {
		return "", err
	}
	return name, cfg.Usable()
}

func onGitHub(p state.Project) error {
	if _, err := github.RepoOf(p.Root); err != nil {
		return fmt.Errorf("pool placement needs a project whose origin is on GitHub: %w", err)
	}
	return nil
}

// checkAgentPlacement checks the placement named for one agent of p, "local" or
// "pool:<name>", and returns its id: p's places must allow it (places.go), so
// neither the lead nor anyone else sends agents anywhere else.
func (s *Server) checkAgentPlacement(p state.Project, placement string) (string, error) {
	name, err := s.checkPool(placement)
	if err != nil {
		return "", err
	}
	if name == "" {
		return pool.Local, p.CheckPlace(state.PlaceLocal, "")
	}
	id := pool.PoolPrefix + name
	if err := p.CheckPlace(id, ""); err != nil {
		return "", err
	}
	return id, onGitHub(p)
}
