package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agentbox/internal/image"
)

// "Keep Claude Code up to date" and "Keep Codex up to date" move leads on too
// (internal/daemon/toolupdates.go). A lead runs its tool's ACP adapter from
// AgentBox's tools directory on the host (hosttools.go, leadtools.go), not
// from the base image, so the versions the daemon records for agents
// (state.ToolOverrides) are the ones a lead's adapter is installed at as well
// (leadSpec). The daemon installs them there as soon as it records them
// (UpdateLeadTools), through npmPrefix: into a tree of its own, checked, and
// put in place in one rename, so a chat running from the old tree keeps it,
// and a failure leaves the tree in use as it was. A chat that starts before
// that has run installs them itself.
//
// What moves is the adapter: Claude Code's carries the Agent SDK, at a version
// it pins exactly, and the SDK carries the Claude Code a lead runs, which is
// what decides the models its picker offers. Codex's adapter has Codex built
// in. Claude Code's own binary in the tools directory (ensureClaude) is only
// on the lead's PATH, and stays as it is.

// leadSpec is pin, mise's name for an AI tool's package with the version this
// AgentBox pins, at the version agents run now: the newer one the daemon
// recorded for it, or the pin.
func (m *Manager) leadSpec(ctx context.Context, pin string) string {
	if m.Store == nil {
		return pin
	}
	overrides, err := m.Store.ToolOverrides(ctx)
	if err != nil {
		m.logf("Reading the tool versions agents run: %v; the project chat runs %s", err, pin)
		return pin
	}
	return image.Overrides(overrides).Apply([]image.Tool{{Spec: pin}})[0].Spec
}

// leadNPMPackage is leadSpec for an npm package as leadNPMTools names it
// (name@version, which mise calls npm:name@version).
func (m *Manager) leadNPMPackage(ctx context.Context, pkg string) string {
	return strings.TrimPrefix(m.leadSpec(ctx, "npm:"+pkg), "npm:")
}

// LeadPackage is the adapter a lead on tool runs, as mise names it, at the
// version it runs now: for the Home chat on the user's computer, whose helper
// installs it there (homehost.Spec.Package).
func (m *Manager) LeadPackage(ctx context.Context, tool string) string {
	return m.leadSpec(ctx, ChatAdapters[tool].Package)
}

