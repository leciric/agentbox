package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"time"

	"agentbox/hubapi"
	"agentbox/hubapi/connectproto"
)

// The hub as an AgentBox Connect service: the client and machine API of
// connect/README.md, served under hubapi.ConnectPath, so the desktop app, the
// phone and the daemon sign in to a hub exactly as they do to
// connect.useagentbox.dev, with another base URL. The proofs are the same
// (hubapi/connectproto); what maps onto the hub's own model:
//
//   - An account is a hub user, signed in with the hub's own sign-ins: with
//     Microsoft (entra.go), GitHub (github.go), a setup link, or a browser
//     approved from a device already in.
//   - A device signed in through /oauth/authorize and /oauth/token is a
//     session (Session.JKT) whose token, hubapi.ConnectTokenPrefix, only
//     works with a fresh DPoP proof of the key it was issued to. The hub's
//     own API refuses it (authenticate wants a session token), so it reaches
//     nothing but this API.
//   - A computer linked through /v1/link is an environment with the
//     computer's Ed25519 key (Environment.ConnectKey). Its "tunnel token" is
//     its environment token: it dials the hub's tunnel endpoint
//     (hubapi.PathConnect) like any environment, but serves there only what
//     Connect's Cloudflare Tunnel would, the phone API and /connect/relay and
//     /connect/redeem, and none of the environment API. The hub's environment
//     proxy refuses it (proxy), so a hub's account reaches it only by the
//     credentials the computer mints itself.
//   - The hub relays "mint", "revoke" and "unlink" to the computer over that
//     tunnel, signed with a key of its own (connectKey), and devices reach
//     it at hubapi.ConnectMachinePath, which passes their requests on.
//
// The hub's environments and devices that paired its own way, its tunnels
// for phones and the agent pool are untouched.
//
// With several replicas, a device's request about a computer whose tunnel
// another replica holds is passed on to that replica before anything is
// checked (forward), as the environment proxy does. Signing a device out
// tells only the computers held by the replica it lands on to end its
// sessions there; the others keep them until they're revoked on the
// computer or it is unlinked.

const (
	connectCodeTTL   = 5 * time.Minute
	connectLinkTTL   = 15 * time.Minute
	connectRelayWait = 15 * time.Second
	// connectKeySetting is where the hub's Ed25519 key, which signs its
	// relay requests, is kept: computers learn its public half as they link,
	// so it must outlive the process and be the same on every replica.
	connectKeySetting = "connect_signing_key"
)

// The kinds of ephemeral record (ephemeral.go) the Connect API keeps.
const (
	ephConnectCode     = "connect_code"      // a sign-in's authorization code, by its hash
	ephConnectLink     = "connect_link"      // a computer asking to link, by its id
	ephConnectUserCode = "connect_user_code" // its user code: the id
	ephConnectNonce    = "connect_nonce"     // a proof seen, until it would expire anyway
)

// connectCode is an authorization code waiting for the device to collect it.
type connectCode struct {
	UserID      string `json:"userId"`
	ClientID    string `json:"clientId"`
	RedirectURI string `json:"redirectUri"`
	Challenge   string `json:"challenge"`
	DeviceName  string `json:"deviceName"`
}

// connectLink is a computer asking to be linked, then, once approved, its
// environment and the token it collects once.
type connectLink struct {
	UserCode  string    `json:"userCode"`
	Challenge string    `json:"challenge"`
	Name      string    `json:"name"`
	PublicKey string    `json:"publicKey"`
	Version   string    `json:"version"`
	Status    string    `json:"status"` // pending, approved or denied
	UserID    string    `json:"userId,omitempty"`
	EnvID     string    `json:"envId,omitempty"`
	Token     string    `json:"token,omitempty"`
	Expires   time.Time `json:"expires"`
}

// connectError is the Connect API's error: a code a client acts on and a
// message it can show.
type connectError struct {
	status  int
	code    string
	message string
}

func (e connectError) Error() string { return e.message }

func cxErr(status int, code, message string) connectError {
	return connectError{status, code, message}
}

func (s *Server) connectRoutes(mux *http.ServeMux) {
	p := hubapi.ConnectPath
	h := func(pattern string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			hdr := w.Header()
			hdr.Set("Cache-Control", "no-store")
			// The client API allows any origin and takes no cookies.
			hdr.Set("Access-Control-Allow-Origin", "*")
			if err := fn(w, r); err != nil {
				var ce connectError
				if !errors.As(err, &ce) {
					ce = cxErr(http.StatusInternalServerError, "server_error", err.Error())
					s.logRequestErr(r, "%s %s: %v", r.Method, r.URL.Path, err)
				}
				_ = writeJSON(w, ce.status, map[string]string{"error": ce.code, "message": ce.message})
			}
		})
	}
	preflight := func(w http.ResponseWriter, r *http.Request) {
		hdr := w.Header()
		hdr.Set("Access-Control-Allow-Origin", "*")
		hdr.Set("Access-Control-Allow-Headers", "Authorization, DPoP, Content-Type")
		hdr.Set("Access-Control-Allow-Methods", "GET, POST, DELETE")
		hdr.Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
	}
	// Not under /m/: a computer answers its own preflights.
	mux.HandleFunc("OPTIONS "+p+"/v1/{path...}", preflight)
	mux.HandleFunc("OPTIONS "+p+"/oauth/token", preflight)
	h("GET "+hubapi.ConnectWellKnown, s.connectDiscovery)
	h("GET "+p+hubapi.ConnectWellKnown, s.connectDiscovery)

	// Devices.
	mux.HandleFunc("GET "+p+"/oauth/authorize", s.connectAuthorizePage)
	mux.HandleFunc("POST "+p+"/oauth/authorize", s.connectAuthorizeDecide)
	mux.HandleFunc("GET "+p+"/oauth/done", s.connectDonePage)
	h("POST "+p+"/oauth/token", s.connectToken)
	h("GET "+p+"/v1/me", s.connectMe)
	h("GET "+p+"/v1/machines", s.connectMachines)
	h("POST "+p+"/v1/machines/{id}/bootstrap", s.connectBootstrap)
	h("DELETE "+p+"/v1/machines/{id}", s.connectUnlinkMachine)
	h("GET "+p+"/v1/devices", s.connectDevices)
	h("DELETE "+p+"/v1/devices/{id}", s.connectRevokeDevice)

	// Computers.
	mux.HandleFunc("GET "+p+"/link", s.connectLinkPage)
	mux.HandleFunc("POST "+p+"/link", s.connectLinkDecide)
	h("POST "+p+"/v1/link", s.connectLinkStart)
	h("POST "+p+"/v1/link/token", s.connectLinkToken)
	h("POST "+p+"/v1/machine/heartbeat", s.connectHeartbeat)
	h("GET "+p+"/v1/machine/tunnel-token", s.connectTunnelToken)
	h("DELETE "+p+"/v1/machine", s.connectUnlinkSelf)
	h("GET "+p+"/v1/machine/machines", s.connectPeers)
	h("POST "+p+"/v1/machine/machines/{id}/bootstrap", s.connectPeerBootstrap)

	// Devices reaching a computer.
	mux.HandleFunc(p+"/m/{id}/{path...}", s.connectMachineProxy)
}

