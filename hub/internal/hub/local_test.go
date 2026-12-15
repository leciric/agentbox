package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agentbox/hubapi"
)

// serveLocal serves fakeEnvironment as the hub's own AgentBox, as
// agentbox-hub --agentbox serves its daemon, with phones' requests answered
// by what the daemon saw of them.
func (h *testHub) serveLocal(ctx context.Context, id string) Environment {
	h.t.Helper()
	ln, e, err := h.server.ServeLocal(ctx, LocalEnvironment{ID: id, Name: "server", Version: "1.2.3", Hostname: "hub-0"})
	if err != nil {
		h.t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", fakeEnvironment())
	mux.HandleFunc(hubapi.EnvironmentPhonePath+"/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"path": r.URL.Path, "cookie": r.Header.Get("Cookie"), "authorization": r.Header.Get("Authorization"),
			"for": r.Header.Get("X-Forwarded-For"), "host": r.Header.Get("X-Forwarded-Host"), "proto": r.Header.Get("X-Forwarded-Proto"),
		})
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	h.t.Cleanup(func() { _ = srv.Close() })
	return e
}

func TestLocalEnvironmentWaitsForAnOwner(t *testing.T) {
	h := newTestHub(t)
	if _, _, err := h.server.ServeLocal(context.Background(), LocalEnvironment{Name: "server"}); !errors.Is(err, ErrNoOwner) {
		t.Fatalf("ServeLocal with no owner = %v", err)
	}
	h.server.Cluster = &Cluster{ID: "r1"}
	defer func() { h.server.Cluster = nil }()
	h.claim()
	if _, _, err := h.server.ServeLocal(context.Background(), LocalEnvironment{Name: "server"}); err == nil || !strings.Contains(err.Error(), "replicas") {
		t.Fatalf("ServeLocal on a replica = %v", err)
	}
}

