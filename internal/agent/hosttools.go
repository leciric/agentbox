package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"agentbox/internal/image"
	"agentbox/internal/shim"
)

// The lead runs its AI tool on the host, so Claude Code and its ACP adapter
// have to be there (and the GitHub CLI, hostgh.go). They are not bundled in the app: the binary alone is
// larger than the AppImage, and a bundled copy would go stale. They are
// installed on first use instead, into AgentBox's own directory, reported
// through the chat's status line the same way an agent's adapter is.
//
// Nothing goes on the user's PATH, and nothing touches the host's own
// ~/.claude: the lead's login comes from AgentBox's stored account (D6).

// hostInstallTimeout bounds the first-use download. Claude Code is ~214 MiB.
const hostInstallTimeout = 15 * time.Minute

// hostTools are the paths the lead's adapter runs with.
type hostTools struct {
	Adapter string // claude-agent-acp: AgentBox's own, or a real one from the PATH
	Claude  string // the Claude Code release the adapter runs (CLAUDE_CODE_EXECUTABLE)
	Node    string // the real node it runs with, never a version manager's shim
	Bin     string // directories holding the tools, prepended to PATH
}

// command is what starts the adapter. A Node script is handed to node by
// path rather than left to its `#!/usr/bin/env node`, which picks whichever
// node comes first on the PATH, and on a machine with mise that is a shim:
// mise itself, which under the lead's private HOME can't see the user's
// ~/.tool-versions or ~/.mise.toml and fails with "mise ERROR". Run by path,
// node is given claudeAdapterNode too, as an agent's adapter is.
func (t hostTools) command() (string, []string) {
	if t.Node != "" && nodeScript(t.Adapter) {
		return t.Node, append(slices.Clone(claudeAdapterNode), t.Adapter)
	}
	return t.Adapter, nil
}

// nodeScript reports whether path is a script whose #! line runs node.
func nodeScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 128)
	n, _ := f.Read(head)
	line, _, _ := strings.Cut(string(head[:n]), "\n")
	return strings.HasPrefix(line, "#!") && strings.Contains(line, "node")
}

// toolsHome is a HOME for the installers, so Claude Code's own installer puts
// its binary under AgentBox rather than in the user's ~/.local/bin.
func (m *Manager) toolsHome() string { return m.Paths.Tools() }

func (m *Manager) claudePath() string {
	return filepath.Join(m.toolsHome(), ".local", "bin", "claude")
}

func (m *Manager) adapterPath() string {
	return filepath.Join(m.toolsHome(), "node_modules", ".bin", ChatAdapters["claude"].Command)
}

// hostTools finds Claude Code, its adapter and the GitHub CLI, installing
// whichever is missing.
// status reports what it is doing, which the chat shows while it starts.
func (m *Manager) hostTools(ctx context.Context, status func(detail string)) (hostTools, error) {
	ctx, cancel := context.WithTimeout(ctx, hostInstallTimeout)
	defer cancel()

	claude, err := m.ensureClaude(ctx, status)
	if err != nil {
		return hostTools{}, err
	}
	adapter, err := m.ensureAdapter(ctx, status)
	if err != nil {
		return hostTools{}, err
	}
	// The adapter is a Node script, so it needs a node that runs without a
	// version manager: the machine's own resolved past any shim, else
	// AgentBox's. It goes on the PATH ahead of the daemon's too, for whatever
	// the adapter starts with `node` or `npx`.
	nodeBin, err := m.ensureNode(ctx, status)
	if err != nil {
		return hostTools{}, err
	}
	// claude on the PATH is AgentBox's link to it, when that's what it is.
	claudeBin := filepath.Dir(claude)
	if usable(m.claudePath()) {
		claudeBin = filepath.Dir(m.claudePath())
	}
	bin := []string{claudeBin, nodeBin, filepath.Dir(adapter)}
	// The chat works without gh, so a failed install costs the lead only gh.
	if gh, err := m.ensureGH(ctx, status); err != nil {
		m.logf("The project chat starts without the GitHub CLI: %v", err)
	} else {
		bin = append(bin, filepath.Dir(gh))
	}
	out := hostTools{Adapter: adapter, Claude: claude, Node: filepath.Join(nodeBin, "node"), Bin: strings.Join(unique(bin), string(os.PathListSeparator))}
	m.logf("The project chat runs %s with %s, with %s on its PATH", out.Adapter, out.Node, out.Bin)
	return out, nil
}

