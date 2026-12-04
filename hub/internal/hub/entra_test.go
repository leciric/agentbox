package hub

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
)

const (
	testTenant = "11111111-2222-3333-4444-555555555555"
	testClient = "app-client-id"
	testSecret = "app-client-secret"
)

// fakeEntra is a tenant's OpenID provider: its metadata, signing keys and
// token endpoint. The authorize step is the test's, acting as the browser.
type fakeEntra struct {
	t   *testing.T
	srv *httptest.Server
	key *rsa.PrivateKey

	mu    sync.Mutex
	codes map[string]fakeCode
	// edit changes the ID token's claims before it's signed; signWith signs
	// it with another key under the same kid.
	edit     func(claims map[string]any)
	signWith *rsa.PrivateKey
}

type fakeCode struct {
	nonce, challenge, redirect, oid string
}

func newFakeEntra(t *testing.T) *fakeEntra {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeEntra{t: t, key: key, codes: map[string]fakeCode{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /"+testTenant+"/v2.0/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 f.issuer(),
			"authorization_endpoint": f.srv.URL + "/" + testTenant + "/oauth2/v2.0/authorize",
			"token_endpoint":         f.srv.URL + "/" + testTenant + "/oauth2/v2.0/token",
			"jwks_uri":               f.srv.URL + "/" + testTenant + "/discovery/v2.0/keys",
		})
	})
	mux.HandleFunc("GET /"+testTenant+"/discovery/v2.0/keys", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "kid": "key-1",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /"+testTenant+"/oauth2/v2.0/token", f.token)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeEntra) issuer() string { return f.srv.URL + "/" + testTenant + "/v2.0" }

// authorize is Microsoft signing the user oid in: it checks the request the
// hub sent the browser with, and answers with a code.
func (f *fakeEntra) authorize(location, oid string) (code, state string) {
	f.t.Helper()
	u, err := url.Parse(location)
	if err != nil || !strings.HasPrefix(location, f.srv.URL+"/"+testTenant+"/oauth2/v2.0/authorize?") {
		f.t.Fatalf("the hub sent the browser to %q", location)
	}
	q := u.Query()
	if q.Get("client_id") != testClient || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" || !strings.Contains(q.Get("scope"), "openid") {
		f.t.Fatalf("authorize request %v", q)
	}
	if !strings.HasSuffix(q.Get("redirect_uri"), "/hub/auth/entra/callback") {
		f.t.Fatalf("redirect_uri %q", q.Get("redirect_uri"))
	}
	code = newToken("code_")
	f.mu.Lock()
	f.codes[code] = fakeCode{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), oid: oid}
	f.mu.Unlock()
	return code, q.Get("state")
}

func (f *fakeEntra) token(w http.ResponseWriter, r *http.Request) {
	fail := func(msg string) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": msg})
	}
	_ = r.ParseForm()
	f.mu.Lock()
	c, ok := f.codes[r.PostForm.Get("code")]
	delete(f.codes, r.PostForm.Get("code"))
	f.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	switch {
	case !ok:
		fail("unknown code")
		return
	case r.PostForm.Get("client_id") != testClient || r.PostForm.Get("client_secret") != testSecret:
		fail("bad client")
		return
	case base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge:
		fail("PKCE verifier doesn't match")
		return
	case r.PostForm.Get("redirect_uri") != c.redirect:
		fail("redirect_uri doesn't match")
		return
	}
	now := time.Now()
	claims := map[string]any{
		"iss": f.issuer(), "aud": testClient, "tid": testTenant, "oid": c.oid, "nonce": c.nonce,
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"name": "Ana Lima", "preferred_username": "ana@contoso.example",
	}
	if f.edit != nil {
		f.edit(claims)
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"id_token": f.sign(claims), "token_type": "Bearer"})
}

