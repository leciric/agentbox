package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

// A paired phone reads a live agent's changes as the review does, a file at a
// time: the changed files with their counts, then one file's patch. Nothing
// else of the diff or the worktree reaches it: not the whole diff, its stat,
// two files at once, a past agent's, or the files themselves.
func TestPhoneReadsAnAgentsDiffAFileAtATime(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Reminders page")
	commitOn(t, a, "a.txt")
	commitOn(t, a, "b.txt")

	d.srv.lan.mu.Lock()
	d.srv.lan.own = true
	d.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	d.srv.lan.mu.Unlock()
	port := freePort(t)
	on := true
	if _, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port}); err != nil {
		t.Fatal(err)
	}
	pairing, err := d.client.PairLAN(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(api.LANPairRequest{Secret: secretOf(t, pairing), Name: "Pixel", Bearer: true})
	app := &phoneClient{t: t, base: "http://127.0.0.1:" + strconv.Itoa(port), http: &http.Client{Timeout: 10 * time.Second}}
	code, out := app.do("POST", "/lan/pair", string(body))
	if code != http.StatusOK {
		t.Fatalf("pairing = %d %s", code, out)
	}
	var session api.LANSession
	if err := json.Unmarshal([]byte(out), &session); err != nil {
		t.Fatal(err)
	}
	auth := []string{"Authorization", "Bearer " + session.Token}
	diff := "/api/v1/agents/hello-stack/agent-01/diff"

	code, out = app.do("GET", diff+"?files=true", "", auth...)
	if code != http.StatusOK || out != "1\t0\ta.txt\n1\t0\tb.txt\n" {
		t.Fatalf("GET an agent's changed files from a phone = %d %q", code, out)
	}
	code, out = app.do("GET", diff+"?path="+url.QueryEscape("b.txt"), "", auth...)
	if code != http.StatusOK || !strings.Contains(out, "+++ b/b.txt") || strings.Contains(out, "a.txt") {
		t.Errorf("GET one file's diff from a phone = %d %q", code, out)
	}

	for _, path := range []string{
		diff,
		diff + "?stat=true",
		diff + "?files=1",
		diff + "?since=verdict",
		diff + "?path=",
		diff + "?path=a.txt&path=b.txt",
		diff + "?files=true&path=a.txt",
		diff + "?files=true&stat=true",
		"/api/v1/archived-agents/hello-stack/agent-01/diff?files=true",
		"/api/v1/agents/hello-stack/agent-01/files/read?path=a.txt",
		"/api/v1/agents/hello-stack/agent-01/files/status",
	} {
		if code, out := app.do("GET", path, "", auth...); code != http.StatusForbidden {
			t.Errorf("GET %s from a phone = %d %q, want it refused", path, code, out)
		}
	}
}

func TestLANDiffRefusal(t *testing.T) {
	t.Parallel()
	for q, ok := range map[string]bool{
		"files=true":         true,
		"path=cmd/main.go":   true,
		"path=a%20b.txt":     true,
		"":                   false,
		"files=false":        false,
		"stat=true":          false,
		"since=verdict":      false,
		"path=":              false,
		"path=%20":           false,
		"path=a&path=b":      false,
		"files=true&path=a":  false,
		"files=true&files=1": false,
		"path=a&stat=true":   false,
	} {
		v, err := url.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		if why := lanDiffRefusal(v); (why == "") != ok {
			t.Errorf("lanDiffRefusal(%q) = %q, want allowed %v", q, why, ok)
		}
	}
}
