package hub

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/hubapi/connectproto"
	"agentbox/hubapi/connecttest"
)

const ana = "ana@example.com"

type accountHub struct {
	*poolHub
	service *connecttest.Service
	owner   string
	id      string // the hub's entry on ana's account
}

func (h *accountHub) decide(session, page, decision string) (int, string) {
	h.t.Helper()
	u, _ := url.Parse(page)
	form := u.Query()
	form.Set("decision", decision)
	req, _ := http.NewRequest("POST", h.http.URL+u.Path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", h.http.URL)
	res, err := h.browser(session).Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// newAccountHub is a hub on ana's account.
func newAccountHub(t *testing.T, s Store) *accountHub {
	t.Helper()
	svc := connecttest.New()
	t.Cleanup(svc.Close)
	h := &accountHub{poolHub: newPoolHub(t, s), service: svc}
	h.server.AccountServices = []string{svc.URL}
	h.owner = h.claimHub()
	if code, body := h.decide(h.owner, svc.Ask(ana, h.http.URL, "Team"), "allow"); code != 200 || !strings.Contains(body, "can use this hub") {
		t.Fatalf("allowing the account: %d %s", code, body)
	}
	h.id = svc.Hubs(ana)[0]
	return h
}

func (h *poolHub) claimHub() string { return h.testHub.claim() }

type computer struct {
	id  string
	key *ecdsa.PrivateKey
}

func (h *accountHub) computer(name string) computer {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return computer{id: "machine_" + h.service.AddComputer(ana, name), key: k}
}

func (h *accountHub) mint(c computer, name string) (connectproto.Reply, error) {
	_, reply, err := h.service.Relay(h.id, "mint", &connectproto.Device{ID: c.id, Name: name, JKT: connectproto.ClientThumbprint(c.key)})
	return reply, err
}

func (h *accountHub) redeem(k *ecdsa.PrivateKey, credential string) (int, string) {
	h.t.Helper()
	u := h.http.URL + hubapi.PathAccountRedeem
	proof, _ := connectproto.DPoPProof(k, "POST", u, "", time.Now())
	res := h.do("POST", hubapi.PathAccountRedeem, "", hubapi.AccountRedeemRequest{Credential: credential}, "DPoP", proof)
	defer func() { _ = res.Body.Close() }()
	var out struct{ Token, Error string }
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out.Token + out.Error
}

func (h *accountHub) tokenFor(c computer, name string) string {
	h.t.Helper()
	reply, err := h.mint(c, name)
	if err != nil {
		h.t.Fatal(err)
	}
	code, token := h.redeem(c.key, reply.Credential)
	if code != 200 || !strings.HasPrefix(token, hubapi.PoolTokenPrefix) {
		h.t.Fatalf("redeem = %d %s", code, token)
	}
	return token
}

func (h *accountHub) works(token string) bool {
	h.t.Helper()
	return status(h.do("GET", hubapi.PathPoolPools, token, nil)) == 200
}

func TestAccountNeedsTheHubsAdmin(t *testing.T) {
	h := newPoolHub(t, nil)
	svc := connecttest.New()
	t.Cleanup(svc.Close)
	h.server.AccountServices = []string{svc.URL}
	owner := h.claimHub()
	a := &accountHub{poolHub: h, service: svc, owner: owner}
	page := svc.Ask(ana, h.http.URL, "Team")

	// Signed out: it asks to sign in, and comes back.
	if _, body := send(t, h.browser(""), "GET", page); !strings.Contains(body, "Sign in to the hub") {
		t.Fatalf("signed out: %s", body)
	}
	u := User{ID: "usr_bo", Email: "bo@example.com", CreatedAt: time.Now().Add(time.Second)}
	if err := h.store.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	_, bo, err := h.server.newSession(context.Background(), u, "bo")
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := a.decide(bo, page, "allow"); code != http.StatusForbidden || len(svc.Hubs(ana)) != 0 {
		t.Fatalf("another user allowed an account: %d", code)
	}
	if _, body := send(t, h.browser(owner), "GET", page); !strings.Contains(body, "Let ana@example.com use this hub?") {
		t.Fatalf("the page: %s", body)
	}
	if _, body := a.decide(owner, page, "deny"); !strings.Contains(body, "wasn&#39;t allowed") && !strings.Contains(body, "wasn't allowed") || len(svc.Hubs(ana)) != 0 {
		t.Fatalf("denied: %s", body)
	}
	// A form from another site is nobody's word.
	req, _ := http.NewRequest("POST", page, nil)
	req.Header.Set("Origin", "https://evil.example")
	if res, err := h.browser(owner).Do(req); err != nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("another site's form: %v %v", res, err)
	}
	// Nor is a service the hub's operator didn't choose, or a code for a hub elsewhere.
	other := connecttest.New()
	t.Cleanup(other.Close)
	if code, body := a.decide(owner, other.Ask(ana, h.http.URL, "Team"), "allow"); code != 400 || !strings.Contains(body, "--connect-services") || len(other.Asked()) != 0 {
		t.Fatalf("another service: %d %s", code, body)
	}
	elsewhere := strings.Replace(svc.Ask(ana, "https://hub.evil.example", "Team"), "https://hub.evil.example", h.http.URL, 1)
	if code, body := a.decide(owner, elsewhere, "allow"); code != 400 || !strings.Contains(body, "hub.evil.example") {
		t.Fatalf("another hub's code: %d %s", code, body)
	}
	// With everyone an admin, bo may.
	h.server.EveryoneAdmin = true
	if code, body := a.decide(bo, page, "allow"); code != 200 || len(svc.Hubs(ana)) != 1 {
		t.Fatalf("an admin: %d %s", code, body)
	}
	// Until bo's account on the hub goes.
	if code := status(h.do("DELETE", hubapi.PathUsers+"/"+u.ID, owner, nil)); code != 204 || len(svc.Hubs(ana)) != 0 {
		t.Fatalf("removing who added it: %d, on %v", code, svc.Hubs(ana))
	}
}

func TestAccountComputersGetATokenEach(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newAccountHub(t, s)
		desk, laptop := h.computer("Desk"), h.computer("Laptop")
		a, b := h.tokenFor(desk, "Desk"), h.tokenFor(laptop, "Laptop")
		if a == b || !h.works(a) || !h.works(b) {
			t.Fatal("each computer has a token of its own")
		}
		tokens := decode[[]hubapi.PoolToken](t, h.do("GET", hubapi.PathPoolTokens, h.owner, nil), 200)
		var labels []string
		for _, x := range tokens {
			labels = append(labels, x.Label)
		}
		if got := strings.Join(labels, " "); !strings.Contains(got, "Desk") || !strings.Contains(got, "Laptop") {
			t.Fatalf("labels = %s", got)
		}
		// One that asks again keeps what it placed, with another secret.
		p, _ := h.place(a, "one")
		again := h.tokenFor(desk, "Renamed")
		if h.works(a) || status(h.do("GET", hubapi.PathPoolPlacements+"/"+p.ID, again, nil)) != 200 {
			t.Fatal("asking again should replace the secret, not the token")
		}
		if status(h.do("GET", hubapi.PathPoolPlacements+"/"+p.ID, b, nil)) != 404 {
			t.Fatal("another computer of the account sees the placement")
		}
		accounts := decode[[]hubapi.HubAccount](t, h.do("GET", hubapi.PathAccounts, h.owner, nil), 200)
		if len(accounts) != 1 || accounts[0].Email != ana || accounts[0].Computers != 2 {
			t.Fatalf("accounts = %+v", accounts)
		}
	})
}