// connectService is the hub's Connect service URL: what computers know it by
// (a relay's iss), and what proofs name.
func (s *Server) connectService(r *http.Request) string {
	return s.baseURL(r) + hubapi.ConnectPath
}

func (s *Server) connectDiscovery(w http.ResponseWriter, r *http.Request) error {
	svc := s.connectService(r)
	providers := []map[string]string{}
	if s.Entra != nil {
		providers = append(providers, map[string]string{"id": "entra", "label": "Microsoft"})
	}
	if s.GitHub != nil {
		providers = append(providers, map[string]string{"id": "github", "label": "GitHub"})
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                            svc,
		"service":                           svc,
		"authorization_endpoint":            svc + "/oauth/authorize",
		"token_endpoint":                    svc + "/oauth/token",
		"dpop_signing_alg_values_supported": []string{"ES256"},
		"code_challenge_methods_supported":  []string{"S256"},
		"machines_endpoint":                 svc + "/v1/machines",
		"providers":                         providers,
		"hub":                               true,
	})
}

// connectKey is the hub's Ed25519 key, made by the first replica to need it.
func (s *Server) connectKey(ctx context.Context) (ed25519.PrivateKey, error) {
	s.mu.Lock()
	k := s.connectSigningKey
	s.mu.Unlock()
	if k != nil {
		return k, nil
	}
	fresh, err := connectproto.NewKey()
	if err != nil {
		return nil, err
	}
	stored, err := s.Store.InitSetting(ctx, connectKeySetting, connectproto.EncodeKey(fresh))
	if err != nil {
		return nil, err
	}
	if k, err = connectproto.DecodeKey(stored); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.connectSigningKey = k
	s.mu.Unlock()
	return k, nil
}

// connectSeen keeps proofs' ids in the database, so a proof spent on one
// replica can't be spent on another.
type connectSeen struct {
	ctx context.Context
	s   *Server
	err error
}

var b64url = base64.RawURLEncoding

func (c *connectSeen) Use(key string, until time.Time) bool {
	err := c.s.putEphemeral(c.ctx, ephConnectNonce, key, "", true, until)
	if err != nil && !errors.Is(err, ErrExists) {
		c.err = err
	}
	return err == nil
}

// readForm reads a JSON or form-encoded body as strings.
func readForm(r *http.Request) (map[string]string, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if strings.Contains(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		v, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, cxErr(http.StatusBadRequest, "invalid_request", "The body isn't a form.")
		}
		for k := range v {
			out[k] = v.Get(k)
		}
		return out, nil
	}
	if len(body) == 0 {
		return out, nil
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, cxErr(http.StatusBadRequest, "invalid_request", "The body must be a JSON object.")
	}
	for k, v := range raw {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out, nil
}

// connectDPoP checks the request's DPoP proof, for token when it carries
// one.
func (s *Server) connectDPoP(r *http.Request, token string) (connectproto.Proof, error) {
	seen := &connectSeen{ctx: r.Context(), s: s}
	p, err := connectproto.VerifyDPoPToken(r.Header.Get("DPoP"), r.Method, s.baseURL(r)+r.URL.Path, token, time.Now(), seen)
	if seen.err != nil {
		return p, seen.err
	}
	if err != nil {
		return p, cxErr(http.StatusUnauthorized, "invalid_dpop_proof", err.Error())
	}
	return p, nil
}

// ---------------------------------------------------------------- device sign-in

var (
	connectClientID   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	connectChallenge  = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	appRedirect       = regexp.MustCompile(`^agentbox://[A-Za-z0-9._~/-]*$`)
	loopbackRedirect  = regexp.MustCompile(`^http://(127\.0\.0\.1|localhost|\[::1\]):\d{1,5}/[A-Za-z0-9._~/-]*$`)
	connectMachineID  = regexp.MustCompile(`^env_[0-9a-f]{24}$`)
	connectDeviceName = 64
)

type connectAuthorize struct {
	ClientID    string
	RedirectURI string
	Challenge   string
	State       string
	DeviceName  string
}

func (p connectAuthorize) values() map[string]string {
	return map[string]string{"client_id": p.ClientID, "redirect_uri": p.RedirectURI, "code_challenge": p.Challenge,
		"code_challenge_method": "S256", "response_type": "code", "state": p.State, "device_name": p.DeviceName}
}

