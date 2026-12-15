package lan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"agentbox/internal/api"
)

// Phones on the local network (internal/daemon/lan.go) reach a daemon that
// runs in a VM through the computer the VM runs on: the network is that
// computer's, and the VM's own network isn't on it. While the daemon has
// phones on, a process on that computer opens their port there, on every
// interface, and passes each request on to the daemon over its socket, under
// /v1/lan/net/, where the daemon serves phones and checks they're paired.
// Every request goes there: nothing of the rest of the daemon's API is
// reachable from the network. It says how that went, and at which of the
// computer's addresses, every ReportEvery (PUT /v1/lan/host).
//
// Which process that is depends on the front end: the supervisor of a Cloud
// Hypervisor or vz VM (internal/hostvm/chv), `agentbox vm lan` beside a Lima
// VM on a Mac (internal/hostvm), and the app's relay on Windows
// (internal/hostwsl).
//
// The same process opens the port apps on this computer reach AgentBox's MCP
// endpoint at, without a hub (internal/daemon/remotemcplocal.go), while the
// daemon has an app paired for it: on the loopback address only, where only
// this computer reaches it, and passing on /mcp alone, to api.MCPLocalPath,
// where the daemon checks the app's token. It asks GET
// /v1/remote/mcp/local/host and answers PUT, every ReportEvery too.

// The same process opens the port a Codex login in the VM waits for its
// browser callback on (internal/daemon/logincallback.go), 1455, while the
// daemon says one runs: on the loopback address only, passing everything on
// to api.LoginCallbackPath. It asks GET /v1/auth/callback/host and answers
// PUT, every ReportEvery too. Windows' relay doesn't: WSL2 already reaches
// the distro's localhost from Windows' (NoLoginCallback).

// ReportEvery is how often a Forward looks at whether phones are on, and
// reports on its port.
const ReportEvery = 3 * time.Second

// How often a Forward asks the firewall again while the port is open: every
// firewallEvery while it warns, as the user may be allowing it, and every
// firewallQuiet otherwise, as a rule may come to block it.
const (
	firewallEvery = time.Minute
	firewallQuiet = 10 * time.Minute
)

// Forward opens phones' port on this computer for a daemon in a VM.
type Forward struct {
	// Listen opens the port; Addresses are this computer's, as Addresses.
	Listen    func(port int) (net.Listener, error)
	Addresses func() []string
	// ListenLocal opens the local MCP port, on this computer's loopback
	// address.
	ListenLocal func(port int) (net.Listener, error)
	// ListenCallback opens a login's callback port, on this computer's
	// loopback address. NoLoginCallback opens none, where the VM's localhost
	// is this computer's already (WSL2).
	ListenCallback  func(port int) (net.Listener, error)
	NoLoginCallback bool
	// Open is false while the VM is paused, when nothing is asked of the
	// daemon and phones are told so.
	Open func() bool
	// Firewall says what of this computer's firewall would turn phones away
	// from port, and what to allow: "" when nothing does, or it can't tell.
	// nil asks nothing.
	Firewall func(ctx context.Context, port int) string
	Logf     func(format string, args ...any)

	// daemon reaches the daemon's API; proxy passes phones' requests on,
	// and mcpProxy apps'.
	daemon        *http.Client
	proxy         http.Handler
	mcpProxy      http.Handler
	callbackProxy http.Handler

	srv     *http.Server
	port    int
	err     string
	warning string    // what Firewall said
	asked   time.Time // when

	// The local MCP port, while it's wanted.
	mcpSrv  *http.Server
	mcpPort int
	mcpErr  string

	// A login's callback port, while one waits for it.
	cbSrv  *http.Server
	cbPort int
	cbErr  string
}

