package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/hostos"
	"agentbox/internal/lan"
	"agentbox/internal/state"
)

// Chatting from a phone on the local network. Off by default; turned on, the
// daemon serves the app's web version (desktop web.html, the one a hub
// serves) on a TCP port of the network, and the part of its API a chat needs
// under /api, to phones paired with a QR code and to nothing else.
//
// Pairing: the app or the CLI asks for a pairing (POST /v1/lan/pairings), a
// one-time secret valid for pairingTTL, which the QR code carries in the
// URL's fragment. The page posts it to /lan/pair and gets a token of its own
// in a cookie; state keeps only the token's hash (state.AddPhone). Revoking a
// phone deletes it and ends whatever it has open, its event stream first.
//
// Where the port is opened depends on where the daemon runs. On a machine of
// its own, it listens itself, on every interface. In AgentBox's VM, the
// network is the computer's the VM runs on: a process there (lan.Forward)
// opens the port and passes each request on over the daemon's socket, under
// /v1/lan/net/, and reports how that went (PUT /v1/lan/host). The socket is
// already forwarded to that computer, so this needs nothing new of the VM.
// That process is the VM's supervisor on a Linux host and for the Mac's vz
// driver, `agentbox vm lan` beside Lima's VM on a Mac, and the app's relay on
// Windows. The daemon doesn't listen itself there: Lima and WSL would bring
// its port to the computer's, where it would take the port from the
// forwarder.
//
// It is plain HTTP: the phone and the daemon share no certificate. The
// cookie is HttpOnly and SameSite=Strict, and a phone reaches only what its
// scopes allow (lanRouteOf), reads included, from a list of what the phone's
// app uses: never the machine's secrets, terminals or worktrees, nor a
// change to its settings, so what someone on the same network could take by
// listening is a chat, not the machine. The page runs only its own scripts
// (lanCSP).
//
// From anywhere else, a Cloudflare Tunnel brings the same page to an https
// address on the internet (lantunnel.go). Pairing is as mandatory there, the
// cookie is Secure, and wrong pairing codes and tokens are counted (lan.Limiter)
// so they can't be guessed at speed, whichever way the page is reached.

// pairingTTL is how long a QR code pairs a phone.
const pairingTTL = 10 * time.Minute

// hostReportTTL is how old the supervisor's last report may be before the
// supervisor is taken as gone: it reports every lan.ReportEvery.
const hostReportTTL = 10 * time.Second

// lanCookie holds a paired phone's token.
const lanCookie = "agentbox_phone"

// lanNetPrefix is where the supervisor passes the network's requests on to
// the daemon, over its socket.
const lanNetPrefix = hubapi.EnvironmentPhonePath

type lanState struct {
	// applying serializes applyLAN: each works out the tunnel from the
	// settings and applies it as one step, so a config read before another
	// call's newer one (a hub's answer arriving meanwhile) can't land after
	// it and undo it. Taken before mu, never while holding it.
	applying  sync.Mutex
	mu        sync.Mutex
	srv       *http.Server // the daemon's own listener, when it has one
	srvEnd    func()       // ends the contexts of srv's requests (closeServerLocked)
	port      int          // what srv listens on
	listenErr string
	pairings  map[string]time.Time // one-time secrets, to when each expires
	host      *api.LANHostReport   // the supervisor's last report
	hostAt    time.Time
	open      map[string]map[*context.CancelFunc]struct{} // what each phone has open, by phone
	seen      map[string]time.Time                        // when each phone's last visit was recorded
	api       http.Handler                                // routes(), as phones reach it
	limiter   *lan.Limiter                                // wrong pairing codes and tokens, by address
	tunnel    *lanTunnel                                  // the tunnel, when it runs (lantunnel.go)

	// The tunnel the hub makes for this machine (lantunnel.go), by hubKey:
	// which hub and environment it was last asked of this run, and the one
	// that said it gives out none. hubErr is why it couldn't answer.
	hubAsked, hubNoTunnels, hubErr string
	// hubRetry is how long it waits to ask the hub again after it couldn't
	// answer, doubling each time up to ten times as long. A field for tests.
	hubRetry time.Duration

	// cloudflared finds cloudflared, downloading it the first time, and
	// tunnelPort is where a named tunnel reaches the daemon (0: any free
	// port). Fields for tests: nil is tunnel.Installer's. resolve looks a
	// quick tunnel's name up (nil: its zone's nameservers).
	cloudflared func(ctx context.Context, status func(string)) (string, error)
	tunnelPort  int
	resolve     func(ctx context.Context, host string) error
	// tailscale finds the directory of tailscale and tailscaled, for a hub
	// that gives out tailnet addresses; nil is tunnel.TailscaleInstaller's.
	tailscale func(ctx context.Context, status func(string)) (string, error)

	// own says the daemon opens the port itself: everywhere but in
	// AgentBox's VM, where the computer it runs on opens it. addresses are
	// this machine's, for when it does. Fields for tests.
	own       bool
	addresses func() []string
}

func newLANState() *lanState {
	return &lanState{
		pairings: map[string]time.Time{}, open: map[string]map[*context.CancelFunc]struct{}{}, seen: map[string]time.Time{},
		own: !hostos.InVM(), addresses: lan.Addresses,
		limiter: lan.NewLimiter(), tunnelPort: state.DefaultLANTunnelPort, hubRetry: 30 * time.Second,
	}
}

func (s *Server) lanPort(ctx context.Context) (int, error) {
	v, err := s.store.Setting(ctx, state.SettingLANPort)
	if err != nil || v == "" {
		return state.DefaultLANPort, err
	}
	port, err := strconv.Atoi(v)
	if err != nil || port < 1 || port > 65535 {
		return state.DefaultLANPort, nil
	}
	return port, nil
}

// applyLAN opens or closes the daemon's own port to match the settings, and
// ends everything phones have open when it's turned off.
func (s *Server) applyLAN(ctx context.Context) {
	on, err := s.store.Flag(ctx, state.SettingLAN)
	if err != nil {
		s.logf("phones: %v", err)
		return
	}
	l := s.lan
	l.applying.Lock()
	port, _ := s.lanPort(ctx)
	tun := s.lanTunnelConfig(ctx, on)
	l.mu.Lock()
	stop := s.applyTunnelLocked(ctx, tun)
	defer func() {
		l.mu.Unlock()
		l.applying.Unlock()
		if stop != nil {
			stop()
		}
	}()
	if !on {
		for _, conns := range l.open {
			for cancel := range conns {
				(*cancel)()
			}
		}
		clear(l.pairings)
	}
	// Behind the hub of an AgentBox server, phones come through the hub.
	want := on && l.own && s.cfg.PhoneURL == ""
	if l.srv != nil && (!want || l.port != port) {
		l.closeServerLocked()
	}
	l.listenErr = ""
	if !want || l.srv != nil {
		return
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		l.listenErr = fmt.Sprintf("port %d can't be opened: %v", port, err)
		s.logf("phones: %s", l.listenErr)
		return
	}
	srvCtx, end := context.WithCancel(ctx)
	srv := &http.Server{
		Handler:           s.lanHandler(lanDirect),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return srvCtx },
	}
	l.srv, l.srvEnd, l.port = srv, end, port
	go func() { _ = srv.Serve(ln) }()
	s.logf("phones can pair on port %d", port)
}

// closeServerLocked closes the daemon's own listener, and ends what it
// hijacked, which Close leaves open: a peer's events or a phone's terminal,
// over a WebSocket, see their request's context end.
func (l *lanState) closeServerLocked() {
	_ = l.srv.Close()
	l.srvEnd()
	l.srv, l.srvEnd = nil, nil
}

func (s *Server) closeLAN() {
	s.lan.mu.Lock()
	if s.lan.srv != nil {
		s.lan.closeServerLocked()
	}
	t := s.lan.tunnel
	s.lan.tunnel = nil
	s.lan.mu.Unlock()
	if t != nil {
		t.stop()
	}
}

func (s *Server) lanStatus(ctx context.Context) (api.LANStatus, error) {
	on, err := s.store.Flag(ctx, state.SettingLAN)
	if err != nil {
		return api.LANStatus{}, err
	}
	port, err := s.lanPort(ctx)
	if err != nil {
		return api.LANStatus{}, err
	}
	out := api.LANStatus{Enabled: on, Port: port, URLs: []string{}, Phones: []api.LANPhone{}, WebVersion: s.lanWebVersion()}
	if out.Tunnel, err = s.lanTunnelStatus(ctx); err != nil {
		return api.LANStatus{}, err
	}
	if !on || !out.Tunnel.Enabled {
		// It runs for other apps (remotemcplocal.go), and turns phones away.
		out.Tunnel.State, out.Tunnel.URL, out.Tunnel.Error = "off", "", ""
	}
	if out.Tunnel.URL != "" {
		out.URLs = append(out.URLs, out.Tunnel.URL)
	}
	phones, err := s.store.Phones(ctx)
	if err != nil {
		return api.LANStatus{}, err
	}
	for _, p := range phones {
		out.Phones = append(out.Phones, lanPhone(p))
	}
	var addrs []string
	l := s.lan
	l.mu.Lock()
	switch {
	case s.cfg.PhoneURL != "":
		// The hub serving this daemon is where phones reach it.
		out.Listening = true
		out.URLs = append(out.URLs, s.cfg.PhoneURL)
	case l.host != nil && time.Since(l.hostAt) < hostReportTTL:
		out.Listening = l.host.Listening && l.host.Port == port
		out.Error = l.host.Error
		out.Warning = l.host.Warning
		addrs = l.host.Addresses
	case l.own:
		out.Listening = l.srv != nil
		out.Error = l.listenErr
		addrs = l.addresses()
	case on && hostos.OS() == hostos.Windows:
		// The app's relay opens it, and runs while the app does.
		out.Error = "waiting for the AgentBox app to open the port on Windows: phones reach AgentBox while the app is open"
	case on:
		out.Error = "waiting for AgentBox's VM to open the port on this computer"
	}
	l.mu.Unlock()
	if on && out.Error == "" && out.Listening && len(addrs) == 0 && len(out.URLs) == 0 {
		out.Error = "this computer isn't on a network a phone could reach it on"
	}
	for _, a := range addrs {
		out.URLs = append(out.URLs, "http://"+net.JoinHostPort(a, strconv.Itoa(port))+"/")
	}
	return out, nil
}

func lanPhone(p state.Phone) api.LANPhone {
	return api.LANPhone{ID: p.ID, Name: p.Name, Paired: p.Created, LastSeen: p.LastSeen, LastAddr: p.LastAddr, Scopes: p.Scopes, Connect: p.ConnectKey != ""}
}