func (s *Server) connectAuthorizeParams(r *http.Request, get func(string) string) (connectAuthorize, error) {
	p := connectAuthorize{ClientID: get("client_id"), RedirectURI: get("redirect_uri"), Challenge: get("code_challenge"),
		State: get("state"), DeviceName: cleanLabel(get("device_name"), connectDeviceName)}
	if p.DeviceName == "" {
		p.DeviceName = "A device"
	}
	switch {
	case cmpOr(get("response_type"), "code") != "code":
		return p, errors.New("only response_type=code is supported")
	case cmpOr(get("code_challenge_method"), "S256") != "S256":
		return p, errors.New("only code_challenge_method=S256 is supported")
	case !connectClientID.MatchString(p.ClientID):
		return p, errors.New("client_id is missing")
	case !s.redirectAllowed(r, p.RedirectURI):
		return p, errors.New("that app's redirect address isn't allowed")
	case !connectChallenge.MatchString(p.Challenge):
		return p, errors.New("code_challenge must be an S256 PKCE challenge")
	case len(p.State) > 512:
		return p, errors.New("state is too long")
	}
	return p, nil
}

func (s *Server) redirectAllowed(r *http.Request, uri string) bool {
	return uri == s.connectService(r)+"/oauth/done" || appRedirect.MatchString(uri) || loopbackRedirect.MatchString(uri)
}

func redirectLabel(uri string) string {
	if strings.HasPrefix(uri, "agentbox:") {
		return "the AgentBox app on this device"
	}
	u, err := url.Parse(uri)
	if err != nil {
		return uri
	}
	if h := u.Hostname(); h == "127.0.0.1" || h == "localhost" || h == "::1" {
		return fmt.Sprintf("an app on this computer (port %s)", u.Port())
	}
	return u.Host
}

func (s *Server) connectAuthorizePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p, err := s.connectAuthorizeParams(r, q.Get)
	if err != nil {
		s.connectPage(w, r, http.StatusBadRequest, connectPageData{Page: "error", Error: "This sign-in can't go on: " + err.Error() + "."})
		return
	}
	u, _, err := s.authenticate(r)
	if err != nil {
		s.connectSignIn(w, r)
		return
	}
	s.connectPage(w, r, http.StatusOK, connectPageData{Page: "authorize", User: cmpOr(u.Email, u.Name), Device: p.DeviceName,
		Back: redirectLabel(p.RedirectURI), Params: p.values()})
}

// connectSignIn asks a browser that isn't signed in to sign in, and come back
// here.
func (s *Server) connectSignIn(w http.ResponseWriter, r *http.Request) {
	next := r.URL.Path
	if r.URL.RawQuery != "" {
		next += "?" + r.URL.RawQuery
	}
	s.connectPage(w, r, http.StatusOK, connectPageData{Page: "signin", Next: next, Claimed: s.claimed(r.Context())})
}

// browserPost checks a form a page of the hub's posted: from the hub's own
// origin, by a browser signed in to it.
func (s *Server) browserPost(r *http.Request) (User, error) {
	if r.Header.Get("Origin") == "" || !sameOrigin(r) {
		return User{}, errOrigin
	}
	u, _, err := s.authenticate(r)
	return u, err
}

func (s *Server) connectAuthorizeDecide(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		s.connectPage(w, r, status, connectPageData{Page: "error", Error: msg})
	}
	u, err := s.browserPost(r)
	if err != nil {
		fail(http.StatusForbidden, err.Error())
		return
	}
	if err := r.ParseForm(); err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	p, err := s.connectAuthorizeParams(r, r.PostForm.Get)
	if err != nil {
		fail(http.StatusBadRequest, "This sign-in can't go on: "+err.Error()+".")
		return
	}
	back, _ := url.Parse(p.RedirectURI)
	q := back.Query()
	if p.State != "" {
		q.Set("state", p.State)
	}
	if r.PostForm.Get("decision") != "allow" {
		q.Set("error", "access_denied")
		back.RawQuery = q.Encode()
		http.Redirect(w, r, back.String(), http.StatusSeeOther)
		return
	}
	code := newToken("")
	c := connectCode{UserID: u.ID, ClientID: p.ClientID, RedirectURI: p.RedirectURI, Challenge: p.Challenge, DeviceName: p.DeviceName}
	if err := s.putEphemeral(r.Context(), ephConnectCode, hashToken(code), "", c, time.Now().Add(connectCodeTTL)); err != nil {
		fail(http.StatusServiceUnavailable, "The hub can't sign this device in right now: try again in a moment.")
		return
	}
	s.logf("%s approved signing in %s through AgentBox Connect", cmpOr(u.Email, u.ID), p.DeviceName)
	q.Set("code", code)
	back.RawQuery = q.Encode()
	http.Redirect(w, r, back.String(), http.StatusSeeOther)
}

func (s *Server) connectDonePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if code := q.Get("code"); code != "" {
		s.connectPage(w, r, http.StatusOK, connectPageData{Page: "done", Code: code})
		return
	}
	msg := "No sign-in code here."
	if q.Get("error") == "access_denied" {
		msg = "Signing in was cancelled."
	}
	s.connectPage(w, r, http.StatusOK, connectPageData{Page: "error", Error: msg})
}

