package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/image"
	"agentbox/internal/state"
)

// fakeClaudeMenu is the Claude Code project chats run, as far as its menu goes.
type fakeClaudeMenu struct {
	mu      sync.Mutex
	version string
	menu    []api.ChatOptionChoice
	err     error
	reads   int
	// hold, when set, is given each read, which waits until it is closed.
	hold chan chan struct{}
}

func (f *fakeClaudeMenu) set(version string, err error, menu ...api.ChatOptionChoice) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version, f.err, f.menu = version, err, menu
}

func (f *fakeClaudeMenu) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func (f *fakeClaudeMenu) install(s *Server) {
	s.claudeMenuVersion = func(context.Context) string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.version
	}
	s.claudeModels = func(context.Context) ([]api.ChatOptionChoice, error) {
		f.mu.Lock()
		f.reads++
		menu, err, hold := f.menu, f.err, f.hold
		f.hold = nil
		f.mu.Unlock()
		if hold != nil {
			answer := make(chan struct{})
			hold <- answer
			<-answer
		}
		return menu, err
	}
}

// refreshMenu is refreshClaudeMenu, done when it returns: the daemon's own
// loop may be at it already, and then does this one too.
func refreshMenu(t *testing.T, d testDaemon) {
	t.Helper()
	d.srv.refreshClaudeMenu(context.Background())
	for deadline := time.Now().Add(patience); d.srv.claudeMenuAsked.Load() > 0; {
		if time.Now().After(deadline) {
			t.Fatal("the refresh never ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func rememberMenu(t *testing.T, d testDaemon, menu ...api.ChatOptionChoice) {
	t.Helper()
	raw, err := json.Marshal(menu)
	if err == nil {
		err = d.srv.store.SetSetting(context.Background(), state.SettingClaudeModelChoices, string(raw))
	}
	if err != nil {
		t.Fatal(err)
	}
}

func choice(value, name string) api.ChatOptionChoice {
	return api.ChatOptionChoice{Value: value, Name: name}
}

func mustPatch(t *testing.T, d testDaemon, body string) api.Settings {
	t.Helper()
	out, err := patchSettings(t, d, body)
	if err != nil {
		t.Fatalf("PATCH %s: %v", body, err)
	}
	return out
}

func choiceNames(choices []api.ChatOptionChoice) (out []string) {
	for _, c := range choices {
		out = append(out, c.Name)
	}
	return out
}

// Once Claude Code moves on, the daemon reads its menu, and says which models
// are new: by name, since "opus" keeps its value when it moves to a new Opus.
func TestANewClaudeCodeRefreshesTheMenuAndAnnouncesItsModels(t *testing.T) {
	t.Parallel()
	claude := &fakeClaudeMenu{}
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: claude.install})
	rememberMenu(t, d, choice("default", "Default"), choice("opus", "Opus 5.5"), choice("haiku", "Haiku 5.5"))

	// A chat may restart on the new version, and remember its menu, before
	// the daemon has read it: the first read below makes the record of what
	// was there, so that costs no notice later.
	claude.set("2.1.353 0.118.0", nil, choice("default", "Default"), choice("opus", "Opus 5.5"), choice("haiku", "Haiku 5.5"))
	refreshMenu(t, d)
	if out := mustPatch(t, d, `{}`); len(out.NewClaudeModels) != 0 {
		t.Fatalf("the menu there already was announced: %+v", out.NewClaudeModels)
	}
	updated := []api.ChatOptionChoice{choice("default", "Default"), choice("opus", "Opus 5.6"), choice("haiku", "Haiku 5.5"), choice("lyric", "Lyric 1")}
	rememberMenu(t, d, updated...)
	claude.set("2.1.354 0.119.0", nil, updated...)
	events, stop := d.srv.events.subscribe()
	defer stop()
	refreshMenu(t, d)

	out := mustPatch(t, d, `{}`)
	if got := choiceNames(out.ClaudeModelChoices); !slices.Contains(got, "Opus 5.6") || slices.Contains(got, "Opus 5.5") {
		t.Errorf("the menu is %v", got)
	}
	// opus is what new agents start on by default: nothing to set.
	if want := []api.NewClaudeModel{{Value: "opus", Name: "Opus 5.6", Default: true}, {Value: "lyric", Name: "Lyric 1"}}; !slices.Equal(out.NewClaudeModels, want) {
		t.Errorf("announced %+v, want %+v", out.NewClaudeModels, want)
	}
	if out.DefaultClaudeModel != "" {
		t.Errorf("the default moved to %q by itself", out.DefaultClaudeModel)
	}
	// Among whatever else the daemon had to say.
	told := false
	for len(events) > 0 {
		told = (<-events).Type == api.EventSettings || told
	}
	if !told {
		t.Error("an open app was told nothing")
	}

	// The same versions are read once.
	reads := claude.count()
	refreshMenu(t, d)
	if claude.count() != reads {
		t.Error("the menu was read again though nothing moved")
	}

	// While the menu has the alias on another model, as a chat on an account
	// without the new one leaves it, its notice would be wrong; and an answer
	// to another model's notice isn't one to this.
	rememberMenu(t, d, choice("opus", "Opus 5.5"), choice("lyric", "Lyric 1"))
	if out = mustPatch(t, d, `{"dismissNewClaudeModel":"Opus 5.5"}`); len(out.NewClaudeModels) != 1 || out.NewClaudeModels[0].Value != "lyric" {
		t.Errorf("with opus on Opus 5.5 again: %+v", out.NewClaudeModels)
	}
	rememberMenu(t, d, updated...)

	// Making one the default answers its notice; the other is dismissed.
	out = mustPatch(t, d, `{"defaultClaudeModel":"lyric","defaultAgentContextWindow":"","dismissNewClaudeModel":"Lyric 1"}`)
	if len(out.NewClaudeModels) != 1 || out.NewClaudeModels[0].Default || out.DefaultClaudeModel != "lyric" {
		t.Errorf("after choosing Lyric: default %q, announced %+v", out.DefaultClaudeModel, out.NewClaudeModels)
	}
	mustPatch(t, d, `{"dismissNewClaudeModel":"Opus 5.6"}`)

	// Each is announced once, even when it goes and comes back.
	claude.set("2.1.355 0.119.0", nil, choice("default", "Default"), choice("opus", "Opus 5.5"))
	refreshMenu(t, d)
	claude.set("2.1.356 0.119.0", nil, updated...)
	refreshMenu(t, d)
	if out = mustPatch(t, d, `{}`); len(out.NewClaudeModels) != 0 {
		t.Errorf("announced again: %+v", out.NewClaudeModels)
	}
}

// Upgrading to this AgentBox, the first read compares with the menu a chat
// remembered; a new installation, which has none, is told of nothing.
func TestTheFirstMenuRead(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		remembered []api.ChatOptionChoice
		want       int
	}{
		{"a new installation", nil, 0},
		{"an upgrade", []api.ChatOptionChoice{choice("default", "Default"), choice("opus", "Opus 5.5")}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			claude := &fakeClaudeMenu{}
			d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: claude.install})
			if c.remembered != nil {
				rememberMenu(t, d, c.remembered...)
			}
			claude.set("1", nil, choice("default", "Default"), choice("opus", "Opus 5.6"))
			refreshMenu(t, d)
			if out := mustPatch(t, d, `{}`); len(out.NewClaudeModels) != c.want || !out.ClaudeMenuKnown {
				t.Errorf("announced %+v, want %d", out.NewClaudeModels, c.want)
			}
		})
	}
}

