package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/paths"
)

// fakeNPM is an npm that installs name@version as a package with a bin of
// the name's last part, beside whatever the prefix has, and records it in the
// prefix's package.json; with fail set it writes half a package and fails.
func fakeNPM(t *testing.T, dir string, fail bool) string {
	t.Helper()
	npm := filepath.Join(dir, "npm")
	exit := ""
	if fail {
		exit = `: > "$prefix/node_modules/$name/package.json"; echo "npm ERR! network" >&2; exit 1`
	}
	writeExec(t, npm, fmt.Sprintf(`#!/bin/sh
while [ "$1" != --prefix ]; do shift; done
prefix=$2 pkg=$3
name=${pkg%%@*}
case $pkg in @*) name=@${pkg#@}; name=${name%%@*};; esac
version=${pkg##*@}
mkdir -p "$prefix/node_modules/.bin" "$prefix/node_modules/$name"
%s
printf '{"name":"%%s","version":"%%s"}' "$name" "$version" > "$prefix/node_modules/$name/package.json"
printf '#!/bin/sh\n' > "$prefix/node_modules/$name/cli"
chmod +x "$prefix/node_modules/$name/cli"
ln -sf "../$name/cli" "$prefix/node_modules/.bin/${name##*/}"
printf '{"dependencies":{"%%s":"%%s"}}' "$name" "$version" > "$prefix/package.json"
`, exit))
	return npm
}

func installFake(t *testing.T, p npmPrefix, npm, pkg string, fresh bool) error {
	t.Helper()
	bin := pkg[strings.LastIndex(pkg[:strings.LastIndex(pkg, "@")], "/")+1 : strings.LastIndex(pkg, "@")]
	return p.install(context.Background(), npmInstall{
		NPM: npm, Env: os.Environ(), Pkg: pkg, What: pkg, Fresh: fresh,
		Check: func(nodeModules string) error {
			if !usable(filepath.Join(nodeModules, ".bin", bin)) {
				return fmt.Errorf("%s isn't there", bin)
			}
			return nil
		},
	})
}

// An install goes live whole, through a symlink, marked complete, and a
// second one keeps the first one's package: a chat running from the old tree
// still finds its files.
func TestAnNPMInstallGoesLiveWholeAndKeepsWhatWasThere(t *testing.T) {
	p := npmPrefix{root: t.TempDir()}
	npm := fakeNPM(t, t.TempDir(), false)
	if err := installFake(t, p, npm, "codex@1.0.0", false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(p.nodeModules())
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("node_modules = %v, %v; want a symlink to the install", info, err)
	}
	first, complete := p.current()
	if !complete {
		t.Fatalf("current() = %s, not marked complete", first)
	}
	oldCLI := filepath.Join(first, "node_modules", "codex", "cli")

	if err := installFake(t, p, npm, "gemini@2.0.0", false); err != nil {
		t.Fatal(err)
	}
	for _, bin := range []string{"codex", "gemini"} {
		if !usable(filepath.Join(p.nodeModules(), ".bin", bin)) {
			t.Errorf("%s isn't installed after the second install", bin)
		}
	}
	if second, _ := p.current(); second == first {
		t.Errorf("the second install went into %s, the tree in use", first)
	}
	if !usable(oldCLI) {
		t.Errorf("%s went away: a chat started from the first install can't run any more", oldCLI)
	}
	if err := p.problem(); err != nil {
		t.Errorf("problem() = %v, want none", err)
	}
}

// An npm that fails halfway leaves the tree in use as it was, and nothing of
// its own behind.
func TestAFailedNPMInstallNeverGoesLive(t *testing.T) {
	p := npmPrefix{root: t.TempDir()}
	if err := installFake(t, p, fakeNPM(t, t.TempDir(), false), "codex@1.0.0", false); err != nil {
		t.Fatal(err)
	}
	before, _ := p.current()
	err := installFake(t, p, fakeNPM(t, t.TempDir(), true), "gemini@2.0.0", false)
	if err == nil || !strings.Contains(err.Error(), "network") {
		t.Fatalf("install = %v, want npm's failure", err)
	}
	if after, complete := p.current(); after != before || !complete {
		t.Errorf("current() = %s (complete %v), want %s as before", after, complete, before)
	}
	entries, _ := os.ReadDir(p.installs())
	if len(entries) != 1 {
		t.Errorf("installs = %d, want only the one in use", len(entries))
	}
}

