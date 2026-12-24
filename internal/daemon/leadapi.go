package daemon

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// The lead API. A project's lead runs on the host, so it can't be told apart by
// an Incus proxy device the way an agent is ([D17](decisions.md#d17)). It gets
// the same shape instead: one unix socket per project, mode 0600, serving only
// that project's routes. The lead never opens it itself — `agentbox mcp` does,
// started by Claude Code with AGENTBOX_SOCKET pointed at it, from a
// configuration file the lead cannot write.

// leadSocketPath is short (a hash of the project name) because unix socket
// paths are limited to 108 bytes. Each of the chat's sessions has its own
// socket, which is how the daemon knows which session asked; the one migrated
// from the chat before sessions keeps the socket that chat had.
func (s *Server) sessionSocketPath(project, session string) string {
	key := "lead:" + project
	if session != "" && session != state.MigratedSession {
		key += "/" + session
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(s.cfg.Paths.Data, "run", "leads", hex.EncodeToString(sum[:6])+".sock")
}

// leadSocketPath is the migrated session's socket.
func (s *Server) leadSocketPath(project string) string {
	return s.sessionSocketPath(project, state.MigratedSession)
}

// leadAPIKey is how leadAPIs keeps a session's socket.
func leadAPIKey(project, session string) string {
	return project + "\x00" + session
}

// serveLeadAPI starts the sockets a project's chat, or the Home chat, reaches
// AgentBox through: each session's.
func (s *Server) serveLeadAPI(project string) error {
	sessions, err := s.store.LeadSessions(context.Background(), project)
	if err != nil {
		return err
	}
	for _, ls := range sessions {
		if err := s.serveSessionAPI(project, ls.ID); err != nil {
			return err
		}
	}
	return nil
}

// serveSessionAPI starts the socket one of a project's chat sessions reaches
// AgentBox through.
func (s *Server) serveSessionAPI(project, session string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := leadAPIKey(project, session)
	if _, ok := s.leadAPIs[key]; ok {
		return nil
	}
	path := s.sessionSocketPath(project, session)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return err
	}
	handler := s.leadRoutes(project, session)
	if project == state.HomeProject {
		handler = s.homeRoutes(session)
	}
	srv := &http.Server{Handler: handler}
	s.leadAPIs[key] = srv
	go func() { _ = srv.Serve(ln) }()
	return nil
}

// stopLeadAPI closes every socket of a project's chat, each session's.
func (s *Server) stopLeadAPI(project string) {
	s.mu.Lock()
	var sessions []string
	for key := range s.leadAPIs {
		if p, session, _ := strings.Cut(key, "\x00"); p == project {
			sessions = append(sessions, session)
		}
	}
	s.mu.Unlock()
	for _, session := range sessions {
		s.stopSessionAPI(project, session)
	}
}

func (s *Server) stopSessionAPI(project, session string) {
	s.mu.Lock()
	key := leadAPIKey(project, session)
	srv := s.leadAPIs[key]
	delete(s.leadAPIs, key)
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	_ = os.Remove(s.sessionSocketPath(project, session))
}

func (s *Server) closeLeadAPIs() {
	s.mu.Lock()
	keys := make([]string, 0, len(s.leadAPIs))
	for key := range s.leadAPIs {
		keys = append(keys, key)
	}
	s.mu.Unlock()
	for _, key := range keys {
		project, session, _ := strings.Cut(key, "\x00")
		s.stopSessionAPI(project, session)
	}
}