func (f *fakeEntra) sign(claims map[string]any) string {
	enc := func(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	input := enc(map[string]string{"alg": "RS256", "kid": "key-1", "typ": "JWT"}) + "." + enc(claims)
	key := f.key
	if f.signWith != nil {
		key = f.signWith
	}
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		f.t.Fatal(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func newEntraHub(t *testing.T) (*testHub, *fakeEntra) {
	t.Helper()
	f := newFakeEntra(t)
	h := newTestHub(t)
	e, err := NewEntra(testTenant, testClient, testSecret)
	if err != nil {
		t.Fatal(err)
	}
	e.Authority = f.srv.URL
	h.server.Entra = e
	h.http.Config.Handler = h.server.Handler()
	return h, f
}

// browser is a browser's cookies, which doesn't follow redirects so the test
// can stand in for Microsoft between them.
func (h *testHub) browser(sessionToken string) *http.Client {
	jar, _ := cookiejar.New(nil)
	if sessionToken != "" {
		u, _ := url.Parse(h.http.URL)
		jar.SetCookies(u, []*http.Cookie{{Name: cookieName, Value: sessionToken, Path: "/"}})
	}
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func send(t *testing.T, c *http.Client, method, u string, header ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, u, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

// signInWithMicrosoft goes through the whole sign-in as oid, and answers the
// callback's response.
func (h *testHub) signInWithMicrosoft(f *fakeEntra, c *http.Client, oid string) (*http.Response, string) {
	h.t.Helper()
	resp, body := send(h.t, c, "GET", h.http.URL+"/hub/auth/entra/login?next=/hub/connect&label=Edge")
	if resp.StatusCode != http.StatusSeeOther {
		h.t.Fatalf("login: %d %s", resp.StatusCode, body)
	}
	code, state := f.authorize(resp.Header.Get("Location"), oid)
	return send(h.t, c, "GET", h.http.URL+"/hub/auth/entra/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state))
}

// link links oid to the user signed in with token.
func (h *testHub) linkMicrosoft(f *fakeEntra, token, oid string) (*http.Response, string) {
	h.t.Helper()
	c := h.browser(token)
	resp, body := send(h.t, c, "POST", h.http.URL+"/hub/auth/entra/link", "Origin", h.http.URL)
	if resp.StatusCode != http.StatusSeeOther {
		h.t.Fatalf("link: %d %s", resp.StatusCode, body)
	}
	code, state := f.authorize(resp.Header.Get("Location"), oid)
	if q, _ := url.Parse(resp.Header.Get("Location")); q.Query().Get("prompt") != "select_account" {
		h.t.Error("linking doesn't ask which account")
	}
	return send(h.t, c, "GET", h.http.URL+"/hub/auth/entra/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state))
}

func sessionCookie(c *http.Client, hubURL string) string {
	u, _ := url.Parse(hubURL)
	for _, k := range c.Jar.Cookies(u) {
		if k.Name == cookieName {
			return k.Value
		}
	}
	return ""
}

func TestEntraLinkSignInAndUnlink(t *testing.T) {
	h, f := newEntraHub(t)
	owner := h.claim()
	const oid = "aaaaaaaa-0000-0000-0000-000000000001"

	// The devices page offers to link, and is where linking comes back to.
	if _, body := send(t, h.browser(owner), "GET", h.http.URL+"/hub/devices"); !strings.Contains(body, "Link Microsoft account") {
		t.Fatal("the devices page doesn't offer to link a Microsoft account")
	}
	if resp, body := h.linkMicrosoft(f, owner, oid); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/hub/devices" {
		t.Fatalf("link callback: %d %s", resp.StatusCode, body)
	}
	if _, body := send(t, h.browser(owner), "GET", h.http.URL+"/hub/devices"); !strings.Contains(body, "ana@contoso.example") || !strings.Contains(body, "Unlink Microsoft account") {
		t.Fatal("the devices page doesn't show the linked account")
	}

	// A new browser signs in with it, and is the owner.
	if _, body := send(t, h.browser(""), "GET", h.http.URL+"/hub/connect"); !strings.Contains(body, "Sign in with Microsoft") {
		t.Fatal("the connect page has no Sign in with Microsoft")
	}
	c := h.browser("")
	resp, body := h.signInWithMicrosoft(f, c, oid)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/hub/connect" {
		t.Fatalf("callback: %d %s", resp.StatusCode, body)
	}
	token := sessionCookie(c, h.http.URL)
	if !strings.HasPrefix(token, hubapi.SessionTokenPrefix) {
		t.Fatalf("no session cookie after signing in: %q", token)
	}
	ownerUser := decode[hubapi.HubUser](t, h.do("GET", hubapi.PathMe, owner, nil), 200)
	if me := decode[hubapi.HubUser](t, h.do("GET", hubapi.PathMe, token, nil), 200); me.ID != ownerUser.ID {
		t.Fatalf("signed in as %s, not the owner %s", me.ID, ownerUser.ID)
	}
	devices := decode[[]hubapi.HubDevice](t, h.do("GET", hubapi.PathDevices, owner, nil), 200)
	if len(devices) != 2 || (devices[0].Label != "Edge" && devices[1].Label != "Edge") {
		t.Fatalf("devices %+v", devices)
	}

	// Unlinked, it signs nobody in.
	if resp, body := send(t, h.browser(owner), "POST", h.http.URL+"/hub/auth/entra/unlink", "Origin", h.http.URL); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", resp.StatusCode, body)
	}
	if resp, body := h.signInWithMicrosoft(f, h.browser(""), oid); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "hasn&#39;t been added to this hub") {
		t.Fatalf("after unlinking: %d %s", resp.StatusCode, body)
	}
}

func TestEntraRefusesUnlinkedAccount(t *testing.T) {
	h, f := newEntraHub(t)
	owner := h.claim()
	h.linkMicrosoft(f, owner, "aaaaaaaa-0000-0000-0000-000000000001")
	c := h.browser("")
	resp, body := h.signInWithMicrosoft(f, c, "bbbbbbbb-0000-0000-0000-000000000002")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "ana@contoso.example hasn&#39;t been added to this hub: ask its owner to add your email") {
		t.Fatalf("unlinked account: %d %s", resp.StatusCode, body)
	}
	if sessionCookie(c, h.http.URL) != "" {
		t.Fatal("an unlinked account got a session")
	}
	if n, _ := h.store.CountUsers(context.Background()); n != 1 {
		t.Fatalf("%d users: an account was made", n)
	}
}

func TestEntraLinkedToAnotherUser(t *testing.T) {
	h, f := newEntraHub(t)
	owner := h.claim()
	other := h.signIn("bo@example.com")
	const oid = "aaaaaaaa-0000-0000-0000-000000000001"
	h.linkMicrosoft(f, owner, oid)
	if resp, body := h.linkMicrosoft(f, other, oid); resp.StatusCode != http.StatusConflict {
		t.Fatalf("linking an account linked to someone else: %d %s", resp.StatusCode, body)
	}
}

func TestEntraRejectsBadIDTokens(t *testing.T) {
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		setup func(f *fakeEntra)
	}{
		{"bad signature", func(f *fakeEntra) { f.signWith = otherKey }},
		{"wrong tenant", func(f *fakeEntra) {
			f.edit = func(c map[string]any) { c["tid"] = "99999999-2222-3333-4444-555555555555" }
		}},
		{"wrong issuer", func(f *fakeEntra) {
			f.edit = func(c map[string]any) {
				c["iss"] = "https://login.microsoftonline.com/99999999-2222-3333-4444-555555555555/v2.0"
			}
		}},
		{"wrong audience", func(f *fakeEntra) { f.edit = func(c map[string]any) { c["aud"] = "another-app" } }},
		{"two audiences", func(f *fakeEntra) { f.edit = func(c map[string]any) { c["aud"] = []string{testClient, "another-app"} } }},
		{"expired", func(f *fakeEntra) {
			f.edit = func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }
		}},
		{"wrong nonce", func(f *fakeEntra) { f.edit = func(c map[string]any) { c["nonce"] = "another" } }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newEntraHub(t)
			owner := h.claim()
			const oid = "aaaaaaaa-0000-0000-0000-000000000001"
			h.linkMicrosoft(f, owner, oid)
			tc.setup(f)
			c := h.browser("")
			resp, body := h.signInWithMicrosoft(f, c, oid)
			if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "couldn&#39;t verify") {
				t.Fatalf("%d %s", resp.StatusCode, body)
			}
			if sessionCookie(c, h.http.URL) != "" {
				t.Fatal("signed in anyway")
			}
		})
	}
}

