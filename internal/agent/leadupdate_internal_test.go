package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agentbox/internal/image"
	"agentbox/internal/paths"
	"agentbox/internal/state"
)

// leadToolsManager is a Manager whose tools directory has a Node of its own,
// whose npm installs the Claude Code adapter with the Agent SDK and a Claude
// Code that answers --version with what the file claudeSays holds ("" makes
// it fail), or any other package as fakeNPM does.
func leadToolsManager(t *testing.T) (m *Manager, claudeSays string) {
	t.Helper()
	m = &Manager{Paths: paths.Paths{Data: t.TempDir()}, Store: openInternalStore(t)}
	node := m.nodeDir()
	claudeSays = filepath.Join(t.TempDir(), "claude-says")
	writeExec(t, filepath.Join(node, npmCompleteMark), "")
	writeExec(t, filepath.Join(node, "bin", "node"), "#!/bin/sh\n")
	platform := claudeSDKPlatforms()[0]
	writeExec(t, filepath.Join(node, "bin", "npm"), fmt.Sprintf(`#!/bin/sh
while [ "$1" != --prefix ]; do shift; done
prefix=$2 pkg=$3
version=${pkg##*@}
name=${pkg%%@*}
case $pkg in @*) name=@${pkg#@}; name=${name%%@*};; esac
nm=$prefix/node_modules
# The stage is a hard-linked copy of the tree in use: replace files, as npm
# does, never write into them.
rm -rf "$nm/$name" "$nm/%[1]s" "$nm/%[2]s" "$nm/.bin/${name##*/}" "$prefix/package.json"
mkdir -p "$nm/.bin" "$nm/$name"
printf '{"name":"%%s","version":"%%s"}' "$name" "$version" > "$nm/$name/package.json"
printf '#!/bin/sh\n' > "$nm/$name/cli"; chmod +x "$nm/$name/cli"
ln -sf "../$name/cli" "$nm/.bin/${name##*/}"
if [ "$name" = @agentclientprotocol/claude-agent-acp ]; then
  mkdir -p "$nm/%[1]s" "$nm/%[2]s"
  printf '{"name":"%[1]s","version":"0.3.%%s","claudeCodeVersion":"2.1.%%s"}' "${version%%%%.*}" "${version%%%%.*}" > "$nm/%[1]s/package.json"
  printf '{"name":"%[2]s"}' > "$nm/%[2]s/package.json"
  printf '#!/bin/sh\nsays=$(cat %[3]s)\n[ -n "$says" ] || exit 1\necho "$says"\n' > "$nm/%[2]s/claude"
  chmod +x "$nm/%[2]s/claude"
fi
printf '{"dependencies":{"%%s":"%%s"}}' "$name" "$version" > "$prefix/package.json"
`, claudeSDK, platform, claudeSays))
	return m, claudeSays
}

func setToolVersions(t *testing.T, st *state.Store, versions map[string]string) {
	t.Helper()
	for name, v := range versions {
		if err := st.SetToolVersion(context.Background(), state.ToolVersion{Name: name, Version: v}); err != nil {
			t.Fatal(err)
		}
	}
}

const claudeAdapterName = "npm:@agentclientprotocol/claude-agent-acp"