// The machine went down before npm's files reached the disk, as a Mac's VM
// did: the adapter's version reads right and its command is there, but the
// prefix's package.json and the SDK's platform package are empty. The next
// chat finds it and installs again, from nothing of the broken tree.
func TestAnAdapterInstallThatNeverReachedTheDiskIsInstalledAgain(t *testing.T) {
	m := &Manager{Paths: paths.Paths{Data: t.TempDir()}}
	fakeNode(t, m.nodeDir())
	pkg := strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:")
	name := pkg[:strings.LastIndex(pkg, "@")]
	nm := filepath.Join(m.toolsHome(), "node_modules")
	platform := claudeSDKPlatforms()[0]
	for path, body := range map[string]string{
		filepath.Join(m.toolsHome(), "package.json"):              "",
		filepath.Join(nm, name, "package.json"):                   fmt.Sprintf(`{"version":%q}`, pinnedVersion(pkg)),
		filepath.Join(nm, claudeSDK, "package.json"):              `{"name":"sdk"}`,
		filepath.Join(nm, platform, "package.json"):               "",
		filepath.Join(nm, platform, "claude"):                     "",
		filepath.Join(nm, ".bin", ChatAdapters["claude"].Command): "#!/usr/bin/env node\n",
	} {
		writeExec(t, path, body)
	}
	if err := m.toolsPrefix().problem(); err == nil {
		t.Fatal("problem() = nil for a tree with empty package.json files")
	}
	var said []string
	got, err := m.ensureAdapter(context.Background(), func(s string) { said = append(said, s) })
	if err != nil {
		t.Fatal(err)
	}
	if got != m.adapterPath() {
		t.Errorf("ensureAdapter() = %s, want %s", got, m.adapterPath())
	}
	if len(said) == 0 || !strings.Contains(said[0], "again") {
		t.Errorf("status = %q, want it to say the adapter is installed again", said)
	}
	if err := claudeSDKProblem(nm); err != nil {
		t.Errorf("after the repair: %v", err)
	}
	if err := m.toolsPrefix().problem(); err != nil {
		t.Errorf("after the repair: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.toolsHome(), "package.json")); err == nil {
		t.Error("the broken package.json is still in the tools directory")
	}
	// Installed whole, it is taken as it is from now on.
	said = nil
	if _, err := m.ensureAdapter(context.Background(), func(s string) { said = append(said, s) }); err != nil || len(said) != 0 {
		t.Errorf("second ensureAdapter() = %v, said %q; want nothing to do", err, said)
	}
}

func TestClaudeSDKProblemFindsWhatACrashLeavesEmpty(t *testing.T) {
	pkg := strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:")
	name := pkg[:strings.LastIndex(pkg, "@")]
	platform := claudeSDKPlatforms()[0]
	whole := map[string]string{
		filepath.Join(name, "package.json"):      `{}`,
		filepath.Join(claudeSDK, "package.json"): `{}`,
		filepath.Join(platform, "package.json"):  `{}`,
		filepath.Join(platform, "claude"):        "binary",
	}
	write := func(nm string, files map[string]string) {
		for rel, body := range files {
			writeExec(t, filepath.Join(nm, rel), body)
		}
	}
	nm := t.TempDir()
	write(nm, whole)
	if err := claudeSDKProblem(nm); err != nil {
		t.Fatalf("a whole install: %v", err)
	}
	for broken := range whole {
		nm := t.TempDir()
		write(nm, whole)
		writeExec(t, filepath.Join(nm, broken), "")
		if err := claudeSDKProblem(nm); err == nil || !strings.Contains(err.Error(), broken) {
			t.Errorf("%s empty: %v, want it named", broken, err)
		}
	}
	// The SDK nested under the adapter, as npm does when it can't hoist it.
	nm = t.TempDir()
	nested := map[string]string{}
	for rel, body := range whole {
		if rel != filepath.Join(name, "package.json") {
			rel = filepath.Join(name, "node_modules", rel)
		}
		nested[rel] = body
	}
	write(nm, nested)
	if err := claudeSDKProblem(nm); err != nil {
		t.Errorf("SDK under the adapter: %v", err)
	}
}

func TestNodeProblemTrustsOnlyACompleteInstall(t *testing.T) {
	dir := t.TempDir()
	writeExec(t, filepath.Join(dir, "bin", "node"), "")
	if nodeProblem(dir) == nil {
		t.Error("an empty node binary passes")
	}
	writeExec(t, filepath.Join(dir, "bin", "node"), "binary")
	writeExec(t, filepath.Join(dir, "lib", "node_modules", "npm", "package.json"), "")
	if nodeProblem(dir) == nil {
		t.Error("npm with an empty package.json passes")
	}
	writeExec(t, filepath.Join(dir, npmCompleteMark), "")
	if err := nodeProblem(dir); err != nil {
		t.Errorf("an install marked complete: %v", err)
	}
}

// writeClaudeTree lays out the adapter, the Agent SDK (with its exports, which
// is what require.resolve goes by) and its platform package as npm installs
// them, in m's tools directory, through an install marked complete.
func writeClaudeTree(t *testing.T, m *Manager) (platformDir string) {
	t.Helper()
	pkg := strings.TrimPrefix(ChatAdapters["claude"].Package, "npm:")
	name := pkg[:strings.LastIndex(pkg, "@")]
	gen := filepath.Join(m.toolsPrefix().installs(), "install-1")
	nm := filepath.Join(gen, "node_modules")
	platformDir = filepath.Join(nm, claudeSDKPlatforms()[0])
	for path, body := range map[string]string{
		filepath.Join(gen, "package.json"):                        fmt.Sprintf(`{"dependencies":{%q:%q}}`, name, pinnedVersion(pkg)),
		filepath.Join(gen, npmCompleteMark):                       pkg,
		filepath.Join(nm, name, "package.json"):                   fmt.Sprintf(`{"name":%q,"version":%q,"bin":{"claude-agent-acp":"dist/index.js"}}`, name, pinnedVersion(pkg)),
		filepath.Join(nm, name, "dist", "index.js"):               "#!/usr/bin/env node\n",
		filepath.Join(nm, claudeSDK, "package.json"):              `{"name":"@anthropic-ai/claude-agent-sdk","type":"module","exports":{".":{"types":"./sdk.d.ts","default":"./sdk.mjs"}}}`,
		filepath.Join(nm, claudeSDK, "sdk.mjs"):                   "export {}\n",
		filepath.Join(platformDir, "package.json"):                `{"name":"platform","files":["claude"]}`,
		filepath.Join(platformDir, "claude"):                      "binary",
		filepath.Join(nm, ".bin", ChatAdapters["claude"].Command): "#!/usr/bin/env node\n",
	} {
		writeExec(t, path, body)
	}
	if err := os.Symlink(filepath.Join(npmInstallsDir, "install-1", "node_modules"), m.toolsPrefix().nodeModules()); err != nil {
		t.Fatal(err)
	}
	return platformDir
}

// The doctor asks Node where Claude Code is, as the SDK would, and names the
// file a crash left empty, even in an install marked complete.
func TestClaudeInstallProblemAsksNode(t *testing.T) {
	if onPath("node") == "" {
		t.Skip("no node on the PATH")
	}
	m := &Manager{Paths: paths.Paths{Data: t.TempDir()}}
	if err := m.ClaudeInstallProblem(context.Background()); err != nil {
		t.Fatalf("nothing installed: %v, want nothing to check", err)
	}
	platform := writeClaudeTree(t, m)
	if err := m.ClaudeInstallProblem(context.Background()); err != nil {
		t.Fatalf("a whole install: %v", err)
	}
	for _, file := range []string{"package.json", "claude"} {
		writeExec(t, filepath.Join(platform, file), "")
		err := m.ClaudeInstallProblem(context.Background())
		if err == nil || !strings.Contains(err.Error(), filepath.Join(platform, file)+" is empty") {
			t.Errorf("%s empty: %v, want it named", file, err)
		}
		writeExec(t, filepath.Join(platform, file), `{}`)
	}
	if err := os.RemoveAll(platform); err != nil {
		t.Fatal(err)
	}
	if err := m.ClaudeInstallProblem(context.Background()); err == nil || !strings.Contains(err.Error(), "find Claude Code") {
		t.Errorf("no platform package: %v", err)
	}
}

// A later daemon's first install deletes the old installs, never the one in
// use, even with the tools directory reached through a symlink, as a Mac's
// temporary directory is.
func TestTheSweepKeepsTheInstallInUse(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "tools")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	p := npmPrefix{root: link}
	npm := fakeNPM(t, t.TempDir(), false)
	if err := installFake(t, p, npm, "codex@1.0.0", false); err != nil {
		t.Fatal(err)
	}
	if err := installFake(t, p, npm, "gemini@2.0.0", false); err != nil {
		t.Fatal(err)
	}
	inUse, _ := p.current()
	npmSwept.Delete(p.root) // as a new daemon
	p.sweep()
	entries, _ := os.ReadDir(p.installs())
	if len(entries) != 1 || filepath.Join(p.installs(), entries[0].Name()) != inUse {
		t.Errorf("after the sweep: %v, want only %s", entries, inUse)
	}
	if !usable(filepath.Join(p.nodeModules(), ".bin", "codex")) || !usable(filepath.Join(p.nodeModules(), ".bin", "gemini")) {
		t.Error("the sweep took the tools in use")
	}
}