// onPath finds a command the lead can run: on the PATH, and resolved past any
// shim, because a shim needs the HOME the lead doesn't have.
func onPath(name string) string { return shim.Look(name) }

func unique(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// ensureClaude returns the path of the Claude Code binary a lead runs, the
// release itself rather than the claude link to it: the version agents run
// (claudeVersion), the pin or the newer one "Keep Claude Code up to date"
// moved them to, downloaded into AgentBox's own directory the first time and
// whenever that moves. The chat's adapter runs it (CLAUDE_CODE_EXECUTABLE),
// not the Claude Code its Agent SDK bundles, so the models it offers are this
// version's. A claude on the PATH is used only when it is that version (the
// AgentBox server's image has it). When downloading a newer one fails, a
// working copy at the pin or past it is kept.
func (m *Manager) ensureClaude(ctx context.Context, status func(string)) (string, error) {
	want := m.claudeVersion(ctx)
	real, have := m.ownClaude()
	if real != "" {
		if path := filepath.Join(filepath.Dir(real), want); usable(path) {
			broken := binaryProblem(path)
			if broken == nil {
				return path, nil
			}
			// Downloaded, but never written to disk before the machine went
			// down: the installer would take the empty file for the version.
			m.logf("AgentBox's Claude Code is broken, downloading it again: %v", broken)
			_ = os.Remove(path)
			if have == want {
				_ = os.Remove(m.claudePath())
				real, have = "", ""
			}
		}
	} else if path := onPath(ChatTool); path != "" && claudeVersionOf(ctx, path) == want {
		return path, nil
	}
	if real == "" {
		status("Downloading Claude Code (about 214 MiB), once for this machine")
	} else {
		status(fmt.Sprintf("Updating Claude Code from %s to %s", have, want))
	}
	path, err := m.installClaude(ctx, want)
	if err != nil && real != "" && !image.NewerVersion(image.Overrides(nil).Version("claude"), have) && binaryProblem(real) == nil {
		m.logf("The project chat keeps Claude Code %s: updating it to %s failed: %v", have, want, err)
		return real, nil
	}
	return path, err
}

// claudeVersion is the Claude Code version agents run now: the pin, or the
// newer one "Keep Claude Code up to date" recorded.
func (m *Manager) claudeVersion(ctx context.Context) string {
	return pinnedVersion(m.leadSpec(ctx, image.Pin("claude")))
}

// ownClaude is the release AgentBox's claude links to, and its version (the
// installer names each release by its version), or "" for both before one.
func (m *Manager) ownClaude() (real, version string) {
	if !usable(m.claudePath()) {
		return "", ""
	}
	real, err := filepath.EvalSymlinks(m.claudePath())
	if err != nil {
		return "", ""
	}
	return real, filepath.Base(real)
}

// claudeVersionOf is what `claude --version` says of path: "2.1.354", or ""
// when it doesn't run.
func claudeVersionOf(ctx context.Context, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	return claudeVersionOutput.FindString(strings.TrimSpace(string(out)))
}

// installClaude downloads Claude Code version into AgentBox's directory with
// its installer, which links claude to it, and returns the release. It has to
// pass tools.txt's check, `claude --version` naming that version, or claude
// goes back to the release it linked to before and the new one is deleted:
// the chats keep the one that works.
//
// One install at a time per tools directory, so chats starting together can't
// run two: the installer downloads to a path named after the version and runs
// it from there, and a second one would write over that running binary.
func (m *Manager) installClaude(ctx context.Context, version string) (string, error) {
	unlock, err := lockLead(ctx, m.claudePath())
	if err != nil {
		return "", fmt.Errorf("waiting for another install of Claude Code: %w", err)
	}
	defer unlock()
	// Whoever held the lock may have installed this version meanwhile.
	if real, _ := m.ownClaude(); real != "" {
		if path := filepath.Join(filepath.Dir(real), version); usable(path) && binaryProblem(path) == nil {
			return path, nil
		}
	}
	if err := os.MkdirAll(m.toolsHome(), 0o700); err != nil {
		return "", err
	}
	before, _ := filepath.EvalSymlinks(m.claudePath())
	// The installer is a shell script that respects HOME, so the binary lands
	// in AgentBox's directory and never on the user's PATH.
	script := fmt.Sprintf("set -e\ncurl -fsSL %s | bash -s %s", shellQuote(cmp.Or(m.claudeInstaller, installerURL)), shellQuote(version))
	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.Env = m.installEnv()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return "", installError("Claude Code", err, out.String(), ctx)
	}
	real, have := m.ownClaude()
	if real == "" || have != version {
		return "", fmt.Errorf("installing Claude Code %s: it reported success but %s isn't it: %s", version, m.claudePath(), tail(out.String()))
	}
	if got := claudeVersionOf(ctx, real); got != version {
		if before != "" && before != real {
			_ = os.Remove(m.claudePath())
			_ = os.Symlink(before, m.claudePath())
			_ = os.Remove(real)
		}
		return "", fmt.Errorf("installing Claude Code %s: %s --version answered %q", version, real, got)
	}
	// On disk before it is used, so a machine that goes down next doesn't
	// keep an empty binary under the version's name.
	if err := syncTree(filepath.Dir(real)); err != nil {
		return "", fmt.Errorf("writing Claude Code to disk: %w", err)
	}
	return real, nil
}