// publishLAN says something in GET /v1/lan changed, without saying what: the
// event stream reaches phones too, which have no business with the list of
// phones.
//
// This machine's addresses may have changed with it: a quick tunnel's is new
// each time cloudflared starts. Paired AgentBoxes are told the new ones
// (tellShareAddresses).
func (s *Server) publishLAN(context.Context) {
	s.events.publish(api.EventLAN, struct{}{})
	if s.peering != nil {
		s.peering.addrs.poke()
	}
}

func (s *Server) getLAN(w http.ResponseWriter, r *http.Request) error {
	st, err := s.lanStatus(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, st)
}

func (s *Server) updateLAN(w http.ResponseWriter, r *http.Request) error {
	var req api.UpdateLANRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	ctx := r.Context()
	if req.Port != nil {
		if *req.Port < 1024 || *req.Port > 65535 {
			return fmt.Errorf("the port must be between 1024 and 65535, not %d", *req.Port)
		}
		if err := s.store.SetSetting(ctx, state.SettingLANPort, strconv.Itoa(*req.Port)); err != nil {
			return err
		}
	}
	if err := s.updateLANTunnel(ctx, req); err != nil {
		return err
	}
	if req.Enabled != nil {
		if err := s.store.SetFlag(ctx, state.SettingLAN, *req.Enabled); err != nil {
			return err
		}
	}
	s.applyLAN(s.runCtx)
	s.publishLAN(ctx)
	return s.getLAN(w, r)
}

func (s *Server) addLANPairing(w http.ResponseWriter, r *http.Request) error {
	st, err := s.lanStatus(r.Context())
	if err != nil {
		return err
	}
	if !st.Enabled {
		return errors.New("chatting from a phone is off: turn it on first")
	}
	if len(st.URLs) == 0 {
		msg := "there's no address a phone could open"
		switch {
		case st.Error != "":
			msg += ": " + st.Error
		case st.Tunnel.Enabled && st.Tunnel.Error != "":
			msg += ": " + st.Tunnel.Error
		case st.Tunnel.Enabled:
			msg += " yet: the tunnel is starting"
		}
		return errors.New(msg)
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	out := api.LANPairing{Expires: time.Now().Add(pairingTTL)}
	for _, u := range st.URLs {
		out.URLs = append(out.URLs, u+"#pair="+secret)
	}
	if out.QR, err = lan.QR(out.URLs[0]); err != nil {
		return err
	}
	s.lan.mu.Lock()
	for k, exp := range s.lan.pairings {
		if time.Now().After(exp) {
			delete(s.lan.pairings, k)
		}
	}
	s.lan.pairings[secret] = out.Expires
	s.lan.mu.Unlock()
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) removeLANPhone(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if err := s.store.RemovePhone(r.Context(), id); err != nil {
		return err
	}
	s.lan.mu.Lock()
	for cancel := range s.lan.open[id] {
		(*cancel)()
	}
	delete(s.lan.seen, id)
	s.lan.mu.Unlock()
	s.publishLAN(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// updateLANPhone changes what a phone may do. It takes effect with the
// phone's next request: each one reads the phone again.
func (s *Server) updateLANPhone(w http.ResponseWriter, r *http.Request) error {
	var req api.UpdateLANPhoneRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	p, err := s.store.SetPhoneScopes(r.Context(), r.PathValue("id"), req.Scopes)
	if err != nil {
		return err
	}
	s.logf("phones: %s (%s) may now: %s", p.Name, p.ID, strings.Join(p.Scopes, ", "))
	s.publishLAN(r.Context())
	return writeJSON(w, http.StatusOK, lanPhone(p))
}

// lanPhoneAuditPage is how many audit entries one GET returns.
const lanPhoneAuditPage = 50

func (s *Server) lanPhoneAudit(w http.ResponseWriter, r *http.Request) error {
	var before int64
	if v := r.URL.Query().Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("before=%q isn't an entry", v)
		}
		before = n
	}
	entries, err := s.store.PhoneAudit(r.Context(), r.PathValue("id"), before, lanPhoneAuditPage+1)
	if err != nil {
		return err
	}
	out := api.LANAudit{Entries: []api.LANAuditEntry{}}
	if len(entries) > lanPhoneAuditPage {
		entries, out.More = entries[:lanPhoneAuditPage], true
	}
	for _, e := range entries {
		out.Entries = append(out.Entries, api.LANAuditEntry{ID: e.ID, Scope: e.Scope, Route: e.Route, Status: e.Status, Result: e.Result, Addr: e.Addr, At: e.At})
	}
	return writeJSON(w, http.StatusOK, out)
}

// lanHostReport is the VM's supervisor saying how the port on the host is.
func (s *Server) lanHostReport(w http.ResponseWriter, r *http.Request) error {
	var req api.LANHostReport
	if err := readJSON(r, &req); err != nil {
		return err
	}
	s.lan.mu.Lock()
	changed := s.lan.host == nil || time.Since(s.lan.hostAt) >= hostReportTTL || s.lan.host.Listening != req.Listening ||
		s.lan.host.Port != req.Port || s.lan.host.Error != req.Error || s.lan.host.Warning != req.Warning || strings.Join(s.lan.host.Addresses, ",") != strings.Join(req.Addresses, ",")
	s.lan.host, s.lan.hostAt = &req, time.Now()
	s.lan.mu.Unlock()
	if changed {
		s.publishLAN(r.Context())
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// The app's web version, which the desktop app installs in the daemon, since
// it's the one that has it: it is a build of the app's renderer, and the
// daemon's binary is built without it. Each version goes in a directory of
// its own; "current" names the one served.

var lanWebVersionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

func (s *Server) lanWebDir() string { return filepath.Join(s.cfg.Paths.Data, "lan-web") }

func (s *Server) lanWebVersion() string {
	b, err := os.ReadFile(filepath.Join(s.lanWebDir(), "current"))
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(b))
	if !lanWebVersionRe.MatchString(v) || !hasLANWebPage(filepath.Join(s.lanWebDir(), v)) {
		return ""
	}
	return v
}

// hasLANWebPage says dir has a web.html with something in it. An empty one
// came of an install cut short by the daemon restarting, and is installed
// again by the app, which installs whatever version the daemon hasn't.
func hasLANWebPage(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "web.html"))
	return err == nil && st.Size() > 0
}

// maxLANWebFile bounds one file of the web app: the largest, the app's main
// script, is a little over a megabyte.
const maxLANWebFile = 16 << 20

func (s *Server) putLANWebFile(w http.ResponseWriter, r *http.Request) error {
	version, name := r.PathValue("version"), r.PathValue("path")
	if !lanWebVersionRe.MatchString(version) {
		return fmt.Errorf("%q isn't a version", version)
	}
	clean := filepath.Clean("/" + name)
	if name == "" || clean != "/"+name || strings.Contains(name, "\\") {
		return fmt.Errorf("%q isn't a file of the web app", name)
	}
	path := filepath.Join(s.lanWebDir(), ".staging-"+version, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, maxLANWebFile))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// installLANWeb makes the files put for a version the ones served, and
