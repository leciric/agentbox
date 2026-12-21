package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentbox/internal/cursor"
	"agentbox/internal/image"
	"agentbox/internal/opencode"
	"agentbox/internal/state"
)

// A lead's AI tool and account are chosen in its chat's composer, the way a
// model is: Claude Code by default, or Codex, OpenCode or Cursor, each on the
// login AgentBox has for agents. The choice is the chat's own (state.Chat's
// Tool, NextTool and Account), kept beside its conversation, so it reaches the
// Home chat too, which has no agents row; the project's settings stay what new
// agents and a reset chat start from.
//
// The chat decides when a chosen tool takes over (chat.Manager.SetRunner): a
// tool's session can't be resumed by another, so the switch rolls the session
// at the next message. What this file does is run whichever tool is in
// effect: install it on the host the first time, as Claude Code is
// (hosttools.go), give it AgentBox's login and the lead's brief and MCP
// servers in the lead's private HOME, and start its ACP adapter.

// LeadTools are the AI tools a lead can run, in the order the composer offers
// them.
var LeadTools = []string{"claude", "codex", "opencode", "cursor", "gemini", "copilot"}

// leadNPMTools are the npm packages a Codex, OpenCode, Gemini CLI or Copilot lead runs, installed in
// AgentBox's tools directory, and the command each puts in node_modules/.bin.
// The versions are the base image's (tools.txt), so a lead and an agent on the
// same tool run the same one. OpenCode is mise's native package in an agent;
// on the host it is npm's opencode-ai, whose postinstall fetches the binary,
// which plain npm runs.
var leadNPMTools = map[string]npmTool{
	"codex":    {strings.TrimPrefix(image.Pin("npm:@agentclientprotocol/codex-acp"), "npm:"), "codex-acp"},
	"opencode": {"opencode-ai@" + pinnedVersion(image.Pin("opencode")), "opencode"},
	"gemini":   {strings.TrimPrefix(image.Pin("npm:@google/gemini-cli"), "npm:"), "gemini"},
	// Copilot's command is its platform package's binary, not the loader
	// that would wait on it (copilotNativeBin).
	"copilot": {strings.TrimPrefix(copilotPin, "npm:"), copilotNativeBin()},
}

// npmTool is an npm package at its pinned version (name@version), and the
// command it installs (npmBin).
type npmTool struct{ pkg, bin string }

// openCodeNPMTool is the npm package OpenCode installs from at version: 1's is
// leadNPMTools', 2's its platform package at image.OpenCode2Version.
func openCodeNPMTool(version opencode.Release) (npmTool, error) {
	if version != opencode.V2 {
		return leadNPMTools["opencode"], nil
	}
	pkg, err := opencode.Package2()
	if err != nil {
		return npmTool{}, err
	}
	return npmTool{pkg + "@" + image.OpenCode2Version, pkg + "/bin/opencode"}, nil
}

// leadNPMTool is the npm package a lead on tool installs: OpenCode's the
// installation's version of it (openCodeNPMTool), the others' leadNPMTools'.
func (m *Manager) leadNPMTool(ctx context.Context, tool string) (npmTool, error) {
	if tool == "opencode" {
		version, err := m.openCodeVersion(ctx)
		if err != nil {
			return npmTool{}, err
		}
		return openCodeNPMTool(version)
	}
	t, ok := leadNPMTools[tool]
	if !ok {
		return npmTool{}, fmt.Errorf("no npm package installs %s", tool)
	}
	return t, nil
}

// LeadChoice is what a lead's composer chose: the tool in effect, the one
// chosen for the next message ("" for none), the Claude Code account (""
// for the project's), and the Codex, Cursor, Gemini CLI and Copilot accounts (tool →
// account).
type LeadChoice struct {
	Tool, NextTool, Account string
	ToolAccounts            state.AccountMap
}

// LeadChoice reads a lead's choice from its chat. A chat never switched runs
// the installation's default tool until it first runs, and keeps it then
// (chatTool).
func (m *Manager) LeadChoice(ctx context.Context, project string) (LeadChoice, error) {
	c, err := m.Store.Chat(ctx, project, state.LeadName)
	if err != nil {
		return LeadChoice{Tool: "claude"}, err
	}
	return LeadChoice{Tool: m.chatTool(ctx, c), NextTool: c.NextTool, Account: c.Account, ToolAccounts: c.ToolAccounts}, nil
}