// NodeVersion is the Node AgentBox installs for itself when the machine has
// none. The ACP adapter is an npm package, so without Node there is no chat.
const NodeVersion = "v24.21.0"

func (m *Manager) nodeDir() string { return filepath.Join(m.toolsHome(), "node") }

// ensureNode returns the directory holding node and npm, installing Node into
// AgentBox's own tools directory when the machine has none of its own. It never
// goes on the user's PATH.
func (m *Manager) ensureNode(ctx context.Context, status func(string)) (string, error) {
	own := filepath.Join(m.nodeDir(), "bin")
	if usable(filepath.Join(own, "npm")) && usable(filepath.Join(own, "node")) {
		broken := nodeProblem(m.nodeDir())
		if broken == nil {
			return own, nil
		}
		m.logf("AgentBox's Node is broken, installing it again: %v", broken)
	}
	// The machine's own, when node and npm are side by side, resolved past any
	// shim: callers run <dir>/node and <dir>/npm.
	if npm := onPath("npm"); npm != "" {
		if dir := filepath.Dir(npm); usable(filepath.Join(dir, "node")) && !shim.Is(filepath.Join(dir, "node")) {
			return dir, nil
		}
	}
	if node := onPath("node"); node != "" {
		if dir := filepath.Dir(node); usable(filepath.Join(dir, "npm")) {
			return dir, nil
		}
	}
	status("Installing Node, once for this machine")
	if err := os.MkdirAll(m.toolsHome(), 0o700); err != nil {
		return "", err
	}
	// One tarball, extracted with its top directory stripped, into a directory
	// of its own that becomes <tools>/node, synced and marked complete, only
	// once all of it is on disk (npmPrefix says why).
	stage, err := os.MkdirTemp(m.toolsHome(), "node-install-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	dist := cmp.Or(m.nodeDist, "https://nodejs.org/dist")
	url := fmt.Sprintf("%[3]s/%[1]s/node-%[1]s-linux-%[2]s.tar.xz", NodeVersion, nodeArch(), dist)
	script := fmt.Sprintf("set -e\ncurl -fsSL %s | tar -xJ --strip-components=1 -C %s", shellQuote(url), shellQuote(stage))
	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.Env = m.installEnv()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return "", installError("Node "+NodeVersion, err, out.String(), ctx)
	}
	if !usable(filepath.Join(stage, "bin", "npm")) {
		return "", fmt.Errorf("installing Node: it reported success but %s isn't there: %s", filepath.Join(own, "npm"), tail(out.String()))
	}
	if err := syncTree(stage); err != nil {
		return "", fmt.Errorf("writing Node to disk: %w", err)
	}
	if err := writeSynced(filepath.Join(stage, npmCompleteMark), []byte(NodeVersion+"\n")); err != nil {
		return "", err
	}
	// A Node already there is one that's broken: out of the way first, and
	// deleted after, so the rename can't land inside it.
	old := m.nodeDir() + ".old"
	_ = os.RemoveAll(old)
	if err := os.Rename(m.nodeDir(), old); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Rename(stage, m.nodeDir()); err != nil {
		return "", err
	}
	_ = syncDir(m.toolsHome())
	_ = os.RemoveAll(old)
	return own, nil
}

