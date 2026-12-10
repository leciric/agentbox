package hub

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"agentbox/hubapi"
)

// The phone app signs in to an account here and reaches the account's
// machines through the hub (hubapi/phone.go), instead of pairing with each
// on the local network with a QR code that works once, for ten minutes.
//
// The app opens hubapi.PathPhonePage in an in-app browser with a PKCE
// challenge and a redirect to agentbox://. The page signs the browser in
// however this hub signs browsers in (Microsoft, a password, or approval from
// a device already signed in), asks whether to let the phone in, and sends
// the browser to the redirect with a one-time code, which the app trades at
// hubapi.PathPhoneToken, with the verifier, for a session of its own.
//
// That session is a phone's (Session.Phone), as is every session of an
// account made PhoneOnly, the demo account App Review signs in with: it lists
// the account's machines and reaches them under hubapi.PhoneAPI, and every
// other route of the hub refuses it (authenticate). Under PhoneAPI the
// machine's daemon is told which phone asks, and holds it to a phone's
// scopes: the hub decides who reaches a machine, the machine what they may do
// there, as for a phone on the local network.

// ephPhoneCode is a phone's sign-in code, by the code's hash, tagged with the
// user it signs in.
const ephPhoneCode = "phone_code"

// phoneCode is what a phone's sign-in code stands for until the app trades it.
type phoneCode struct {
	UserID      string    `json:"userID"`
	Challenge   string    `json:"challenge"`
	RedirectURI string    `json:"redirectURI"`
	Label       string    `json:"label"`
	Expires     time.Time `json:"expires"`
}

// phoneRequest is what the app opens PathPhonePage with, carried through the
// page's sign-in and its form.
type phoneRequest struct {
	RedirectURI string
	State       string
	Challenge   string
	Label       string
}

var pkceChallenge = regexp.MustCompile(`^[A-Za-z0-9_-]{43,128}$`)

// phoneRequestOf reads the request the app made of the page, or says why it
// can't go on.
func phoneRequestOf(v url.Values) (phoneRequest, error) {
	p := phoneRequest{
		RedirectURI: v.Get("redirect_uri"),
		State:       v.Get("state"),
		Challenge:   v.Get("code_challenge"),
		Label:       strings.TrimSpace(v.Get("label")),
	}
	if !phoneRedirectOK(p.RedirectURI) {
		return p, errors.New("the app didn't say where to send you back to: open this from the AgentBox phone app")
	}
	if !pkceChallenge.MatchString(p.Challenge) || cmpOr(v.Get("code_challenge_method"), "S256") != "S256" {
		return p, errors.New("the app's sign-in request is incomplete: update the AgentBox phone app, and try again")
	}
	if len(p.State) > 200 {
		return p, errors.New("the app's sign-in request is too long")
	}
	if r := []rune(p.Label); len(r) > 60 {
		p.Label = string(r[:60])
	}
	return p, nil
}

// phoneRedirectOK says the hub may send a phone's sign-in code to uri: the
// app's scheme, Expo Go's in development, or a loopback address (the app's
// web build, in development). Without the verifier, which never leaves the
// app, the code is worth nothing to whoever else gets it.
func phoneRedirectOK(uri string) bool {
	u, err := url.Parse(uri)
	if err != nil || u.Fragment != "" {
		return false
	}
	switch u.Scheme {
	case hubapi.PhoneRedirectScheme, "exp", "exps":
		return true
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return false
}

// query is the page's own URL for the request: where a sign-in comes back to.
func (p phoneRequest) query() string {
	q := url.Values{"redirect_uri": {p.RedirectURI}, "code_challenge": {p.Challenge}, "code_challenge_method": {"S256"}}
	if p.State != "" {
		q.Set("state", p.State)
	}
	if p.Label != "" {
		q.Set("label", p.Label)
	}
	return hubapi.PathPhonePage + "?" + q.Encode()
}

// back is the redirect with q added to what it already had.
func (p phoneRequest) back(q url.Values) string {
	u, _ := url.Parse(p.RedirectURI)
	have := u.Query()
	for k, v := range q {
		have[k] = v
	}
	if p.State != "" {
		have.Set("state", p.State)
	}
	u.RawQuery = have.Encode()
	return u.String()
}

// phoneLabel is what the hub lists a phone's session as.
func phoneLabel(device string) string {
	return phoneLabelPrefix + cmpOr(device, "a phone")
}

const phoneLabelPrefix = "AgentBox phone app on "

// phoneOK marks a route a phone's session may use (authenticate).
type phoneOKKey struct{}

func phoneOK(fn func(http.ResponseWriter, *http.Request) error) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		return fn(w, r.WithContext(context.WithValue(r.Context(), phoneOKKey{}, true)))
	}
}