func (s *Server) connectToken(w http.ResponseWriter, r *http.Request) error {
	b, err := readForm(r)
	if err != nil {
		return err
	}
	if b["grant_type"] != "authorization_code" {
		return cxErr(http.StatusBadRequest, "unsupported_grant_type", "Only grant_type=authorization_code is supported.")
	}
	proof, err := s.connectDPoP(r, "")
	if err != nil {
		return err
	}
	bad := cxErr(http.StatusBadRequest, "invalid_grant", "That sign-in code has expired or was used: sign in again.")
	got, err := getEphemeral[connectCode](r.Context(), s.Store, ephConnectCode, hashToken(b["code"]), true)
	if errors.Is(err, ErrNotFound) {
		return bad
	} else if err != nil {
		return err
	}
	c := got.v
	if c.RedirectURI != b["redirect_uri"] || c.ClientID != b["client_id"] || b["code_verifier"] == "" ||
		subtle.ConstantTimeCompare([]byte(connectproto.Challenge(b["code_verifier"])), []byte(c.Challenge)) != 1 {
		return bad
	}
	u, err := s.Store.UserByID(r.Context(), c.UserID)
	if err != nil {
		return bad
	}
	token := newToken(hubapi.ConnectTokenPrefix)
	now := time.Now()
	sess := Session{ID: newID("dev_"), TokenHash: hashToken(token), UserID: u.ID, Label: c.DeviceName, CreatedAt: now,
		ExpiresAt: now.Add(sessionLifetime), LastSeenAt: now, JKT: proof.JKT}
	if err := s.Store.CreateSession(r.Context(), sess); err != nil {
		return err
	}
	s.logf("%s signed in %s through AgentBox Connect from %s", cmpOr(u.Email, u.ID), c.DeviceName, s.clientIP(r))
	return writeJSON(w, http.StatusOK, map[string]any{
		"access_token": token,
		"token_type":   "DPoP",
		"device":       map[string]string{"id": sess.ID, "name": sess.Label},
		"account":      connectAccount(u),
	})
}

func connectAccount(u User) map[string]string {
	return map[string]string{"id": u.ID, "email": u.Email, "name": cmpOr(u.Name, u.Email), "avatarUrl": ""}
}

// connectDevice is the signed-in device a client call comes from: its token
// and a fresh proof of its key.
func (s *Server) connectDevice(r *http.Request) (User, Session, error) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "DPoP") || !strings.HasPrefix(token, hubapi.ConnectTokenPrefix) {
		return User{}, Session{}, cxErr(http.StatusUnauthorized, "invalid_token", "Sign in to this hub first.")
	}
	ctx := r.Context()
	sess, err := s.Store.Session(ctx, hashToken(token), time.Now())
	if errors.Is(err, ErrNotFound) || err == nil && sess.JKT == "" {
		return User{}, Session{}, cxErr(http.StatusUnauthorized, "invalid_token", "This device was signed out of the hub: sign in again.")
	} else if err != nil {
		return User{}, Session{}, err
	}
	proof, err := s.connectDPoP(r, token)
	if err != nil {
		return User{}, Session{}, err
	}
	if proof.JKT != sess.JKT {
		return User{}, Session{}, cxErr(http.StatusUnauthorized, "invalid_dpop_proof", "The proof isn't from this device's key.")
	}
	u, err := s.Store.UserByID(ctx, sess.UserID)
	if err != nil {
		return User{}, Session{}, cxErr(http.StatusUnauthorized, "invalid_token", "This device was signed out of the hub: sign in again.")
	}
	if now := time.Now(); now.Sub(sess.LastSeenAt) > time.Minute {
		if err := s.Store.TouchSession(ctx, sess.TokenHash, now, now.Add(sessionLifetime)); err == nil {
			sess.LastSeenAt = now
		}
	}
	return u, sess, nil
}

func connectDeviceJSON(x Session, current string) map[string]any {
	return map[string]any{"id": x.ID, "name": cmpOr(x.Label, "A device"), "createdAt": x.CreatedAt.Unix(),
		"lastUsedAt": x.LastSeenAt.Unix(), "current": x.ID == current}
}

func (s *Server) connectMachineJSON(r *http.Request, e Environment) map[string]any {
	u, _ := url.Parse(s.baseURL(r))
	var seen int64
	if !e.LastSeenAt.IsZero() {
		seen = e.LastSeenAt.Unix()
	}
	if s.heldEnvironment(e.ID) != nil {
		seen = time.Now().Unix()
	}
	return map[string]any{"id": e.ID, "name": e.Name, "hostname": u.Host, "url": s.baseURL(r) + hubapi.ConnectMachinePath(e.ID),
		"version": e.Version, "createdAt": e.CreatedAt.Unix(), "lastSeenAt": seen}
}

func (s *Server) connectMe(w http.ResponseWriter, r *http.Request) error {
	u, sess, err := s.connectDevice(r)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"account": connectAccount(u), "device": connectDeviceJSON(sess, sess.ID)})
}

// connectMachinesOf are the user's computers linked through Connect, but
// except.
func (s *Server) connectMachinesOf(r *http.Request, userID, except string) ([]map[string]any, error) {
	envs, err := s.Store.Environments(r.Context(), userID)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, e := range envs {
		if e.ConnectKey != "" && e.ID != except {
			out = append(out, s.connectMachineJSON(r, e))
		}
	}
	return out, nil
}

func (s *Server) connectMachines(w http.ResponseWriter, r *http.Request) error {
	u, _, err := s.connectDevice(r)
	if err != nil {
		return err
	}
	machines, err := s.connectMachinesOf(r, u.ID, "")
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"machines": machines})
}