// LeadChoiceOf reads the choice of one chat session's composer. A session
// whose composer never chose runs what the project's first session's chose,
// so a new session starts on the tool and account the project's chat was on.
func (m *Manager) LeadChoiceOf(ctx context.Context, a state.Agent) (LeadChoice, error) {
	c, err := m.Store.Chat(ctx, a.Project, a.Name)
	if err != nil {
		return LeadChoice{Tool: "claude"}, err
	}
	if c.Tool == "" && a.Name != state.LeadName {
		return m.LeadChoice(ctx, a.Project)
	}
	return LeadChoice{Tool: m.chatTool(ctx, c), NextTool: c.NextTool, Account: c.Account, ToolAccounts: c.ToolAccounts}, nil
}

// LeadToolLogin says why a lead can't run tool: nil when AgentBox has a login
// for it, and the same refusal an agent asking for it gets otherwise.
func (m *Manager) LeadToolLogin(p state.Project, tool string) error {
	if !slices.Contains(LeadTools, tool) {
		return fmt.Errorf("a project's chat can't run %q: use claude, codex, opencode, cursor, gemini or copilot", tool)
	}
	_, err := m.CheckLogin(tool, p, Logins{})
	return err
}

// LeadToolInstalled reports whether the host already has what a lead on tool
// runs, so the composer can say that the first message installs it.
func (m *Manager) LeadToolInstalled(ctx context.Context, tool string) bool {
	switch tool {
	case "claude":
		// Where hostTools looks: AgentBox's own copies, else the PATH's.
		return (usable(m.adapterPath()) || pathAdapter() != "") && (usable(m.claudePath()) || onPath(ChatTool) != "")
	case "cursor":
		return m.cursorSDKVersion() == cursor.SDKVersion()
	}
	t, err := m.leadNPMTool(ctx, tool)
	if err != nil {
		return false
	}
	pkg := m.leadNPMPackage(ctx, t.pkg)
	return usable(m.npmBin(t.bin)) && m.npmVersion(pkg) == pinnedVersion(pkg) || pinnedOnPath(pkg, t.bin) != ""
}

// leadAccount is the Claude Code account a lead on tool runs on: the one its
// chat chose, while the project may still use it, else the project's. Other
// tools have one login each and no account to name.
func (m *Manager) leadAccount(p state.Project, choice LeadChoice) (string, error) {
	if choice.Tool != "claude" {
		return "", m.LeadToolLogin(p, choice.Tool)
	}
	if choice.Account != "" {
		account, err := m.ClaudeAccountFor(p, choice.Account)
		if err == nil {
			return account, nil
		}
		// Removed, or taken off the project's list since: the project's own
		// account rather than no chat. The composer shows which it runs on.
		m.logf("The %s chat's chosen Claude Code account: %v; using the project's", p.Name, err)
	}
	return m.ClaudeAccountFor(p, "")
}

// LeadAccountFor is the Claude Code account a lead runs on with the tool a
// names (leadAccount), "" for another tool.
func (m *Manager) LeadAccountFor(ctx context.Context, a state.Agent) (string, error) {
	p := homeProject
	if !a.IsHome() {
		var err error
		if p, err = m.Store.Project(ctx, a.Project); err != nil {
			return "", err
		}
	}
	choice, err := m.LeadChoiceOf(ctx, a)
	if err != nil {
		return "", err
	}
	choice.Tool = a.AI
	return m.leadAccount(p, choice)
}

// npmBin is a command an npm package installed in AgentBox's tools directory:
// a name under node_modules/.bin, or a path under node_modules when the
// package declares no bin entry (OpenCode 2's platform package).
func (m *Manager) npmBin(bin string) string { return npmBinIn(m.toolsPrefix().nodeModules(), bin) }

// npmBinIn is npmBin in the node_modules given.
func npmBinIn(nodeModules, bin string) string {
	if strings.Contains(bin, "/") {
		return filepath.Join(nodeModules, filepath.FromSlash(bin))
	}
	return filepath.Join(nodeModules, ".bin", bin)
}

// npmVersion is the version of an npm package (name@version) installed in
// AgentBox's tools directory, or "" when there is none.
func (m *Manager) npmVersion(pkg string) string {
	name := pkg[:strings.LastIndex(pkg, "@")]
	raw, err := os.ReadFile(filepath.Join(m.toolsHome(), "node_modules", name, "package.json"))
	if err != nil {
		return ""
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return ""
	}
	return manifest.Version
}

