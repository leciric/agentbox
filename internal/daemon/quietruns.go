package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A scheduled run that may end without a word (chat/quietrun.go) isn't one
// that had nothing to report once it changed something. So any request a lead
// makes that could shows its run, at once, whatever the lead then says:
//
//   - on its own socket, where every route is registered through one function
//     (leadRoutes), anything but a GET, except quietRoutes;
//   - to a connector, relayed through that socket, a call of any tool the
//     connector doesn't say only reads (connectorChanges);
//   - with the agentbox command in its shell, which reaches the user's socket
//     and says which lead it runs for (api.LeadHeader), anything but a GET,
//     except quietShellRoutes.
//
// What a request is refused for makes no difference: the lead tried. The chat
// sees to what never comes here: files it edits, MCP servers of its own, work
// it leaves running. Its other shell commands (git push, gh) can't be told
// from reading, and are left to the lead's word (quietLine).

// quietRoutes are the lead's routes that don't read and yet leave a quiet run
// quiet, each with why. TestEveryLeadRouteShowsItsRun walks them all.
var quietRoutes = map[string]string{
	"POST /v1/project/schedules/nothing-to-report": "how a run ends quietly",
	"POST /v1/project/chat/say":                    "the chat shows the run itself (chat.SayToUser)",
	"DELETE /v1/self/connectors/{name}/mcp":        "an MCP session closed, not a tool called",
	"POST /v1/project/memory/search":               "reads",
	"POST /v1/project/memory/context":              "reads",
	"POST /v1/project/memory/events":               "the project's memory",
	"POST /v1/project/memory/memories":             "the project's memory",
	"PATCH /v1/project/memory/working":             "the project's memory",
	"POST /v1/project/memory/artifacts":            "the project's memory",
	"POST /v1/project/memory/reports":              "the project's memory",
	"POST /v1/project/memory/resolve":              "the project's memory",
	"POST /v1/project/memory/feedback":             "the project's memory",
}

// judgedRoutes are the ones where it depends on the request.
var judgedRoutes = map[string]func(s *Server, r *http.Request) bool{
	"POST /v1/self/connectors/{name}/mcp": (*Server).connectorChanges,
}

// leadChanges says whether r, which the lead's route pattern takes, is one
// that shows the run it is made in.
func (s *Server) leadChanges(pattern string, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return false
	}
	if _, quiet := quietRoutes[pattern]; quiet {
		return false
	}
	if judge := judgedRoutes[pattern]; judge != nil {
		return judge(s, r)
	}
	return true
}

// readingMCP are the MCP requests that call no tool. Any method that isn't
// here, a new one say, is taken to change something.
var readingMCP = map[string]bool{
	"initialize": true, "ping": true, "tools/list": true, "resources/list": true, "resources/templates/list": true,
	"resources/read": true, "resources/subscribe": true, "resources/unsubscribe": true, "prompts/list": true,
	"prompts/get": true, "completion/complete": true, "logging/setLevel": true,
}

// connectorChanges says whether a message to one of the lead's connectors may
// change something: a call of a tool the connector doesn't mark as reading
// only. It asks the connector for its tools, so only while a run is held.
func (s *Server) connectorChanges(r *http.Request) bool {
	project := r.PathValue("project")
	if !s.chat.RunHeld(project + "/" + state.LeadSessionName(r.PathValue("session"))) {
		return false // nothing to show
	}
	body, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return true
	}
	type message struct {
		Method string
		Params struct{ Name string }
	}
	var batch []message
	if json.Unmarshal(body, &batch) != nil {
		var one message
		if json.Unmarshal(body, &one) != nil {
			return true
		}
		batch = []message{one}
	}
	for _, m := range batch {
		switch {
		case m.Method == "" || strings.HasPrefix(m.Method, "notifications/") || readingMCP[m.Method]:
			// "" is an answer to something the connector asked.
		case m.Method == "tools/call" && s.connectorToolReads(r, project, m.Params.Name):
		default:
			return true
		}
	}
	return false
}

// connectorReads is which of a connector's tools say they only read, and when
// it was asked.
type connectorReads struct {
	at    time.Time
	tools map[string]bool
}

const connectorReadsFor = 10 * time.Minute

// connectorToolReads says whether a connector of project's marks tool as one
// that only reads (MCP's readOnlyHint). One that can't be asked doesn't.
func (s *Server) connectorToolReads(r *http.Request, project, tool string) bool {
	c, err := s.store.ProjectConnector(r.Context(), project, r.PathValue("name"))
	if err != nil || !c.Enabled {
		return false
	}
	key := strings.Join([]string{c.Project, c.Agent, c.Name, c.URL}, "\x00")
	if known, ok := s.connectorHints.Load(key); ok {
		if h := known.(connectorReads); time.Since(h.at) < connectorReadsFor {
			return h.tools[tool]
		}
	}
	h := connectorReads{at: time.Now(), tools: map[string]bool{}}
	ctx, cancel := context.WithTimeout(r.Context(), connectorToolsTimeout)
	defer cancel()
	found, err := s.connectors.Tools(ctx, c, "")
	if err != nil {
		s.logf("asking connector %s which of its tools only read: %v", c.Name, err)
		return false
	}
	for _, t := range found {
		h.tools[t.Name] = t.Annotations != nil && t.Annotations.ReadOnlyHint
	}
	s.connectorHints.Store(key, h)
	return h.tools[tool]
}

// quietShellRoutes are quietRoutes for the user's API, which the agentbox
// command in a lead's shell uses.
var quietShellRoutes = func() map[string]bool {
	out := map[string]bool{}
	for pattern := range quietRoutes {
		if method, path, _ := strings.Cut(pattern, " /v1/project/memory/"); path != "" {
			out[method+" /v1/projects/{project}/memory/"+path] = true
		}
	}
	return out
}()

// shellShowsRun shows the run of the lead whose shell a request on the user's
// socket comes from, when it may change something.
func (s *Server) shellShowsRun(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lead := r.Header.Get(api.LeadHeader); lead != "" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if _, pattern := mux.Handler(r); !quietShellRoutes[pattern] {
				s.chat.ShowRun(lead)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// leadMCPServers are the names of the MCP servers a lead's AI tool reaches
// through AgentBox, whose calls are judged here: its own tools' and its
// project's connectors.
func (s *Server) leadMCPServers(a state.Agent) []string {
	names := []string{"agentbox"}
	list, err := s.store.ProjectConnectors(s.background(), a.Project)
	if err != nil {
		s.logf("listing %s's connectors: %v", a.Project, err)
	}
	for _, c := range list {
		names = append(names, c.Name)
	}
	return names
}

// nothingToReport is a lead saying the scheduled run it is doing has nothing
// for the user (its schedules tool).
func (s *Server) nothingToReport(w http.ResponseWriter, r *http.Request) error {
	lead, err := s.leadFromPath(r)
	if err != nil {
		return err
	}
	if err := s.chat.NothingToReport(lead); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