// A menu that can't be read leaves the one there was, and is tried again.
func TestAFailedMenuReadKeepsTheMenu(t *testing.T) {
	t.Parallel()
	claude := &fakeClaudeMenu{}
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: claude.install})
	rememberMenu(t, d, choice("default", "Default"), choice("opus", "Opus 5.5"))
	claude.set("2", errors.New("the adapter said no"))
	refreshMenu(t, d)
	out := mustPatch(t, d, `{}`)
	if got := choiceNames(out.ClaudeModelChoices); !slices.Contains(got, "Opus 5.5") || len(out.NewClaudeModels) != 0 {
		t.Errorf("after a failed read: %v, announced %+v", got, out.NewClaudeModels)
	}
	claude.set("2", nil, choice("default", "Default"), choice("opus", "Opus 5.6"))
	refreshMenu(t, d)
	if out = mustPatch(t, d, `{}`); len(out.NewClaudeModels) != 1 {
		t.Errorf("the next read announced %+v, want Opus 5.6", out.NewClaudeModels)
	}
}

// While Claude Code takes its time to answer, notices are answered at once,
// and one answered then doesn't come back when the read ends. A refresh asked
// for meanwhile doesn't wait either, and isn't lost.
func TestNoticesAreAnsweredWhileTheMenuIsRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	claude := &fakeClaudeMenu{}
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: claude.install})
	rememberMenu(t, d, choice("opus", "Opus 5.5"), choice("sonnet", "Sonnet 5.5"))
	claude.set("1", nil, choice("opus", "Opus 5.6"), choice("sonnet", "Sonnet 5.6"))
	refreshMenu(t, d)
	if out := mustPatch(t, d, `{}`); len(out.NewClaudeModels) != 2 {
		t.Fatalf("announced %+v, want both", out.NewClaudeModels)
	}

	hold := make(chan chan struct{})
	claude.mu.Lock()
	claude.hold = hold
	claude.mu.Unlock()
	claude.set("2", nil, choice("opus", "Opus 5.6"), choice("sonnet", "Sonnet 5.6"), choice("lyric", "Lyric 1"))
	done := make(chan struct{})
	go func() { d.srv.refreshClaudeMenu(ctx); close(done) }()
	answer := <-hold

	answered := make(chan struct{})
	go func() {
		defer close(answered)
		for _, body := range []string{`{"dismissNewClaudeModel":"Opus 5.6"}`, `{"defaultClaudeModel":"sonnet","dismissNewClaudeModel":"Sonnet 5.6"}`} {
			if _, err := patchSettings(t, d, body); err != nil {
				t.Errorf("PATCH %s: %v", body, err)
			}
		}
		// Claude Code moves on again meanwhile.
		claude.set("3", nil, choice("opus", "Opus 5.7"), choice("sonnet", "Sonnet 5.6"), choice("lyric", "Lyric 1"))
		d.srv.refreshClaudeMenu(ctx)
	}()
	select {
	case <-answered:
	case <-time.After(patience):
		t.Error("answering a notice waited for Claude Code")
	}
	select {
	case <-done:
		t.Error("the read ended before Claude Code answered")
	default:
	}
	close(answer)
	<-done
	<-answered

	out := mustPatch(t, d, `{}`)
	want := []api.NewClaudeModel{{Value: "lyric", Name: "Lyric 1"}, {Value: "opus", Name: "Opus 5.7"}}
	if !slices.Equal(out.NewClaudeModels, want) || out.DefaultClaudeModel != "sonnet" {
		t.Errorf("after the reads: announced %+v, default %q; want %+v and sonnet", out.NewClaudeModels, out.DefaultClaudeModel, want)
	}
}