// The daemon moves a lead's Claude Code adapter to the version agents were
// moved to, checking that its Claude Code runs; a release whose Claude Code
// doesn't run leaves the one in use, which a chat then starts on; turned off,
// it goes back to the pin.
func TestLeadsAdapterFollowsTheVersionAgentsRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, says := leadToolsManager(t)
	writeExec(t, says, "2.1.99 (Claude Code)")
	pin := pinnedVersion(ChatAdapters["claude"].Package)

	// Never installed: nothing to move, the first chat installs it.
	setToolVersions(t, m.Store, map[string]string{claudeAdapterName: "99.0.0"})
	if changed, err := m.UpdateLeadTools(ctx, "claude", io.Discard); changed || err != nil {
		t.Fatalf("with nothing installed: %v, %v", changed, err)
	}
	// Installed at the pin, by a chat before: the next chat moves it on.
	writeClaudeTree(t, m)
	if _, err := m.ensureAdapter(ctx, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if v := m.adapterVersion(); v != "99.0.0" {
		t.Fatalf("the chat runs %s, want the version agents run", v)
	}
	if !m.LeadToolInstalled(ctx, "claude") {
		t.Error("installed, but LeadToolInstalled says not")
	}

	// A newer one goes live.
	setToolVersions(t, m.Store, map[string]string{claudeAdapterName: "100.0.0"})
	writeExec(t, says, "2.1.100 (Claude Code)")
	if changed, err := m.UpdateLeadTools(ctx, "claude", io.Discard); !changed || err != nil {
		t.Fatalf("moving to 100.0.0: %v, %v", changed, err)
	}
	if v := m.adapterVersion(); v != "100.0.0" {
		t.Fatalf("leads have %s, want 100.0.0", v)
	}
	if changed, err := m.UpdateLeadTools(ctx, "claude", io.Discard); changed || err != nil {
		t.Errorf("again, with nothing newer: %v, %v", changed, err)
	}

	// One whose Claude Code doesn't start never goes live, and the chat
	// starts on the one it has.
	setToolVersions(t, m.Store, map[string]string{claudeAdapterName: "101.0.0"})
	writeExec(t, says, "")
	if _, err := m.UpdateLeadTools(ctx, "claude", io.Discard); err == nil || !strings.Contains(err.Error(), "doesn't run") {
		t.Fatalf("a broken release: %v, want its check's failure", err)
	}
	if v := m.adapterVersion(); v != "100.0.0" {
		t.Fatalf("a failed update left %s, want 100.0.0", v)
	}
	if path, err := m.ensureAdapter(ctx, func(string) {}); err != nil || path != m.adapterPath() {
		t.Fatalf("the chat after a failed update: %q, %v", path, err)
	}

	// Off: back to the pin.
	if err := m.Store.ForgetToolVersions(ctx, claudeAdapterName); err != nil {
		t.Fatal(err)
	}
	if changed, err := m.UpdateLeadTools(ctx, "claude", io.Discard); !changed || err != nil {
		t.Fatalf("back to the pin: %v, %v", changed, err)
	}
	if v := m.adapterVersion(); v != pin {
		t.Errorf("turned off, leads have %s, want the pin %s", v, pin)
	}
}

// Codex's adapter moves the same way, and the Home chat on the user's computer
// is sent the version too.
func TestLeadsCodexAdapterFollowsTheVersionAgentsRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := leadToolsManager(t)
	t0 := leadNPMTools["codex"]
	if _, _, err := m.ensureNPMTool(ctx, "codex", t0, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if v := m.LeadToolVersion(ctx, "codex"); v != pinnedVersion(t0.pkg) {
		t.Fatalf("installed %s, want the pin", v)
	}
	setToolVersions(t, m.Store, map[string]string{"npm:@agentclientprotocol/codex-acp": "99.0.0"})
	if changed, err := m.UpdateLeadTools(ctx, "codex", io.Discard); !changed || err != nil {
		t.Fatalf("moving Codex: %v, %v", changed, err)
	}
	if v := m.LeadToolVersion(ctx, "codex"); v != "99.0.0" {
		t.Errorf("leads run Codex's adapter %s, want 99.0.0", v)
	}
	if !m.LeadToolInstalled(ctx, "codex") {
		t.Error("installed, but LeadToolInstalled says not")
	}
	if got := m.LeadPackage(ctx, "codex"); got != "npm:@agentclientprotocol/codex-acp@99.0.0" {
		t.Errorf("the Home chat is sent %s", got)
	}
}