func TestLocalEnvironment(t *testing.T) {
	h := newTestHub(t)
	owner := h.claim()
	other := h.signIn("other@example.com")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := h.serveLocal(ctx, "")
	if e.Name != "server" {
		t.Fatalf("environment = %+v", e)
	}
	api_ := "/v1/environments/" + e.ID + "/api"

	t.Run("it is the owner's, online", func(t *testing.T) {
		envs := decode[[]hubapi.HubEnvironment](t, h.do("GET", "/v1/environments", owner, nil), 200)
		if len(envs) != 1 || envs[0].ID != e.ID || !envs[0].Online || envs[0].Version != "1.2.3" || envs[0].Hostname != "hub-0" {
			t.Errorf("environments = %+v", envs)
		}
		if envs := decode[[]hubapi.HubEnvironment](t, h.do("GET", "/v1/environments", other, nil), 200); len(envs) != 0 {
			t.Errorf("another user's environments = %+v", envs)
		}
	})

	t.Run("the proxy reaches it, without the hub's credentials", func(t *testing.T) {
		got := decode[map[string]string](t, h.do("GET", api_+"/v1/version?x=1", owner, nil, "Cookie", "abx_session=abc"), 200)
		if got["version"] != "fake" || got["path"] != "/v1/version" || got["query"] != "x=1" || got["authorization"] != "" || got["cookie"] != "" {
			t.Errorf("the daemon saw %+v", got)
		}
	})

	t.Run("its event stream and WebSockets flow", func(t *testing.T) {
		resp := h.do("GET", api_+"/v1/events", owner, nil)
		defer func() { _ = resp.Body.Close() }()
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		if !strings.HasPrefix(string(buf[:n]), "event: usage") {
			t.Errorf("events began %q", buf[:n])
		}
		wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
		defer wcancel()
		conn, _, err := websocket.Dial(wctx, strings.Replace(h.http.URL, "http", "ws", 1)+api_+"/v1/echo", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + owner}}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.CloseNow() }()
		if err := conn.Write(wctx, websocket.MessageText, []byte("hi")); err != nil {
			t.Fatal(err)
		}
		if _, data, err := conn.Read(wctx); err != nil || string(data) != "echo: hi" {
			t.Errorf("echo = %q, %v", data, err)
		}
	})

	t.Run("nobody else reaches it", func(t *testing.T) {
		for _, c := range []struct {
			token  string
			status int
		}{{"", http.StatusUnauthorized}, {"abx_s_forged", http.StatusUnauthorized}, {other, http.StatusNotFound}} {
			resp := h.do("GET", api_+"/v1/version", c.token, nil)
			_ = resp.Body.Close()
			if resp.StatusCode != c.status {
				t.Errorf("GET with %q = %d, want %d", c.token, resp.StatusCode, c.status)
			}
		}
	})

	t.Run("it can't be deleted while served", func(t *testing.T) {
		resp := h.do("DELETE", "/v1/environments/"+e.ID, owner, nil)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusConflict {
			t.Errorf("DELETE = %d", resp.StatusCode)
		}
	})

	t.Run("phones reach its phone page, with no account", func(t *testing.T) {
		resp := h.do("POST", PathPhone+"lan/pair?x=1", "", nil,
			"Cookie", "abx_session=hubsecret; agentbox_phone=phonetoken", "X-Forwarded-Proto", "https")
		got := decode[map[string]string](t, resp, 200)
		if got["path"] != hubapi.EnvironmentPhonePath+"/lan/pair" || got["cookie"] != "agentbox_phone=phonetoken" ||
			got["for"] != "127.0.0.1" || got["host"] != strings.TrimPrefix(h.http.URL, "http://") || got["proto"] != "https" {
			t.Errorf("the daemon saw %+v", got)
		}
		resp = h.do("GET", "/phone", "", nil)
		_ = resp.Body.Close()
		if resp.Request.URL.Path != PathPhone {
			t.Errorf("/phone went to %s", resp.Request.URL.Path)
		}
	})

	t.Run("phones behind a trusted proxy are told apart", func(t *testing.T) {
		pair := func() string {
			// The phone claims to be 6.6.6.6; the proxy appends who it is.
			got := decode[map[string]string](t, h.do("POST", PathPhone+"lan/pair", "", nil, "X-Forwarded-For", "6.6.6.6, 203.0.113.9"), 200)
			return got["for"]
		}
		// Not trusted: a client's own header is never taken.
		if got := pair(); got != "127.0.0.1" {
			t.Errorf("with no trusted proxies the daemon was told %q; want the peer, 127.0.0.1", got)
		}
		h.server.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
		defer func() { h.server.TrustedProxies = nil }()
		if got := pair(); got != "203.0.113.9" {
			t.Errorf("behind a trusted proxy the daemon was told %q; want the client the proxy named, 203.0.113.9", got)
		}
	})

	t.Run("it is the same environment after a restart", func(t *testing.T) {
		cancel()
		waitFor(t, "the environment to go offline", func() bool { return h.server.heldEnvironment(e.ID) == nil })
		envs := decode[[]hubapi.HubEnvironment](t, h.do("GET", "/v1/environments", owner, nil), 200)
		if len(envs) != 1 || envs[0].Online {
			t.Errorf("stopped: environments = %+v", envs)
		}
		resp := h.do("GET", PathPhone, "", nil)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("the phone page while stopped = %d", resp.StatusCode)
		}
		again := h.serveLocal(context.Background(), e.ID)
		envs = decode[[]hubapi.HubEnvironment](t, h.do("GET", "/v1/environments", owner, nil), 200)
		if again.ID != e.ID || len(envs) != 1 || !envs[0].Online {
			t.Errorf("restarted as %+v: environments = %+v", again, envs)
		}
	})
}

// A hub serving no AgentBox of its own has no phone page.
func TestNoLocalEnvironmentNoPhones(t *testing.T) {
	h := newTestHub(t)
	resp := h.do("GET", PathPhone, "", nil)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET %s = %d %s", PathPhone, resp.StatusCode, body)
	}
}

// An environment ID that's gone, or another user's, isn't taken over: the
// owner gets a new one.
func TestLocalEnvironmentNotAnothersID(t *testing.T) {
	h := newTestHub(t)
	owner := h.claim()
	other := h.signIn("other@example.com")
	theirs := decode[hubapi.HubEnvironmentToken](t, h.do("POST", "/v1/environments", other, hubapi.HubCreateEnvironmentRequest{Name: "server"}), 201)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := h.serveLocal(ctx, theirs.Environment.ID)
	if e.ID == theirs.Environment.ID {
		t.Fatal("took another user's environment over")
	}
	envs := decode[[]hubapi.HubEnvironment](t, h.do("GET", "/v1/environments", owner, nil), 200)
	if len(envs) != 1 || envs[0].ID != e.ID {
		t.Errorf("owner's environments = %+v", envs)
	}
}