// leadRoutes are everything a lead may do, and nothing else: its own project's
// agents, its notes, and the questions they asked it. It cannot reach another
// project, the daemon itself, or the host, except to message another
// project's lead.
func (s *Server) leadRoutes(project, session string) http.Handler {
	mux := http.NewServeMux()
	// The lead's requests carry no project, nor session; the socket says which
	// they are.
	withProject := func(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue("project", project)
			r.SetPathValue("session", session)
			r = r.WithContext(withLeadSession(r.Context(), session))
			if err := fn(w, r); err != nil {
				writeError(w, err)
			}
		}
	}
	mux.HandleFunc("GET /v1/project", withProject(s.leadProject))
	mux.HandleFunc("GET /v1/project/pools", withProject(s.leadPools))
	mux.HandleFunc("GET /v1/project/settings", withProject(s.leadSettings))
	mux.HandleFunc("GET /v1/project/agents", withProject(s.fleet))
	mux.HandleFunc("POST /v1/project/agents", withProject(s.showsRun(s.leadCreateAgent)))
	mux.HandleFunc("GET /v1/project/issues", withProject(s.leadIssues))
	mux.HandleFunc("POST /v1/project/agents/{agent}/queue", withProject(s.queuedAgent))
	mux.HandleFunc("POST /v1/project/groups", withProject(s.showsRun(s.leadFanOut)))
	mux.HandleFunc("GET /v1/project/groups", withProject(s.leadListGroups))
	mux.HandleFunc("GET /v1/project/groups/{id}", withProject(s.getGroup))
	mux.HandleFunc("POST /v1/project/groups/{id}/recommend", withProject(s.leadRecommend))
	mux.HandleFunc("GET /v1/project/accounts", withProject(s.leadAccounts))
	mux.HandleFunc("GET /v1/project/tool-accounts", withProject(s.leadToolAccounts))
	mux.HandleFunc("POST /v1/project/retire", withProject(s.leadRetire))
	mux.HandleFunc("GET /v1/project/agents/{agent}/chat", withProject(s.leadAgentChat))
	mux.HandleFunc("GET /v1/project/archived-agents", withProject(s.listArchived))
	mux.HandleFunc("POST /v1/project/agents/{agent}/chat/messages", withProject(s.showsRun(s.leadTellAgent)))
	mux.HandleFunc("PUT /v1/project/agents/{agent}/goal", withProject(s.putGoal(s.leadAgent, true)))
	mux.HandleFunc("DELETE /v1/project/agents/{agent}/goal", withProject(s.deleteGoal(s.leadAgent)))
	mux.HandleFunc("PUT /v1/project/agents/{agent}/headline", withProject(s.setHeadline(state.HeadlineLead, s.leadAgent)))
	mux.HandleFunc("GET /v1/project/agents/{agent}/diff", withProject(s.leadAgentDiff))
	mux.HandleFunc("POST /v1/project/agents/{agent}/run", withProject(s.leadRunInAgent))
	mux.HandleFunc("GET /v1/project/agents/{agent}/checkpoints", withProject(s.listCheckpoints))
	mux.HandleFunc("POST /v1/project/agents/{agent}/rollback", withProject(s.rollback))
	mux.HandleFunc("POST /v1/project/agents/{agent}/fork", withProject(s.showsRun(s.fork)))
	mux.HandleFunc("POST /v1/project/agents/{agent}/move", withProject(s.move))
	mux.HandleFunc("POST /v1/project/agents/{agent}/account", withProject(s.leadSwitchAccount))
	mux.HandleFunc("POST /v1/project/copy", withProject(s.leadCopy))
	mux.HandleFunc("POST /v1/project/copy-from-host", withProject(s.leadCopyFromHost))
	// The account's other machines (peers.go): the lead routes its tools
	// send there, through this machine's hub.
	mux.HandleFunc("GET /v1/project/machines", withProject(s.leadMachines))
	mux.HandleFunc("/v1/project/machines/{machine}/api/{path...}", withProject(s.leadOnMachine))
	mux.HandleFunc("GET /v1/project/secrets", withProject(s.leadSecrets))
	// Sharing one, asking another project for one, and widening where one
	// goes wait for the user on a card, which nothing here can answer
	// (secretshares.go).
	mux.HandleFunc("PATCH /v1/project/secrets/{name}", withProject(s.showsRun(s.leadChangeSecret)))
	mux.HandleFunc("POST /v1/project/secrets/{name}/share", withProject(s.showsRun(s.leadShareSecret)))
	mux.HandleFunc("POST /v1/project/secrets/{name}/ask", withProject(s.showsRun(s.leadAskSecret)))
	mux.HandleFunc("POST /v1/project/secrets/{name}/unshare", withProject(s.leadUnshareSecret))
	// Other projects' leads (projectmessages.go): the one boundary a lead
	// crosses, and only to talk, lead to lead.
	mux.HandleFunc("GET /v1/project/threads", withProject(s.leadProjectThreads))
	mux.HandleFunc("POST /v1/project/chat/say", withProject(s.leadSay))
	mux.HandleFunc("POST /v1/project/threads", withProject(s.leadSendToProject))
	mux.HandleFunc("POST /v1/project/threads/{thread}/replies", withProject(s.leadReplyToProject))
	mux.HandleFunc("POST /v1/project/threads/{thread}/settle", withProject(s.leadSettleAlignment))
	// The project's connectors: listed for list_resources, and relayed to
	// for the chat's own Claude Code, which is given them as MCP servers.
	mux.HandleFunc("GET /v1/project/connectors", withProject(func(w http.ResponseWriter, r *http.Request) error {
		return s.listConnectorsFor(w, r, s.projectConnectorScope, true)
	}))
	mux.HandleFunc("GET /v1/self/connectors", withProject(s.leadConnectors))
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		mux.HandleFunc(method+" /v1/self/connectors/{name}/mcp", s.leadConnectorMCP(project))
	}
	mux.HandleFunc("GET /v1/project/notes", withProject(s.getNotes))
	mux.HandleFunc("POST /v1/project/notes", withProject(s.appendNote))
	mux.HandleFunc("POST /v1/project/notes/edit", withProject(s.editNote))
	mux.HandleFunc("POST /v1/project/notes/remove", withProject(s.removeNote))
	// The project's memory: everything the user's routes offer but tidying,
	// on the socket that says which project it is.
	for _, route := range memoryRoutes {
		if route.userOnly {
			continue
		}
		mux.HandleFunc(route.method+" /v1/project/memory"+route.path,
			withProject(s.memoryHandler(route.action, s.leadMemoryScope)))
	}
	// Skills: reading and adding them is the lead's; changing, deleting or
	// turning off one waits for the user's approval (leadskills.go).
	mux.HandleFunc("GET /v1/project/skills", withProject(s.listProjectSkills))
	mux.HandleFunc("POST /v1/project/skills", withProject(s.leadCreateSkill))
	mux.HandleFunc("GET /v1/project/skills/{name}", withProject(s.getSkill))
	mux.HandleFunc("PUT /v1/project/skills/{name}", withProject(s.leadEditSkill))
	mux.HandleFunc("DELETE /v1/project/skills/{name}", withProject(s.leadRemoveSkill))
	mux.HandleFunc("PUT /v1/project/skills/{name}/switch", withProject(s.leadSwitchSkill))
	// Scheduled tasks (schedules.go): the lead's schedules tool.
	s.scheduleRoutes("/v1/project", "lead", func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, withProject(fn))
	})
	mux.HandleFunc("POST /v1/project/schedules/nothing-to-report", withProject(s.nothingToReport))
	// The project's todo list (todos.go): the lead's todos tool.
	s.todoRoutes("/v1/project", true, func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, withProject(fn))
	})
	// Agent lifecycle hooks (hooks.go): the lead's hooks tool.
	s.hookRoutes("/v1/project", "lead", func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, withProject(fn))
	})
	mux.HandleFunc("GET /v1/project/questions", withProject(s.leadQuestions))
	mux.HandleFunc("POST /v1/project/questions/{id}/answer", withProject(s.leadAnswerQuestion))
	mux.HandleFunc("POST /v1/project/questions/{id}/escalate", withProject(s.showsRun(s.leadEscalateQuestion)))
	mux.HandleFunc("POST /v1/project/questions/{id}/fulfil", withProject(s.leadFulfilCredential))
	// The app's look, which its appearance tool changes when the user asks
	// (customization.go): the user's own, at the user's own paths.
	s.customizationRoutes(func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, withProject(fn))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_ = writeJSON(w, http.StatusForbidden, api.Error{Error: "a project's chat can only reach its own project"})
	})
	return traceAPI("lead", mux, false)
}

