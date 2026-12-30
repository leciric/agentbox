package daemon

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/hubapi/connectproto"
	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/lan"
	"agentbox/internal/state"
	"agentbox/internal/tunnel"
)

// AgentBox Connect: this machine signed in to an account on the hosted
// service (connect/ at the top of this repository, connect.useagentbox.dev),
// so the account's phones and computers reach it with no hub of the user's
// own and no QR code.
//
// Linking (POST /v1/connect/link, `agentbox connect`) is a device-code
// sign-in: the service shows a code that someone signed in approves in a
// browser, and the daemon, holding the PKCE verifier, collects the answer:
// the machine's id, its hostname ab-<id>.useagentbox.dev, the token of the
// Cloudflare Tunnel the service made for it, and the service's public key.
// The daemon's own Ed25519 key, made here and never sent, signs its
// requests to the service and its answers.
//
// The tunnel runs cloudflared with that token to a listener of its own on
// state.DefaultConnectTunnelPort, which serves the phone page and API
// (lanHandler, lanViaConnect) whether chatting on the local network is on or
// not, and two endpoints of Connect's own:
//
//   - POST /connect/relay: the service, signed with its key, naming this
//     machine, its account and the operation, fresh and used once. "mint"
//     makes a one-time credential bound to the asking device's DPoP key;
//     "revoke" ends that device's sessions; "unlink" signs this machine out.
//     Every answer is signed with this machine's key and names the request.
//   - POST /connect/redeem: a device spending its credential, with a DPoP
//     proof of the key it is bound to, for a phone session like a QR code
//     pairing gives (state.AddConnectPhone), marked with the key.
//
// The service never sees that session's token. With "require approval for
// new devices" on, a credential for a key not yet approved here can't be
// spent until someone approves its code in the app or with
// `agentbox connect approve`.
//
// A self-hosted hub is a Connect service too (hub/internal/hub/connectapi.go,
// at the hub's URL followed by /connect): linking to one is the same, but its
// answer names the hub as the transport (connecthub.go). The machine then
// dials the hub's tunnel endpoint with its tunnel token, serving there what
// it serves cloudflared here, and devices reach it under the hub's URL.
//
// The QR code pairing on the network, its tunnels and a hub this machine
// connected to as an environment are all untouched: Connect runs beside them.

const (
	// connectCredTTL is how long a minted credential can be redeemed, and
	// connectApprovalTTL how long one waiting for approval can.
	connectCredTTL     = 2 * time.Minute
	connectApprovalTTL = 10 * time.Minute
	connectHeartbeat   = time.Hour
)

type connectState struct {
	opening keyedMutex // openConnectPeer, by computer

	mu      sync.Mutex
	linking *connectLinking
	tunnel  *lanTunnel
	err     string // the last thing that went wrong talking to the service

	creds  map[string]*connectCred // by credential
	nonces connect.Nonces
	// peerWaits are credentials for the account's other computers waiting
	// for someone there to approve this one, by machine id (connectpeers.go).
	peerWaits map[string]connect.Bootstrap
	// limiter counts wrong credentials redeemed, by the device's own
	// address: a bucket of Connect's own, not the LAN pairing's (s.lan), so
	// a phone that got a token wrong on the network, from the same IPv6
	// address it has on the internet, can still redeem; and with no total,
	// so one guesser can't lock every device out. blockLogged is when each
	// address was last logged as held back, to log that once a window.
	limiter     *lan.Limiter
	blockLogged map[string]time.Time

	// Fields for tests: where cloudflared is, the tunnel's port (0 is any),
	// the HTTP client for the service, and the heartbeat's period.
	cloudflared func(ctx context.Context, status func(string)) (string, error)
	port        int
	http        *http.Client
	every       time.Duration
}

type connectLinking struct {
	started  connect.LinkStarted
	verifier string
	service  string
	expires  time.Time
	err      string
	cancel   context.CancelFunc
}

type connectCred struct {
	jkt, name, device string
	expires           time.Time
	code              string // the approval code, while it waits for one
	waitLogged        bool   // that it waits is in the log, once
}

func newConnectState() *connectState {
	return &connectState{creds: map[string]*connectCred{}, peerWaits: map[string]connect.Bootstrap{}, port: state.DefaultConnectTunnelPort, every: connectHeartbeat,
		limiter: lan.NewLimiter(), blockLogged: map[string]time.Time{}}
}

// connectInfo is the link as stored.
type connectInfo struct {
	link     connect.Link
	hostname string
	// transport is hubapi.ConnectTransportHub for a hub's service, whose
	// tunnel endpoint is at hub; url is where devices reach this machine.
	transport, hub, url string
	email, name         string
	key                 ed25519.PrivateKey
	tunnelToken         string
}