// leadAutoUpdated is what UpdateLeadTools moves on for a tool: the adapter,
// as tools.txt names it, and the command its package installs.
var leadAutoUpdated = map[string]npmTool{
	"claude": {strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:"), ChatAdapters["claude"].Command},
	"codex":  leadNPMTools["codex"],
}

// UpdateLeadTools moves the adapter leads on tool ("claude" or "codex") run
// in AgentBox's tools directory to the version agents run now (leadSpec):
// past the pin to the one "Keep … up to date" recorded, or back to the pin
// once it is turned off. Only an adapter AgentBox installed is moved; one it
// never installed gets that version from the first chat that needs it. It
// says whether it changed anything; a failure leaves the one in use.
func (m *Manager) UpdateLeadTools(ctx context.Context, tool string, log io.Writer) (changed bool, err error) {
	t, ok := leadAutoUpdated[tool]
	if !ok {
		return false, nil
	}
	installed := m.npmVersion(t.pkg)
	pkg := m.leadNPMPackage(ctx, t.pkg)
	want := pinnedVersion(pkg)
	if installed == "" || installed == want {
		return false, nil
	}
	name := ChatAdapters[tool].Tool
	_, _ = fmt.Fprintf(log, "==> Moving the project chats' %s adapter from %s to %s\n", name, installed, want)
	ctx, cancel := context.WithTimeout(ctx, hostInstallTimeout)
	defer cancel()
	status := func(detail string) { _, _ = fmt.Fprintf(log, "==> %s\n", detail) }
	if tool == "claude" {
		err = m.installAdapter(ctx, status, "npm:"+pkg, false)
	} else {
		var nodeBin string
		if nodeBin, err = m.ensureNode(ctx, status); err == nil {
			err = m.installNPMTool(ctx, nodeBin, pkg, t.bin, false)
		}
	}
	if err != nil {
		_, _ = fmt.Fprintf(log, "==> %v\n==> Project chats keep %s's adapter %s\n", err, name, installed)
		return false, fmt.Errorf("moving the project chats' %s adapter to %s: %w", name, want, err)
	}
	_, _ = fmt.Fprintf(log, "==> Project chats run %s's adapter %s from their next turn\n", name, want)
	return true, nil
}

// LeadToolVersion is the version of tool a lead runs from AgentBox's tools
// directory, "" when AgentBox installed none there: for Claude Code, the one
// its adapter's Agent SDK carries; for Codex, its adapter's.
func (m *Manager) LeadToolVersion(tool string) string {
	t, ok := leadAutoUpdated[tool]
	if !ok || m.npmVersion(t.pkg) == "" {
		return ""
	}
	if tool == "claude" {
		if dir := findSDK(m.toolsPrefix().nodeModules()); dir != "" {
			if v := manifestField(dir, "claudeCodeVersion"); v != "" {
				return v
			}
		}
	}
	return m.npmVersion(t.pkg)
}

// findSDK is where Node would find the Agent SDK in an npm tree: under the
// adapter, or hoisted.
func findSDK(nodeModules string) string {
	pkg := strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:")
	adapterDir := filepath.Join(nodeModules, filepath.FromSlash(pkg[:strings.LastIndex(pkg, "@")]))
	for _, dir := range []string{
		filepath.Join(adapterDir, "node_modules", filepath.FromSlash(claudeSDK)),
		filepath.Join(nodeModules, filepath.FromSlash(claudeSDK)),
	} {
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
	}
	return ""
}

// manifestField is a string field of the package.json in dir, "" without one.
func manifestField(dir, field string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return ""
	}
	var manifest map[string]any
	if json.Unmarshal(raw, &manifest) != nil {
		return ""
	}
	v, _ := manifest[field].(string)
	return v
}

// claudeVersionOutput is what `claude --version` answers: "2.1.353 (Claude Code)".
var claudeVersionOutput = regexp.MustCompile(`^\d+\.\d+\.\d+`)

// claudeSDKRuns runs the Claude Code the Agent SDK in an npm tree carries
// with --version, which is tools.txt's check for Claude Code: a release that
// can't start on this machine doesn't go live.
func (m *Manager) claudeSDKRuns(ctx context.Context, nodeModules string) error {
	pkg := strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:")
	adapterDir := filepath.Join(nodeModules, filepath.FromSlash(pkg[:strings.LastIndex(pkg, "@")]))
	var claude string
	for _, name := range claudeSDKPlatforms() {
		for _, dir := range []string{
			filepath.Join(adapterDir, "node_modules", filepath.FromSlash(name)),
			filepath.Join(nodeModules, filepath.FromSlash(name)),
		} {
			if claude == "" && usable(filepath.Join(dir, "claude")) {
				claude = filepath.Join(dir, "claude")
			}
		}
	}
	if claude == "" {
		return fmt.Errorf("the Claude Agent SDK has no Claude Code for this machine")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, "--version")
	cmd.Env = m.installEnv()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("its Claude Code doesn't run: %s --version: %w: %s", claude, err, tail(out.String()))
	}
	if !claudeVersionOutput.MatchString(strings.TrimSpace(out.String())) {
		return fmt.Errorf("its Claude Code doesn't run: %s --version answered %q", claude, tail(out.String()))
	}
	return nil
}

// LeadToolsBehind reports whether UpdateLeadTools has something to do for
// tool: an adapter AgentBox installed, at another version than agents run.
func (m *Manager) LeadToolsBehind(ctx context.Context, tool string) bool {
	t, ok := leadAutoUpdated[tool]
	if !ok {
		return false
	}
	installed := m.npmVersion(t.pkg)
	return installed != "" && installed != pinnedVersion(m.leadNPMPackage(ctx, t.pkg))
}
