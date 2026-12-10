package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"agentbox/internal/api"
)

// A paired phone reads a pull request's files and each one's diff before it
// merges, and changes nothing else about the pull request: no labels, no
// merging when green, and not the whole worktree diff of the agent behind it
// (it reads that a file at a time: TestPhoneReadsAnAgentsDiffAFileAtATime).
func TestPhoneReadsAPullRequestsDiff(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/acme/hello-stack/pulls/9/files" {
			t.Errorf("unexpected GitHub call: %s %s", r.Method, r.URL.Path)
			http.Error(w, "no", http.StatusTeapot)
			return
		}
		_, _ = w.Write([]byte(`[{"filename":"cmd/main.go","status":"modified","additions":1,"deletions":1,"patch":"@@ -1 +1 @@\n-a\n+b"}]`))
	}))
	defer stub.Close()
	d.setGitHub(t, stub.URL)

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

	code, out = app.do("GET", "/api/v1/projects/hello-stack/pulls/9/files", "", auth...)
	var files api.PullRequestFiles
	if code != http.StatusOK || json.Unmarshal([]byte(out), &files) != nil || len(files.Files) != 1 ||
		files.Files[0].Path != "cmd/main.go" || files.Files[0].Additions != 1 || !files.Files[0].HasDiff {
		t.Fatalf("GET a pull request's files from a phone = %d %s", code, out)
	}
	code, out = app.do("GET", "/api/v1/projects/hello-stack/pulls/9/diff?path="+url.QueryEscape("cmd/main.go"), "", auth...)
	var diff api.PullFileDiff
	if code != http.StatusOK || json.Unmarshal([]byte(out), &diff) != nil || diff.Patch != "@@ -1 +1 @@\n-a\n+b" {
		t.Errorf("GET a file's diff from a phone = %d %s", code, out)
	}

	for _, c := range [][2]string{
		{"POST", "/api/v1/projects/hello-stack/pulls/9/files"},
		{"POST", "/api/v1/projects/hello-stack/pulls/9/diff"},
		// Labels and merging when green are "merge"'s, which pairing doesn't give.
		{"POST", "/api/v1/projects/hello-stack/pulls/9/labels"},
		{"POST", "/api/v1/projects/hello-stack/pulls/9/merge-when-green"},
		{"DELETE", "/api/v1/projects/hello-stack/pulls/9/merge-when-green"},
		{"GET", "/api/v1/agents/hello-stack/agent-01/diff"},
		{"GET", "/api/v1/projects/hello-stack/files/read?path=go.mod"},
	} {
		if code, out := app.do(c[0], c[1], `{}`, auth...); code != http.StatusForbidden {
			t.Errorf("%s %s from a phone = %d %s", c[0], c[1], code, out)
		}
	}
}