func (s *Server) connectInfo(ctx context.Context) (connectInfo, bool, error) {
	var c connectInfo
	get := func(key string) string {
		v, _ := s.store.Setting(ctx, key)
		return v
	}
	c.link = connect.Link{Service: get(state.SettingConnectService), ServiceKey: get(state.SettingConnectServiceKey),
		Machine: get(state.SettingConnectMachine), Account: get(state.SettingConnectAccount)}
	c.hostname, c.email, c.name = get(state.SettingConnectHostname), get(state.SettingConnectAccountEmail), get(state.SettingConnectAccountName)
	c.transport, c.hub, c.url = get(state.SettingConnectTransport), get(state.SettingConnectHub), get(state.SettingConnectURL)
	if c.url == "" && c.hostname != "" {
		c.url = "https://" + c.hostname
	}
	if c.link.Machine == "" {
		return c, false, nil
	}
	seed, err := s.secrets().Setting(ctx, state.SettingConnectKey)
	if err != nil {
		return c, true, fmt.Errorf("this computer's AgentBox Connect key can't be read: %w", err)
	}
	if c.key, err = connect.DecodeKey(seed); err != nil {
		return c, true, err
	}
	if c.tunnelToken, err = s.secrets().Setting(ctx, state.SettingConnectTunnelToken); err != nil {
		return c, true, fmt.Errorf("the AgentBox Connect tunnel's token can't be read: %w", err)
	}
	return c, true, nil
}

func (s *Server) connectLinked(ctx context.Context) bool {
	id, err := s.store.Setting(ctx, state.SettingConnectMachine)
	return err == nil && id != ""
}

func (s *Server) connectClient(c connectInfo) *connect.Client {
	return &connect.Client{Service: c.link.Service, HTTP: s.connect.http, Key: c.key, Machine: c.link.Machine}
}

func (s *Server) publishConnect() { s.events.publish(api.EventConnect, struct{}{}) }

func (s *Server) setConnectErr(msg string) {
	s.connect.mu.Lock()
	s.connect.err = msg
	s.connect.mu.Unlock()
}

// startConnect runs the tunnel when this machine is linked, and tells the
// service it is up every so often, which also finds out when it was
// unlinked elsewhere.
func (s *Server) startConnect(ctx context.Context) {
	s.applyConnect(ctx)
	go func() {
		for {
			s.connectHeartbeat(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.connect.every):
			}
		}
	}()
}

func (s *Server) connectHeartbeat(ctx context.Context) {
	c, linked, err := s.connectInfo(ctx)
	if !linked {
		return
	}
	if c.key == nil {
		s.setConnectErr(err.Error())
		s.publishConnect()
		return
	}
	hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cl := s.connectClient(c)
	self, herr := cl.Heartbeat(hctx, s.shareName(ctx), Version)
	switch {
	case errors.Is(herr, connect.ErrUnlinked):
		s.logf("connect: this computer was unlinked from %s's account elsewhere", c.email)
		s.clearConnect(ctx)
		s.setConnectErr("This computer was unlinked from your AgentBox Connect account. Sign in again to link it.")
	case herr != nil:
		s.setConnectErr(herr.Error())
	default:
		s.setConnectErr("")
		if self.Account != nil {
			_ = s.store.SetSetting(ctx, state.SettingConnectAccountEmail, self.Account.Email)
			_ = s.store.SetSetting(ctx, state.SettingConnectAccountName, self.Account.Name)
		}
		if c.tunnelToken == "" {
			// Lost (the secrets key changed, say): the service has it.
			if tok, err := cl.TunnelToken(hctx); err == nil {
				if s.secrets().SetSetting(ctx, state.SettingConnectTunnelToken, tok) == nil {
					s.applyConnect(ctx)
				}
			}
		}
	}
	s.publishConnect()
}

// applyConnect starts or stops the tunnel to match what is stored.
func (s *Server) applyConnect(ctx context.Context) {
	c, linked, err := s.connectInfo(ctx)
	want := linked && err == nil && c.tunnelToken != ""
	key := c.tunnelToken + "\x00" + c.hostname + "\x00" + c.transport + "\x00" + c.hub
	l := s.connect
	l.mu.Lock()
	if want && l.tunnel != nil && l.tunnel.key == key && l.tunnel.err == "" {
		l.mu.Unlock()
		return
	}
	old := l.tunnel
	l.tunnel = nil
	if old != nil && old.srv != nil {
		_ = old.srv.Close()
		old.srv = nil
	}
	switch {
	case want && c.transport == hubapi.ConnectTransportHub:
		l.tunnel = s.startConnectHubTunnel(ctx, c, key)
	case want:
		l.tunnel = s.startConnectTunnel(ctx, c, key)
	case linked && err != nil:
		l.tunnel = &lanTunnel{key: key, err: err.Error()}
	case linked:
		l.tunnel = &lanTunnel{key: key, pending: "waiting for the tunnel's token from AgentBox Connect"}
	}
	l.mu.Unlock()
	if old != nil {
		go old.stop()
	}
}