func (s *Server) connectDevices(w http.ResponseWriter, r *http.Request) error {
	u, sess, err := s.connectDevice(r)
	if err != nil {
		return err
	}
	all, err := s.Store.Sessions(r.Context(), u.ID, time.Now())
	if err != nil {
		return err
	}
	out := []map[string]any{}
	for _, x := range all {
		out = append(out, connectDeviceJSON(x, sess.ID))
	}
	return writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// connectMachineOf is the user's computer id, linked through Connect.
func (s *Server) connectMachineOf(ctx context.Context, userID, id string) (Environment, error) {
	e, err := s.Store.Environment(ctx, id)
	if errors.Is(err, ErrNotFound) || err == nil && (e.OwnerID != userID || e.ConnectKey == "") {
		return Environment{}, cxErr(http.StatusNotFound, "not_found", "That computer isn't linked to this account.")
	}
	return e, err
}

// forwardMachine passes the request on, as it is, to the replica holding the
// computer id's tunnel, when another one does: there, it is checked and
// served as here.
func (s *Server) forwardMachine(w http.ResponseWriter, r *http.Request, id string) bool {
	t := s.heldEnvironment(id)
	return (t == nil || s.draining.Load()) && s.forward(w, r, tunnelEnvironment, id)
}

func (s *Server) connectBootstrap(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if s.forwardMachine(w, r, id) {
		return nil
	}
	u, sess, err := s.connectDevice(r)
	if err != nil {
		return err
	}
	e, err := s.connectMachineOf(r.Context(), u.ID, id)
	if err != nil {
		return err
	}
	return s.connectMint(w, r, e, connectproto.Device{ID: sess.ID, Name: sess.Label, JKT: sess.JKT})
}

// connectMint asks the computer e for a one-time credential for the key of
// d, and answers it as the client API does.
func (s *Server) connectMint(w http.ResponseWriter, r *http.Request, e Environment, d connectproto.Device) error {
	reply, err := s.connectRelay(r.Context(), s.connectService(r), e, "mint", &d)
	if err != nil {
		return err
	}
	if reply.JKT != d.JKT || reply.Credential == "" || reply.ExpiresAt == 0 {
		return cxErr(http.StatusBadGateway, "bad_machine_reply", e.Name+" answered something that isn't a credential for this device.")
	}
	out := map[string]any{
		"machine":    s.connectMachineJSON(r, e),
		"credential": reply.Credential,
		"expiresAt":  reply.ExpiresAt,
		"redeemUrl":  s.baseURL(r) + hubapi.ConnectMachinePath(e.ID) + "/connect/redeem",
	}
	if reply.Approval != nil && reply.Approval.Code != "" {
		out["approvalRequired"], out["approvalCode"] = true, reply.Approval.Code
	}
	return writeJSON(w, http.StatusOK, out)
}

// connectRelay sends the computer e a signed, short-lived, single-use
// request over its tunnel, and checks its signed answer is to that request.
func (s *Server) connectRelay(ctx context.Context, service string, e Environment, op string, d *connectproto.Device) (connectproto.Reply, error) {
	offline := cxErr(http.StatusServiceUnavailable, "machine_offline", e.Name+" can't be reached: is it on, with AgentBox running?")
	t := s.heldEnvironment(e.ID)
	if t == nil {
		return connectproto.Reply{}, offline
	}
	key, err := s.connectKey(ctx)
	if err != nil {
		return connectproto.Reply{}, err
	}
	now := time.Now()
	jti := connectproto.Random(18)
	req := connectproto.RelayRequest{Iss: service, Aud: e.ID, Sub: e.OwnerID, Op: op, JTI: jti, Iat: now.Unix(),
		Exp: now.Add(connectproto.RelayTTL).Unix(), Device: d}
	body, err := connectproto.Sign(key, connectproto.TypRelay, req)
	if err != nil {
		return connectproto.Reply{}, err
	}
	rctx, cancel := context.WithTimeout(ctx, connectRelayWait)
	defer cancel()
	hreq, err := http.NewRequestWithContext(rctx, http.MethodPost, "http://environment/connect/relay", strings.NewReader(body))
	if err != nil {
		return connectproto.Reply{}, err
	}
	hreq.Header.Set("Content-Type", "application/jwt")
	hreq.Header.Set("X-Forwarded-For", "127.0.0.1")
	hreq.Header.Set("X-Forwarded-Proto", "https")
	tr := sessionTransport(t.session)
	defer tr.CloseIdleConnections()
	res, err := (&http.Client{Transport: tr}).Do(hreq)
	if err != nil {
		return connectproto.Reply{}, offline
	}
	defer func() { _ = res.Body.Close() }()
	text, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("%s refused (%d).", e.Name, res.StatusCode)
		var ans struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(text, &ans) == nil && ans.Error != "" {
			msg = ans.Error
		}
		status := http.StatusBadGateway
		if res.StatusCode == http.StatusForbidden {
			status = http.StatusForbidden
		}
		return connectproto.Reply{}, cxErr(status, "machine_refused", msg)
	}
	var reply connectproto.Reply
	if err := connectproto.Verify(string(text), connectproto.TypReply, e.ConnectKey, &reply); err != nil {
		return connectproto.Reply{}, cxErr(http.StatusBadGateway, "bad_machine_reply", "The answer isn't signed by "+e.Name+".")
	}
	skew := int64(connectproto.ClockSkew / time.Second)
	if d := time.Now().Unix() - reply.Iat; reply.InReplyTo != jti || reply.Iss != e.ID || reply.Aud != service || d > skew || d < -skew {
		return connectproto.Reply{}, cxErr(http.StatusBadGateway, "bad_machine_reply", "The answer from "+e.Name+" isn't to this request.")
	}
	return reply, nil
}

// connectUnlink forgets the computer e: it is told first, while it can still
// be reached (best effort: it may be off), then its environment goes, its
// tunnel with it, and the account's other computers end the sessions they
// gave it.
func (s *Server) connectUnlink(r *http.Request, e Environment, tell bool) error {
	ctx := context.WithoutCancel(r.Context())
	service := s.connectService(r)
	if tell {
		if _, err := s.connectRelay(ctx, service, e, "unlink", nil); err != nil {
			s.logf("unlinking %s: telling it: %v", e.Name, err)
		}
	}
	if err := s.Store.DeleteEnvironment(ctx, e.ID); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	s.closeEnvironment(ctx, e.ID)
	if e.ConnectClientJKT != "" {
		s.connectRevokeEverywhere(ctx, service, e.OwnerID, connectproto.Device{ID: "machine_" + e.ID, JKT: e.ConnectClientJKT})
	}
	s.logf("the computer %s was unlinked from AgentBox Connect", e.Name)
	return nil
}

