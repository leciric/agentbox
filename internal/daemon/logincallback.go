package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/lan"
)

// Codex's browser login listens on localhost:1455 for OpenAI's redirect, and
// in AgentBox's VM that is the VM's localhost, which the browser on the user's
// computer can't reach. So while such a login runs, the computer passes the
// port on: the process there that already opens phones' and the local MCP
// port for the daemon (lan.Forward: a Cloud Hypervisor VM's supervisor, or
// `agentbox vm lan` beside Lima's) asks GET /v1/auth/callback/host, opens
// 127.0.0.1:1455 on its own loopback address while it says open, reports how
// that went (PUT), and sends what the browser asks of it to
// api.LoginCallbackPath, which passes it on to 127.0.0.1:1455 here.
//
// A login holds the port open for as long as it runs: the daemon's own (the
// app's button, codexlogin.go) directly, and `agentbox auth codex` with a
// request it keeps open (POST /v1/auth/callback/hold), so a command that dies
// gives it back. Either waits for the computer's report before starting
// Codex, so the sign-in page isn't offered before its callback can arrive,
// and fails with what the computer said when the port is taken there.
//
// WSL2 needs none of it: Windows' localhost reaches what listens on the
// distro's (localhostForwarding), so Windows' relay doesn't open the port, and
// the daemon doesn't wait for it (loginCallbackForwarded).

// loginCallbackWait is how long a login waits for the computer to say how the
// port is: it asks every lan.ReportEvery. A variable for tests.
var loginCallbackWait = 3*lan.ReportEvery + time.Second

// loginCallback is whether a login waits for its callback, and what the
// computer last said of the port.
type loginCallback struct {
	mu    sync.Mutex
	holds int
	// host is the computer's last report since the port was first held, nil
	// before it.
	host    *api.LoginCallbackHostReport
	changed chan struct{} // closed, and replaced, on every report
}

// hold keeps the port open until release is called.
func (c *loginCallback) hold() (release func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.holds == 0 {
		c.host = nil // what was said before is of a port no one wanted
	}
	c.holds++
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.holds--
		})
	}
}

func (c *loginCallback) open() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.holds > 0
}

func (c *loginCallback) report(r api.LoginCallbackHostReport) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.holds == 0 {
		return // the computer saying it closed it
	}
	c.host = &r
	if c.changed != nil {
		close(c.changed)
		c.changed = nil
	}
}

// wait is the computer's answer, once the port is open there or it has said
// why it can't be, or an error after timeout when nothing answers.
func (c *loginCallback) wait(ctx context.Context, timeout time.Duration) (api.LoginCallbackHostReport, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		c.mu.Lock()
		host := c.host
		if host != nil && (host.Listening || host.Error != "") {
			c.mu.Unlock()
			return *host, nil
		}
		if c.changed == nil {
			c.changed = make(chan struct{})
		}
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return api.LoginCallbackHostReport{}, fmt.Errorf("nothing on your computer passed port %d on to AgentBox's VM within %s: a VM started by an older AgentBox doesn't until it restarts (agentbox vm stop, then agentbox vm start)", api.CodexCallbackPort, timeout.Round(time.Second))
			}
			return api.LoginCallbackHostReport{}, ctx.Err()
		}
	}
}

// openLoginCallback holds the port for a login in this VM and waits until
// the browser can reach it, or says why it can't. Outside a VM whose
// computer must pass it on, it holds nothing.
func (s *Server) openLoginCallback(ctx context.Context) (release func(), err error) {
	if !s.loginCallbackForwarded {
		return func() {}, nil
	}
	release = s.loginCallback.hold()
	report, err := s.loginCallback.wait(ctx, loginCallbackWait)
	if err == nil && !report.Listening {
		err = fmt.Errorf("the browser login can't finish: %s", report.Error)
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// getLoginCallbackHost tells the computer's forwarder whether to open the
// port.
func (s *Server) getLoginCallbackHost(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, api.LoginCallbackHost{Port: api.CodexCallbackPort, Open: s.loginCallback.open()})
}

// loginCallbackHostReport is the forwarder saying how the port is.
func (s *Server) loginCallbackHostReport(w http.ResponseWriter, r *http.Request) error {
	var req api.LoginCallbackHostReport
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Error != "" {
		s.logf("login callback: %s", req.Error)
	}
	s.loginCallback.report(req)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// holdLoginCallback is `agentbox auth codex` in this VM keeping the port
// open while its own `codex login` runs: it answers with the computer's
// report as soon as there is one, then keeps the response open until the
// command hangs up.
func (s *Server) holdLoginCallback(w http.ResponseWriter, r *http.Request) error {
	report := api.LoginCallbackHostReport{Port: api.CodexCallbackPort, Listening: true}
	release := func() {}
	if s.loginCallbackForwarded {
		release = s.loginCallback.hold()
		var err error
		if report, err = s.loginCallback.wait(r.Context(), loginCallbackWait); err != nil {
			release()
			return err
		}
	}
	defer release()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(report); err != nil {
		return nil
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if report.Listening {
		<-r.Context().Done()
	}
	return nil
}

// loginCallbackProxy passes on what the computer's forwarder sends
// api.LoginCallbackPath to the login listening here, while one holds the
// port. The Host the browser sent goes on with it: the forwarder puts it in
// X-Forwarded-Host.
func (s *Server) loginCallbackProxy() http.Handler {
	target := func() *url.URL {
		return &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(s.loginCallbackTarget()))}
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target())
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, api.LoginCallbackPath)
			pr.Out.URL.RawPath = ""
			if pr.Out.URL.Path == "" {
				pr.Out.URL.Path = "/"
			}
			pr.Out.Host = pr.In.Header.Get("X-Forwarded-Host")
			if pr.Out.Host == "" {
				pr.Out.Host = fmt.Sprintf("localhost:%d", api.CodexCallbackPort)
			}
			pr.Out.Header.Del("X-Forwarded-Host")
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Del("X-Forwarded-Proto")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "The Codex login in AgentBox's VM doesn't answer: "+err.Error(), http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.loginCallback.open() {
			http.Error(w, "No login in AgentBox's VM is waiting for this page: start it again.", http.StatusNotFound)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

// loginCallbackTarget is the port the login listens on here: Codex's,
// unless a test says otherwise.
func (s *Server) loginCallbackTarget() int {
	if s.loginCallbackPort != 0 {
		return s.loginCallbackPort
	}
	return api.CodexCallbackPort
}
