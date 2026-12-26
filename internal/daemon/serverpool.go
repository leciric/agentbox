package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/github"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// An AgentBox server is a daemon with no Incus and no VM (Config.PoolOnly):
// it runs inside the hub's binary on Kubernetes, and every agent it makes is
// placed on one pool, whose runners are pods beside it. The lead and project
// memory still run here, in-process, with git and the AI tools' commands on
// its PATH; projects are cloned from GitHub under its data directory.
//
// Nothing that needs Incus is started (serve), and every Incus call fails at
// once with incus.ErrAbsent (Config.Incus.Absent), so a path missed below
// says so rather than waiting on a socket that isn't there. What a client
// can ask for that needs Incus, a VM or this machine's own folders is refused
// up front with notOnServer (serverRefuses), and GET /v1/version says the
// daemon is a server (api.VersionInfo.Server), so the app can hide it.

// onServer reports whether this daemon is an AgentBox server's.
func (s *Server) onServer() bool { return s.cfg.PoolOnly != "" }

// serverPlacement is the placement of every project on a server.
func (s *Server) serverPlacement() string { return pool.PoolPrefix + s.cfg.PoolOnly }

// serverNote is what the daemon's start line adds on a server.
func (s *Server) serverNote() string {
	if !s.onServer() {
		return ""
	}
	return fmt.Sprintf(" as an AgentBox server: every agent runs on the pool %s, and there is no Incus", s.cfg.PoolOnly)
}

// notOnServer is the error for what an AgentBox server can't do: it has no
// Incus, no VM, and no folders of the user's.
type notOnServer struct {
	feature string // api.ServerFeature*, which the app words itself
	what    string // "Snapshots", "Android", …
	pool    string
	how     string // what to do instead, if anything
}

func (e notOnServer) Error() string {
	msg := fmt.Sprintf("%s: not available on an AgentBox server, which has no Incus and runs every agent on the pool %s", e.what, e.pool)
	if e.how != "" {
		msg += "; " + e.how
	}
	return msg
}

func (s *Server) notOnServer(feature, what, how string) error {
	return notOnServer{feature: feature, what: what, pool: s.cfg.PoolOnly, how: how}
}

// absentIncus is Config.Incus.Absent on a server: what every Incus call says.
const absentIncus = "this is an AgentBox server, whose agents all run on a pool"

const (
	// PoolKeyEnv holds a server's pool's connect key (Config.PoolKey).
	PoolKeyEnv = "AGENTBOX_POOL_KEY"
	// PoolKeyNone, in its place, says that the pool isn't encrypted, even if
	// it was: how a server whose pool's encryption is turned off is told.
	// With no key and without it, a pool that was encrypted is an error: a
	// key that went missing never means going on in the clear.
	PoolKeyNone = "none"
)

// PoolKeyFromEnv is Config.PoolKey as the environment has it. Set and empty is
// an error, as an empty Secret would have it.
func PoolKeyFromEnv() (string, error) {
	key, given := os.LookupEnv(PoolKeyEnv)
	if key = strings.TrimSpace(key); given && key == "" {
		return "", fmt.Errorf("$%s is empty: it holds the pool's connect key (abx_ck_…), or %q for a pool that isn't encrypted", PoolKeyEnv, PoolKeyNone)
	}
	return key, nil
}

// serverPool is the pool cfg gives by its hub and token, and whether it is
// said not to be encrypted (PoolKeyNone).
func serverPool(cfg Config) (c pool.Config, inTheClear bool) {
	c = pool.Config{Name: cfg.PoolOnly, Hub: cfg.PoolHub, Token: cfg.PoolToken, Key: cfg.PoolKey}
	if c.Key == PoolKeyNone {
		c.Key, inTheClear = "", true
	}
	return c, inTheClear
}

