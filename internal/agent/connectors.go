package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"agentbox/internal/connectors"
	"agentbox/internal/state"
)

// Connectors are remote MCP servers the daemon signs in to and relays to
// (internal/connectors). Inside the agent each is one more MCP server in every
// AI tool's configuration, `agentbox connector mcp <name>`, which holds no
// token: the configuration is all an agent gets of it.

// connectorNames are the enabled connectors an agent is given, by name: its
// project's (the AgentBox-wide ones among them) that its limit lets through,
// and its own. A lead is given its
// project's, relayed through its own socket rather than a machine's
// (leadMCPServers).
func (m *Manager) connectorNames(ctx context.Context, a state.Agent) ([]string, error) {
	var found []state.Connector
	var err error
	if a.IsLead() {
		found, err = m.Store.ProjectConnectors(ctx, a.Project)
	} else {
		found, err = m.Store.AgentConnectors(ctx, a.Project, a.Name)
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, c := range found {
		if c.Enabled {
			names = append(names, c.Name)
		}
	}
	return names, nil
}

// CheckConnectorLimit refuses a limit (CreateOptions.Connectors) that names a
// connector the project doesn't have, of its own or AgentBox-wide, which is a typo far more often than a
// connector somebody means to add later.
func (m *Manager) CheckConnectorLimit(ctx context.Context, project string, names []string) error {
	if names == nil {
		return nil
	}
	found, err := m.Store.ProjectConnectors(ctx, project)
	if err != nil {
		return err
	}
	var have, unknown []string
	for _, c := range found {
		have = append(have, c.Name)
	}
	for _, name := range names {
		if !slices.Contains(have, name) {
			unknown = append(unknown, fmt.Sprintf("%q", name))
		}
	}
	switch {
	case len(unknown) == 0:
		return nil
	case len(have) == 0:
		return fmt.Errorf("%s has no connectors, so it has no %s to give an agent: leave connectors out", project, strings.Join(unknown, ", "))
	}
	return fmt.Errorf("%s has no connector %s: its connectors are %s", project, strings.Join(unknown, ", "), strings.Join(have, ", "))
}

// GrantConnector gives an agent one of its project's connectors that its
// limit left out, and rewrites its MCP servers when it is running (which is
// slow: a few incus calls), saying whether that changed what its AI tool
// reads (SyncConnectors). An agent with no limit, or one that already has it,
// is left as it is.
func (m *Manager) GrantConnector(ctx context.Context, a state.Agent, name string) (bool, error) {
	if a.GetsConnector(name) {
		return false, nil
	}
	if err := m.Store.SetAgentConnectors(ctx, a.Project, a.Name, append(slices.Clone(a.Connectors), name)); err != nil {
		return false, err
	}
	// Given either way: a machine that isn't running gets it when it is next
	// set up.
	changed, err := m.SyncConnectors(ctx, a.Project, a.Name)
	if err != nil {
		m.logf("%v", err)
	}
	return len(changed) > 0, nil
}

// SyncConnectors rewrites the MCP servers of every running agent a change to
// connectors reaches — all of a project's, and its chat's, when agent is "",
// one otherwise — so that the next session of its AI tool has them. A session already running
// keeps what it started with, as every AI tool reads its MCP servers when it
// starts; Claude Code's /mcp reconnects them.
//
// changed names the agents, the lead among them, whose AI tool now reads MCP
// servers other than it did: only their chats need restarting
// (chat.Manager.ToolsChanged). A rewrite that leaves them as they were, as one
// after a token refresh or a sign-in does, names none.
func (m *Manager) SyncConnectors(ctx context.Context, project, agent string) (changed []string, err error) {
	var agents []state.Agent
	if agent == "" {
		all, err := m.Store.Agents(ctx, project)
		if err != nil {
			return nil, err
		}
		agents = all
	} else {
		a, err := m.Store.Agent(ctx, project, agent)
		if err != nil {
			return nil, err
		}
		agents = []state.Agent{a}
	}
	var failed []string
	for _, a := range agents {
		if agent == "" && a.IsLead() {
			lead, err := m.syncLeadConnectors(ctx, a)
			if err != nil {
				failed = append(failed, fmt.Sprintf("%s's chat (%v)", a.Ref(), err))
			}
			if lead != "" {
				changed = append(changed, lead)
			}
			continue
		}
		if a.IsLead() || a.Status != state.AgentReady {
			continue // one being made gets them from configure
		}
		if inst, err := m.Runtime.Instance(ctx, a.Instance); err != nil || inst.Status != "Running" {
			continue
		}
		rewrote, err := m.syncConnectors(ctx, a)
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", a.Ref(), err))
		}
		if rewrote {
			changed = append(changed, a.Name)
		}
	}
	if len(failed) > 0 {
		return changed, fmt.Errorf("couldn't give the connectors to %s: they get them when they are next set up", strings.Join(failed, ", "))
	}
	return changed, nil
}

