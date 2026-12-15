package hub

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/hubapi/connectproto"
)

// fakeComputer stands in for a daemon linked through the hub's Connect API:
// what it serves over its tunnel, as internal/daemon's connect.go does over
// Connect's.
type fakeComputer struct {
	t      *testing.T
	key    ed25519.PrivateKey
	link   connectproto.Link
	nonces connectproto.Nonces
	ops    chan connectproto.RelayRequest
	creds  map[string]string // credential: jkt
	url    string            // its address, for redeem proofs
}

func (c *fakeComputer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/connect/relay":
		body, _ := io.ReadAll(r.Body)
		req, err := connectproto.VerifyRelay(string(body), c.link, time.Now(), &c.nonces)
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		var reply connectproto.Reply
		if req.Op == "mint" {
			cred := connectproto.Random(16)
			c.creds[cred] = req.Device.JKT
			reply = connectproto.Reply{Credential: cred, ExpiresAt: time.Now().Add(time.Minute).Unix(), JKT: req.Device.JKT}
		}
		signed, _ := connectproto.SignReply(c.key, c.link, req, reply, time.Now())
		_, _ = io.WriteString(w, signed)
		c.ops <- req
	case "/connect/redeem":
		p, err := connectproto.VerifyDPoP(r.Header.Get("DPoP"), r.Method, c.url+"/connect/redeem", time.Now(), &c.nonces)
		var req struct {
			Credential string `json:"credential"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err != nil || c.creds[req.Credential] != p.JKT {
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprintf(w, `{"error":%q}`, fmt.Sprint("refused: ", err))
			return
		}
		delete(c.creds, req.Credential)
		_, _ = io.WriteString(w, `{"token":"phone-token","phone":{"id":"p1"}}`)
	default:
		_, _ = fmt.Fprintf(w, `{"path":%q,"authorization":%q,"cookie":%q,"for":%q}`, r.URL.Path, r.Header.Get("Authorization"),
			r.Header.Get("Cookie"), r.Header.Get("X-Forwarded-For"))
	}
}

type connectDevice struct {
	key   *ecdsa.PrivateKey
	token string
}

// call makes a client API call as the device, with a fresh proof.
func (h *testHub) connectCall(d *connectDevice, method, path string, body any) *http.Response {
	h.t.Helper()
	u := h.http.URL + path
	proof, err := connectproto.DPoPProof(d.key, method, u, d.token, time.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	return h.do(method, path, "", body, "Authorization", "DPoP "+d.token, "DPoP", proof)
}

// connectSignIn signs a device in through the Connect API, as the browser
// with the session token approves it.
func (h *testHub) connectSignIn(session, name string) *connectDevice {
	h.t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	verifier := connectproto.Random(32)
	params := url.Values{"response_type": {"code"}, "client_id": {"agentbox-mobile"}, "redirect_uri": {"agentbox://connect"},
		"code_challenge": {connectproto.Challenge(verifier)}, "code_challenge_method": {"S256"}, "state": {"st"}, "device_name": {name}}
	browser := h.browser(session)
	resp, body := send(h.t, browser, "GET", h.http.URL+"/connect/oauth/authorize?"+params.Encode())
	if resp.StatusCode != 200 || !strings.Contains(body, "Sign in "+name+"?") {
		h.t.Fatalf("authorize page: %d %s", resp.StatusCode, body)
	}
	form := url.Values{}
	for k := range params {
		form.Set(k, params.Get(k))
	}
	form.Set("decision", "allow")
	req, _ := http.NewRequest("POST", h.http.URL+"/connect/oauth/authorize", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", h.http.URL)
	resp, err := browser.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	_ = resp.Body.Close()
	back, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || back.Scheme != "agentbox" || back.Query().Get("state") != "st" || back.Query().Get("code") == "" {
		h.t.Fatalf("authorize: %d to %s", resp.StatusCode, back)
	}
	tokenURL := h.http.URL + "/connect/oauth/token"
	proof, _ := connectproto.DPoPProof(key, "POST", tokenURL, "", time.Now())
	tok := decode[struct {
		Access string              `json:"access_token"`
		Type   string              `json:"token_type"`
		Device struct{ ID string } `json:"device"`
	}](h.t, h.do("POST", "/connect/oauth/token", "", map[string]string{"grant_type": "authorization_code", "code": back.Query().Get("code"),
		"code_verifier": verifier, "redirect_uri": "agentbox://connect", "client_id": "agentbox-mobile"}, "DPoP", proof), 200)
	if !strings.HasPrefix(tok.Access, hubapi.ConnectTokenPrefix) || tok.Type != "DPoP" {
		h.t.Fatalf("token = %+v", tok)
	}
	return &connectDevice{key: key, token: tok.Access}
}

type linkAnswer struct {
	Machine     struct{ ID, Name, URL string } `json:"machine"`
	Account     struct{ ID, Email string }     `json:"account"`
	TunnelToken string                         `json:"tunnelToken"`
	ServiceKey  string                         `json:"serviceKey"`
	Service     string                         `json:"service"`
	Transport   string                         `json:"transport"`
	Hub         string                         `json:"hub"`
}

// connectLink links a computer with key, approved in the browser with the
// session token.
func (h *testHub) connectLink(session string, key ed25519.PrivateKey) linkAnswer {
	h.t.Helper()
	verifier := connectproto.Random(32)
	started := decode[struct {
		LinkID, UserCode, VerificationURI string
	}](h.t, h.do("POST", "/connect/v1/link", "", map[string]string{"name": "Lint PC", "publicKey": connectproto.PublicKey(key),
		"codeChallenge": connectproto.Challenge(verifier), "version": "1.2.3"}), 200)
	collect := map[string]string{"linkId": started.LinkID, "codeVerifier": verifier}
	if e := decode[map[string]string](h.t, h.do("POST", "/connect/v1/link/token", "", collect), 400); e["error"] != "authorization_pending" {
		h.t.Fatalf("before approval: %v", e)
	}
	browser := h.browser(session)
	resp, body := send(h.t, browser, "GET", started.VerificationURI)
	if resp.StatusCode != 200 || !strings.Contains(body, "Link Lint PC?") {
		h.t.Fatalf("link page: %d %s", resp.StatusCode, body)
	}
	req, _ := http.NewRequest("POST", h.http.URL+"/connect/link", strings.NewReader(url.Values{"code": {started.UserCode}, "decision": {"allow"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", h.http.URL)
	resp, err := browser.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "is linked") {
		h.t.Fatalf("approving: %d %s", resp.StatusCode, b)
	}
	a := decode[linkAnswer](h.t, h.do("POST", "/connect/v1/link/token", "", collect), 200)
	if e := decode[map[string]string](h.t, h.do("POST", "/connect/v1/link/token", "", collect), 400); e["error"] != "expired_token" {
		h.t.Fatalf("collected twice: %v", e)
	}
	return a
}

// machineCall is a linked computer's own call, signed with its key.
func (h *testHub) machineCall(key ed25519.PrivateKey, id, method, path string, header ...string) *http.Response {
	h.t.Helper()
	service := h.http.URL + hubapi.ConnectPath
	auth, _ := connectproto.Sign(key, connectproto.TypMachineAuth, map[string]any{"iss": id, "aud": service, "htm": method,
		"htu": h.http.URL + path, "iat": time.Now().Unix(), "jti": connectproto.Random(12)})
	return h.do(method, path, "", map[string]string{"name": "Lint PC", "version": "1.2.4"}, append([]string{"Authorization", "AgentBox-Machine " + auth}, header...)...)
}

func TestHubIsAConnectService(t *testing.T) {
	h := newTestHub(t)
	session := h.signIn("me@example.com")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wk := decode[map[string]any](t, h.do("GET", hubapi.ConnectWellKnown, "", nil), 200)
	if wk["service"] != h.http.URL+"/connect" || wk["token_endpoint"] != h.http.URL+"/connect/oauth/token" {
		t.Fatalf("well-known = %v", wk)
	}

	phone := h.connectSignIn(session, "Pixel")
	me := decode[struct {
		Account struct{ Email string }
		Device  struct {
			Name    string
			Current bool
		}
	}](t, h.connectCall(phone, "GET", "/connect/v1/me", nil), 200)
	if me.Account.Email != "me@example.com" || me.Device.Name != "Pixel" || !me.Device.Current {
		t.Fatalf("me = %+v", me)
	}
	// The token is nothing without a fresh proof of its key, and the hub's
	// own API doesn't take it.
	if resp := h.do("GET", "/connect/v1/me", "", nil, "Authorization", "DPoP "+phone.token); resp.StatusCode != 401 {
		t.Fatalf("without a proof: %d", resp.StatusCode)
	}
	other := &connectDevice{key: h.connectSignIn(session, "Other").key, token: phone.token}
	if e := decode[map[string]string](t, h.connectCall(other, "GET", "/connect/v1/me", nil), 401); e["error"] != "invalid_dpop_proof" {
		t.Fatalf("another key: %v", e)
	}
	if resp := h.do("GET", hubapi.PathMe, phone.token, nil); resp.StatusCode != 401 {
		t.Fatalf("the hub's API took a Connect token: %d", resp.StatusCode)
	}

	key, _ := connectproto.NewKey()
	linked := h.connectLink(session, key)
	if linked.Transport != hubapi.ConnectTransportHub || linked.Hub != h.http.URL || linked.Service != h.http.URL+"/connect" ||
		linked.Account.Email != "me@example.com" || !strings.HasPrefix(linked.TunnelToken, hubapi.EnvironmentTokenPrefix) ||
		linked.Machine.URL != h.http.URL+"/connect/m/"+linked.Machine.ID {
		t.Fatalf("linked = %+v", linked)
	}
	pc := &fakeComputer{t: t, key: key, ops: make(chan connectproto.RelayRequest, 8), creds: map[string]string{}, url: linked.Machine.URL,
		link: connectproto.Link{Service: linked.Service, ServiceKey: linked.ServiceKey, Machine: linked.Machine.ID, Account: linked.Account.ID}}
	c := &testConnector{Hub: h.http.URL, Token: linked.TunnelToken, Handler: pc, Version: "1.2.3", Hostname: "lint-pc"}
	go c.Run(ctx)
	for deadline := time.Now().Add(5 * time.Second); !c.Status().Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the computer didn't connect: %+v", c.Status())
		}
	}

	list := decode[struct {
		Machines []struct{ ID, Name, URL string }
	}](t, h.connectCall(phone, "GET", "/connect/v1/machines", nil), 200)
	if len(list.Machines) != 1 || list.Machines[0].ID != linked.Machine.ID || list.Machines[0].Name != "lint-pc" {
		t.Fatalf("machines = %+v", list)
	}
	// The hub's environment API doesn't reach it: only its credentials do.
	if resp := h.do("GET", hubapi.EnvironmentAPI(linked.Machine.ID)+"/v1/version", session, nil); resp.StatusCode != 403 {
		t.Fatalf("the environment proxy reached a Connect computer: %d", resp.StatusCode)
	}

	boot := decode[struct {
		Credential, RedeemURL string
		ExpiresAt             int64
	}](t, h.connectCall(phone, "POST", "/connect/v1/machines/"+linked.Machine.ID+"/bootstrap", nil), 200)
	if op := <-pc.ops; op.Op != "mint" || op.Device.Name != "Pixel" {
		t.Fatalf("relay = %+v", op)
	}
	if boot.RedeemURL != linked.Machine.URL+"/connect/redeem" || boot.Credential == "" {
		t.Fatalf("bootstrap = %+v", boot)
	}
	proof, _ := connectproto.DPoPProof(phone.key, "POST", boot.RedeemURL, "", time.Now())
	path := strings.TrimPrefix(boot.RedeemURL, h.http.URL)
	sess := decode[map[string]any](t, h.do("POST", path, "", map[string]any{"credential": boot.Credential, "bearer": true}, "DPoP", proof), 200)
	if sess["token"] != "phone-token" {
		t.Fatalf("redeem = %v", sess)
	}
	// The phone's calls reach it with their own token; the hub's session
	// cookie stays at the hub.
	echo := decode[map[string]string](t, h.do("GET", "/connect/m/"+linked.Machine.ID+"/api/projects", "phone-token", nil,
		"Cookie", "abx_session=secret; agentbox_phone=mine"), 200)
	if echo["path"] != "/api/projects" || echo["authorization"] != "Bearer phone-token" || echo["cookie"] != "agentbox_phone=mine" || echo["for"] != "127.0.0.1" {
		t.Fatalf("proxied = %v", echo)
	}

	// The computer's own calls, signed with its key.
	hb := decode[struct{ Account struct{ Email string } }](t, h.machineCall(key, linked.Machine.ID, "POST", "/connect/v1/machine/heartbeat"), 200)
	if hb.Account.Email != "me@example.com" {
		t.Fatalf("heartbeat = %+v", hb)
	}
	if resp := h.machineCall(ed25519.NewKeyFromSeed(make([]byte, 32)), linked.Machine.ID, "POST", "/connect/v1/machine/heartbeat"); resp.StatusCode != 401 {
		t.Fatalf("another key's heartbeat: %d", resp.StatusCode)
	}
	peers := decode[struct{ Machines []any }](t, h.machineCall(key, linked.Machine.ID, "GET", "/connect/v1/machine/machines"), 200)
	if len(peers.Machines) != 0 {
		t.Fatalf("peers = %+v", peers)
	}

	// Signing a device out tells the computer to end its sessions.
	devices := decode[struct {
		Devices []struct {
			ID, Name string
			Current  bool
		}
	}](t, h.connectCall(phone, "GET", "/connect/v1/devices", nil), 200)
	var otherID string
	for _, d := range devices.Devices {
		if d.Name == "Other" {
			otherID = d.ID
		}
	}
	if resp := h.connectCall(phone, "DELETE", "/connect/v1/devices/"+otherID, nil); resp.StatusCode != 204 {
		t.Fatalf("revoking: %d", resp.StatusCode)
	}
	if op := <-pc.ops; op.Op != "revoke" || op.Device.ID != otherID {
		t.Fatalf("relay = %+v", op)
	}

	// Unlinking it from the phone tells it, and it's gone.
	if resp := h.connectCall(phone, "DELETE", "/connect/v1/machines/"+linked.Machine.ID, nil); resp.StatusCode != 204 {
		t.Fatalf("unlinking: %d", resp.StatusCode)
	}
	if op := <-pc.ops; op.Op != "unlink" {
		t.Fatalf("relay = %+v", op)
	}
	if e := decode[map[string]string](t, h.machineCall(key, linked.Machine.ID, "POST", "/connect/v1/machine/heartbeat"), 404); e["error"] != "unlinked" {
		t.Fatalf("after unlinking: %v", e)
	}
	list = decode[struct {
		Machines []struct{ ID, Name, URL string }
	}](t, h.connectCall(phone, "GET", "/connect/v1/machines", nil), 200)
	if len(list.Machines) != 0 {
		t.Fatalf("machines after unlinking = %+v", list)
	}
}

func TestConnectRefusesWhatIsntAsked(t *testing.T) {
	h := newTestHub(t)
	session := h.signIn("me@example.com")

	// A redirect that isn't an app's, the hub's own page or a loopback.
	q := url.Values{"client_id": {"x"}, "redirect_uri": {"https://evil.example/cb"}, "code_challenge": {connectproto.Challenge("v")}}
	if resp, _ := send(t, h.browser(session), "GET", h.http.URL+"/connect/oauth/authorize?"+q.Encode()); resp.StatusCode != 400 {
		t.Fatalf("a foreign redirect: %d", resp.StatusCode)
	}
	// A browser that isn't signed in is asked to.
	q.Set("redirect_uri", "http://127.0.0.1:4567/cb")
	resp, body := send(t, h.browser(""), "GET", h.http.URL+"/connect/oauth/authorize?"+q.Encode())
	if resp.StatusCode != 200 || !strings.Contains(body, "Sign in to the hub") {
		t.Fatalf("not signed in: %d %s", resp.StatusCode, body)
	}
	// Another site can't approve for the signed-in browser.
	q.Set("decision", "allow")
	req, _ := http.NewRequest("POST", h.http.URL+"/connect/oauth/authorize", strings.NewReader(q.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	if resp, err := h.browser(session).Do(req); err != nil || resp.StatusCode != 403 {
		t.Fatalf("cross-site approval: %v %v", resp, err)
	}

	// A code can be collected once, with its verifier, by the same key.
	d := h.connectSignIn(session, "Pixel")
	if d.token == "" {
		t.Fatal("no token")
	}
	// A proof can't be spent twice.
	u := h.http.URL + "/connect/v1/me"
	proof, _ := connectproto.DPoPProof(d.key, "GET", u, d.token, time.Now())
	for i, want := range []int{200, 401} {
		if resp := h.do("GET", "/connect/v1/me", "", nil, "Authorization", "DPoP "+d.token, "DPoP", proof); resp.StatusCode != want {
			t.Fatalf("use %d: %d, want %d", i, resp.StatusCode, want)
		}
	}
	// Another user's computer isn't found.
	if e := decode[map[string]string](t, h.connectCall(d, "POST", "/connect/v1/machines/env_000000000000000000000000/bootstrap", nil), 404); e["error"] != "not_found" {
		t.Fatalf("no such computer: %v", e)
	}
}

func TestConnectComputerRelinksToItsEnvironment(t *testing.T) {
	h := newTestHub(t)
	session := h.signIn("me@example.com")
	key, _ := connectproto.NewKey()
	first := h.connectLink(session, key)
	again := h.connectLink(session, key)
	if again.Machine.ID != first.Machine.ID || again.TunnelToken == first.TunnelToken {
		t.Fatalf("first %+v, again %+v", first.Machine, again.Machine)
	}
	if again.ServiceKey != first.ServiceKey {
		t.Fatal("the hub's key changed")
	}
}