// NewForward is a Forward to the daemon whose socket dial reaches.
func NewForward(dial func(ctx context.Context) (net.Conn, error), logf func(string, ...any)) *Forward {
	transport := &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		IdleConnTimeout: 30 * time.Second,
	}
	target := &url.URL{Scheme: "http", Host: "agentbox", Path: "/v1/lan/net"}
	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1, // the event stream
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "AgentBox's daemon doesn't answer: "+err.Error(), http.StatusBadGateway)
		},
	}
	mcpTarget := &url.URL{Scheme: "http", Host: "agentbox", Path: api.MCPLocalPath}
	mcpProxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(mcpTarget)
			pr.Out.URL.Path, pr.Out.URL.RawPath, pr.Out.URL.RawQuery = mcpTarget.Path, "", ""
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "AgentBox's daemon doesn't answer: "+err.Error(), http.StatusBadGateway)
		},
	}
	callbackTarget := &url.URL{Scheme: "http", Host: "agentbox", Path: api.LoginCallbackPath}
	callbackProxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(callbackTarget)
			pr.SetXForwarded() // X-Forwarded-Host: the Host the browser sent, which the daemon passes on
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "AgentBox's daemon doesn't answer: "+err.Error(), http.StatusBadGateway)
		},
	}
	loopback := func(port int) (net.Listener, error) { return net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)) }
	return &Forward{
		daemon:         &http.Client{Transport: transport, Timeout: 5 * time.Second},
		proxy:          proxy,
		mcpProxy:       mcpProxy,
		callbackProxy:  callbackProxy,
		Listen:         func(port int) (net.Listener, error) { return net.Listen("tcp", fmt.Sprintf(":%d", port)) },
		ListenLocal:    loopback,
		ListenCallback: loopback,
		Addresses:   Addresses,
		Open:        func() bool { return true },
		Logf:        logf,
	}
}

// Run keeps the port as the daemon wants it until ctx ends, and closes it.
func (f *Forward) Run(ctx context.Context) {
	defer f.close()
	for {
		f.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(ReportEvery):
		}
	}
}

// tick opens or closes the port to match what the daemon says, and reports.
func (f *Forward) tick(ctx context.Context) {
	if !f.Open() {
		return
	}
	f.tickMCP(ctx)
	f.tickCallback(ctx)
	var st api.LANStatus
	if err := f.call(ctx, http.MethodGet, "/v1/lan", nil, &st); err != nil {
		return // the daemon isn't up, or is restarting: leave things as they are
	}
	if !st.Enabled {
		if f.srv != nil {
			f.closePhones()
			f.Logf("phones: port %d closed", f.port)
			_ = f.call(ctx, http.MethodPut, "/v1/lan/host", api.LANHostReport{Port: f.port}, nil)
		}
		return
	}
	if f.srv != nil && f.port != st.Port {
		f.closePhones()
	}
	if f.srv == nil {
		f.port, f.err, f.warning, f.asked = st.Port, "", "", time.Time{}
		ln, err := f.Listen(st.Port)
		if err != nil {
			f.err = fmt.Sprintf("port %d can't be opened on this computer: %v", st.Port, err)
		} else {
			f.srv = &http.Server{Handler: f.handler(), ReadHeaderTimeout: 10 * time.Second}
			go func(srv *http.Server) { _ = srv.Serve(ln) }(f.srv)
			f.Logf("phones: port %d open, passed on to the daemon", st.Port)
		}
	}
	// Report first: asking the firewall (PowerShell, on Windows) can take many
	// seconds, and the port is open meanwhile. What it says comes in a second
	// report when it changes the warning.
	f.report(ctx)
	every := firewallQuiet
	if f.warning != "" {
		every = firewallEvery
	}
	if f.srv != nil && f.Firewall != nil && time.Since(f.asked) >= every {
		was := f.warning
		f.warning, f.asked = f.Firewall(ctx, f.port), time.Now()
		if f.warning != was {
			if f.warning != "" {
				f.Logf("phones: %s", f.warning)
			}
			f.report(ctx)
		}
	}
}

// report tells the daemon how phones' port is (PUT /v1/lan/host).
func (f *Forward) report(ctx context.Context) {
	report := api.LANHostReport{Port: f.port, Listening: f.srv != nil, Error: f.err, Warning: f.warning, Addresses: f.Addresses()}
	if report.Addresses == nil {
		report.Addresses = []string{}
	}
	_ = f.call(ctx, http.MethodPut, "/v1/lan/host", report, nil)
}

func (f *Forward) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !f.Open() {
			http.Error(w, "AgentBox's VM is paused.", http.StatusServiceUnavailable)
			return
		}
		f.proxy.ServeHTTP(w, r)
	})
}

func (f *Forward) close() {
	f.closePhones()
	f.closeMCP()
	f.closeCallback()
}

func (f *Forward) closeCallback() {
	if f.cbSrv != nil {
		_ = f.cbSrv.Close()
		f.cbSrv = nil
	}
}