// leadAgent finds one agent of the lead's project, refusing the lead itself.
func (s *Server) leadAgent(r *http.Request) (state.Agent, error) {
	a, err := s.store.Agent(r.Context(), r.PathValue("project"), r.PathValue("agent"))
	if err != nil {
		return state.Agent{}, err
	}
	if a.IsLead() {
		return state.Agent{}, errNotAnAgent
	}
	return a, nil
}

// leadProject describes the project to its chat, which starts its tools from
// it and has no use for what projectInfo reads from the repository.
// leadPools lists the pools connected here, so create_agent can name them.
func (s *Server) leadPools(w http.ResponseWriter, r *http.Request) error { return s.listPools(w, r) }

func (s *Server) leadProject(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, s.projectSettings(r.Context(), p))
}

// leadSettings tells a project's chat what new agents start on, and which
// models and effort levels Claude Code last advertised for this account. Read
// only: a chat may choose settings for the agent it is about to make, not
// change what every other agent starts on.
//
// It exists so `agentbox mcp` can describe its own create_agent parameters
// with this account's real choices instead of a list AgentBox made up. Nothing
// here is new to the lead — it is Claude Code, running on that very account.
func (s *Server) leadSettings(w http.ResponseWriter, r *http.Request) error {
	out, err := s.currentSettings(r)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// leadCreateAgent makes an agent for a task the chat decided on, and gives it
// the task as its first message.
func (s *Server) leadCreateAgent(w http.ResponseWriter, r *http.Request) error {
	var req api.CreateAgentRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	req.Project = r.PathValue("project")
	req.LeadSession = sessionFrom(r)
	// A paired AgentBox that wrote last in this session chose its own
	// computer for the agents it makes (sharemachines.go).
	if peer := s.runsOnPeer(req.Project, req.LeadSession); peer != "" {
		body, _ := json.Marshal(req)
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		return s.leadCreateOnPeer(w, r, peer)
	}
	return s.createAgentFrom(w, r, req, true)
}

// leadAccounts answers GET /v1/project/accounts: this machine's Claude Code
// accounts, so a project's chat can spread its agents across them without
// ever seeing a token. Each account's limit reading is converted the same way
// GET /v1/limits converts one (toClaudeLimit, limits.go), so the two never
// disagree about what a reading means.
func (s *Server) leadAccounts(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	out, err := s.leadAccountRows(r.Context(), p)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// leadToolAccounts are the machine's Codex, OpenCode and Cursor accounts, for
// create_agent's codex_account, opencode_accounts and cursor_account.
func (s *Server) leadToolAccounts(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.store.Project(r.Context(), r.PathValue("project")); err != nil {
		return err
	}
	out := []api.ToolAccount{}
	for _, tool := range credentials.AccountTools {
		accounts, err := toolAccounts(s.manager(nil).Creds, tool)
		if err != nil {
			return err
		}
		out = append(out, accounts...)
	}
	return writeJSON(w, http.StatusOK, out)
}

// leadAccountRows are the Claude Code accounts a project may use, each with
// how many of its agents run on it and its latest limit reading.
func (s *Server) leadAccountRows(ctx context.Context, p state.Project) ([]api.LeadAccount, error) {
	project := p.Name
	m := s.manager(nil)
	accounts, err := m.Creds.ClaudeAccounts()
	if err != nil {
		return nil, err
	}
	// How many agents run on each account is worth knowing, not worth the
	// list: with Incus unreachable, the accounts are still the accounts.
	statuses, err := m.List(ctx, project)
	if err != nil {
		s.logf("counting %s's agents per Claude Code account: %v", project, err)
	}
	agentsOn := map[string]int{}
	for _, st := range statuses {
		if st.IsLead() || st.AI != "claude" || st.State != "running" {
			continue
		}
		agentsOn[st.ClaudeAccount]++
	}
	readings, err := s.store.ClaudeLimits(ctx)
	if err != nil {
		return nil, err
	}
	byAccount := make(map[string]state.ClaudeLimitReading, len(readings))
	for _, reading := range readings {
		byAccount[reading.Account] = reading
	}
	// A project's own account is stored as "" when it defers to the machine's
	// default, the same fallback ClaudeAccountOf already applies when an agent
	// is made, so this asks it rather than repeating the rule.
	projectAccount, err := m.Creds.ClaudeAccountOf(p.ClaudeAccount)
	if err != nil {
		projectAccount = ""
	}
	out := make([]api.LeadAccount, 0, len(accounts))
	for _, a := range accounts {
		// Only what the lead may hand out: an account it can't use is
		// text in its context for nothing.
		if len(p.ClaudeAccounts) > 0 && !slices.Contains(p.ClaudeAccounts, a.Name) {
			continue
		}
		row := api.LeadAccount{Name: a.Name, Default: a.Default, Project: a.Name == projectAccount, Agents: agentsOn[a.Name]}
		if reading, ok := byAccount[a.Name]; ok {
			if limit, ok := toClaudeLimit(reading, a.Default); ok {
				row.Limit = &limit
			}
		}
		out = append(out, row)
	}
	slices.SortStableFunc(out, func(a, b api.LeadAccount) int {
		switch {
		case a.Default && !b.Default:
			return -1
		case b.Default && !a.Default:
			return 1
		}
		return 0
	})
	return out, nil
}

// leadAgentChat is one agent's conversation, so the chat can read what it did.
func (s *Server) leadAgentChat(w http.ResponseWriter, r *http.Request) error {
	a, err := s.leadAgent(r)
	if errors.Is(err, state.ErrNotFound) {
		// A past agent's chat is still there to read.
		if past, perr := s.archivedFromPath(r); perr == nil {
			a, err = past.AsAgent(), nil
		}
	}
	if err != nil {
		return err
	}
	thread, err := s.chat.Thread(a)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, thread)
}

// leadTellAgent sends an agent a message: a new task, an answer, a correction.
func (s *Server) leadTellAgent(w http.ResponseWriter, r *http.Request) error {
	a, err := s.leadAgent(r)
	if err != nil {
		return err
	}
	var req api.ChatMessageRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	s.leadAsked(a)
	t, err := s.tellAgent(r.Context(), a, req.Text)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusAccepted, api.TellResult{ChatItem: t.item, Woke: t.woke})
}

