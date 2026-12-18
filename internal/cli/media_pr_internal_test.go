package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"agentbox/internal/api"
)

// fakeGitHub keeps a pull request's artifacts as GitHub's REST API does:
// PUT by name creates or replaces (and refuses a change of type), GET lists,
// DELETE by name removes, uploads hand back an asset URL.
type fakeGitHub struct {
	mu        sync.Mutex
	off       bool // the login hasn't the preview: 404 to everything
	next      int
	arts      map[string]*fakeArtifact
	uploads   []string
	lists     int
	puts      int
	versions  map[string]int
	noNumbers bool
}

type fakeArtifact struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Body   string `json:"body"`
	Commit string `json:"commit_oid"`
}

func newFakeGitHub(t *testing.T) (*fakeGitHub, prTarget) {
	f := &fakeGitHub{arts: map[string]*fakeArtifact{}, versions: map[string]int{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("TMPDIR", t.TempDir()) // the preview cache
	return f, prTarget{Owner: "o", Repo: "r", Number: 7, RepoID: 42, Head: "0123456789abcdef", Title: "feat: a better switcher",
		Body:  "## Summary\n\nThe switcher lists every computer.\n\nMore.",
		Token: "tok", API: srv.URL, Uploads: srv.URL, Web: "https://github.com", HTTP: srv.Client()}
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer tok" {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/user-attachments/assets" && r.Method == "POST" {
		_, _ = io.Copy(io.Discard, r.Body)
		f.uploads = append(f.uploads, r.URL.RawQuery)
		name := r.URL.Query().Get("name")
		_, _ = fmt.Fprintf(w, `{"url":"https://github.com/user-attachments/assets/%s"}`, name)
		return
	}
	const base = "/repos/o/r/pulls/7/artifacts"
	if r.Method == "GET" {
		f.lists++
	}
	if f.off || !strings.HasPrefix(r.URL.Path, base) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"message":"Not Found","status":"404"}`))
		return
	}
	name, _ := url.PathUnescape(strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, base), "/"))
	switch {
	case r.Method == "GET" && name == "":
		list := []*fakeArtifact{}
		for _, a := range f.arts {
			list = append(list, a)
		}
		_ = json.NewEncoder(w).Encode(list)
	case r.Method == "PUT":
		var in struct{ Body, Type, Commit_oid string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.puts++
		a := f.arts[name]
		status := 200
		if a == nil {
			f.next++
			a = &fakeArtifact{Number: f.next, Name: name, Type: in.Type}
			f.arts[name] = a
			status = 201
		} else if a.Type != in.Type {
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"message":"type can't change"}`))
			return
		}
		a.Body, a.Commit = in.Body, in.Commit_oid
		f.versions[name]++
		w.WriteHeader(status)
		if f.noNumbers {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"artifact": a})
	case r.Method == "DELETE":
		if f.arts[name] == nil {
			w.WriteHeader(404)
			return
		}
		delete(f.arts, name)
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, x%h, color.RGBA{R: 200, A: 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func proofItems(t *testing.T) []*prItem {
	shot := pngBytes(t, 1600, 900)
	claims := map[string]string{"switcher-lists": "The switcher lists every computer."}
	media := []api.MediaItem{
		{ID: "1", Name: "switcher-before", Kind: "screenshot", Mime: "image/png", AgentName: "agent-9", Meta: api.MediaMeta{Group: "Switcher", Target: "browser", URL: "http://localhost:5173/dev/preview.html?open=x"}},
		{ID: "2", Name: "switcher-after", Kind: "screenshot", Mime: "image/png", AgentName: "agent-9", Meta: api.MediaMeta{Group: "Switcher", Target: "display", Claims: []string{"switcher-lists"}}},
		{ID: "3", Name: "switcher-flow", Kind: "recording", Mime: "video/mp4", Meta: api.MediaMeta{Group: "Switcher", Duration: 42.4, Caption: "Picking another computer", Made: "daemon"}},
		{ID: "4", Name: "settings-page", Kind: "screenshot", Mime: "image/png", Meta: api.MediaMeta{Target: "display"}},
		{ID: "5", Name: "huge", Kind: "screenshot", Mime: "image/png", Size: 11 << 20},
		{ID: "6", Name: "summary", Kind: "note", Text: "all good"},
	}
	items, err := selectItems(media, nil, claims)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Size == 0 && it.Kind != "note" {
			it.Size = int64(len(shot))
		}
		it.Open = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(shot)), nil }
	}
	return items
}

