package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/image"
	"agentbox/internal/state"
)

// fakeNPM answers npm's latest tag with versions, by package.
func fakeNPM(t *testing.T, versions map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, ok := versions[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/latest")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"name":"x","version":"` + v + `"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

var newerClaude = map[string]string{"@anthropic-ai/claude-code": "99.1.0", "@agentclientprotocol/claude-agent-acp": "99.0.0"}

// movedTools are the pinned tools with Claude Code and its adapter at
// newerClaude's versions.
func movedTools() []image.Tool {
	return image.Overrides{"claude": "99.1.0", "npm:@agentclientprotocol/claude-agent-acp": "99.0.0"}.Apply(image.ToolsFor(image.Components{}))
}

// waitToolUpdate polls Settings until the check that is running has ended.
func waitToolUpdate(t *testing.T, d testDaemon) api.ToolAutoUpdate {
	t.Helper()
	return waitToolUpdateOf(t, d, func(s api.Settings) api.ToolAutoUpdate { return s.ClaudeCodeUpdate })
}

// waitToolUpdateOf is waitToolUpdate for the tool pick reads from Settings.
func waitToolUpdateOf(t *testing.T, d testDaemon, pick func(api.Settings) api.ToolAutoUpdate) api.ToolAutoUpdate {
	t.Helper()
	deadline := time.Now().Add(patience)
	for {
		s, err := d.client.Settings(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if u := pick(s); !u.Checking && u.CheckedAt != nil {
			return u
		}
		if time.Now().After(deadline) {
			t.Fatalf("the check never ended: %+v", pick(s))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Turned on, the daemon finds newer versions on npm and moves the base image
// to them in place, records them without touching tools.txt, and Setup calls
// the image up to date with them. Turned off, it forgets them.
func TestKeepClaudeCodeUpToDate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	pinned := image.ToolsFor(image.Components{})
	moved := movedTools()
	extra := withNext + `  rename) [ "$2" = agentbox-base-next ] && touch "$INCUS_LOG.updated" ;;
`
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(pinned), toolSpecs(pinned), extra,
		imageConfig(image.Version, image.Components{}, image.ToolsVersion(moved), toolSpecs(moved))),
		testConfig{npmRegistry: fakeNPM(t, newerClaude).URL})

	s, err := d.client.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pin := image.Overrides(nil).Version("claude")
	// Nobody chose: it's on, and the first check ran as the daemon started.
	if u := s.ClaudeCodeUpdate; !u.On || u.Pinned != pin {
		t.Fatalf("by default: %+v", u)
	}
	u := waitToolUpdate(t, d)
	if u.Installed != "99.1.0" || u.Latest != "99.1.0" || u.Error != "" || u.Pinned != pin {
		t.Errorf("after the update: %+v", u)
	}
	log := incusLog(t, root)
	for _, want := range []string{"copy agentbox-base/ready agentbox-base-next", "rename agentbox-base-next agentbox-base"} {
		if !ranLine(log, want) {
			t.Errorf("the update never ran incus %s:\n%s", want, strings.Join(log, "\n"))
		}
	}
	if o, _ := d.srv.store.ToolOverrides(ctx); o["claude"] != "99.1.0" || o["npm:@agentclientprotocol/claude-agent-acp"] != "99.0.0" {
		t.Errorf("recorded %v", o)
	}
	if got := setupCheck(t, d, "image"); got.Status != api.SetupOK {
		t.Errorf("Setup after the update: %+v", got)
	}
	d.srv.jobs.wait()

	// Checking again finds nothing newer: no second update.
	before := len(incusLog(t, root))
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{CheckClaudeCode: true}); err != nil {
		t.Fatal(err)
	}
	if u := waitToolUpdate(t, d); u.Error != "" || u.Installed != "99.1.0" {
		t.Errorf("checking again: %+v", u)
	}
	if after := incusLog(t, root); ranLine(after[before:], "copy ") {
		t.Error("checking again updated the image again")
	}

	off := false
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{ClaudeCodeAutoUpdate: &off}); err != nil {
		t.Fatal(err)
	}
	if o, _ := d.srv.store.ToolOverrides(ctx); len(o) != 0 {
		t.Errorf("turned off, it still runs %v", o)
	}
}

// When the new versions fail their checks, the base keeps the ones it has,
// nothing is recorded, Settings says why, and Setup asks for no rebuild.
func TestAFailedClaudeCodeUpdateKeepsTheBase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	pinned := image.ToolsFor(image.Components{})
	extra := withNext + `  exec) echo "claude@99.1.0 doesn't work" >&2; exit 1 ;;
`
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(pinned), toolSpecs(pinned), extra, ""),
		testConfig{npmRegistry: fakeNPM(t, newerClaude).URL})
	on := true
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{ClaudeCodeAutoUpdate: &on}); err != nil {
		t.Fatal(err)
	}
	u := waitToolUpdate(t, d)
	if u.Error == "" || u.Installed != image.Overrides(nil).Version("claude") || u.Latest != "99.1.0" {
		t.Errorf("after the update failed: %+v", u)
	}
	if o, _ := d.srv.store.ToolOverrides(ctx); len(o) != 0 {
		t.Errorf("a failed update recorded %v", o)
	}
	for _, l := range incusLog(t, root) {
		if strings.HasPrefix(l, "rename agentbox-base") {
			t.Errorf("the base image was swapped: incus %s", l)
		}
	}
	if got := setupCheck(t, d, "image"); got.Status != api.SetupOK {
		t.Errorf("Setup after a failed update: %+v", got)
	}
	d.srv.jobs.wait()
}