// ensureNPMTool installs t, the npm package of a lead's Codex, OpenCode or
// Gemini CLI (tool), in AgentBox's tools directory the first time, and again
// when the version agents run moves (leadNPMPackage: the pin, or the newer one
// "Keep Codex up to date" recorded), and returns its command and the
// directory node is in. When moving it on fails, a working copy at the pin or
// past it is kept, as the Claude Code adapter's is (ensureAdapter).
func (m *Manager) ensureNPMTool(ctx context.Context, tool string, t npmTool, status func(string)) (path, nodeBin string, err error) {
	pkg, bin := m.leadNPMPackage(ctx, t.pkg), t.bin
	nodeBin, err = m.ensureNode(ctx, status)
	if err != nil {
		return "", "", err
	}
	own := m.npmBin(bin)
	installed := m.npmVersion(pkg)
	fresh := false
	if usable(own) && installed == pinnedVersion(pkg) {
		broken := m.toolsPrefix().problem()
		if broken == nil {
			return own, nodeBin, nil
		}
		// An install from before npmPrefix that never fully reached the disk.
		m.logf("%s's install is broken, installing it again: %v", ChatAdapters[tool].Tool, broken)
		fresh = true
	}
	// The machine's own, at the pinned version: the AgentBox server's image
	// bakes Codex's adapter in.
	if path := pinnedOnPath(pkg, bin); path != "" {
		return path, nodeBin, nil
	}
	name := ChatAdapters[tool].Tool
	switch {
	case fresh:
		status("Installing " + name + " again: the last install didn't reach the disk")
	case installed == "":
		status("Installing " + name + ", once for this machine")
	default:
		status(fmt.Sprintf("Updating %s from %s to %s", name, installed, pinnedVersion(pkg)))
	}
	err = m.installNPMTool(ctx, nodeBin, pkg, bin, fresh)
	if err != nil && !fresh && installed != "" && usable(own) && !image.NewerVersion(pinnedVersion(t.pkg), installed) && m.toolsPrefix().problem() == nil {
		m.logf("The project chat keeps %s %s: updating it to %s failed: %v", name, installed, pinnedVersion(pkg), err)
		return own, nodeBin, nil
	}
	if err != nil {
		return "", "", err
	}
	return own, nodeBin, nil
}

// installNPMTool installs pkg (name@version), whose command is bin, into
// AgentBox's tools directory with the npm in nodeBin.
func (m *Manager) installNPMTool(ctx context.Context, nodeBin, pkg, bin string, fresh bool) error {
	own := m.npmBin(bin)
	return m.toolsPrefix().install(ctx, npmInstall{
		NPM: filepath.Join(nodeBin, "npm"), Env: m.npmEnv(nodeBin), Pkg: pkg, What: pkg, Fresh: fresh,
		Check: func(nodeModules string) error {
			if !usable(npmBinIn(nodeModules, bin)) {
				return fmt.Errorf("%s isn't there", own)
			}
			return nil
		},
	})
}

// InstallLeadTool installs what a lead on tool runs, as its first message
// would: for `agentbox doctor --fix`, which does it ahead of that message.
// Installed already, it returns at once.
func (m *Manager) InstallLeadTool(ctx context.Context, tool string, status func(string)) error {
	ctx, cancel := context.WithTimeout(ctx, hostInstallTimeout)
	defer cancel()
	switch tool {
	case "claude":
		_, err := m.hostTools(ctx, status)
		return err
	case "cursor":
		_, err := m.CursorHelper(ctx, status)
		return err
	case "codex", "opencode", "gemini", "copilot":
		t, err := m.leadNPMTool(ctx, tool)
		if err != nil {
			return err
		}
		_, _, err = m.ensureNPMTool(ctx, tool, t, status)
		return err
	}
	return fmt.Errorf("a project's chat can't run %q", tool)
}

// GHInstalled reports whether the lead has a GitHub CLI to run without
// downloading one: AgentBox's own, or the host's.
func (m *Manager) GHInstalled() bool { return usable(m.ghPath()) || onPath("gh") != "" }

// EnsureGH is ensureGH, for `agentbox doctor --fix`.
func (m *Manager) EnsureGH(ctx context.Context, status func(string)) error {
	_, err := m.ensureGH(ctx, status)
	return err
}

// EnsureOpenCode2 installs OpenCode 2 in AgentBox's tools directory and returns
// its command. Its binary is the npm platform package, which declares no bin
// entry, so it sits beside OpenCode 1 rather than replacing it; the daemon asks
// it for the model menu and the CLI signs in with it.
func (m *Manager) EnsureOpenCode2(ctx context.Context, status func(string)) (string, error) {
	t, err := openCodeNPMTool(opencode.V2)
	if err != nil {
		return "", err
	}
	path, _, err := m.ensureNPMTool(ctx, "opencode", t, status)
	return path, err
}

