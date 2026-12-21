package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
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
// What moves is the adapter and, for Claude Code, its binary. Claude Code's
// adapter carries the Agent SDK, which bundles a Claude Code of its own that
// lags the adapter's release; every Claude chat runs AgentBox's instead
// (CLAUDE_CODE_EXECUTABLE: ensureClaude on the host, claudeExecutableEnv in
// an agent), since the Claude Code is what decides the models a chat offers.
// The binary is installed beside the one in use, checked with --version,
// and only then linked (installClaude); a chat that started on the old one
// keeps running it. Codex's adapter has Codex built in.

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

// UpdateLeadTools moves what leads on tool ("claude" or "codex") run from
// AgentBox's tools directory, the adapter and Claude Code's binary, to the
// versions agents run now (leadSpec): past the pins to the ones "Keep … up to
// date" recorded, or back to the pins once it is turned off. Only what
// AgentBox installed is moved; what it never installed gets that version from
// the first chat that needs it. It says whether it changed anything; a
// failure leaves the one in use.
func (m *Manager) UpdateLeadTools(ctx context.Context, tool string, log io.Writer) (changed bool, err error) {
	t, ok := leadAutoUpdated[tool]
	if !ok {
		return false, nil
	}
	if tool == "claude" && m.claudeBehind(ctx) {
		want := m.claudeVersion(ctx)
		_, have := m.ownClaude()
		_, _ = fmt.Fprintf(log, "==> Moving the project chats' Claude Code from %s to %s\n", have, want)
		ictx, cancel := context.WithTimeout(ctx, hostInstallTimeout)
		_, err := m.installClaude(ictx, want)
		cancel()
		if err != nil {
			_, _ = fmt.Fprintf(log, "==> %v\n==> Project chats keep Claude Code %s\n", err, have)
			return false, fmt.Errorf("moving the project chats' Claude Code to %s: %w", want, err)
		}
		changed = true
	}
	more, err := m.updateLeadAdapter(ctx, tool, t, log)
	return changed || more, err
}

// claudeBehind reports whether AgentBox's own Claude Code on the host lacks
// the version agents run. One it never installed isn't behind.
func (m *Manager) claudeBehind(ctx context.Context) bool {
	real, _ := m.ownClaude()
	return real != "" && !usable(filepath.Join(filepath.Dir(real), m.claudeVersion(ctx)))
}

// updateLeadAdapter is UpdateLeadTools for tool's adapter, t.
func (m *Manager) updateLeadAdapter(ctx context.Context, tool string, t npmTool, log io.Writer) (changed bool, err error) {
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
// directory, "" when AgentBox installed none there: for Claude Code, the
// newest of its releases there at or below the one agents run (ensureClaude
// takes that one, or keeps the one it had); for Codex, its adapter's.
func (m *Manager) LeadToolVersion(ctx context.Context, tool string) string {
	if tool == "claude" {
		real, have := m.ownClaude()
		if real == "" {
			return ""
		}
		if want := m.claudeVersion(ctx); usable(filepath.Join(filepath.Dir(real), want)) {
			return want
		}
		return have
	}
	t, ok := leadAutoUpdated[tool]
	if !ok {
		return ""
	}
	return m.npmVersion(t.pkg)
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
	return installed != "" && installed != pinnedVersion(m.leadNPMPackage(ctx, t.pkg)) || tool == "claude" && m.claudeBehind(ctx)
}
