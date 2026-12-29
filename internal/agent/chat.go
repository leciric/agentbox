package agent

import (
	"agentbox/internal/pool"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/api"
	"agentbox/internal/cursor"
	"agentbox/internal/hostos"
	"agentbox/internal/image"
	"agentbox/internal/opencode"
	"agentbox/internal/shim"
	"agentbox/internal/state"
)

// ChatAdapter runs an AI tool for the app's chat: an Agent Client Protocol
// adapter, installed in agents with mise.
type ChatAdapter struct {
	Tool    string // the AI tool it runs
	Command string
	// Args are what the command needs to speak ACP rather than do its usual
	// job. Claude Code and Codex have adapters of their own and need none;
	// OpenCode speaks ACP itself, behind its `acp` subcommand.
	Args []string
	// Package is mise's name for the adapter, with the version AgentBox uses:
	// the one the base image pins (internal/image/tools.txt).
	Package string
	// Script, when set, is an adapter AgentBox carries itself: written into
	// the agent at ScriptPath as the chat starts and run with node, with
	// Package (what it runs on) installed where SDKEnv says.
	Script     []byte
	ScriptPath string // under the agent's home
	SDKEnv     string
}

var ChatAdapters = map[string]ChatAdapter{
	"claude":   {Tool: "Claude Code", Command: "claude-agent-acp", Package: image.Pin("npm:@agentclientprotocol/claude-agent-acp")},
	"codex":    {Tool: "Codex", Command: "codex-acp", Package: image.Pin("npm:@agentclientprotocol/codex-acp")},
	"opencode": {Tool: "OpenCode", Command: "opencode", Args: []string{"acp"}, Package: image.Pin("opencode")},
	// Cursor's adapter is AgentBox's own, over Cursor's TypeScript SDK
	// (internal/cursor): Package is the SDK.
	"cursor": {Tool: "Cursor", Command: "node", Package: cursor.SDKPackage, Script: cursor.Script, ScriptPath: cursorScriptFile, SDKEnv: cursor.SDKEnv},
	// Gemini CLI speaks ACP itself, behind --acp (--experimental-acp until
	// 0.6x, deprecated since).
	"gemini": {Tool: "Gemini CLI", Command: "gemini", Args: []string{"--acp"}, Package: image.Pin("npm:@google/gemini-cli")},
	// GitHub Copilot CLI speaks ACP itself, behind --acp. Command is its npm
	// loader, but an agent's chat runs the platform binary it would start
	// (copilotNativeScript), and so does a lead's (copilotNativeBin).
	"copilot": {Tool: "GitHub Copilot CLI", Command: "copilot", Args: append([]string{"--acp"}, copilotFlags...), Package: copilotPin},
}

// openCodeAdapter is the chat adapter for the OpenCode this installation runs.
// OpenCode 2 is not the mise tool the base image installs as `opencode`: it is
// linked beside it as `opencode2`, so it runs by name rather than through mise.
func openCodeAdapter(adapter ChatAdapter, version opencode.Release) ChatAdapter {
	adapter.Command = version.Command()
	if version == opencode.V2 {
		adapter.Package = ""
	}
	return adapter
}

// claudeEntrypoint is the client label Claude Code reports, which decides how
// much of the 5-hour window a turn costs. The Agent SDK defaults to "sdk-ts",
// which for the same work used 8 points of the account's 1% meter per session,
// against 3 for the VS Code extension's label. Our chat drives the same
// transport and uses our own label: measured at 2-3 points, the same as the
// extension. Inferred from a small sample (one account, two sessions per
// label). The terminal interface really is "cli" and sets nothing.
const claudeEntrypoint = "CLAUDE_CODE_ENTRYPOINT=agentbox"

// claudeNoArtifacts turns off Claude Code's Artifact tools, which publish
// pages to claude.ai and which our entrypoint turns on: about 8,000 tokens of
// an agent's first request, sent again with every one after it, and nothing
// in AgentBox shows or uses such a page. A 1 in settings.json's "env" wins
// over it, for whoever wants them back.
const claudeNoArtifacts = "CLAUDE_CODE_ARTIFACT=0"