// nodeProblem says whether AgentBox's own Node, in dir, is broken: one
// installed and marked complete is whole; one from before is checked for an
// empty node or an npm whose files didn't reach the disk.
func nodeProblem(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, npmCompleteMark)); err == nil {
		return nil
	}
	if err := binaryProblem(filepath.Join(dir, "bin", "node")); err != nil {
		return err
	}
	return treeProblem(filepath.Join(dir, "lib"), false)
}

// nodeArch is Node's name for this machine's architecture.
func nodeArch() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	return "x64"
}

// ensureAdapter returns the path of the ACP adapter, installing it with npm the
// first time. Unlike Claude Code it is an npm package, so it needs Node, which
// ensureNode provides when the machine has none.
//
// The version is the one agents run (leadSpec): the pin, or the newer one
// "Keep Claude Code up to date" recorded, which the daemon has usually
// installed here already (UpdateLeadTools). When installing it fails, a
// working adapter at the pin or past it is kept: a failed update shouldn't
// take the project's chat down with it.
func (m *Manager) ensureAdapter(ctx context.Context, status func(string)) (string, error) {
	adapter := ChatAdapters["claude"]
	spec := m.leadSpec(ctx, adapter.Package)
	want := pinnedVersion(spec)
	own := m.adapterPath()
	// The adapter carries its own Claude Code, so its version is the chat's:
	// one installed by an older AgentBox is replaced rather than kept forever.
	installed := m.adapterVersion()
	if installed == want && usable(own) {
		// Installed, but maybe not all of it made it to disk: an install from
		// before npmPrefix, cut off by a VM that went down.
		broken := m.adapterProblem()
		if broken == nil {
			return own, nil
		}
		m.logf("The Claude Code adapter's install is broken, installing it again: %v", broken)
		status("Installing the Claude Code adapter again: the last install didn't reach the disk")
		return own, m.installAdapter(ctx, status, spec, true)
	}
	if path := pathAdapter(); path != "" && installed == "" {
		return path, nil
	}
	if installed == "" {
		status("Installing the Claude Code adapter, once for this machine")
	} else {
		status(fmt.Sprintf("Updating the Claude Code adapter from %s to %s", installed, want))
	}
	err := m.installAdapter(ctx, status, spec, false)
	if err != nil && installed != "" && usable(own) && !image.NewerVersion(pinnedVersion(adapter.Package), installed) && m.adapterProblem() == nil {
		m.logf("The project chat keeps the Claude Code adapter %s: updating it to %s failed: %v", installed, want, err)
		return own, nil
	}
	return own, err
}

// adapterProblem says why AgentBox's own adapter install can't be used.
func (m *Manager) adapterProblem() error {
	if err := m.toolsPrefix().problem(); err != nil {
		return err
	}
	return claudeSDKProblem(m.toolsPrefix().nodeModules())
}

