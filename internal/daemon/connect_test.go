package daemon

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/state"
)

const connectHost = "ab-m1abcdefgh.example.dev"

// fakeConnect is the hosted service, as far as a machine sees it.
type fakeConnect struct {
	srv      *httptest.Server
	key      ed25519.PrivateKey
	mu       sync.Mutex
	machine  string // the machine's public key, once it asked to link
	unlinked bool
	gone     bool // answers heartbeats with "unlinked"
}

func newFakeConnect(t *testing.T) *fakeConnect {
	t.Helper()
	k, err := connect.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeConnect{key: k}
	polls := 0
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/link":
			f.machine = body["publicKey"]
			_ = json.NewEncoder(w).Encode(connect.LinkStarted{LinkID: "l1", UserCode: "BCDF-GHJK", VerificationURI: f.srv.URL + "/link?code=BCDF-GHJK", Interval: 1, ExpiresIn: 600})
		case "POST /v1/link/token":
			if polls++; polls == 1 {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"authorization_pending"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(connect.Linked{
				Machine: connect.Machine{ID: "m1abcdefgh", Hostname: connectHost}, Account: connect.Account{ID: "acct_1", Email: "ana@example.com", Name: "Ana"},
				TunnelToken: "the-tunnel-token", ServiceKey: connect.PublicKey(f.key), Service: f.srv.URL,
			})
		case "POST /v1/machine/heartbeat", "DELETE /v1/machine":
			auth := strings.TrimPrefix(r.Header.Get("Authorization"), "AgentBox-Machine ")
			var p map[string]any
			if err := connect.Verify(auth, connect.TypMachineAuth, f.machine, &p); err != nil {
				w.WriteHeader(401)
				return
			}
			if f.gone {
				w.WriteHeader(404)
				_, _ = io.WriteString(w, `{"error":"unlinked"}`)
				return
			}
			if r.Method == http.MethodDelete {
				f.unlinked = true
				w.WriteHeader(204)
				return
			}
			_ = json.NewEncoder(w).Encode(connect.Self{Machine: connect.Machine{ID: "m1abcdefgh"}, Account: &connect.Account{ID: "acct_1", Email: "ana@example.com", Name: "Ana"}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeConnect) link() connect.Link {
	return connect.Link{Service: f.srv.URL, ServiceKey: connect.PublicKey(f.key), Machine: "m1abcdefgh", Account: "acct_1"}
}

// linkedDaemon is a daemon signed in to the fake service, its tunnel up.
func linkedDaemon(t *testing.T) (testDaemon, *fakeConnect, string, string) {
	t.Helper()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	f := newFakeConnect(t)
	dir, find := fakeCloudflared(t)
	port := freePort(t)
	d.srv.connect.mu.Lock()
	d.srv.connect.cloudflared, d.srv.connect.port = find, port
	d.srv.connect.mu.Unlock()
	ctx := context.Background()
	st, err := d.client.LinkConnect(ctx, api.ConnectLinkRequest{Service: f.srv.URL, Name: "Desk"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Link == nil || st.Link.UserCode != "BCDF-GHJK" || st.Linked {
		t.Fatalf("a sign-in in progress: %+v", st)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		st, err = d.client.Connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Linked && st.Tunnel == "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never linked with its tunnel up: %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st.Hostname != connectHost || st.Account.Email != "ana@example.com" || st.Link != nil {
		t.Fatalf("linked: %+v", st)
	}
	token, _ := os.ReadFile(filepath.Join(dir, "token"))
	if string(token) != "the-tunnel-token" {
		t.Fatalf("cloudflared ran with the token %q", token)
	}
	return d, f, fmt.Sprintf("http://127.0.0.1:%d", port), dir
}

func connectPost(t *testing.T, origin, path, body string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, origin+path, strings.NewReader(body))
	req.Host = connectHost
	req.Header.Set("Cf-Connecting-IP", "203.0.113.9")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// mint asks the machine for a credential for dev, as the service does, and
// checks the machine's signed answer.
func mint(t *testing.T, f *fakeConnect, d testDaemon, origin string, dev *connect.TestDevice) connect.Reply {
	t.Helper()
	msg, req := connect.TestRelay(f.key, f.link(), "mint", &connect.Device{ID: "dev_1", Name: "Pixel", JKT: dev.JKT()}, time.Now())
	resp, body := connectPost(t, origin, "/connect/relay", msg, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("mint: %d %s", resp.StatusCode, body)
	}
	var reply connect.Reply
	if err := connect.Verify(body, connect.TypReply, f.machine, &reply); err != nil {
		t.Fatalf("the answer isn't the machine's: %v", err)
	}
	if reply.InReplyTo != req.JTI || reply.JKT != dev.JKT() || reply.Credential == "" || reply.Iss != "m1abcdefgh" {
		t.Fatalf("the answer: %+v", reply)
	}
	_ = d
	return reply
}

func redeem(t *testing.T, origin string, dev *connect.TestDevice, cred string) (*http.Response, string) {
	t.Helper()
	return connectPost(t, origin, "/connect/redeem", fmt.Sprintf(`{"credential":%q,"bearer":true}`, cred),
		map[string]string{"DPoP": dev.Proof("POST", "https://"+connectHost+"/connect/redeem", time.Now())})
}

func TestConnectLinksMintsAndRedeems(t *testing.T) {
	t.Parallel()
	d, f, origin, _ := linkedDaemon(t)
	ctx := context.Background()
	dev := connect.NewTestDevice()
	reply := mint(t, f, d, origin, dev)

	// Another key can't spend it.
	if resp, body := redeem(t, origin, connect.NewTestDevice(), reply.Credential); resp.StatusCode != 403 {
		t.Fatalf("another key spent the credential: %d %s", resp.StatusCode, body)
	}
	resp, body := redeem(t, origin, dev, reply.Credential)
	if resp.StatusCode != 200 {
		t.Fatalf("redeem: %d %s", resp.StatusCode, body)
	}
	var sess api.LANSession
	_ = json.Unmarshal([]byte(body), &sess)
	if sess.Token == "" || sess.Phone.Name != "Pixel" || !sess.Phone.Connect {
		t.Fatalf("the session: %+v", sess)
	}
	// Once only.
	if resp, _ := redeem(t, origin, dev, reply.Credential); resp.StatusCode != 403 {
		t.Fatalf("the credential was spent twice: %d", resp.StatusCode)
	}
	// The session works over the tunnel, with chatting on the network off.
	req, _ := http.NewRequest(http.MethodGet, origin+"/lan/session", nil)
	req.Host = connectHost
	req.Header.Set("Authorization", "Bearer "+sess.Token)
	got, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = got.Body.Close()
	if got.StatusCode != 200 {
		t.Fatalf("the session over the tunnel: %d", got.StatusCode)
	}
	if on, _ := d.srv.store.Flag(ctx, state.SettingLAN); on {
		t.Fatal("linking turned chatting on the network on")
	}

	// A replayed relay request is refused.
	msg, _ := connect.TestRelay(f.key, f.link(), "mint", &connect.Device{ID: "dev_1", JKT: dev.JKT()}, time.Now())
	connectPost(t, origin, "/connect/relay", msg, nil)
	if resp, _ := connectPost(t, origin, "/connect/relay", msg, nil); resp.StatusCode != 403 {
		t.Fatalf("a replayed relay request: %d", resp.StatusCode)
	}

	// The service revoking the device ends its session here.
	msg, _ = connect.TestRelay(f.key, f.link(), "revoke", &connect.Device{ID: "dev_1", JKT: dev.JKT()}, time.Now())
	if resp, body := connectPost(t, origin, "/connect/relay", msg, nil); resp.StatusCode != 200 {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	if _, err := d.srv.store.PhoneByToken(ctx, sess.Token); err == nil {
		t.Fatal("the revoked device's session is still there")
	}
}

func TestConnectNewDevicesWaitForApproval(t *testing.T) {
	t.Parallel()
	d, f, origin, _ := linkedDaemon(t)
	ctx := context.Background()
	yes := true
	if _, err := d.client.UpdateConnect(ctx, api.UpdateConnectRequest{RequireApproval: &yes}); err != nil {
		t.Fatal(err)
	}
	dev := connect.NewTestDevice()
	reply := mint(t, f, d, origin, dev)
	if reply.Approval == nil || reply.Approval.Code == "" {
		t.Fatalf("no approval asked: %+v", reply)
	}
	resp, body := redeem(t, origin, dev, reply.Credential)
	var refusal api.ConnectRedeemRefusal
	_ = json.Unmarshal([]byte(body), &refusal)
	if resp.StatusCode != 403 || !refusal.ApprovalRequired || refusal.ApprovalCode != reply.Approval.Code {
		t.Fatalf("redeemed before approval: %d %s", resp.StatusCode, body)
	}
	st, _ := d.client.Connect(ctx)
	if len(st.Pending) != 1 || st.Pending[0].Name != "Pixel" {
		t.Fatalf("pending: %+v", st.Pending)
	}
	if _, err := d.client.ApproveConnect(ctx, strings.ToLower(strings.ReplaceAll(reply.Approval.Code, "-", ""))); err != nil {
		t.Fatal(err)
	}
	if resp, body := redeem(t, origin, dev, reply.Credential); resp.StatusCode != 200 {
		t.Fatalf("redeem after approval: %d %s", resp.StatusCode, body)
	}
	// Approved once, the key needs no approval again.
	if again := mint(t, f, d, origin, dev); again.Approval != nil {
		t.Fatalf("an approved key asked again: %+v", again)
	}
	st, _ = d.client.Connect(ctx)
	if len(st.Approved) != 1 || len(st.Pending) != 0 {
		t.Fatalf("after approval: %+v", st)
	}
}

func TestConnectSignOut(t *testing.T) {
	t.Parallel()
	d, f, origin, dir := linkedDaemon(t)
	ctx := context.Background()
	dev := connect.NewTestDevice()
	resp, body := redeem(t, origin, dev, mint(t, f, d, origin, dev).Credential)
	if resp.StatusCode != 200 {
		t.Fatalf("redeem: %s", body)
	}
	// A QR code phone isn't touched.
	if _, _, err := d.srv.store.AddPhone(ctx, "QR phone"); err != nil {
		t.Fatal(err)
	}
	st, err := d.client.UnlinkConnect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Linked || st.Error != "" || st.Tunnel != "off" {
		t.Fatalf("after signing out: %+v", st)
	}
	f.mu.Lock()
	unlinked := f.unlinked
	f.mu.Unlock()
	if !unlinked {
		t.Fatal("the service wasn't told")
	}
	phones, _ := d.srv.store.Phones(ctx)
	if len(phones) != 1 || phones[0].Name != "QR phone" {
		t.Fatalf("phones after signing out: %+v", phones)
	}
	waitFor(t, "cloudflared to stop", func() bool { _, err := os.Stat(filepath.Join(dir, "stopped")); return err == nil })
}

func TestConnectUnlinkedElsewhere(t *testing.T) {
	t.Parallel()
	d, f, _, _ := linkedDaemon(t)
	f.mu.Lock()
	f.gone = true
	f.mu.Unlock()
	d.srv.connectHeartbeat(context.Background())
	st, _ := d.client.Connect(context.Background())
	if st.Linked || !strings.Contains(st.Error, "unlinked") {
		t.Fatalf("after the service forgot it: %+v", st)
	}
}

func TestConnectRefusesAPlainHTTPService(t *testing.T) {
	t.Parallel()
	for raw, ok := range map[string]bool{
		"https://connect.useagentbox.dev": true, "http://127.0.0.1:8787": true, "http://localhost:8787": true,
		"http://connect.example.com": false, "https://x.dev/path": false, "nonsense": false,
	} {
		if err := validService(raw); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if normalCode(" bcd123 ") != "BCD-123" || normalCode("BCD-123") != "BCD-123" {
		t.Error("approval codes aren't read as typed")
	}
}