func (s *Server) startConnectTunnel(ctx context.Context, c connectInfo, key string) *lanTunnel {
	lt := &lanTunnel{key: key}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.connect.port)))
	if err != nil {
		lt.err = fmt.Sprintf("port %d, where AgentBox Connect's tunnel reaches AgentBox, can't be opened: %v", s.connect.port, err)
		s.logf("connect: %s", lt.err)
		return lt
	}
	lt.origin = "http://" + ln.Addr().String()
	lt.srv = &http.Server{
		Handler:           s.lanHandler(lanViaConnect),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	srv := lt.srv
	go func() { _ = srv.Serve(ln) }()
	tools := s.cfg.Paths.Tools()
	binary := s.connect.cloudflared
	if binary == nil {
		binary = tunnel.Installer{Dir: tools}.Ensure
	}
	home := filepath.Join(tools, "cloudflared", "home")
	_ = os.MkdirAll(home, 0o700)
	var last string
	lt.t = tunnel.Start(ctx, tunnel.Config{Binary: binary, Origin: lt.origin, Token: c.tunnelToken, Hostname: c.hostname, Home: home},
		func(st tunnel.Status) {
			if st.State != last {
				last = st.State
				if st.State == tunnel.StateRunning {
					s.logf("connect: this computer is at https://%s", c.hostname)
				}
				if st.State == tunnel.StateFailed {
					// Its tunnel may be gone, unlinked or with the account:
					// ask now, rather than start it again until the next beat.
					go s.connectHeartbeat(ctx)
				}
			}
			s.publishConnect()
		}, s.logf)
	s.logf("connect: starting the tunnel for %s to %s", c.hostname, lt.origin)
	return lt
}

func (s *Server) closeConnect() {
	l := s.connect
	l.mu.Lock()
	lt := l.tunnel
	l.tunnel = nil
	if l.linking != nil && l.linking.cancel != nil {
		l.linking.cancel()
	}
	l.mu.Unlock()
	if lt != nil {
		lt.stop()
	}
}

// clearConnect forgets the link: its settings, the sessions Connect devices
// got here and the approvals, and stops the tunnel. The machine's key stays,
// so linking again to the same account keeps its address.
func (s *Server) clearConnect(ctx context.Context) {
	for _, k := range []string{state.SettingConnectService, state.SettingConnectServiceKey, state.SettingConnectMachine, state.SettingConnectHostname,
		state.SettingConnectAccount, state.SettingConnectAccountEmail, state.SettingConnectAccountName,
		state.SettingConnectTransport, state.SettingConnectHub, state.SettingConnectURL} {
		_ = s.store.SetSetting(ctx, k, "")
	}
	_ = s.secrets().SetSetting(ctx, state.SettingConnectTunnelToken, "")
	s.forgetConnectPeers(ctx)
	s.forgetAccountHubs(ctx)
	s.endConnectSessions(ctx, "")
	_ = s.store.RemoveConnectKey(ctx, "")
	s.connect.mu.Lock()
	clear(s.connect.creds)
	s.connect.mu.Unlock()
	s.applyConnect(ctx)
	s.publishConnect()
	s.publishLAN(ctx)
}

// endConnectSessions removes the phone sessions of the device with key jkt,
// or of every Connect device, and ends what they have open.
func (s *Server) endConnectSessions(ctx context.Context, jkt string) {
	ids, err := s.store.RemoveConnectPhones(ctx, jkt)
	if err != nil {
		s.logf("connect: ending sessions: %v", err)
		return
	}
	for _, id := range ids {
		s.endPhone(id)
	}
	if len(ids) > 0 {
		s.publishLAN(ctx)
	}
}

// endPhone ends what a removed phone has open, its event stream first.
func (s *Server) endPhone(id string) {
	s.lan.mu.Lock()
	for cancel := range s.lan.open[id] {
		(*cancel)()
	}
	delete(s.lan.seen, id)
	s.lan.mu.Unlock()
}

// ---------------------------------------------------------------- the app's API

