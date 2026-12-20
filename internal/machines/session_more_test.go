package machines

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"agentbox/internal/machinesmedia"
)

// stub is a Backend whose machine is a function: it turns each command the
// tools run into a local command, and records what was asked.
type stub struct {
	Backend
	running bool
	mu      sync.Mutex
	asked   []string
	cmd     func(name string, args []string) *exec.Cmd
}

func (b *stub) Status(context.Context, string) (Status, error) {
	return Status{Exists: b.running, Running: b.running, Name: "m", Backend: "stub"}, nil
}

func (b *stub) Command(ctx context.Context, _ string, name string, args ...string) *exec.Cmd {
	b.mu.Lock()
	b.asked = append(b.asked, name+" "+strings.Join(args, " "))
	b.mu.Unlock()
	return b.cmd(name, args)
}

// sh is a local command running script.
func sh(script string) *exec.Cmd { return exec.Command("sh", "-c", script) }

func newSession(t *testing.T, b *stub) *Session {
	t.Helper()
	return &Session{Backend: b, Worktree: t.TempDir(), Media: machinesmedia.Store{Dir: t.TempDir()}, Tool: "claude", ID: "s1"}
}

func TestRunNeedsAMachineAndGoodArguments(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newSession(t, &stub{cmd: func(string, []string) *exec.Cmd { return sh("true") }})
	if _, err := s.run(ctx, json.RawMessage(`{"command":`)); err == nil {
		t.Error("broken JSON was accepted")
	}
	if _, err := s.run(ctx, json.RawMessage(`{"command":"ls"}`)); err == nil || !strings.Contains(err.Error(), "machine_start") {
		t.Errorf("not running: %v", err)
	}
	s.Backend.(*stub).running = true
	for _, in := range []string{`{}`, `{"command":"  "}`} {
		if _, err := s.run(ctx, json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), "give a command") {
			t.Errorf("run(%s) = %v", in, err)
		}
	}
	if out, err := s.run(ctx, nil); err == nil {
		t.Errorf("run(nil) = %q", out)
	}
}

