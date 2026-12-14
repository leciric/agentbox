package connect

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testLink(t *testing.T) (Link, func(op string, d *Device, now time.Time) (string, RelayRequest)) {
	t.Helper()
	svc, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	l := Link{Service: "https://connect.test", ServiceKey: PublicKey(svc), Machine: "m1", Account: "acct_1"}
	return l, func(op string, d *Device, now time.Time) (string, RelayRequest) { return TestRelay(svc, l, op, d, now) }
}

func TestRelayIsCheckedForWhoWhatAndWhen(t *testing.T) {
	t.Parallel()
	l, relay := testLink(t)
	now := time.Now()
	var seen Nonces
	msg, _ := relay("mint", &Device{ID: "d", JKT: "k"}, now)
	r, err := VerifyRelay(msg, l, now, &seen)
	if err != nil || r.Op != "mint" || r.Device.JKT != "k" {
		t.Fatalf("a good request: %+v, %v", r, err)
	}
	if _, err := VerifyRelay(msg, l, now, &seen); err == nil || !strings.Contains(err.Error(), "seen before") {
		t.Fatalf("a replay was taken: %v", err)
	}
	for name, l2 := range map[string]Link{
		"another machine": {Service: l.Service, ServiceKey: l.ServiceKey, Machine: "m2", Account: l.Account},
		"another account": {Service: l.Service, ServiceKey: l.ServiceKey, Machine: l.Machine, Account: "acct_2"},
		"another service": {Service: "https://evil.test", ServiceKey: l.ServiceKey, Machine: l.Machine, Account: l.Account},
	} {
		fresh, _ := relay("mint", nil, now)
		if _, err := VerifyRelay(fresh, l2, now, &Nonces{}); err == nil {
			t.Errorf("a request for %s was taken", name)
		}
	}
	old, _ := relay("mint", nil, now.Add(-5*time.Minute))
	if _, err := VerifyRelay(old, l, now, &Nonces{}); err == nil {
		t.Error("an expired request was taken")
	}
	// Signed by someone else.
	other, _ := NewKey()
	forged, _ := TestRelay(other, l, "mint", nil, now)
	if _, err := VerifyRelay(forged, l, now, &Nonces{}); err == nil {
		t.Error("a forged request was taken")
	}
}

func TestKindsCantBeSwapped(t *testing.T) {
	t.Parallel()
	k, _ := NewKey()
	msg, _ := Sign(k, TypReply, map[string]string{"iss": "m1"})
	var out map[string]any
	if err := Verify(msg, TypRelay, PublicKey(k), &out); err == nil {
		t.Fatal("a reply passed for a relay request")
	}
	if err := Verify(msg, TypReply, PublicKey(k), &out); err != nil || out["iss"] != "m1" {
		t.Fatalf("a reply didn't verify: %v", err)
	}
}

func TestDPoP(t *testing.T) {
	t.Parallel()
	d := NewTestDevice()
	now := time.Now()
	var seen Nonces
	url := "https://ab-x.example.dev/connect/redeem"
	p := d.Proof("POST", url, now)
	got, err := VerifyDPoP(p, "POST", url, now, &seen)
	if err != nil || got.JKT != d.JKT() {
		t.Fatalf("a good proof: %+v %v", got, err)
	}
	if _, err := VerifyDPoP(p, "POST", url, now, &seen); err == nil {
		t.Error("a replayed proof was taken")
	}
	cases := map[string]string{
		"another address": d.Proof("POST", "https://ab-y.example.dev/connect/redeem", now),
		"another method":  d.Proof("GET", url, now),
		"too old":         d.Proof("POST", url, now.Add(-10*time.Minute)),
		"none":            "",
	}
	for name, proof := range cases {
		if _, err := VerifyDPoP(proof, "POST", url, now, &Nonces{}); err == nil {
			t.Errorf("a proof for %s was taken", name)
		}
	}
	// A signature that isn't the key's.
	parts := strings.Split(d.Proof("POST", url, now), ".")
	other := strings.Split(NewTestDevice().Proof("POST", url, now), ".")
	if _, err := VerifyDPoP(parts[0]+"."+parts[1]+"."+other[2], "POST", url, now, &Nonces{}); err == nil {
		t.Error("a proof with another key's signature was taken")
	}
}

func TestClientLinksAndSignsItsRequests(t *testing.T) {
	t.Parallel()
	key, _ := NewKey()
	var srv *httptest.Server
	polls := 0
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/v1/link":
			if body["publicKey"] != PublicKey(key) || len(body["codeChallenge"]) != 43 {
				http.Error(w, "bad", 400)
				return
			}
			_ = json.NewEncoder(w).Encode(LinkStarted{LinkID: "l1", UserCode: "ABCD-EFGH", Interval: 1, ExpiresIn: 60})
		case "/v1/link/token":
			if polls++; polls == 1 {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(Linked{Machine: Machine{ID: "m1", Hostname: "ab-m1.example.dev"}, TunnelToken: "tok"})
		case "/v1/machine/heartbeat":
			auth := strings.TrimPrefix(r.Header.Get("Authorization"), "AgentBox-Machine ")
			var p map[string]any
			if err := Verify(auth, TypMachineAuth, PublicKey(key), &p); err != nil || p["htu"] != srv.URL+"/v1/machine/heartbeat" || p["aud"] != srv.URL {
				w.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(w).Encode(Self{Machine: Machine{ID: "m1"}})
		case "/v1/machine":
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":"unlinked","message":"gone"}`))
		}
	}))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	c := &Client{Service: srv.URL}
	started, verifier, err := c.StartLink(ctx, key, "Desk", "1.0")
	if err != nil || started.UserCode != "ABCD-EFGH" {
		t.Fatalf("StartLink: %+v %v", started, err)
	}
	if _, err := c.FinishLink(ctx, started.LinkID, verifier); !errors.Is(err, ErrPending) {
		t.Fatalf("a pending link: %v", err)
	}
	linked, err := c.FinishLink(ctx, started.LinkID, verifier)
	if err != nil || linked.TunnelToken != "tok" {
		t.Fatalf("FinishLink: %+v %v", linked, err)
	}
	c.Key, c.Machine = key, "m1"
	if _, err := c.Heartbeat(ctx, "Desk", "1.0"); err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	// Unlinking a machine the service no longer knows is done.
	if err := c.Unlink(ctx); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
}