// setupServer checks and completes cfg for an AgentBox server, before New
// opens anything: the pool must be one this daemon can reach, connected
// already or given by its hub and token, which saveServerPool saves once the
// daemon holds its lock (a daemon refused for another one running mustn't
// change that one's pool).
func setupServer(cfg *Config) error {
	name := cfg.PoolOnly
	if err := pool.ValidName(name); err != nil {
		return err
	}
	if cfg.PoolHub != "" || cfg.PoolToken != "" {
		c, _ := serverPool(*cfg)
		if err := c.Check(); err != nil {
			return fmt.Errorf("the server's pool %s: %w", name, err)
		}
	} else if _, err := pool.Find(pool.File(cfg.Paths.Config), name); err != nil {
		return fmt.Errorf("an AgentBox server needs its pool: %w (or give its hub and token)", err)
	}
	cfg.Incus.Absent = absentIncus
	// Nothing to fetch, nor any machine on this one's bridge to preview.
	cfg.FetchImage = false
	cfg.PreviewAddr = "off"
	return nil
}

// saveServerPool saves the pool Config gave by its hub and token, replacing
// one of that name: run's, once the daemon holds its lock.
func (s *Server) saveServerPool() error {
	if !s.onServer() || (s.cfg.PoolHub == "" && s.cfg.PoolToken == "") {
		return nil
	}
	c, inTheClear := serverPool(s.cfg)
	if inTheClear {
		if old, err := pool.Find(s.poolsPath(), c.Name); err == nil && old.Encrypted() {
			s.logf("the pool %s isn't encrypted any more (%s=%s)", c.Name, PoolKeyEnv, PoolKeyNone)
		}
		if err := pool.SaveInTheClear(s.poolsPath(), c); err != nil {
			return fmt.Errorf("the server's pool %s: %w", c.Name, err)
		}
		return nil
	}
	err := pool.Save(s.poolsPath(), c)
	if errors.Is(err, pool.ErrWouldDecrypt) {
		return fmt.Errorf("the server's pool %s was encrypted, and $%s doesn't give its connect key any more: give it, or set it to %q to go on without encryption", c.Name, PoolKeyEnv, PoolKeyNone)
	}
	if err != nil {
		return fmt.Errorf("the server's pool %s: %w", c.Name, err)
	}
	return nil
}

// serverInfo is VersionInfo.Server: nil unless this is a server.
func (s *Server) serverInfo() *api.ServerInfo {
	if !s.onServer() {
		return nil
	}
	info := &api.ServerInfo{Pool: s.cfg.PoolOnly}
	if c, err := pool.Find(s.poolsPath(), s.cfg.PoolOnly); err == nil {
		info.Hub = c.Hub
	}
	return info
}

// serverSetupCheck is Setup's one check of a server's machines, in place of
// Incus, the user mapping and the base image: its pool, which has them all.
func (s *Server) serverSetupCheck() api.SetupCheck {
	c := api.SetupCheck{ID: "pool", Title: "Pool", Required: true, Status: api.SetupOK}
	info := s.serverInfo()
	c.Detail = fmt.Sprintf("every agent runs on the pool %s", info.Pool)
	if info.Hub == "" {
		c.Status, c.Detail = api.SetupMissing, fmt.Sprintf("the pool %s isn't connected", info.Pool)
		c.Fix = "agentbox pool connect " + info.Pool + " <hub URL>"
	} else {
		c.Detail += ", at " + info.Hub
	}
	return c
}

// placeOnServerPool puts every project on the server's pool, as the daemon
// starts: one added before it was a server, or by an older daemon, would
// otherwise send its agents to an Incus there isn't.
func (s *Server) placeOnServerPool(ctx context.Context) {
	projects, err := s.store.Projects(ctx)
	if err != nil {
		s.logf("placing projects on the pool %s: %v", s.cfg.PoolOnly, err)
		return
	}
	for _, p := range projects {
		if p.Placement == s.serverPlacement() {
			// SetProjectPlacement is also what lets the pool serve it.
			if ok, err := s.store.PoolAllows(ctx, s.cfg.PoolOnly, p.Name); err == nil && ok {
				continue
			}
		}
		if err := s.store.SetProjectPlacement(ctx, p.Name, s.serverPlacement()); err != nil {
			s.logf("placing %s on the pool %s: %v", p.Name, s.cfg.PoolOnly, err)
		}
	}
}

// serverCheckProject is registerProject's check on a server: a project's agents
// go to the pool, which clones its repository from GitHub, so it must be
// on GitHub.
func (s *Server) serverCheckProject(root string) error {
	if !s.onServer() {
		return nil
	}
	if _, err := github.RepoOf(root); err != nil {
		return fmt.Errorf("an AgentBox server's projects are on GitHub, where its pool's runners clone them from: %w", err)
	}
	return nil
}

