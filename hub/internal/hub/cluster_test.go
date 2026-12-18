package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
)

// replica is one of a test's hub replicas on a shared database.
type replica struct {
	*testHub
	internal *httptest.Server
}

// newReplicas serves n replicas of a hub on the database dsn, each with its
// own store, as pods are, beating their hearts until the test ends.
func newReplicas(t *testing.T, dsn string, n int) []*replica {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var out []*replica
	for i := range n {
		store, err := OpenStore(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		s := &Server{Store: store, Version: "test", Log: newTestLog(t, string(rune('a'+i)))}
		internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.InternalHandler().ServeHTTP(w, r) }))
		s.Cluster = &Cluster{ID: string(rune('a' + i)), Address: strings.TrimPrefix(internal.URL, "http://"), Secret: "the replicas' shared secret"}
		if err := s.Register(ctx); err != nil {
			t.Fatal(err)
		}
		go s.RunCluster(ctx)
		h := newTestHubWith(t, store)
		h.server = s
		h.http.Config.Handler = s.Handler()
		t.Cleanup(internal.Close)
		out = append(out, &replica{testHub: h, internal: internal})
	}
	return out
}

// testLog keeps a replica's log, shown when the test fails: logging to t
// from the replica's goroutines once the test ended is a race.
type testLog struct {
	name string
	mu   *sync.Mutex
	b    *strings.Builder
}

func newTestLog(t *testing.T, name string) testLog {
	l := testLog{name: name, mu: &sync.Mutex{}, b: &strings.Builder{}}
	t.Cleanup(func() {
		if t.Failed() {
			l.mu.Lock()
			t.Logf("replica %s's log:\n%s", name, l.b.String())
			l.mu.Unlock()
		}
	})
	return l
}

func (l testLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(b)
}

// service stands for the hubs' Kubernetes Service: it passes every request,
// WebSockets included, to the first replica that isn't draining.
func service(t *testing.T, replicas ...*replica) *httptest.Server {
	proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		for _, r := range replicas {
			if !r.server.Draining() {
				u, _ := url.Parse(r.http.URL)
				pr.SetURL(u)
				return
			}
		}
	}}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	return srv
}

// testRunner is a runner's tunnel as internal/runner keeps it: dialled
// again after a drop, at once when the hub asks (hubapi.ServeTunnel), while
// the old tunnel finishes what it carries.
type testRunner struct {
	tunnels atomic.Int32 // how many tunnels it opened
	gone    chan struct{}
}

func runTestRunner(t *testing.T, hub, token string, h http.Handler) *testRunner {
	return runTestRunnerOf(t, hub, token, h, true)
}

// runTestRunnerOf is runTestRunner, or with redial false a runner from
// before hubapi.PathTunnelRedial: it only dials again once its tunnel drops.
func runTestRunnerOf(t *testing.T, hub, token string, h http.Handler, redial bool) *testRunner {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	tr := &testRunner{gone: make(chan struct{})}
	go func() {
		defer close(tr.gone)
		for ctx.Err() == nil {
			conn, resp, err := websocket.Dial(ctx, hubapi.WebSocketURL(hub)+hubapi.PathPoolRunnerConnect, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
			if resp != nil && resp.StatusCode == http.StatusGone {
				return
			}
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			conn.SetReadLimit(-1)
			session, err := yamux.Server(websocket.NetConn(ctx, conn, websocket.MessageBinary), hubapi.TunnelConfig())
			if err != nil {
				continue
			}
			n := tr.tunnels.Add(1)
			context.AfterFunc(ctx, func() { _ = session.Close() })
			tunnel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Tunnel", fmt.Sprint(n))
				h.ServeHTTP(w, r)
			})
			if !redial {
				_ = (&http.Server{Handler: tunnel}).Serve(session)
			} else if err := hubapi.ServeTunnel(session, tunnel); errors.Is(err, hubapi.ErrTunnelRedial) {
				continue
			}
			_ = session.Close()
			time.Sleep(50 * time.Millisecond)
		}
	}()
	return tr
}

// get asks for path with token, answering the status, the body and which
// of the runner's tunnels carried it.
func get(t *testing.T, base, path, token string) (int, string, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", base+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header.Get("X-Tunnel")
}