// removes every other version.
func (s *Server) installLANWeb(w http.ResponseWriter, r *http.Request) error {
	version := r.PathValue("version")
	if !lanWebVersionRe.MatchString(version) {
		return fmt.Errorf("%q isn't a version", version)
	}
	dir := s.lanWebDir()
	staging := filepath.Join(dir, ".staging-"+version)
	if !hasLANWebPage(staging) {
		return fmt.Errorf("version %s has no web.html: put its files first", version)
	}
	final := filepath.Join(dir, version)
	_ = os.RemoveAll(final)
	if err := os.Rename(staging, final); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "current.tmp")
	if err := os.WriteFile(tmp, []byte(version+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, "current")); err != nil {
		return err
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() && e.Name() != version {
				_ = os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
	}
	s.publishLAN(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// lanVia is how a phone's request reached the daemon.
type lanVia int

const (
	// lanDirect is the daemon's own port on the network.
	lanDirect lanVia = iota
	// lanViaSocket is the VM's supervisor, over the daemon's socket, which
	// says in X-Forwarded-For who it came from.
	lanViaSocket
	// lanViaTunnel is cloudflared, from the internet, over https: it says
	// in Cf-Connecting-IP who it came from.
	lanViaTunnel
	// lanViaConnect is cloudflared too, on the AgentBox Connect tunnel
	// (connect.go): served while this machine is linked, whether chatting
	// from a phone on the network is on or not, and with Connect's own
	// endpoints under /connect/.
	lanViaConnect
	// lanViaHub is the program this daemon is embedded in (Config.PhoneURL),
	// over the same listener as the API: it says in X-Forwarded-For,
	// X-Forwarded-Host and X-Forwarded-Proto who asked, and where.
	lanViaHub
	// lanViaConnectHub is a hub this machine is linked to as its Connect
	// service (connecthub.go), over the hub's tunnel: what lanViaConnect
	// serves, saying who asked as lanViaHub does.
	lanViaConnectHub
)

// connect says the requests come through a Connect service's tunnel.
func (v lanVia) connect() bool { return v == lanViaConnect || v == lanViaConnectHub }

// https says requests come over https, through a tunnel.
func (v lanVia) https() bool { return v == lanViaTunnel || v == lanViaConnect }

// secure says r came over https: through a tunnel, or to the hub serving
// this daemon over https.
func (v lanVia) secure(r *http.Request) bool {
	return v.https() || ((v == lanViaHub || v == lanViaConnectHub) && r.Header.Get("X-Forwarded-Proto") == "https")
}

// lanHandler is what a phone reaches: the web app, pairing, and the chat's
// part of the API.
func (s *Server) lanHandler(via lanVia) http.Handler {
	viaSocket := via == lanViaSocket || via == lanViaHub || via == lanViaConnectHub
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		host := r.Host
		if fwd := r.Header.Get("X-Forwarded-Host"); viaSocket && fwd != "" {
			host = fwd
		}
		// Every answer, not only the page: a picture or a file sent in a
		// chat and opened on its own runs nothing either.
		h.Set("Content-Security-Policy", lanCSP(host))
		if via.connect() {
			if !s.connectLinked(r.Context()) {
				http.Error(w, "This computer isn't signed in to AgentBox Connect.", http.StatusServiceUnavailable)
				return
			}
		} else if on, err := s.store.Flag(r.Context(), state.SettingLAN); err != nil || !on {
			http.Error(w, "Chatting from a phone is off in AgentBox.", http.StatusServiceUnavailable)
			return
		}
		addr := r.RemoteAddr
		switch {
		case viaSocket:
			if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
				parts := strings.Split(fwd, ",")
				addr = strings.TrimSpace(parts[len(parts)-1])
			}
		case via.https() && r.Header.Get("Cf-Connecting-IP") != "" && fromLoopback(addr):
			// Who cloudflared, on this machine, says the request is from:
			// every request through a tunnel comes from it, so without this
			// one client's wrong tokens would count against all of them.
			addr = strings.TrimSpace(r.Header.Get("Cf-Connecting-IP"))
		case via == lanViaTunnel && r.Header.Get("X-Forwarded-For") != "":
			// tailscale serve, from a device in the tailnet.
			parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
			addr = strings.TrimSpace(parts[len(parts)-1])
		default:
			if host, _, err := net.SplitHostPort(addr); err == nil {
				addr = host
			}
		}
		if via.secure(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if via.connect() && strings.HasPrefix(r.URL.Path, "/connect/") {
			// The service's relay requests and devices' redeems: no cookie,
			// each checked by its own signature (connect.go).
			s.connectEndpoint(w, r, addr)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r, viaSocket) {
			writeLANError(w, http.StatusForbidden, "this request didn't come from AgentBox's own page")
			return
		}
		switch {
		case r.URL.Path == "/lan/pair" && r.Method == http.MethodPost:
			s.lanPair(w, r, addr, via)
		case r.URL.Path == "/lan/session" && r.Method == http.MethodGet:
			p, ok := s.lanPhoneOf(w, r, addr)
			if ok {
				c, _ := s.lanComputer(r.Context())
				_ = writeJSON(w, http.StatusOK, api.LANSession{Phone: lanPhone(p), Computer: c, SendOnce: true})
			}
		case r.URL.Path == "/lan/hello" && r.Method == http.MethodGet:
			s.lanHello(w, r, addr)
		case r.URL.Path == "/lan/unpair" && r.Method == http.MethodPost:
			p, ok := s.lanPhoneOf(w, r, addr)
			if !ok {
				return
			}
			_ = s.store.RemovePhone(r.Context(), p.ID)
			http.SetCookie(w, &http.Cookie{Name: lanCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: via.secure(r), SameSite: http.SameSiteStrictMode})
			s.publishLAN(r.Context())
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/lan/push" || r.URL.Path == "/lan/push/test":
			s.lanPush(w, r, addr)
		case strings.HasPrefix(r.URL.Path, "/api/"):
			s.lanAPI(w, r, addr)
		// Another computer of the AgentBox Connect account, its lead
		// directing agents here (connectlead.go): over the Connect tunnel only.
		case via == lanViaConnect && strings.HasPrefix(r.URL.Path, connectPeerPath+"/"):
			s.connectPeerAPI(w, r, addr)
		// Another AgentBox the projects are shared with (sharepeers.go).
		// Another of this account's computers syncing projects with this one
		// (projectsync.go).
		case via == lanViaConnect && strings.HasPrefix(r.URL.Path, "/sync/"):
			s.syncServe(w, r, addr)
		case r.URL.Path == "/share/pair" && r.Method == http.MethodPost:
			s.sharePair(w, r, addr)
		case strings.HasPrefix(r.URL.Path, "/share/api/"):
			s.shareAPI(w, r, addr)
		// A peer's computer taking the agents its messages ask for
		// (sharemachines.go).
		case r.URL.Path == "/share/machine":
			s.shareMachineConnect(w, r, addr)
		case r.URL.Path == "/share/run-on" && r.Method == http.MethodGet:
			s.shareRunOn(w, r, addr)
		case r.URL.Path == "/share/agent-events" && r.Method == http.MethodPost:
			s.shareAgentEventIn(w, r, addr)
		// A peer syncing with this machine (sync.go).
		case r.URL.Path == "/share/sync/pull" && r.Method == http.MethodPost:
			s.shareSyncPull(w, r, addr)
		case r.URL.Path == "/share/sync/secrets" && r.Method == http.MethodPost:
			s.shareSyncSecrets(w, r, addr)
		case r.URL.Path == "/share/sync/push" && r.Method == http.MethodPost:
			s.shareSyncPush(w, r, addr)
		// A peer moving one of its agents here (movepeer.go).
		case r.URL.Path == "/share/agents/check" && r.Method == http.MethodPost:
			s.shareAgentCheck(w, r, addr)
		case r.URL.Path == "/share/agents/arrive" && r.Method == http.MethodPost:
			s.shareAgentArrive(w, r, addr)
		case r.URL.Path == "/share/agents/arrived" && r.Method == http.MethodPost:
			s.shareAgentArrived(w, r, addr)
		// The two finding each other when an address changes
		// (shareaddress.go).
		case r.URL.Path == "/share/hello" && r.Method == http.MethodGet:
			s.shareHelloIn(w, r, addr)
		case r.URL.Path == "/share/owner-address" && r.Method == http.MethodPost:
			s.shareOwnerAddressIn(w, r, addr)
		case r.URL.Path == "/share/peer-address" && r.Method == http.MethodPost:
			s.sharePeerAddressIn(w, r, addr)
		default:
			s.serveLANWeb(w, r)
		}
	})
}

// sameOrigin says a request that changes something came from a page of this
// same origin, as far as the browser says: a page elsewhere can't send the
// phone's cookie anyway (SameSite=Strict), and this also stops one that
// rebinds its own name to this address. Through the VM's supervisor, the
// host the phone asked for is in X-Forwarded-Host.
func sameOrigin(r *http.Request, viaSocket bool) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		host := r.Host
		if fwd := r.Header.Get("X-Forwarded-Host"); viaSocket && fwd != "" {
			host = fwd
		}
		return origin == "http://"+host || origin == "https://"+host
	}
	return true
}

func writeLANError(w http.ResponseWriter, status int, msg string) {
	_ = writeJSON(w, status, api.Error{Error: msg})
}

// tooMany answers a request from an address that has got a pairing code or
// a token wrong too often: it waits for the limiter's window to end.
func (s *Server) tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", strconv.Itoa(int(s.lan.limiter.RetryAfter().Seconds())+1))
	writeLANError(w, http.StatusTooManyRequests, "too many wrong attempts to pair: try again in a few minutes")
}

