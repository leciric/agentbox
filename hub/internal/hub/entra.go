package hub

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Sign in with Microsoft: OpenID Connect against one Entra ID tenant, with
// the authorization code flow and PKCE. A user's Microsoft account is known
// by its tenant and object ID (EntraLink), which never change, and from then
// on that account signs them in. It gets linked one of two ways: the owner,
// who has no email, signs in another way and links theirs from the Devices
// page; a user the owner added by email (users.go) is linked the first time
// they sign in with Microsoft with that email. The ID token is verified as
// the configured tenant's, so its email is as good as the tenant's directory:
// that tenant is the trust boundary. A guest of the tenant is the exception:
// their email comes from their own directory, or Google, or a one-time code,
// which the tenant never checked, so it never matches; a guest can only be
// linked by hand. Any other tenant's token is refused before any of this
// (verifyIDToken). An account nobody added is refused; none is ever made.

const (
	entraPath         = "/hub/auth/entra"
	entraCallbackPath = entraPath + "/callback"
	entraCookie       = "agentbox_entra_state"
	// How long a browser has to come back from Microsoft.
	entraFlowLifetime = 10 * time.Minute
	// Clock skew allowed on an ID token's times.
	entraSkew = 5 * time.Minute
	// How long a tenant's metadata and keys are kept, and how often, at
	// most, an unknown key makes the hub fetch them again.
	entraCacheFor   = 24 * time.Hour
	entraRefetchMin = time.Minute
)

// entraScope asks for the ID token, with the user's name and email.
const entraScope = "openid profile email"

// DefaultEntraAuthority is Microsoft's global cloud.
const DefaultEntraAuthority = "https://login.microsoftonline.com"

var tenantPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Entra is the hub's app registration in a Microsoft Entra ID tenant.
type Entra struct {
	TenantID     string // the directory (tenant) ID, a GUID
	ClientID     string // the application (client) ID
	ClientSecret string
	// Authority is where the tenant's endpoints are found:
	// DefaultEntraAuthority when empty.
	Authority string
	// HTTP calls Microsoft; http.DefaultClient with a timeout when nil.
	HTTP *http.Client

	mu        sync.Mutex
	meta      *oidcMetadata
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

// NewEntra checks an app registration's settings.
func NewEntra(tenantID, clientID, clientSecret string) (*Entra, error) {
	switch {
	case !tenantPattern.MatchString(tenantID):
		return nil, fmt.Errorf("the Entra tenant %q isn't a directory (tenant) ID: give the GUID on the tenant's overview, not a domain, common or organizations", tenantID)
	case clientID == "":
		return nil, errors.New("an Entra tenant, but no application (client) ID")
	case clientSecret == "":
		return nil, errors.New("an Entra tenant, but no client secret")
	}
	return &Entra{TenantID: strings.ToLower(tenantID), ClientID: clientID, ClientSecret: clientSecret}, nil
}

type oidcMetadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

func (e *Entra) client() *http.Client {
	if e.HTTP != nil {
		return e.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (e *Entra) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	res, err := e.client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", u, res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v)
}

// load fetches the tenant's metadata and signing keys, unless they were
// fetched recently enough: within entraCacheFor, or within entraRefetchMin
// when force asks for them again (a key nobody knew).
func (e *Entra) load(ctx context.Context, force bool) (*oidcMetadata, map[string]*rsa.PublicKey, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	age := time.Since(e.fetchedAt)
	if e.meta != nil && (age < entraRefetchMin || (!force && age < entraCacheFor)) {
		return e.meta, e.keys, nil
	}
	base := strings.TrimRight(cmpOr(e.Authority, DefaultEntraAuthority), "/")
	var meta oidcMetadata
	if err := e.getJSON(ctx, base+"/"+e.TenantID+"/v2.0/.well-known/openid-configuration", &meta); err != nil {
		return nil, nil, fmt.Errorf("reading the tenant's OpenID configuration: %w", err)
	}
	if meta.Issuer == "" || meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" || meta.JWKSURI == "" {
		return nil, nil, errors.New("the tenant's OpenID configuration is missing an endpoint")
	}
	if strings.Contains(meta.Issuer, "{") || !strings.Contains(strings.ToLower(meta.Issuer), e.TenantID) {
		return nil, nil, fmt.Errorf("the tenant's issuer %q isn't the tenant's own", meta.Issuer)
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Use string `json:"use"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := e.getJSON(ctx, meta.JWKSURI, &set); err != nil {
		return nil, nil, fmt.Errorf("reading the tenant's signing keys: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || (k.Use != "" && k.Use != "sig") || k.Kid == "" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		ex, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(ex) == 0 || len(ex) > 4 {
			continue
		}
		exp := 0
		for _, b := range ex {
			exp = exp<<8 | int(b)
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exp}
	}
	e.meta, e.keys, e.fetchedAt = &meta, keys, time.Now()
	return e.meta, e.keys, nil
}

// entraClaims are the ID token's claims the hub reads.
type entraClaims struct {
	Issuer            string   `json:"iss"`
	Audience          audience `json:"aud"`
	TenantID          string   `json:"tid"`
	ObjectID          string   `json:"oid"`
	Nonce             string   `json:"nonce"`
	Expires           int64    `json:"exp"`
	NotBefore         int64    `json:"nbf"`
	IssuedAt          int64    `json:"iat"`
	Name              string   `json:"name"`
	PreferredUsername string   `json:"preferred_username"`
	Email             string   `json:"email"`
	// IdentityProvider is who authenticated the user: absent, or the tenant
	// itself, for the tenant's own accounts; another tenant, live.com,
	// google.com or mail (a one-time code) for a guest.
	IdentityProvider string `json:"idp"`
}

// guest is whether the user is a guest of the tenant (B2B), authenticated
// by another directory or identity provider rather than by the tenant.
func (c entraClaims) guest() bool {
	return c.IdentityProvider != "" && c.IdentityProvider != c.Issuer && !strings.Contains(strings.ToLower(c.IdentityProvider), c.TenantID)
}

// audience is aud, a string or a list of them.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	*a = many
	return nil
}

// verifyIDToken checks an ID token's signature against the tenant's keys,
// and that it was issued by the tenant, for this app and this sign-in.
func (e *Entra) verifyIDToken(ctx context.Context, token, nonce string, now time.Time) (entraClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return entraClaims{}, errors.New("the ID token isn't a JWT")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodeSegment(parts[0], &header); err != nil {
		return entraClaims{}, fmt.Errorf("the ID token's header: %w", err)
	}
	if header.Alg != "RS256" {
		return entraClaims{}, fmt.Errorf("the ID token is signed with %q, not RS256", header.Alg)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return entraClaims{}, errors.New("the ID token's signature isn't base64url")
	}
	meta, keys, err := e.load(ctx, false)
	if err != nil {
		return entraClaims{}, err
	}
	key := keys[header.Kid]
	if key == nil { // Microsoft rolls its keys over: read them again
		if meta, keys, err = e.load(ctx, true); err != nil {
			return entraClaims{}, err
		}
		if key = keys[header.Kid]; key == nil {
			return entraClaims{}, errors.New("the ID token is signed with a key the tenant doesn't publish")
		}
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
		return entraClaims{}, errors.New("the ID token's signature is wrong")
	}
	var c entraClaims
	if err := decodeSegment(parts[1], &c); err != nil {
		return entraClaims{}, fmt.Errorf("the ID token's claims: %w", err)
	}
	switch {
	case c.Issuer != meta.Issuer:
		return entraClaims{}, fmt.Errorf("the ID token was issued by %q, not the tenant", c.Issuer)
	case !strings.EqualFold(c.TenantID, e.TenantID):
		return entraClaims{}, errors.New("the ID token is from another tenant")
	case len(c.Audience) != 1 || c.Audience[0] != e.ClientID:
		return entraClaims{}, errors.New("the ID token is for another app")
	case c.Expires == 0 || !now.Before(time.Unix(c.Expires, 0).Add(entraSkew)):
		return entraClaims{}, errors.New("the ID token expired")
	case c.NotBefore != 0 && now.Add(entraSkew).Before(time.Unix(c.NotBefore, 0)):
		return entraClaims{}, errors.New("the ID token isn't valid yet")
	case c.Nonce == "" || c.Nonce != nonce:
		return entraClaims{}, errors.New("the ID token is from another sign-in")
	case c.ObjectID == "":
		return entraClaims{}, errors.New("the ID token has no object ID")
	}
	c.TenantID, c.ObjectID = strings.ToLower(c.TenantID), strings.ToLower(c.ObjectID)
	return c, nil
}

func decodeSegment(seg string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// exchange trades an authorization code for the ID token.
func (e *Entra) exchange(ctx context.Context, code, verifier, redirectURI string) (string, error) {
	meta, _, err := e.load(ctx, false)
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {e.ClientID},
		"client_secret": {e.ClientSecret},
		"code_verifier": {verifier},
		"scope":         {entraScope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := e.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("reaching Microsoft: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		IDToken     string `json:"id_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("reading the token endpoint's answer (%s): %w", res.Status, err)
	}
	if res.StatusCode != http.StatusOK || out.IDToken == "" {
		return "", fmt.Errorf("the token endpoint refused the sign-in: %s", cmpOr(firstLine(out.Description), cmpOr(out.Error, res.Status)))
	}
	return out.IDToken, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

// entraFlow is a sign-in waiting for the browser to come back from
// Microsoft, kept in the hub's memory by its state, which the browser holds
// in a cookie: what the browser brings back can't change who it links.
type entraFlow struct {
	link     bool   // link the account to userID, rather than sign in
	userID   string // link: who
	session  string // link: the hash of the session that asked
	verifier string // PKCE
	nonce    string
	next     string // sign-in: where to go after
	label    string // sign-in: the device's name
	expires  time.Time
}

func (s *Server) entraRoutes(mux *http.ServeMux) {
	if s.Entra == nil {
		return
	}
	mux.HandleFunc("GET "+entraPath+"/login", s.entraLogin)
	mux.HandleFunc("POST "+entraPath+"/link", s.entraLink)
	mux.HandleFunc("POST "+entraPath+"/unlink", s.entraUnlink)
	mux.HandleFunc("GET "+entraCallbackPath, s.entraCallback)
}

// entraLogin sends a browser to Microsoft to sign in.
func (s *Server) entraLogin(w http.ResponseWriter, r *http.Request) {
	next := r.URL.Query().Get("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		next = "/hub/"
	}
	label := strings.TrimSpace(r.URL.Query().Get("label"))
	if len(label) > 100 {
		label = label[:100]
	}
	s.entraStart(w, r, entraFlow{next: next, label: cmpOr(label, "Browser")})
}

// entraLink sends the signed-in user to Microsoft to link their account. It's
// a form the hub's page posts, so another site can't start it.
func (s *Server) entraLink(w http.ResponseWriter, r *http.Request) {
	u, sess, err := s.authenticate(r)
	if err == nil && r.Header.Get("Origin") == "" {
		err = errOrigin
	}
	if err != nil {
		s.entraPage(w, r, http.StatusForbidden, err.Error())
		return
	}
	s.entraStart(w, r, entraFlow{link: true, userID: u.ID, session: sess.TokenHash, next: "/hub/devices"})
}

func (s *Server) entraUnlink(w http.ResponseWriter, r *http.Request) {
	u, _, err := s.authenticate(r)
	if err == nil && r.Header.Get("Origin") == "" {
		err = errOrigin
	}
	if err != nil {
		_ = writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.UnlinkEntra(r.Context(), u.ID); err != nil && !errors.Is(err, ErrNotFound) {
		_ = writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.logf("%s unlinked their Microsoft account", cmpOr(u.Email, u.ID))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) entraStart(w http.ResponseWriter, r *http.Request, f entraFlow) {
	meta, _, err := s.Entra.load(r.Context(), false)
	if err != nil {
		s.logf("sign in with Microsoft: %v", err)
		s.entraPage(w, r, http.StatusBadGateway, "The hub can't reach Microsoft right now: try again in a moment, or sign in another way.")
		return
	}
	state := newToken("")
	f.verifier, f.nonce, f.expires = newToken(""), newToken(""), time.Now().Add(entraFlowLifetime)
	s.mu.Lock()
	if s.entraFlows == nil {
		s.entraFlows = map[string]entraFlow{}
	}
	now := time.Now()
	for k, old := range s.entraFlows {
		if now.After(old.expires) {
			delete(s.entraFlows, k)
		}
	}
	if len(s.entraFlows) >= 1000 { // nobody fills the hub's memory with them
		s.mu.Unlock()
		s.entraPage(w, r, http.StatusTooManyRequests, "Too many sign-ins at once: try again in a few minutes.")
		return
	}
	s.entraFlows[state] = f
	s.mu.Unlock()
	// Lax: the browser comes back to the callback by a top-level GET.
	http.SetCookie(w, &http.Cookie{
		Name: entraCookie, Value: state, Path: entraPath, MaxAge: int(entraFlowLifetime / time.Second),
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode,
	})
	challenge := sha256.Sum256([]byte(f.verifier))
	q := url.Values{
		"client_id":             {s.Entra.ClientID},
		"response_type":         {"code"},
		"response_mode":         {"query"},
		"redirect_uri":          {s.baseURL(r) + entraCallbackPath},
		"scope":                 {entraScope},
		"state":                 {state},
		"nonce":                 {f.nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	if f.link {
		q.Set("prompt", "select_account")
	}
	sep := "?"
	if strings.Contains(meta.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	http.Redirect(w, r, meta.AuthorizationEndpoint+sep+q.Encode(), http.StatusSeeOther)
}

func (s *Server) entraCallback(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: entraCookie, Value: "", Path: entraPath, MaxAge: -1, HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
	q := r.URL.Query()
	state := q.Get("state")
	c, err := r.Cookie(entraCookie)
	if state == "" || err != nil || c.Value != state {
		s.entraPage(w, r, http.StatusBadRequest, "This sign-in didn't start in this browser, or it took too long: start it again.")
		return
	}
	s.mu.Lock()
	f, ok := s.entraFlows[state]
	delete(s.entraFlows, state)
	s.mu.Unlock()
	if !ok || time.Now().After(f.expires) {
		s.entraPage(w, r, http.StatusBadRequest, "This sign-in took too long, or the hub restarted: start it again.")
		return
	}
	if e := q.Get("error"); e != "" {
		msg := "Microsoft didn't sign you in"
		if d := firstLine(q.Get("error_description")); d != "" {
			msg += ": " + d
		}
		s.entraPage(w, r, http.StatusUnauthorized, msg+".")
		return
	}
	ctx := r.Context()
	token, err := s.Entra.exchange(ctx, q.Get("code"), f.verifier, s.baseURL(r)+entraCallbackPath)
	if err != nil {
		s.logf("sign in with Microsoft: %v", err)
		s.entraPage(w, r, http.StatusBadGateway, "Microsoft didn't finish the sign-in: try again.")
		return
	}
	claims, err := s.Entra.verifyIDToken(ctx, token, f.nonce, time.Now())
	if err != nil {
		s.logf("sign in with Microsoft from %s refused: %v", clientIP(r), err)
		s.entraPage(w, r, http.StatusUnauthorized, "The hub couldn't verify Microsoft's answer, so it didn't sign you in.")
		return
	}
	username := cmpOr(claims.PreferredUsername, claims.Name)
	if f.link {
		s.entraFinishLink(w, r, f, claims, username)
		return
	}
	u, err := s.Store.UserByEntra(ctx, claims.TenantID, claims.ObjectID)
	if errors.Is(err, ErrNotFound) {
		var status int
		var msg string
		if u, status, msg = s.entraLinkByEmail(r, claims, username); msg != "" {
			s.entraPage(w, r, status, msg)
			return
		}
	} else if err != nil {
		s.entraPage(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	sess, tok, err := s.newSession(ctx, u, f.label)
	if err != nil {
		s.entraPage(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	setCookie(w, r, tok, sess.ExpiresAt)
	s.logf("%s signed in with Microsoft (%s) from %s (%s)", cmpOr(u.Email, u.ID), username, clientIP(r), f.label)
	http.Redirect(w, r, f.next, http.StatusSeeOther)
}

// entraLinkByEmail links a Microsoft account nobody linked yet to the user
// the owner added with its email, the first time it signs in. It answers why
// not otherwise: a status and what to tell the browser.
func (s *Server) entraLinkByEmail(r *http.Request, claims entraClaims, username string) (User, int, string) {
	ctx := r.Context()
	email := strings.TrimSpace(cmpOr(claims.Email, claims.PreferredUsername))
	who := cmpOr(email, cmpOr(username, "The Microsoft account you signed in with"))
	if claims.guest() {
		s.logf("sign in with Microsoft refused for %q (oid %s, idp %s) from %s: a guest of the tenant isn't matched by email", email, claims.ObjectID, claims.IdentityProvider, clientIP(r))
		return User{}, http.StatusForbidden, fmt.Sprintf("%s is a guest in this hub's Microsoft directory, and a guest's email isn't checked by it, so the hub doesn't sign guests in by email: ask the hub's owner to add an account of the directory's own.", who)
	}
	u, err := s.Store.UserByEmail(ctx, email)
	if errors.Is(err, ErrNotFound) {
		s.logf("sign in with Microsoft refused for %q (oid %s) from %s: not added", email, claims.ObjectID, clientIP(r))
		return User{}, http.StatusForbidden, fmt.Sprintf("%s hasn't been added to this hub: ask its owner to add your email. If you are its owner, sign in another way, then choose “Link Microsoft account” on the Devices page.", who)
	} else if err != nil {
		return User{}, http.StatusInternalServerError, err.Error()
	}
	// AddEntraLink never replaces a link: a user linked to another Microsoft
	// account keeps it, and no other takes it over by having the email.
	err = s.Store.AddEntraLink(ctx, EntraLink{UserID: u.ID, TenantID: claims.TenantID, ObjectID: claims.ObjectID, Username: cmpOr(username, email), CreatedAt: time.Now()})
	if errors.Is(err, ErrExists) {
		s.logf("sign in with Microsoft refused for %q (oid %s) from %s: its user is linked to another object ID", email, claims.ObjectID, clientIP(r))
		return User{}, http.StatusForbidden, fmt.Sprintf("The account for %s on this hub is already linked to another Microsoft account: sign in with that one, or ask the hub's owner.", who)
	} else if err != nil {
		return User{}, http.StatusInternalServerError, err.Error()
	}
	s.logf("%s signed in with Microsoft for the first time: linked to oid %s", email, claims.ObjectID)
	return u, 0, ""
}

func (s *Server) entraFinishLink(w http.ResponseWriter, r *http.Request, f entraFlow, claims entraClaims, username string) {
	ctx := r.Context()
	// The browser that comes back must still be signed in as whoever asked.
	c, err := r.Cookie(cookieName)
	if err != nil || hashToken(c.Value) != f.session {
		s.entraPage(w, r, http.StatusForbidden, "This browser isn't signed in as the account that asked to link: sign in and try again.")
		return
	}
	if sess, err := s.Store.Session(ctx, f.session, time.Now()); err != nil || sess.UserID != f.userID {
		s.entraPage(w, r, http.StatusForbidden, "Your session on the hub ended: sign in and try again.")
		return
	}
	err = s.Store.LinkEntra(ctx, EntraLink{UserID: f.userID, TenantID: claims.TenantID, ObjectID: claims.ObjectID, Username: username, CreatedAt: time.Now()})
	if errors.Is(err, ErrExists) {
		s.entraPage(w, r, http.StatusConflict, fmt.Sprintf("The Microsoft account %s is already linked to another account on this hub.", cmpOr(username, "you signed in with")))
		return
	} else if err != nil {
		s.entraPage(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.logf("user %s linked the Microsoft account %s (oid %s)", f.userID, username, claims.ObjectID)
	http.Redirect(w, r, f.next, http.StatusSeeOther)
}

// entraPage tells the browser why it wasn't signed in.
func (s *Server) entraPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	d := s.pageData(r, "entra")
	d.Error = msg
	s.renderPage(w, status, d)
}