// installAdapter installs the ACP adapter at spec (mise's name for it, with
// its version) into AgentBox's tools directory (npmPrefix): fresh starts from
// nothing of the current tree, to repair one. A version other than the pin,
// which no AgentBox release has tried, must also show its Claude Code runs,
// as tools.txt's check for Claude Code does, before it goes live.
func (m *Manager) installAdapter(ctx context.Context, status func(string), spec string, fresh bool) error {
	nodeBin, err := m.ensureNode(ctx, status)
	if err != nil {
		return err
	}
	adapter := ChatAdapters["claude"]
	pkg := strings.TrimPrefix(spec, "npm:")
	return m.toolsPrefix().install(ctx, npmInstall{
		NPM:   filepath.Join(nodeBin, "npm"),
		Env:   m.npmEnv(nodeBin),
		Pkg:   pkg,
		What:  pkg,
		Fresh: fresh,
		Check: func(nodeModules string) error {
			if !usable(filepath.Join(nodeModules, ".bin", adapter.Command)) {
				return fmt.Errorf("%s isn't there", m.adapterPath())
			}
			if err := claudeSDKProblem(nodeModules); err != nil {
				return err
			}
			if spec != adapter.Package {
				return m.claudeSDKRuns(ctx, nodeModules)
			}
			return nil
		},
	})
}

// toolsPrefix is the npm prefix the lead's npm tools are installed in.
func (m *Manager) toolsPrefix() npmPrefix { return npmPrefix{root: m.toolsHome()} }

// npmEnv is the environment npm installs in: npm runs node, and the only node
// this machine is sure to have is the one next to it.
func (m *Manager) npmEnv(nodeBin string) []string {
	return append(m.installEnv(), "PATH="+nodeBin+string(os.PathListSeparator)+os.Getenv("PATH")+string(os.PathListSeparator)+systemPath)
}

// claudeSDKProblem checks, without running anything, the files the adapter's
// Claude Code needs in an npm tree: the adapter's package.json, the Agent
// SDK's, and the SDK's package for this platform with its claude binary —
// where Node would find them, hoisted, or under the adapter. A crash before
// the disk was written leaves these empty while their names are all there.
// The doctor asks Node itself (ClaudeInstallProblem).
func claudeSDKProblem(nodeModules string) error {
	pkg := strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:")
	adapterDir := filepath.Join(nodeModules, filepath.FromSlash(pkg[:strings.LastIndex(pkg, "@")]))
	if err := manifestProblem(adapterDir); err != nil {
		return err
	}
	find := func(name string) string {
		for _, dir := range []string{
			filepath.Join(adapterDir, "node_modules", filepath.FromSlash(name)),
			filepath.Join(nodeModules, filepath.FromSlash(name)),
		} {
			if _, err := os.Stat(dir); err == nil {
				return dir
			}
		}
		return ""
	}
	sdk := find(claudeSDK)
	if sdk == "" {
		return fmt.Errorf("the Claude Agent SDK, %s, isn't installed", claudeSDK)
	}
	if err := manifestProblem(sdk); err != nil {
		return err
	}
	for _, name := range claudeSDKPlatforms() {
		dir := find(name)
		if dir == "" {
			continue
		}
		if err := manifestProblem(dir); err != nil {
			return err
		}
		return binaryProblem(filepath.Join(dir, "claude"))
	}
	return fmt.Errorf("the Claude Agent SDK has no Claude Code for this machine: none of %s is installed", strings.Join(claudeSDKPlatforms(), ", "))
}

// claudeSDK is the Agent SDK's npm package; its Claude Code binary comes in a
// package per platform, claudeSDKPlatforms.
const claudeSDK = "@anthropic-ai/claude-agent-sdk"

// claudeSDKPlatforms are the SDK's packages that can hold Claude Code for
// this machine, in the order the SDK tries them on glibc.
func claudeSDKPlatforms() []string {
	base := claudeSDK + "-linux-" + nodeArch()
	return []string{base, base + "-musl"}
}

// manifestProblem says whether a package's package.json is missing, empty or
// cut short.
func manifestProblem(dir string) error {
	path := filepath.Join(dir, "package.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !json.Valid(raw) {
		return fmt.Errorf("%s is empty or cut short", path)
	}
	return nil
}

// binaryProblem says whether a binary is missing or empty.
func binaryProblem(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fmt.Errorf("%s is empty", path)
	}
	return nil
}