// leadAdapter is the command, arguments and environment that start a lead's
// ACP adapter for its tool, and the directories its PATH needs. Claude Code's
// is hostTools, unchanged; the others are installed the same way, on first use.
func (m *Manager) leadAdapter(ctx context.Context, a state.Agent, home string, status func(string)) (command string, args, env, bin []string, err error) {
	switch a.AI {
	case "claude":
		tools, err := m.hostTools(ctx, status)
		if err != nil {
			return "", nil, nil, nil, err
		}
		token, err := m.Creds.ClaudeToken(a.ClaudeAccount)
		if err != nil {
			return "", nil, nil, nil, err
		}
		if token != "" {
			env = append(env, "CLAUDE_CODE_OAUTH_TOKEN="+token)
		}
		// AgentBox's Claude Code, not the one the adapter's SDK bundles
		// (ensureClaude).
		env = append(env, "CLAUDE_CODE_EXECUTABLE="+tools.Claude)
		command, args := tools.command()
		return command, args, env, []string{tools.Bin}, nil
	case "cursor":
		helper, err := m.CursorHelper(ctx, status)
		if err != nil {
			return "", nil, nil, nil, err
		}
		if err := m.writeLeadLogin(ctx, a, home, opencode.V1, "", ""); err != nil {
			return "", nil, nil, nil, err
		}
		// The script reads the sign-in and the brief from HOME, which
		// writeLeadTool filled.
		return helper.Node, []string{helper.Script}, []string{cursor.SDKEnv + "=" + helper.SDK}, []string{filepath.Dir(helper.Node)}, nil
	case "codex", "opencode", "gemini", "copilot":
		ictx, cancel := context.WithTimeout(ctx, hostInstallTimeout)
		defer cancel()
		version, t := opencode.V1, leadNPMTools[a.AI]
		if a.AI == "opencode" {
			if version, err = m.openCodeVersion(ctx); err != nil {
				return "", nil, nil, nil, err
			}
			if t, err = openCodeNPMTool(version); err != nil {
				return "", nil, nil, nil, err
			}
		}
		path, nodeBin, err := m.ensureNPMTool(ictx, a.AI, t, status)
		if err != nil {
			return "", nil, nil, nil, err
		}
		bin = []string{filepath.Dir(path), nodeBin}
		// The account in effect now: the project's, or the one the composer
		// chose, may have changed since the lead's HOME was written.
		if err := m.writeLeadLogin(ctx, a, home, version, path, nodeBin); err != nil {
			return "", nil, nil, nil, err
		}
		if gh, err := m.ensureGH(ictx, status); err == nil {
			bin = append(bin, filepath.Dir(gh))
		}
		switch a.AI {
		case "codex":
			return path, nil, []string{"CODEX_HOME=" + filepath.Join(home, ".codex")}, bin, nil
		case "gemini":
			// Its API key, if it has one, goes over ACP (ChatAuth).
			return path, ChatAdapters["gemini"].Args, nil, bin, nil
		case "copilot":
			// Its token, as Claude Code's is: Copilot's ACP has no sign-in
			// but its terminal one.
			env = []string{copilotNoUpdate}
			token, err := m.copilotLeadToken(ctx, a)
			if err != nil {
				return "", nil, nil, nil, err
			}
			if token != "" {
				env = append(env, "COPILOT_GITHUB_TOKEN="+token)
			}
			return path, ChatAdapters["copilot"].Args, env, bin, nil
		}
		return path, ChatAdapters["opencode"].Args, nil, bin, nil
	}
	return "", nil, nil, nil, fmt.Errorf("a project's chat can't run %q", a.AI)
}

// leadToolFiles are what a lead's HOME holds for the tools other than Claude
// Code (whose files writeLeadHome writes): each one's brief where it reads
// one and its MCP servers in its own format, as an agent's machine gets them
// (configure). They are written whichever tool runs, so a switch finds them in
// place. Its login is written as the tool starts (writeLeadLogin), for the
// account in effect then.
func (m *Manager) leadToolFiles(home, worktree, text string, servers map[string]any, version opencode.Release) (files map[string][]byte, remove []string, err error) {
	files = map[string][]byte{
		".codex/AGENTS.md":               []byte(text),
		".config/opencode/AGENTS.md":     []byte(text),
		".codex/config.toml":             []byte(leadCodexConfig(worktree, servers)),
		".config/opencode/opencode.json": leadOpenCodeConfig(version, servers),
		".cursor/mcp.json":               leadCursorMCP(servers),
		geminiBriefFile:                  []byte(text),
		geminiSettingsFile:               leadGeminiSettings(servers),
		copilotBriefFile:                 []byte(text),
		copilotMCPFile:                   leadCopilotMCP(servers),
		copilotSettingsFile:              copilotSettings(worktree),
	}
	return files, remove, nil
}