// npm out of reach is a failed check, said in Settings, and changes nothing.
func TestClaudeCodeCheckOffline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), imageIncus(image.Version, image.Components{}))
	on := true
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{ClaudeCodeAutoUpdate: &on}); err != nil {
		t.Fatal(err)
	}
	if u := waitToolUpdate(t, d); !strings.Contains(u.Error, "asking npm for the newest @anthropic-ai/claude-code") || u.Latest != "" {
		t.Errorf("offline: %+v", u)
	}
}

// A user who turned it off keeps it off when the daemon starts: no check runs.
func TestClaudeCodeAutoUpdateOffSurvivesStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	pinned := image.ToolsFor(image.Components{})
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(pinned), toolSpecs(pinned), withNext, ""),
		testConfig{npmRegistry: fakeNPM(t, newerClaude).URL, setup: func(srv *Server) {
			if err := srv.store.SetFlag(ctx, state.SettingClaudeCodeAutoUpdate, false); err != nil {
				t.Error(err)
			}
		}})
	s, err := d.client.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u := s.ClaudeCodeUpdate; u.On || u.Checking {
		t.Fatalf("explicitly off: %+v", u)
	}
	if got := d.srv.beginToolCheck(ctx, claudeAutoUpdate); got {
		t.Error("a check began while it's off")
	}
}

func codexOf(s api.Settings) api.ToolAutoUpdate { return s.CodexUpdate }

// Keeping Codex up to date is on by default, like Claude Code's, and moves
// Codex and codex-acp on npm's newest the same way.
func TestKeepCodexUpToDate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	pinned := image.ToolsFor(image.Components{})
	moved := image.Overrides{"codex": "99.1.0", "npm:@agentclientprotocol/codex-acp": "99.0.0"}.Apply(pinned)
	extra := withNext + `  rename) [ "$2" = agentbox-base-next ] && touch "$INCUS_LOG.updated" ;;
`
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(pinned), toolSpecs(pinned), extra,
		imageConfig(image.Version, image.Components{}, image.ToolsVersion(moved), toolSpecs(moved))),
		testConfig{npmRegistry: fakeNPM(t, map[string]string{
			"@openai/codex": "99.1.0", "@agentclientprotocol/codex-acp": "99.0.0",
			"@anthropic-ai/claude-code": image.Overrides(nil).Version("claude"), "@agentclientprotocol/claude-agent-acp": image.Overrides(nil).Version("npm:@agentclientprotocol/claude-agent-acp"),
		}).URL})
	s, err := d.client.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u := s.CodexUpdate; !u.On || u.Pinned != image.Overrides(nil).Version("codex") {
		t.Fatalf("by default: %+v", u)
	}
	u := waitToolUpdateOf(t, d, codexOf)
	if u.Installed != "99.1.0" || u.Latest != "99.1.0" || u.Error != "" {
		t.Errorf("after the update: %+v", u)
	}
	if !ranLine(incusLog(t, root), "rename agentbox-base-next agentbox-base") {
		t.Error("the update never swapped the base")
	}
	o, _ := d.srv.store.ToolOverrides(ctx)
	if o["codex"] != "99.1.0" || o["npm:@agentclientprotocol/codex-acp"] != "99.0.0" || o["claude"] != "" {
		t.Errorf("recorded %v", o)
	}
	d.srv.jobs.wait()
}