// syncConnectors writes one agent's MCP servers into all six AI tools'
// configuration: Codex's, OpenCode's, Cursor's, Gemini CLI's and Copilot's whole, as PrepareChatModel does, and
// Claude Code's mcpServers merged into the ~/.claude.json it keeps its own
// state in. It says whether the MCP servers of the agent's own AI tool, the
// one its chat runs, are other than they were, comparing that tool's file
// before and after (sameMCPServers). A failure partway counts as a change.
func (m *Manager) syncConnectors(ctx context.Context, a state.Agent) (bool, error) {
	home := "/home/" + m.User.Name
	file, known := toolMCPFiles[a.AI]
	var was []byte
	if known {
		was = m.readAgentFile(ctx, a, home+"/"+file)
	}
	window, err := m.agentCompactWindow(ctx, a)
	if err != nil {
		return true, err
	}
	if err := m.prepareAgentCodexSettings(ctx, a, window); err != nil {
		return true, err
	}
	if err := m.prepareAgentOpenCodeSettings(ctx, a); err != nil {
		return true, err
	}
	if err := m.prepareAgentCursorSettings(ctx, a); err != nil {
		return true, err
	}
	if err := m.prepareAgentGeminiSettings(ctx, a); err != nil {
		return true, err
	}
	if err := m.prepareAgentCopilotSettings(ctx, a); err != nil {
		return true, err
	}
	names, err := m.connectorNames(ctx, a)
	if err != nil {
		return true, err
	}
	path := home + "/.claude.json"
	existing := was // Claude Code's, read already
	if a.AI != "claude" {
		existing = m.readAgentFile(ctx, a, path)
	}
	merged, err := withMCPServers(existing, claudeMCPServers(agentMCPServers(home, names)))
	if err != nil {
		return true, err
	}
	if err := m.Runtime.WriteFile(ctx, a.Instance, path, merged, m.User.UID, m.User.GID, 0o600); err != nil {
		return true, err
	}
	if !known {
		return true, nil
	}
	now := merged
	if a.AI != "claude" {
		now = m.readAgentFile(ctx, a, home+"/"+file)
	}
	return !sameMCPServers(a.AI, was, now), nil
}

// readAgentFile is a file of the agent's user inside its machine, or nothing
// when it can't be read (a machine with no such file yet among them).
func (m *Manager) readAgentFile(ctx context.Context, a state.Agent, path string) []byte {
	var out bytes.Buffer
	_ = m.Runtime.UserExec(ctx, a.Instance, m.User.Name, "cat "+shellQuote(path)+" 2>/dev/null", nil, &out, io.Discard)
	return out.Bytes()
}

// toolMCPFiles is the file each AI tool reads its MCP servers from, under its
// user's home.
var toolMCPFiles = map[string]string{
	"claude":   ".claude.json",
	"codex":    ".codex/config.toml",
	"opencode": ".config/opencode/opencode.json",
	"cursor":   cursorMCPFile,
	"gemini":   geminiSettingsFile,
	"copilot":  copilotMCPFile,
}

// sameMCPServers says whether two versions of an AI tool's configuration file
// give it the same MCP servers, whatever else in it differs: Claude Code keeps
// its own state in ~/.claude.json, and Codex may add to its config.toml. A
// file that can't be read gives none, so one that appears counts as a change.
func sameMCPServers(ai string, was, now []byte) bool {
	if ai == "codex" {
		return codexMCPTables(was) == codexMCPTables(now)
	}
	key := "mcpServers"
	if ai == "opencode" {
		key = "mcp"
	}
	of := func(b []byte) any {
		var config map[string]json.RawMessage
		var servers any
		if json.Unmarshal(connectors.StripJSONC(b), &config) == nil {
			_ = json.Unmarshal(config[key], &servers)
		}
		// OpenCode 2 nests its servers under "mcp.servers"; OpenCode 1 keeps
		// them directly under "mcp". Comparing the two shapes by the servers
		// inside them keeps a version switch from reading as a server change.
		if ai == "opencode" {
			if outer, ok := servers.(map[string]any); ok {
				if inner, ok := outer["servers"].(map[string]any); ok {
					servers = inner
				}
			}
		}
		return servers
	}
	return reflect.DeepEqual(of(was), of(now))
}