func TestEntraRejectsBadState(t *testing.T) {
	h, f := newEntraHub(t)
	owner := h.claim()
	const oid = "aaaaaaaa-0000-0000-0000-000000000001"
	h.linkMicrosoft(f, owner, oid)

	start := func(c *http.Client) (code, state string) {
		resp, body := send(t, c, "GET", h.http.URL+"/hub/auth/entra/login")
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("login: %d %s", resp.StatusCode, body)
		}
		return f.authorize(resp.Header.Get("Location"), oid)
	}
	callback := func(c *http.Client, code, state string) *http.Response {
		resp, _ := send(t, c, "GET", h.http.URL+"/hub/auth/entra/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state))
		return resp
	}

	// A state the browser's cookie doesn't hold.
	c := h.browser("")
	code, _ := start(c)
	if resp := callback(c, code, "forged"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("forged state: %d", resp.StatusCode)
	}
	// Another browser's state and code (login CSRF): this browser has no cookie.
	victim, attacker := h.browser(""), h.browser("")
	code, state := start(attacker)
	if resp := callback(victim, code, state); resp.StatusCode != http.StatusBadRequest || sessionCookie(victim, h.http.URL) != "" {
		t.Fatalf("another browser's state: %d", resp.StatusCode)
	}
	// A state used once can't be used again.
	c = h.browser("")
	code, state = start(c)
	jarCookies := c.Jar.Cookies(mustURL(h.http.URL + "/hub/auth/entra/callback"))
	if resp := callback(c, code, state); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("first use: %d", resp.StatusCode)
	}
	c2 := h.browser("")
	c2.Jar.SetCookies(mustURL(h.http.URL+"/hub/auth/entra/"), jarCookies)
	if resp := callback(c2, code, state); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("replayed state: %d", resp.StatusCode)
	}
}