// pathAdapter is the user's own claude-agent-acp, when the PATH has a real
// one. One the PATH reaches only through a shim is passed over for AgentBox's
// own: mise's answer for it depends on configuration under the user's HOME and
// the directory it is asked from, which the lead's chat doesn't share.
//
// Unless it resolves, from the HOME AgentBox runs in, to the pinned version,
// which is what AgentBox would install: that copy runs without mise, and the
// AgentBox server's image (packaging/hub/Dockerfile) has its tools behind
// mise's shims.
func pathAdapter() string {
	adapter := ChatAdapters["claude"]
	path, err := exec.LookPath(adapter.Command)
	if err == nil && !shim.Is(path) {
		return path
	}
	return pinnedOnPath(strings.TrimPrefix(adapter.Package, "npm:"), adapter.Command)
}

// pinnedOnPath is bin, the command of the npm package pkg (name@version), as
// the PATH has it, resolved past any shim, when the package it belongs to is
// at that version; else "". It is how a lead uses a tool the machine already
// has (the AgentBox server's image bakes Codex's adapter in) rather than
// installing its own copy, while still running the version agents run.
func pinnedOnPath(pkg, bin string) string {
	at := strings.LastIndex(pkg, "@")
	if at <= 0 || strings.Contains(bin, "/") {
		return ""
	}
	path := onPath(bin)
	if path == "" || npmPackageVersion(path, pkg[:at]) != pkg[at+1:] {
		return ""
	}
	return path
}