// tickCallback opens or closes a login's callback port to match what the
// daemon says, and reports on it while it's wanted.
func (f *Forward) tickCallback(ctx context.Context) {
	if f.NoLoginCallback {
		return
	}
	var want api.LoginCallbackHost
	if err := f.call(ctx, http.MethodGet, "/v1/auth/callback/host", nil, &want); err != nil {
		return // a daemon from before it, or one that isn't up
	}
	was := f.cbSrv != nil || f.cbErr != ""
	if f.cbSrv != nil && (!want.Open || f.cbPort != want.Port) {
		f.closeCallback()
		f.Logf("login callback: port %d closed", f.cbPort)
	}
	if !want.Open {
		f.cbErr = ""
		if was {
			_ = f.call(ctx, http.MethodPut, "/v1/auth/callback/host", api.LoginCallbackHostReport{Port: f.cbPort}, nil)
		}
		return
	}
	if f.cbSrv == nil {
		f.cbPort = want.Port
		ln, err := f.ListenCallback(want.Port)
		if err != nil {
			msg := fmt.Sprintf("port %d can't be opened on this computer: %v", want.Port, err)
			if msg != f.cbErr {
				f.Logf("login callback: %s", msg)
			}
			f.cbErr = msg
		} else {
			f.cbErr = ""
			f.cbSrv = &http.Server{Handler: f.callbackHandler(), ReadHeaderTimeout: 10 * time.Second}
			go func(srv *http.Server) { _ = srv.Serve(ln) }(f.cbSrv)
			f.Logf("login callback: port %d open on this computer's loopback address, passed on to the VM", want.Port)
		}
	}
	_ = f.call(ctx, http.MethodPut, "/v1/auth/callback/host", api.LoginCallbackHostReport{Port: f.cbPort, Listening: f.cbSrv != nil, Error: f.cbErr}, nil)
}

// callbackHandler passes on whatever the browser asks of a login's callback
// port.
func (f *Forward) callbackHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !f.Open() {
			http.Error(w, "AgentBox's VM is paused.", http.StatusServiceUnavailable)
			return
		}
		f.callbackProxy.ServeHTTP(w, r)
	})
}

func (f *Forward) closePhones() {
	if f.srv != nil {
		_ = f.srv.Close()
		f.srv = nil
	}
}

func (f *Forward) closeMCP() {
	if f.mcpSrv != nil {
		_ = f.mcpSrv.Close()
		f.mcpSrv = nil
	}
}

// tickMCP opens or closes the local MCP port to match what the daemon says,
// and reports on it while it's wanted.
func (f *Forward) tickMCP(ctx context.Context) {
	var want api.MCPLocalHost
	if err := f.call(ctx, http.MethodGet, "/v1/remote/mcp/local/host", nil, &want); err != nil {
		return // a daemon from before it, or one that isn't up
	}
	was := f.mcpSrv != nil || f.mcpErr != ""
	if f.mcpSrv != nil && (!want.Open || f.mcpPort != want.Port) {
		f.closeMCP()
		f.Logf("remote mcp: port %d closed", f.mcpPort)
	}
	if !want.Open {
		f.mcpErr = ""
		if was {
			_ = f.call(ctx, http.MethodPut, "/v1/remote/mcp/local/host", api.MCPLocalHostReport{Port: f.mcpPort}, nil)
		}
		return
	}
	if f.mcpSrv == nil {
		f.mcpPort = want.Port
		ln, err := f.ListenLocal(want.Port)
		if err != nil {
			msg := fmt.Sprintf("port %d can't be opened on this computer: %v", want.Port, err)
			if msg != f.mcpErr {
				f.Logf("remote mcp: %s", msg)
			}
			f.mcpErr = msg
		} else {
			f.mcpErr = ""
			f.mcpSrv = &http.Server{Handler: f.mcpHandler(), ReadHeaderTimeout: 10 * time.Second}
			go func(srv *http.Server) { _ = srv.Serve(ln) }(f.mcpSrv)
			f.Logf("remote mcp: port %d open on this computer's loopback address, passed on to the daemon", want.Port)
		}
	}
	_ = f.call(ctx, http.MethodPut, "/v1/remote/mcp/local/host", api.MCPLocalHostReport{Port: f.mcpPort, Listening: f.mcpSrv != nil, Error: f.mcpErr}, nil)
}

// mcpHandler passes on what an app sends /mcp, and nothing else.
func (f *Forward) mcpHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if !f.Open() {
			http.Error(w, "AgentBox's VM is paused.", http.StatusServiceUnavailable)
			return
		}
		f.mcpProxy.ServeHTTP(w, r)
	})
}

func (f *Forward) call(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://agentbox"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := f.daemon.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return errors.New(resp.Status)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}