// Versions put in tool_versions by hand, which the base already runs, become
// Codex's own recorded versions at its first check, whatever Claude Code's
// setting does, and a pin that has caught up with one just stops it counting.
func TestCodexTakesOverRecordedVersions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	pinned := image.ToolsFor(image.Components{})
	hand := image.Overrides{"codex": "99.1.0", "npm:@agentclientprotocol/codex-acp": "99.0.0"}
	moved := hand.Apply(pinned)
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(moved), toolSpecs(moved), withNext, ""),
		testConfig{npmRegistry: fakeNPM(t, map[string]string{
			"@openai/codex": "99.1.0", "@agentclientprotocol/codex-acp": "99.0.0",
			"@anthropic-ai/claude-code": image.Overrides(nil).Version("claude"), "@agentclientprotocol/claude-agent-acp": image.Overrides(nil).Version("npm:@agentclientprotocol/claude-agent-acp"),
		}).URL, setup: func(srv *Server) {
			for name, v := range hand {
				if err := srv.store.SetToolVersion(ctx, state.ToolVersion{Name: name, Version: v}); err != nil {
					t.Error(err)
				}
			}
		}})
	u := waitToolUpdateOf(t, d, codexOf)
	if u.Installed != "99.1.0" || u.Latest != "99.1.0" || u.Error != "" {
		t.Errorf("after the first check: %+v", u)
	}
	if o, _ := d.srv.store.ToolOverrides(ctx); o["codex"] != "99.1.0" || o["npm:@agentclientprotocol/codex-acp"] != "99.0.0" {
		t.Errorf("the recorded versions changed: %v", o)
	}
	if ranLine(incusLog(t, root), "copy ") {
		t.Error("the base already runs them, yet it was copied")
	}

	// Claude Code's setting off, then on, leaves Codex's versions alone.
	for _, on := range []bool{false, true} {
		if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{ClaudeCodeAutoUpdate: &on}); err != nil {
			t.Fatal(err)
		}
		if on {
			waitToolUpdate(t, d)
		}
		d.srv.jobs.wait()
		if o, _ := d.srv.store.ToolOverrides(ctx); o["codex"] != "99.1.0" || o["npm:@agentclientprotocol/codex-acp"] != "99.0.0" {
			t.Fatalf("Claude Code's setting (on=%v) changed Codex's versions: %v", on, o)
		}
	}

	// A pin that catches up: a recorded version at it is no override, so the
	// spec stays the pin's.
	pin := image.Overrides(nil).Version("codex")
	if got, want := (image.Overrides{"codex": pin}).Spec("codex"), image.Pin("codex"); got != want {
		t.Fatalf("a recorded version at the pin gives %s, not %s", got, want)
	}
}

// Turning Codex's setting off forgets Codex's versions and nobody else's.
func TestCodexOffKeepsClaudeVersions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), imageIncus(image.Version, image.Components{}))
	// The daemon's first checks write these rows as they read them: over.
	waitToolUpdate(t, d)
	waitToolUpdateOf(t, d, codexOf)
	rows := map[string]string{"claude": "99.1.0", "codex": "99.1.0", "npm:@agentclientprotocol/codex-acp": "99.0.0"}
	for name, v := range rows {
		if err := d.srv.store.SetToolVersion(ctx, state.ToolVersion{Name: name, Version: v}); err != nil {
			t.Fatal(err)
		}
	}
	off := false
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{CodexAutoUpdate: &off}); err != nil {
		t.Fatal(err)
	}
	if o, _ := d.srv.store.ToolOverrides(ctx); len(o) != 1 || o["claude"] != "99.1.0" {
		t.Errorf("after turning Codex's off: %v", o)
	}
}