// serverPlaceProject places a project just registered on the server's pool.
func (s *Server) serverPlaceProject(ctx context.Context, p state.Project) (state.Project, error) {
	if !s.onServer() {
		return p, nil
	}
	if err := s.store.SetProjectPlacement(ctx, p.Name, s.serverPlacement()); err != nil {
		return p, err
	}
	p.Placement = s.serverPlacement()
	return p, nil
}

// serverCheckPlacement is checkPlacement's on a server: the pool, or none
// given, which is the pool; anything else is refused.
func (s *Server) serverCheckPlacement(placement string) (string, error) {
	name, err := pool.ParsePlacement(placement)
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", s.notOnServer(api.ServerFeaturePlacement, "A machine on this computer (local placement)", "leave the placement out, or give "+s.serverPlacement())
	}
	if name != s.cfg.PoolOnly {
		return "", s.notOnServer(api.ServerFeaturePlacement, "The pool "+name, "leave the placement out, or give "+s.serverPlacement())
	}
	return s.serverPlacement(), nil
}

// serverRefuses names what a route of the API needs that a server hasn't,
// or "" for a route a server answers. A route is matched by its pattern, as
// apiRoutes registers it.
func serverRefuses(pattern string) (feature, what, how string) {
	_, path, _ := strings.Cut(pattern, " ")
	agentRoute := func(rest string) bool {
		r, ok := strings.CutPrefix(path, "/v1/agents/{project}/{agent}/")
		return ok && (r == rest || strings.HasPrefix(r, rest+"/"))
	}
	switch {
	case agentRoute("snapshots"), agentRoute("restore"):
		return api.ServerFeatureSnapshots, "Snapshots", ""
	case agentRoute("fork"):
		return api.ServerFeatureFork, "Forking an agent (it copies its machine's snapshot)", "make a new agent from its branch instead"
	case agentRoute("recreate"):
		return api.ServerFeatureRecreate, "Recreating a machine", ""
	case agentRoute("android"):
		return api.ServerFeatureAndroid, "Android", ""
	case agentRoute("ios"):
		return api.ServerFeatureIOS, "The iOS Simulator", ""
	case agentRoute("disk"):
		return api.ServerFeatureMachineDisk, "A machine's disk", ""
	case strings.HasPrefix(path, "/v1/projects/{project}/base"):
		return api.ServerFeatureProjectBase, "A project's base image", ""
	case strings.HasPrefix(path, "/v1/image"):
		return api.ServerFeatureBaseImage, "The base image", "the pool's runner image is every agent's"
	case strings.HasPrefix(path, "/v1/stopped-machines"):
		return api.ServerFeatureStoppedMachines, "Stopped machines", ""
	case strings.HasPrefix(path, "/v1/transfer/"):
		return api.ServerFeatureTransfer, "Moving a machine to or from another computer", ""
	case strings.HasPrefix(path, "/v1/archived-agents/") && strings.HasSuffix(path, "/restore"):
		return api.ServerFeaturePastAgentRestore, "Restoring a past agent's machine", "continue it instead"
	case path == "/v1/usage/disk/trim":
		return api.ServerFeatureDiskTrim, "Trimming the VM's disk", ""
	case path == "/v1/diagnostics/package-cache":
		return api.ServerFeaturePackageCache, "The machines' package cache", ""
	case path == "/v1/vm/share":
		return api.ServerFeatureVMShare, "The VM's share", ""
	}
	return "", "", ""
}

// serverRoute wraps a route's handler on a server: what serverRefuses names
// is refused before the handler runs.
func (s *Server) serverRoute(pattern string, fn func(w http.ResponseWriter, r *http.Request) error) func(w http.ResponseWriter, r *http.Request) error {
	if !s.onServer() {
		return fn
	}
	feature, what, how := serverRefuses(pattern)
	if what == "" {
		return fn
	}
	return func(http.ResponseWriter, *http.Request) error { return s.notOnServer(feature, what, how) }
}

// errNoLocalFolders is a server refusing a folder of this machine's as a
// project: what it serves is somebody else's, on another computer.
func (s *Server) errNoLocalFolders() error {
	return s.notOnServer(api.ServerFeatureAddFolder, "Adding a folder", "add a project from its GitHub link: agentbox add https://github.com/owner/repo")
}