// TestReplicasShareRunners is two hub replicas on one database: a runner
// connected to A is reached through B, and A going away hands the runner's
// tunnel over to B, finishing the request it was carrying, without the
// placement ever looking disconnected, so its agent carries on.
func TestReplicasShareRunners(t *testing.T) {
	eachDatabase(t, func(t *testing.T, dsn string) {
		rs := newReplicas(t, dsn, 2)
		a, b := rs[0], rs[1]
		svc := service(t, a, b)
		h := &poolHub{testHub: a.testHub}
		h.token = h.newToken(hubapi.PoolTokenUser, "ana")
		h.secret = h.newToken(hubapi.PoolTokenRunner, "")
		p, _ := h.place(h.token, "a")
		c := h.claim("pod-1", 0)
		api := hubapi.PoolRunnerAPI(p.ID)

		release := make(chan struct{})
		slow := make(chan struct{}, 1)
		runner := http.NewServeMux()
		runner.HandleFunc("/v1/hello", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "hello") })
		runner.HandleFunc("/v1/slow", func(w http.ResponseWriter, r *http.Request) {
			slow <- struct{}{}
			<-release
			_, _ = io.WriteString(w, "done")
		})
		runner.HandleFunc("/v1/ws", func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = c.CloseNow() }()
			kind, msg, err := c.Read(r.Context())
			if err == nil {
				_ = c.Write(r.Context(), kind, msg)
			}
		})
		tr := runTestRunner(t, svc.URL, c.RunnerToken, runner)
		waitHeld(t, a, b, p.ID)

		// Through B, which holds no tunnel: passed to A.
		if b.server.poolRunner(p.ID) != nil {
			t.Fatal("B holds the tunnel too")
		}
		if code, body, tunnel := get(t, b.http.URL, api+"/v1/hello", h.token); code != 200 || body != "hello" || tunnel != "1" {
			t.Fatalf("through B = %d %q on tunnel %q", code, body, tunnel)
		}
		viaB := decode[hubapi.PoolPlacement](t, b.do("GET", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
		if viaB.Status != hubapi.PoolConnected {
			t.Fatalf("B says the placement is %s", viaB.Status)
		}
		if stats, err := b.server.poolNow(context.Background()); err != nil || stats.Running != 1 || stats.Starting != 0 {
			t.Fatalf("B's pool now = %+v, %v", stats, err)
		}
		// A WebSocket through B, to A, to the runner.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, hubapi.WebSocketURL(b.http.URL)+api+"/v1/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + h.token}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := ws.Write(ctx, websocket.MessageText, []byte("hi")); err != nil {
			t.Fatal(err)
		}
		if _, msg, err := ws.Read(ctx); err != nil || string(msg) != "hi" {
			t.Fatalf("echo through B = %q, %v", msg, err)
		}
		_ = ws.CloseNow()

		// Something long under way through A as it is told to go.
		type answer struct {
			code         int
			body, tunnel string
		}
		inflight := make(chan answer, 1)
		go func() {
			code, body, tunnel := get(t, svc.URL, api+"/v1/slow", h.token)
			inflight <- answer{code, body, tunnel}
		}()
		<-slow
		drained := make(chan struct{})
		go func() {
			defer close(drained)
			drainCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			a.server.Drain(drainCtx)
		}()
		// The runner dials again, through the Service, which sends it to B,
		// and B records it.
		waitHeld(t, b, a, p.ID)
		if tr.tunnels.Load() != 2 {
			t.Fatalf("the runner opened %d tunnels, want 2", tr.tunnels.Load())
		}
		// New requests go to the new tunnel, through either replica...
		for _, base := range []string{b.http.URL, a.http.URL, svc.URL} {
			if code, body, tunnel := get(t, base, api+"/v1/hello", h.token); code != 200 || body != "hello" || tunnel != "2" {
				t.Fatalf("after the handover, through %s = %d %q on tunnel %q", base, code, body, tunnel)
			}
		}
		// ...while A still holds the old one for what it carries.
		select {
		case <-drained:
			t.Fatal("A closed the old tunnel with a request on it")
		case <-time.After(300 * time.Millisecond):
		}
		if readyz := status(a.do("GET", hubapi.PathReady, "", nil)); readyz != http.StatusServiceUnavailable {
			t.Fatalf("A's readyz while draining = %d", readyz)
		}
		if readyz := status(b.do("GET", hubapi.PathReady, "", nil)); readyz != http.StatusOK {
			t.Fatalf("B's readyz = %d", readyz)
		}
		close(release)
		if got := <-inflight; got.code != 200 || got.body != "done" || got.tunnel != "1" {
			t.Fatalf("the request in flight = %+v", got)
		}
		select {
		case <-drained:
		case <-time.After(10 * time.Second):
			t.Fatal("A didn't finish draining")
		}

		// The placement never looked disconnected, nor its runner gone: the
		// daemon has nothing to replace.
		after := decode[hubapi.PoolPlacement](t, b.do("GET", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
		if after.Status != hubapi.PoolConnected || after.Left != "" {
			t.Fatalf("after the handover = %+v", after)
		}
		if code, body, tunnel := get(t, b.http.URL, api+"/v1/hello", h.token); code != 200 || body != "hello" || tunnel != "2" {
			t.Fatalf("after A went = %d %q on tunnel %q", code, body, tunnel)
		}
		select {
		case <-tr.gone:
			t.Fatal("the runner stopped")
		default:
		}

		// Ending the placement through A... which is gone: through B, which
		// closes the tunnel B holds, and the runner is told to go.
		decode[hubapi.PoolPlacement](t, b.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
		select {
		case <-tr.gone:
		case <-time.After(10 * time.Second):
			t.Fatal("the runner stayed after its placement ended")
		}
	})
}

// TestReplicaEndsAnotherReplicasRunner is a placement ended on the replica
// that doesn't hold its runner: the one that does closes the tunnel.
func TestReplicaEndsAnotherReplicasRunner(t *testing.T) {
	eachDatabase(t, func(t *testing.T, dsn string) {
		rs := newReplicas(t, dsn, 2)
		a, b := rs[0], rs[1]
		h := &poolHub{testHub: a.testHub}
		h.token = h.newToken(hubapi.PoolTokenUser, "ana")
		h.secret = h.newToken(hubapi.PoolTokenRunner, "")
		p, _ := h.place(h.token, "a")
		c := h.claim("pod-1", 0)
		tr := runTestRunner(t, a.http.URL, c.RunnerToken, http.NotFoundHandler())
		waitHeld(t, a, b, p.ID)
		decode[hubapi.PoolPlacement](t, b.do("DELETE", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
		select {
		case <-tr.gone:
		case <-time.After(10 * time.Second):
			t.Fatal("A kept the tunnel of a placement B ended")
		}
	})
}

// TestReplicasShareEnvironments is an environment connected to A, reached
// by its owner through B, and listed as online there.
func TestReplicasShareEnvironments(t *testing.T) {
	eachDatabase(t, func(t *testing.T, dsn string) {
		rs := newReplicas(t, dsn, 2)
		a, b := rs[0], rs[1]
		owner := a.claim()
		env := decode[hubapi.HubEnvironmentToken](t, a.do("POST", hubapi.PathEnvironments, owner, hubapi.HubCreateEnvironmentRequest{Name: "vps"}), 201)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "env "+r.URL.Path) })
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			for ctx.Err() == nil {
				conn, _, err := websocket.Dial(ctx, hubapi.WebSocketURL(a.http.URL)+hubapi.PathConnect, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + env.Token}}})
				if err != nil {
					time.Sleep(50 * time.Millisecond)
					continue
				}
				session, _ := yamux.Server(websocket.NetConn(ctx, conn, websocket.MessageBinary), hubapi.TunnelConfig())
				context.AfterFunc(ctx, func() { _ = session.Close() })
				_ = hubapi.ServeTunnel(session, handler)
			}
		}()
		waitFor(t, "the environment on A", func() bool {
			_, ok := b.server.remoteTunnel(context.Background(), tunnelEnvironment, env.Environment.ID)
			return a.server.heldEnvironment(env.Environment.ID) != nil && ok
		})
		envs := decode[[]hubapi.HubEnvironment](t, b.do("GET", hubapi.PathEnvironments, owner, nil), 200)
		if len(envs) != 1 || !envs[0].Online {
			t.Fatalf("B lists %+v", envs)
		}
		if code, body, _ := get(t, b.http.URL, hubapi.EnvironmentAPI(env.Environment.ID)+"/v1/agents", owner); code != 200 || body != "env /v1/agents" {
			t.Fatalf("through B = %d %q", code, body)
		}
	})
}

