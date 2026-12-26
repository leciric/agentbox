package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Each agent gets its own socket, exposed inside the agent by an Incus proxy
// device. The daemon knows which agent is calling from the socket a request
// arrives on, so the in-agent API can only ever describe or act on that agent.

// agentSocketPath is short (a hash of the instance name) because unix socket
// paths are limited to 108 bytes.
func (s *Server) agentSocketPath(instance string) string {
	sum := sha256.Sum256([]byte(instance))
	return filepath.Join(s.cfg.Paths.AgentSockets(), hex.EncodeToString(sum[:6])+".sock")
}

func (s *Server) serveAgentAPI(instance string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.agentAPIs[instance]; ok {
		return nil
	}
	path := s.agentSocketPath(instance)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	// Only root (Incus' proxy) and this user can connect.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return err
	}
	srv := &http.Server{Handler: s.inAgentRoutes(instance)}
	s.agentAPIs[instance] = srv
	go func() { _ = srv.Serve(ln) }()
	if err := s.serveSecretProxyLocked(instance); err != nil {
		s.logf("secret proxy socket for %s: %v", instance, err)
	}
	return nil
}

func (s *Server) stopAgentAPI(instance string) {
	s.mu.Lock()
	srv := s.agentAPIs[instance]
	delete(s.agentAPIs, instance)
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	_ = os.Remove(s.agentSocketPath(instance))
	s.stopSecretProxy(instance)
}

func (s *Server) closeAgentAPIs() {
	s.mu.Lock()
	instances := make([]string, 0, len(s.agentAPIs))
	for instance := range s.agentAPIs {
		instances = append(instances, instance)
	}
	s.mu.Unlock()
	for _, instance := range instances {
		s.stopAgentAPI(instance)
	}
}