// claudeExecutableEnv points the adapter at spec, AgentBox's Claude Code
// (mise's claude, at the pin or the version "Keep Claude Code up to date"
// moved agents to), rather than the one its Agent SDK bundles: the SDK's
// lags the adapter's release and decides the models the chat offers, so a
// model that came out in a newer Claude Code would otherwise never appear.
// mise's claude is the release binary, at the top of its install directory.
func claudeExecutableEnv(spec string) string {
	return `CLAUDE_CODE_EXECUTABLE="$(mise where ` + shellQuote(spec) + `)/claude"`
}

// claudeAdapterNode is what node is told when it runs Claude Code's ACP
// adapter, which relays a chat's messages between AgentBox and Claude Code
// and is otherwise idle, in every chat, for as long as the chat is up. V8's
// young generation gets semi-spaces of 1 MB rather than up to 16, and lite
// mode interprets the adapter rather than compiling it, keeping no optimised
// code or type feedback for it. Over six real turns (23 Nov 2026) the
// adapter held 104 MB idle against 122, and at most 106 MB against 152, for
// about 35 ms more CPU a turn and 70 ms more to start. Lite mode has no
// WebAssembly, which nothing in the adapter uses.
//
// Not through NODE_OPTIONS: the adapter's environment is Claude Code's, and
// through its shell every node an agent's builds and tests run would get it.
var claudeAdapterNode = []string{"--max-semi-space-size=1", "--lite-mode"}

// claudeAdapterCommand runs Claude Code's ACP adapter, installed as spec,
// with node given claudeAdapterNode. Its bin can't pass node flags: mise
// makes it a shell script that runs node itself. So node runs the script the
// bin would, with the NODE_PATH the bin sets, under node_modules where mise
// installs npm packages now, or under lib/node_modules where it did. In
// neither, the bin runs as it always has.
func claudeAdapterCommand(spec string) string {
	const entry = "@agentclientprotocol/claude-agent-acp/dist/index.js"
	node := "exec node " + strings.Join(claudeAdapterNode, " ")
	script := `if [ -f "$1/node_modules/` + entry + `" ]; then export NODE_PATH="$1/node_modules:$1/node_modules/.mise/node_modules"; ` +
		node + ` "$1/node_modules/` + entry + `"; fi; ` +
		`if [ -f "$1/lib/node_modules/` + entry + `" ]; then ` + node + ` "$1/lib/node_modules/` + entry + `"; fi; ` +
		`exec ` + ChatAdapters["claude"].Command
	return "sh -c " + shellQuote(script) + " " + ChatAdapters["claude"].Command + ` "$(mise where ` + shellQuote(spec) + `)"`
}

// geminiNoRelaunch keeps Gemini CLI in the process the chat started. Without
// it, `gemini` starts itself again as a child with more heap and waits on it,
// ignoring SIGTERM: stopping the chat kills the parent and leaves the child,
// the one running the session, behind.
const geminiNoRelaunch = "GEMINI_CLI_NO_RELAUNCH=1"

// installTimeout bounds installing an adapter in an agent whose machine doesn't have it.
const installTimeout = 5 * time.Minute

// The AI tool a project's lead runs on the host. Agents get theirs from the
// base image; the lead has no machine, so AgentBox fetches it on the host, at
// the version agents run (ensureClaude).
const (
	ChatTool     = "claude"
	installerURL = "https://claude.ai/install.sh"
)