// A chat that starts while the menu is read may store the very menu the read
// then finds; the chats already open are shown it all the same.
func TestOpenChatsGetAMenuAnotherChatStoredFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	claude := &fakeClaudeMenu{}
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: claude.install})
	rememberMenu(t, d, choice("opus", "Opus 5.5"))
	open := state.Agent{Project: "hello-stack", Name: "agent-01", AI: "claude"}
	names := func() []string {
		th, err := d.srv.chat.Thread(open)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range th.Session.Options {
			if o.ID == "model" {
				return choiceNames(o.Choices)
			}
		}
		return nil
	}
	if got := names(); !slices.Contains(got, "Opus 5.5") {
		t.Fatalf("the open chat's menu is %v", got)
	}

	hold := make(chan chan struct{})
	claude.mu.Lock()
	claude.hold = hold
	claude.mu.Unlock()
	claude.set("2", nil, choice("opus", "Opus 5.6"))
	done := make(chan struct{})
	go func() { d.srv.refreshClaudeMenu(ctx); close(done) }()
	answer := <-hold
	rememberMenu(t, d, choice("opus", "Opus 5.6"))
	close(answer)
	<-done
	if got := names(); !slices.Contains(got, "Opus 5.6") || slices.Contains(got, "Opus 5.5") {
		t.Errorf("after the read the open chat's menu is %v", got)
	}
}