// connectRevokeEverywhere tells each of the user's computers whose tunnel
// this replica holds to end the sessions of the key d.
func (s *Server) connectRevokeEverywhere(ctx context.Context, service, userID string, d connectproto.Device) {
	envs, err := s.Store.Environments(ctx, userID)
	if err != nil {
		s.logf("signing %s out of the computers: %v", d.ID, err)
		return
	}
	for _, e := range envs {
		if e.ConnectKey == "" || s.heldEnvironment(e.ID) == nil {
			continue
		}
		go func() {
			if _, err := s.connectRelay(context.WithoutCancel(ctx), service, e, "revoke", &d); err != nil {
				s.logf("signing %s out of %s: %v", d.ID, e.Name, err)
			}
		}()
	}
}

func (s *Server) connectUnlinkMachine(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if s.forwardMachine(w, r, id) {
		return nil
	}
	u, _, err := s.connectDevice(r)
	if err != nil {
		return err
	}
	e, err := s.connectMachineOf(r.Context(), u.ID, id)
	if err != nil {
		return err
	}
	if err := s.connectUnlink(r, e, true); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) connectRevokeDevice(w http.ResponseWriter, r *http.Request) error {
	u, _, err := s.connectDevice(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	all, err := s.Store.Sessions(ctx, u.ID, time.Now())
	if err != nil {
		return err
	}
	var found *Session
	for i := range all {
		if all[i].ID == r.PathValue("id") {
			found = &all[i]
		}
	}
	if found == nil {
		return cxErr(http.StatusNotFound, "not_found", "That device isn't signed in to this account.")
	}
	if err := s.Store.DeleteSessionByID(ctx, u.ID, found.ID); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if found.JKT != "" {
		s.connectRevokeEverywhere(ctx, s.connectService(r), u.ID, connectproto.Device{ID: found.ID, JKT: found.JKT})
	}
	s.logf("%s signed out %s", cmpOr(u.Email, u.ID), cmpOr(found.Label, found.ID))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---------------------------------------------------------------- linking a computer

func (s *Server) connectLinkStart(w http.ResponseWriter, r *http.Request) error {
	b, err := readForm(r)
	if err != nil {
		return err
	}
	name := cleanLabel(b["name"], 64)
	if pub, err := b64url.DecodeString(b["publicKey"]); err != nil || len(pub) != ed25519.PublicKeySize {
		return cxErr(http.StatusBadRequest, "invalid_request", "publicKey must be the computer's Ed25519 public key, base64url.")
	}
	if !connectChallenge.MatchString(b["codeChallenge"]) {
		return cxErr(http.StatusBadRequest, "invalid_request", "codeChallenge must be an S256 PKCE challenge.")
	}
	ctx := r.Context()
	if n, err := s.Store.CountEphemeral(ctx, ephConnectLink, "", time.Now()); err != nil {
		return err
	} else if n >= 1000 {
		return cxErr(http.StatusTooManyRequests, "busy", "Too many computers are linking right now: try again in a few minutes.")
	}
	id := newToken("")
	expires := time.Now().Add(connectLinkTTL)
	l := connectLink{Challenge: b["codeChallenge"], Name: cmpOr(name, "Computer"), PublicKey: b["publicKey"],
		Version: cleanLabel(b["version"], 64), Status: "pending", Expires: expires}
	code, err := s.putNewCode(ctx, ephConnectUserCode, "", func(string) any { return id }, expires, newCode)
	if err != nil {
		return err
	}
	l.UserCode = code
	if err := s.putEphemeral(ctx, ephConnectLink, id, "", l, expires); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"linkId":          id,
		"userCode":        code,
		"verificationUri": s.connectService(r) + "/link?code=" + url.QueryEscape(code),
		"interval":        3,
		"expiresIn":       int(connectLinkTTL / time.Second),
	})
}

func (s *Server) connectLinkToken(w http.ResponseWriter, r *http.Request) error {
	b, err := readForm(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	gone := cxErr(http.StatusBadRequest, "expired_token", "That link request is gone: sign in again.")
	got, err := getEphemeral[connectLink](ctx, s.Store, ephConnectLink, b["linkId"], false)
	if errors.Is(err, ErrNotFound) || b["linkId"] == "" {
		return gone
	} else if err != nil {
		return err
	}
	l := got.v
	if b["codeVerifier"] == "" || subtle.ConstantTimeCompare([]byte(connectproto.Challenge(b["codeVerifier"])), []byte(l.Challenge)) != 1 {
		return cxErr(http.StatusBadRequest, "invalid_grant", "That isn't the computer that asked.")
	}
	switch l.Status {
	case "denied":
		return cxErr(http.StatusBadRequest, "access_denied", "Linking this computer was denied.")
	case "pending":
		return cxErr(http.StatusBadRequest, "authorization_pending", "Waiting for the code to be approved.")
	}
	// Collected once: the token leaves the database with it.
	if _, err := s.Store.TakeEphemeral(ctx, ephConnectLink, b["linkId"], time.Now()); err != nil {
		return gone
	}
	_, _ = s.Store.TakeEphemeral(ctx, ephConnectUserCode, l.UserCode, time.Now())
	e, err := s.Store.Environment(ctx, l.EnvID)
	if err != nil {
		return cxErr(http.StatusBadRequest, "expired_token", "That computer was unlinked again before it finished linking.")
	}
	u, err := s.Store.UserByID(ctx, l.UserID)
	if err != nil {
		return gone
	}
	key, err := s.connectKey(ctx)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"machine":     s.connectMachineJSON(r, e),
		"account":     connectAccount(u),
		"tunnelToken": l.Token,
		"serviceKey":  connectproto.PublicKey(key),
		"service":     s.connectService(r),
		"transport":   hubapi.ConnectTransportHub,
		"hub":         s.baseURL(r),
	})
}