// codexMCPTables is the [mcp_servers.*] tables of a Codex config.toml, as
// written (mcpServer.codex), in their order.
func codexMCPTables(b []byte) string {
	var out strings.Builder
	in := false
	for line := range strings.Lines(string(b)) {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "[") {
			in = isMCPServersHeader(t)
		}
		if in && strings.TrimSpace(line) != "" {
			out.WriteString(line)
		}
	}
	return out.String()
}

// withMCPServers replaces the mcpServers of a ~/.claude.json and leaves every
// other key as it was. A file that isn't a JSON object is refused rather than
// overwritten: it holds Claude Code's own state.
func withMCPServers(existing []byte, servers map[string]any) ([]byte, error) {
	config := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(existing)) > 0 {
		if err := json.Unmarshal(existing, &config); err != nil {
			return nil, errors.New("~/.claude.json isn't a JSON object, and is left as it is")
		}
	}
	raw, err := json.Marshal(servers)
	if err != nil {
		return nil, err
	}
	config["mcpServers"] = raw
	return json.Marshal(config)
}

// leadMCPServers is the lead's Claude Code's mcpServers: AgentBox's own tools,
// and each of its project's enabled connectors. The lead runs on the host, but
// a connector reaches it the way it reaches an agent: the same relay,
// `agentbox connector mcp <name>`, pointed at the lead's socket instead of an
// agent's, which relays its project's connectors and holds no token either.
// env is added to the environment of AgentBox's own.
func (m *Manager) leadMCPServers(socket string, connectors []string, env map[string]string) map[string]any {
	own := m.leadServerEnv(map[string]string{"AGENTBOX_SOCKET": socket, "AGENTBOX_NO_AUTOSTART": "1"})
	maps.Copy(own, env)
	servers := map[string]any{
		"agentbox": map[string]any{
			"type": "stdio", "command": m.Binary, "args": []string{"mcp"},
			"env": own,
		},
	}
	for _, name := range connectors {
		servers[name] = map[string]any{
			"type": "stdio", "command": m.Binary, "args": []string{"connector", "mcp", name},
			"env": m.leadServerEnv(map[string]string{"AGENTBOX_IN_AGENT_SOCKET": socket}),
		}
	}
	return servers
}

// leadServerEnv is env, for one of a lead's MCP servers, with what an
// AgentBox server's daemon adds (frontEndEnv).
func (m *Manager) leadServerEnv(env map[string]string) map[string]string {
	if m.PoolOnly != "" {
		env["AGENTBOX_FRONT_END"] = "host"
	}
	return env
}

