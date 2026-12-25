//go:build linux

package pool_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/poolkey"
	"agentbox/internal/runnerapi"
)

// poolKeys are a new pool's runner key and a connect key made from it.
func poolKeys(t *testing.T) (runnerKey, connectKey string) {
	t.Helper()
	k, err := poolkey.New()
	if err != nil {
		t.Fatal(err)
	}
	return k.String(), connectKeyOf(t, k.String())
}

// testKeys are the keys of the pool the test under way connects: none, for one
// in the clear, or bothWays'.
var testKeys struct{ runner, connect string }

// bothWays runs a test on a pool in the clear, and on an encrypted one.
func bothWays(t *testing.T, f func(t *testing.T)) {
	t.Run("clear", f)
	t.Run("encrypted", func(t *testing.T) {
		testKeys.runner, testKeys.connect = poolKeys(t)
		defer func() { testKeys.runner, testKeys.connect = "", "" }()
		f(t)
	})
}

func connectKeyOf(t *testing.T, runnerKey string) string {
	t.Helper()
	k, err := poolkey.ParseRunnerKey(runnerKey)
	if err != nil {
		t.Fatal(err)
	}
	c, err := k.ConnectKey("test")
	if err != nil {
		t.Fatal(err)
	}
	return c.String()
}

// secureSetup is a placement on a stand-in hub with a connected runner that
// has runnerKey ("" for none), and a client with connectKey.
func secureSetup(t *testing.T, runnerKey, connectKey string) (h *hubtest.Hub, c *pool.Client, id string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	h = hubtest.New(t)
	cfg := pool.Config{Name: "team", Hub: h.URL, Token: h.PoolToken(), Key: connectKey}
	if err := cfg.Check(); err != nil {
		t.Fatal(err)
	}
	c = pool.NewClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "k", Label: "agentbox/a", Repo: "file:///nowhere", Branch: "agentbox/a"})
	if err != nil {
		t.Fatal(err)
	}
	startRunner(t, testHub{URL: h.URL, Token: h.PoolToken(), Secret: h.RunnerSecret(), Key: runnerKey}, "runner")
	if _, err := c.WaitConnected(ctx, p.ID, 10*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	return h, c, p.ID
}

// tap is a hub that reads, and may change, what a daemon and a runner send
// each other: it ends the daemon's WebSocket and dials the runner's itself,
// as a real one could, and keeps every byte of every message.
type tap struct {
	mu     sync.Mutex
	seen   bytes.Buffer
	paths  map[string]int
	change func(msg []byte) // given each message for the runner, before it goes on
}

func (tp *tap) intercept(w http.ResponseWriter, r *http.Request, runner http.RoundTripper) bool {
	path := "/" + r.PathValue("path")
	tp.mu.Lock()
	if tp.paths == nil {
		tp.paths = map[string]int{}
	}
	tp.paths[path]++
	tp.mu.Unlock()
	if r.Header.Get("Upgrade") == "" {
		body, _ := io.ReadAll(r.Body)
		tp.keep(body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		return false
	}
	header := http.Header{}
	for _, k := range []string{hubapi.HeaderResume, hubapi.HeaderResumeOffset} {
		if v := r.Header.Get(k); v != "" {
			header.Set(k, v)
		}
	}
	ctx := r.Context()
	far, resp, err := websocket.Dial(ctx, "ws://runner"+path+"?"+r.URL.RawQuery, &websocket.DialOptions{HTTPClient: &http.Client{Transport: runner}, HTTPHeader: header})
	if err != nil {
		if resp != nil {
			w.Header().Set(runnerapi.HeaderRunner, resp.Header.Get(runnerapi.HeaderRunner))
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}
		return true
	}
	for _, k := range []string{hubapi.HeaderResume, hubapi.HeaderResumeOffset} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	near, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return true
	}
	near.SetReadLimit(-1)
	far.SetReadLimit(-1)
	pass := func(dst, src *websocket.Conn, change bool) {
		defer func() { _ = dst.CloseNow(); _ = src.CloseNow() }()
		for {
			kind, msg, err := src.Read(ctx)
			if err != nil {
				return
			}
			tp.keep(msg)
			tp.mu.Lock()
			f := tp.change
			tp.mu.Unlock()
			if change && f != nil {
				f(msg)
			}
			if dst.Write(ctx, kind, msg) != nil {
				return
			}
		}
	}
	go pass(near, far, false)
	pass(far, near, true)
	return true
}