func (s *Server) inAgentRoutes(instance string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, _ *http.Request) {
		_ = writeJSON(w, http.StatusOK, api.VersionInfo{Version: Version}) // not the host's groups
	})
	mux.HandleFunc("GET /v1/self", func(w http.ResponseWriter, r *http.Request) {
		a, err := s.store.AgentByInstance(r.Context(), instance)
		if err != nil {
			writeError(w, err)
			return
		}
		info, err := s.describe(r.Context(), a)
		if err != nil {
			writeError(w, err)
			return
		}
		_ = writeJSON(w, http.StatusOK, api.Self{
			Ref:      info.Ref,
			Project:  info.Project,
			Agent:    info.Name,
			Branch:   info.Branch,
			Worktree: info.Worktree,
			IP:       info.IP,
			State:    info.State,
		})
	})
	// The agent's own browser.
	self := func(r *http.Request) (state.Agent, error) { return s.store.AgentByInstance(r.Context(), instance) }
	handle := func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := fn(w, r); err != nil {
				writeError(w, err)
			}
		})
	}
	// Asking its project's chat: the one thing an agent may do that reaches
	// beyond itself, and it only ever reaches its own project's chat.
	handle("POST /v1/self/ask", s.ask(instance))
	handle("GET /v1/self/tests", s.testPolicy(instance))
	handle("POST /v1/self/heavy", s.startHeavy(instance))
	handle("POST /v1/self/heavy/{key}/join", s.joinHeavy(instance))
	handle("DELETE /v1/self/heavy/{key}", s.endHeavy(instance))
	// Asking the user for a credential it lacks, which the user answers in the
	// app: the agent is told what happened, and never the value (D95).
	handle("POST /v1/self/credential", s.requestCredential(instance))
	handle("POST /v1/self/connector", s.requestConnector(instance))
	handle("GET /v1/self/browser", s.browser("status", self))
	handle("GET /v1/self/browser/gpu", s.browserGPU(self))
	for _, action := range []string{"start", "stop", "open"} {
		handle("POST /v1/self/browser/"+action, s.browser(action, self))
	}
	// Its own Android emulator.
	handle("GET /v1/self/android", s.android("status", self, "agent"))
	for _, action := range []string{"start", "stop", "install"} {
		handle("POST /v1/self/android/"+action, s.android(action, self, "agent"))
	}
	// The Mac's iOS Simulator, which it drives as the app's view does.
	handle("GET /v1/self/ios", s.ios("status", self))
	for _, action := range iosActions {
		handle("POST /v1/self/ios/"+action, s.trustedOnly(instance, "the Mac's iOS Simulator", s.ios(action, self)))
	}
	// Its own media: it can add and delete items, but not export them.
	for _, route := range mediaRoutes {
		if route.action != "export" {
			handle(route.method+" /v1/self/media"+route.path, s.media(route.action, self, "agent"))
		}
	}
	handle("GET /v1/self/media/{id}/file", s.selfMediaFile(self))
	handle("DELETE /v1/self/media/{id}", s.selfDeleteMedia(self))
	// What it claims its work does, which its media names as proof and the
	// review is built around (claims.go).
	handle("GET /v1/self/claims", s.claims("list", self))
	handle("POST /v1/self/claims", s.claims("add", self))
	handle("DELETE /v1/self/claims/{id}", s.claims("remove", self))
	// The title and description its review opens on, when its work changed
	// (reviewheadline.go).
	handle("PUT /v1/self/headline", s.setHeadline(state.HeadlineAgent, self))
	// What it did about each note the user sent it back with (reviewround.go).
	handle("POST /v1/self/review-notes/{id}/answer", s.answerNote(self))
	// Its project's memory: it reads all of it, and appends what it found,
	// what it produced and how its task went. Writing a memory down and
	// saying what the project is doing now are not an agent's to do. One on a
	// stranger's pull request only files its report: the rest would tell the
	// stranger what the project knows, and what they wrote would reach every
	// agent after it.
	for _, route := range memoryRoutes {
		if route.inAgent {
			h := s.memoryHandler(route.action, s.agentMemoryScope(instance))
			if route.action != "add-report" {
				h = s.trustedOnly(instance, "the project's memory", h)
			}
			handle(route.method+" /v1/self/memory"+route.path, h)
		}
	}
	// Its connectors: what it is given, and the relay to each, which adds
	// the credentials the agent never holds (connectors.go).
	handle("GET /v1/self/connectors", s.selfConnectors(instance))
	for _, method := range []string{"POST", "GET", "DELETE"} {
		mux.HandleFunc(method+" /v1/self/connectors/{name}/mcp", s.selfConnectorMCP(instance))
	}
	// Its pull requests, on whichever forge its project is (selfpr.go).
	handle("GET /v1/self/pr", s.selfPullRequest(instance))
	handle("POST /v1/self/pr", s.createSelfPullRequest(instance))
	handle("GET /v1/self/pr/comments", s.selfPullRequestComments(instance))
	handle("POST /v1/self/pr/comments", s.addSelfPullRequestComment(instance))
	// Nothing else: an agent must not reach projects, other agents or the daemon itself.
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_ = writeJSON(w, http.StatusForbidden, api.Error{Error: "not available inside an agent"})
	})
	return traceAPI("agent", mux, false)
}

// testPolicy tells the agent's heavy-hook whether a whole test suite is
// refused: while the installation blocks them (SettingBlockFullSuite) and the
// agent's project doesn't allow them (internal/cli/fullsuite.go). It asks
// only when a command is one.
func (s *Server) testPolicy(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.store.AgentByInstance(r.Context(), instance)
		if err != nil {
			return err
		}
		block, err := s.store.Flag(r.Context(), state.SettingBlockFullSuite)
		if err != nil {
			return err
		}
		if block {
			p, err := s.store.Project(r.Context(), a.Project)
			if err != nil {
				return err
			}
			block = !p.FullTestSuite
		}
		return writeJSON(w, http.StatusOK, api.TestPolicy{BlockFullSuite: block, Base: a.BaseCommit})
	}
}
