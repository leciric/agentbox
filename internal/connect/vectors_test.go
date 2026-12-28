package connect

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"agentbox/hubapi/connectproto"
)

// testdata/vectors.json holds messages made by each side of Connect for the
// other to check: "fromService" by connect/src/crypto.ts (WebCrypto), checked
// here; "fromMachine" by this package, checked by connect/test/vectors.test.ts.
// They keep the Worker and the daemon speaking the same formats,
// and a hub.
type vectors struct {
	FromService struct {
		Iat        int64  `json:"iat"`
		ServiceKey string `json:"serviceKey"`
		Relay      string `json:"relay"`
		DPoP       string `json:"dpop"`
		DPoPJKT    string `json:"dpopJKT"`
	} `json:"fromService"`
	// FromPhone is a proof the phone app's own code makes
	// (mobile/src/connection/connect.ts, deterministic ECDSA from key D),
	// which mobile/src/connection/connect.test.ts makes again.
	FromPhone struct {
		Iat  int64  `json:"iat"`
		D    string `json:"d"`
		JTI  string `json:"jti"`
		JKT  string `json:"jkt"`
		DPoP string `json:"dpop"`
	} `json:"fromPhone"`
	FromMachine struct {
		MachineKey string `json:"machineKey"`
		Reply      string `json:"reply"`
		Auth       string `json:"auth"`
	} `json:"fromMachine"`
	// FromHub is a hub on an account's own request to the service, as
	// hub/internal/hub/accounts.go makes it, with its public key.
	FromHub struct {
		HubKey string `json:"hubKey"`
		Auth   string `json:"auth"`
	} `json:"fromHub"`
}

func TestVectorsFromTheService(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	s := v.FromService
	now := time.Unix(s.Iat, 0)
	l := Link{Service: "https://connect.test", ServiceKey: s.ServiceKey, Machine: "m1", Account: "acct_1"}
	r, err := VerifyRelay(s.Relay, l, now, &Nonces{})
	if err != nil || r.Op != "mint" || r.Device == nil || r.Device.Name != "Pixel" {
		t.Fatalf("the Worker's relay request: %+v %v", r, err)
	}
	p, err := VerifyDPoP(s.DPoP, "POST", "https://ab-m1.example.dev/connect/redeem", now, &Nonces{})
	if err != nil || p.JKT != s.DPoPJKT {
		t.Fatalf("a WebCrypto DPoP proof: %+v %v (want jkt %s)", p, err, s.DPoPJKT)
	}

	if os.Getenv("UPDATE_VECTORS") != "" {
		k, _ := NewKey()
		reply, _ := SignReply(k, l, r, Reply{Credential: "cred", ExpiresAt: s.Iat + 120, JKT: "k"}, now)
		auth, _ := Sign(k, TypMachineAuth, map[string]any{"iss": "m1", "aud": "https://connect.test", "htm": "POST",
			"htu": "https://connect.test/v1/machine/heartbeat", "iat": s.Iat, "jti": "jti-auth-0001"})
		v.FromMachine.MachineKey, v.FromMachine.Reply, v.FromMachine.Auth = PublicKey(k), reply, auth
		hub, _ := NewKey()
		v.FromHub.HubKey = PublicKey(hub)
		v.FromHub.Auth, _ = Sign(hub, connectproto.TypHubAuth, map[string]any{"iss": "hub_1", "aud": "https://connect.test", "htm": "GET",
			"htu": "https://connect.test/v1/hub/computers", "iat": s.Iat, "jti": "jti-hub-0001"})
		out, _ := json.MarshalIndent(v, "", "  ")
		if err := os.WriteFile("testdata/vectors.json", append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A computer accepts the phone app's DPoP proof for its redeem address.
func TestVectorsFromThePhone(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	p := v.FromPhone
	got, err := VerifyDPoP(p.DPoP, "POST", "https://ab-m1.example.dev/connect/redeem", time.Unix(p.Iat, 0), &Nonces{})
	if err != nil || got.JKT != p.JKT || got.JTI != p.JTI {
		t.Fatalf("the phone's proof: %+v %v (want jkt %s)", got, err, p.JKT)
	}
}

// A hub's own request is a kind of its own: never taken for a computer's.
func TestVectorsFromAHub(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	var p struct{ Iss, Htu string }
	if err := connectproto.Verify(v.FromHub.Auth, connectproto.TypHubAuth, v.FromHub.HubKey, &p); err != nil || p.Iss != "hub_1" {
		t.Fatalf("a hub's request: %+v %v", p, err)
	}
	if err := connectproto.Verify(v.FromHub.Auth, connectproto.TypMachineAuth, v.FromHub.HubKey, &p); err == nil {
		t.Fatal("a hub's request passed for a computer's")
	}
}