// npmPackageVersion is the version of the npm package name that the command
// at path comes from, or "" when it can't tell: the package.json of a
// directory the command resolves into, or, for a wrapper script, of the
// package beside it: node_modules/<name> for node_modules/.bin (mise's npm
// backend), <prefix>/lib/node_modules/<name> for an npm prefix's bin.
func npmPackageVersion(path, name string) string {
	bin := filepath.Dir(path)
	dirs := []string{
		filepath.Join(bin, "..", filepath.FromSlash(name)),
		filepath.Join(bin, "..", "lib", "node_modules", filepath.FromSlash(name)),
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		for d := filepath.Dir(real); ; d = filepath.Dir(d) {
			dirs = append(dirs, d)
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	for _, d := range dirs {
		raw, err := os.ReadFile(filepath.Join(d, "package.json"))
		if err != nil {
			continue
		}
		var manifest struct{ Name, Version string }
		if json.Unmarshal(raw, &manifest) == nil && manifest.Name == name {
			return manifest.Version
		}
	}
	return ""
}

// adapterVersion is the version of the adapter installed in AgentBox's own
// directory, or "" when there is none.
func (m *Manager) adapterVersion() string {
	pkg := strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:")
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

// pinnedVersion is the version in a mise package name like
// npm:@scope/name@1.2.3.
func pinnedVersion(pkg string) string {
	return pkg[strings.LastIndex(pkg, "@")+1:]
}

// systemPath is where the ordinary commands an installer calls live. The daemon
// may have been started by a desktop launcher with almost nothing on its PATH,
// and an installer that can't find `tr` fails in ways that say nothing useful.
const systemPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// installEnv is the environment an installer runs in: the daemon's, with HOME
// pointed at AgentBox's own tools directory so nothing lands on the user's
// PATH, and with the system directories on PATH whatever the daemon inherited.
func (m *Manager) installEnv() []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = systemPath
	} else {
		path += string(os.PathListSeparator) + systemPath
	}
	env := append(os.Environ(), "HOME="+m.toolsHome(), "PATH="+path)
	return env
}

// installError says plainly when the machine is offline, rather than showing
// curl's or npm's own wording.
func installError(what string, err error, out string, ctx context.Context) error {
	if ctx.Err() != nil {
		return fmt.Errorf("installing %s took longer than %s: check this machine's connection", what, hostInstallTimeout)
	}
	if offline(out) {
		return fmt.Errorf("installing %s failed: this machine seems to be offline. The project chat needs it once, then works without a connection to install", what)
	}
	return fmt.Errorf("installing %s: %w: %s", what, err, tail(out))
}

func offline(out string) bool {
	out = strings.ToLower(out)
	for _, sign := range []string{
		"could not resolve host", "name or service not known", "temporary failure in name resolution",
		"network is unreachable", "connection refused", "connection timed out", "enotfound", "eai_again",
	} {
		if strings.Contains(out, sign) {
			return true
		}
	}
	return false
}

func usable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func tail(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.Join(lines[max(len(lines)-3, 0):], " ")
}

// toolEnv keeps a version manager working when the lead's HOME isn't the user's.
//
// A tool installed with mise is usually reached through a shim, and a shim is
// mise itself, working out what to run from its own directories — which it
// looks for under HOME. The lead needs a private HOME, so those directories
// have to be named outright, or the shim fails with "not a valid shim" and the
// adapter dies before it says anything. The adapter is a Node script, and node
// is a shim too, so it isn't enough to resolve one binary.
//
// This doesn't widen what the lead can reach: these say where tools are
// installed, not what it may read. Its own HOME, and the permission rules in
// it, are untouched.
func toolEnv() []string {
	var env []string
	set := map[string]bool{}
	// Anything the user already chose wins.
	for _, kv := range os.Environ() {
		if name, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(name, "MISE_") {
			env = append(env, kv)
			set[name] = true
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return env
	}
	for _, dir := range []struct{ name, xdg, fallback string }{
		{"MISE_DATA_DIR", "XDG_DATA_HOME", ".local/share"},
		{"MISE_CONFIG_DIR", "XDG_CONFIG_HOME", ".config"},
		{"MISE_CACHE_DIR", "XDG_CACHE_HOME", ".cache"},
		{"MISE_STATE_DIR", "XDG_STATE_HOME", ".local/state"},
	} {
		if set[dir.name] {
			continue
		}
		base := os.Getenv(dir.xdg)
		if !filepath.IsAbs(base) {
			base = filepath.Join(home, dir.fallback)
		}
		env = append(env, dir.name+"="+filepath.Join(base, "mise"))
	}
	return env
}

// ClaudeInstallProblem says what is broken in AgentBox's own install of the
// Claude Code adapter, for the doctor: the tools directory's npm tree
// (npmPrefix.problem), and what Node itself resolves from the adapter, the
// Agent SDK and its Claude Code binary (claudeResolveScript), each checked
// for being empty or cut short. nil when there is nothing of AgentBox's own
// to check: no adapter installed yet, or no Node to ask.
func (m *Manager) ClaudeInstallProblem(ctx context.Context) error {
	pkg := strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:")
	manifest := filepath.Join(m.toolsPrefix().nodeModules(), filepath.FromSlash(pkg[:strings.LastIndex(pkg, "@")]), "package.json")
	if _, err := os.Stat(manifest); err != nil {
		return nil
	}
	if err := m.toolsPrefix().problem(); err != nil {
		return err
	}
	node := filepath.Join(m.nodeDir(), "bin", "node")
	if !usable(node) {
		if node = onPath("node"); node == "" {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := append([]string{"-e", claudeResolveScript, manifest, claudeSDK}, claudeSDKPlatforms()...)
	cmd := exec.CommandContext(ctx, node, args...)
	// Without NODE_PATH, which would let Node answer with some other copy of
	// the SDK than AgentBox's own.
	cmd.Env = slices.DeleteFunc(m.installEnv(), func(kv string) bool { return strings.HasPrefix(kv, "NODE_PATH=") })
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("asking Node where Claude Code is: %w: %s", err, tail(stderr.String()))
	}
	var out struct {
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("asking Node where Claude Code is: %w: %s", err, tail(string(raw)))
	}
	if len(out.Problems) > 0 {
		return errors.New(strings.Join(out.Problems, "; "))
	}
	return nil
}

// RepairClaude installs the Claude Code adapter again from nothing of the
// current tree, for the doctor's fix of a broken one.
func (m *Manager) RepairClaude(ctx context.Context, status func(string)) error {
	ctx, cancel := context.WithTimeout(ctx, hostInstallTimeout)
	defer cancel()
	status("Installing the Claude Code adapter again, from scratch")
	return m.installAdapter(ctx, status, m.leadSpec(ctx, ChatAdapters["claude"].Package), true)
}