// stdioServers reads leadMCPServers' map, in Claude Code's format, back as
// name, command, arguments and environment, sorted by name.
func stdioServers(servers map[string]any) []leadServer {
	out := make([]leadServer, 0, len(servers))
	for name, raw := range servers {
		s, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		command, _ := s["command"].(string)
		if command == "" {
			continue
		}
		args, _ := s["args"].([]string)
		env, _ := s["env"].(map[string]string)
		out = append(out, leadServer{name, command, args, env})
	}
	slices.SortFunc(out, func(a, b leadServer) int { return strings.Compare(a.name, b.name) })
	return out
}

type leadServer struct {
	name, command string
	args          []string
	env           map[string]string
}

// leadCodexConfig is a Codex lead's ~/.codex/config.toml: its worktree
// trusted, and its MCP servers with their environment.
func leadCodexConfig(worktree string, servers map[string]any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[projects.%q]\ntrust_level = \"trusted\"\n", worktree)
	for _, s := range stdioServers(servers) {
		quoted := make([]string, len(s.args))
		for i, arg := range s.args {
			quoted[i] = fmt.Sprintf("%q", arg)
		}
		fmt.Fprintf(&b, "\n[mcp_servers.%s]\ncommand = %q\nargs = [%s]\n", s.name, s.command, strings.Join(quoted, ", "))
		// create_agent and the questions wait on the user, which Codex's
		// default of a minute would cut short.
		fmt.Fprintf(&b, "tool_timeout_sec = %d\n", int(waitingToolTimeout.Seconds()))
		if len(s.env) > 0 {
			keys := slices.Sorted(maps.Keys(s.env))
			pairs := make([]string, len(keys))
			for i, k := range keys {
				pairs[i] = fmt.Sprintf("%s = %q", k, s.env[k])
			}
			fmt.Fprintf(&b, "env = { %s }\n", strings.Join(pairs, ", "))
		}
	}
	return b.String()
}

// leadOpenCodeConfig is an OpenCode lead's opencode.json: its MCP servers as
// "local" ones. It asks before it acts, like a Claude Code lead (leadSettings).
func leadOpenCodeConfig(version opencode.Release, servers map[string]any) []byte {
	byName := map[string]any{}
	for _, s := range stdioServers(servers) {
		byName[s.name] = openCodeServer(s.command, s.args, s.env)
	}
	config := map[string]any{"$schema": "https://opencode.ai/config.json"}
	if version == opencode.V2 {
		// OpenCode 2's own shape: its compatibility layer reads OpenCode 1's
		// flat map but drops each server's environment, and the lead's
		// AgentBox server is reached through AGENTBOX_SOCKET in exactly that.
		config["mcp"] = map[string]any{"servers": byName}
	} else {
		config["mcp"] = byName
		config["subagent_depth"] = opencodeSubagentDepth
	}
	b, _ := json.Marshal(config)
	return b
}

// leadGeminiSettings is a Gemini CLI lead's ~/.gemini/settings.json, as an
// agent's (geminiSettings) but with each server's environment. The sign-in it
// uses goes in as the tool starts (writeLeadLogin, withGeminiAuth).
func leadGeminiSettings(servers map[string]any) []byte {
	var list []mcpServer
	env := map[string]map[string]string{}
	for _, s := range stdioServers(servers) {
		list = append(list, mcpServer{name: s.name, command: s.command, args: s.args, waits: true})
		env[s.name] = leadGeminiEnv(s.env)
	}
	b, _ := withGeminiServerEnv(geminiSettings(list, ""), env)
	return b
}

// leadCursorMCP is a Cursor lead's ~/.cursor/mcp.json, which AgentBox's
// adapter reads (adapter.mjs, mcpServers).
func leadCursorMCP(servers map[string]any) []byte {
	out := map[string]any{}
	for _, s := range stdioServers(servers) {
		server := map[string]any{"type": "stdio", "command": s.command, "args": s.args}
		if len(s.env) > 0 {
			server["env"] = s.env
		}
		out[s.name] = server
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": out})
	return b
}
