package cli_test

import (
	"fmt"
	"net/http"
	"os"
	"testing"
)

// --replay asks for the page that plays the run, and doesn't save it over
// the other one.
func TestShareReplay(t *testing.T) {
	fakeDaemon(t, func(m *http.ServeMux) {
		m.HandleFunc("GET /v1/agents/web/agent-01/share", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, "<p>%s</p>", r.URL.RequestURI())
		})
	})
	t.Chdir(t.TempDir())
	for name, args := range map[string][]string{
		"web-agent-01.html":        {"share", "web/agent-01"},
		"web-agent-01-replay.html": {"share", "web/agent-01", "--replay"},
	} {
		out, err := run(t, "", args...)
		if err != nil {
			t.Fatal(err)
		}
		mustContain(t, out, "Saved "+name)
	}
	for name, want := range map[string]string{
		"web-agent-01.html":        "<p>/v1/agents/web/agent-01/share</p>",
		"web-agent-01-replay.html": "<p>/v1/agents/web/agent-01/share?replay=1</p>",
	} {
		if page, err := os.ReadFile(name); err != nil || string(page) != want {
			t.Errorf("%s has %q, %v", name, page, err)
		}
	}
}