// TestReplicasSharePairings is a pairing asked of A, approved on B and
// answered by either: it is in the database, not in A's memory.
func TestReplicasSharePairings(t *testing.T) {
	eachDatabase(t, func(t *testing.T, dsn string) {
		rs := newReplicas(t, dsn, 2)
		a, b := rs[0], rs[1]
		owner := a.claim()
		p := a.pair(hubapi.HubPairRequest{Kind: hubapi.PairDevice, Label: "phone"})
		if r := b.poll(p); r.Status != hubapi.PairPending {
			t.Fatalf("B polled %+v", r)
		}
		decode[hubapi.HubPairingInfo](t, b.do("GET", hubapi.PathPairings+"/"+p.Code, owner, nil), 200)
		decode[hubapi.HubPairingInfo](t, b.do("POST", hubapi.PathPairings+"/"+p.Code+"/approve", owner, nil), 200)
		if code := status(a.do("POST", hubapi.PathPairings+"/"+p.Code+"/deny", owner, nil)); code != http.StatusConflict {
			t.Fatalf("denying on A what B approved = %d", code)
		}
		r := a.poll(p)
		if r.Status != hubapi.PairApproved || r.Session == nil {
			t.Fatalf("A answered %+v", r)
		}
		if code := status(b.do("POST", hubapi.PathPairToken, "", hubapi.HubPairTokenRequest{Secret: p.Secret})); code != http.StatusNotFound {
			t.Fatalf("the token a second time, from B = %d", code)
		}
	})
}