func (s *Server) lanPair(w http.ResponseWriter, r *http.Request, addr string, via lanVia) {
	if s.lan.limiter.Blocked(addr, true) {
		s.tooMany(w)
		return
	}
	var req api.LANPairRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := readJSON(r, &req); err != nil {
		writeLANError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.lan.mu.Lock()
	expires, ok := s.lan.pairings[req.Secret]
	delete(s.lan.pairings, req.Secret)
	s.lan.mu.Unlock()
	if req.Secret == "" || !ok || time.Now().After(expires) {
		s.lan.limiter.Fail(addr)
		s.logf("phones: a pairing from %s with a code that has expired, was used, or never was", addr)
		writeLANError(w, http.StatusForbidden, "this QR code has expired or was used already: show a new one in AgentBox on your computer")
		return
	}
	p, token, err := s.store.AddPhone(r.Context(), req.Name)
	if err != nil {
		writeLANError(w, http.StatusInternalServerError, err.Error())
		return
	}
	now := time.Now()
	if err := s.store.SawPhone(r.Context(), p.ID, addr, now); err == nil {
		p.LastSeen, p.LastAddr = now, addr
	}
	s.lan.mu.Lock()
	s.lan.seen[p.ID] = now
	s.lan.mu.Unlock()
	// 400 days is the longest a browser keeps a cookie.
	// Secure over the tunnel, which is https: the cookie then never goes out
	// in the clear. On the local network there's only plain HTTP.
	http.SetCookie(w, &http.Cookie{Name: lanCookie, Value: token, Path: "/", MaxAge: 400 * 24 * 60 * 60, HttpOnly: true, Secure: via.secure(r), SameSite: http.SameSiteStrictMode})
	s.logf("phones: paired %s (%s) from %s", p.Name, p.ID, addr)
	s.publishLAN(r.Context())
	out := api.LANSession{Phone: lanPhone(p), SendOnce: true}
	if req.Bearer {
		out.Token = token
	}
	out.Computer, _ = s.lanComputer(r.Context())
	_ = writeJSON(w, http.StatusOK, out)
}

// lanPhoneOf is the phone a request's cookie or bearer token says it is. A
// token that is no phone's counts against its address, as a wrong pairing
// code does: a request with none, a phone that isn't paired yet, doesn't.
//
// A phone's own token is never held back by its address's failures: on a
// home network over IPv6 the phone's address there is its address on the
// internet too, so a stale token it sent the computer directly (an old
// pairing, a session the computer dropped) would otherwise lock its good
// AgentBox Connect session out through the tunnel, while the same phone on
// mobile data got in. A token is 256 random bits: the limit slows and logs a
// guesser, it isn't what keeps one out.
func (s *Server) lanPhoneOf(w http.ResponseWriter, r *http.Request, addr string) (state.Phone, bool) {
	token, bearer := lanBearer(r)
	if !bearer {
		if c, err := r.Cookie(lanCookie); err == nil {
			token = c.Value
		}
	}
	if token != "" {
		p, err := s.store.PhoneByToken(r.Context(), token)
		if err == nil {
			return p, true
		}
		if !errors.Is(err, state.ErrNotFound) {
			writeLANError(w, http.StatusInternalServerError, err.Error())
			return state.Phone{}, false
		}
		if s.lan.limiter.Blocked(addr, false) {
			s.tooMany(w)
			return state.Phone{}, false
		}
		s.lan.limiter.Fail(addr)
		s.logf("phones: refused a token this computer doesn't know, from %s (%s)", addr, r.URL.Path)
		// The browser forgets it, so a revoked phone asking again and again
		// doesn't count against its address as a guesser would. The app
		// forgets its token itself on the 401.
		if !bearer {
			http.SetCookie(w, &http.Cookie{Name: lanCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
	}
	writeLANError(w, http.StatusUnauthorized, "this phone isn't paired with AgentBox: scan the QR code in AgentBox's settings on your computer")
	return state.Phone{}, false
}

// lanBearer is the token of an "Authorization: Bearer" header, which the
// native app sends (mobile/) in place of the web page's cookie. A browser
// never adds one by itself, so a page elsewhere can't send it either.
func lanBearer(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return "", false
	}
	return strings.TrimSpace(token), true
}

// lanAPI passes a paired phone's request on to the API, if its scopes let
// it, and ends it when the phone is revoked or the whole thing turned off.
// Every write is audited, allowed or not (state.PhoneAudit).
func (s *Server) lanAPI(w http.ResponseWriter, r *http.Request, addr string) {
	p, ok := s.lanPhoneOf(w, r, addr)
	if !ok {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api")
	route := lanRouteOf(r.Method, path)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		rec := &statusRecorder{ResponseWriter: w}
		w = rec
		defer func() { s.auditPhone(r.Context(), p, route, r.Method+" "+path, rec.status, addr) }()
	}
	switch {
	case route.never != "":
		writeLANError(w, http.StatusForbidden, fmt.Sprintf("a phone can't reach %s, whatever it may do: %s %s works in the app on your computer", route.never, r.Method, path))
		return
	case route.scope == "":
		writeLANError(w, http.StatusForbidden, fmt.Sprintf("%s %s works in the app on your computer, not from a phone", r.Method, path))
		return
	case !route.allows(p):
		writeLANError(w, http.StatusForbidden, fmt.Sprintf("this phone may not %s: allow it under Phone in AgentBox's settings on your computer", lanScopeVerb[route.scope]))
		return
	}
	if route.confirm {
		// A merge from a phone, at once or when green, says it was confirmed
		// there.
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		var req struct {
			Confirmed bool `json:"confirmed"`
		}
		if err != nil || json.Unmarshal(body, &req) != nil || !req.Confirmed {
			writeLANError(w, http.StatusPreconditionRequired, "confirm it on the phone first")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	if why, err := lanScreenRefusal(r, path); err != nil {
		writeLANError(w, http.StatusBadRequest, err.Error())
		return
	} else if why != "" {
		writeLANError(w, http.StatusForbidden, why)
		return
	}
	if lanDiffRoute.MatchString(path) {
		if why := lanDiffRefusal(r.URL.Query()); why != "" {
			writeLANError(w, http.StatusForbidden, why)
			return
		}
	}
	if lanRetireRoute.MatchString(path) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		var req api.RetireRequest
		if err != nil || json.Unmarshal(body, &req) != nil {
			writeLANError(w, http.StatusBadRequest, "a retire from a phone names the agent to stop")
			return
		}
		if why := lanRetireRefusal(req); why != "" {
			writeLANError(w, http.StatusForbidden, why)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	if f := lanFieldsOf(r.Method, path); f != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		var sent map[string]json.RawMessage
		if err != nil || json.Unmarshal(body, &sent) != nil {
			writeLANError(w, http.StatusBadRequest, f.what+" from a phone is a JSON object of at most 64 KB")
			return
		}
		if why := f.refusal(sent); why != "" {
			writeLANError(w, http.StatusForbidden, why)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	if m := lanGoalRoute.FindStringSubmatch(path); m != nil && r.Method == http.MethodPut {
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		var spec api.GoalSpec
		if err != nil || json.Unmarshal(body, &spec) != nil {
			writeLANError(w, http.StatusBadRequest, "a goal from a phone is its objective and checks, as JSON")
			return
		}
		if why := lanGoalRefusal(spec, s.goalOf(r.Context(), m[1], m[2])); why != "" {
			writeLANError(w, http.StatusForbidden, why)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	l := s.lan
	l.mu.Lock()
	if l.open[p.ID] == nil {
		l.open[p.ID] = map[*context.CancelFunc]struct{}{}
	}
	l.open[p.ID][&cancel] = struct{}{}
	record := time.Since(l.seen[p.ID]) > time.Minute
	if record {
		l.seen[p.ID] = time.Now()
	}
	if l.api == nil {
		l.api = s.routes()
	}
	routes := l.api
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.open[p.ID], &cancel)
		if len(l.open[p.ID]) == 0 {
			delete(l.open, p.ID)
		}
		l.mu.Unlock()
	}()
	if record {
		if err := s.store.SawPhone(ctx, p.ID, addr, time.Now()); err == nil {
			s.publishLAN(ctx)
		}
	}
	r2 := r.Clone(context.WithValue(ctx, lanPhoneKey{}, p.ID))
	r2.URL.Path = path
	r2.URL.RawPath = ""
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// Files attached to a message are the largest thing a phone sends:
		// api.MaxChatFilesBytes as base64, and the pictures beside them.
		r2.Body = http.MaxBytesReader(w, r.Body, 96<<20)
	}
	routes.ServeHTTP(w, r2)
}

// lanDiffRoute is a live agent's diff, which a phone reads only as
// lanDiffRefusal allows.
var lanDiffRoute = regexp.MustCompile(`^/v1/agents/[^/]+/[^/]+/diff$`)

// lanDiffRefusal says why a phone may not read an agent's diff as q asks, or
// "" when it may: the list of its changed files (files=true), or one file's
// patch (a single, non-empty path), and nothing else in the query. The whole
// diff, its stat and the diff since a verdict stay the app's.
func lanDiffRefusal(q url.Values) string {
	const why = "a phone reads an agent's diff a file at a time: ?files=true, then ?path= for one file"
	switch {
	case len(q) != 1:
		return why
	case q.Has("files"):
		if v := q["files"]; len(v) != 1 || v[0] != "true" {
			return why
		}
	case q.Has("path"):
		if v := q["path"]; len(v) != 1 || strings.TrimSpace(v[0]) == "" {
			return why
		}
	default:
		return why
	}
	return ""
}

// lanRetireRoute is retiring a project's agents, which a phone may do only
// as lanRetireRefusal allows.
var lanRetireRoute = regexp.MustCompile(`^/v1/projects/[^/]+/retire$`)

// lanRetireRefusal says why a phone may not retire as req asks, or "" when it
// may: one named agent, stopped, never destroyed, never forced past its
// uncommitted work (which retire refuses then, and the phone shows why), and
// never a sweep of a project's idle agents. A dry run of that is allowed too:
// it is how the phone asks what retiring would lose.
func lanRetireRefusal(req api.RetireRequest) string {
	switch {
	case req.How != "" && req.How != api.RetireStop:
		return "a phone retires an agent only by stopping it: pausing or destroying one works in the app on your computer"
	case req.Force:
		return "a phone can't retire an agent past its uncommitted work: commit it first, or retire it in the app on your computer"
	case len(req.Agents) != 1 || req.Agents[0] == "":
		return "a phone retires one agent at a time, by name: retiring several, or every idle one, works in the app on your computer"
	case req.IdleFor != "":
		return "a phone retires one named agent, whatever it last did: idleFor is for the app on your computer"
	}
	return ""
}

// lanGoalRoute is setting an agent's goal, which a phone may do only as
// lanGoalRefusal allows.
var lanGoalRoute = regexp.MustCompile(`^/v1/agents/([^/]+)/([^/]+)/goal$`)

// lanGoalRefusal says why a phone may not give an agent the goal spec, or ""
// when it may. A command check is a shell line the daemon runs in the
// agent's machine after each turn, which is a terminal's power: a phone keeps
// the ones the agent's goal already has (have), so changing its objective
// doesn't drop them, and adds none.
func lanGoalRefusal(spec api.GoalSpec, have *api.AgentGoal) string {
	for _, c := range spec.Checks {
		// Read as checkGoal will store it, trimmed: " command " is a command.
		// A removed kind passes here for checkGoal to refuse with why; anything
		// else is held to being a command check the goal already has.
		kind, command := strings.TrimSpace(c.Kind), strings.TrimSpace(c.Command)
		if removedGoalCheck(kind) {
			continue
		}
		kept := kind == api.GoalCheckCommand && have != nil && have.Status != api.GoalCleared && slices.ContainsFunc(have.Checks, func(h api.GoalCheck) bool {
			return h.Kind == api.GoalCheckCommand && strings.TrimSpace(h.Command) == command
		})
		if !kept {
			return "a phone can't give an agent a command to run: add command checks in the app on your computer"
		}
	}
	return ""
}

// lanFields is all a phone may say in the body of a request that creates an
// agent or changes a schedule: what its sheets ask for. Everything else those
// requests take (accounts, connectors, where it runs, its permissions, what
// it starts from) is chosen on the computer, and one added later is refused
// until it is listed here.
type lanFields struct {
	what   string
	re     *regexp.Regexp // matched against "METHOD /path"
	fields []string
}

var lanBodies = []lanFields{
	{"a new agent", regexp.MustCompile(`^POST /v1/agents$`), []string{"project", "task", "title", "model"}},
	// Not spare: a marked todo starts an agent by itself, which is more than
	// the todos scope gives.
	{"a todo", regexp.MustCompile(`^(POST /v1/projects/[^/]+/todos|PATCH /v1/projects/[^/]+/todos/[^/]+)$`), []string{"text", "done"}},
	{"starting a todo", regexp.MustCompile(`^POST /v1/projects/[^/]+/todos/[^/]+/start$`), []string{"task", "model"}},
	{"continuing a past agent", regexp.MustCompile(`^POST /v1/archived-agents/[^/]+/[^/]+/continue$`), []string{"message"}},
	// Not precheck: it is a shell command the daemon runs in the project's
	// checkout, a terminal's power, as a goal's command check is
	// (lanGoalRefusal). An edit that leaves it out keeps the one it has.
	{"a schedule", regexp.MustCompile(`^(POST /v1/projects/[^/]+/schedules|PATCH /v1/projects/[^/]+/schedules/[^/]+)$`), []string{
		"title", "task", "at", "every", "cron", "on", "label", "timezone", "target", "session", "model", "effort", "graceMinutes", "quietIfNothing", "paused",
	}},
}

// lanFieldsOf is what a request's body may say, or nil when it isn't held to
// a list.
func lanFieldsOf(method, path string) *lanFields {
	for i := range lanBodies {
		if lanBodies[i].re.MatchString(method + " " + path) {
			return &lanBodies[i]
		}
	}
	return nil
}

// refusal says why a phone may not send a body with these fields, or "" when
// it may. Names are matched exactly: the API would read "ClaudeAccount" as
// claudeAccount.
func (f lanFields) refusal(sent map[string]json.RawMessage) string {
	for _, name := range slices.Sorted(maps.Keys(sent)) {
		if name == "precheck" {
			return "a phone can't give a schedule a command to run: set its precheck in the app on your computer"
		}
		if !slices.Contains(f.fields, name) {
			return fmt.Sprintf("a phone can't set %q on %s: that works in the app on your computer", name, f.what)
		}
	}
	return ""
}

// lanPhoneKey is in the context of a request a phone made: what it is
// given leaves out what only the computer can use, such as paths on disk.
type lanPhoneKey struct{}

// fromPhone says a paired phone made the request ctx belongs to.
func fromPhone(ctx context.Context) bool {
	id, _ := ctx.Value(lanPhoneKey{}).(string)
	return id != ""
}

// lanRunnerReason leaves out of a chat's runners, for a phone, why a tool
// isn't signed in: that is the login check's own error, which can name the
// computer's credential files and the commands that sign in, neither of which
// a phone may use. The phone's picker says "not signed in" itself
// (leadRunner.ts). Accounts are named, with their usage, and never more.
func lanRunnerReason(ctx context.Context, out *api.LeadRunners) {
	if !fromPhone(ctx) {
		return
	}
	for i := range out.Runners {
		out.Runners[i].Reason = ""
	}
}

// auditPhone records a phone's write and what came of it.
func (s *Server) auditPhone(ctx context.Context, p state.Phone, route lanRoute, line string, status int, addr string) {
	if status == 0 {
		status = http.StatusOK
	}
	result := "ok"
	switch {
	// What the phone may not do is refused: its route, or what it asked of
	// one it may reach (a merge it didn't confirm, a retire or goal beyond a
	// phone's, lanRetireRefusal and lanGoalRefusal).
	case route.never != "" || route.scope == "" || !route.allows(p) || status == http.StatusPreconditionRequired || status == http.StatusForbidden:
		result = "refused"
	case status >= 400:
		result = "failed"
	}
	e := state.PhoneAuditEntry{PhoneID: p.ID, PhoneName: p.Name, Scope: route.scope, Route: line, Status: status, Result: result, Addr: addr}
	if err := s.store.AddPhoneAudit(context.WithoutCancel(ctx), e); err != nil {
		s.logf("phones: auditing %s's %s: %v", p.Name, line, err)
		return
	}
	s.publishLAN(ctx)
}

// statusRecorder keeps the status a handler answered with.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// lanRoute is what a phone's request is: one no phone may make (never says
// what it would reach), one that needs a scope, or neither, which is
// refused too.
type lanRoute struct {
	never string
	scope string
	or    string // another scope that allows it, if any
	// confirm says the request's body must say "confirmed": true, which the
	// phone's app sets once the user confirmed it there (a merge).
	confirm bool
}

// allows says p may make a request of route's.
func (r lanRoute) allows(p state.Phone) bool {
	return r.scope != "" && (p.Can(r.scope) || r.or != "" && p.Can(r.or))
}

// lanNever is refused to every phone, whatever its scopes: what hands over
// the machine, its secrets or its accounts, lets in more devices or opens it
// to more of the network, or makes and unmakes projects and agents. Each is
// matched against "METHOD /path".
var lanNever = []struct {
	what string
	re   *regexp.Regexp
}{
	{"secrets and credentials", regexp.MustCompile(`^\S+ (/v1/auth(/|$)|.*/(secrets|credentials?|browser-cookies)(/|$))`)},
	{"connectors", regexp.MustCompile(`^\S+ .*/connectors?(/|$)`)},
	{"terminals", regexp.MustCompile(`^\S+ .*/terminal(/|$)`)},
	{"the browser and Android views", regexp.MustCompile(`^\S+ /v1/agents/[^/]+/[^/]+/(browser|android)(/|$)`)},
	{"pairing and the phone, share, remote, Connect and tunnel settings", regexp.MustCompile(`^\S+ /v1/(lan|remote|share|connect)(/|$)`)},
	// Retiring one agent (POST /v1/projects/{project}/retire) isn't here: a
	// phone may stop one named agent that way (lanRetireRefusal), which keeps
	// its worktree and branch. Destroying one is here. Nor is creating one
	// (POST /v1/agents): "agents" lets a phone, from the few fields its sheet
	// has (lanBodies).
	{"creating or removing projects, or forking, recreating or destroying agents", regexp.MustCompile(`^(POST /v1/projects|DELETE /v1/projects/[^/]+|DELETE /v1/agents/[^/]+/[^/]+|POST /v1/agents/[^/]+/[^/]+/(fork|recreate))/?$`)},
	{"pools, which a pool token connects", regexp.MustCompile(`^\S+ /v1/pools(/|$)`)},
	{"job logs", regexp.MustCompile(`^\S+ /v1/jobs/[^/]+/log(/|$)`)},
}

// lanChat is what a chat's routes start with: a project's (or one of its
// sessions'), or an agent's.
const lanChat = `/v1/(projects/[^/]+(/sessions/[^/]+)?|agents/[^/]+/[^/]+)/chat`

// lanReads are what a phone may read (GET or HEAD), with "read", matched
// against the path: what the phone's web app (desktop
// src/renderer/web/PhoneApp.tsx and what it imports) and the phone app
// (mobile/) ask for, and the event stream. Nothing else is read from a phone:
// a new route reaches phones only once it is listed here, and
// TestEveryRouteIsClassifiedForPhones has every route of the API either
// reach phones or be refused on purpose (lanRefused).
var lanReads = []*regexp.Regexp{
	regexp.MustCompile(`^/v1/events$`),
	// The app's version, which a request it has no route for is checked
	// against (lib/api.ts), and the computer's theme and language: the
	// phone looks and reads as the app does (Settings.language).
	regexp.MustCompile(`^/v1/(version|theme|settings)$`),
	regexp.MustCompile(`^/v1/(projects|agents|groups|review)$`),
	// Who else is in each shared project and where: the people's avatars on
	// the phone app's project, agent and chat screens. This is what the event
	// stream's EventHere, which a phone already follows, then keeps current;
	// saying what the phone has open is not allowed (lanRefused).
	regexp.MustCompile(`^/v1/here$`),
	// The desktop sidebar's folders (D79) and its hidden projects, which the
	// phone's list groups its projects by; changing either is the app's
	// (lanRefused).
	regexp.MustCompile(`^/v1/(sections|sidebar)$`),
	// A folder's icon, when it is an image: the list carries the rest.
	regexp.MustCompile(`^/v1/sections/[^/]+/icon$`),
	// A project: its chat's sessions, what its agents are doing, their
	// questions and finished work, its pull requests, its pages, its skills
	// (the composer's slash menu) and its icon.
	regexp.MustCompile(`^/v1/projects/[^/]+/(lead|sessions|session-groups|fleet|questions|review|pulls|artifacts|skills|icon)$`),
	// Its todo list, and how many todos each project has open, which the
	// phone app's project list counts (changing one is "todos", lanWrites).
	regexp.MustCompile(`^/v1/projects/[^/]+/todos$`),
	regexp.MustCompile(`^/v1/todos/counts$`),
	// A pull request as its screen shows it, with its check runs, and the
	// repository's labels, which its label picker offers.
	regexp.MustCompile(`^/v1/projects/[^/]+/pulls/[0-9]+$`),
	regexp.MustCompile(`^/v1/projects/[^/]+/labels$`),
	regexp.MustCompile(`^/v1/projects/[^/]+/sessions/[^/]+/(lead|output)$`),
	// A pull request's files, with their +/- counts, and each one's diff, so
	// a phone that may merge sees what it merges (read from GitHub, not the
	// worktree: the code on the computer stays there).
	regexp.MustCompile(`^/v1/projects/[^/]+/pulls/[0-9]+/(files|diff)$`),
	// A live agent's diff against its base, as the review reads a big one: its
	// changed files with their counts (?files=true), then one file's patch
	// (?path=), so the phone shows what the agent changed before it's pushed.
	// Only those two forms (lanDiffRefusal): never the whole diff at once, and
	// never the worktree's files, which stay on the computer (lanRefused).
	lanDiffRoute,
	// A chat: its items, a search of them, the pictures and files sent in
	// it, its background tasks' output, its cache card and its runners.
	regexp.MustCompile(`^` + lanChat + `(/(search|cache|read|runners|items/[^/]+|images/[^/]+|files/[^/]+|background/[^/]+))?$`),
	// The chats marked unread, whose dots its lists light.
	regexp.MustCompile(`^/v1/chat-reads$`),
	// An agent's turns (each chat turn's marker) and its media, which the
	// card of its finished work shows; a project's media and the counts on
	// its filters, which the phone app's Media screen browses (starring and
	// deleting one are lanWrites; recording and exporting stay the app's); and an
	// item's file, with range requests so a video seeks, and a recording's
	// steps.
	regexp.MustCompile(`^/v1/agents/[^/]+/[^/]+/(checkpoints|media)$`),
	// An agent's case (L5 of the Case Review): the phone's review walks the
	// same claims as the desktop's, as cards. It names the files behind each
	// claim, not their code, which stays on the computer.
	regexp.MustCompile(`^/v1/agents/[^/]+/[^/]+/case$`),
	// The files its branch adds or changes that make tools run code, which the review warns about (internal/execfiles).
	regexp.MustCompile(`^/v1/agents/[^/]+/[^/]+/flagged-files$`),
	regexp.MustCompile(`^/v1/projects/[^/]+/media(/counts)?$`),
	regexp.MustCompile(`^/v1/media/[^/]+/(file|thumb|steps)$`),
	// The phone app's Usage screen, read only: the token ledger and its
	// turns (the Tokens tab), each Claude account's last reported usage
	// limits (named as the app names them, nothing of the credential), and
	// the VM's memory and CPU, by agent. Codex's limits are the same route
	// with ?tool=codex. Trimming the disk, the host's disk and diagnostics
	// stay the app's.
	regexp.MustCompile(`^/v1/tokens(/turns)?$`),
	regexp.MustCompile(`^/v1/limits$`),
	regexp.MustCompile(`^/v1/usage/(memory|cpu)$`),
	// Past agents of a project, and one (its chat is an agent's chat, above);
	// a page an agent made, sandboxed as phonePagePolicy says; the project's
	// open issues; a search of what a phone's screens show; and what waits for
	// Resume all after a crash. lanScreenLimits narrows what each takes.
	regexp.MustCompile(`^/v1/archived-agents(/[^/]+/[^/]+)?$`),
	regexp.MustCompile(`^/v1/projects/[^/]+/artifacts/[^/]+(/page)?$`),
	regexp.MustCompile(`^/v1/projects/[^/]+/issues$`),
	regexp.MustCompile(`^/v1/search$`),
	regexp.MustCompile(`^/v1/restart-hold$`),
	// The phone's notification list and a project's schedules with their
	// recent runs: marking seen is the phone's too, and changing or running a
	// schedule is "agents" (both lanWrites).
	regexp.MustCompile(`^/v1/notifications$`),
	regexp.MustCompile(`^/v1/projects/[^/]+/schedules(/runs)?$`),
	// Whether dictation and read aloud are ready, and with what: the phone's
	// composer records for the daemon when they are (speech.go). Changing
	// the settings, the models and the keys stays the app's.
	regexp.MustCompile(`^/v1/speech$`),
}

// lanWrites are what a phone may change, and the scope each needs.
var lanWrites = []struct {
	scope   string
	re      *regexp.Regexp
	or      string
	confirm bool // lanRoute.confirm
}{
	// An agent's permission request is answered from its own chat, or from
	// the card its lead's chat shows (leadpermissions.go): what the agent
	// asks, like a question.
	{state.PhoneScopeAnswer, regexp.MustCompile(`^POST /v1/agents/[^/]+/[^/]+/chat/permissions/[^/]+$`), state.PhoneScopeChat, false},
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/(projects/[^/]+(/sessions/[^/]+)?|agents/[^/]+/[^/]+)/chat/(start|messages|cancel|reload|resume|permissions/[^/]+|status/[^/]+/send)$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^PUT /v1/(projects/[^/]+(/sessions/[^/]+)?|agents/[^/]+/[^/]+)/chat/options/[^/]+$`), "", false},
	// Editing or withdrawing a message still waiting for the AI tool.
	{state.PhoneScopeChat, regexp.MustCompile(`^(PATCH|DELETE) /v1/(projects/[^/]+(/sessions/[^/]+)?|agents/[^/]+/[^/]+)/chat/messages/[^/]+$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/projects/[^/]+(/sessions/[^/]+)?/chat/cache$`), "", false},
	// Opening a session of a project's chat is chatting, and so is keeping its
	// tabs in order, as the ⋯ on the phone's session does: renaming, pinning
	// and grouping one (all a session's PATCH takes, api.LeadSessionPatch),
	// ordering them, making a tab group of some, snoozing, closing and
	// reopening. Each can be undone from the phone. Deleting a session, or
	// clearing its chat, can't, and is the app's, as is a tab group's own name,
	// colour, folding and order (lanRefused).
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/projects/[^/]+/sessions$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^PATCH /v1/projects/[^/]+/sessions/[^/]+$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^PUT /v1/projects/[^/]+/sessions/order$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/projects/[^/]+/sessions/[^/]+/(close|reopen|snooze)$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/projects/[^/]+/session-groups$`), "", false},
	// Controlling one agent: starting and resuming it, pausing and stopping
	// it, setting, changing or clearing its goal (which sends it to work
	// towards it), and retiring it, which a phone may do only as stopping
	// one named agent that loses nothing (lanRetireRefusal). Destroying one
	// stays lanNever.
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/agents/[^/]+/[^/]+/(start|resume|pause|stop)$`), "", false},
	// Letting a queued agent start despite files another agent is changing
	// (queue.go): controlling it, like starting it.
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/agents/[^/]+/[^/]+/queue$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^(PUT|DELETE) /v1/agents/[^/]+/[^/]+/goal$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/projects/[^/]+/retire$`), "", false},
	// Bringing a past agent back, and resuming what a crash cut short: agents
	// the user already had. Carrying a past one's work on makes a new agent,
	// which takes PhoneScopeAgents, below. Deleting one stays the app's.
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/archived-agents/[^/]+/[^/]+/restore$`), "", false},
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/restart-hold/resume$`), "", false},
	// Starring a media item, which keeps it, and deleting one, which the
	// phone's page confirms.
	{state.PhoneScopeChat, regexp.MustCompile(`^(PATCH|DELETE) /v1/media/[^/]+$`), "", false},
	// Declining an agent's work closes its pull request on GitHub and deletes
	// the agent with its worktree and branch: the scope that changes pull
	// requests, confirmed on the phone as a merge is.
	{state.PhoneScopeMerge, regexp.MustCompile(`^POST /v1/agents/[^/]+/[^/]+/decline$`), "", true},
	// Choosing what a chat runs on, from its composer's picker: a lead's AI
	// tool and account, or an agent's account of its own tool, among those
	// already signed in on the computer (the daemon refuses any other).
	// Signing in, adding or removing an account stay lanNever (/v1/auth,
	// credentials), and phones aren't told why a tool isn't signed in
	// (lanRunnerReason).
	{state.PhoneScopeChat, regexp.MustCompile(`^PUT ` + lanChat + `/runner$`), "", false},
	{state.PhoneScopeAnswer, regexp.MustCompile(`^POST /v1/projects/[^/]+/questions/[^/]+/answer$`), "", false},
	// Dismissing a card or a question that was settled elsewhere, which
	// marks its session as needing you until it is: what the user says
	// back about what the agent asked, like an answer.
	{state.PhoneScopeAnswer, regexp.MustCompile(`^POST /v1/projects/[^/]+/questions/[^/]+/dismiss$`), "", false},
	{state.PhoneScopeAnswer, regexp.MustCompile(`^POST /v1/projects/[^/]+(/sessions/[^/]+)?/chat/agent-permissions/[^/]+/dismiss$`), state.PhoneScopeChat, false},
	// Marking an agent's work reviewed, or asking it for changes, is what the
	// user says back to the agent about what it finished: an answer.
	{state.PhoneScopeAnswer, regexp.MustCompile(`^POST /v1/agents/[^/]+/[^/]+/(review|request-changes)$`), "", false},
	// The order what waits for that is listed in, which every client shares.
	{state.PhoneScopeAnswer, regexp.MustCompile(`^PUT /v1/review/order$`), "", false},
	// Marking a claim of its case right or wrong is the same answer, a
	// claim at a time (L5).
	{state.PhoneScopeAnswer, regexp.MustCompile(`^PUT /v1/agents/[^/]+/[^/]+/case/marks$`), "", false},
	// Merging, at once or once its checks pass, each confirmed on the phone;
	// taking a merge when green back needs no confirming. A pull request's
	// labels are changed with the same scope: the one that lets a phone change
	// pull requests on GitHub.
	{state.PhoneScopeMerge, regexp.MustCompile(`^POST /v1/projects/[^/]+/pulls/[0-9]+/(merge|merge-when-green)$`), "", true},
	{state.PhoneScopeMerge, regexp.MustCompile(`^DELETE /v1/projects/[^/]+/pulls/[0-9]+/merge-when-green$`), "", false},
	{state.PhoneScopeMerge, regexp.MustCompile(`^POST /v1/projects/[^/]+/pulls/[0-9]+/labels$`), "", false},
	// A project's todo list: adding, changing (its text, checking it off),
	// ordering and deleting todos. Starting one creates an agent, which is
	// "agents", below.
	{state.PhoneScopeTodos, regexp.MustCompile(`^(POST /v1/projects/[^/]+/todos|PUT /v1/projects/[^/]+/todos/order|(PATCH|DELETE) /v1/projects/[^/]+/todos/[^/]+)$`), "", false},
	// Creating an agent, from a task or a todo, and making, changing, running
	// and deleting schedules, whose runs create agents: each only with the
	// fields the phone's sheets have (lanBodies).
	{state.PhoneScopeAgents, regexp.MustCompile(`^POST /v1/(agents|projects/[^/]+/todos/[^/]+/start)$`), "", false},
	// Continuing a past agent, which starts a new one on its branch.
	{state.PhoneScopeAgents, regexp.MustCompile(`^POST /v1/archived-agents/[^/]+/[^/]+/continue$`), "", false},
	{state.PhoneScopeAgents, regexp.MustCompile(`^(POST /v1/projects/[^/]+/schedules(/[^/]+/run)?|(PATCH|DELETE) /v1/projects/[^/]+/schedules/[^/]+)$`), "", false},
	{state.PhoneScopeRead, regexp.MustCompile(`^POST /v1/usage-stats/[^/]+$`), "", false},
	// Dictating into the composer and hearing a message read aloud: the
	// phone records or plays, the daemon transcribes or speaks (speech.go).
	// Part of chatting, and nothing is sent by them.
	{state.PhoneScopeChat, regexp.MustCompile(`^POST /v1/speech/(transcribe|synthesize)$`), "", false},
	// A session shown on the phone is read there, which is reading.
	{state.PhoneScopeRead, regexp.MustCompile(`^POST /v1/projects/[^/]+/sessions/[^/]+/seen$`), "", false},
	// So is how far a chat was read there, and marking one unread.
	{state.PhoneScopeRead, regexp.MustCompile(`^(PUT ` + lanChat + `/read|POST ` + lanChat + `/unread)$`), "", false},
	// So is the list of questions, once opened there.
	{state.PhoneScopeRead, regexp.MustCompile(`^POST /v1/notifications/seen$`), "", false},
	// So is work back from a Send back, once its review is opened there.
	{state.PhoneScopeRead, regexp.MustCompile(`^POST /v1/agents/[^/]+/[^/]+/round/seen$`), "", false},
}

