//go:build linux && !noagentbox

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/pool"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// freeAddr is a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// shortDir is a temporary directory short enough for the daemon's unix
// sockets (107 bytes), which t.TempDir() may not be.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "abh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// hubRun is agentbox-hub running in the test, as its main runs it.
type hubRun struct {
	t    *testing.T
	url  string
	out  *lockedBuffer
	stop context.CancelFunc
	done chan struct{} // closed once it returned, with err
	err  error
}

func startHub(t *testing.T, db, data string) *hubRun {
	t.Helper()
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	h := &hubRun{t: t, url: "http://" + addr, out: &lockedBuffer{}, stop: cancel, done: make(chan struct{})}
	cmd := newRootCmd()
	cmd.SetArgs([]string{"--listen", addr, "--db", "sqlite:" + db, "--agentbox", "--agentbox-data", data})
	cmd.SetOut(h.out)
	cmd.SetErr(h.out)
	go func() {
		h.err = cmd.ExecuteContext(ctx)
		close(h.done)
	}()
	h.waitLog("listening on")
	t.Cleanup(func() {
		cancel()
		select {
		case <-h.done:
		case <-time.After(time.Minute):
			t.Error("the hub didn't stop")
		}
	})
	return h
}

func (h *hubRun) waitLog(s string) {
	h.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if strings.Contains(h.out.String(), s) {
			return
		}
	}
	h.t.Fatalf("the hub never logged %q:\n%s", s, h.out.String())
}

func (h *hubRun) do(method, path, token string, body any) (int, []byte) {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.url+path, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (h *hubRun) environments(token string) []hubapi.HubEnvironment {
	h.t.Helper()
	code, b := h.do("GET", hubapi.PathEnvironments, token, nil)
	var envs []hubapi.HubEnvironment
	if code != 200 || json.Unmarshal(b, &envs) != nil {
		h.t.Fatalf("environments = %d %s", code, b)
	}
	return envs
}

// TestAgentboxServer runs agentbox-hub --agentbox: the daemon waits for the
// hub's owner and pool, then is the owner's environment, online, reached
// through the hub's proxy by the owner alone; it stops with the hub, and is
// the same environment, with the same pool token, when the hub starts again.
func TestAgentboxServer(t *testing.T) {
	t.Setenv("AGENTBOX_UPDATE_URL", "http://127.0.0.1:1")
	t.Setenv("AGENTBOX_RELEASES_URL", "http://127.0.0.1:1")
	agentboxEvery = 50 * time.Millisecond
	dir := shortDir(t)
	db, data := filepath.Join(dir, "hub.db"), filepath.Join(dir, "ab")
	h := startHub(t, db, data)

	h.waitLog("waiting, as the hub has no owner yet")
	link := regexp.MustCompile(`#(\S+)`).FindStringSubmatch(h.out.String())
	if link == nil {
		t.Fatalf("no setup link in:\n%s", h.out.String())
	}
	code, b := h.do("POST", hubapi.PathSetup, "", hubapi.HubSetupRequest{Secret: link[1], Label: "test"})
	var sess hubapi.HubSession
	if code != 200 || json.Unmarshal(b, &sess) != nil {
		t.Fatalf("setup = %d %s", code, b)
	}
	owner := sess.Token

	// Without a runner secret the hub has no pool: the daemon doesn't start.
	h.waitLog("waiting, as the hub has no agent pool yet")
	if envs := h.environments(owner); len(envs) != 0 {
		t.Fatalf("an environment before the pool: %+v", envs)
	}
	if code, b := h.do("POST", hubapi.PathPoolTokens, owner, hubapi.PoolTokenRequest{Kind: hubapi.PoolTokenRunner, Label: "runners"}); code != 201 {
		t.Fatalf("runner secret = %d %s", code, b)
	}
	h.waitLog("AgentBox server: the environment server")

	envs := h.environments(owner)
	if len(envs) != 1 || !envs[0].Online || envs[0].Name != "server" {
		t.Fatalf("environments = %+v", envs)
	}
	id := envs[0].ID
	apiPath := "/v1/environments/" + id + "/api"
	code, b = h.do("GET", apiPath+"/v1/version", owner, nil)
	var v api.VersionInfo
	if code != 200 || json.Unmarshal(b, &v) != nil || v.Server == nil || v.Server.Pool != agentboxPool || !strings.HasPrefix(v.Server.Hub, "http://127.0.0.1:") {
		t.Fatalf("version through the hub = %d %s", code, b)
	}
	if code, _ := h.do("GET", apiPath+"/v1/version", "", nil); code != http.StatusUnauthorized {
		t.Errorf("version with no sign-in = %d", code)
	}
	if code, _ := h.do("DELETE", "/v1/environments/"+id, owner, nil); code != http.StatusConflict {
		t.Errorf("deleting it = %d", code)
	}
	// Phones pair with the hub's address.
	on := true
	if code, b := h.do("PATCH", apiPath+"/v1/lan", owner, api.UpdateLANRequest{Enabled: &on}); code != 200 || !strings.Contains(string(b), strings.Replace(h.url, "127.0.0.1", "localhost", 1)+"/phone/") {
		t.Errorf("phones on = %d %s", code, b)
	}
	if code, b := h.do("GET", "/phone/lan/session", "", nil); code != http.StatusUnauthorized {
		t.Errorf("an unpaired phone's session = %d %s", code, b)
	}
	if strings.Contains(h.out.String(), "abx_k_") {
		t.Error("the hub printed its pool token")
	}
	saved, err := pool.Find(pool.File(filepath.Join(data, "config")), agentboxPool)
	if err != nil {
		t.Fatal(err)
	}

	// SIGTERM: the daemon stops with the hub, and lets its data go.
	h.stop()
	select {
	case <-h.done:
		if h.err != nil {
			t.Fatalf("the hub stopped with %v\n%s", h.err, h.out.String())
		}
	case <-time.After(time.Minute):
		t.Fatal("the hub didn't stop")
	}

	h = startHub(t, db, data)
	h.waitLog("AgentBox server: the environment server")
	envs = h.environments(owner)
	if len(envs) != 1 || envs[0].ID != id || !envs[0].Online {
		t.Fatalf("after a restart: environments = %+v", envs)
	}
	again, err := pool.Find(pool.File(filepath.Join(data, "config")), agentboxPool)
	if err != nil || again.Token != saved.Token {
		t.Errorf("the pool token changed with the restart (%v)", err)
	}
	if code, _ := h.do("GET", apiPath+"/v1/version", owner, nil); code != 200 {
		t.Errorf("version after a restart = %d", code)
	}
}