// TestInternalPortWantsTheSecret is the internal port refusing a request
// without the replicas' secret, or with another.
func TestInternalPortWantsTheSecret(t *testing.T) {
	rs := newReplicas(t, "sqlite:"+t.TempDir()+"/hub.db", 1)
	for _, secret := range []string{"", "a guess"} {
		req, _ := http.NewRequest("GET", rs[0].internal.URL+hubapi.PathInfo, nil)
		if secret != "" {
			req.Header.Set(internalSecretHeader, secret)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if status(resp) != http.StatusForbidden {
			t.Errorf("secret %q: %d", secret, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest("GET", rs[0].internal.URL+hubapi.PathInfo, nil)
	req.Header.Set(internalSecretHeader, "the replicas' shared secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var info hubapi.HubInfo
	_ = json.NewDecoder(resp.Body).Decode(&info)
	if status(resp) != 200 || info.Version != "test" {
		t.Errorf("with the secret: %d %+v", resp.StatusCode, info)
	}
}

// waitHeld waits until holder holds the runner of placement id, and other
// knows it.
func waitHeld(t *testing.T, holder, other *replica, id string) {
	t.Helper()
	waitFor(t, "the runner's tunnel on "+holder.server.Cluster.ID, func() bool {
		o, ok := other.server.remoteTunnel(context.Background(), tunnelRunner, id)
		return holder.server.poolRunner(id) != nil && ok && o.Replica == holder.server.Cluster.ID
	})
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited 10s for %s", what)
}

// TestReplicaDrainsARunnerThatCantRedial is a runner from before the redial
// (the runners of a release from before replicas, during the upgrade): A
// closes its tunnel once nothing is on it, and it dials again, to B.
func TestReplicaDrainsARunnerThatCantRedial(t *testing.T) {
	eachDatabase(t, func(t *testing.T, dsn string) {
		rs := newReplicas(t, dsn, 2)
		a, b := rs[0], rs[1]
		svc := service(t, a, b)
		h := &poolHub{testHub: a.testHub}
		h.token = h.newToken(hubapi.PoolTokenUser, "ana")
		h.secret = h.newToken(hubapi.PoolTokenRunner, "")
		p, _ := h.place(h.token, "a")
		c := h.claim("pod-1", 0)
		api := hubapi.PoolRunnerAPI(p.ID)
		hello := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "hello") })
		tr := runTestRunnerOf(t, svc.URL, c.RunnerToken, hello, false)
		waitHeld(t, a, b, p.ID)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		a.server.Drain(ctx)
		waitHeld(t, b, a, p.ID)
		if code, body, tunnel := get(t, b.http.URL, api+"/v1/hello", h.token); code != 200 || body != "hello" || tunnel != "2" {
			t.Fatalf("after the drain = %d %q on tunnel %q", code, body, tunnel)
		}
		after := decode[hubapi.PoolPlacement](t, b.do("GET", hubapi.PathPoolPlacements+"/"+p.ID, h.token, nil), 200)
		if after.Status != hubapi.PoolConnected || after.Left != "" {
			t.Fatalf("after the drain = %+v", after)
		}
		if tr.tunnels.Load() != 2 {
			t.Fatalf("the runner opened %d tunnels, want 2", tr.tunnels.Load())
		}
	})
}

// TestReplicaThatDied is a replica that stopped without a word: its tunnels
// don't count once its heartbeat is old, and nothing is passed to it.
func TestReplicaThatDied(t *testing.T) {
	eachDatabase(t, func(t *testing.T, dsn string) {
		rs := newReplicas(t, dsn, 2)
		a, b := rs[0], rs[1]
		h := &poolHub{testHub: a.testHub}
		h.token = h.newToken(hubapi.PoolTokenUser, "ana")
		h.secret = h.newToken(hubapi.PoolTokenRunner, "")
		p, _ := h.place(h.token, "a")
		c := h.claim("pod-1", 0)
		runTestRunner(t, a.http.URL, c.RunnerToken, http.NotFoundHandler())
		waitHeld(t, a, b, p.ID)
		// A's last heartbeat, long ago.
		if err := b.store.SaveReplica(context.Background(), Replica{ID: "a", Address: a.server.Cluster.Address, StartedAt: time.Now().Add(-time.Hour), SeenAt: time.Now().Add(-time.Minute)}); err != nil {
			t.Fatal(err)
		}
		if b.server.runnerConnected(context.Background(), p.ID) {
			t.Fatal("B counts a dead replica's tunnel")
		}
		if code, _, _ := get(t, b.http.URL, hubapi.PoolRunnerAPI(p.ID)+"/v1/x", h.token); code != http.StatusServiceUnavailable {
			t.Fatalf("through B to a dead replica = %d", code)
		}
	})
}

// TestReplicaRecordsItsTunnelsAgain is a replica whose tunnel records were
// lost (another forgot it while its heartbeat couldn't reach the database):
// its next heartbeat records them again, with no runner dialling again.
func TestReplicaRecordsItsTunnelsAgain(t *testing.T) {
	eachDatabase(t, func(t *testing.T, dsn string) {
		rs := newReplicas(t, dsn, 2)
		a, b := rs[0], rs[1]
		h := &poolHub{testHub: a.testHub}
		h.token = h.newToken(hubapi.PoolTokenUser, "ana")
		h.secret = h.newToken(hubapi.PoolTokenRunner, "")
		p, _ := h.place(h.token, "a")
		c := h.claim("pod-1", 0)
		tr := runTestRunner(t, a.http.URL, c.RunnerToken, http.NotFoundHandler())
		waitHeld(t, a, b, p.ID)
		if _, err := a.store.(*SQLStore).exec(context.Background(), `DELETE FROM hub_tunnels`); err != nil {
			t.Fatal(err)
		}
		if b.server.runnerConnected(context.Background(), p.ID) {
			t.Fatal("B still sees the tunnel")
		}
		a.server.restoreTunnels(context.Background())
		waitHeld(t, a, b, p.ID)
		if n := tr.tunnels.Load(); n != 1 {
			t.Fatalf("the runner dialled %d times", n)
		}
	})
}

// TestStopReadyFailsReadyzOnly: told to stop, the hub is unready at once while
// it still serves (its own AgentBox stops through it), without draining yet.
func TestStopReadyFailsReadyzOnly(t *testing.T) {
	h := newTestHub(t)
	if got := status(h.do("GET", hubapi.PathReady, "", nil)); got != http.StatusOK {
		t.Fatalf("readyz before = %d", got)
	}
	h.server.StopReady()
	if got := status(h.do("GET", hubapi.PathReady, "", nil)); got != http.StatusServiceUnavailable {
		t.Fatalf("readyz after StopReady = %d", got)
	}
	if h.server.Draining() {
		t.Fatal("StopReady began draining")
	}
}