func (s *Server) leadAgentDiff(w http.ResponseWriter, r *http.Request) error {
	a, err := s.leadAgent(r)
	if err != nil {
		return err
	}
	// ?path= narrows it to files or directories, so a chat looking at one
	// part of a large change needn't read all of it (D87).
	diff, err := s.manager(nil).Diff(a, prBase(s.cachedPR(r.Context(), a)), r.URL.Query().Get("stat") == "true", r.URL.Query()["path"]...)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.LeadAgentDiff{Diff: diff, Pool: onPool(a)})
}

// leadRunInAgent runs a command in one of the project's agents' machines, for
// the chat, and gives it back the tail of what it printed (D89).
func (s *Server) leadRunInAgent(w http.ResponseWriter, r *http.Request) error {
	a, err := s.leadAgent(r)
	if err != nil {
		return err
	}
	var req api.LeadRunRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	res, err := s.manager(nil).RunForLead(r.Context(), a, req.Command, time.Duration(req.Timeout)*time.Second)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.LeadRunResult{ExitCode: res.ExitCode, Output: res.Output, Bytes: res.Bytes, TimedOut: res.TimedOut})
}

// leadCopy copies a file or directory between two of the project's agents'
// machines, for the chat (D89).
func (s *Server) leadCopy(w http.ResponseWriter, r *http.Request) error {
	var req api.LeadCopyRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	project := r.PathValue("project")
	var ends [2]state.Agent
	for i, name := range []string{req.From, req.To} {
		if name == "" {
			return errors.New("name both agents: the one to copy from and the one to copy to")
		}
		a, err := s.store.Agent(r.Context(), project, name)
		if err != nil {
			return err
		}
		if a.IsLead() {
			return errNotAnAgent
		}
		ends[i] = a
	}
	n, err := s.manager(nil).CopyForLead(r.Context(), ends[0], req.Path, ends[1], req.Into, time.Duration(req.Timeout)*time.Second)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.LeadCopyResult{Bytes: n})
}

