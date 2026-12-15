package hub

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// The web app opened at a deeper path loads its assets from /, and a script
// that isn't there (one of the build before an upgrade) is a 404, not the
// page: the browser refuses HTML as a script and shows a blank page.
func TestWebAppServesItsPageAndFiles(t *testing.T) {
	files := fstest.MapFS{
		"index.html":           {Data: []byte(`<html><head><script type="module" src="./assets/web-new.js"></script></head></html>`)},
		"assets/web-new.js":    {Data: []byte(`console.log(1)`)},
		"manifest.webmanifest": {Data: []byte(`{}`)},
	}
	h := webApp(files)
	get := func(path string) (int, string, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		body, _ := io.ReadAll(rec.Body)
		return rec.Code, rec.Header().Get("Content-Type"), string(body)
	}
	for _, tc := range []struct {
		path   string
		status int
		kind   string
		base   bool
	}{
		{path: "/", status: 200, kind: "text/html"},
		{path: "/assets/web-new.js", status: 200, kind: "text/javascript"},
		{path: "/manifest.webmanifest", status: 200},
		{path: "/environments", status: 200, kind: "text/html"},
		{path: "/environments/abc", status: 200, kind: "text/html", base: true},
		{path: "/a/b/c", status: 200, kind: "text/html", base: true},
		{path: "/assets/web-old.js", status: 404},
		{path: "/a/assets/web-new.js", status: 404},
		{path: "/favicon.ico", status: 404},
	} {
		code, kind, body := get(tc.path)
		if code != tc.status {
			t.Errorf("GET %s: %d, want %d", tc.path, code, tc.status)
			continue
		}
		if tc.kind != "" && !strings.HasPrefix(kind, tc.kind) {
			t.Errorf("GET %s: Content-Type %q, want %s", tc.path, kind, tc.kind)
		}
		if hasBase := strings.Contains(body, `<base href="/">`); hasBase != tc.base {
			t.Errorf("GET %s: <base href=\"/\"> %v, want %v", tc.path, hasBase, tc.base)
		}
	}
}