func TestEntraLinkNeedsTheHubsPage(t *testing.T) {
	h, _ := newEntraHub(t)
	owner := h.claim()
	// Another site's form: its Origin isn't the hub's.
	if resp, _ := send(t, h.browser(owner), "POST", h.http.URL+"/hub/auth/entra/link", "Origin", "https://evil.example"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site link: %d", resp.StatusCode)
	}
	if resp, _ := send(t, h.browser(""), "POST", h.http.URL+"/hub/auth/entra/link", "Origin", h.http.URL); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("link signed out: %d", resp.StatusCode)
	}
	if resp, _ := send(t, h.browser(owner), "POST", h.http.URL+"/hub/auth/entra/unlink", "Origin", "https://evil.example"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site unlink: %d", resp.StatusCode)
	}
}

func TestEntraOffChangesNothing(t *testing.T) {
	h := newTestHub(t)
	h.claim()
	if resp, _ := send(t, h.browser(""), "GET", h.http.URL+"/hub/auth/entra/login"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("login without Entra: %d", resp.StatusCode)
	}
	for _, page := range []string{"/hub/", "/hub/connect"} {
		if _, body := send(t, h.browser(""), "GET", h.http.URL+page); strings.Contains(body, "/hub/auth/entra/") {
			t.Fatalf("%s mentions Microsoft without Entra", page)
		}
	}
}

func TestNewEntraNeedsATenantID(t *testing.T) {
	for _, tenant := range []string{"common", "organizations", "contoso.onmicrosoft.com", ""} {
		if _, err := NewEntra(tenant, testClient, testSecret); err == nil {
			t.Errorf("NewEntra(%q) accepted", tenant)
		}
	}
	if _, err := NewEntra(testTenant, testClient, ""); err == nil {
		t.Error("NewEntra accepted no secret")
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// addUser is the owner adding a teammate by email.
func (h *testHub) addUser(owner, email string) hubapi.HubUserEntry {
	h.t.Helper()
	return decode[hubapi.HubUserEntry](h.t, h.do("POST", hubapi.PathUsers, owner, hubapi.HubAddUserRequest{Email: email}), http.StatusCreated)
}

func TestEntraSignsInAUserTheOwnerAdded(t *testing.T) {
	h, f := newEntraHub(t)
	owner := h.claim()
	const oid = "aaaaaaaa-0000-0000-0000-000000000001"
	// In another case than Microsoft's preferred_username, ana@contoso.example.
	added := h.addUser(owner, "Ana@Contoso.Example")
	if added.Email != "ana@contoso.example" || added.Microsoft != "" {
		t.Fatalf("added %+v", added)
	}

	c := h.browser("")
	resp, body := h.signInWithMicrosoft(f, c, oid)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/hub/connect" {
		t.Fatalf("first sign-in: %d %s", resp.StatusCode, body)
	}
	token := sessionCookie(c, h.http.URL)
	if me := decode[hubapi.HubUser](t, h.do("GET", hubapi.PathMe, token, nil), 200); me.ID != added.ID {
		t.Fatalf("signed in as %+v, not %s", me, added.ID)
	}
	users := decode[[]hubapi.HubUserEntry](t, h.do("GET", hubapi.PathUsers, owner, nil), 200)
	if len(users) != 2 || !users[0].Owner || users[1].ID != added.ID || users[1].Microsoft != "ana@contoso.example" {
		t.Fatalf("users after her sign-in: %+v", users)
	}
	// From then on her Microsoft account is what signs her in, whatever
	// email it shows.
	f.edit = func(c map[string]any) { c["preferred_username"] = "ana.lima@contoso.example" }
	c2 := h.browser("")
	if resp, body := h.signInWithMicrosoft(f, c2, oid); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("second sign-in: %d %s", resp.StatusCode, body)
	}
	if me := decode[hubapi.HubUser](t, h.do("GET", hubapi.PathMe, sessionCookie(c2, h.http.URL), nil), 200); me.ID != added.ID {
		t.Fatalf("second sign-in as %+v", me)
	}

	// The email claim comes before preferred_username, a UPN that needn't
	// be an address.
	bo := h.addUser(owner, "bo@contoso.example")
	f.edit = func(c map[string]any) {
		c["email"] = "Bo@contoso.example"
		c["preferred_username"] = "bo_upn@contoso.onmicrosoft.com"
	}
	c3 := h.browser("")
	if resp, body := h.signInWithMicrosoft(f, c3, "bbbbbbbb-0000-0000-0000-000000000002"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in by the email claim: %d %s", resp.StatusCode, body)
	}
	if me := decode[hubapi.HubUser](t, h.do("GET", hubapi.PathMe, sessionCookie(c3, h.http.URL), nil), 200); me.ID != bo.ID {
		t.Fatalf("signed in by the email claim as %+v", me)
	}
}

