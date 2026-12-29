package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --focus measures the element in a real browser: in the viewport, scrolled
// into it when it is below, and in the whole page; a selector that matches
// nothing, or isn't one, says so. Skipped where there is no Chromium.
func TestFindElementInChromium(t *testing.T) {
	bin, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("no chromium")
	}
	dir := t.TempDir()
	page := `<html><body style="margin:0"><div id="top" style="position:absolute;left:100px;top:50px;width:200px;height:40px">x</div>` +
		`<div id="low" style="position:absolute;left:0;top:1500px;width:400px;height:100px">y</div><p style="display:none" id="hidden">z</p></body></html>`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--headless=new", "--no-sandbox", "--disable-gpu", "--remote-debugging-port=0",
		"--user-data-dir="+dir, "--window-size=800,600", "data:text/html,"+url.PathEscape(page))
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var port string
	for port == "" && ctx.Err() == nil {
		if data, err := os.ReadFile(filepath.Join(dir, "DevToolsActivePort")); err == nil && strings.Contains(string(data), "\n") {
			port, _, _ = strings.Cut(string(data), "\n") // whole: it is written as it is read
		} else {
			time.Sleep(100 * time.Millisecond)
		}
	}
	var ws string
	for ws == "" && ctx.Err() == nil {
		resp, err := http.Get("http://127.0.0.1:" + port + "/json/list")
		if err == nil {
			var pages []struct{ Type, URL, WebSocketDebuggerURL string }
			_ = json.NewDecoder(resp.Body).Decode(&pages)
			_ = resp.Body.Close()
			for _, p := range pages {
				if p.Type == "page" && strings.HasPrefix(p.URL, "data:") {
					ws = p.WebSocketDebuggerURL
				}
			}
		}
		if ws == "" {
			time.Sleep(100 * time.Millisecond)
		}
	}
	conn, _, err := websocketDial(ctx, ws, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	s := &devtoolsSession{conn: conn}
	// Closed rather than killed, which leaves its other processes writing in
	// dir as it is removed.
	defer func() {
		_ = s.call(ctx, "Browser.close", nil, nil)
		_ = cmd.Wait()
	}()

	box, err := findElement(ctx, s, "#top", true)
	for err != nil && strings.Contains(err.Error(), "matches nothing") && ctx.Err() == nil {
		time.Sleep(100 * time.Millisecond) // still loading
		box, err = findElement(ctx, s, "#top", true)
	}
	if err != nil {
		t.Fatal(err)
	}
	if box.X != 100 || box.Y != 50 || box.W != 200 || box.H != 40 || box.ViewW <= 0 || box.ViewH <= 0 {
		t.Errorf("#top = %+v", box)
	}
	box, err = findElement(ctx, s, "#low", true)
	if err != nil {
		t.Fatal(err)
	}
	if box.ScrollY <= 0 || box.Y < 0 || box.Y+box.H > box.ViewH+1 {
		t.Errorf("#low wasn't scrolled into view: %+v", box)
	}
	if f, ok := clipFocus(box.X/box.ViewW, box.Y/box.ViewH, box.W/box.ViewW, box.H/box.ViewH); !ok || f.H <= 0 {
		t.Errorf("#low's focus = %+v", f)
	}
	// In the whole page, it is where it is, whatever the scroll.
	if box.Y+box.ScrollY != 1500 {
		t.Errorf("#low in the page at %v", box.Y+box.ScrollY)
	}
	for sel, want := range map[string]string{"#nope": "matches nothing", "[[": "isn't a CSS selector", "#hidden": "isn't shown"} {
		if _, err := findElement(ctx, s, sel, true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("findElement(%q) = %v, want %q", sel, err, want)
		}
	}
}