// lanRefused is what phones are refused on purpose besides lanNever, by
// route pattern as routes() registers it (server.go), each for a reason. A
// phone reaches nothing lanReads and lanWrites don't list anyway: this is how
// TestEveryRouteIsClassifiedForPhones tells a route decided on from one
// nobody thought about. A new route goes in lanReads or lanWrites, if phones
// need it, or here.
var lanRefused = []struct {
	why    string
	routes []string
}{
	{"The gitignored files agents are given, and whether these secrets leave the computer, which its user says there", []string{
		"GET /v1/projects/{project}/agent-files",
		"PUT /v1/projects/{project}/agent-files",
	}},
	{"Who may steer agents from pull request comments, which only the computer's user says, from the computer", []string{
		"GET /v1/projects/{project}/pr-steering",
		"PUT /v1/projects/{project}/pr-steering",
		"POST /v1/projects/{project}/pr-steering/users",
		"DELETE /v1/projects/{project}/pr-steering/users/{user}",
	}},
	{"Which pull requests from forks are allowed, which only the computer's user says, from the computer", []string{
		"PUT /v1/projects/{project}/pulls/{number}/fork-allowed",
		"DELETE /v1/projects/{project}/pulls/{number}/fork-allowed",
		"GET /v1/projects/{project}/fork-authors",
		"POST /v1/projects/{project}/fork-authors",
		"DELETE /v1/projects/{project}/fork-authors/{user}",
	}},
	{"When marked todos start by themselves on spare quota, which the user says on the computer", []string{
		"GET /v1/projects/{project}/quota-plan",
		"PATCH /v1/projects/{project}/quota-plan",
	}},
	{"The computer's other machines (hub, AgentBox Connect, paired), which only its owner runs agents on, from the computer", []string{
		"GET /v1/projects/{project}/machines",
		"GET /v1/places",
	}},
	{"What a pull request or issue link in a terminal is, for the desktop app's hover card: the phone shows no terminal", []string{
		"GET /v1/projects/{project}/forge-link",
	}},
	{"Pool benchmarks, which measure the runner pool for the computer's owner", []string{
		"POST /v1/agents/{project}/{agent}/pool-bench",
	}},
	{"Moving an agent to a paired AgentBox, with its work and records: done from the computer, which holds both", []string{
		"POST /v1/agents/{project}/{agent}/move",
	}},
	{"The agents the user's other computers carry on, which only a computer carries on here (Continue here)", []string{
		"GET /v1/projects/{project}/synced-agents",
	}},
	{"Removing an agent on another computer from this one's lists, which phones don't show", []string{
		"DELETE /v1/projects/{project}/remote-agents/{machine}/{agent}",
	}},
	{"A Claude organization's skills, read with the computer's Claude account: the phone's composer offers the project's own skills", []string{
		"GET /v1/org-skills",
	}},
	{"Paired leads, which link this AgentBox's leads to another's: set up on the computer", []string{
		"POST /v1/projects/{project}/paired-leads",
		"POST /v1/paired-leads/ack",
		"PUT /v1/paired-leads/projects",
	}},
	{"Saying what is open in a shared project, which the phone's app shows of others (GET /v1/here, a read) but doesn't say of itself: its requests are each audited, and a renewal every few seconds would bury the log", []string{
		"PUT /v1/here",
		"DELETE /v1/here/{client}",
	}},
	{"Worktree files, which the phone doesn't show: the code stays on the computer", []string{
		"GET /v1/projects/{project}/files",
		"GET /v1/projects/{project}/sessions/{session}/files",
		"GET /v1/projects/{project}/files/list",
		"GET /v1/projects/{project}/sessions/{session}/files/list",
		"GET /v1/projects/{project}/files/read",
		"GET /v1/projects/{project}/sessions/{session}/files/read",
		"GET /v1/projects/{project}/files/status",
		"GET /v1/projects/{project}/sessions/{session}/files/status",
		"GET /v1/projects/{project}/files/sqlite",
		"GET /v1/projects/{project}/sessions/{session}/files/sqlite",
		"GET /v1/archived-agents/{project}/{agent}/files",
		"GET /v1/archived-agents/{project}/{agent}/files/list",
		"GET /v1/archived-agents/{project}/{agent}/files/read",
		"GET /v1/archived-agents/{project}/{agent}/files/status",
		"GET /v1/archived-agents/{project}/{agent}/files/sqlite",
		"GET /v1/agents/{project}/{agent}/files",
		"GET /v1/agents/{project}/{agent}/files/list",
		"GET /v1/agents/{project}/{agent}/files/read",
		"GET /v1/agents/{project}/{agent}/files/status",
		"GET /v1/agents/{project}/{agent}/files/sqlite",
	}},
	{"Past agents' diffs, and a pull request description's pictures: the phone shows a pull request's diff and a live agent's a file at a time (lanDiffRefusal)", []string{
		"GET /v1/projects/{project}/pulls/image",
		"GET /v1/archived-agents/{project}/{agent}/diff",
	}},
	{"The desktop app's customization (its colours, fonts, density, sidebar and custom CSS), which only the desktop app wears: the phone keeps a layout of its own", []string{
		"GET /v1/customization",
		"PATCH /v1/customization",
		"DELETE /v1/customization",
	}},
	{"Changing the app's settings, theme, sidebar and sections (the phone reads the sections and the sidebar's hidden projects, lanReads), and what only the app on the computer reads: who is looking", []string{
		"PATCH /v1/theme",
		"PATCH /v1/settings",
		"GET /v1/instructions",
		"PUT /v1/instructions",
		"POST /v1/sections",
		"PATCH /v1/sections/{id}",
		"DELETE /v1/sections/{id}",
		"PUT /v1/sections/{id}/icon",
		"DELETE /v1/sections/{id}/icon",
		"PUT /v1/projects/layout",
		"PUT /v1/sidebar",
		"GET /v1/presence",
		"PUT /v1/presence",
		"DELETE /v1/presence/{client}",
	}},
	{"Speech settings, models and cloud keys: chosen and downloaded in the app's Settings → Speech; the phone dictates and reads aloud with them (lanReads, lanWrites)", []string{
		"PATCH /v1/speech",
		"POST /v1/speech/models/{id}",
		"DELETE /v1/speech/models/{id}",
		"PUT /v1/speech/keys/{provider}",
		"DELETE /v1/speech/keys/{provider}",
	}},
	{"The rest of usage and the machine's load: the phone's Usage screen reads tokens, limits and the VM's memory and CPU (lanReads); timing, recaps, disk, pressure and per-agent resources are the app's", []string{
		"GET /v1/timing",
		"GET /v1/resource-time", "GET /v1/projects/{project}/resource-time", "GET /v1/agents/{project}/{agent}/resource-time",
		"GET /v1/recap",
		"GET /v1/pressure",
		"GET /v1/agents/{project}/{agent}/disk",
		"GET /v1/agents/{project}/{agent}/resources",
		"GET /v1/usage",
		"GET /v1/usage/disk",
		"POST /v1/usage/disk/trim",
		"GET /v1/usage/disk/database",
		"POST /v1/usage/disk/database/reclaim",
		"GET /v1/usage/disk/reclaim",
		"POST /v1/usage/disk/reclaim",
		"GET /v1/disk",
		"GET /v1/usage/host",
		"GET /v1/usage-stats/pending",
		"POST /v1/usage-events/setup",
	}},
	{"Diagnostics, setup, updates, reports, jobs and what the computer and its VM report to the daemon", []string{
		"GET /v1/home-host",
		"GET /v1/home-host/mcp",
		"POST /v1/shutdown",
		"GET /v1/update",
		"GET /v1/update/release",
		"PUT /v1/host/load",
		"GET /v1/diagnostics/spans",
		"GET /v1/diagnostics/stalls",
		"GET /v1/diagnostics/creates",
		"GET /v1/diagnostics/resources",
		"GET /v1/diagnostics/package-cache",
		"POST /v1/diagnostics/client-spans",
		"GET /v1/stopped-machines",
		"POST /v1/stopped-machines/remove",
		"POST /v1/migration/check",
		"GET /v1/preview",
		"POST /v1/reports/draft",
		"POST /v1/reports",
		"GET /v1/image",
		"POST /v1/image/build",
		"GET /v1/setup",
		"GET /v1/tools/installs",
		"POST /v1/tools/{tool}/install",
		"GET /v1/doctor",
		"POST /v1/doctor/fix",
		"POST /v1/doctor/home",
		"PUT /v1/vm/share",
		"GET /v1/jobs",
		"GET /v1/jobs/{id}",
		"POST /v1/jobs/{id}/cancel",
		"GET /v1/diagnostics/files",
	}},
	{"Moving AgentBox to another computer", []string{
		"GET /v1/transfer/export",
		"POST /v1/transfer/export",
		"POST /v1/transfer/import/inspect",
		"POST /v1/transfer/import",
	}},
	{"GitHub's repositories and usage", []string{
		"GET /v1/github/usage",
		"GET /v1/github/repos",
		"GET /v1/github/repos/search",
	}},
	{"The projects' memory and the global one", []string{
		"GET /v1/projects/{project}/memory/events",
		"POST /v1/projects/{project}/memory/events",
		"GET /v1/projects/{project}/memory/memories",
		"POST /v1/projects/{project}/memory/memories",
		"POST /v1/projects/{project}/memory/search",
		"GET /v1/projects/{project}/memory/working",
		"PATCH /v1/projects/{project}/memory/working",
		"GET /v1/projects/{project}/memory/artifacts",
		"POST /v1/projects/{project}/memory/artifacts",
		"GET /v1/projects/{project}/memory/reports",
		"POST /v1/projects/{project}/memory/reports",
		"POST /v1/projects/{project}/memory/context",
		"GET /v1/projects/{project}/memory/context/stats",
		"GET /v1/projects/{project}/memory/consolidation",
		"GET /v1/projects/{project}/memory/duplicates",
		"POST /v1/projects/{project}/memory/resolve",
		"POST /v1/projects/{project}/memory/feedback",
		"POST /v1/projects/{project}/memory/consolidate",
		"GET /v1/projects/{project}/memory/suggestions",
		"POST /v1/projects/{project}/memory/promote",
		"POST /v1/projects/{project}/memory/dismiss-promotion",
		"POST /v1/projects/{project}/memory/tidy",
		"POST /v1/projects/{project}/memory/share",
		"GET /v1/global/memory/memories",
		"POST /v1/global/memory/memories",
		"POST /v1/global/memory/search",
		"POST /v1/global/memory/resolve",
		"DELETE /v1/global/memory/memories/{id}",
	}},
	{"Managing agents beyond controlling one (lanWrites): stopping every agent, merging them, their sessions, snapshots and rollbacks, review notes and details", []string{
		"GET /v1/agents/{project}/{agent}/review-notes",
		"POST /v1/agents/{project}/{agent}/review-notes",
		"PATCH /v1/agents/{project}/{agent}/review-notes/{id}",
		"DELETE /v1/agents/{project}/{agent}/review-notes/{id}",
		"GET /v1/agents/{project}/{agent}/round",
		"POST /v1/agents/{project}/{agent}/review-notes/{id}/answer",
		"GET /v1/agents/{project}/{agent}/claims",
		"POST /v1/agents/{project}/{agent}/claims",
		"DELETE /v1/agents/{project}/{agent}/claims/{id}",
		"PUT /v1/agents/{project}/{agent}/headline",
		"POST /v1/agents/stop",
		"GET /v1/agents/{project}/{agent}",
		"PATCH /v1/agents/{project}/{agent}",
		"PUT /v1/agents/{project}/{agent}/session",
		"GET /v1/processes",
		"GET /v1/agents/{project}/{agent}/processes",
		"POST /v1/agents/{project}/{agent}/processes/{pid}/kill",
		"POST /v1/agents/{project}/{agent}/merge",
		"POST /v1/agents/{project}/{agent}/session",
		"POST /v1/agents/{project}/{agent}/restore",
		"POST /v1/agents/{project}/{agent}/rollback",
		"GET /v1/agents/{project}/{agent}/timeline",
		"GET /v1/agents/{project}/{agent}/replay",
		"GET /v1/agents/{project}/{agent}/replay/moments",
		"GET /v1/agents/{project}/{agent}/share",
		"PUT /v1/agents/{project}/{agent}/viewing",
		"GET /v1/agents/{project}/{agent}/snapshots",
		"POST /v1/agents/{project}/{agent}/snapshots",
		"DELETE /v1/agents/{project}/{agent}/snapshots/{name}",
	}},
	{"Deleting past agents, whose chats go for good", []string{
		"POST /v1/archived-agents/delete",
		"DELETE /v1/archived-agents/{project}/{agent}",
	}},
	{"A project chat's tab groups themselves, deleting a session, and a chat itself: clearing, rolling over and publishing (the phone renames, orders, groups, snoozes, closes and reopens sessions, lanWrites)", []string{
		"PUT /v1/projects/{project}/session-groups/order",
		"PATCH /v1/projects/{project}/session-groups/{group}",
		"DELETE /v1/projects/{project}/session-groups/{group}",
		"DELETE /v1/projects/{project}/sessions/{session}",
		"DELETE /v1/projects/{project}/chat",
		"DELETE /v1/projects/{project}/sessions/{session}/chat",
		"POST /v1/projects/{project}/chat/rollover",
		"POST /v1/projects/{project}/sessions/{session}/chat/rollover",
		"POST /v1/projects/{project}/chat/publish",
		"POST /v1/projects/{project}/sessions/{session}/chat/publish",
		"DELETE /v1/projects/{project}/lead",
		"DELETE /v1/projects/{project}/sessions/{session}/lead",
		"DELETE /v1/agents/{project}/{agent}/chat",
		"POST /v1/agents/{project}/{agent}/chat/publish",
	}},
	{"Managing projects: their settings, base, notes, terminals and desktops, and groups of agents", []string{
		"POST /v1/projects/clone",
		"GET /v1/projects/{project}",
		"PATCH /v1/projects/{project}",
		"GET /v1/projects/{project}/sync",
		"PUT /v1/projects/{project}/sync",
		"GET /v1/projects/{project}/icon/candidates",
		"GET /v1/projects/{project}/terminals",
		"PUT /v1/projects/{project}/icon",
		"DELETE /v1/projects/{project}/icon",
		"GET /v1/projects/{project}/brief",
		"GET /v1/projects/{project}/hooks",
		"POST /v1/projects/{project}/hooks",
		"PATCH /v1/projects/{project}/hooks/{id}",
		"DELETE /v1/projects/{project}/hooks/{id}",
		"POST /v1/projects/{project}/hooks/{id}/test",
		"GET /v1/projects/{project}/notes",
		"PUT /v1/projects/{project}/notes",
		"GET /v1/projects/{project}/desktops",
		"GET /v1/projects/{project}/agent-events",
		"GET /v1/projects/{project}/work",
		"GET /v1/projects/{project}/base",
		"POST /v1/projects/{project}/base",
		"DELETE /v1/projects/{project}/base",
		"POST /v1/projects/{project}/base/revert",
		"POST /v1/groups",
		"GET /v1/groups/{id}",
		"POST /v1/groups/{id}/keep",
		"POST /v1/groups/{id}/close",
		"POST /v1/groups/{id}/judge",
	}},
	{"Changing the media library, and snaps: the phone reads a project's media and an agent's (lanReads), and stars or deletes one item (lanWrites), but never many at once, and records and exports nothing; the all-projects library and one item's record are the app's", []string{
		"POST /v1/projects/{project}/media/delete",
		"GET /v1/agents/{project}/{agent}/media/counts",
		"POST /v1/agents/{project}/{agent}/media/screenshot",
		"GET /v1/agents/{project}/{agent}/media/record",
		"POST /v1/agents/{project}/{agent}/media/record/start",
		"POST /v1/agents/{project}/{agent}/media/record/stop",
		"POST /v1/agents/{project}/{agent}/media/add",
		"POST /v1/agents/{project}/{agent}/media/note",
		"POST /v1/agents/{project}/{agent}/media/logs",
		"POST /v1/agents/{project}/{agent}/media/export",
		"POST /v1/agents/{project}/{agent}/media/delete",
		"GET /v1/media/{id}",
		"GET /v1/media",
		"GET /v1/media/counts",
		"POST /v1/snaps",
		"GET /v1/snaps",
		"GET /v1/snaps/{id}/image",
		"POST /v1/snaps/{id}/send",
		"DELETE /v1/snaps/{id}",
	}},
	{"The iOS simulator's view, as the browser and Android views (lanNever)", []string{
		"GET /v1/agents/{project}/{agent}/ios",
		"POST /v1/agents/{project}/{agent}/ios/open",
		"POST /v1/agents/{project}/{agent}/ios/close",
		"POST /v1/agents/{project}/{agent}/ios/input",
		"POST /v1/agents/{project}/{agent}/ios/install",
		"POST /v1/agents/{project}/{agent}/ios/launch",
		"POST /v1/agents/{project}/{agent}/ios/openurl",
		"POST /v1/agents/{project}/{agent}/ios/forward",
		"POST /v1/agents/{project}/{agent}/ios/ui",
		"POST /v1/agents/{project}/{agent}/ios/apps",
		"GET /v1/agents/{project}/{agent}/ios/view",
	}},
	{"Skills, besides the list a project's composer offers", []string{
		"GET /v1/skills",
		"POST /v1/skills/scan",
		"POST /v1/skills/import",
		"GET /v1/skills/{name}",
		"PUT /v1/skills/{name}",
		"PATCH /v1/skills/{name}",
		"DELETE /v1/skills/{name}",
		"PUT /v1/projects/{project}/skills/{name}",
	}},
	{"What every project is asked for in one request: a phone asks for each on its own", []string{
		"GET /v1/overview",
	}},
	{"The work list and the projects' activity", []string{
		"GET /v1/graph",
		"GET /v1/project-activity",
		"GET /v1/work",
	}},
}

