package daemon

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"agentbox/internal/state"
)

// A screenshot's card reads a 480px JPEG the daemon makes once and keeps in
// the item's directory, which goes when the item does; a kind with no
// picture has none, and neither does a recording where there's no ffmpeg,
// so its card draws its own as before.
func TestMediaThumbnails(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	m := d.srv.manager(nil)
	add := func(id, kind, name string, data []byte) state.Media {
		item := state.Media{ID: id, Project: a.Project, Agent: a.Name, Kind: kind, Name: id, Source: "agent", Meta: "{}", CreatedAt: time.Now()}
		if data != nil {
			dir := filepath.Join(m.MediaDir(a.Project, a.Name), id)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
			item.File = id + "/" + name
		}
		if err := d.srv.store.AddMedia(ctx, item); err != nil {
			t.Fatal(err)
		}
		return item
	}
	get := func(id string) (int, []byte) {
		req, _ := http.NewRequest(http.MethodGet, "http://agentbox/v1/media/"+id+"/thumb", nil)
		resp, err := d.client.HTTPClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}

	// A desktop's screenshot: 1920x1080 with some detail in it.
	shot := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for y := range 1080 {
		for x := range 1920 {
			shot.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x ^ y), 255})
		}
	}
	var full bytes.Buffer
	if err := png.Encode(&full, shot); err != nil {
		t.Fatal(err)
	}
	item := add("shot1", "screenshot", "shot.png", full.Bytes())
	start := time.Now()
	code, body := get("shot1")
	made := time.Since(start)
	if code != http.StatusOK {
		t.Fatalf("thumb = %d %s", code, body)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width != mediaThumbWidth || cfg.Height != 270 {
		t.Fatalf("thumb is %+v, %v; want a %dx270 JPEG", cfg, err, mediaThumbWidth)
	}
	kept := filepath.Join(m.MediaDir(a.Project, a.Name), "shot1", mediaThumbName)
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("the thumbnail wasn't kept: %v", err)
	}
	start = time.Now()
	if code, again := get("shot1"); code != http.StatusOK || !bytes.Equal(again, body) {
		t.Fatalf("second read = %d, %d bytes; want the kept one", code, len(again))
	}
	t.Logf("1920x1080 PNG of %d KB: a %d KB thumbnail, made in %v, read again in %v", full.Len()/1024, len(body)/1024, made, time.Since(start))

	// It goes with its item.
	if err := m.DeleteMedia(ctx, item); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kept); !os.IsNotExist(err) {
		t.Fatalf("the thumbnail outlived its item: %v", err)
	}

	add("note1", "note", "", nil)
	add("bad1", "screenshot", "shot.png", []byte("not a picture"))
	for _, id := range []string{"note1", "bad1", "missing"} {
		if code, _ := get(id); code != http.StatusNotFound {
			t.Errorf("thumb of %s = %d, want 404", id, code)
		}
	}

	// A recording's is its frame at 0.5 s, by ffmpeg when there is one.
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		add("rec1", "recording", "recording.mp4", []byte("no video here"))
		if code, _ := get("rec1"); code != http.StatusNotFound {
			t.Errorf("a recording's thumb without ffmpeg = %d, want 404", code)
		}
		return
	}
	video := filepath.Join(t.TempDir(), "recording.mp4")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=10", "-t", "1", "-pix_fmt", "yuv420p", video).CombinedOutput(); err != nil {
		t.Fatalf("making a recording: %v: %s", err, out)
	}
	data, err := os.ReadFile(video)
	if err != nil {
		t.Fatal(err)
	}
	add("rec1", "recording", "recording.mp4", data)
	code, body = get("rec1")
	if code != http.StatusOK {
		t.Fatalf("a recording's thumb = %d %s", code, body)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(body)); err != nil || cfg.Width != mediaThumbWidth {
		t.Fatalf("a recording's thumb is %+v, %v; want %d wide", cfg, err, mediaThumbWidth)
	}
}