func TestAccountCredentialIsBoundAndSpentOnce(t *testing.T) {
	h := newAccountHub(t, nil)
	desk := h.computer("Desk")
	reply, err := h.mint(desk, "Desk")
	if err != nil {
		t.Fatal(err)
	}
	thief, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if code, _ := h.redeem(thief, reply.Credential); code != http.StatusForbidden {
		t.Fatalf("another key spent it: %d", code)
	}
	if code, _ := h.redeem(desk.key, reply.Credential); code != 200 {
		t.Fatalf("its own key: %d", code)
	}
	if code, _ := h.redeem(desk.key, reply.Credential); code != http.StatusForbidden {
		t.Fatalf("spent twice: %d", code)
	}
	for _, bad := range []string{"", "x", h.id + ":" + desk.id + ".x", "hub_9:machine_1.x"} {
		if code, _ := h.redeem(desk.key, bad); code != http.StatusForbidden {
			t.Errorf("%q = %d", bad, code)
		}
	}
	// One revoked before it is spent is worth nothing.
	reply, _ = h.mint(desk, "Desk")
	if _, _, err := h.service.Relay(h.id, "revoke", &connectproto.Device{ID: desk.id}); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.redeem(desk.key, reply.Credential); code != http.StatusForbidden {
		t.Fatalf("a revoked computer's credential: %d", code)
	}
}