// lanScopeVerb is what each scope lets a phone do, for saying it may not.
var lanScopeVerb = map[string]string{
	state.PhoneScopeRead:   "read what AgentBox shows",
	state.PhoneScopeChat:   "chat",
	state.PhoneScopeAnswer: "answer agents' questions and permission requests, mark their work reviewed and ask them for changes",
	state.PhoneScopeTodos:  "change the projects' todo lists",
	state.PhoneScopeMerge:  "merge pull requests, or have them merged when green, change their labels and decline agents' work",
	state.PhoneScopeAgents: "create agents or change schedules",
}

func lanRouteOf(method, path string) lanRoute {
	if strings.Contains(path, "/../") || strings.HasSuffix(path, "/..") || strings.Contains(path, "//") {
		return lanRoute{}
	}
	line := method + " " + path
	for _, n := range lanNever {
		if n.re.MatchString(line) {
			return lanRoute{never: n.what}
		}
	}
	if method == http.MethodGet || method == http.MethodHead {
		for _, re := range lanReads {
			if re.MatchString(path) {
				return lanRoute{scope: state.PhoneScopeRead}
			}
		}
		return lanRoute{}
	}
	for _, wr := range lanWrites {
		if wr.re.MatchString(line) {
			return lanRoute{scope: wr.scope, or: wr.or, confirm: wr.confirm}
		}
	}
	return lanRoute{}
}