func TestEntraRefusesAnEmailLinkedToAnotherAccount(t *testing.T) {
	h, f := newEntraHub(t)
	owner := h.claim()
	added := h.addUser(owner, "ana@contoso.example")
	if resp, body := h.signInWithMicrosoft(f, h.browser(""), "aaaaaaaa-0000-0000-0000-000000000001"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("first sign-in: %d %s", resp.StatusCode, body)
	}
	// Another Microsoft account of the tenant, with the same email.
	c := h.browser("")
	resp, body := h.signInWithMicrosoft(f, c, "cccccccc-0000-0000-0000-000000000003")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "already linked to another Microsoft account") {
		t.Fatalf("another account with her email: %d %s", resp.StatusCode, body)
	}
	if sessionCookie(c, h.http.URL) != "" {
		t.Fatal("the other account got a session")
	}
	if l, err := h.store.EntraLinkOf(context.Background(), added.ID); err != nil || l.ObjectID != "aaaaaaaa-0000-0000-0000-000000000001" {
		t.Fatalf("her link became %+v, %v", l, err)
	}
}

func TestEntraNeverLinksTheOwnerByEmail(t *testing.T) {
	// The owner has no email: an account named like its ID matches nothing.
	h, f := newEntraHub(t)
	owner := h.claim()
	me := decode[hubapi.HubUser](t, h.do("GET", hubapi.PathMe, owner, nil), 200)
	f.edit = func(c map[string]any) { c["email"] = me.ID; c["preferred_username"] = me.ID }
	if resp, body := h.signInWithMicrosoft(f, h.browser(""), "aaaaaaaa-0000-0000-0000-000000000001"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("an account named like the owner's ID: %d %s", resp.StatusCode, body)
	}
}

// Only the configured tenant's own accounts are matched by email: another
// tenant's token is refused outright, and a guest of the tenant, whose email
// another identity provider vouches for, isn't matched.
func TestEntraMatchesOnlyTheTenantsOwnAccountsByEmail(t *testing.T) {
	h, f := newEntraHub(t)
	owner := h.claim()
	added := h.addUser(owner, "ana@contoso.example")
	refused := func(name, wantText string, edit func(map[string]any)) {
		t.Helper()
		f.edit = edit
		c := h.browser("")
		resp, body := h.signInWithMicrosoft(f, c, "dddddddd-0000-0000-0000-00000000000"+fmt.Sprint(len(name)%10))
		if resp.StatusCode == http.StatusSeeOther || sessionCookie(c, h.http.URL) != "" || !strings.Contains(body, wantText) {
			t.Errorf("%s: %d, want refused with %q: %s", name, resp.StatusCode, wantText, body)
		}
	}
	refused("another tenant", "couldn&#39;t verify", func(c map[string]any) {
		c["tid"] = "99999999-2222-3333-4444-555555555555"
		c["email"] = "ana@contoso.example"
	})
	refused("another tenant's issuer", "couldn&#39;t verify", func(c map[string]any) {
		c["iss"] = "https://login.microsoftonline.com/99999999-2222-3333-4444-555555555555/v2.0"
		c["email"] = "ana@contoso.example"
	})
	for _, idp := range []string{"live.com", "google.com", "mail", "https://sts.windows.net/99999999-2222-3333-4444-555555555555/"} {
		refused("guest from "+idp, "is a guest", func(c map[string]any) { c["idp"] = idp; c["email"] = "ana@contoso.example" })
	}
	if l, err := h.store.EntraLinkOf(context.Background(), added.ID); err == nil {
		t.Fatalf("a refused sign-in linked her: %+v", l)
	}

	// The tenant's own account, with idp naming the tenant, is matched.
	f.edit = func(c map[string]any) { c["idp"] = "https://sts.windows.net/" + testTenant + "/" }
	if resp, body := h.signInWithMicrosoft(f, h.browser(""), "aaaaaaaa-0000-0000-0000-000000000001"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("the tenant's own account: %d %s", resp.StatusCode, body)
	}
}