func (s *Server) connectStatus(ctx context.Context) (api.ConnectStatus, error) {
	c, linked, err := s.connectInfo(ctx)
	out := api.ConnectStatus{Linked: linked, Service: c.link.Service, Tunnel: "off", Pending: []api.ConnectPending{}, Approved: []api.ConnectDevice{},
		Services: s.connectServices(ctx)}
	if out.Service == "" {
		out.Service = connectService("")
	}
	if linked {
		out.Account = &api.ConnectAccount{ID: c.link.Account, Email: c.email, Name: c.name}
		out.MachineID, out.Hostname, out.URL, out.Hub = c.link.Machine, c.hostname, c.url, c.hub
	}
	if err != nil {
		out.Error = err.Error()
	}
	if out.RequireApproval, err = s.store.Flag(ctx, state.SettingConnectApproval); err != nil {
		return out, err
	}
	keys, err := s.store.ConnectKeys(ctx)
	if err != nil {
		return out, err
	}
	for _, k := range keys {
		out.Approved = append(out.Approved, api.ConnectDevice{Key: k.JKT, Name: k.Name, Approved: k.Approved})
	}
	l := s.connect
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != "" && out.Error == "" {
		out.Error = l.err
	}
	if lk := l.linking; lk != nil {
		out.Link = &api.ConnectLink{UserCode: lk.started.UserCode, VerificationURI: lk.started.VerificationURI, Expires: lk.expires, Error: lk.err}
	}
	now := time.Now()
	for _, cr := range l.creds {
		if cr.code != "" && now.Before(cr.expires) {
			out.Pending = append(out.Pending, api.ConnectPending{Code: cr.code, Name: cr.name, Key: cr.jkt, Expires: cr.expires})
		}
	}
	switch lt := l.tunnel; {
	case lt == nil:
	case lt.err != "":
		out.Tunnel, out.TunnelError = tunnel.StateFailed, lt.err
	case lt.pending != "":
		out.Tunnel, out.TunnelError = tunnel.StateStarting, lt.pending
	default:
		st := lt.t.Status()
		out.Tunnel, out.TunnelError = st.State, st.Error
	}
	return out, nil
}

func (s *Server) getConnect(w http.ResponseWriter, r *http.Request) error {
	st, err := s.connectStatus(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, st)
}

// connectService is the service to link to: the one asked for, else
// AGENTBOX_CONNECT_URL (for a service of one's own, or testing), else
// AgentBox's.
func connectService(asked string) string {
	if asked == "" {
		asked = os.Getenv("AGENTBOX_CONNECT_URL")
	}
	if asked == "" {
		asked = connect.DefaultService
	}
	return strings.TrimSuffix(asked, "/")
}

func validService(raw string) error {
	u, err := url.Parse(raw)
	// A path: a hub serves Connect under its own URL's /connect.
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("%q isn't the address of an AgentBox Connect service, like %s", raw, connect.DefaultService)
	}
	if u.Scheme == "https" {
		return nil
	}
	if host := u.Hostname(); u.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback()) {
		return nil
	}
	return fmt.Errorf("AgentBox Connect must be reached over https, not %s", raw)
}

// linkConnect starts signing this machine in: it asks the service for a
// code to approve and collects the answer in the background.
func (s *Server) linkConnect(w http.ResponseWriter, r *http.Request) error {
	var req api.ConnectLinkRequest
	if err := readJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	ctx := r.Context()
	if s.connectLinked(ctx) {
		return errors.New("this computer is signed in to AgentBox Connect already: sign out first (agentbox connect logout)")
	}
	service := connectService(req.Service)
	if err := validService(service); err != nil {
		return err
	}
	if req.Service != "" && service != connect.DefaultService {
		// A hub's own address finds its service.
		service = connect.Discover(ctx, s.connect.http, service)
		if err := validService(service); err != nil {
			return err
		}
	}
	key, err := s.connectKey(ctx)
	if err != nil {
		return err
	}
	cl := &connect.Client{Service: service, HTTP: s.connect.http}
	started, verifier, err := cl.StartLink(ctx, key, cmp.Or(strings.TrimSpace(req.Name), s.shareName(ctx)), Version)
	if err != nil {
		return err
	}
	lctx, cancel := context.WithCancel(s.runCtx)
	lk := &connectLinking{started: started, verifier: verifier, service: service, cancel: cancel,
		expires: time.Now().Add(time.Duration(started.ExpiresIn) * time.Second)}
	l := s.connect
	l.mu.Lock()
	if l.linking != nil && l.linking.cancel != nil {
		l.linking.cancel()
	}
	l.linking, l.err = lk, ""
	l.mu.Unlock()
	if err := s.addConnectService(ctx, service); err != nil {
		s.logf("connect: remembering %s: %v", service, err)
	}
	s.logf("connect: approve %s at %s to link this computer", started.UserCode, started.VerificationURI)
	go s.collectLink(lctx, cl, lk)
	s.publishConnect()
	return s.getConnect(w, r)
}