// lanCSPHost is a host lanCSP may name: a name or an IPv4 address, and a
// port. A policy can't name an IPv6 address; 'self' takes in its WebSockets
// in browsers of CSP level 3.
var lanCSPHost = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]+)?$`)

// lanCSP is the web app's Content-Security-Policy, for the page as a phone
// reaches it at host. Scripts are the app's own files: nothing inline, no
// eval, no WebAssembly. Styles may be inline, as the chat's Markdown,
// highlighted code and diagrams set theirs in their elements. It talks only
// to its own origin (the event stream, and WebSockets to the same host), and
// no other page may frame it.
func lanCSP(host string) string {
	connect := "'self'"
	if lanCSPHost.MatchString(host) {
		connect += " ws://" + host + " wss://" + host
	}
	return "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self' data:; worker-src 'self'; " +
		"connect-src " + connect + "; frame-ancestors 'none'; object-src 'none'; base-uri 'none'"
}

// lanWebAsset is a file of the web app, served as it is: its name has its
// content's hash in it, so it can be kept for good.
var lanWebAsset = regexp.MustCompile(`^/assets/[A-Za-z0-9._-]+$`)

// lanWebFile is a file at the web app's root, besides its page: what installs
// it on a phone's home screen, its manifest and icons, by their types.
var lanWebFile = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9._-]*\.(webmanifest|png|svg)$`)