// leadCopyFromHost copies a file or directory out of one of the user's
// projects' repositories into one of this project's agents' machines, for a
// chat that was pointed at another project with an @mention.
func (s *Server) leadCopyFromHost(w http.ResponseWriter, r *http.Request) error {
	var req api.LeadHostCopyRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.To == "" {
		return errors.New("name the agent to copy to")
	}
	a, err := s.store.Agent(r.Context(), r.PathValue("project"), req.To)
	if err != nil {
		return err
	}
	if a.IsLead() {
		return errNotAnAgent
	}
	projects, err := s.store.Projects(r.Context())
	if err != nil {
		return err
	}
	roots := make([]string, len(projects))
	for i, p := range projects {
		roots[i] = p.Root
	}
	n, err := s.manager(nil).CopyHostForLead(r.Context(), roots, req.Path, a, req.Into, time.Duration(req.Timeout)*time.Second)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.LeadCopyResult{Bytes: n})
}

// leadRetire is retire for a session's lead: the agents it names that another
// session made are retired directly like its own, and one that names none
// retires only its own and nobody's.
//
// A lead's tools run without asking (agent.leadSettings), so a forced destroy
// that would lose an agent's uncommitted work waits here for the user's
// approval, on a card in the lead's chat, like the other lead actions that
// take something away (leadskills.go). Everything else a retire does keeps
// the work, on the agent's branch or in its worktree.
func (s *Server) leadRetire(w http.ResponseWriter, r *http.Request) error {
	var req api.RetireRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	session := sessionFrom(r)
	if session != "" {
		agents, err := s.store.Agents(r.Context(), r.PathValue("project"))
		if err != nil {
			return err
		}
		named := req.Agents
		req.Agents = nil
		for _, a := range agents {
			if a.IsLead() || (len(named) > 0 && !slices.Contains(named, a.Name)) {
				continue
			}
			if len(named) == 0 {
				if owner := a.Session(); owner == "" || owner == session {
					req.Agents = append(req.Agents, a.Name)
				}
				continue
			}
			req.Agents = append(req.Agents, a.Name)
		}
		switch {
		case len(req.Agents) > 0:
		case len(named) > 0:
			req.Agents = named // names nobody has: retire says so
		default:
			// Nothing idle of its own to retire.
			return writeJSON(w, http.StatusOK, api.RetireResult{
				How: cmp.Or(req.How, api.RetireStop), DryRun: req.DryRun,
				Retired: []api.RetiredAgent{}, Skipped: []api.RetiredAgent{},
			})
		}
	}
	if req.How == api.RetireDestroy && req.Force && !req.DryRun {
		if err := s.approveLosingWork(r.Context(), r.PathValue("project"), req.Agents); err != nil {
			return err
		}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	return s.retire(w, r)
}

// approveLosingWork asks the user before a lead destroys agents with
// uncommitted work, those of names or, with none, any of the project's: nil
// when none has any or the user approves, errRefused when they don't.
func (s *Server) approveLosingWork(ctx context.Context, project string, names []string) error {
	agents, err := s.store.Agents(ctx, project)
	if err != nil {
		return err
	}
	var lose []string
	for _, a := range agents {
		if a.IsLead() || (len(names) > 0 && !slices.Contains(names, a.Name)) {
			continue
		}
		if changesOf(a).Dirty {
			lose = append(lose, a.Name)
		}
	}
	if len(lose) == 0 {
		return nil
	}
	return s.askApproval(ctx, project, api.ChatPermission{
		Approval: "agent",
		Title:    "Destroy " + strings.Join(lose, ", ") + " and the uncommitted work in it",
		Detail: "The lead asked to destroy it with force. What is committed stays on its branch; " +
			"what isn't committed is lost with its worktree. Refuse, and it is left as it is.",
	})
}