// connectKey is this machine's Ed25519 key, made the first time.
func (s *Server) connectKey(ctx context.Context) (ed25519.PrivateKey, error) {
	seed, err := s.secrets().Setting(ctx, state.SettingConnectKey)
	if err == nil && seed != "" {
		if k, err := connect.DecodeKey(seed); err == nil {
			return k, nil
		}
	}
	k, err := connect.NewKey()
	if err != nil {
		return nil, err
	}
	if err := s.secrets().SetSetting(ctx, state.SettingConnectKey, connect.EncodeKey(k)); err != nil {
		return nil, err
	}
	return k, nil
}

// collectLink asks the service for the link's answer until it comes, the
// code expires, or the sign-in is cancelled.
func (s *Server) collectLink(ctx context.Context, cl *connect.Client, lk *connectLinking) {
	interval := time.Duration(max(lk.started.Interval, 1)) * time.Second
	fail := func(msg string) {
		s.connect.mu.Lock()
		if s.connect.linking == lk {
			lk.err = msg
		}
		s.connect.mu.Unlock()
		s.logf("connect: linking stopped: %s", msg)
		s.publishConnect()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		if time.Now().After(lk.expires) {
			fail("Nobody approved the code in time: sign in again for a new one.")
			return
		}
		linked, err := cl.FinishLink(ctx, lk.started.LinkID, lk.verifier)
		var ce *connect.Error
		switch {
		case errors.Is(err, connect.ErrPending):
			continue
		case errors.As(err, &ce):
			fail(ce.Error())
			return
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			continue // the network: try again
		}
		if err := s.saveLink(ctx, lk, linked); err != nil {
			fail(err.Error())
			return
		}
		s.connect.mu.Lock()
		if s.connect.linking == lk {
			s.connect.linking = nil
		}
		s.connect.mu.Unlock()
		s.logf("connect: linked to %s's account as %s", linked.Account.Email, linked.Machine.Hostname)
		s.kickAccountHubs()
		s.applyConnect(s.runCtx)
		s.publishConnect()
		return
	}
}

func (s *Server) saveLink(ctx context.Context, lk *connectLinking, l connect.Linked) error {
	if l.Machine.ID == "" || l.TunnelToken == "" || l.ServiceKey == "" || l.Account.ID == "" {
		return errors.New("AgentBox Connect's answer is missing the link")
	}
	service := lk.service
	if l.Service != "" {
		service = strings.TrimSuffix(l.Service, "/")
	}
	var host, transport, hub, machineURL string
	if l.Transport == hubapi.ConnectTransportHub {
		var err error
		if host, hub, machineURL, err = hubLink(service, l); err != nil {
			return fmt.Errorf("the hub's answer: %w", err)
		}
		transport = hubapi.ConnectTransportHub
	} else {
		var err error
		if host, err = tunnelHostname(l.Machine.Hostname); err != nil {
			return fmt.Errorf("AgentBox Connect's answer: %w", err)
		}
	}
	if err := s.secrets().SetSetting(ctx, state.SettingConnectTunnelToken, l.TunnelToken); err != nil {
		return err
	}
	for k, v := range map[string]string{
		state.SettingConnectService: service, state.SettingConnectServiceKey: l.ServiceKey, state.SettingConnectHostname: host,
		state.SettingConnectAccount: l.Account.ID, state.SettingConnectAccountEmail: l.Account.Email, state.SettingConnectAccountName: l.Account.Name,
		state.SettingConnectTransport: transport, state.SettingConnectHub: hub, state.SettingConnectURL: machineURL,
	} {
		if err := s.store.SetSetting(ctx, k, v); err != nil {
			return err
		}
	}
	// Last: the machine's id is what says it is linked.
	return s.store.SetSetting(ctx, state.SettingConnectMachine, l.Machine.ID)
}

