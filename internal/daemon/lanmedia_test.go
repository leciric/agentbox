package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	pngpkg "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A paired phone browses a project's media and plays its videos, seeking
// with range requests, but changes none of it; and it isn't told where the
// items are on the computer's disk.
func TestPhoneBrowsesMedia(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	const project, agentName = "hello-stack", "agent-08"
	dir := d.srv.manager(nil).MediaDir(project, agentName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	video := strings.Repeat("0123456789", 1000)
	if err := os.WriteFile(filepath.Join(dir, "walk.mp4"), []byte(video), 0o644); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	for _, m := range []state.Media{
		{ID: "rec", Project: project, Agent: agentName, Kind: "recording", Name: "walk", File: "walk.mp4", Mime: "video/mp4", Size: int64(len(video)), Source: "agent", Meta: "{}", CreatedAt: t0},
		{ID: "note", Project: project, Agent: agentName, Kind: "note", Name: "a note", Text: "checked", Source: "agent", Meta: "{}", CreatedAt: t0.Add(time.Minute)},
	} {
		if err := d.srv.store.AddMedia(ctx, m); err != nil {
			t.Fatal(err)
		}
	}

	d.srv.lan.mu.Lock()
	d.srv.lan.own = true
	d.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	d.srv.lan.mu.Unlock()
	port := freePort(t)
	on := true
	if _, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port}); err != nil {
		t.Fatal(err)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	pairing, err := d.client.PairLAN(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(api.LANPairRequest{Secret: secretOf(t, pairing), Name: "Pixel", Bearer: true})
	app := &phoneClient{t: t, base: base, http: &http.Client{Timeout: 10 * time.Second}}
	code, out := app.do("POST", "/lan/pair", string(body))
	if code != http.StatusOK {
		t.Fatalf("pairing = %d %s", code, out)
	}
	var session api.LANSession
	if err := json.Unmarshal([]byte(out), &session); err != nil {
		t.Fatal(err)
	}
	auth := []string{"Authorization", "Bearer " + session.Token}

	// The project's media, a page at a time, newest first, with no paths.
	code, out = app.do("GET", "/api/v1/projects/"+project+"/media?limit=50", "", auth...)
	if code != http.StatusOK {
		t.Fatalf("GET a project's media = %d %s", code, out)
	}
	var page api.MediaPage
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].ID != "note" || page.Items[1].ID != "rec" || page.Items[1].AgentName != agentName {
		t.Errorf("a project's media = %+v", page.Items)
	}
	for _, it := range page.Items {
		if it.Path != "" {
			t.Errorf("the phone was told %s is at %q", it.ID, it.Path)
		}
	}
	// The app on the computer is still told.
	if host, err := d.client.MediaPage(ctx, "/v1/projects/"+project+"/media", map[string][]string{"limit": {"50"}}); err != nil || len(host.Items) != 2 || host.Items[1].Path == "" {
		t.Errorf("the computer's project media = %+v, %v", host.Items, err)
	}
	code, out = app.do("GET", "/api/v1/projects/"+project+"/media/counts?agent="+agentName, "", auth...)
	var counts api.MediaCounts
	if code != http.StatusOK || json.Unmarshal([]byte(out), &counts) != nil || counts.Total != 2 || counts.Kinds["recording"] != 1 {
		t.Errorf("GET a project's media counts = %d %s", code, out)
	}
	code, out = app.do("GET", "/api/v1/projects/"+project+"/media?kind=recording&agent="+agentName, "", auth...)
	if code != http.StatusOK || !strings.Contains(out, `"id":"rec"`) || strings.Contains(out, `"id":"note"`) {
		t.Errorf("GET a project's recordings = %d %s", code, out)
	}

	// A video seeks: a range comes back as 206 with just those bytes.
	req, _ := http.NewRequest("GET", base+"/api/v1/media/rec/file", nil)
	req.Header.Set("Authorization", "Bearer "+session.Token)
	req.Header.Set("Range", "bytes=5000-5009")
	resp, err := app.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(got) != "0123456789" ||
		resp.Header.Get("Content-Range") != "bytes 5000-5009/10000" || resp.Header.Get("Accept-Ranges") != "bytes" || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Errorf("a range of a video = %d %q %v", resp.StatusCode, got, resp.Header)
	}
	if code, out := app.do("GET", "/api/v1/media/rec/file", "", auth...); code != http.StatusOK || out != video {
		t.Errorf("a whole video = %d, %d bytes", code, len(out))
	}

	// The phone's Media screen and review read an agent's list (allowed: this
	// test's agent has no machine, so it is not found rather than refused),
	// and a tile its small picture: a screenshot's, kept in the item's own
	// directory.
	if code, out := app.do("GET", "/api/v1/agents/"+project+"/"+agentName+"/media", "", auth...); code == http.StatusForbidden {
		t.Errorf("GET an agent's media from a phone = %d %s", code, out)
	}
	var png bytes.Buffer
	if err := pngpkg.Encode(&png, image.NewRGBA(image.Rect(0, 0, 64, 40))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "shot"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shot", "cart.png"), png.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.AddMedia(ctx, state.Media{ID: "shot", Project: project, Agent: agentName, Kind: "screenshot", Name: "cart", File: "shot/cart.png", Mime: "image/png", Size: int64(png.Len()), Source: "agent", Meta: "{}", CreatedAt: t0.Add(2 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	req, _ = http.NewRequest("GET", base+"/api/v1/media/shot/thumb", nil)
	req.Header.Set("Authorization", "Bearer "+session.Token)
	resp, err = app.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("a screenshot's thumbnail from a phone = %d %v", resp.StatusCode, resp.Header)
	}

	// Nothing changes from a phone, whatever it may do.
	for _, c := range [][2]string{
		{"POST", "/api/v1/projects/" + project + "/media/delete"},
		{"POST", "/api/v1/agents/" + project + "/" + agentName + "/media/delete"},
		{"POST", "/api/v1/agents/" + project + "/" + agentName + "/media/screenshot"},
		{"POST", "/api/v1/agents/" + project + "/" + agentName + "/media/record/start"},
		{"POST", "/api/v1/agents/" + project + "/" + agentName + "/media/export"},
		{"DELETE", "/api/v1/media/rec"},
		{"PATCH", "/api/v1/media/rec"},
		{"GET", "/api/v1/media"},
		{"GET", "/api/v1/media/rec"},
	} {
		if code, out := app.do(c[0], c[1], `{}`, auth...); code != http.StatusForbidden {
			t.Errorf("%s %s from a phone = %d %s", c[0], c[1], code, out)
		}
	}
	if items, err := d.srv.store.ProjectMedia(ctx, project); err != nil || len(items) != 3 {
		t.Errorf("after the phone's tries, the project has %d items, %v", len(items), err)
	}
}
