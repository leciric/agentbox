package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/agentrt"
	"agentbox/internal/api"
	"agentbox/internal/connectors"
)

// The preview proxy makes http://<port>.<agent>.<project>.localhost:7777 reach
// port <port> of that agent, so you can open agents' servers in your own
// browser without knowing their IP addresses. Browsers and curl resolve
// *.localhost to the loopback address, and the proxy listens only there.
// Config.PreviewAddr — AGENTBOX_PREVIEW_ADDR, for `agentbox daemon` — changes
// the address, or turns the proxy off ("off").

const defaultPreviewAddr = "127.0.0.1:7777"

// previewTarget is where an agent's servers are: an address, for a machine on
// this one's Incus, or, for a pool's machine, which has none here, its name,
// reached through its runner (agentrt.Ports).
type previewTarget struct {
	ip       string
	instance string
	at       time.Time
}

func (s *Server) servePreview(ctx context.Context) {
	addr := s.cfg.PreviewAddr
	switch addr {
	case "off":
		return
	case "":
		if s.guest != "" {
			return // the address is the VM's own daemon's, running or not
		}
		addr = defaultPreviewAddr
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		s.logf("preview proxy off: %v", err)
		return
	}
	s.mu.Lock()
	s.previewAddr = ln.Addr().String()
	s.mu.Unlock()
	srv := &http.Server{Handler: http.HandlerFunc(s.preview), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() { _ = srv.Serve(ln) }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	s.logf("preview proxy on http://<port>.<agent>.<project>.localhost:%s", port)
}

func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	route := r.Header.Get(api.PreviewHeader)
	// A connector's sign-in comes back to the proxy's own address rather
	// than an agent's (connectors/flow.go).
	if route == "" && r.URL.Path == connectors.CallbackPath && (net.ParseIP(host) != nil || strings.EqualFold(host, "localhost")) {
		s.connectors.ServeCallback(w, r)
		return
	}
	name, ok := strings.CutSuffix(strings.ToLower(host), ".localhost")
	if route != "" {
		// Only with a loopback Host, as the forwards send it: a page that
		// rebinds its own name to 127.0.0.1 could set the header too.
		if ip := net.ParseIP(host); !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "AgentBox preview: "+api.PreviewHeader+" needs a localhost Host", http.StatusForbidden)
			return
		}
		name, ok = strings.ToLower(route), true
	}
	labels := strings.Split(name, ".")
	if !ok || len(labels) != 3 {
		http.Error(w, "AgentBox preview: open http://<port>.<agent>.<project>.localhost with this port", http.StatusNotFound)
		return
	}
	port, err := strconv.Atoi(labels[0])
	if err != nil || port < 1 || port > 65535 {
		http.Error(w, fmt.Sprintf("AgentBox preview: %q isn't a port", labels[0]), http.StatusNotFound)
		return
	}
	project, agentName := labels[2], labels[1]
	to, err := s.previewTarget(r.Context(), project, agentName)
	if err != nil {
		http.Error(w, "AgentBox preview: "+err.Error(), http.StatusBadGateway)
		return
	}
	s.touchIdle(project + "/" + agentName)
	// A pool's machine has no address to dial: the proxy's transport asks its
	// runner to dial the port on the pod's own loopback address instead, so
	// the URL's host only has to be one the transport keeps connections by.
	host, transport := to.ip, http.RoundTripper(nil)
	if to.instance != "" {
		host, transport = "localhost", s.previewPool(to.instance)
	}
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port))}
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			// Dev servers often check the Host header, and usually accept *.localhost.
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Del(api.PreviewHeader)
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, fmt.Sprintf("AgentBox preview: nothing answers on port %d of %s/%s (%v)", port, project, agentName, err), http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

// previewTarget returns where an agent's servers are, cached for a few seconds
// so that a page's many requests don't each list the instances. Past that, a
// target up to a minute old is still answered while one lookup refreshes it
// in the background, and requests that find none share one lookup: listing
// the instances asks a pool's hub about each of its machines, a WAN round
// trip away, and a page's requests each waiting on it was most of a pool
// preview's lag.
func (s *Server) previewTarget(ctx context.Context, project, name string) (previewTarget, error) {
	key := project + "/" + name
	s.mu.Lock()
	cached, ok := s.previewIPs[key]
	s.mu.Unlock()
	if ok && time.Since(cached.at) < 5*time.Second {
		return cached, nil
	}
	lookup := func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return s.lookupPreviewTarget(ctx, project, name)
	}
	if ok && time.Since(cached.at) < time.Minute {
		s.previewLookups.DoChan(key, lookup)
		return cached, nil
	}
	v, err, _ := s.previewLookups.Do(key, lookup)
	if err != nil {
		return previewTarget{}, err
	}
	return v.(previewTarget), nil
}

// lookupPreviewTarget finds where an agent's servers are, and caches it.
func (s *Server) lookupPreviewTarget(ctx context.Context, project, name string) (previewTarget, error) {
	key := project + "/" + name
	a, err := s.store.Agent(ctx, project, name)
	if err != nil {
		return previewTarget{}, fmt.Errorf("there's no agent %s", key)
	}
	info, err := s.describe(ctx, a)
	if err != nil {
		return previewTarget{}, err
	}
	to := previewTarget{ip: info.IP, at: time.Now()}
	if _, onPool := agent.PoolOf(a); onPool {
		// A pool's machine has no address: it is there while it runs.
		if info.Unreachable {
			return previewTarget{}, fmt.Errorf("%s's pool can't be reached right now", key)
		}
		if info.State != "running" {
			return previewTarget{}, fmt.Errorf("%s is %s", key, info.State)
		}
		to.instance = a.Instance
	} else if info.IP == "" {
		return previewTarget{}, fmt.Errorf("%s is %s", key, info.State)
	}
	s.mu.Lock()
	s.previewIPs[key] = to
	s.mu.Unlock()
	return to, nil
}

// previewPool is the transport the preview proxy reaches the pool machine
// instance with: each connection is one its runner dials, to the port the
// request is for. A page's requests share them, as they would an address's.
func (s *Server) previewPool(instance string) *http.Transport {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.previewPools[instance]; t != nil {
		return t
	}
	t := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			_, p, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			port, err := strconv.Atoi(p)
			if err != nil {
				return nil, err
			}
			ports, ok := agentrt.PortsOf(s.runtime(), instance)
			if !ok {
				return nil, fmt.Errorf("%s's machine can't be dialed", instance)
			}
			return ports.DialPort(ctx, instance, port)
		},
		// A browser opens six or more connections at once; Go keeps two
		// idle by default, so every burst of a page redialled the rest
		// through the hub, a TLS and WebSocket handshake each.
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
	}
	s.previewPools[instance] = t
	return t
}

func (s *Server) previewInfo(w http.ResponseWriter, _ *http.Request) error {
	s.mu.Lock()
	addr := s.previewAddr
	s.mu.Unlock()
	return writeJSON(w, http.StatusOK, api.PreviewInfo{Addr: addr})
}
