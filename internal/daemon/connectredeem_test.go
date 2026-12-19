package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi/connectproto"
	"agentbox/internal/connect"
)

// The phone's address on the home network and on the internet are one and
// the same IPv6 address (no NAT), as the user's phone was on 15 Dec 2026.
const phoneIPv6 = "2804:1b1:fa02:8041:e6a8:d56e:f417:8780"

// tunnelGet is a GET through the Connect tunnel from addr, as cloudflared
// passes it on.
func tunnelGet(t *testing.T, origin, path, addr string, header map[string]string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, origin+path, nil)
	req.Host = connectHost
	req.Header.Set("Cf-Connecting-IP", addr)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func redeemFrom(t *testing.T, origin, addr, htu string, dev *connect.TestDevice, cred string) (*http.Response, string) {
	t.Helper()
	return connectPost(t, origin, "/connect/redeem", `{"credential":"`+cred+`","bearer":true}`,
		map[string]string{"Cf-Connecting-IP": addr, "DPoP": dev.Proof("POST", htu, time.Now())})
}

func waitLog(t *testing.T, log *syncBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(log.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("the log never said %q:\n%s", want, log.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A phone whose stale token failed on this computer from its address (over
// the network, or the phone page) still redeems an AgentBox Connect
// credential from that address: Connect counts its own wrong credentials
// only. Before, the two shared one bucket, and every redeem was "too many
// wrong attempts to pair" with nothing in the log.
func TestConnectRedeemIsntHeldBackByThePhonesOtherFailures(t *testing.T) {
	t.Parallel()
	d, f, origin, _ := linkedDaemon(t)
	for range d.srv.lan.limiter.PerAddr + 5 {
		tunnelGet(t, origin, "/lan/session", phoneIPv6, map[string]string{"Authorization": "Bearer a-token-this-computer-forgot"})
	}
	if code := tunnelGet(t, origin, "/lan/session", phoneIPv6, map[string]string{"Authorization": "Bearer a-token-this-computer-forgot"}); code != http.StatusTooManyRequests {
		t.Fatalf("the stale token, again and again = %d; want the network's own limit, 429", code)
	}
	dev := connect.NewTestDevice()
	reply := mint(t, f, d, origin, dev)
	if resp, body := redeemFrom(t, origin, phoneIPv6, "https://"+connectHost+"/connect/redeem", dev, reply.Credential); resp.StatusCode != 200 {
		t.Fatalf("redeem from the same address: %d %s", resp.StatusCode, body)
	}
}

// And once redeemed, the phone's session through the tunnel works from that
// same address: its hello and its own token are never held back by the
// stale token's failures, which only the stale token goes on paying for.
// Before, the redeem worked and everything after it got 429 ("too many
// wrong attempts"): the phone on its home Wi-Fi never connected, and on
// mobile data, from another address, it did (agent-1123).
func TestConnectSessionIsntHeldBackByThePhonesOtherFailures(t *testing.T) {
	t.Parallel()
	log := &syncBuffer{}
	d, f, origin, _ := linkedDaemonOn(t, fakeIncus, testConfig{log: log})
	stale := map[string]string{"Authorization": "Bearer a-token-this-computer-forgot"}
	for range d.srv.lan.limiter.PerAddr + 5 {
		tunnelGet(t, origin, "/lan/session", phoneIPv6, stale)
	}
	if code := tunnelGet(t, origin, "/lan/session", phoneIPv6, stale); code != http.StatusTooManyRequests {
		t.Fatalf("the stale token, again and again = %d; want 429", code)
	}
	waitLog(t, log, "phones: refused a token this computer doesn't know, from "+phoneIPv6+" (/lan/session)")
	dev := connect.NewTestDevice()
	reply := mint(t, f, d, origin, dev)
	resp, body := redeemFrom(t, origin, phoneIPv6, "https://"+connectHost+"/connect/redeem", dev, reply.Credential)
	if resp.StatusCode != 200 {
		t.Fatalf("redeem: %d %s", resp.StatusCode, body)
	}
	var got struct {
		Token string `json:"token"`
		Phone struct {
			ID string `json:"id"`
		} `json:"phone"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.Token == "" {
		t.Fatalf("redeem answered %s (%v)", body, err)
	}
	good := map[string]string{"Authorization": "Bearer " + got.Token}
	if code := tunnelGet(t, origin, "/lan/hello?phone="+got.Phone.ID+"&nonce=0123456789abcdef0123", phoneIPv6, nil); code != 200 {
		t.Fatalf("the phone's hello from its held-back address = %d; want 200", code)
	}
	for _, path := range []string{"/lan/session", "/api/v1/projects"} {
		if code := tunnelGet(t, origin, path, phoneIPv6, good); code != 200 {
			t.Fatalf("GET %s with the phone's own token from its held-back address = %d; want 200", path, code)
		}
	}
	if code := tunnelGet(t, origin, "/lan/session", phoneIPv6, stale); code != http.StatusTooManyRequests {
		t.Fatalf("the stale token after = %d; still 429", code)
	}
}

// A proof for another address (a client and this computer disagreeing on
// the URL) is refused, logged with what this computer expected, and never
// counted as a guess: the device isn't locked out retrying it.
func TestConnectRedeemLogsAProtocolMismatchWithoutCountingIt(t *testing.T) {
	t.Parallel()
	log := &syncBuffer{}
	d, f, origin, _ := linkedDaemonOn(t, fakeIncus, testConfig{log: log})
	dev := connect.NewTestDevice()
	reply := mint(t, f, d, origin, dev)
	for i := range d.srv.connect.limiter.PerAddr + 5 {
		resp, body := redeemFrom(t, origin, phoneIPv6, "https://"+connectHost+"/lan/connect/redeem", dev, reply.Credential)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("proof %d for another address = %d %s; want 401", i, resp.StatusCode, body)
		}
	}
	waitLog(t, log, "connect: refused a device's credential from "+phoneIPv6+": the DPoP proof is for another address (this computer expects proofs for https://"+connectHost+"/connect/redeem)")
	if resp, body := redeemFrom(t, origin, phoneIPv6, "https://"+connectHost+"/connect/redeem", dev, reply.Credential); resp.StatusCode != 200 {
		t.Fatalf("the right proof after: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(log.String(), reply.Credential) {
		t.Fatal("the log has the credential in it")
	}
}

// Wrong credentials hold back their own address, with a Retry-After, and
// only it: every device's requests come through the one cloudflared on
// localhost, and the service's relays still get through.
func TestConnectRedeemHoldsBackOnlyTheGuesser(t *testing.T) {
	t.Parallel()
	log := &syncBuffer{}
	d, f, origin, _ := linkedDaemonOn(t, fakeIncus, testConfig{log: log})
	const guesser = "198.51.100.7"
	bad := connect.NewTestDevice()
	for range d.srv.connect.limiter.PerAddr {
		if resp, body := redeemFrom(t, origin, guesser, "https://"+connectHost+"/connect/redeem", bad, connect.Random(32)); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("a made-up credential = %d %s", resp.StatusCode, body)
		}
	}
	waitLog(t, log, "connect: refused a device's credential from "+guesser+": a credential this computer didn't mint")
	resp, body := redeemFrom(t, origin, guesser, "https://"+connectHost+"/connect/redeem", bad, connect.Random(32))
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" || !strings.Contains(body, "AgentBox Connect credentials") {
		t.Fatalf("the guesser after %d wrong credentials = %d %q %s", d.srv.connect.limiter.PerAddr, resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	_, _ = redeemFrom(t, origin, guesser, "https://"+connectHost+"/connect/redeem", bad, connect.Random(32))
	waitLog(t, log, "connect: refusing credentials from "+guesser+" for a while")
	if n := strings.Count(log.String(), "refusing credentials from "+guesser); n != 1 {
		t.Errorf("held back %d times in the log; want once a window", n)
	}

	dev := connect.NewTestDevice()
	reply := mint(t, f, d, origin, dev) // the relay isn't held back
	if resp, body := redeemFrom(t, origin, phoneIPv6, "https://"+connectHost+"/connect/redeem", dev, reply.Credential); resp.StatusCode != 200 {
		t.Fatalf("another device while the guesser is held back: %d %s", resp.StatusCode, body)
	}
}

// A relay that isn't the service's is refused and logged.
func TestConnectRelayLogsItsRefusals(t *testing.T) {
	t.Parallel()
	log := &syncBuffer{}
	_, _, origin, _ := linkedDaemonOn(t, fakeIncus, testConfig{log: log})
	other, err := connect.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	l := connect.Link{Service: "https://elsewhere.test", ServiceKey: connect.PublicKey(other), Machine: "m1abcdefgh", Account: "acct_1"}
	msg, _ := connect.TestRelay(other, l, "mint", &connect.Device{ID: "d", Name: "x", JKT: "jkt"}, time.Now())
	if resp, _ := connectPost(t, origin, "/connect/relay", msg, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a relay signed by someone else = %d", resp.StatusCode)
	}
	waitLog(t, log, "connect: refused a relay request from 203.0.113.9: ")
}

// The phone's own client code (mobile/src/connection/connect.ts, by way of
// connect.e2e.ts) gets a credential from a stand-in for the service, which
// relays the mint here, and redeems it through the tunnel listener from the
// phone's address, after that address's stale token failed here as often as
// the network's limit allows: the 15 Dec 2026 failure, end to end. It needs
// Node and the phone app's packages (npm --prefix mobile ci), and skips
// without them.
func TestConnectPhoneRedeemsWithItsOwnClient(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	script, _ := filepath.Abs("../../mobile/src/connection/connect.e2e.ts")
	if err != nil {
		t.Skip("no node")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(script), "../../node_modules/@noble/curves")); err != nil {
		t.Skip("the phone app's packages aren't installed: npm --prefix mobile ci")
	}
	d, f, origin, _ := linkedDaemon(t)
	var nonces connect.Nonces
	f.mu.Lock()
	f.other = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/machines/m1abcdefgh/bootstrap" {
			http.NotFound(w, r)
			return
		}
		// The service checks the device's proof and knows its key by it.
		p, err := connectproto.VerifyDPoPToken(r.Header.Get("DPoP"), r.Method, f.srv.URL+r.URL.Path, "the-phones-token", time.Now(), &nonces)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		msg, _ := connect.TestRelay(f.key, f.link(), "mint", &connect.Device{ID: "dev_1", Name: "SM-S731B", JKT: p.JKT}, time.Now())
		req, _ := http.NewRequest(http.MethodPost, origin+"/connect/relay", strings.NewReader(msg))
		req.Header.Set("Cf-Connecting-IP", "2a06:98c0:3600::103") // a Worker
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		var reply connect.Reply
		if err := connect.Verify(string(body), connect.TypReply, f.machine, &reply); err != nil {
			http.Error(w, "the machine: "+string(body), http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(connect.Bootstrap{Credential: reply.Credential, ExpiresAt: reply.ExpiresAt, RedeemURL: "https://" + connectHost + "/connect/redeem"})
	}
	f.mu.Unlock()

	for range d.srv.lan.limiter.PerAddr {
		tunnelGet(t, origin, "/lan/session", phoneIPv6, map[string]string{"Authorization": "Bearer a-token-this-computer-forgot"})
	}
	cmd := exec.Command(node, "--disable-warning=MODULE_TYPELESS_PACKAGE_JSON", "--disable-warning=ExperimentalWarning", script)
	cmd.Env = append(os.Environ(), "SERVICE="+f.srv.URL, "MACHINE=m1abcdefgh", "ORIGIN="+origin, "ADDR="+phoneIPv6)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v %s", err, out)
	}
	var got struct {
		OK            bool
		Status        int
		Error, Origin string
		Phone         string
		Token         bool
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("the script said %s", out)
	}
	if !got.OK || got.Phone != "SM-S731B" || !got.Token || got.Origin != "https://"+connectHost {
		t.Fatalf("the phone's own client: %s", out)
	}
}