// Settings → Models adds, removes, hides and shows models. Hiding is about the
// menus: a default on a hidden model keeps it, its name and its windows.
func TestManagingClaudeModels(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: (&fakeClaudeMenu{}).install})
	rememberMenu(t, d, choice("default", "Default"), choice("opus", "Opus 5.6"), choice("haiku", "Haiku 5.5"))
	has := func(out api.Settings, value string) bool {
		return slices.ContainsFunc(out.ClaudeModelChoices, func(c api.ChatOptionChoice) bool { return c.Value == value })
	}
	listed := func(out api.Settings, value string) api.ClaudeModel {
		i := slices.IndexFunc(out.ClaudeModels, func(m api.ClaudeModel) bool { return m.Value == value })
		if i < 0 {
			return api.ClaudeModel{}
		}
		return out.ClaudeModels[i]
	}
	out := mustPatch(t, d, `{"addClaudeModel":{"value":"claude-lyric-1","name":"Lyric 1"}}`)
	if m := listed(out, "claude-lyric-1"); !has(out, "claude-lyric-1") || !m.Added || m.Name != "Lyric 1" || len(out.ClaudeContextWindows["claude-lyric-1"]) == 0 {
		t.Errorf("after adding: %+v", out.ClaudeModels)
	}
	if _, err := patchSettings(t, d, `{"addClaudeModel":{"value":"not a model"}}`); err == nil || !strings.Contains(err.Error(), "isn't a model id") {
		t.Errorf("adding nonsense: %v", err)
	}
	if _, err := patchSettings(t, d, `{"hideClaudeModel":"default"}`); err == nil {
		t.Error("the default entry was hidden")
	}

	mustPatch(t, d, `{"defaultClaudeModel":"claude-lyric-1","defaultAgentContextWindow":""}`)
	mustPatch(t, d, `{"hideClaudeModel":"claude-lyric-1"}`)
	out = mustPatch(t, d, `{"hideClaudeModel":"haiku"}`)
	if has(out, "haiku") || has(out, "claude-lyric-1") || !listed(out, "haiku").Hidden {
		t.Errorf("after hiding: choices %+v, all %+v", out.ClaudeModelChoices, out.ClaudeModels)
	}
	if m := listed(out, "claude-lyric-1"); out.DefaultClaudeModel != "claude-lyric-1" || m.Name != "Lyric 1" || len(out.ClaudeContextWindows["claude-lyric-1"]) == 0 {
		t.Errorf("a default on a hidden model: %q, %+v", out.DefaultClaudeModel, m)
	}
	// A lead that names one meant Claude Code, whatever it runs itself.
	if !d.srv.manager(nil).NamesClaudeModel(context.Background(), "claude-lyric-1") {
		t.Error("an added model isn't taken for one of Claude Code's")
	}

	out = mustPatch(t, d, `{"showClaudeModel":"haiku"}`)
	if !has(out, "haiku") {
		t.Errorf("after showing it again: %+v", out.ClaudeModelChoices)
	}
	out = mustPatch(t, d, `{"removeClaudeModel":"claude-lyric-1"}`)
	if listed(out, "claude-lyric-1").Value != "" || out.DefaultClaudeModel != "claude-lyric-1" {
		t.Errorf("after removing it: default %q, %+v", out.DefaultClaudeModel, out.ClaudeModels)
	}
}

// npmVersions is an npm whose latest versions a test moves on.
type npmVersions struct {
	mu       sync.Mutex
	versions map[string]string
}

func (n *npmVersions) set(claude, adapter string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.versions = map[string]string{"@anthropic-ai/claude-code": claude, "@agentclientprotocol/claude-agent-acp": adapter}
}

func (n *npmVersions) serve(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.mu.Lock()
		v := n.versions[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/latest")]
		n.mu.Unlock()
		if v == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"version":"` + v + `"}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func copies(t *testing.T, root string) (n int) {
	for _, l := range incusLog(t, root) {
		if strings.HasPrefix(l, "copy ") {
			n++
		}
	}
	return n
}

func jobCount(t *testing.T, d testDaemon) int {
	t.Helper()
	jobs, err := d.srv.jobs.list(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	return len(jobs)
}

// Versions that failed their checks aren't tried again every hour, nor by a
// daemon that starts again: only once npm has others, or on Check now.
func TestAFailedVersionIsNotRetriedEveryHour(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	npm := &npmVersions{}
	npm.set("99.1.0", "99.0.0")
	pinned := image.ToolsFor(image.Components{})
	extra := withNext + `  exec) echo "claude doesn't work" >&2; exit 1 ;;
`
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(pinned), toolSpecs(pinned), extra, ""),
		testConfig{npmRegistry: npm.serve(t)})
	check := func(what string, force bool, want int) {
		t.Helper()
		before := copies(t, root)
		if force {
			mustPatch(t, d, `{"checkClaudeCode":true}`)
		} else {
			d.srv.checkToolUpdate(ctx, claudeAutoUpdate)
		}
		u := waitToolUpdate(t, d)
		d.srv.jobs.wait()
		if got := copies(t, root) - before; got != want {
			t.Errorf("%s copied the base image %d times, want %d", what, got, want)
		}
		if !strings.Contains(u.Error, "doesn't work") {
			t.Errorf("%s: Settings says %q, want why it failed", what, u.Error)
		}
	}
	waitToolUpdate(t, d)
	d.srv.jobs.wait()
	if copies(t, root) != 1 {
		t.Fatalf("the first check copied the image %d times", copies(t, root))
	}
	check("the next hour", false, 0)
	check("the hour after", false, 0)
	check("Check now", true, 1)
	check("the hour after Check now", false, 0)
	npm.set("99.2.0", "99.0.0")
	check("a newer version", false, 1)
	check("the hour after that", false, 0)
}