var lanWebTypes = map[string]string{
	"webmanifest": "application/manifest+json",
	"png":         "image/png",
	"svg":         "image/svg+xml",
}

// lanWorkerVersion stands for the web app's version in its service worker
// (desktop/src/renderer/web/sw.ts), which names its cache after it.
const lanWorkerVersion = "__AGENTBOX_LAN_WEB_VERSION__"

// serveLANWorker serves the web app's service worker with the version it
// belongs to written in: a phone that has another version's worker finds this
// one different, installs it, and drops what the other one kept.
func serveLANWorker(w http.ResponseWriter, root, version string) {
	b, err := os.ReadFile(filepath.Join(root, "sw.js"))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(bytes.ReplaceAll(b, []byte(lanWorkerVersion), []byte(version)))
}

func (s *Server) serveLANWeb(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	version := s.lanWebVersion()
	if version == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, lanNoWebPage)
		return
	}
	root := filepath.Join(s.lanWebDir(), version)
	if lanWebAsset.MatchString(r.URL.Path) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFile(w, r, filepath.Join(root, filepath.FromSlash(r.URL.Path)))
		return
	}
	if r.URL.Path == "/sw.js" {
		serveLANWorker(w, root, version)
		return
	}
	if m := lanWebFile.FindStringSubmatch(r.URL.Path); m != nil {
		// Not named by their content, so asked again each time; and typed
		// here, as nosniff has the browser go by the type alone and Go's
		// table has no .webmanifest.
		w.Header().Set("Content-Type", lanWebTypes[m[1]])
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(root, filepath.FromSlash(r.URL.Path)))
		return
	}
	// Everything else is the page: the app has one, and finds its way from
	// there.
	page, err := os.ReadFile(filepath.Join(root, "web.html"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page = bytes.Replace(page, []byte("<head>"), []byte(`<head><meta name="agentbox-lan" content="1">`), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(page)
}

const lanNoWebPage = `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>AgentBox</title></head>
<body style="font-family:system-ui,sans-serif;background:#07070b;color:#e8e8ee;padding:2rem;line-height:1.5">
<h1 style="font-size:1.3rem">AgentBox isn't ready for phones yet</h1>
<p>Open the AgentBox app on your computer once: it installs what this page shows.</p>
</body></html>`

// fromLoopback says remote (host:port) is this machine: the tunnels' own
// cloudflared, whose Cf-Connecting-IP is trusted, and nothing from outside.
func fromLoopback(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
