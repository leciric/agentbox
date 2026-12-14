package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/desktop"
	"agentbox/internal/state"
)

var stepsStart = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func wall(s float64) float64 {
	return float64(stepsStart.UnixMicro())/1e6 + s
}

func stepsRec(meta agent.MediaMeta) state.Media {
	b, _ := json.Marshal(meta)
	return state.Media{ID: "rec", Project: "p", Agent: "a", Kind: agent.MediaRecording, Name: "walk", Meta: string(b), CreatedAt: stepsStart}
}

func titles(steps []api.MediaStep) string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Title)
	}
	return strings.Join(out, " | ")
}

// A recording with no notes is cut by what the agent did on its display: a
// click and the typing after it are one step, a page opened or another
// click starts the next; times are the video's, so the stretch the
// recorder trimmed comes off what follows it.
func TestRecordingStepsFromActions(t *testing.T) {
	t.Parallel()
	meta := agent.MediaMeta{Duration: 20, Recorded: 30, Cuts: []desktop.Cut{{From: 10, To: 20}}}
	rec := stepsRec(meta)
	actions := []desktop.Action{
		{T: wall(1), Do: "open", Title: "Open localhost:5173/settings"},
		{T: wall(4), Do: "click", Title: "Click Search field"},
		{T: wall(6), Do: "type", Title: "Type “dark” and press Enter"},
		{T: wall(8), Do: "scroll", Title: "Scroll down"},
		{T: wall(8.5), Do: "scroll", Title: "Scroll down"},
		{T: wall(25), Do: "click", Title: "Click Save"},
		{T: wall(40), Do: "click", Title: "After it stopped"},
		{T: wall(-1), Do: "click", Title: "Before it started"},
	}
	steps, from := recordingSteps(rec, meta, nil, actions)
	if from != "actions" {
		t.Fatalf("from = %q", from)
	}
	if got, want := titles(steps), "Open localhost:5173/settings | Click Search field | Scroll down | Click Save"; got != want {
		t.Fatalf("steps = %s; want %s", got, want)
	}
	if steps[1].Detail != "Type “dark” and press Enter" {
		t.Errorf("the click's detail = %q; want the typing", steps[1].Detail)
	}
	if steps[2].Detail != "" {
		t.Errorf("a run of scrolls is one step with nothing more to say; detail = %q", steps[2].Detail)
	}
	// 25s of wall clock is 15s of video, less the lead-in.
	if at := steps[3].At; at < 14.6 || at > 14.8 {
		t.Errorf("Click Save at %.2fs of video; want 14.7", at)
	}
}

// Notes made while it recorded are its steps, before any actions; with
// neither, the screenshots taken during it are.
func TestRecordingStepsPrefersNotesThenShots(t *testing.T) {
	t.Parallel()
	meta := agent.MediaMeta{Duration: 30}
	rec := stepsRec(meta)
	at := func(s float64) time.Time { return stepsStart.Add(time.Duration(s * float64(time.Second))) }
	note := state.Media{ID: "n1", Project: "p", Agent: "a", Kind: agent.MediaNote, Name: "Open settings", Text: "Open settings\nfrom the sidebar", CreatedAt: at(2)}
	shot := state.Media{ID: "s1", Project: "p", Agent: "a", Kind: agent.MediaScreenshot, Name: "tabs-wrap.png", CreatedAt: at(5)}
	other := state.Media{ID: "n2", Project: "p", Agent: "b", Kind: agent.MediaNote, Name: "Someone else's", CreatedAt: at(3)}
	actions := []desktop.Action{{T: wall(1), Do: "click", Title: "Click Settings"}}

	steps, from := recordingSteps(rec, meta, []state.Media{shot, note, other}, actions)
	if from != "notes" || titles(steps) != "Open settings" || steps[0].Detail != "from the sidebar" || steps[0].At != 2 {
		t.Errorf("with a note: %s %+v", from, steps)
	}
	steps, from = recordingSteps(rec, meta, []state.Media{shot}, nil)
	if from != "shots" || titles(steps) != "Tabs wrap" {
		t.Errorf("with a screenshot: %s %+v", from, steps)
	}
	steps, from = recordingSteps(rec, meta, nil, nil)
	if from != "" || steps == nil || len(steps) != 0 {
		t.Errorf("with nothing: %q %+v", from, steps)
	}
}