func (tp *tap) keep(b []byte) {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	tp.seen.Write(b)
}

func (tp *tap) saw(s string) bool {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	return bytes.Contains(tp.seen.Bytes(), []byte(s))
}

// What a daemon and a runner say to each other goes through the hub: a tap
// there reads all of it on a pool in the clear, which is what shows the tap
// works, and none of it on an encrypted one.
func TestHubCannotReadAnEncryptedPool(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users; this runs it as the test's own")
	}
	for name, encrypted := range map[string]bool{"clear": false, "encrypted": true} {
		t.Run(name, func(t *testing.T) {
			var rk, ck string
			if encrypted {
				rk, ck = poolKeys(t)
			}
			h, c, id := secureSetup(t, rk, ck)
			tp := &tap{}
			h.Intercept(tp.intercept)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			// A setup that fails to clone has still sent everything.
			_, _ = c.Setup(ctx, id, runnerapi.Setup{Repo: "file:///nowhere", Branch: "agentbox/a", User: me(t), GitToken: "SECRET-git-token"})
			var out bytes.Buffer
			if _, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: []string{"cat"}}, strings.NewReader("SECRET-stdin"), &out, nil, nil); err != nil || out.String() != "SECRET-stdin" {
				t.Fatalf("cat = %q, %v", out.String(), err)
			}
			file := filepath.Join(t.TempDir(), "SECRET-path")
			u := me(t)
			if err := c.WriteFile(ctx, id, file, []byte("SECRET-file"), u.UID, u.GID, 0o644); err != nil {
				t.Fatal(err)
			}
			// The agent's socket.
			sock := filepath.Join(t.TempDir(), "SECRET-sock")
			go func() {
				_ = c.Listen(ctx, id, sock, func() (net.Conn, error) {
					a, b := net.Pipe()
					go func() { _, _ = io.WriteString(a, "SECRET-from-daemon"); _ = a.Close() }()
					return b, nil
				})
			}()
			var got []byte
			for ctx.Err() == nil {
				if conn, err := net.Dial("unix", sock); err == nil {
					got, _ = io.ReadAll(conn)
					_ = conn.Close()
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if string(got) != "SECRET-from-daemon" {
				t.Fatalf("through the agent's socket: %q", got)
			}

			for _, s := range []string{"SECRET-git-token", "SECRET-stdin", "SECRET-file", "SECRET-from-daemon"} {
				if tp.saw(s) != !encrypted {
					t.Errorf("the hub saw %s = %t, want %t", s, tp.saw(s), !encrypted)
				}
			}
			if encrypted && tp.saw("SECRET") {
				t.Error("the hub saw something of what went through")
			}
			for path := range tp.paths {
				if encrypted && path != runnerapi.PathSecure {
					t.Errorf("an encrypted pool's daemon asked the hub for %s", path)
				}
			}
		})
	}
}