func TestAccountRelayIsOnlyTheServices(t *testing.T) {
	h := newAccountHub(t, nil)
	now := time.Now()
	good := connectproto.RelayRequest{Iss: h.service.URL, Aud: h.id, Sub: "acct_ana_example.com", Op: "mint", JTI: connectproto.Random(12), Iat: now.Unix(), Exp: now.Add(time.Minute).Unix(),
		Device: &connectproto.Device{ID: "machine_x", JKT: "k"}}
	post := func(body string) int {
		res, err := http.Post(h.http.URL+hubapi.PathAccountRelay, "application/jwt", bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		return status(res)
	}
	stranger, _ := connectproto.NewKey()
	for name, body := range map[string]string{
		"nothing":         "",
		"another's key":   h.service.SignRelay(good, stranger),
		"another account": h.service.SignRelay(func(r connectproto.RelayRequest) connectproto.RelayRequest { r.Sub = "acct_bo"; return r }(good), nil),
		"another hub":     h.service.SignRelay(func(r connectproto.RelayRequest) connectproto.RelayRequest { r.Aud = "hub_other"; return r }(good), nil),
		"an old one": h.service.SignRelay(func(r connectproto.RelayRequest) connectproto.RelayRequest {
			r.Iat, r.Exp = r.Iat-600, r.Exp-600
			return r
		}(good), nil),
	} {
		if code := post(body); code != http.StatusForbidden {
			t.Errorf("%s = %d", name, code)
		}
	}
	signed := h.service.SignRelay(good, nil)
	if code := post(signed); code != 200 {
		t.Fatalf("the service's own = %d", code)
	}
	if code := post(signed); code != http.StatusForbidden {
		t.Fatalf("the same one again = %d", code)
	}
}

func TestAccountAccessEnds(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newAccountHub(t, s)
		desk, laptop := h.computer("Desk"), h.computer("Laptop")
		a, b := h.tokenFor(desk, "Desk"), h.tokenFor(laptop, "Laptop")
		p, _ := h.place(a, "one")
		if said := h.service.Unlink("Desk"); said[0] != "" {
			t.Fatal(said)
		}
		if ended, _ := h.store.Placement(context.Background(), p.ID); h.works(a) || !h.works(b) || ended.Status != hubapi.PoolCancelled {
			t.Fatal("unlinking one computer ends its token and what it placed, and no other's")
		}
		if _, err := h.mint(desk, "Desk"); err != nil {
			t.Fatalf("one that links again: %v", err)
		}
		if said := h.service.RemoveHub(h.id); said != "" {
			t.Fatal(said)
		}
		if h.works(b) || !h.works(h.token) {
			t.Fatal("taking the hub off the account ends its tokens, and no other")
		}
	})
}