// isPhone says a session is a phone's: the app's, or any of an account that
// is only a phone's.
func isPhone(u User, sess Session) bool { return sess.Phone || u.PhoneOnly }

var errPhone = httpError{http.StatusForbidden, "a phone signed in to the hub reaches its account's machines, and nothing else of the hub's"}

// phoneRoutes are the phone's sign-in, and how it reaches a machine.
func (s *Server) phoneRoutes(mux *http.ServeMux, h func(string, func(http.ResponseWriter, *http.Request) error)) {
	mux.HandleFunc("GET "+hubapi.PathPhonePage, s.phonePage)
	mux.HandleFunc("POST "+hubapi.PathPhoneAllow, s.phoneAllow)
	h(http.MethodPost+" "+hubapi.PathPhoneToken, s.phoneToken)
	h(hubapi.PhoneAPI("{id}")+"/{path...}", phoneOK(s.phoneProxy))
}

// phonePage asks the signed-in browser whether to let the phone in, or signs
// it in first.
func (s *Server) phonePage(w http.ResponseWriter, r *http.Request) {
	r = r.WithContext(context.WithValue(r.Context(), phoneOKKey{}, true))
	d := s.pageData(r, "phone")
	p, err := phoneRequestOf(r.URL.Query())
	if err != nil {
		d.PhoneError = err.Error()
		s.renderPage(w, http.StatusBadRequest, d)
		return
	}
	d.Next = p.query()
	d.PhoneLabel = cmpOr(p.Label, "your phone")
	d.Phone = p
	if d.SignedIn {
		if u, _, err := s.authenticate(r); err == nil {
			envs, err := s.Store.Environments(r.Context(), u.ID)
			if err == nil {
				for _, e := range envs {
					d.PhoneMachines = append(d.PhoneMachines, e.Name)
				}
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	s.renderPage(w, http.StatusOK, d)
}

// phoneAllow is the page's form: it sends the browser back to the app with a
// code, or with access_denied.
func (s *Server) phoneAllow(w http.ResponseWriter, r *http.Request) {
	r = r.WithContext(context.WithValue(r.Context(), phoneOKKey{}, true))
	fail := func(status int, msg string) {
		d := s.pageData(r, "phone")
		d.PhoneError = msg
		s.renderPage(w, status, d)
	}
	// A form only this hub's page posts: another site can't let a phone in.
	if !sameOrigin(r) || r.Header.Get("Origin") == "" {
		fail(http.StatusForbidden, errOrigin.msg)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	p, err := phoneRequestOf(r.PostForm)
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	u, _, err := s.authenticate(r)
	if err != nil {
		http.Redirect(w, r, p.query(), http.StatusSeeOther)
		return
	}
	if r.PostForm.Get("decision") != "allow" {
		http.Redirect(w, r, p.back(url.Values{"error": {"access_denied"}}), http.StatusSeeOther)
		return
	}
	n, err := s.Store.CountEphemeral(r.Context(), ephPhoneCode, u.ID, time.Now())
	if err == nil && n >= 20 {
		err = errors.New("too many sign-ins waiting for the app: try again in a few minutes")
	}
	code := newToken("")
	if err == nil {
		v := phoneCode{UserID: u.ID, Challenge: p.Challenge, RedirectURI: p.RedirectURI, Label: p.Label, Expires: time.Now().Add(hubapi.PhoneCodeLifetime)}
		err = s.putEphemeral(r.Context(), ephPhoneCode, hashToken(code), u.ID, v, v.Expires)
	}
	if err != nil {
		s.logf("letting a phone in: %v", err)
		fail(http.StatusServiceUnavailable, "The hub can't let the phone in right now: try again in a moment.")
		return
	}
	s.logf("%s let a phone in (%s) from %s", cmpOr(u.Email, u.ID), cmpOr(p.Label, "unnamed"), clientIP(r))
	http.Redirect(w, r, p.back(url.Values{"code": {code}}), http.StatusSeeOther)
}

// phoneToken trades a sign-in code, once, for the phone's session.
func (s *Server) phoneToken(w http.ResponseWriter, r *http.Request) error {
	ip := clientIP(r)
	if s.tooManyFailures(ip, false) {
		return httpError{http.StatusTooManyRequests, "too many failed sign-ins from this address: try again in a few minutes"}
	}
	var req hubapi.HubPhoneTokenRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	bad := httpError{http.StatusBadRequest, "this sign-in expired or was used already: sign in again"}
	if req.Code == "" || req.Verifier == "" {
		return bad
	}
	got, err := getEphemeral[phoneCode](r.Context(), s.Store, ephPhoneCode, hashToken(req.Code), true)
	if errors.Is(err, ErrNotFound) {
		s.tooManyFailures(ip, true)
		return bad
	}
	if err != nil {
		return err
	}
	c := got.v
	sum := sha256.Sum256([]byte(req.Verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if time.Now().After(c.Expires) || req.RedirectURI != c.RedirectURI || subtle.ConstantTimeCompare([]byte(challenge), []byte(c.Challenge)) != 1 {
		s.tooManyFailures(ip, true)
		return bad
	}
	u, err := s.Store.UserByID(r.Context(), c.UserID)
	if err != nil {
		return bad
	}
	token := newToken(sessionPrefix)
	now := time.Now()
	sess := Session{ID: newID("dev_"), TokenHash: hashToken(token), UserID: u.ID, Label: phoneLabel(c.Label), CreatedAt: now, ExpiresAt: now.Add(sessionLifetime), LastSeenAt: now, Phone: true}
	if err := s.Store.CreateSession(r.Context(), sess); err != nil {
		return err
	}
	s.logf("%s signed in a phone (%s) from %s", cmpOr(u.Email, u.ID), sess.Label, ip)
	return writeJSON(w, http.StatusOK, hubapi.HubSession{Token: token, User: toAPIUser(u), ExpiresAt: sess.ExpiresAt})
}

// phoneKey carries, on a request phoneProxy passes through, the phone that
// asked.
type phoneKey struct{}

type phoneCaller struct {
	Session string
	Name    string
	Account string
	Addr    string
}

// phoneProxy passes a phone's request to one of its account's environments,
// saying which phone asks (hubapi.HeaderPhone). Only a phone's session
// reaches it: any other is the account's own, which uses EnvironmentAPI.
func (s *Server) phoneProxy(w http.ResponseWriter, r *http.Request) error {
	u, sess, err := s.authenticate(r)
	if err != nil {
		return err
	}
	if !isPhone(u, sess) {
		return httpError{http.StatusForbidden, "only the phone app, signed in to the hub, reaches a machine here"}
	}
	e, err := s.Store.Environment(r.Context(), r.PathValue("id"))
	if err != nil || e.OwnerID != u.ID {
		return httpError{http.StatusNotFound, "no such environment"}
	}
	t := s.heldEnvironment(e.ID)
	if (t == nil || s.draining.Load()) && s.forward(w, r, tunnelEnvironment, e.ID) {
		return nil
	}
	if t == nil {
		return httpError{http.StatusServiceUnavailable, fmt.Sprintf("%s is offline: start AgentBox on it, or wake it up", e.Name)}
	}
	name := strings.TrimPrefix(sess.Label, phoneLabelPrefix)
	caller := phoneCaller{Session: sess.ID, Name: name, Account: cmpOr(u.Email, u.Name), Addr: clientIP(r)}
	r = r.WithContext(context.WithValue(r.Context(), phoneKey{}, caller))
	s.serveHeld(&t.heldTunnel, t.proxy, w, r)
	return nil
}

// rewritePhone sets what the environment is told of a phone's request, and
// strips it from every other: only the hub says a request is a phone's.
func rewritePhone(in *http.Request, out *http.Request) {
	out.Header.Del(hubapi.HeaderPhone)
	out.Header.Del(hubapi.HeaderPhoneName)
	out.Header.Del(hubapi.HeaderPhoneAccount)
	out.Header.Del(hubapi.HeaderPhoneAddr)
	p, ok := in.Context().Value(phoneKey{}).(phoneCaller)
	if !ok {
		return
	}
	out.URL.Path = hubapi.EnvironmentPhonePath + "/" + in.PathValue("path")
	out.URL.RawPath = ""
	out.Header.Set(hubapi.HeaderPhone, p.Session)
	out.Header.Set(hubapi.HeaderPhoneName, p.Name)
	out.Header.Set(hubapi.HeaderPhoneAccount, p.Account)
	out.Header.Set(hubapi.HeaderPhoneAddr, p.Addr)
}

// MakePhoneOnly makes the account with email a phone-only one that owns the
// environment env (its name or ID) and nothing else, for a demo machine whose
// password is handed out: App Review's. It makes the account when there is
// none, sets its password, takes env from whoever owned it, and signs the
// account out everywhere, so a new password ends the sessions of the old.
func MakePhoneOnly(ctx context.Context, store Store, email, env, password string) (User, Environment, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(email, "@") {
		return User{}, Environment{}, fmt.Errorf("%q isn't an email", email)
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, Environment{}, err
	}
	e, err := findEnvironment(ctx, store, env)
	if err != nil {
		return User{}, Environment{}, err
	}
	u, err := store.UserByEmail(ctx, email)
	switch {
	case errors.Is(err, ErrNotFound):
		u = User{ID: newID("usr_"), Email: email, Name: "App Review", CreatedAt: time.Now(), PhoneOnly: true}
		if err := store.CreateUser(ctx, u); err != nil {
			return User{}, Environment{}, err
		}
	case err != nil:
		return User{}, Environment{}, err
	}
	if owner, err := store.Owner(ctx); err == nil && owner.ID == u.ID {
		return User{}, Environment{}, errors.New("that's the hub owner's account: make another one for the demo machine")
	}
	if err := store.SetPhoneOnly(ctx, u.ID, true); err != nil {
		return User{}, Environment{}, err
	}
	if err := store.SetPassword(ctx, u.ID, hash); err != nil {
		return User{}, Environment{}, err
	}
	// Bound to this one machine: any other it owned goes back to the owner.
	envs, err := store.Environments(ctx, u.ID)
	if err != nil {
		return User{}, Environment{}, err
	}
	owner, err := store.Owner(ctx)
	if err != nil {
		return User{}, Environment{}, err
	}
	for _, other := range envs {
		if other.ID != e.ID {
			if err := store.SetEnvironmentOwner(ctx, other.ID, owner.ID); err != nil {
				return User{}, Environment{}, err
			}
		}
	}
	if err := store.SetEnvironmentOwner(ctx, e.ID, u.ID); err != nil {
		return User{}, Environment{}, err
	}
	u.PhoneOnly, u.PasswordHash, e.OwnerID = true, hash, u.ID
	return u, e, store.DeleteSessions(ctx, u.ID)
}

// findEnvironment is the environment with the ID or, failing that, the one
// name: an error when several accounts have one by that name.
func findEnvironment(ctx context.Context, store Store, idOrName string) (Environment, error) {
	if e, err := store.Environment(ctx, idOrName); err == nil {
		return e, nil
	}
	users, err := store.Users(ctx)
	if err != nil {
		return Environment{}, err
	}
	var found []Environment
	for _, u := range users {
		envs, err := store.Environments(ctx, u.ID)
		if err != nil {
			return Environment{}, err
		}
		for _, e := range envs {
			if e.Name == idOrName {
				found = append(found, e)
			}
		}
	}
	switch len(found) {
	case 0:
		return Environment{}, fmt.Errorf("no environment is called %s: connect the demo machine to the hub first (agentbox remote connect)", idOrName)
	case 1:
		return found[0], nil
	}
	return Environment{}, fmt.Errorf("%d environments are called %s: use the ID", len(found), idOrName)
}