// A hub that ends the encryption itself, with a key of its own, is refused
// before anything is sent to it: by the daemon, and by the runner.
func TestHubThatSwapsKeysIsRefused(t *testing.T) {
	rk, ck := poolKeys(t)
	h, c, id := secureSetup(t, rk, ck)
	evilKey, evilConnect := poolKeys(t)
	evil, err := poolkey.ParseIdentity(evilKey)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan int64, 100) // what each connection got to read past the handshake
	h.Intercept(func(w http.ResponseWriter, r *http.Request, _ http.RoundTripper) bool {
		var resumes hubapi.ResumeServer
		conn, err := resumes.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil || conn == nil {
			return true
		}
		cfg := evil.Server(id, runnerapi.SecureMux, runnerapi.SecureListen)
		// Whoever answers, it wants to hear them.
		cfg.ClientAuth, cfg.VerifyConnection = tls.RequestClientCert, nil
		s := tls.Server(conn, cfg)
		n, _ := io.Copy(io.Discard, s)
		got <- n
		return true
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err = c.Setup(ctx, id, runnerapi.Setup{GitToken: "SECRET"})
	if !errors.Is(err, pool.ErrRunnerKey) {
		t.Fatalf("setting up through a hub with its own key = %v, want ErrRunnerKey", err)
	}
	if err := c.Listen(ctx, id, "/tmp/x.sock", nil); !errors.Is(err, pool.ErrRunnerKey) {
		t.Errorf("the agent's socket through a hub with its own key = %v, want ErrRunnerKey", err)
	}
	for range 2 {
		if n := <-got; n != 0 {
			t.Errorf("the hub got %d bytes out of the daemon", n)
		}
	}
	if pool.EncryptionProblem(c.Pool) == nil {
		t.Error("the pool doesn't say anything is wrong")
	}

	// The other half: the hub to the real runner, with a key of its own.
	h.Intercept(nil)
	posing := *c
	posing.Pool.Key = evilConnect
	if _, err := posing.Info(ctx, id); !errors.Is(err, pool.ErrRunnerKey) {
		t.Errorf("a daemon of another pool = %v, want ErrRunnerKey", err)
	}
	// And the honest daemon is served once the hub behaves: the retry's wait
	// is a second.
	time.Sleep(1100 * time.Millisecond)
	if info, err := c.Info(ctx, id); err != nil || !info.Encrypted {
		t.Fatalf("the real runner = %+v, %v", info, err)
	}
	if err := pool.EncryptionProblem(c.Pool); err != nil {
		t.Errorf("still a problem: %v", err)
	}
}

// A hub that changes what goes through breaks the connection, and nothing it
// made comes out of it.
func TestHubThatChangesBytesBreaksTheConnection(t *testing.T) {
	rk, ck := poolKeys(t)
	h, c, id := secureSetup(t, rk, ck)
	tp := &tap{}
	h.Intercept(tp.intercept)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Info(ctx, id); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	tp.mu.Lock()
	tp.change = func(msg []byte) {
		if len(msg) > 20 { // a piece of the stream, not an acknowledgement
			msg[len(msg)-1] ^= 1
		}
	}
	tp.mu.Unlock()
	if _, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: []string{"touch", marker}}, nil, io.Discard, io.Discard, nil); err == nil {
		t.Error("a command whose bytes the hub changed ran")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the runner ran it")
	}
}

// Another computer of the same pool, with a connect key of its own and the
// hub's help, can't get at an agent's machine: the first computer it served is
// the only one.
func TestRunnerServesOneComputer(t *testing.T) {
	rk, ck := poolKeys(t)
	_, c, id := secureSetup(t, rk, ck)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Info(ctx, id); err != nil {
		t.Fatal(err)
	}
	other := *c // the same pool token: the hub lets it through
	other.Pool.Key = connectKeyOf(t, rk)
	for name, f := range map[string]func() error{
		"info": func() error { _, err := other.Info(ctx, id); return err },
		"run": func() error {
			_, err := other.Run(ctx, id, runnerapi.ExecRequest{Command: []string{"true"}}, nil, nil, nil, nil)
			return err
		},
		"listen": func() error { return other.Listen(ctx, id, "/tmp/x.sock", nil) },
	} {
		if err := f(); err == nil || !strings.Contains(err.Error(), "already serves another computer") {
			t.Errorf("%s from another computer = %v, want it refused saying why", name, err)
		}
	}
	if _, err := c.Info(ctx, id); err != nil {
		t.Errorf("the agent's own computer after that: %v", err)
	}
}