// A long session is merged down to what a bar can title.
func TestRecordingStepsCapped(t *testing.T) {
	t.Parallel()
	meta := agent.MediaMeta{Duration: 600}
	var actions []desktop.Action
	for i := range 60 {
		actions = append(actions, desktop.Action{T: wall(float64(i * 9)), Do: "click", Title: "Click " + string(rune('A'+i%26))})
	}
	steps, _ := recordingSteps(stepsRec(meta), meta, nil, actions)
	if len(steps) != maxSteps {
		t.Fatalf("%d steps; want %d", len(steps), maxSteps)
	}
	for i := 1; i < len(steps); i++ {
		if steps[i].At <= steps[i-1].At {
			t.Fatalf("steps out of order: %+v", steps)
		}
	}
}

func TestParseFreezes(t *testing.T) {
	t.Parallel()
	log := "[freezedetect @ 0x1] lavfi.freezedetect.freeze_start: 1.5\n" +
		"[freezedetect @ 0x1] lavfi.freezedetect.freeze_duration: 2\n" +
		"[freezedetect @ 0x1] lavfi.freezedetect.freeze_end: 2.5\n" +
		"[freezedetect @ 0x1] lavfi.freezedetect.freeze_start: 2.5\n" +
		"[freezedetect @ 0x1] lavfi.freezedetect.freeze_end: 3.5\n" +
		"frame=  100 fps=0.0 q=-0.0 size=N/A time=00:00:05.00 bitrate=N/A\r" +
		"[freezedetect @ 0x1] lavfi.freezedetect.freeze_start: 6\n" +
		"frame=  200 fps=0.0 q=-0.0 Lsize=N/A time=00:00:09.50 bitrate=N/A speed= 50x\n"
	spans, length := parseFreezes([]byte(log))
	if length != 9.5 || len(spans) != 2 || spans[0] != (api.MediaSpan{From: 1.5, To: 3.5}) || spans[1] != (api.MediaSpan{From: 6, To: 9.5}) {
		t.Errorf("parseFreezes = %+v, %v", spans, length)
	}
}

// GET /v1/media/{id}/steps cuts a real video: its still stretch is idle,
// its steps the actions kept beside it, and the answer is kept, so the
// second ask doesn't run ffmpeg again.
func TestMediaStepsEndpoint(t *testing.T) {
	t.Parallel()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	m := d.srv.manager(nil)
	dir := filepath.Join(m.MediaDir(a.Project, a.Name), "rec1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 2s of moving pattern, 3s of one still frame, 1s moving again.
	video := filepath.Join(dir, "walk.mp4")
	out, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=10:duration=2",
		"-f", "lavfi", "-i", "color=c=gray:size=320x240:rate=10:duration=3",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=10:duration=1",
		"-filter_complex", "[0][1][2]concat=n=3:v=1", "-pix_fmt", "yuv420p", "-y", video).CombinedOutput()
	if err != nil {
		t.Fatalf("making a video: %v: %s", err, out)
	}
	started := time.Now().Add(-time.Minute)
	acts, _ := json.Marshal([]desktop.Action{{T: float64(started.Add(time.Second).UnixMicro()) / 1e6, Do: "click", Title: "Click Settings"}})
	if err := os.WriteFile(filepath.Join(dir, agent.RecordingActionsName), acts, 0o644); err != nil {
		t.Fatal(err)
	}
	item := state.Media{ID: "rec1", Project: a.Project, Agent: a.Name, Kind: agent.MediaRecording, Name: "walk", File: "rec1/walk.mp4", Source: "agent", Meta: `{"duration":6}`, CreatedAt: started}
	if err := d.srv.store.AddMedia(ctx, item); err != nil {
		t.Fatal(err)
	}
	get := func() api.MediaSteps {
		req, _ := http.NewRequest(http.MethodGet, "http://agentbox/v1/media/rec1/steps", nil)
		resp, err := d.client.HTTPClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("steps = %d %s", resp.StatusCode, body)
		}
		var s api.MediaSteps
		if err := json.Unmarshal(body, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := get()
	if s.From != "actions" || titles(s.Steps) != "Click Settings" {
		t.Errorf("steps = %+v", s)
	}
	if len(s.Idle) != 1 || s.Idle[0].From < 1.5 || s.Idle[0].From > 2.5 || s.Idle[0].To < 4.5 {
		t.Errorf("idle = %+v; want about 2s to 5s", s.Idle)
	}
	if _, err := os.Stat(filepath.Join(dir, mediaStepsName)); err != nil {
		t.Fatalf("not kept: %v", err)
	}
	// What's kept is what's answered: the video can go and it still is.
	if err := os.Remove(video); err != nil {
		t.Fatal(err)
	}
	if again := get(); len(again.Idle) != len(s.Idle) || titles(again.Steps) != titles(s.Steps) {
		t.Errorf("kept = %+v; want %+v", again, s)
	}
}
