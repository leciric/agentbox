package daemon

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"agentbox/internal/api"
)

// fakeInstaller installs nothing: each tool installs when its gate is closed,
// or fails with fail.
type fakeInstaller struct {
	mu        sync.Mutex
	installed map[string]bool
	calls     map[string]int
	gate      chan struct{}
	fail      error
}

func (f *fakeInstaller) Installed(_ context.Context, tool string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.installed[tool]
}

func (f *fakeInstaller) Install(ctx context.Context, tool string, status func(string)) error {
	f.mu.Lock()
	f.calls[tool]++
	f.mu.Unlock()
	status("Downloading " + tool)
	select {
	case <-f.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	if f.fail != nil {
		return f.fail
	}
	f.mu.Lock()
	f.installed[tool] = true
	f.mu.Unlock()
	return nil
}

func useFakeTools(d testDaemon, f *fakeInstaller) {
	d.srv.mu.Lock()
	defer d.srv.mu.Unlock()
	d.srv.toolInstallerFor = f
}

func toolRow(t *testing.T, d testDaemon, tool string) api.ToolInstall {
	t.Helper()
	out, err := d.client.ToolInstalls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Tools) != 6 {
		t.Errorf("ToolInstalls lists %d tools, want the six", len(out.Tools))
	}
	for _, row := range out.Tools {
		if row.Tool == tool {
			return row
		}
	}
	t.Fatalf("ToolInstalls has no %s: %+v", tool, out)
	return api.ToolInstall{}
}

// A missing tool is installed by a job the app follows; a second click while
// it runs gets the same job, and once it's done the tool reads as installed.
func TestInstallTool(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	f := &fakeInstaller{installed: map[string]bool{"codex": true}, calls: map[string]int{}, gate: make(chan struct{})}
	useFakeTools(d, f)
	ctx := context.Background()

	if row := toolRow(t, d, "codex"); !row.Installed || row.Name != "Codex" {
		t.Errorf("codex: %+v", row)
	}
	if row := toolRow(t, d, "claude"); row.Installed || row.Job != "" || row.Name != "Claude Code" {
		t.Errorf("claude before installing: %+v", row)
	}

	j, err := d.client.InstallTool(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if j.Kind != "tool-install" || j.Target != "claude" {
		t.Errorf("the job: %+v", j)
	}
	again, err := d.client.InstallTool(ctx, "claude")
	if err != nil || again.ID != j.ID {
		t.Errorf("a second install while one runs: %+v, %v; want job %s", again, err, j.ID)
	}
	if row := toolRow(t, d, "claude"); row.Installed || row.Job != j.ID {
		t.Errorf("claude while installing: %+v", row)
	}

	close(f.gate)
	done := waitJobDone(t, d, j.ID)
	if done.Status != api.JobSucceeded {
		t.Fatalf("the install: %+v", done)
	}
	if row := toolRow(t, d, "claude"); !row.Installed || row.Job != "" {
		t.Errorf("claude after installing: %+v", row)
	}
	if f.calls["claude"] != 1 {
		t.Errorf("the installer ran %d times, want once", f.calls["claude"])
	}
	log, err := d.client.JobLog(ctx, j.ID)
	if err != nil || !strings.Contains(log, "Downloading claude") || !strings.Contains(log, "Claude Code is installed") {
		t.Errorf("the job's log: %q, %v", log, err)
	}
}

// A failed install is a failed job with the installer's error, and the tool
// stays missing; another click tries again.
func TestInstallToolFails(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	gate := make(chan struct{})
	close(gate)
	f := &fakeInstaller{installed: map[string]bool{}, calls: map[string]int{}, gate: gate, fail: errors.New("installing @google/gemini-cli: npm ERR! network")}
	useFakeTools(d, f)
	ctx := context.Background()

	j, err := d.client.InstallTool(ctx, "gemini")
	if err != nil {
		t.Fatal(err)
	}
	done := waitJobDone(t, d, j.ID)
	if done.Status != api.JobFailed || !strings.Contains(done.Error, "npm ERR! network") {
		t.Errorf("the failed install: %+v", done)
	}
	if row := toolRow(t, d, "gemini"); row.Installed || row.Job != "" {
		t.Errorf("gemini after a failed install: %+v", row)
	}
	retry, err := d.client.InstallTool(ctx, "gemini")
	if err != nil || retry.ID == j.ID {
		t.Errorf("trying again: %+v, %v", retry, err)
	}
	waitJobDone(t, d, retry.ID)
	if f.calls["gemini"] != 2 {
		t.Errorf("the installer ran %d times, want twice", f.calls["gemini"])
	}
}

// Only the six AI tools install: anything else is refused before a job starts.
func TestInstallToolUnknown(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	useFakeTools(d, &fakeInstaller{installed: map[string]bool{}, calls: map[string]int{}, gate: make(chan struct{})})
	_, err := d.client.InstallTool(context.Background(), "vim")
	var se *api.StatusError
	if !errors.As(err, &se) || se.Code != 400 || !strings.Contains(se.Message, "claude, codex") {
		t.Errorf("installing vim: %v", err)
	}
}