// With a key on one side only, nothing goes in the clear, and each says what
// is wrong before the setup's credentials are sent.
func TestEncryptionFailsClosed(t *testing.T) {
	t.Run("a runner with no key", func(t *testing.T) {
		_, ck := poolKeys(t)
		h, c, id := secureSetup(t, "", ck)
		testRefused(t, h, c, id, pool.ErrNoRunnerKey)
	})
	t.Run("a runner older than keys", func(t *testing.T) {
		rk, ck := poolKeys(t)
		h, c, id := secureSetup(t, rk, ck)
		tp := &tap{}
		old := func(w http.ResponseWriter, r *http.Request, _ http.RoundTripper) bool {
			tp.keep([]byte(r.URL.Path))
			w.Header().Set(runnerapi.HeaderRunner, "0.19.0")
			http.NotFound(w, r)
			return true
		}
		h.Intercept(old)
		if _, err := c.Setup(context.Background(), id, runnerapi.Setup{GitToken: "SECRET"}); !errors.Is(err, pool.ErrNoRunnerKey) {
			t.Fatalf("= %v, want ErrNoRunnerKey", err)
		}
		if tp.saw(runnerapi.PathSetup) || tp.saw(runnerapi.PathMux) {
			t.Error("it tried in the clear")
		}
	})
	t.Run("a daemon with no key", func(t *testing.T) {
		rk, _ := poolKeys(t)
		h, c, id := secureSetup(t, rk, "")
		testRefused(t, h, c, id, pool.ErrEncryptedOnly)
		// A daemon older than keys goes the old way when there is no mux.
		older := *c
		older.NoMux = true
		if _, err := older.Info(context.Background(), id); !errors.Is(err, pool.ErrEncryptedOnly) {
			t.Errorf("the old way = %v, want ErrEncryptedOnly", err)
		}
	})
}

func testRefused(t *testing.T, h *hubtest.Hub, c *pool.Client, id string, want error) {
	t.Helper()
	tp := &tap{}
	h.Intercept(tp.intercept)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Setup(ctx, id, runnerapi.Setup{GitToken: "SECRET"}); !errors.Is(err, want) {
		t.Errorf("setup = %v, want %v", err, want)
	}
	if _, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: []string{"echo", "SECRET"}}, nil, nil, nil, nil); !errors.Is(err, want) {
		t.Errorf("run = %v, want %v", err, want)
	}
	if _, err := c.Dial(ctx, id, 5900); !errors.Is(err, want) {
		t.Errorf("dial = %v, want %v", err, want)
	}
	if err := c.WriteFile(ctx, id, "/tmp/SECRET", nil, 0, 0, 0o600); !errors.Is(err, want) {
		t.Errorf("write = %v, want %v", err, want)
	}
	if tp.saw("SECRET") {
		t.Error("something was sent in the clear")
	}
	if err := pool.EncryptionProblem(c.Pool); !errors.Is(err, want) {
		t.Errorf("the pool's problem = %v, want %v", err, want)
	}
}

// A pool that was encrypted isn't connected again in the clear by accident,
// and keeps its session secret, on which its agents' sessions depend.
func TestSaveKeepsAPoolEncrypted(t *testing.T) {
	path := pool.File(t.TempDir())
	_, ck := poolKeys(t)
	cfg := pool.Config{Name: "team", Hub: "https://hub.example.com", Token: hubapi.PoolTokenPrefix + "x"}
	save := func(key string) error { c := cfg; c.Key = key; return pool.Save(path, c) }
	if err := save(""); err != nil {
		t.Fatal(err)
	}
	k1, err := pool.SessionKey(path, "team", "r", "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := save(ck); err != nil {
		t.Fatalf("encrypting a pool: %v", err)
	}
	if err := save(""); !errors.Is(err, pool.ErrWouldDecrypt) {
		t.Fatalf("connecting it in the clear again = %v, want ErrWouldDecrypt", err)
	}
	if err := save("abx_ck_nonsense"); err == nil {
		t.Fatal("a key that isn't one was saved")
	}
	if k2, err := pool.SessionKey(path, "team", "r", "b"); err != nil || !bytes.Equal(k1, k2) {
		t.Fatalf("the agent's session key changed (%v)", err)
	}
	// The way back.
	if ok, err := pool.Remove(path, "team"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := save(""); err != nil {
		t.Fatalf("connecting it anew in the clear: %v", err)
	}
}