// writeLeadCodex lays out, in the tools directory under data, Codex's adapter
// at version as a lead's first chat installs it, and a Node of AgentBox's own
// whose npm installs any package the same way.
func writeLeadCodex(t *testing.T, data, version string) {
	t.Helper()
	tools := filepath.Join(data, "tools")
	files := map[string]string{
		"node/.agentbox-complete": "",
		"node/bin/node":           "#!/bin/sh\n",
		"node/bin/npm": `#!/bin/sh
while [ "$1" != --prefix ]; do shift; done
prefix=$2 pkg=$3
version=${pkg##*@}
name=@${pkg#@}; name=${name%@*}
rm -rf "$prefix/node_modules/$name" "$prefix/node_modules/.bin/${name##*/}" "$prefix/package.json"
mkdir -p "$prefix/node_modules/.bin" "$prefix/node_modules/$name"
printf '{"name":"%s","version":"%s"}' "$name" "$version" > "$prefix/node_modules/$name/package.json"
printf '#!/bin/sh\n' > "$prefix/node_modules/$name/cli"; chmod +x "$prefix/node_modules/$name/cli"
ln -s "../$name/cli" "$prefix/node_modules/.bin/${name##*/}"
printf '{"dependencies":{"%s":"%s"}}' "$name" "$version" > "$prefix/package.json"
`,
		"node_modules/@agentclientprotocol/codex-acp/package.json": `{"name":"@agentclientprotocol/codex-acp","version":"` + version + `"}`,
		"node_modules/.bin/codex-acp":                              "#!/bin/sh\n",
		"package.json":                                             `{"dependencies":{"@agentclientprotocol/codex-acp":"` + version + `"}}`,
	}
	for rel, body := range files {
		path := filepath.Join(tools, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// The update moves the adapter a Codex lead runs on the host too, once the
// agents have theirs, and Settings shows what project chats run; turned off,
// it goes back to the pin.
func TestKeepCodexUpToDateMovesLeads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	pin := image.Overrides(nil).Version("npm:@agentclientprotocol/codex-acp")
	writeLeadCodex(t, filepath.Join(root, "data"), pin)
	pinned := image.ToolsFor(image.Components{})
	moved := image.Overrides{"codex": "99.1.0", "npm:@agentclientprotocol/codex-acp": "99.0.0"}.Apply(pinned)
	extra := withNext + `  rename) [ "$2" = agentbox-base-next ] && touch "$INCUS_LOG.updated" ;;
`
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(pinned), toolSpecs(pinned), extra,
		imageConfig(image.Version, image.Components{}, image.ToolsVersion(moved), toolSpecs(moved))),
		testConfig{npmRegistry: fakeNPM(t, map[string]string{
			"@openai/codex": "99.1.0", "@agentclientprotocol/codex-acp": "99.0.0",
			"@anthropic-ai/claude-code": image.Overrides(nil).Version("claude"), "@agentclientprotocol/claude-agent-acp": image.Overrides(nil).Version("npm:@agentclientprotocol/claude-agent-acp"),
		}).URL})
	u := waitToolUpdateOf(t, d, codexOf)
	if u.Installed != "99.1.0" || u.Leads != "99.0.0" || u.LeadsError != "" {
		t.Errorf("after the update: %+v", u)
	}
	d.srv.jobs.wait()

	off := false
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{CodexAutoUpdate: &off}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(patience)
	for {
		s, err := d.client.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if s.CodexUpdate.Leads == pin {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("turned off, leads run %+v, want the pin %s", s.CodexUpdate, pin)
		}
		time.Sleep(20 * time.Millisecond)
	}
	d.srv.jobs.wait()
}