func (s *Server) cancelConnectLink(w http.ResponseWriter, _ *http.Request) error {
	l := s.connect
	l.mu.Lock()
	if l.linking != nil && l.linking.cancel != nil {
		l.linking.cancel()
	}
	l.linking = nil
	l.mu.Unlock()
	s.publishConnect()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// unlinkConnect signs this machine out: the service forgets it and removes
// its tunnel and address, and every session a Connect device got here ends.
func (s *Server) unlinkConnect(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, linked, _ := s.connectInfo(ctx)
	msg := ""
	if linked && c.key != nil {
		uctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := s.connectClient(c).Unlink(uctx); err != nil {
			msg = fmt.Sprintf("Signed out here, but AgentBox Connect couldn't be told (%v): unlink this computer on your account page.", err)
			s.logf("connect: unlinking: %v", err)
		}
		cancel()
	}
	s.clearConnect(ctx)
	s.setConnectErr(msg)
	if linked {
		s.logf("connect: signed out of %s's account", c.email)
	}
	return s.getConnect(w, r)
}

// connectDeletion is where the account this machine is linked to is deleted: a
// page of the service, for the browser, since it takes signing in anew. Once
// it is, the service unlinks this machine as any other (connectRelay).
func (s *Server) connectDeletion(w http.ResponseWriter, r *http.Request) error {
	c, linked, _ := s.connectInfo(r.Context())
	if !linked {
		return errors.New("this computer isn't signed in to AgentBox Connect")
	}
	if c.transport == hubapi.ConnectTransportHub {
		return writeJSON(w, http.StatusOK, api.ConnectDeletion{Unsupported: api.ConnectDeletionHub})
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	page, err := s.connectClient(c).DeletionPage(ctx, c.link.Account)
	if err != nil {
		return err
	}
	out := api.ConnectDeletion{URL: page}
	if page == "" {
		out.Unsupported = api.ConnectDeletionOld
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) updateConnect(w http.ResponseWriter, r *http.Request) error {
	var req api.UpdateConnectRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Services != nil {
		if err := s.setConnectServices(r.Context(), *req.Services); err != nil {
			return err
		}
	}
	if req.RequireApproval != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingConnectApproval, *req.RequireApproval); err != nil {
			return err
		}
	}
	s.publishConnect()
	return s.getConnect(w, r)
}

// approveConnect lets in the device waiting with a code: its credential can
// be spent, and its key needs no approval again.
func (s *Server) approveConnect(w http.ResponseWriter, r *http.Request) error {
	var req api.ConnectApproveRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	code := normalCode(req.Code)
	l := s.connect
	l.mu.Lock()
	var found *connectCred
	for _, cr := range l.creds {
		if cr.code != "" && cr.code == code && time.Now().Before(cr.expires) {
			found = cr
		}
	}
	l.mu.Unlock()
	if found == nil {
		return fmt.Errorf("%w: no device is waiting with the code %q; it may have expired", state.ErrNotFound, req.Code)
	}
	if err := s.store.ApproveConnectKey(r.Context(), found.jkt, found.name); err != nil {
		return err
	}
	l.mu.Lock()
	found.code = ""
	l.mu.Unlock()
	s.logf("connect: approved %s", found.name)
	s.publishConnect()
	return s.getConnect(w, r)
}

func (s *Server) removeConnectDevice(w http.ResponseWriter, r *http.Request) error {
	key := r.PathValue("key")
	if err := s.store.RemoveConnectKey(r.Context(), key); err != nil {
		return err
	}
	s.endConnectSessions(r.Context(), key)
	s.publishConnect()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// approvalCode is what a waiting device shows and someone types here: six
// letters and digits without look-alikes, as ABC-123.
func approvalCode() string {
	const alphabet = "BCDFGHJKLMNPQRSTVWXZ23456789"
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b[:3]) + "-" + string(b[3:])
}

func normalCode(code string) string {
	c := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(c) == 6 {
		return c[:3] + "-" + c[3:]
	}
	return c
}

// ---------------------------------------------------------------- over the tunnel

func (s *Server) connectEndpoint(w http.ResponseWriter, r *http.Request, addr string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	switch {
	case r.URL.Path == "/connect/health" && r.Method == http.MethodGet:
		id, _ := s.store.Setting(r.Context(), state.SettingConnectMachine)
		_ = writeJSON(w, http.StatusOK, map[string]string{"machine": id})
	case r.URL.Path == "/connect/relay" && r.Method == http.MethodPost:
		s.connectRelay(w, r, addr)
	case r.URL.Path == "/connect/redeem" && r.Method == http.MethodPost:
		s.connectRedeem(w, r, addr)
	case r.URL.Path == "/connect/redeem" && r.Method == http.MethodOptions:
		// A web build of the app redeems from its own origin.
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "DPoP, Content-Type")
		h.Set("Access-Control-Allow-Methods", "POST")
		w.WriteHeader(http.StatusNoContent)
	default:
		writeLANError(w, http.StatusNotFound, "there is nothing here")
	}
}