// syncLeadConnectors rewrites one of a project's chat sessions' MCP servers
// after a change to its project's connectors, in the file of every AI tool
// its HOME holds one for (leadToolFiles writes them all, whichever tool runs,
// so a switch finds them), leaving the rest of each as it was: Claude Code's
// own state in ~/.claude.json, a Gemini CLI lead's sign-in, a model chosen.
// A project never chatted with has no lead and nothing to rewrite:
// configureLead gives the chat its connectors when it is made. It says the
// lead's name when any file's MCP servers changed, and nothing otherwise, even
// when another file failed (one failing doesn't stop the others).
func (m *Manager) syncLeadConnectors(ctx context.Context, a state.Agent) (changed string, err error) {
	socket := m.LeadSocket(a)
	if socket == "" || m.Binary == "" {
		return "", nil
	}
	// Not while its brief is written, which has to agree on the tools
	// (leadquiet.go).
	unlock, err := lockLead(ctx, m.Paths.Worktree(a.Project, a.Name))
	if err != nil {
		return "", err
	}
	defer unlock()
	names, err := m.connectorNames(ctx, a)
	if err != nil {
		return "", err
	}
	home := m.leadHome(a)
	quiet := m.leadQuiet(a)
	if quiet {
		// Before the servers, as configureLead does: ReadyLead looks for it.
		if err := markQuiet(home, true); err != nil {
			return "", err
		}
	}
	servers := m.leadMCPServers(socket, names, quietEnv(quiet))
	version, err := m.openCodeVersion(ctx)
	if err != nil {
		return "", err
	}
	fresh, _, err := m.leadToolFiles(home, a.Worktree, "", servers, version)
	if err != nil {
		return "", err
	}
	moved := false
	var errs []error
	for _, ai := range slices.Sorted(maps.Keys(toolMCPFiles)) {
		rel := toolMCPFiles[ai]
		path := filepath.Join(home, rel)
		existing, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		var merged []byte
		switch ai {
		case "claude":
			merged, err = withMCPServers(existing, servers)
		case "codex":
			merged = withCodexMCPTables(existing, fresh[rel])
		default:
			merged, err = withJSONKey(existing, fresh[rel], mcpKey(ai))
		}
		if err == nil && !sameMCPServers(ai, existing, merged) {
			if err = writePrivate(home, rel, merged); err == nil {
				moved = true
			}
		}
		if err != nil {
			// The files rewritten before it still changed: the lead's
			// name goes with the error, for its chat to reload them.
			errs = append(errs, fmt.Errorf("%s: %w", rel, err))
		}
	}
	if moved {
		changed = a.Name
	}
	return changed, errors.Join(errs...)
}

// mcpKey is the top-level key of a tool's JSON file that holds its MCP servers.
func mcpKey(ai string) string {
	if ai == "opencode" {
		return "mcp"
	}
	return "mcpServers"
}

// withJSONKey sets one top-level key of a JSON file to its value in fresh and
// leaves every other key as it was. The file may have comments and trailing
// commas, which Gemini CLI and OpenCode accept (the comments don't survive the
// rewrite; the settings do). An empty file is replaced by fresh; one that isn't
// a JSON object, even so, is refused rather than overwritten: it holds the
// user's own settings.
func withJSONKey(existing, fresh []byte, key string) ([]byte, error) {
	var want map[string]json.RawMessage
	if err := json.Unmarshal(fresh, &want); err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(existing)) == 0 {
		return fresh, nil
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(connectors.StripJSONC(existing), &config); err != nil || config == nil {
		return nil, fmt.Errorf("not a JSON object, so left as it is: %v", cmp.Or(err, errors.New("null")))
	}
	config[key] = want[key]
	return json.Marshal(config)
}

// isMCPServersHeader says whether a TOML table header line, like
// [mcp_servers.agentbox], [ mcp_servers . agentbox ] or ["mcp_servers".x],
// opens a table under mcp_servers: TOML allows space around a header's keys
// and quotes on each.
func isMCPServersHeader(t string) bool {
	t = strings.TrimLeft(t, "[")
	t = strings.TrimLeft(t, " \t")
	var first string
	switch {
	case strings.HasPrefix(t, `"`), strings.HasPrefix(t, "'"):
		q := t[:1]
		end := strings.Index(t[1:], q)
		if end < 0 {
			return false
		}
		first = t[1 : 1+end]
	default:
		end := strings.IndexAny(t, ". \t]")
		if end < 0 {
			return false
		}
		first = t[:end]
	}
	return first == "mcp_servers"
}

// withCodexMCPTables replaces the [mcp_servers.*] tables of a Codex
// config.toml with those of fresh, leaving the rest (its trusted projects, the
// model) as it was.
func withCodexMCPTables(existing, fresh []byte) []byte {
	var keep, tables strings.Builder
	split := func(b []byte, mcp *strings.Builder, other *strings.Builder) {
		in := false
		for line := range strings.Lines(string(b)) {
			if t := strings.TrimSpace(line); strings.HasPrefix(t, "[") {
				in = isMCPServersHeader(t)
			}
			if in {
				mcp.WriteString(line)
			} else if other != nil {
				other.WriteString(line)
			}
		}
	}
	split(existing, &strings.Builder{}, &keep)
	split(fresh, &tables, nil)
	out := strings.TrimRight(keep.String(), "\n")
	if out != "" {
		out += "\n\n"
	}
	return []byte(out + strings.TrimLeft(tables.String(), "\n"))
}