// LeadChatCommand prepares the command that runs a project's lead: its ACP
// adapter, on the host, in a private HOME with only AgentBox's login for its
// tool, reading the lead's detached worktree. Tools missing from this machine
// are installed first, which status reports.
func (m *Manager) LeadChatCommand(ctx context.Context, a state.Agent, status func(detail string)) (*exec.Cmd, error) {
	if !a.IsLead() {
		return nil, fmt.Errorf("%s isn't a project's chat", a.Ref())
	}
	home := m.leadHome(a)
	command, args, toolEnvVars, bin, err := m.leadAdapter(ctx, a, home, status)
	if err != nil {
		return nil, err
	}
	status("Starting " + ChatAdapters[a.AI].Tool)
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = a.Worktree
	// A fresh environment, not the user's: the lead gets AgentBox's login and
	// nothing else that could point its tool at the host's own state. The
	// exception is toolEnv, without which the tools can't find themselves.
	env := []string{
		"HOME=" + home,
		// The daemon's PATH after the tools', without its shim directories:
		// a shim needs the HOME the lead doesn't have.
		"PATH=" + strings.Join(append(bin, shim.WithoutShims(os.Getenv("PATH"))), string(os.PathListSeparator)),
		"LANG=C.UTF-8",
	}
	env = append(env, toolEnv()...)
	if a.AI == "claude" {
		env = append(env, claudeEntrypoint, claudeNoArtifacts)
	}
	if a.AI == "gemini" {
		env = append(env, geminiNoRelaunch)
	}
	if a.AI == "copilot" {
		env = append(env, copilotNoUpdate)
	}
	if term := os.Getenv("TERM"); term != "" {
		env = append(env, "TERM="+term)
	}
	// What the front end told the daemon about the host. A VM made before
	// /etc/agentbox/vm was has nothing else to say it's AgentBox's VM, and the
	// lead's HOME holds no state.db: without these, its `agentbox mcp` takes
	// itself for the Mac's front end and quits (hostvm.Front).
	for _, name := range []string{hostos.Env, hostos.HomeEnv} {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	// The `agentbox` the lead runs in its shell (media save, secrets set) finds
	// the daemon from HOME, which here is the lead's own: without these it
	// would try to start a second daemon there, and fail.
	env = append(env, "AGENTBOX_SOCKET="+m.Paths.Socket(), "AGENTBOX_NO_AUTOSTART=1")
	// And it says which lead it runs for (api.LeadHeader), also when it goes
	// through Windows and back (agentbox.exe, wsl.exe), out of the chat's
	// processes.
	env = hostos.CrossWSL(append(env, api.LeadEnv+"="+a.Ref()), api.LeadEnv)
	// An AgentBox server has no VM, and its lead's HOME holds no state.db:
	// without this, the `agentbox` the lead's tool starts takes itself for a
	// front end that must start a VM, and quits (hostvm.Front).
	if m.PoolOnly != "" {
		env = append(env, "AGENTBOX_FRONT_END=host")
	}
	env = append(env, toolEnvVars...)
	// The project's GitHub account, as its agents have it (agentEnv), for gh
	// and for git through the helper configureLead wrote.
	p := homeProject
	if !a.IsHome() {
		if p, err = m.Store.Project(ctx, a.Project); err != nil {
			return nil, err
		}
	}
	if gh := m.leadGitHubToken(p); gh != "" {
		env = append(env, "GH_TOKEN="+gh, "GITHUB_TOKEN="+gh)
	}
	cmd.Env = env
	return m.LeadCommand(cmd), nil
}

// ChatCommand prepares the command that runs an agent's ACP adapter, as the
// agent's user in its worktree, speaking over the command's stdin and stdout.
// An agent whose machine lacks the adapter's version gets it installed first,
// which status reports.
func (m *Manager) ChatCommand(ctx context.Context, a state.Agent, status func(detail string)) (*exec.Cmd, error) {
	script, err := m.chatScript(ctx, a, status)
	if err != nil {
		return nil, err
	}
	args := m.Runtime.UserArgs(a.Instance, m.User.Name, script, false)
	return exec.CommandContext(ctx, args[0], args[1:]...), nil
}

// ChatStart starts what ChatCommand would run, as the runtime's UserStart
// streams it: on Incus, through its API rather than the incus command
// (incus.Proc says why: the command's exec stream dies the first time a
// loaded host holds up one of its pongs for a second). Its stderr goes to
// stderr. It returns a nil Proc and no error when Incus' operations run the
// incus command (Incus.Bin, the tests' fake), for the caller to use
// ChatCommand.
func (m *Manager) ChatStart(ctx context.Context, a state.Agent, status func(detail string), stderr io.Writer) (*agentrt.Proc, error) {
	if inc, ok := agentrt.IncusOf(m.Runtime); ok && inc.Bin != "" && !agentrt.IsRemote(m.Runtime, a.Instance) {
		return nil, nil
	}
	script, err := m.chatScript(ctx, a, status)
	if err != nil {
		return nil, err
	}
	return m.Runtime.UserStart(a.Instance, m.User.Name, script, stderr)
}

// ChatStartDetached starts a pool agent's ACP adapter detached in its runner
// (pool.Runtime.UserStartDetached), so that it works on while the daemon is
// away. It returns nil and no error for an agent that isn't on a pool.
func (m *Manager) ChatStartDetached(ctx context.Context, a state.Agent, status func(detail string), stderr io.Writer) (*pool.Detached, error) {
	if m.Pools == nil || !m.Pools.Has(a.Instance) {
		return nil, nil
	}
	script, err := m.chatScript(ctx, a, status)
	if err != nil {
		return nil, err
	}
	return m.Pools.UserStartDetached(a.Instance, m.User.Name, script, stderr)
}

// chatScript is the shell command, run in a login shell of the agent's user,
// that starts the agent's ACP adapter, with everything it needs in place.
func (m *Manager) chatScript(ctx context.Context, a state.Agent, status func(detail string)) (string, error) {
	adapter, ok := ChatAdapters[a.AI]
	if !ok {
		return "", fmt.Errorf("%s runs no AI tool to chat with", a.Ref())
	}
	if err := m.requireRunning(ctx, a); err != nil {
		return "", err
	}
	if a.AI == "opencode" {
		version, err := m.openCodeVersion(ctx)
		if err != nil {
			return "", err
		}
		adapter = openCodeAdapter(adapter, version)
		if version == opencode.V2 {
			// OpenCode 2 is not in the image: the agent installs it here, at
			// its first start on it (pinned by image.OpenCode2Version), so a
			// switch doesn't break the agents already running.
			if err := m.ensureOpenCode2InAgent(ctx, a); err != nil {
				return "", err
			}
		}
	}
	overrides, err := m.Store.ToolOverrides(ctx)
	if err != nil {
		return "", err
	}
	// The adapter at the version agents run now: the pin, or the newer one
	// "Keep Claude Code up to date" moved the base image to, which an agent
	// made before that gets here, before its next turn (chat.ToolUpdated).
	// OpenCode 2 is not a mise tool: ensureOpenCode2InAgent installs it.
	var spec, pkg string
	if adapter.Package != "" {
		spec = image.Overrides(overrides).Apply([]image.Tool{{Spec: adapter.Package}})[0].Spec
		if err := m.ensureMise(ctx, a, spec, "mise install", "the "+adapter.Tool+" adapter", status); err != nil {
			return "", err
		}
		if a.AI == "claude" {
			// The Claude Code the adapter runs (claudeExecutableEnv): it
			// has to be there, wherever the command line points.
			if err := m.ensureMise(ctx, a, image.Overrides(overrides).Spec("claude"), "mise install", adapter.Tool, status); err != nil {
				return "", err
			}
		}
		if a.AI == "claude" || a.AI == "codex" {
			// And the tool's own command line, which the base image has
			// globally: at the version moved to, or back at the pin once
			// "Keep … up to date" is turned off. Installed isn't enough, as
			// an agent that had both keeps both. The chat doesn't run it,
			// so failing to move it (a pool runner's global configuration
			// is root's) costs the chat nothing.
			if err := m.ensureMiseGlobal(ctx, a, image.Overrides(overrides).Spec(a.AI), adapter.Tool, status); err != nil {
				m.logf("%s's command line in %s stays where it was: %v", adapter.Tool, a.Ref(), err)
			}
		}
		pkg = shellQuote(spec)
	}
	status("Starting " + adapter.Tool)
	// mise exec runs the version AgentBox pins, whatever the agent's own mise configuration says.
	command := shellQuote(adapter.Command)
	args := adapter.Args
	var env string
	if a.AI == "claude" {
		env = claudeEntrypoint + " " + claudeNoArtifacts + " " + claudeExecutableEnv(image.Overrides(overrides).Spec("claude")) + " "
		command = claudeAdapterCommand(spec)
	}
	if a.AI == "gemini" {
		env = geminiNoRelaunch + " "
	}
	if a.AI == "copilot" {
		env = copilotNoUpdate + " "
		// The binary, not the loader that would wait on it (copilotNativeBin).
		command = copilotNativeScript(spec)
	}
	if adapter.Script != nil {
		// Written every time, so the adapter is always this daemon's own.
		path := "/home/" + m.User.Name + "/" + adapter.ScriptPath
		if err := m.Runtime.WriteFile(ctx, a.Instance, path, adapter.Script, m.User.UID, m.User.GID, 0o644); err != nil {
			return "", fmt.Errorf("writing the %s adapter into %s: %w", adapter.Tool, a.Ref(), err)
		}
		args = append([]string{path}, args...)
		env = fmt.Sprintf("%s=\"$(mise where %s)\" ", adapter.SDKEnv, pkg)
	}
	for _, arg := range args {
		command += " " + shellQuote(arg)
	}
	// The shims first in PATH, after what mise exec puts in front, so the
	// tool's builds and tests wait their turn for memory (heavyshims.go).
	if err := m.writeHeavyShims(ctx, a); err != nil {
		return "", err
	}
	cmdline := withShimsFirst(command)
	if adapter.Package != "" {
		cmdline = "mise exec " + pkg + " -- " + cmdline
	}
	hide, err := m.toolHides(a)
	if err != nil {
		return "", err
	}
	// bash_env as this daemon writes it, giving the tool's shells the
	// secrets back: an agent started by an older one has a copy without.
	if len(hide) > 0 {
		if err := m.writeBashEnv(ctx, a); err != nil {
			return "", err
		}
	}
	// A Gemini CLI API key isn't in it: the chat sends it (ChatAuth).
	// Copilot's token is, read from its file (copilotTokenEnv).
	script := fmt.Sprintf("cd %s && %sexec %s%s%s", shellQuote(a.Worktree), env, m.withoutCredentials(hide), m.copilotTokenEnv(a, hide), cmdline)
	return script, nil
}

// ensureMise installs spec in the agent with install ("mise install", or
// "mise use -g" for a command it runs by name) when its machine lacks it,
// saying so with what.
func (m *Manager) ensureMise(ctx context.Context, a state.Agent, spec, install, what string, status func(detail string)) error {
	if m.Runtime.UserExec(ctx, a.Instance, m.User.Name, "mise where "+shellQuote(spec), nil, io.Discard, io.Discard) == nil {
		return nil
	}
	status("Installing " + what + " in this agent")
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	var out bytes.Buffer
	if err := m.Runtime.UserExec(ctx, a.Instance, m.User.Name, "MISE_YES=1 "+install+" "+shellQuote(spec), nil, &out, &out); err != nil {
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		return fmt.Errorf("installing %s in %s: %w: %s", spec, a.Ref(), err, strings.Join(lines[max(len(lines)-3, 0):], " "))
	}
	return nil
}

// ensureMiseGlobal makes spec the version of its tool the agent's commands
// run (mise use -g), installing it when the machine lacks it, unless it is
// already.
func (m *Manager) ensureMiseGlobal(ctx context.Context, a state.Agent, spec, what string, status func(detail string)) error {
	name, version := spec[:strings.LastIndex(spec, "@")], pinnedVersion(spec)
	check := fmt.Sprintf(`[ "$(mise current %s 2>/dev/null)" = %s ]`, shellQuote(name), shellQuote(version))
	if m.Runtime.UserExec(ctx, a.Instance, m.User.Name, check, nil, io.Discard, io.Discard) == nil {
		return nil
	}
	status("Moving " + what + " in this agent to " + version)
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	var out bytes.Buffer
	if err := m.Runtime.UserExec(ctx, a.Instance, m.User.Name, "MISE_YES=1 mise use -g "+shellQuote(spec), nil, &out, &out); err != nil {
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		return fmt.Errorf("installing %s in %s: %w: %s", spec, a.Ref(), err, strings.Join(lines[max(len(lines)-3, 0):], " "))
	}
	return nil
}

// interfaceFor checks the interface asked for a new agent: the chat unless it
// says otherwise, and the command line for an agent without an AI tool.
func interfaceFor(ai, iface string) (string, error) {
	switch {
	case ai == "cursor" && iface == state.InterfaceCLI:
		return "", errors.New("a Cursor agent runs only in the chat: AgentBox drives Cursor through its SDK, which has no command line")
	case iface != "" && iface != state.InterfaceChat && iface != state.InterfaceCLI:
		return "", fmt.Errorf("unknown interface %q: use chat or cli", iface)
	case ai == "none" && iface == state.InterfaceChat:
		return "", errors.New("an agent without an AI tool has nothing to chat with: use claude, codex, opencode, cursor, gemini or copilot")
	case ai == "none", iface == state.InterfaceCLI:
		return state.InterfaceCLI, nil
	}
	return state.InterfaceChat, nil
}

// SetInterface switches between the chat and the AI tool's command line.
// Switching to the command line starts the tool in the agent's tmux session
// while the agent runs; stopping the chat's session is the caller's part.
func (m *Manager) SetInterface(ctx context.Context, a state.Agent, iface string) (state.Agent, error) {
	adapter, ok := ChatAdapters[a.AI]
	if !ok {
		return a, fmt.Errorf("%s runs no AI tool: it has only a shell", a.Ref())
	}
	if iface != state.InterfaceChat && iface != state.InterfaceCLI {
		return a, fmt.Errorf("unknown interface %q: use chat or cli", iface)
	}
	if _, err := interfaceFor(a.AI, iface); err != nil {
		return a, err
	}
	if err := m.Store.SetAgentInterface(ctx, a.Project, a.Name, iface); err != nil {
		return a, err
	}
	a.Interface = iface
	if iface != state.InterfaceCLI {
		return a, nil
	}
	if inst, err := m.Runtime.Instance(ctx, a.Instance); err != nil || inst.Status != "Running" {
		return a, nil // the session starts with the agent
	}
	m.prepareToolWindow(ctx, a)
	window, err := m.toolWindowScript(ctx, a)
	if err != nil {
		return a, err
	}
	script := fmt.Sprintf("tmux has-session -t %[1]s 2>/dev/null || exit 0\ntmux list-windows -t %[1]s -F '#W' | grep -qx %[2]s && exit 0\n",
		session, shellQuote(a.AI)) + window
	var out bytes.Buffer
	if err := m.Runtime.UserExec(ctx, a.Instance, m.User.Name, script, nil, &out, &out); err != nil {
		return a, fmt.Errorf("starting %s in the terminal: %w: %s", adapter.Tool, err, strings.TrimSpace(out.String()))
	}
	return a, nil
}

// prepareToolWindow gives the terminal's Gemini CLI its sign-in, an API key
// in the file only the command line reads (syncGeminiKeyFile), and the
// terminal's OpenCode what a chat's gets from
// PrepareChatModel before every chat: the config in the shape of the version
// running now, and OpenCode 2's logins (installing it first with
// ensureOpenCode2InAgent if the agent doesn't have it), so an agent switched in
// either direction starts on what its version reads. It is for a tool window
// about to be opened, and a failure is logged, not returned: the tool reports
// what it is missing, and a machine without the network still gets its shell.
func (m *Manager) prepareToolWindow(ctx context.Context, a state.Agent) {
	if a.Interface == state.InterfaceChat {
		return
	}
	if a.AI == "gemini" {
		if err := m.prepareAgentGeminiSettings(ctx, a); err != nil {
			m.logf("preparing %s's Gemini CLI: %v", a.Ref(), err)
		}
		return
	}
	if a.AI == "copilot" {
		if err := m.prepareAgentCopilotSettings(ctx, a); err != nil {
			m.logf("preparing %s's GitHub Copilot CLI: %v", a.Ref(), err)
		}
		return
	}
	if a.AI != "opencode" {
		return
	}
	if err := m.prepareAgentOpenCodeSettings(ctx, a); err != nil {
		m.logf("preparing %s's OpenCode: %v", a.Ref(), err)
	}
}

// toolWindowScript opens tmux window 1 with the AI tool's command line, for an
// agent you use from the terminal rather than the chat, started without the
// credential variables in hide (toolHides).
func (m *Manager) toolWindowScript(ctx context.Context, a state.Agent) (string, error) {
	tool := Tools[a.AI]
	if a.AI == "opencode" {
		version, err := m.openCodeVersion(ctx)
		if err != nil {
			return "", err
		}
		tool = Tool{Command: version.Command(), Autonomous: version.Autonomous()}
	}
	command := tool.Command
	if a.Autonomous {
		command = tool.Autonomous
	}
	if command == "" || a.Interface == state.InterfaceChat {
		return "", nil
	}
	hide, err := m.toolHides(a)
	if err != nil {
		return "", err
	}
	// Typed into a shell, so the window stays open when the tool exits. The
	// shell keeps the secrets; env execs the tool without them.
	return fmt.Sprintf("tmux new-window -t %[1]s -n %[2]s -c %[3]s\ntmux send-keys -t %[1]s:%[2]s %[4]s Enter\n",
		session, a.AI, shellQuote(a.Worktree), shellQuote(m.withoutCredentials(hide)+m.geminiKeyEnv(a, hide)+m.copilotTokenEnv(a, hide)+command)), nil
}
