package hub

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"agentbox/hubapi"
)

const phoneRedirect = "agentbox://hub-connect"

// pkce is a verifier and its S256 challenge.
func phonePKCE(seed string) (verifier, challenge string) {
	verifier = base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat(seed, 60)))[:64]
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func phoneQuery(challenge string) url.Values {
	return url.Values{"redirect_uri": {phoneRedirect}, "state": {"st8"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "label": {"Pixel 9"}}
}

// page fetches a page of the hub's as the browser with the session cookie.
func (h *testHub) page(path, session string) (int, string) {
	h.t.Helper()
	header := []string{}
	if session != "" {
		header = append(header, "Cookie", "abx_session="+session)
	}
	resp := h.do("GET", path, "", nil, header...)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// allow posts the phone page's form as the signed-in browser, and answers
// where it was sent.
func (h *testHub) allow(session string, form url.Values, origin string) (int, string) {
	h.t.Helper()
	req, _ := http.NewRequest("POST", h.http.URL+hubapi.PathPhoneAllow, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", "abx_session="+session)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode, resp.Header.Get("Location")
}

// signInPhone goes through the phone's sign-in as session's browser, and
// answers the phone's own session.
func (h *testHub) signInPhone(session, seed string) string {
	h.t.Helper()
	verifier, challenge := phonePKCE(seed)
	form := phoneQuery(challenge)
	form.Set("decision", "allow")
	status, loc := h.allow(session, form, h.http.URL)
	u, err := url.Parse(loc)
	if status != http.StatusSeeOther || err != nil || !strings.HasPrefix(loc, phoneRedirect+"?") || u.Query().Get("state") != "st8" || u.Query().Get("code") == "" {
		h.t.Fatalf("allowing the phone = %d %q", status, loc)
	}
	return decode[hubapi.HubSession](h.t, h.do("POST", hubapi.PathPhoneToken, "", hubapi.HubPhoneTokenRequest{Code: u.Query().Get("code"), Verifier: verifier, RedirectURI: phoneRedirect}), 200).Token
}

func TestPhoneSignsInThroughTheHub(t *testing.T) {
	h := newTestHub(t)
	owner := h.signIn("owner@example.com")
	created := decode[hubapi.HubEnvironmentToken](t, h.do("POST", "/v1/environments", owner, hubapi.HubCreateEnvironmentRequest{Name: "laptop"}), 201)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.connectEnvironment(ctx, created.Token)
	id := created.Environment.ID
	_, challenge := phonePKCE("a")
	page := hubapi.PathPhonePage + "?" + phoneQuery(challenge).Encode()

	t.Run("the page asks only a signed-in browser, for the app", func(t *testing.T) {
		if code, body := h.page(page, ""); code != 200 || !strings.Contains(body, "Sign in to reach your machines") || strings.Contains(body, `value="allow"`) {
			t.Errorf("signed out = %d", code)
		}
		if code, body := h.page(page, owner); code != 200 || !strings.Contains(body, `value="allow"`) || !strings.Contains(body, "<b>laptop</b>") || !strings.Contains(body, "Pixel 9") {
			t.Errorf("signed in = %d %s", code, body)
		}
		for _, bad := range []string{"https://evil.example/cb", "javascript:alert(1)", "http://evil.example/", ""} {
			q := phoneQuery(challenge)
			q.Set("redirect_uri", bad)
			if code, body := h.page(hubapi.PathPhonePage+"?"+q.Encode(), owner); code != 400 || strings.Contains(body, `value="allow"`) {
				t.Errorf("redirect %q = %d", bad, code)
			}
		}
		q := phoneQuery("short")
		if code, _ := h.page(hubapi.PathPhonePage+"?"+q.Encode(), owner); code != 400 {
			t.Errorf("no PKCE challenge = %d", code)
		}
	})

	t.Run("another site can't let a phone in", func(t *testing.T) {
		form := phoneQuery(challenge)
		form.Set("decision", "allow")
		for _, origin := range []string{"", "https://evil.example"} {
			if code, loc := h.allow(owner, form, origin); code != 403 || loc != "" {
				t.Errorf("from %q = %d %q", origin, code, loc)
			}
		}
	})

	t.Run("cancelling sends the app access_denied", func(t *testing.T) {
		form := phoneQuery(challenge)
		form.Set("decision", "deny")
		if code, loc := h.allow(owner, form, h.http.URL); code != 303 || !strings.Contains(loc, "error=access_denied") || strings.Contains(loc, "code=") {
			t.Errorf("deny = %d %q", code, loc)
		}
	})

	t.Run("a code works once, with its verifier", func(t *testing.T) {
		verifier, challenge := phonePKCE("b")
		form := phoneQuery(challenge)
		form.Set("decision", "allow")
		_, loc := h.allow(owner, form, h.http.URL)
		u, _ := url.Parse(loc)
		code := u.Query().Get("code")
		wrong, _ := phonePKCE("c")
		if resp := h.do("POST", hubapi.PathPhoneToken, "", hubapi.HubPhoneTokenRequest{Code: code, Verifier: wrong, RedirectURI: phoneRedirect}); resp.StatusCode != 400 {
			t.Errorf("the wrong verifier = %d", resp.StatusCode)
		}
		if resp := h.do("POST", hubapi.PathPhoneToken, "", hubapi.HubPhoneTokenRequest{Code: code, Verifier: verifier, RedirectURI: phoneRedirect}); resp.StatusCode != 400 {
			t.Errorf("the code again, after a wrong verifier = %d", resp.StatusCode)
		}
	})

	phone := h.signInPhone(owner, "d")
	phoneAPI := hubapi.PhoneAPI(id)

	t.Run("the phone's session reaches its machines as a phone", func(t *testing.T) {
		envs := decode[[]hubapi.HubEnvironment](t, h.do("GET", hubapi.PathEnvironments, phone, nil), 200)
		if len(envs) != 1 || envs[0].ID != id || !envs[0].Online {
			t.Errorf("environments = %+v", envs)
		}
		decode[hubapi.HubUser](t, h.do("GET", hubapi.PathMe, phone, nil), 200)
		got := decode[map[string]string](t, h.do("GET", phoneAPI+"/api/v1/projects?x=1", phone, nil, hubapi.HeaderPhone, "dev_forged"), 200)
		if got["path"] != hubapi.EnvironmentPhonePath+"/api/v1/projects" || got["query"] != "x=1" || !strings.HasPrefix(got["phone"], "dev_") || got["phone"] == "dev_forged" ||
			got["name"] != "Pixel 9" || got["account"] != "owner@example.com" || got["addr"] == "" || got["authorization"] != "" {
			t.Errorf("the environment saw %+v", got)
		}
	})

	t.Run("and nothing else of the hub's", func(t *testing.T) {
		for _, c := range []struct{ method, path string }{
			{"GET", hubapi.EnvironmentAPI(id) + "/v1/version"},
			{"POST", hubapi.PathEnvironments},
			{"GET", hubapi.PathDevices},
			{"POST", hubapi.PathPairings + "/BCDF-GHJK/approve"},
			{"GET", hubapi.PathUsers},
		} {
			if resp := h.do(c.method, c.path, phone, map[string]string{"name": "x"}); resp.StatusCode != 403 {
				t.Errorf("%s %s with a phone's session = %d", c.method, c.path, resp.StatusCode)
			}
		}
	})

	t.Run("only a phone, of the account, reaches a machine as one", func(t *testing.T) {
		if resp := h.do("GET", phoneAPI+"/api/v1/projects", owner, nil); resp.StatusCode != 403 {
			t.Errorf("the account's own session = %d", resp.StatusCode)
		}
		got := decode[map[string]string](t, h.do("GET", hubapi.EnvironmentAPI(id)+"/v1/phone-headers", owner, nil, hubapi.HeaderPhone, "dev_forged"), 200)
		if got["phone"] != "" {
			t.Errorf("a forged phone header reached the environment: %+v", got)
		}
		other := h.signIn("other@example.com")
		otherPhone := h.signInPhone(other, "e")
		if resp := h.do("GET", phoneAPI+"/api/v1/projects", otherPhone, nil); resp.StatusCode != 404 {
			t.Errorf("another account's phone = %d", resp.StatusCode)
		}
	})

	t.Run("the account revokes it under Devices", func(t *testing.T) {
		devices := decode[[]hubapi.HubDevice](t, h.do("GET", hubapi.PathDevices, owner, nil), 200)
		var dev hubapi.HubDevice
		for _, d := range devices {
			if d.Phone {
				dev = d
			}
		}
		if dev.Label != "AgentBox phone app on Pixel 9" {
			t.Fatalf("devices = %+v", devices)
		}
		if resp := h.do("DELETE", hubapi.PathDevices+"/"+dev.ID, owner, nil); resp.StatusCode != 204 {
			t.Fatalf("revoking = %d", resp.StatusCode)
		}
		if resp := h.do("GET", phoneAPI+"/api/v1/projects", phone, nil); resp.StatusCode != 401 {
			t.Errorf("the revoked phone = %d", resp.StatusCode)
		}
	})
}

// App Review's account: a password that can be handed out, which reaches one
// machine as a phone and nothing else.
func TestPhoneOnlyAccount(t *testing.T) {
	h := newTestHub(t)
	ctx := context.Background()
	owner := h.signIn("owner@example.com")
	demo := decode[hubapi.HubEnvironmentToken](t, h.do("POST", "/v1/environments", owner, hubapi.HubCreateEnvironmentRequest{Name: "demo"}), 201)
	other := decode[hubapi.HubEnvironmentToken](t, h.do("POST", "/v1/environments", owner, hubapi.HubCreateEnvironmentRequest{Name: "laptop"}), 201)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	h.connectEnvironment(cctx, demo.Token)

	if _, _, err := MakePhoneOnly(ctx, h.store, "owner@example.com", "demo", "a long enough password"); err == nil {
		t.Error("the owner's account was made phone-only")
	}
	if _, _, err := MakePhoneOnly(ctx, h.store, "review@example.com", "nope", "a long enough password"); err == nil {
		t.Error("an environment that doesn't exist was given")
	}
	u, e, err := MakePhoneOnly(ctx, h.store, "Review@Example.com", "demo", "a long enough password")
	if err != nil || !u.PhoneOnly || e.ID != demo.Environment.ID {
		t.Fatalf("MakePhoneOnly = %+v %+v %v", u, e, err)
	}
	login := func(pw string) *http.Response {
		return h.do("POST", hubapi.PathLogin, "", hubapi.HubLoginRequest{Email: "review@example.com", Password: pw, Label: "Safari"})
	}
	review := decode[hubapi.HubSession](t, login("a long enough password"), 200).Token

	envs := decode[[]hubapi.HubEnvironment](t, h.do("GET", hubapi.PathEnvironments, review, nil), 200)
	if len(envs) != 1 || envs[0].ID != demo.Environment.ID {
		t.Errorf("the account's machines = %+v; want only the demo", envs)
	}
	if owners := decode[[]hubapi.HubEnvironment](t, h.do("GET", hubapi.PathEnvironments, owner, nil), 200); len(owners) != 1 || owners[0].ID != other.Environment.ID {
		t.Errorf("the owner's machines = %+v", owners)
	}
	// However it signed in, its session is a phone's.
	got := decode[map[string]string](t, h.do("GET", hubapi.PhoneAPI(demo.Environment.ID)+"/api/v1/projects", review, nil), 200)
	if got["account"] != "review@example.com" || got["phone"] == "" {
		t.Errorf("the demo machine saw %+v", got)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", hubapi.EnvironmentAPI(demo.Environment.ID) + "/v1/version"},
		{"POST", hubapi.PathEnvironments},
		{"POST", hubapi.PathPairings + "/BCDF-GHJK/approve"},
		{"GET", hubapi.PathUsers},
		{"GET", hubapi.PathDevices},
	} {
		if resp := h.do(c.method, c.path, review, map[string]string{"name": "x"}); resp.StatusCode != 403 {
			t.Errorf("%s %s as the demo account = %d", c.method, c.path, resp.StatusCode)
		}
	}
	// The hub's pages treat its browser as signed out, but the phone's page.
	if _, body := h.page("/hub/environments", review); strings.Contains(body, "<h1>Environments</h1>") {
		t.Error("the demo account opened the hub's console")
	}
	_, challenge := phonePKCE("r")
	if _, body := h.page(hubapi.PathPhonePage+"?"+phoneQuery(challenge).Encode(), review); !strings.Contains(body, `value="allow"`) || !strings.Contains(body, "<b>demo</b>") {
		t.Error("the demo account's browser can't let the phone in")
	}
	phone := h.signInPhone(review, "s")
	decode[map[string]string](t, h.do("GET", hubapi.PhoneAPI(demo.Environment.ID)+"/api/v1/projects", phone, nil), 200)

	// Rotating the password ends every session.
	if _, _, err := MakePhoneOnly(ctx, h.store, "review@example.com", "demo", "another long password"); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{review, phone} {
		if resp := h.do("GET", hubapi.PathEnvironments, tok, nil); resp.StatusCode != 401 {
			t.Errorf("a session after rotating = %d", resp.StatusCode)
		}
	}
	if resp := login("a long enough password"); resp.StatusCode != 401 {
		t.Errorf("the old password = %d", resp.StatusCode)
	}
}
