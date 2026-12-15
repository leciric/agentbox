package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"agentbox/internal/api"
)

// A phone's client finds out which computer answers at an address, and that
// it is the one that paired it, before it sends its token there; the session
// says which routes the computer is reached at.
func TestComputerHelloAndRoutes(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	d.srv.lan.mu.Lock()
	d.srv.lan.own = true
	d.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	d.srv.lan.mu.Unlock()
	port := freePort(t)
	on := true
	if _, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port}); err != nil {
		t.Fatal(err)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	pairing, err := d.client.PairLAN(ctx)
	if err != nil {
		t.Fatal(err)
	}
	app := &phoneClient{t: t, base: base, http: &http.Client{Timeout: 10 * time.Second}}
	body, _ := json.Marshal(api.LANPairRequest{Secret: secretOf(t, pairing), Name: "iPhone", Bearer: true})
	code, out := app.do("POST", "/lan/pair", string(body))
	if code != http.StatusOK {
		t.Fatalf("pairing = %d %s", code, out)
	}
	var session api.LANSession
	if err := json.Unmarshal([]byte(out), &session); err != nil {
		t.Fatal(err)
	}
	c := session.Computer
	if c == nil || c.ID == "" || c.Name == "" {
		t.Fatalf("the pairing's answer names no computer: %+v", c)
	}
	if len(c.Routes) != 1 || c.Routes[0] != (api.ComputerRoute{Kind: api.RouteLAN, URL: base}) {
		t.Errorf("routes = %+v, want the LAN address %s", c.Routes, base)
	}

	hello := func(query string) (int, api.ComputerHello) {
		t.Helper()
		code, out := app.do("GET", "/lan/hello"+query, "")
		var h api.ComputerHello
		_ = json.Unmarshal([]byte(out), &h)
		return code, h
	}
	if code, h := hello(""); code != http.StatusOK || h.ID != c.ID || h.Proof != "" {
		t.Errorf("an anonymous hello = %d %+v", code, h)
	}
	nonce := "0123456789abcdef0123"
	sum := sha256.Sum256([]byte(session.Token))
	want := api.HelloProof(hex.EncodeToString(sum[:]), c.ID, nonce)
	if code, h := hello("?phone=" + session.Phone.ID + "&nonce=" + nonce); code != http.StatusOK || h.Proof != want {
		t.Errorf("the phone's hello = %d %+v, want proof %s", code, h, want)
	}
	if code, h := hello("?phone=nope&nonce=" + nonce); code != http.StatusOK || h.Proof != "" {
		t.Errorf("a hello for no phone = %d %+v, want no proof", code, h)
	}
	if code, _ := hello("?phone=" + session.Phone.ID + "&nonce=short"); code != http.StatusBadRequest {
		t.Errorf("a hello with a short nonce = %d", code)
	}
	// The ID is kept: the same in the session asked for later.
	auth := []string{"Authorization", "Bearer " + session.Token}
	code, out = app.do("GET", "/lan/session", "", auth...)
	var again api.LANSession
	if err := json.Unmarshal([]byte(out), &again); err != nil || code != http.StatusOK || again.Computer == nil || again.Computer.ID != c.ID {
		t.Errorf("GET /lan/session = %d %s, want computer %s", code, out, c.ID)
	}
}

func TestOriginOf(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"http://192.168.1.20:7780/":            "http://192.168.1.20:7780",
		"https://ab-1.useagentbox.dev/x?y#z":   "https://ab-1.useagentbox.dev",
		"ftp://example.com":                    "",
		"not a url":                            "",
		"http://[fd7a:115c:a1e0::1]:7780/pair": "http://[fd7a:115c:a1e0::1]:7780",
	} {
		if got := originOf(in); got != want {
			t.Errorf("originOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// The clients compute the same proof (desktop/src/shared/computers/hello.test.ts).
func TestHelloProofVector(t *testing.T) {
	t.Parallel()
	sum := sha256.Sum256([]byte("tok"))
	if got := api.HelloProof(hex.EncodeToString(sum[:]), "comp-1", "n"); got != "a7c0ad5315747f2c3d9e03cd369e811aa1999c8671f30c5b12535ef24638b569" {
		t.Errorf("HelloProof = %s", got)
	}
}