func TestMediaPRArtifacts(t *testing.T) {
	f, tg := newFakeGitHub(t)
	ctx := context.Background()
	var out, errOut bytes.Buffer
	if err := runMediaPR(ctx, tg, proofItems(t), prOptions{artifact: "agentbox-proof", gallery: true}, &out, &errOut); err != nil {
		t.Fatal(err, errOut.String())
	}
	names := []string{"agentbox-proof", "agentbox-proof-switcher", "agentbox-proof-general", "agentbox-proof-gallery"}
	for _, n := range names {
		if f.arts[n] == nil {
			t.Fatalf("no artifact %s; have %v\n%s", n, f.arts, out.String())
		}
		if f.arts[n].Commit != tg.Head {
			t.Errorf("%s: commit %q", n, f.arts[n].Commit)
		}
	}
	if len(f.arts) != 4 || f.arts["agentbox-proof-gallery"].Type != "embedded_html" {
		t.Errorf("artifacts %v", f.arts)
	}
	main := f.arts["agentbox-proof"].Body
	sw := f.arts["agentbox-proof-switcher"]
	for _, want := range []string{
		"# feat: a better switcher", "The switcher lists every computer.\n",
		fmt.Sprintf("[Switcher](https://github.com/o/r/pull/7/artifacts/%d)", sw.Number),
		`<img src="https://github.com/user-attachments/assets/switcher-after.png"`,
		"1 before/after pair · 1 recording (0:42)",
		"[`0123456`](https://github.com/o/r/commit/0123456789abcdef)",
		"agent `agent-9`", "with the desktop's preview fixtures", "in the app on a real daemon",
		"[gallery](https://github.com/o/r/pull/7/artifacts/",
	} {
		if !strings.Contains(main, want) {
			t.Errorf("main lacks %q:\n%s", want, main)
		}
	}
	for _, want := range []string{
		"## Before and after", "| Before | After |",
		"![Switcher before](https://github.com/user-attachments/assets/switcher-before.png) | ![The switcher lists every computer.](https://github.com/user-attachments/assets/switcher-after.png)",
		"Preview fixtures, browser", "Real app, desktop",
		"## Recordings", "**Picking another computer**", "https://github.com/user-attachments/assets/switcher-flow.mp4\n", "0:42 · Real daemon",
		fmt.Sprintf("[all proof](https://github.com/o/r/pull/7/artifacts/%d)", f.arts["agentbox-proof"].Number),
	} {
		if !strings.Contains(sw.Body, want) {
			t.Errorf("switcher lacks %q:\n%s", want, sw.Body)
		}
	}
	gen := f.arts["agentbox-proof-general"].Body
	for _, want := range []string{"**Settings page**", "over GitHub's 10 MiB", "> all good"} {
		if !strings.Contains(gen, want) {
			t.Errorf("general lacks %q:\n%s", want, gen)
		}
	}
	gal := f.arts["agentbox-proof-gallery"].Body
	if !strings.Contains(gal, `data:image/jpeg;base64,`) || !strings.Contains(gal, `class="cmp"`) || strings.Contains(gal, "user-attachments") || len(gal) > galleryBudget+64<<10 {
		t.Errorf("gallery isn't a self-contained slider page (%d bytes)", len(gal))
	}
	if !strings.Contains(errOut.String(), "huge") {
		t.Errorf("no warning for the oversize file: %q", errOut.String())
	}

	// A rerun with the switcher alone updates in place and removes the
	// general group and the gallery.
	before := map[string]int{}
	for n, a := range f.arts {
		before[n] = a.Number
	}
	var only []*prItem
	for _, it := range proofItems(t) {
		if it.Group == "Switcher" {
			only = append(only, it)
		}
	}
	out.Reset()
	if err := runMediaPR(ctx, tg, only, prOptions{artifact: "agentbox-proof"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if len(f.arts) != 2 || f.arts["agentbox-proof-general"] != nil || f.arts["agentbox-proof-gallery"] != nil {
		t.Errorf("after the rerun: %v", f.arts)
	}
	for _, n := range []string{"agentbox-proof", "agentbox-proof-switcher"} {
		if f.arts[n].Number != before[n] {
			t.Errorf("%s was made again (number %d, was %d), not updated", n, f.arts[n].Number, before[n])
		}
	}
	if f.versions["agentbox-proof"] != 3 { // placeholder, summary, rerun
		t.Errorf("main written %d times", f.versions["agentbox-proof"])
	}
	if !strings.Contains(out.String(), "Deleted agentbox-proof-general") {
		t.Errorf("output: %s", out.String())
	}
}

func TestMediaPRDryRunWritesNothing(t *testing.T) {
	f, tg := newFakeGitHub(t)
	var out bytes.Buffer
	if err := runMediaPR(context.Background(), tg, proofItems(t), prOptions{artifact: "agentbox-proof", dryRun: true, gallery: true}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if f.puts != 0 || len(f.uploads) != 0 {
		t.Errorf("a dry run wrote %d artifacts and %d uploads", f.puts, len(f.uploads))
	}
	for _, want := range []string{"Pull Request Artifacts preview for this gh login on o/r: on (checked just now)", "=== agentbox-proof-switcher (generic", "upload:switcher-after.png", "=== agentbox-proof-gallery (embedded_html"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("dry run lacks %q:\n%s", want, out.String())
		}
	}
}

func TestMediaPRPreviewOff(t *testing.T) {
	f, tg := newFakeGitHub(t)
	f.off = true
	var out bytes.Buffer
	opts := prOptions{artifact: "agentbox-proof", dryRun: true}
	if err := runMediaPR(context.Background(), tg, proofItems(t), opts, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"preview for this gh login on o/r: off: GitHub answered 404 Not Found to listing the pull request's artifacts (checked just now)",
		"description with gh pr edit --attach, not the Artifacts tab: the Artifacts preview is off",
		describeStart, "![Switcher before](./switcher-before.png) | ![The switcher lists every computer.](./switcher-after.png)",
		"1 recording(s) are in the agent's Media tab",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "huge") {
		t.Error("the oversize file is in the description")
	}
	// The answer is kept for the session: the next run doesn't ask.
	out.Reset()
	f.lists = 0
	if err := runMediaPR(context.Background(), tg, proofItems(t), opts, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if f.lists != 0 || !strings.Contains(out.String(), "cached from") {
		t.Errorf("not cached: %d lists\n%s", f.lists, out.String())
	}
	// --recheck asks again, and finds it on.
	f.off = false
	out.Reset()
	opts.recheck = true
	if err := runMediaPR(context.Background(), tg, proofItems(t), opts, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), ": on (checked just now)") {
		t.Errorf("recheck: %s", out.String())
	}
}

func TestMediaPRTypeChangeAndNoNumbers(t *testing.T) {
	f, tg := newFakeGitHub(t)
	f.arts["agentbox-proof-gallery"] = &fakeArtifact{Number: 50, Name: "agentbox-proof-gallery", Type: "generic"}
	f.next = 50
	f.noNumbers = true
	if err := runMediaPR(context.Background(), tg, proofItems(t), prOptions{artifact: "agentbox-proof", gallery: true}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if f.arts["agentbox-proof-gallery"].Type != "embedded_html" {
		t.Error("the gallery wasn't made again as HTML")
	}
	main := f.arts["agentbox-proof"].Body
	if !strings.Contains(main, "groups are sections of this artifact") || !strings.Contains(main, "## Switcher") || !strings.Contains(main, "[Switcher](#switcher)") {
		t.Errorf("no sections without numbers:\n%s", main)
	}
}

func TestWithSectionReplaces(t *testing.T) {
	body := withSection("Intro\n\n![shot](https://x)", describeStart+"\none\n"+describeEnd)
	body = withSection(body, describeStart+"\ntwo\n"+describeEnd)
	credit := withSection(withSection("Intro\n\nBuilt with [AgentBox](x)\n", describeStart+"\none\n"+describeEnd), describeStart+"\ntwo\n"+describeEnd)
	if credit != "Intro\n\n"+describeStart+"\ntwo\n"+describeEnd+"\n\nBuilt with [AgentBox](x)\n" {
		t.Errorf("the credit isn't last:\n%q", credit)
	}
	if strings.Count(body, describeStart) != 1 || !strings.Contains(body, "two") || strings.Contains(body, "one") || !strings.HasPrefix(body, "Intro\n\n![shot]") {
		t.Errorf("body:\n%s", body)
	}
}

func TestPairingAndGroupFlags(t *testing.T) {
	media := []api.MediaItem{
		{ID: "a", Name: "old-menu", Kind: "screenshot", Mime: "image/png"},
		{ID: "b", Name: "new-menu", Kind: "screenshot", Mime: "image/png"},
		{ID: "c", Name: "Before settings", Kind: "screenshot", Mime: "image/png"},
		{ID: "d", Name: "settings_after", Kind: "screenshot", Mime: "image/png"},
	}
	items, err := selectItems(media, []string{"old-menu", "new-menu", "Before settings", "settings_after"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyFlags(items, []string{"Menu=old-menu,new-menu"}, []string{"old-menu,new-menu"}); err != nil {
		t.Fatal(err)
	}
	groups := groupItems(items)
	if len(groups) != 2 || groups[0].Title != "Menu" || groups[1].Title != defaultGroup {
		t.Fatalf("groups %+v", groups)
	}
	for _, g := range groups {
		if pairs, rest := g.layout(); len(pairs) != 1 || len(rest) != 0 {
			t.Errorf("%s: %d pairs, %d alone", g.Title, len(pairs), len(rest))
		}
	}
	if g := groupItems([]*prItem{{Name: "x", Group: "Gallery"}}); g[0].Slug != "gallery-2" {
		t.Errorf("a group called Gallery is %q, which the gallery's artifact name takes", g[0].Slug)
	}
	if err := applyFlags(items, []string{"nope"}, nil); err == nil {
		t.Error("a malformed --group passed")
	}
	if err := applyFlags(items, nil, []string{"old-menu,missing"}); err == nil {
		t.Error("--pair with a missing item passed")
	}
}

func TestArtifactName(t *testing.T) {
	for n, ok := range map[string]bool{"agentbox-proof": true, "a": true, "My proof 1": true, "-x": false, "x-": false, "a/b": false, "": false, "123": false} {
		if (checkArtifactName(n) == nil) != ok {
			t.Errorf("%q: want %v", n, ok)
		}
	}
	if s := slug("Settings → Computers!", "x"); s != "settings-computers" {
		t.Errorf("slug %q", s)
	}
	if s := summaryLine("## Summary\n\n![x](y)\n\nIt works now.\n"); s != "It works now." {
		t.Errorf("summary %q", s)
	}
}