// The hourly check that finds nothing new changes nothing: no copy of the
// image, no job, no chat restarted, no menu read.
func TestAnHourlyCheckWithNothingNewIsCheap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	npm := &npmVersions{}
	npm.set(image.Overrides(nil).Version("claude"), image.Overrides(nil).Version("npm:@agentclientprotocol/claude-agent-acp"))
	pinned := image.ToolsFor(image.Components{})
	claude := &fakeClaudeMenu{}
	claude.set("1", nil, choice("default", "Default"), choice("opus", "Opus 5.6"))
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(pinned), toolSpecs(pinned), withNext, ""),
		testConfig{npmRegistry: npm.serve(t), setup: claude.install})
	waitToolUpdate(t, d)
	// The daemon's own loop reads the menu, once.
	for deadline := time.Now().Add(patience); claude.count() == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	reads := claude.count()
	jobs := jobCount(t, d)
	for range 3 {
		d.srv.checkToolUpdate(ctx, claudeAutoUpdate)
		refreshMenu(t, d)
	}
	if u := waitToolUpdate(t, d); u.Error != "" {
		t.Errorf("a check with nothing new: %+v", u)
	}
	if n := copies(t, root); n != 0 {
		t.Errorf("it copied the image %d times", n)
	}
	if n := jobCount(t, d); n != jobs {
		t.Errorf("it started %d jobs", n-jobs)
	}
	if n := claude.count(); n != reads || reads != 1 {
		t.Errorf("the menu was read %d times, want once", n)
	}
}

// The same goes for what project chats run on the host, which the hourly check
// tries even when the agents have the versions already.
func TestAFailedLeadUpdateIsNotRetriedEveryHour(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	data := filepath.Join(root, "data")
	writeLeadCodex(t, data, image.Overrides(nil).Version("npm:@agentclientprotocol/codex-acp"))
	tries := filepath.Join(root, "tries")
	if err := os.WriteFile(filepath.Join(data, "tools", "node", "bin", "npm"), []byte("#!/bin/sh\necho x >> "+tries+"\necho 'no such release' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		b, _ := os.ReadFile(tries)
		return strings.Count(string(b), "x")
	}
	pinned := image.ToolsFor(image.Components{})
	moved := image.Overrides{"codex": "99.1.0", "npm:@agentclientprotocol/codex-acp": "99.0.0"}.Apply(pinned)
	extra := withNext + `  rename) [ "$2" = agentbox-base-next ] && touch "$INCUS_LOG.updated" ;;
`
	d := startTestDaemon(t, root, toolsIncus(image.Version, image.Components{}, image.ToolsVersion(pinned), toolSpecs(pinned), extra,
		imageConfig(image.Version, image.Components{}, image.ToolsVersion(moved), toolSpecs(moved))),
		testConfig{npmRegistry: fakeNPM(t, map[string]string{"@openai/codex": "99.1.0", "@agentclientprotocol/codex-acp": "99.0.0"}).URL})
	waitToolUpdateOf(t, d, codexOf)
	d.srv.jobs.wait()
	first := count()
	if first == 0 {
		t.Fatal("the leads' adapter was never tried")
	}
	d.srv.checkToolUpdate(ctx, codexAutoUpdate)
	u := waitToolUpdateOf(t, d, codexOf)
	d.srv.jobs.wait()
	if n := count(); n != first || u.LeadsError == "" {
		t.Errorf("the next hour ran npm %d more times; Settings says %q", n-first, u.LeadsError)
	}
	mustPatch(t, d, `{"checkCodex":true}`)
	waitToolUpdateOf(t, d, codexOf)
	d.srv.jobs.wait()
	if count() == first {
		t.Error("Check now didn't try again")
	}
}