// A hub that was off while a computer was unlinked, or it was taken off the
// account, finds out as it starts.
func TestAccountHubThatWasOffAsks(t *testing.T) {
	h := newAccountHub(t, nil)
	desk, laptop := h.computer("Desk"), h.computer("Laptop")
	a, b := h.tokenFor(desk, "Desk"), h.tokenFor(laptop, "Laptop")
	h.sql(`UPDATE connect_account_tokens SET issued_at = ?`, time.Now().Add(-time.Hour).UnixMilli())
	h.service.MoveHub(h.id, "http://127.0.0.1:1") // off
	if said := h.service.Unlink("Desk"); said[0] == "" {
		t.Fatal("the hub was told")
	}
	if !h.works(a) {
		t.Fatal("the hub can't know yet")
	}
	// While it hasn't asked, it takes no account's token; others work.
	h.server.accountsChecking.Store(true)
	if code := status(h.do("GET", hubapi.PathPoolPools, b, nil)); code != 503 || !h.works(h.token) {
		t.Fatalf("before asking = %d", code)
	}
	h.server.accountsChecking.Store(false)
	// A service that is down ends nothing.
	h.service.SetDown(true)
	if err := h.server.checkAccounts(context.Background()); err == nil || !h.works(a) || !h.works(b) {
		t.Fatalf("with the service down: %v", err)
	}
	h.service.SetDown(false)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	h.server.WatchAccounts(ctx)
	for deadline := time.Now().Add(10 * time.Second); h.server.accountsChecking.Load(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it never asked")
		}
	}
	if h.works(a) || !h.works(b) {
		t.Fatal("asking ends the token of the computer that left, and no other")
	}
	h.service.RemoveHub(h.id)
	if err := h.server.checkAccounts(context.Background()); err != nil || h.works(b) {
		t.Fatalf("off the account: %v", err)
	}
	if links, _ := h.store.AccountLinks(context.Background()); len(links) != 0 {
		t.Fatalf("links = %+v", links)
	}
}

func TestAccountTakenOffByTheHubsAdmin(t *testing.T) {
	h := newAccountHub(t, nil)
	desk := h.computer("Desk")
	a := h.tokenFor(desk, "Desk")
	// Revoking one computer's token shuts it out, until the hub is added again.
	tokens, _ := h.store.AccountTokens(context.Background(), h.id)
	if code := status(h.do("DELETE", hubapi.PathPoolTokens+"/"+tokens[0].TokenID, h.owner, nil)); code != 204 || h.works(a) {
		t.Fatalf("revoking = %d", code)
	}
	if _, err := h.mint(desk, "Desk"); err == nil || !strings.Contains(err.Error(), "revoked this computer") {
		t.Fatalf("a computer shut out: %v", err)
	}
	if code, body := h.decide(h.owner, h.service.Ask(ana, h.http.URL, "Team"), "allow"); code != 200 {
		t.Fatalf("adding it again: %d %s", code, body)
	}
	a = h.tokenFor(desk, "Desk")
	if code := status(h.do("DELETE", hubapi.PathAccounts+"/"+h.id, a, nil)); code != 401 {
		t.Fatalf("a pool token took it off: %d", code)
	}
	if code := status(h.do("DELETE", hubapi.PathAccounts+"/"+h.id, h.owner, nil)); code != 204 || h.works(a) || len(h.service.Hubs(ana)) != 0 {
		t.Fatalf("taking it off = %d", code)
	}
}

func TestParseAccountServices(t *testing.T) {
	got, err := ParseAccountServices(" https://connect.example.com/ , http://localhost:8787")
	if err != nil || strings.Join(got, " ") != "https://connect.example.com http://localhost:8787" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"connect.example.com", "http://connect.example.com", "https://x.example/?a=1"} {
		if _, err := ParseAccountServices(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
}
