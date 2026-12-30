package daemon

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi/connectproto"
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
	// other answers what this fake doesn't: the account's other computers.
	other http.HandlerFunc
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
			if f.other != nil {
				f.other(w, r)
				return
			}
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
	return linkedDaemonOn(t, fakeIncus)
}

// linkedDaemonOn is linkedDaemon with the fake Incus it runs on.
func linkedDaemonOn(t *testing.T, incus string, config ...testConfig) (testDaemon, *fakeConnect, string, string) {
	t.Helper()
	d := startTestDaemon(t, t.TempDir(), incus, config...)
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
	deadline := time.Now().Add(patience)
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
	resp, b, err := connectSend(origin, path, body, header)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

// connectSend is connectPost for a fake service's handler, which may still be
// asked as the test ends and its daemons stop: it answers the error.
func connectSend(origin, path, body string, header map[string]string) (*http.Response, string, error) {
	req, err := http.NewRequest(http.MethodPost, origin+path, strings.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Host = connectHost
	req.Header.Set("Cf-Connecting-IP", "203.0.113.9")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return resp, string(b), err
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

// The account deleted on the service's page: the app opens that page, and the
// service's unlink signs this machine out, its own data untouched.
func TestConnectAccountDeleted(t *testing.T) {
	t.Parallel()
	d, f, origin, dir := linkedDaemon(t)
	ctx := context.Background()
	discovery := `{"issuer":"x"}`
	f.mu.Lock()
	f.other = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/agentbox-connect" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, discovery)
	}
	f.mu.Unlock()
	// A service from before accounts could be deleted.
	if got, err := d.client.ConnectDeletion(ctx); err != nil || got.URL != "" || got.Unsupported != api.ConnectDeletionOld {
		t.Fatalf("an older service: %+v, %v", got, err)
	}
	set := func(s string) { f.mu.Lock(); discovery = s; f.mu.Unlock() }
	set(`{"account_deletion_endpoint":"https://evil.example/delete-account"}`)
	if got, err := d.client.ConnectDeletion(ctx); err == nil {
		t.Fatalf("a page of another site: %+v", got)
	}
	set(`{"account_deletion_endpoint":"` + f.srv.URL + `/delete-account"}`)
	if got, err := d.client.ConnectDeletion(ctx); err != nil || got.URL != f.srv.URL+"/delete-account?account=acct_1" {
		t.Fatalf("the page: %+v, %v", got, err)
	}
	dev := connect.NewTestDevice()
	if resp, body := redeem(t, origin, dev, mint(t, f, d, origin, dev).Credential); resp.StatusCode != 200 {
		t.Fatalf("redeem: %s", body)
	}
	if _, _, err := d.srv.store.AddPhone(ctx, "QR phone"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	msg, err := connect.Sign(f.key, connect.TypRelay, connectproto.RelayRequest{Iss: f.srv.URL, Aud: "m1abcdefgh", Sub: "acct_1", Op: "unlink",
		Reason: connectproto.ReasonAccountDeleted, JTI: connect.Random(12), Iat: now, Exp: now + 60})
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := connectPost(t, origin, "/connect/relay", msg, nil); resp.StatusCode != 200 {
		t.Fatalf("relay: %s", body)
	}
	waitFor(t, "this machine to be signed out", func() bool {
		st, _ := d.client.Connect(ctx)
		return !st.Linked && st.Tunnel == "off" && strings.Contains(st.Error, "account was deleted")
	})
	waitFor(t, "cloudflared to stop", func() bool { _, err := os.Stat(filepath.Join(dir, "stopped")); return err == nil })
	phones, _ := d.srv.store.Phones(ctx)
	if len(phones) != 1 || phones[0].Name != "QR phone" {
		t.Fatalf("phones after it: %+v", phones)
	}
}

func TestConnectRefusesAPlainHTTPService(t *testing.T) {
	t.Parallel()
	for raw, ok := range map[string]bool{
		"https://connect.useagentbox.dev": true, "http://127.0.0.1:8787": true, "http://localhost:8787": true,
		"http://connect.example.com": false, "https://hub.example.com/connect": true, "https://x.dev/?q=1": false, "https://u:p@x.dev": false, "nonsense": false,
	} {
		if err := validService(raw); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if normalCode(" bcd123 ") != "BCD-123" || normalCode("BCD-123") != "BCD-123" {
		t.Error("approval codes aren't read as typed")
	}
}

// TestConnectOpensTheAccountsOtherComputers has computer A open computer B
// as the desktop app does: A lists B through the service, gets a credential
// bound to its own P-256 key that B mints, redeems it with B, and keeps the
// session; once B asks for approval, A shows the code until it's approved;
// a session B ends is asked for again.
func TestConnectOpensTheAccountsOtherComputers(t *testing.T) {
	t.Parallel()
	b, fb, originB, _ := linkedDaemon(t)
	a, fa, _, _ := linkedDaemon(t)
	ctx := context.Background()
	var minted []connect.Device
	fa.other = func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "AgentBox-Machine ")
		var p map[string]any
		if err := connect.Verify(auth, connect.TypMachineAuth, fa.machine, &p); err != nil {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/machine/machines":
			_ = json.NewEncoder(w).Encode(map[string]any{"machines": []connect.Peer{{ID: "m2", Name: "Laptop", Hostname: connectHost, URL: "https://" + connectHost, LastSeenAt: time.Now().Unix()}}})
		case "POST /v1/machine/machines/m2/bootstrap":
			proof, err := connect.VerifyDPoP(r.Header.Get("DPoP"), http.MethodPost, fa.srv.URL+r.URL.Path, time.Now(), &connect.Nonces{})
			if err != nil {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"error":"invalid_dpop_proof"}`)
				return
			}
			dev := connect.Device{ID: "machine_m1abcdefgh", Name: "Desk", JKT: proof.JKT}
			minted = append(minted, dev)
			msg, _ := connect.TestRelay(fb.key, fb.link(), "mint", &dev, time.Now())
			resp, body := connectPost(t, originB, "/connect/relay", msg, nil)
			var reply connect.Reply
			if resp.StatusCode != 200 || connect.Verify(body, connect.TypReply, fb.machine, &reply) != nil {
				w.WriteHeader(502)
				return
			}
			out := connect.Bootstrap{Credential: reply.Credential, ExpiresAt: reply.ExpiresAt, RedeemURL: "https://" + connectHost + "/connect/redeem"}
			if reply.Approval != nil {
				out.ApprovalRequired, out.ApprovalCode = true, reply.Approval.Code
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}
	// A reaches B's tunnel address at B's listener.
	target, _ := url.Parse(originB)
	a.srv.connect.mu.Lock()
	a.srv.connect.http = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, connectHost+":") {
			addr = target.Host
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}}
	a.srv.connect.mu.Unlock()
	httpsToHTTP(a.srv.connect.http, connectHost)

	list, err := a.client.ConnectMachines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Machines) != 1 || list.Machines[0].Name != "Laptop" || list.Machines[0].Connected {
		t.Fatalf("the other computers: %+v", list)
	}
	open, err := a.client.OpenConnectMachine(ctx, "m2")
	if err != nil {
		t.Fatal(err)
	}
	if open.URL != "https://"+connectHost || open.Token == "" {
		t.Fatalf("opened: %+v", open)
	}
	p, err := b.srv.store.PhoneByToken(ctx, open.Token)
	if err != nil || p.Name != "Desk" {
		t.Fatalf("B's session for A: %+v %v", p, err)
	}
	// Again: the same session, with nothing minted.
	again, err := a.client.OpenConnectMachine(ctx, "m2")
	if err != nil || again.Token != open.Token || len(minted) != 1 {
		t.Fatalf("opened again: %+v %v (%d minted)", again, err, len(minted))
	}
	if list, _ := a.client.ConnectMachines(ctx); !list.Machines[0].Connected {
		t.Fatalf("not connected: %+v", list)
	}

	// B ends the session and asks for approval: A shows B's code until
	// someone there approves it, then gets a new session.
	if err := b.srv.store.RemovePhone(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := b.client.UpdateConnect(ctx, api.UpdateConnectRequest{RequireApproval: &yes}); err != nil {
		t.Fatal(err)
	}
	waiting, err := a.client.OpenConnectMachine(ctx, "m2")
	if err != nil || waiting.ApprovalCode == "" || waiting.Token != "" {
		t.Fatalf("waiting for approval: %+v %v", waiting, err)
	}
	if list, _ := a.client.ConnectMachines(ctx); list.Machines[0].ApprovalCode != waiting.ApprovalCode || list.Machines[0].Connected {
		t.Fatalf("the list while waiting: %+v", list)
	}
	if _, err := b.client.ApproveConnect(ctx, waiting.ApprovalCode); err != nil {
		t.Fatal(err)
	}
	after, err := a.client.OpenConnectMachine(ctx, "m2")
	if err != nil || after.Token == "" || after.Token == open.Token || len(minted) != 2 {
		t.Fatalf("after approval: %+v %v (%d minted)", after, err, len(minted))
	}
	if minted[0].JKT != minted[1].JKT {
		t.Fatal("A's key changed between credentials")
	}

	// Signing A out forgets its sessions with the others.
	if _, err := a.client.UnlinkConnect(ctx); err != nil {
		t.Fatal(err)
	}
	if peers := a.srv.connectPeers(ctx); len(peers) != 0 {
		t.Fatalf("sessions kept after signing out: %+v", peers)
	}
}

// httpsToHTTP makes c speak plain HTTP to host's https:// addresses, as the
// tunnel does in front of a machine's listener.
func httpsToHTTP(c *http.Client, host string) {
	next := c.Transport
	c.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == host && r.URL.Scheme == "https" {
			r = r.Clone(r.Context())
			r.URL.Scheme = "http"
			r.Header.Set("Cf-Connecting-IP", "203.0.113.10")
		}
		return next.RoundTrip(r)
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