// fakeClaudeInstaller serves a Claude Code installer that, as claude.ai's
// does, puts the version it is given under HOME's .local/share/claude and
// links .local/bin/claude to it. That claude answers --version with its
// version, or with 0.0.0 while the file bad exists.
func fakeClaudeInstaller(t *testing.T) (url, bad string) {
	t.Helper()
	bad = filepath.Join(t.TempDir(), "bad")
	script := `set -e
v=$1
echo "$v" >>"$HOME/installs"
d="$HOME/.local/share/claude/versions"
mkdir -p "$d" "$HOME/.local/bin"
if [ -e ` + bad + ` ]; then says=0.0.0; else says=$v; fi
printf '#!/bin/sh\necho "%s (Claude Code)"\n' "$says" > "$d/$v"
chmod +x "$d/$v"
ln -sfn "$d/$v" "$HOME/.local/bin/claude"
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(script)) }))
	t.Cleanup(srv.Close)
	return srv.URL, bad
}

// Chats starting together run the installer once: it runs what it downloads
// from a path named after the version, which a second one would write over.
func TestChatsStartingTogetherInstallClaudeCodeOnce(t *testing.T) {
	t.Parallel()
	m := &Manager{Paths: paths.Paths{Data: t.TempDir()}, Store: openInternalStore(t)}
	m.claudeInstaller, _ = fakeClaudeInstaller(t)
	setToolVersions(t, m.Store, map[string]string{"claude": "99.1.0"})

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := m.ensureClaude(context.Background(), func(string) {}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	ran, err := os.ReadFile(filepath.Join(m.toolsHome(), "installs"))
	if err != nil || string(ran) != "99.1.0\n" {
		t.Errorf("the installer ran for %q (%v), want once", ran, err)
	}
}

// A lead's Claude Code, which its adapter runs in place of the SDK's own, is
// the version agents run: downloaded at it, moved on by the daemon once it
// checks out, kept when a newer one doesn't, and back on the pin when off.
func TestLeadsClaudeCodeFollowsTheVersionAgentsRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := &Manager{Paths: paths.Paths{Data: t.TempDir()}, Store: openInternalStore(t)}
	var bad string
	m.claudeInstaller, bad = fakeClaudeInstaller(t)
	versions := filepath.Join(m.toolsHome(), ".local", "share", "claude", "versions")

	setToolVersions(t, m.Store, map[string]string{"claude": "99.1.0"})
	path, err := m.ensureClaude(ctx, func(string) {})
	if err != nil || path != filepath.Join(versions, "99.1.0") {
		t.Fatalf("the first chat runs %q (%v), want the version agents run", path, err)
	}
	if v := m.LeadToolVersion(ctx, "claude"); v != "99.1.0" {
		t.Errorf("Settings says leads run %q", v)
	}
	if changed, err := m.UpdateLeadTools(ctx, "claude", io.Discard); changed || err != nil {
		t.Errorf("with nothing newer: %v, %v", changed, err)
	}

	setToolVersions(t, m.Store, map[string]string{"claude": "99.2.0"})
	if !m.LeadToolsBehind(ctx, "claude") {
		t.Error("a newer version recorded, and the leads aren't behind")
	}
	if changed, err := m.UpdateLeadTools(ctx, "claude", io.Discard); !changed || err != nil {
		t.Fatalf("moving to 99.2.0: %v, %v", changed, err)
	}
	if _, have := m.ownClaude(); have != "99.2.0" {
		t.Fatalf("claude links to %s, want 99.2.0", have)
	}

	// One that doesn't answer for its version never goes live.
	writeExec(t, bad, "")
	setToolVersions(t, m.Store, map[string]string{"claude": "99.3.0"})
	if _, err := m.UpdateLeadTools(ctx, "claude", io.Discard); err == nil {
		t.Fatal("a broken release went through")
	}
	if _, have := m.ownClaude(); have != "99.2.0" {
		t.Errorf("a failed update left claude on %s, want 99.2.0", have)
	}
	if _, err := os.Stat(filepath.Join(versions, "99.3.0")); err == nil {
		t.Error("the broken release was kept")
	}
	if path, err := m.ensureClaude(ctx, func(string) {}); err != nil || path != filepath.Join(versions, "99.2.0") {
		t.Errorf("the chat after a failed update runs %q (%v), want 99.2.0", path, err)
	}

	// Off: the pin, from the next chat or the daemon.
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if err := m.Store.ForgetToolVersions(ctx, "claude"); err != nil {
		t.Fatal(err)
	}
	pin := image.Overrides(nil).Version("claude")
	if path, err := m.ensureClaude(ctx, func(string) {}); err != nil || path != filepath.Join(versions, pin) {
		t.Errorf("turned off, the chat runs %q (%v), want the pin %s", path, err, pin)
	}
}