// connectLinkFor is the link waiting with the user code in the request.
func (s *Server) connectLinkFor(ctx context.Context, code string) (string, ephemeral[connectLink], error) {
	idRec, err := getEphemeral[string](ctx, s.Store, ephConnectUserCode, normalizeCode(code), false)
	if err != nil {
		return "", ephemeral[connectLink]{}, err
	}
	l, err := getEphemeral[connectLink](ctx, s.Store, ephConnectLink, idRec.v, false)
	return idRec.v, l, err
}

func (s *Server) connectLinkPage(w http.ResponseWriter, r *http.Request) {
	u, _, err := s.authenticate(r)
	if err != nil {
		s.connectSignIn(w, r)
		return
	}
	d := connectPageData{Page: "link", User: cmpOr(u.Email, u.Name), Code: normalizeCode(r.URL.Query().Get("code"))}
	if d.Code != "" {
		if _, l, err := s.connectLinkFor(r.Context(), d.Code); err == nil && l.v.Status == "pending" {
			d.Device = l.v.Name
		} else {
			d.Error = "No computer is waiting with that code: it may have expired. Sign in on the computer again for a new one."
		}
	}
	s.connectPage(w, r, http.StatusOK, d)
}

func (s *Server) connectLinkDecide(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		s.connectPage(w, r, status, connectPageData{Page: "error", Error: msg})
	}
	u, err := s.browserPost(r)
	if err != nil {
		fail(http.StatusForbidden, err.Error())
		return
	}
	if err := r.ParseForm(); err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	id, l, err := s.connectLinkFor(ctx, r.PostForm.Get("code"))
	if err != nil || l.v.Status != "pending" {
		fail(http.StatusNotFound, "No computer is waiting with that code: it may have expired. Sign in on the computer again for a new one.")
		return
	}
	next := l.v
	if r.PostForm.Get("decision") != "allow" {
		next.Status = "denied"
		if err := swapEphemeral(ctx, s.Store, ephConnectLink, id, l, next); err != nil {
			fail(http.StatusConflict, "That computer's request changed meanwhile: try again.")
			return
		}
		s.connectPage(w, r, http.StatusOK, connectPageData{Page: "linked", Device: next.Name, Denied: true})
		return
	}
	e, token, err := s.connectEnvironment(ctx, u, next)
	if err != nil {
		fail(http.StatusInternalServerError, err.Error())
		return
	}
	next.Status, next.UserID, next.EnvID, next.Token = "approved", u.ID, e.ID, token
	if err := swapEphemeral(ctx, s.Store, ephConnectLink, id, l, next); err != nil {
		fail(http.StatusConflict, "That computer's request changed meanwhile: try again.")
		return
	}
	s.logf("%s linked the computer %s through AgentBox Connect", cmpOr(u.Email, u.ID), e.Name)
	s.connectPage(w, r, http.StatusOK, connectPageData{Page: "linked", Device: e.Name})
}

// connectEnvironment is the environment of the computer l asks to link, with
// a new token: the user's one with the same key when it linked before, which
// keeps its id and address, or a new one.
func (s *Server) connectEnvironment(ctx context.Context, u User, l connectLink) (Environment, string, error) {
	envs, err := s.Store.Environments(ctx, u.ID)
	if err != nil {
		return Environment{}, "", err
	}
	for _, e := range envs {
		if e.ConnectKey == l.PublicKey {
			token := newToken(environmentPrefix)
			if err := s.Store.SetEnvironmentToken(ctx, e.ID, hashToken(token)); err != nil {
				return Environment{}, "", err
			}
			s.closeEnvironment(ctx, e.ID)
			return e, token, nil
		}
	}
	return s.addEnvironmentWith(ctx, u, environmentName(l.Name, l.Name), true, l.PublicKey)
}

// ---------------------------------------------------------------- the computer's own calls

// connectComputer is the linked computer a request comes from: a fresh,
// single-use signature by its key over this request.
func (s *Server) connectComputer(r *http.Request) (Environment, error) {
	scheme, compact, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	unauth := func(msg string) error { return cxErr(http.StatusUnauthorized, "invalid_token", msg) }
	if scheme != "AgentBox-Machine" || compact == "" {
		return Environment{}, unauth("This needs a linked computer.")
	}
	var claimed struct {
		Iss string `json:"iss"`
	}
	if parts := strings.Split(compact, "."); len(parts) == 3 {
		if p, err := b64url.DecodeString(parts[1]); err == nil {
			_ = json.Unmarshal(p, &claimed)
		}
	}
	unlinked := cxErr(http.StatusNotFound, "unlinked", "This computer is no longer linked to an account on this hub.")
	if !connectMachineID.MatchString(claimed.Iss) {
		return Environment{}, unlinked
	}
	e, err := s.Store.Environment(r.Context(), claimed.Iss)
	if errors.Is(err, ErrNotFound) || err == nil && e.ConnectKey == "" {
		return Environment{}, unlinked
	} else if err != nil {
		return Environment{}, err
	}
	var p struct {
		Aud string `json:"aud"`
		Htm string `json:"htm"`
		Htu string `json:"htu"`
		Iat int64  `json:"iat"`
		JTI string `json:"jti"`
	}
	if err := connectproto.Verify(compact, connectproto.TypMachineAuth, e.ConnectKey, &p); err != nil {
		return Environment{}, unauth("That isn't this computer's signature.")
	}
	service := s.connectService(r)
	skew := int64(connectproto.ClockSkew / time.Second)
	switch d := time.Now().Unix() - p.Iat; {
	case p.Aud != service || p.Htm != r.Method || p.Htu != s.baseURL(r)+r.URL.Path:
		return Environment{}, unauth("That signature is for another request.")
	case d > skew || d < -skew:
		return Environment{}, unauth("That signature is too old, or this computer's clock is wrong.")
	case len(p.JTI) < 8 || len(p.JTI) > 128:
		return Environment{}, unauth("That signature needs a jti.")
	}
	seen := &connectSeen{ctx: r.Context(), s: s}
	if !seen.Use("machine:"+e.ID+":"+p.JTI, time.Unix(p.Iat, 0).Add(2*connectproto.ClockSkew)) {
		if seen.err != nil {
			return Environment{}, seen.err
		}
		return Environment{}, unauth("That signature was used already.")
	}
	return e, nil
}