func TestRunKeepsTheEndOfLongOutput(t *testing.T) {
	t.Parallel()
	b := &stub{running: true, cmd: func(string, []string) *exec.Cmd {
		return sh(`i=1; while [ $i -le 250 ]; do echo "line $i"; i=$((i+1)); done; exit 2`)
	}}
	out, err := newSession(t, b).run(context.Background(), json.RawMessage(`{"command":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "[…]\n") || !strings.Contains(out, "line 250") || strings.Contains(out, "line 100\n") || !strings.HasSuffix(out, "[exit 2]") {
		t.Errorf("out = %q", out)
	}
	if strings.Count(out, "\n") > tailLines+3 {
		t.Errorf("%d lines", strings.Count(out, "\n"))
	}
	if got := b.asked[0]; got != "bash -lc x" {
		t.Errorf("asked %q", got)
	}
}

func TestRunCannotStartItsCommand(t *testing.T) {
	t.Parallel()
	b := &stub{running: true, cmd: func(string, []string) *exec.Cmd { return exec.Command("/nonexistent/runtime") }}
	if _, err := newSession(t, b).run(context.Background(), json.RawMessage(`{"command":"x"}`)); err == nil {
		t.Error("a runtime that can't start was reported as an exit")
	}
}

func TestJobLog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, id := range []string{"", "a/b", "a b", "../x"} {
		s := newSession(t, &stub{running: true, cmd: func(string, []string) *exec.Cmd { return sh("true") }})
		if _, err := s.jobLog(ctx, id); err == nil || !strings.Contains(err.Error(), "isn't a job id") {
			t.Errorf("jobLog(%q) = %v", id, err)
		}
	}
	s := newSession(t, &stub{running: true, cmd: func(_ string, args []string) *exec.Cmd {
		if args[len(args)-1] == "gone" {
			return sh(`echo "no job gone"; exit 1`)
		}
		return sh(`echo "[running]"; echo "listening on 3000"`)
	}})
	out, err := s.jobLog(ctx, "abc123")
	if err != nil || out != "[running] Output ("+jobsDir+"/abc123):\nlistening on 3000\n" {
		t.Errorf("jobLog = %q, %v", out, err)
	}
	if _, err := s.jobLog(ctx, "gone"); err == nil || err.Error() != "no job gone" {
		t.Errorf("a job that isn't there: %v", err)
	}
	// Through run, which needs the machine up first.
	if out, err := s.run(ctx, json.RawMessage(`{"job":"abc123"}`)); err != nil || !strings.Contains(out, "listening") {
		t.Errorf("run job = %q, %v", out, err)
	}
}

func TestExecErrorsSayWhatTheScriptSaid(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newSession(t, &stub{running: true, cmd: func(string, []string) *exec.Cmd { return sh(`echo "  it broke  "; exit 1`) }})
	if _, err := s.exec(ctx, "x"); err == nil || err.Error() != "it broke" {
		t.Errorf("err = %v", err)
	}
	s = newSession(t, &stub{running: true, cmd: func(string, []string) *exec.Cmd { return sh(`exit 7`) }})
	if out, err := s.exec(ctx, "x"); err == nil || !strings.Contains(err.Error(), "exit status 7") || out != "" {
		t.Errorf("silent failure: %q, %v", out, err)
	}
}

func tinyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSaveScreenshotKeepsTheDisplaysSize(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	file := t.TempDir() + "/shot.png"
	if err := os.WriteFile(file, tinyPNG(t, 8, 5), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &stub{running: true, cmd: func(name string, _ []string) *exec.Cmd {
		if name != "ffmpeg" {
			t.Errorf("ran %s", name)
		}
		return exec.Command("cat", file)
	}}
	s := newSession(t, b)
	path, err := s.saveScreenshot(ctx, "the home page")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, tinyPNG(t, 8, 5)) || !strings.HasSuffix(path, ".png") {
		t.Errorf("saved %s: %v", path, err)
	}
	entries, err := s.Media.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, %v", entries, err)
	}
	it := entries[0].Item
	if it.Kind != machinesmedia.Screenshot || it.Width != 8 || it.Height != 5 || it.Caption != "the home page" || it.Tool != "claude" || it.Session != "s1" {
		t.Errorf("item = %+v", it)
	}

	// A grab that fails keeps nothing.
	failing := newSession(t, &stub{running: true, cmd: func(string, []string) *exec.Cmd { return sh(`exit 1`) }})
	if _, err := failing.saveScreenshot(ctx, ""); err == nil || !strings.Contains(err.Error(), "grabbing the display") {
		t.Errorf("err = %v", err)
	}
	if e, _ := failing.Media.List(); len(e) != 0 {
		t.Errorf("kept %v", e)
	}
	// Not an image still keeps the bytes, only without a size.
	odd := newSession(t, &stub{running: true, cmd: func(string, []string) *exec.Cmd { return sh(`printf nope`) }})
	if _, err := odd.saveScreenshot(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if e, _ := odd.Media.List(); len(e) != 1 || e[0].Item.Width != 0 {
		t.Errorf("kept %+v", e)
	}
}

func TestRecordStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b := &stub{cmd: func(string, []string) *exec.Cmd { return sh(`echo "already recording: call record_stop"; exit 1`) }}
	s := newSession(t, b)
	if _, err := s.recordStart(ctx); err == nil || !strings.Contains(err.Error(), "machine_start") {
		t.Errorf("without a machine: %v", err)
	}
	b.running = true
	if _, err := s.recordStart(ctx); err == nil || err.Error() != "already recording: call record_stop" {
		t.Errorf("twice: %v", err)
	}
	b.cmd = func(string, []string) *exec.Cmd { return sh(`true`) }
	out, err := s.recordStart(ctx)
	if err != nil || !strings.Contains(out, "Call record_stop") {
		t.Errorf("recordStart = %q, %v", out, err)
	}
	script := b.asked[len(b.asked)-1]
	for _, want := range []string{recordingFile, "x11grab", "-t "} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
}

func TestRecordStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	video := t.TempDir() + "/v.mp4"
	_ = os.WriteFile(video, []byte("not really a video"), 0o644)
	var removed bool
	cmd := func(name string, args []string) *exec.Cmd {
		switch {
		case name == "cat":
			return exec.Command("cat", video)
		case strings.Contains(strings.Join(args, " "), "ffprobe"):
			return sh(`echo 1280; echo 720; echo 3.5`)
		}
		removed = true // the last exec: rm -f of the machine's copy
		return sh("true")
	}
	s := newSession(t, &stub{running: true, cmd: cmd})
	out, err := s.recordStop(ctx, json.RawMessage(`{"caption":"checkout"}`))
	if err != nil || !strings.HasPrefix(out, "Saved a 3.5s recording as ") || !removed {
		t.Fatalf("recordStop = %q, %v (cleaned up: %v)", out, err, removed)
	}
	entries, _ := s.Media.List()
	if len(entries) != 1 {
		t.Fatalf("entries = %v", entries)
	}
	it := entries[0].Item
	if it.Kind != machinesmedia.Recording || it.Width != 1280 || it.Height != 720 || it.DurationMs != 3500 || it.Caption != "checkout" {
		t.Errorf("item = %+v", it)
	}

	// Nothing was recording.
	none := newSession(t, &stub{running: true, cmd: func(string, []string) *exec.Cmd {
		return sh(`echo "nothing is recording: call record_start"; exit 1`)
	}})
	if _, err := none.recordStop(ctx, nil); err == nil || !strings.Contains(err.Error(), "record_start") {
		t.Errorf("err = %v", err)
	}
	// Broken arguments.
	if _, err := none.recordStop(ctx, json.RawMessage(`[`)); err == nil {
		t.Error("broken JSON was accepted")
	}
	// The copy out fails halfway: the store keeps nothing.
	half := newSession(t, &stub{running: true, cmd: func(name string, _ []string) *exec.Cmd {
		if name == "cat" {
			return sh(`printf partial; exit 1`)
		}
		return sh(`echo 10 10 1`)
	}})
	if _, err := half.recordStop(ctx, nil); err == nil || !strings.Contains(err.Error(), "copying the recording out") {
		t.Errorf("err = %v", err)
	}
	if e, _ := half.Media.List(); len(e) != 0 {
		t.Errorf("kept a partial recording: %v", e)
	}
}