// connectRelay answers the service's signed requests. They aren't rate
// limited: an Ed25519 signature can't be guessed, the replay guard refuses a
// copy, and they all come from Cloudflare's Workers, whose addresses every
// other Worker shares, so counting them would let anyone's Worker hold the
// service out. Every refusal is logged, with its reason.
func (s *Server) connectRelay(w http.ResponseWriter, r *http.Request, addr string) {
	refuse := func(status int, why string) {
		s.logf("connect: refused a relay request from %s: %s", addr, why)
		writeLANError(w, status, why)
	}
	ctx := r.Context()
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	if err != nil {
		refuse(http.StatusBadRequest, err.Error())
		return
	}
	c, linked, err := s.connectInfo(ctx)
	if !linked || err != nil {
		refuse(http.StatusServiceUnavailable, notLinked(err))
		return
	}
	req, err := connect.VerifyRelay(string(body), c.link, time.Now(), &s.connect.nonces)
	if err != nil {
		refuse(http.StatusForbidden, err.Error())
		return
	}
	var reply connect.Reply
	after := func() {}
	switch req.Op {
	case "mint":
		if req.Device == nil || req.Device.JKT == "" {
			refuse(http.StatusBadRequest, "minting needs the device's key")
			return
		}
		reply, err = s.connectMint(ctx, *req.Device)
		if err != nil {
			refuse(http.StatusInternalServerError, err.Error())
			return
		}
	case "revoke":
		if req.Device == nil || req.Device.JKT == "" {
			refuse(http.StatusBadRequest, "revoking needs the device's key")
			return
		}
		jkt := req.Device.JKT
		s.connect.mu.Lock()
		for k, cr := range s.connect.creds {
			if cr.jkt == jkt {
				delete(s.connect.creds, k)
			}
		}
		s.connect.mu.Unlock()
		_ = s.store.RemoveConnectKey(ctx, jkt)
		s.endConnectSessions(ctx, jkt)
		s.logf("connect: a device was signed out of the account; its sessions here ended")
		s.publishConnect()
	case "unlink":
		// After answering: the answer goes out over the tunnel this stops.
		after = func() {
			msg := "This computer was unlinked from your AgentBox Connect account. Sign in again to link it."
			if req.Reason == connectproto.ReasonAccountDeleted {
				msg = "Your AgentBox Connect account was deleted, and this computer was signed out of it. Your projects and agents are still here."
			}
			s.logf("connect: this computer was unlinked from %s's account", c.email)
			s.clearConnect(s.runCtx)
			s.setConnectErr(msg)
			s.publishConnect()
		}
	default:
		refuse(http.StatusBadRequest, fmt.Sprintf("%q isn't something this computer does", req.Op))
		return
	}
	signed, err := connect.SignReply(c.key, c.link, req, reply, time.Now())
	if err != nil {
		refuse(http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/jwt")
	_, _ = io.WriteString(w, signed)
	go after()
}

// connectMint makes a one-time credential bound to the device's key; with
// approval required and the key not approved yet, one that waits for it.
func (s *Server) connectMint(ctx context.Context, d connect.Device) (connect.Reply, error) {
	need, err := s.store.Flag(ctx, state.SettingConnectApproval)
	if err != nil {
		return connect.Reply{}, err
	}
	if need {
		ok, err := s.store.ConnectKeyApproved(ctx, d.JKT)
		if err != nil {
			return connect.Reply{}, err
		}
		need = !ok
	}
	cred := connect.Random(32)
	cr := &connectCred{jkt: d.JKT, name: d.Name, device: d.ID, expires: time.Now().Add(connectCredTTL)}
	if cr.name == "" {
		cr.name = "A device"
	}
	l := s.connect
	l.mu.Lock()
	now := time.Now()
	for k, old := range l.creds {
		if now.After(old.expires) || old.jkt == d.JKT {
			// One credential per device at a time: a new request replaces it.
			delete(l.creds, k)
		}
	}
	if need {
		cr.code, cr.expires = approvalCode(), now.Add(connectApprovalTTL)
	}
	l.creds[cred] = cr
	l.mu.Unlock()
	reply := connect.Reply{Credential: cred, ExpiresAt: cr.expires.Unix(), JKT: d.JKT}
	if need {
		reply.Approval = &connect.Approval{Required: true, Code: cr.code}
		s.logf("connect: %s asks to connect: approve %s in Settings → Connect or with agentbox connect approve %s", cr.name, cr.code, cr.code)
		s.publishConnect()
	}
	return reply, nil
}

// connectRedeem spends a credential the service had this machine mint for a
// device's key. Only a wrong credential counts against the device's address:
// a proof for another address, a clock that is off or a malformed body is
// the client and this computer disagreeing, not someone guessing, and the
// device would otherwise lock itself out retrying. Every refusal is logged
// with its reason, never the credential or the proof.
func (s *Server) connectRedeem(w http.ResponseWriter, r *http.Request, addr string) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	l := s.connect
	if l.limiter.Blocked(addr, false) {
		now := time.Now()
		l.mu.Lock()
		first := now.Sub(l.blockLogged[addr]) >= l.limiter.Window
		if first {
			for a, at := range l.blockLogged {
				if now.Sub(at) >= l.limiter.Window {
					delete(l.blockLogged, a)
				}
			}
			l.blockLogged[addr] = now
		}
		l.mu.Unlock()
		if first {
			s.logf("connect: refusing credentials from %s for a while: too many wrong ones", addr)
		}
		w.Header().Set("Retry-After", strconv.Itoa(int(l.limiter.RetryAfter().Seconds())+1))
		writeLANError(w, http.StatusTooManyRequests, "too many wrong AgentBox Connect credentials from this address: try again in a few minutes")
		return
	}
	refuse := func(status int, why, answer string) {
		s.logf("connect: refused a device's credential from %s: %s", addr, why)
		writeLANError(w, status, answer)
	}
	ctx := r.Context()
	c, linked, err := s.connectInfo(ctx)
	if !linked || err != nil {
		refuse(http.StatusServiceUnavailable, notLinked(err), "this computer isn't signed in to AgentBox Connect")
		return
	}
	want := c.url + "/connect/redeem"
	proof, err := connect.VerifyDPoP(r.Header.Get("DPoP"), http.MethodPost, want, time.Now(), &l.nonces)
	if err != nil {
		refuse(http.StatusUnauthorized, fmt.Sprintf("%v (this computer expects proofs for %s)", err, want), err.Error())
		return
	}
	var req api.ConnectRedeemRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := readJSON(r, &req); err != nil {
		refuse(http.StatusBadRequest, err.Error(), err.Error())
		return
	}
	l.mu.Lock()
	cr, ok := l.creds[req.Credential]
	why := ""
	switch {
	case !ok || req.Credential == "":
		why = "a credential this computer didn't mint, or one already used or replaced by a newer one"
	case time.Now().After(cr.expires):
		why = fmt.Sprintf("a credential that expired %s ago", time.Since(cr.expires).Round(time.Second))
	case cr.jkt != proof.JKT:
		why = "a credential minted for another device's key"
	}
	if why != "" {
		l.mu.Unlock()
		l.limiter.Fail(addr)
		refuse(http.StatusForbidden, why, "that credential has expired, was used, or isn't this device's: ask AgentBox Connect for a new one")
		return
	}
	if cr.code != "" {
		code, name, first := cr.code, cr.name, !cr.waitLogged
		cr.waitLogged = true
		l.mu.Unlock()
		if first {
			s.logf("connect: %s from %s waits for approval of %s", name, addr, code)
		}
		_ = writeJSON(w, http.StatusForbidden, api.ConnectRedeemRefusal{
			Error:            "this computer asks for new devices to be approved: approve " + code + " on it, in Settings → Connect",
			ApprovalRequired: true, ApprovalCode: code,
		})
		return
	}
	delete(l.creds, req.Credential)
	l.mu.Unlock()
	// The service asks for another computer of the account as the device
	// "machine_<id>" (connect/src/index.ts, machineBootstrap): its session
	// may direct agents here (connectlead.go); a phone's may not.
	machine, _ := strings.CutPrefix(cr.device, connectMachineDevice)
	if machine == cr.device {
		machine = ""
	}
	p, token, err := s.store.AddConnectPhone(ctx, cr.name, cr.jkt, machine)
	if err != nil {
		refuse(http.StatusInternalServerError, err.Error(), err.Error())
		return
	}
	now := time.Now()
	if err := s.store.SawPhone(ctx, p.ID, addr, now); err == nil {
		p.LastSeen, p.LastAddr = now, addr
	}
	s.lan.mu.Lock()
	s.lan.seen[p.ID] = now
	s.lan.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: lanCookie, Value: token, Path: "/", MaxAge: 400 * 24 * 60 * 60, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	s.logf("connect: %s (%s) connected from %s", p.Name, p.ID, addr)
	s.publishLAN(ctx)
	out := api.LANSession{Phone: lanPhone(p)}
	if req.Bearer {
		out.Token = token
	}
	out.Computer, _ = s.lanComputer(ctx)
	_ = writeJSON(w, http.StatusOK, out)
}

// notLinked is why this machine can't answer for Connect: not linked, or its
// link can't be read.
func notLinked(err error) string {
	if err != nil {
		return err.Error()
	}
	return "this computer isn't signed in to AgentBox Connect"
}