func (s *Server) connectHeartbeat(w http.ResponseWriter, r *http.Request) error {
	e, err := s.connectComputer(r)
	if err != nil {
		return err
	}
	b, err := readForm(r)
	if err != nil {
		return err
	}
	if v := cleanLabel(b["version"], 64); v != "" {
		e.Version = v
	}
	if s.heldEnvironment(e.ID) == nil {
		_ = s.Store.SeenEnvironment(r.Context(), e.ID, time.Now(), e.Version, e.Hostname)
	}
	var account any
	if u, err := s.Store.UserByID(r.Context(), e.OwnerID); err == nil {
		account = connectAccount(u)
	}
	return writeJSON(w, http.StatusOK, map[string]any{"machine": s.connectMachineJSON(r, e), "account": account})
}

func (s *Server) connectTunnelToken(w http.ResponseWriter, r *http.Request) error {
	e, err := s.connectComputer(r)
	if err != nil {
		return err
	}
	// Only its hash is kept: the computer gets a new one, and the tunnel it
	// has up, if any, ends to dial again with it.
	token := newToken(environmentPrefix)
	if err := s.Store.SetEnvironmentToken(r.Context(), e.ID, hashToken(token)); err != nil {
		return err
	}
	s.closeEnvironment(r.Context(), e.ID)
	return writeJSON(w, http.StatusOK, map[string]any{"tunnelToken": token, "hostname": ""})
}

func (s *Server) connectUnlinkSelf(w http.ResponseWriter, r *http.Request) error {
	e, err := s.connectComputer(r)
	if err != nil {
		return err
	}
	if err := s.connectUnlink(r, e, false); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) connectPeers(w http.ResponseWriter, r *http.Request) error {
	e, err := s.connectComputer(r)
	if err != nil {
		return err
	}
	machines, err := s.connectMachinesOf(r, e.OwnerID, e.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"machines": machines})
}

func (s *Server) connectPeerBootstrap(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if s.forwardMachine(w, r, id) {
		return nil
	}
	self, err := s.connectComputer(r)
	if err != nil {
		return err
	}
	proof, err := s.connectDPoP(r, "")
	if err != nil {
		return err
	}
	if id == self.ID {
		return cxErr(http.StatusBadRequest, "invalid_request", "A computer has no need to reach itself.")
	}
	peer, err := s.connectMachineOf(r.Context(), self.OwnerID, id)
	if err != nil {
		return err
	}
	if self.ConnectClientJKT != proof.JKT {
		_ = s.Store.SetEnvironmentClientJKT(r.Context(), self.ID, proof.JKT)
	}
	return s.connectMint(w, r, peer, connectproto.Device{ID: "machine_" + self.ID, Name: self.Name, JKT: proof.JKT})
}

// ---------------------------------------------------------------- devices reaching a computer

// connectMachineProxy passes a device's request on to the computer, over
// its tunnel. The computer checks it, as it does what comes over Connect's
// Cloudflare Tunnel: its phone session's token, or a credential's DPoP
// proof. The hub's own credentials stay here.
func (s *Server) connectMachineProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !connectMachineID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	if s.forwardMachine(w, r, id) {
		return
	}
	e, err := s.Store.Environment(r.Context(), id)
	if err != nil || e.ConnectKey == "" {
		http.NotFound(w, r)
		return
	}
	t := s.heldEnvironment(id)
	if t == nil {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": e.Name + " can't be reached: is it on, with AgentBox running?"})
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", "environment", "environment"
			pr.Out.URL.Path = "/" + pr.In.PathValue("path")
			pr.Out.URL.RawPath = ""
			keepPhoneCookie(pr.Out)
			pr.Out.Header.Del(hubapi.HeaderPeer)
			pr.Out.Header.Del(hubapi.HeaderPeerName)
			pr.Out.Header.Del(hubapi.HeaderMCPPairing)
			pr.Out.Header.Set("X-Forwarded-For", s.clientIP(pr.In))
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			pr.Out.Header.Set("X-Forwarded-Prefix", hubapi.ConnectMachinePath(id))
			proto := "http"
			if secure(pr.In) {
				proto = "https"
			}
			pr.Out.Header.Set("X-Forwarded-Proto", proto)
		},
		Transport: sessionTransport(t.session),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			_ = writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("%s didn't answer: %v", e.Name, err)})
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	s.serveHeld(&t.heldTunnel, proxy, w, r)
}

// phoneCookie is the computer's own: the session a browser got from it.
const phoneCookie = "agentbox_phone"

// keepPhoneCookie drops every cookie but the computer's own: the hub's
// session, above all, isn't the computer's to see.
func keepPhoneCookie(r *http.Request) {
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name == phoneCookie {
			r.AddCookie(c)
		}
	}
}
