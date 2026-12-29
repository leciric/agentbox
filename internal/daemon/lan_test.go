package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/hostos"
	"agentbox/internal/paths"
	"agentbox/internal/state"
)

// portsTaken is the ports freePort has handed out in this test binary.
var portsTaken = struct {
	sync.Mutex
	used map[int]bool
}{used: map[int]bool{}}

// freePort is a port nothing listens on, for a server the test starts later.
// It's below the ephemeral ranges (Linux 32768–60999, macOS 49152–65535):
// one the kernel handed out with :0 is free again once closed, and a
// parallel test's outgoing connection could take it before the server binds.
//
// No two calls return the same port: a test that has picked one hasn't bound
// it yet, and a parallel test picking it too would find it free.
func freePort(t *testing.T) int {
	t.Helper()
	for range 100 {
		port := 20000 + rand.IntN(12000)
		portsTaken.Lock()
		dup := portsTaken.used[port]
		portsTaken.used[port] = true
		portsTaken.Unlock()
		if dup {
			continue
		}
		ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
		if err != nil {
			continue
		}
		_ = ln.Close()
		waitLetGo(t, port)
		return port
	}
	t.Fatal("no free port between 20000 and 32000")
	return 0
}

// waitLetGo waits until nothing listens on a port whose listener was closed. A
// process a parallel test was starting just then holds a copy of the listener
// until it runs its program: a server couldn't open the port, and a client
// would reach the copy, reset once it goes.
func waitLetGo(t *testing.T, port int) {
	t.Helper()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	waitFor(t, "port "+strconv.Itoa(port)+" to be let go", func() bool {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			return true
		}
		_ = conn.Close()
		return false
	})
}

// phoneClient is a phone's browser: it keeps the cookie pairing gives it.
type phoneClient struct {
	t    *testing.T
	base string
	http *http.Client
}

func newPhone(t *testing.T, base string, transport http.RoundTripper) *phoneClient {
	jar, _ := cookiejar.New(nil)
	return &phoneClient{t: t, base: base, http: &http.Client{Jar: jar, Transport: transport, Timeout: patience}}
}

func (p *phoneClient) do(method, path, body string, header ...string) (int, string) {
	p.t.Helper()
	req, err := http.NewRequest(method, p.base+path, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := p.http.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func secretOf(t *testing.T, pairing api.LANPairing) string {
	t.Helper()
	_, secret, ok := strings.Cut(pairing.URLs[0], "#pair=")
	if !ok || secret == "" {
		t.Fatalf("no secret in %q", pairing.URLs[0])
	}
	return secret
}

func TestPhoneOnTheLocalNetwork(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	d.srv.lan.mu.Lock()
	d.srv.lan.own = true
	d.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	d.srv.lan.mu.Unlock()

	st, err := d.client.LAN(ctx)
	if err != nil || st.Enabled || st.Listening || st.Port != 7780 {
		t.Fatalf("LAN() at first = %+v, %v; want off on 7780", st, err)
	}
	if _, err := d.client.PairLAN(ctx); err == nil {
		t.Error("PairLAN() while off succeeded")
	}
	if _, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Port: new(80)}); err == nil {
		t.Error("a port below 1024 was taken")
	}
	port := freePort(t)
	on := true
	st, err = d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port})
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	if err != nil || !st.Enabled || !st.Listening || len(st.URLs) != 1 || st.URLs[0] != base+"/" {
		t.Fatalf("UpdateLAN(on) = %+v, %v", st, err)
	}
	phone := newPhone(t, base, nil)

	// Before the desktop app has installed the web app, the page says so.
	if code, body := phone.do("GET", "/", ""); code != http.StatusServiceUnavailable || !strings.Contains(body, "Open the AgentBox app") {
		t.Errorf("GET / with no web app = %d %q", code, body)
	}
	app := newPhone(t, "http://agentbox", d.client.HTTPClient().Transport)
	put := func(version, path, body string) int {
		code, _ := app.do(http.MethodPut, "/v1/lan/web/"+version+"/files/"+path, body)
		return code
	}
	if code := put("1.0.0", "a/%2e%2e/%2e%2e/evil", "x"); code != http.StatusBadRequest {
		t.Errorf("a file outside the web app = %d", code)
	}
	if code := put("1.0.0", "web.html", "<html><head><title>x</title></head></html>"); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if code := put("1.0.0", "assets/web-abc.js", "console.log(1)"); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if code, body := app.do(http.MethodPost, "/v1/lan/web/1.0.0", ""); code != http.StatusNoContent {
		t.Fatal(code, body)
	}
	if st, _ := d.client.LAN(ctx); st.WebVersion != "1.0.0" {
		t.Errorf("WebVersion = %q", st.WebVersion)
	}
	if code, body := phone.do("GET", "/some/where", ""); code != 200 || !strings.Contains(body, `<head><meta name="agentbox-lan" content="1">`) {
		t.Errorf("GET a page = %d %q", code, body)
	}
	// The page runs only its own scripts, and talks only to its own origin.
	resp, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); csp != lanCSP("127.0.0.1:"+strconv.Itoa(port)) {
		t.Errorf("the page's Content-Security-Policy = %q", csp)
	}
	if code, body := phone.do("GET", "/assets/web-abc.js", ""); code != 200 || body != "console.log(1)" {
		t.Errorf("GET an asset = %d %q", code, body)
	}

	// Nothing works unpaired.
	if code, _ := phone.do("GET", "/api/v1/projects", ""); code != http.StatusUnauthorized {
		t.Errorf("unpaired GET /api/v1/projects = %d", code)
	}
	if code, _ := phone.do("GET", "/lan/session", ""); code != http.StatusUnauthorized {
		t.Errorf("unpaired GET /lan/session = %d", code)
	}
	if code, _ := phone.do("POST", "/lan/pair", `{"secret":"guess","name":"Pixel"}`); code != http.StatusForbidden {
		t.Errorf("pairing with a guess = %d", code)
	}

	pairing, err := d.client.PairLAN(ctx)
	if err != nil || len(pairing.QR) < 21 || !strings.HasPrefix(pairing.URLs[0], base+"/#pair=") {
		t.Fatalf("PairLAN() = %+v, %v", pairing, err)
	}
	secret := secretOf(t, pairing)
	pair := `{"secret":"` + secret + `","name":"Pixel 8"}`
	// Another site's page can't pair, even with the secret, nor by saying
	// it was forwarded.
	if code, _ := phone.do("POST", "/lan/pair", pair, "Origin", "http://evil.example"); code != http.StatusForbidden {
		t.Errorf("pairing from another origin = %d", code)
	}
	if code, _ := phone.do("POST", "/lan/pair", pair, "Origin", "http://evil.example", "X-Forwarded-Host", "evil.example"); code != http.StatusForbidden {
		t.Errorf("pairing from another origin, forwarded = %d", code)
	}
	code, body := phone.do("POST", "/lan/pair", pair, "Origin", base)
	if code != 200 || !strings.Contains(body, `"name":"Pixel 8"`) {
		t.Fatalf("pairing = %d %q", code, body)
	}
	// The secret pairs once.
	if code, _ := newPhone(t, base, nil).do("POST", "/lan/pair", pair); code != http.StatusForbidden {
		t.Errorf("pairing twice with one secret = %d", code)
	}

	if code, body := phone.do("GET", "/api/v1/projects", ""); code != 200 || !strings.HasPrefix(body, "[") {
		t.Errorf("paired GET /api/v1/projects = %d %q", code, body)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/lan"},
		{"POST", "/api/v1/lan/pairings"},
		{"POST", "/api/v1/projects"},
		{"GET", "/api/v1/agents/p/agent-01/terminal"},
		{"GET", "/api/v1/projects/p/secrets"},
		{"POST", "/api/v1/shutdown"},
		{"DELETE", "/api/v1/agents/p/agent-01"},
		// Usage is read, never changed or widened past what the Usage
		// screen shows.
		{"POST", "/api/v1/usage/disk/trim"},
		{"GET", "/api/v1/usage/disk"},
		{"GET", "/api/v1/usage/host"},
		{"POST", "/api/v1/usage-events/setup"},
		{"GET", "/api/v1/auth"},
	} {
		if code, _ := phone.do(c.method, c.path, "{}"); code != http.StatusForbidden {
			t.Errorf("a phone's %s %s = %d, want 403", c.method, c.path, code)
		}
	}
	// The Usage screen: the ledger and the limits answer as they do the app;
	// the VM's memory and CPU are let through (this test's fake machines may
	// not measure them).
	for _, path := range []string{"/api/v1/tokens?since=5h", "/api/v1/tokens/turns?limit=10", "/api/v1/limits", "/api/v1/limits?tool=codex"} {
		if code, body := phone.do("GET", path, ""); code != 200 {
			t.Errorf("a phone's GET %s = %d %q, want 200", path, code, body)
		}
	}
	for _, path := range []string{"/api/v1/usage/memory", "/api/v1/usage/cpu?interval=100ms"} {
		if code, _ := phone.do("GET", path, ""); code == http.StatusForbidden || code == http.StatusUnauthorized {
			t.Errorf("a phone's GET %s = %d, want it let through", path, code)
		}
	}

	st, _ = d.client.LAN(ctx)
	if len(st.Phones) != 1 || st.Phones[0].Name != "Pixel 8" || st.Phones[0].LastAddr != "127.0.0.1" {
		t.Fatalf("Phones = %+v", st.Phones)
	}
	id := st.Phones[0].ID
	if strings.Join(st.Phones[0].Scopes, ",") != "read,chat,answer,todos" {
		t.Errorf("a new phone's scopes = %v", st.Phones[0].Scopes)
	}

	// Scopes: merging needs one pairing doesn't give, and the phone can't
	// give it to itself.
	merge := func(confirmed bool) int {
		code, _ := phone.do("POST", "/api/v1/projects/p/pulls/7/merge", `{"method":"squash","confirmed":`+strconv.FormatBool(confirmed)+`}`)
		return code
	}
	if code := merge(true); code != http.StatusForbidden {
		t.Errorf("merging with no merge scope = %d", code)
	}
	if code, _ := phone.do("PATCH", "/api/v1/lan/phones/"+id, `{"scopes":["read","merge"]}`); code != http.StatusForbidden {
		t.Errorf("a phone changing its own scopes = %d", code)
	}
	if _, err := d.client.UpdateLANPhone(ctx, id, api.UpdateLANPhoneRequest{Scopes: []string{"read", "shell"}}); err == nil {
		t.Error("a scope that isn't one was taken")
	}
	got, err := d.client.UpdateLANPhone(ctx, id, api.UpdateLANPhoneRequest{Scopes: []string{"merge", "read"}})
	if err != nil || strings.Join(got.Scopes, ",") != "read,merge" {
		t.Fatalf("UpdateLANPhone = %+v, %v", got, err)
	}
	if code, body := phone.do("GET", "/lan/session", ""); code != 200 || !strings.Contains(body, `"scopes":["read","merge"]`) {
		t.Errorf("the session after the change = %d %q", code, body)
	}
	if code, _ := phone.do("POST", "/api/v1/projects/p/chat/messages", `{"text":"hi"}`); code != http.StatusForbidden {
		t.Errorf("chatting with no chat scope = %d", code)
	}
	if code := merge(false); code != http.StatusPreconditionRequired {
		t.Errorf("an unconfirmed merge = %d", code)
	}
	// Confirmed, it reaches the API, which has no project p.
	if code := merge(true); code == http.StatusForbidden || code == http.StatusPreconditionRequired || code < 400 {
		t.Errorf("a confirmed merge of a project that doesn't exist = %d", code)
	}
	// Every write is audited, newest first; reads aren't.
	audit, err := d.client.LANPhoneAudit(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, e := range audit.Entries {
		lines = append(lines, e.Result+" "+e.Scope+" "+e.Route+" "+e.Addr)
	}
	want := []string{
		"failed merge POST /v1/projects/p/pulls/7/merge 127.0.0.1",
		"refused merge POST /v1/projects/p/pulls/7/merge 127.0.0.1",
		"refused chat POST /v1/projects/p/chat/messages 127.0.0.1",
		"refused  PATCH /v1/lan/phones/" + id + " 127.0.0.1",
		"refused merge POST /v1/projects/p/pulls/7/merge 127.0.0.1",
		"refused  POST /v1/usage-events/setup 127.0.0.1",
		"refused  POST /v1/usage/disk/trim 127.0.0.1",
		"refused  DELETE /v1/agents/p/agent-01 127.0.0.1",
	}
	if len(lines) < len(want) || strings.Join(lines[:len(want)], "\n") != strings.Join(want, "\n") {
		t.Errorf("audit =\n%s\nwant it to start\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if len(audit.Entries) != len(want)+3 {
		t.Errorf("audit has %d entries, want the %d writes", len(audit.Entries), len(want)+3)
	}

	// A phone's event stream ends when it's revoked, and its cookie stops
	// working.
	req, _ := http.NewRequest("GET", base+"/api/v1/events", nil)
	stream, err := (&http.Client{Jar: phone.http.Jar}).Do(req)
	if err != nil || stream.StatusCode != 200 {
		t.Fatalf("events = %v, %v", stream, err)
	}
	ended := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, bufio.NewReader(stream.Body))
		close(ended)
	}()
	waitFor(t, "the stream to be open", func() bool {
		d.srv.lan.mu.Lock()
		defer d.srv.lan.mu.Unlock()
		return len(d.srv.lan.open[st.Phones[0].ID]) == 1
	})
	if err := d.client.RemoveLANPhone(ctx, st.Phones[0].ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(patience):
		t.Error("revoking the phone didn't end its event stream")
	}
	_ = stream.Body.Close()
	if code, _ := phone.do("GET", "/api/v1/projects", ""); code != http.StatusUnauthorized {
		t.Errorf("a revoked phone's GET = %d", code)
	}

	// Off, nothing answers.
	off := false
	if _, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := http.Get(base + "/"); err == nil {
		t.Error("the port is still open once it's off")
	}
}

// In the Linux host's VM the supervisor opens the port on the host, and
// passes requests on over the daemon's socket, saying who they came from.
// A web app whose page came out empty, as when the daemon restarted while
// the app was installing it, isn't taken, and one already installed so
// doesn't count: the app installs it again the next time it connects.
func TestPhoneWebAppWithAnEmptyPage(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	app := newPhone(t, "http://agentbox", d.client.HTTPClient().Transport)
	if code, _ := app.do(http.MethodPut, "/v1/lan/web/1.0.0/files/web.html", ""); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if code, body := app.do(http.MethodPost, "/v1/lan/web/1.0.0", ""); code < 400 {
		t.Errorf("installing an empty web.html = %d %q", code, body)
	}

	dir := filepath.Join(d.srv.lanWebDir(), "1.0.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web.html"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.srv.lanWebDir(), "current"), []byte("1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err := d.client.LAN(ctx); err != nil || st.WebVersion != "" {
		t.Errorf("WebVersion with an empty web.html installed = %q, %v", st.WebVersion, err)
	}
}

func TestPhoneThroughTheVMsHost(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	d.srv.lan.mu.Lock()
	d.srv.lan.own = false
	d.srv.lan.mu.Unlock()
	on := true
	st, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on})
	if err != nil || st.Listening || !strings.Contains(st.Error, "waiting for AgentBox's VM") {
		t.Fatalf("on with no report = %+v, %v", st, err)
	}
	if err := d.client.ReportLANHost(ctx, api.LANHostReport{Port: 7780, Listening: true, Addresses: []string{"192.168.1.5"}}); err != nil {
		t.Fatal(err)
	}
	st, _ = d.client.LAN(ctx)
	if !st.Listening || st.Error != "" || len(st.URLs) != 1 || st.URLs[0] != "http://192.168.1.5:7780/" {
		t.Fatalf("after the host's report = %+v", st)
	}
	pairing, err := d.client.PairLAN(ctx)
	if err != nil {
		t.Fatal(err)
	}
	socket := d.client.HTTPClient().Transport
	phone := newPhone(t, "http://daemon"+lanNetPrefix, socket)
	code, _ := phone.do("POST", "/lan/pair", `{"secret":"`+secretOf(t, pairing)+`","name":"iPhone"}`,
		"X-Forwarded-For", "192.168.1.77", "X-Forwarded-Host", "192.168.1.5:7780", "Origin", "http://192.168.1.5:7780")
	if code != 200 {
		t.Fatalf("pairing through the socket = %d", code)
	}
	// The jar keys cookies by host and path: the socket's requests are all
	// to "daemon".
	if code, _ := phone.do("GET", "/api/v1/agents", ""); code != 200 {
		t.Errorf("paired GET through the socket = %d", code)
	}
	st, _ = d.client.LAN(ctx)
	if len(st.Phones) != 1 || st.Phones[0].LastAddr != "192.168.1.77" {
		t.Errorf("Phones = %+v", st.Phones)
	}
	var e api.Error
	code, body := phone.do("GET", "/api/v1/remote", "")
	if code != http.StatusForbidden || json.Unmarshal([]byte(body), &e) != nil || !strings.Contains(e.Error, "on your computer") {
		t.Errorf("GET /api/v1/remote = %d %q", code, body)
	}
}

// Embedded in the hub of an AgentBox server (Config.PhoneURL), the daemon
// opens no port: phones pair with the hub's address, and come through the
// hub, which says who they are and where they asked, over https.
func TestPhoneThroughTheHub(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{phoneURL: "https://hub.example.com/phone/"})
	ctx := context.Background()
	on := true
	st, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on})
	if err != nil || !st.Listening || st.Error != "" || len(st.URLs) != 1 || st.URLs[0] != "https://hub.example.com/phone/" {
		t.Fatalf("on = %+v, %v", st, err)
	}
	d.srv.lan.mu.Lock()
	opened := d.srv.lan.srv != nil
	d.srv.lan.mu.Unlock()
	if opened {
		t.Error("the daemon opened a port of its own behind the hub")
	}
	pairing, err := d.client.PairLAN(ctx)
	if err != nil || !strings.HasPrefix(pairing.URLs[0], "https://hub.example.com/phone/#pair=") {
		t.Fatalf("pairing = %+v, %v", pairing, err)
	}
	via := []string{"X-Forwarded-For", "203.0.113.9", "X-Forwarded-Host", "hub.example.com", "X-Forwarded-Proto", "https"}
	phone := newPhone(t, "http://daemon"+lanNetPrefix, d.client.HTTPClient().Transport)
	// Another site's page can't pair.
	if code, _ := phone.do("POST", "/lan/pair", `{"secret":"x","name":"iPhone"}`, append(via, "Origin", "https://evil.example")...); code != http.StatusForbidden {
		t.Errorf("pairing from another origin = %d", code)
	}
	req, _ := http.NewRequest("POST", "http://daemon"+lanNetPrefix+"/lan/pair", strings.NewReader(`{"secret":"`+secretOf(t, pairing)+`","name":"iPhone"}`))
	for i := 0; i+1 < len(via); i += 2 {
		req.Header.Set(via[i], via[i+1])
	}
	req.Header.Set("Origin", "https://hub.example.com")
	resp, err := phone.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Strict-Transport-Security") == "" {
		t.Fatalf("pairing through the hub = %d, %v", resp.StatusCode, resp.Header)
	}
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == lanCookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.Secure {
		t.Errorf("the phone's cookie over the hub's https = %+v", cookie)
	}
	// The jar keeps a Secure cookie off plain http: send it by hand.
	req, _ = http.NewRequest("GET", "http://daemon"+lanNetPrefix+"/api/v1/agents", nil)
	req.AddCookie(&http.Cookie{Name: lanCookie, Value: cookie.Value})
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if resp, err := phone.http.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("paired GET through the hub = %v, %v", resp, err)
	} else {
		_ = resp.Body.Close()
	}
	st, _ = d.client.LAN(ctx)
	if len(st.Phones) != 1 || st.Phones[0].LastAddr != "203.0.113.9" {
		t.Errorf("Phones = %+v", st.Phones)
	}

	// Every phone's request comes from the hub, so wrong codes count against
	// the phone the hub names, not the hub: one guessing locks only itself out.
	hdr := func(addr string) []string {
		return []string{"X-Forwarded-For", addr, "X-Forwarded-Host", "hub.example.com", "X-Forwarded-Proto", "https", "Origin", "https://hub.example.com"}
	}
	guesser := newPhone(t, "http://daemon"+lanNetPrefix, d.client.HTTPClient().Transport)
	for i := range d.srv.lan.limiter.PerAddr {
		if code, body := guesser.do("POST", "/lan/pair", `{"secret":"wrong","name":"x"}`, hdr("198.51.100.7")...); code != http.StatusForbidden {
			t.Fatalf("wrong code %d = %d %s", i, code, body)
		}
	}
	if code, _ := guesser.do("POST", "/lan/pair", `{"secret":"wrong","name":"x"}`, hdr("198.51.100.7")...); code != http.StatusTooManyRequests {
		t.Errorf("the guesser after %d wrong codes = %d; want 429", d.srv.lan.limiter.PerAddr, code)
	}
	pairing, err = d.client.PairLAN(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := newPhone(t, "http://daemon"+lanNetPrefix, d.client.HTTPClient().Transport)
	if code, body := other.do("POST", "/lan/pair", `{"secret":"`+secretOf(t, pairing)+`","name":"Pixel"}`, hdr("192.0.2.44")...); code != http.StatusOK {
		t.Errorf("another phone pairing through the hub after one was locked out = %d %s", code, body)
	}
}

// In a VM on a Mac or Windows, the daemon leaves the port to the process on
// that computer that opens it there (lan.Forward), whose report is what
// phones reach, firewall warning included.
func TestPhoneInAVMOnAnotherComputer(t *testing.T) {
	for _, c := range []struct{ os, waiting string }{
		{"darwin", "waiting for AgentBox's VM"},
		{"windows", "waiting for the AgentBox app to open the port on Windows"},
	} {
		t.Run(c.os, func(t *testing.T) {
			t.Setenv(hostos.Env, c.os)
			d := startTestDaemon(t, t.TempDir(), fakeIncus)
			ctx := context.Background()
			port := freePort(t)
			on := true
			st, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port})
			if err != nil || st.Listening || !strings.HasPrefix(st.Error, c.waiting) {
				t.Fatalf("on with no report = %+v, %v", st, err)
			}
			if conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
				_ = conn.Close()
				t.Error("the daemon listens on the port itself")
			}
			report := api.LANHostReport{Port: port, Listening: true, Warning: "allow it", Addresses: []string{"192.168.1.5"}}
			if err := d.client.ReportLANHost(ctx, report); err != nil {
				t.Fatal(err)
			}
			st, _ = d.client.LAN(ctx)
			want := "http://192.168.1.5:" + strconv.Itoa(port) + "/"
			if !st.Listening || st.Error != "" || st.Warning != "allow it" || len(st.URLs) != 1 || st.URLs[0] != want {
				t.Fatalf("after the report = %+v", st)
			}
			if _, err := d.client.PairLAN(ctx); err != nil {
				t.Errorf("pairing after the report: %v", err)
			}
		})
	}
}

func TestLANRoute(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, path, scope string
	}{
		{"GET", "/v1/agents", "read"},
		{"GET", "/v1/projects/p/chat", "read"},
		{"GET", "/v1/events", "read"},
		{"GET", "/v1/agents/p/a/chat/images/i.png", "read"},
		{"GET", "/v1/projects/p/chat/files/0123456789abcdef", "read"},
		{"GET", "/v1/projects/p/pulls", "read"},
		// The phone's glance screens: usage and limits, a project's
		// schedules and the notification list are all plain reads.
		{"GET", "/v1/limits", "read"},
		{"GET", "/v1/tokens", "read"},
		{"GET", "/v1/notifications", "read"},
		{"GET", "/v1/projects/p/schedules", "read"},
		{"GET", "/v1/projects/p/schedules/runs", "read"},
		// What changes them is not the phone's.
		{"POST", "/v1/notifications/seen", "read"},
		{"POST", "/v1/usage-stats/voice", "read"},
		{"POST", "/v1/projects/p/chat/messages", "chat"},
		{"POST", "/v1/agents/p/a/chat/messages", "chat"},
		{"POST", "/v1/projects/p/chat/cancel", "chat"},
		{"PATCH", "/v1/agents/p/a/chat/messages/m1", "chat"},
		{"DELETE", "/v1/projects/p/chat/messages/m1", "chat"},
		{"POST", "/v1/agents/p/a/chat/permissions/42", "answer"},
		{"POST", "/v1/projects/p/chat/permissions/42", "chat"},
		{"POST", "/v1/agents/p/a/chat/status/42/send", "chat"},
		{"POST", "/v1/projects/p/chat/status/42/send", "chat"},
		{"PUT", "/v1/agents/p/a/chat/options/model", "chat"},
		{"POST", "/v1/projects/p/chat/reload", "chat"},
		{"POST", "/v1/agents/p/a/start", "chat"},
		{"POST", "/v1/projects/p/questions/q1/answer", "answer"},
		{"POST", "/v1/agents/p/a/review", "answer"},
		{"POST", "/v1/agents/p/a/request-changes", "answer"},
		{"POST", "/v1/projects/p/pulls/12/merge", "merge"},
		{"GET", "/v1/settings", "read"},
		{"GET", "/v1/projects/p/sessions/s/chat/background/t1", "read"},
		{"GET", "/v1/agents/p/a/media", "read"},
		{"GET", "/v1/media/m1/file", "read"},
		{"HEAD", "/v1/media/m1/file", "read"},
		// A project's media is browsed, read only.
		{"GET", "/v1/projects/p/media", "read"},
		{"GET", "/v1/projects/p/media/counts", "read"},
		{"POST", "/v1/projects/p/media/delete", ""},
		{"POST", "/v1/agents/p/a/media/delete", ""},
		{"POST", "/v1/agents/p/a/media/screenshot", ""},
		{"POST", "/v1/agents/p/a/media/record/start", ""},
		{"POST", "/v1/agents/p/a/media/export", ""},
		{"GET", "/v1/agents/p/a/media/record", ""},
		{"GET", "/v1/media/m1", ""},
		{"PATCH", "/v1/media/m1", "chat"},
		{"DELETE", "/v1/media/m1", "chat"},
		{"GET", "/v1/media/counts", ""},
		{"GET", "/v1/projects/p/media/x/counts", ""},
		{"HEAD", "/v1/projects", "read"},
		// Who else is in a shared project is read; saying what a phone has
		// open is not.
		{"GET", "/v1/here", "read"},
		// The sidebar's folders and hidden projects are read; changing them is not.
		{"GET", "/v1/sections", "read"},
		{"GET", "/v1/sidebar", "read"},
		{"POST", "/v1/sections", ""},
		{"PATCH", "/v1/sections/s1", ""},
		{"DELETE", "/v1/sections/s1", ""},
		{"GET", "/v1/sections/s1/icon", "read"},
		{"PUT", "/v1/sections/s1/icon", ""},
		{"DELETE", "/v1/sections/s1/icon", ""},
		{"PUT", "/v1/projects/layout", ""},
		{"PUT", "/v1/sidebar", ""},
		{"PUT", "/v1/here", ""},
		{"DELETE", "/v1/here/c1", ""},
		// The Home chat is a project named _home, sessions too.
		{"GET", "/v1/projects/_home/sessions", "read"},
		{"GET", "/v1/projects/_home/sessions/s/chat", "read"},
		{"POST", "/v1/projects/_home/sessions/s/chat/messages", "chat"},
		// Reads are listed too: whatever isn't is refused.
		{"GET", "/v1/projects/p/files/read", ""},
		{"GET", "/v1/projects/p/sessions/s/files/list", ""},
		{"GET", "/v1/agents/p/a/files/sqlite", ""},
		// A live agent's diff is read (a file at a time, lanDiffRefusal); a
		// past agent's, its diff's other routes and its files are not.
		{"GET", "/v1/agents/p/a/diff", "read"},
		{"POST", "/v1/agents/p/a/diff", ""},
		{"GET", "/v1/agents/p/a/diff/x", ""},
		{"GET", "/v1/archived-agents/p/a/diff", ""},
		// A chat's item whole, what the phone's lean page left out of it.
		{"GET", "/v1/agents/p/a/chat/items/x", "read"},
		// How far a chat was read: the phone's to read and to say.
		{"GET", "/v1/chat-reads", "read"},
		{"GET", "/v1/agents/p/a/chat/read", "read"},
		{"GET", "/v1/projects/p/sessions/s/chat/read", "read"},
		{"PUT", "/v1/agents/p/a/chat/read", "read"},
		{"PUT", "/v1/projects/p/chat/read", "read"},
		{"PUT", "/v1/projects/_home/sessions/s/chat/read", "read"},
		{"POST", "/v1/agents/p/a/chat/unread", "read"},
		{"POST", "/v1/projects/p/sessions/s/chat/unread", "read"},
		{"DELETE", "/v1/agents/p/a/chat/read", ""},
		{"POST", "/v1/agents/p/a/chat/read/x", ""},
		{"PUT", "/v1/chat-reads", ""},
		{"GET", "/v1/projects/p/sessions/s/chat/items/x", "read"},
		{"DELETE", "/v1/agents/p/a/chat/items/x", ""},
		// A pull request's files and diffs are read.
		{"GET", "/v1/projects/p/pulls/12/files", "read"},
		{"GET", "/v1/projects/p/pulls/12/diff", "read"},
		{"POST", "/v1/projects/p/pulls/12/diff", ""},
		{"GET", "/v1/projects/p/pulls/x/diff", ""},
		// Usage, read only: tokens, limits and the VM's memory and CPU.
		{"GET", "/v1/tokens", "read"},
		{"GET", "/v1/tokens/turns", "read"},
		{"GET", "/v1/limits", "read"},
		{"GET", "/v1/usage/memory", "read"},
		{"GET", "/v1/usage/cpu", "read"},
		{"POST", "/v1/tokens", ""},
		{"POST", "/v1/usage/disk/trim", ""},
		{"GET", "/v1/usage/disk", ""},
		{"GET", "/v1/usage", ""},
		{"GET", "/v1/usage/host", ""},
		{"GET", "/v1/pressure", ""},
		{"GET", "/v1/timing", ""},
		{"GET", "/v1/limits/x", ""},
		{"GET", "/v1/tokens/turns/x", ""},
		{"GET", "/v1/transfer/export", ""},
		{"GET", "/v1/diagnostics/spans", ""},
		{"GET", "/v1/github/repos", ""},
		{"GET", "/v1/github/repos/search", ""},
		{"GET", "/v1/media", ""},
		{"GET", "/v1/agents/p/a/ios/view", ""},
		{"GET", "/v1/a-route-added-later", ""},
		// Neither scoped nor never: still refused.
		{"DELETE", "/v1/agents/p/a/chat", ""},
		{"DELETE", "/v1/projects/p/chat", ""},
		{"PATCH", "/v1/settings", ""},
		{"POST", "/v1/shutdown", ""},
		{"POST", "/v1/projects/p/chat/messages/../../../shutdown", ""},
	} {
		got := lanRouteOf(c.method, c.path)
		if got.never != "" || got.scope != c.scope {
			t.Errorf("lanRouteOf(%s %s) = %+v, want scope %q", c.method, c.path, got, c.scope)
		}
	}
}

// Every route of the API is decided on for phones: it reaches them with a
// scope (lanReads, lanWrites), or it is refused on purpose (lanNever,
// lanRefused). A route nobody decided on fails here.
func TestEveryRouteIsClassifiedForPhones(t *testing.T) {
	t.Parallel()
	_, patterns := (&Server{}).apiRoutes()
	if len(patterns) < 100 {
		t.Fatalf("apiRoutes() has %d routes: is it still every route of the API?", len(patterns))
	}
	refused := map[string]bool{}
	for _, g := range lanRefused {
		for _, r := range g.routes {
			if refused[r] {
				t.Errorf("lanRefused lists %s twice", r)
			}
			refused[r] = true
		}
	}
	seen := map[string]bool{}
	for _, pattern := range patterns {
		seen[pattern] = true
		method, path, ok := strings.Cut(pattern, " ")
		methods := []string{method}
		if !ok {
			// A pattern with no method answers every one.
			path, methods = pattern, []string{http.MethodGet, http.MethodPost}
		}
		for _, m := range methods {
			route := lanRouteOf(m, lanSamplePath(path))
			switch {
			case route.never != "" && refused[pattern]:
				t.Errorf("%s is refused to every phone already (lanNever: %s): drop it from lanRefused in internal/daemon/lan.go", pattern, route.never)
			case route.scope != "" && refused[pattern]:
				t.Errorf("%s is in lanRefused, but phones may reach it with %q: drop it from one of them in internal/daemon/lan.go", pattern, route.scope)
			case route.never == "" && route.scope == "" && !refused[pattern]:
				t.Errorf("%s isn't classified for phones: in internal/daemon/lan.go, add it to lanReads or lanWrites with the scope it needs if the phone's app uses it, or to lanRefused saying why not", pattern)
			}
		}
	}
	for r := range refused {
		if !seen[r] {
			t.Errorf("lanRefused lists %s, which routes() (server.go) doesn't register: drop it", r)
		}
	}
}

func TestLANCSP(t *testing.T) {
	t.Parallel()
	csp := lanCSP("192.168.1.20:7780")
	for _, want := range []string{
		"default-src 'self'", "script-src 'self';", "img-src 'self' data: blob:;",
		"connect-src 'self' ws://192.168.1.20:7780 wss://192.168.1.20:7780;",
		"frame-ancestors 'none'", "object-src 'none'", "base-uri 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("lanCSP() = %q, missing %q", csp, want)
		}
	}
	for _, never := range []string{"unsafe-eval", "wasm-unsafe-eval", "script-src 'self' 'unsafe-inline'", "*"} {
		if strings.Contains(csp, never) {
			t.Errorf("lanCSP() = %q, allows %q", csp, never)
		}
	}
	for _, host := range []string{"abc.trycloudflare.com", "localhost:7780", "agentbox-vps.tail1234.ts.net"} {
		if !strings.Contains(lanCSP(host), "wss://"+host+";") {
			t.Errorf("lanCSP(%q) = %q, no WebSocket to it", host, lanCSP(host))
		}
	}
	// A Host that would add to the policy adds nothing.
	for _, host := range []string{"x; script-src *", "evil.com 'unsafe-inline'", "[fe80::1]:7780", ""} {
		if got := lanCSP(host); got != strings.Replace(csp, " ws://192.168.1.20:7780 wss://192.168.1.20:7780", "", 1) {
			t.Errorf("lanCSP(%q) = %q", host, got)
		}
	}
}

// lanSamplePath is a path a route's pattern matches: its wildcards filled
// in with what the phone's routes expect of each.
func lanSamplePath(pattern string) string {
	return regexp.MustCompile(`\{[^}]*\}`).ReplaceAllStringFunc(pattern, func(w string) string {
		switch {
		case w == "{$}":
			return ""
		case w == "{number}":
			return "12"
		case strings.HasSuffix(w, "...}"):
			return "a/b"
		}
		return "x"
	})
}

// An agent's permission request, which its lead's chat shows too, is
// answered with the "answer" scope or the "chat" one; the lead's own only
// with "chat".
func TestLANRouteAgentPermissions(t *testing.T) {
	t.Parallel()
	agentRoute := lanRouteOf("POST", "/v1/agents/p/a/chat/permissions/42")
	leadRoute := lanRouteOf("POST", "/v1/projects/p/chat/permissions/42")
	for _, c := range []struct {
		scopes      []string
		agent, lead bool
	}{
		{[]string{"read", "answer"}, true, false},
		{[]string{"read", "chat"}, true, true},
		{[]string{"read"}, false, false},
	} {
		p := state.Phone{Scopes: c.scopes}
		if got := agentRoute.allows(p); got != c.agent {
			t.Errorf("scopes %v: an agent's permission allowed = %v, want %v", c.scopes, got, c.agent)
		}
		if got := leadRoute.allows(p); got != c.lead {
			t.Errorf("scopes %v: the lead's permission allowed = %v, want %v", c.scopes, got, c.lead)
		}
	}
}

// What no phone may do, whatever its scopes: each kind, read and written.
func TestLANNever(t *testing.T) {
	t.Parallel()
	for what, routes := range map[string][]string{
		"secrets and credentials": {
			"GET /v1/projects/p/secrets", "PUT /v1/projects/p/secrets/K", "DELETE /v1/agents/p/a/secrets/K",
			"GET /v1/projects/p/credentials", "GET /v1/agents/p/a/credential", "POST /v1/projects/p/questions/q1/credential",
			"GET /v1/auth", "POST /v1/auth/claude/login", "POST /v1/auth/github", "POST /v1/auth/github/login", "GET /v1/auth/github/login/j", "DELETE /v1/auth/cursor",
			"GET /v1/projects/p/browser-cookies", "PUT /v1/projects/p/browser-cookies",
		},
		"connectors": {
			"GET /v1/connectors", "POST /v1/connectors/scan", "POST /v1/connectors/import",
			"PUT /v1/projects/p/connectors/notion/override", "GET /v1/agents/p/a/connectors",
		},
		"terminals": {"GET /v1/agents/p/a/terminal"},
		"the browser and Android views": {
			"GET /v1/agents/p/a/browser/view", "GET /v1/agents/p/a/browser", "POST /v1/agents/p/a/browser/start",
			"GET /v1/agents/p/a/android/stream", "POST /v1/agents/p/a/android/start",
		},
		"pairing and the phone, share, remote, Connect and tunnel settings": {
			"POST /v1/lan/pairings", "GET /v1/lan", "PATCH /v1/lan", "PATCH /v1/lan/phones/phone_1", "DELETE /v1/lan/phones/phone_1",
			"GET /v1/lan/phones/phone_1/audit", "GET /v1/remote", "PUT /v1/remote", "DELETE /v1/remote",
		},
		"creating or removing projects, or forking, recreating or destroying agents": {
			"POST /v1/projects", "DELETE /v1/projects/p",
			"DELETE /v1/agents/p/a", "POST /v1/agents/p/a/fork", "POST /v1/agents/p/a/recreate",
		},
		"job logs": {"GET /v1/jobs/j/log"},
	} {
		for _, route := range routes {
			method, path, _ := strings.Cut(route, " ")
			if got := lanRouteOf(method, path); got.never != what {
				t.Errorf("lanRouteOf(%s) = %+v, want never %q", route, got, what)
			}
		}
	}
}

// The native app (mobile/) asks pairing for its token and sends it as a
// Bearer header, keeping no cookie; the web page's pairing never gets it.
func TestPhoneAppWithABearerToken(t *testing.T) {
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
	pair := func(bearer bool) api.LANSession {
		t.Helper()
		pairing, err := d.client.PairLAN(ctx)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(api.LANPairRequest{Secret: secretOf(t, pairing), Name: "iPhone", Bearer: bearer})
		phone := &phoneClient{t: t, base: base, http: &http.Client{Timeout: patience}}
		code, out := phone.do("POST", "/lan/pair", string(body))
		if code != http.StatusOK {
			t.Fatalf("pairing = %d %s", code, out)
		}
		var session api.LANSession
		if err := json.Unmarshal([]byte(out), &session); err != nil {
			t.Fatal(err)
		}
		return session
	}
	if web := pair(false); web.Token != "" {
		t.Error("a pairing that didn't ask for its token got it")
	}
	session := pair(true)
	if session.Token == "" {
		t.Fatal("a pairing that asked for its token didn't get it")
	}
	// A client with no cookie jar: only the header says who it is.
	app := &phoneClient{t: t, base: base, http: &http.Client{Timeout: patience}}
	auth := []string{"Authorization", "Bearer " + session.Token}
	// It says too that a message may be sent again (ChatMessageRequest.ID).
	if code, body := app.do("GET", "/lan/session", "", auth...); code != http.StatusOK || !strings.Contains(body, session.Phone.ID) || !strings.Contains(body, `"sendOnce":true`) {
		t.Errorf("GET /lan/session with the token = %d %q", code, body)
	}
	if code, _ := app.do("GET", "/api/v1/projects", "", auth...); code != http.StatusOK {
		t.Errorf("GET /api/v1/projects with the token = %d", code)
	}
	if code, _ := app.do("GET", "/api/v1/projects", ""); code != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/projects with no token = %d", code)
	}
	if code, _ := app.do("GET", "/api/v1/projects", "", "Authorization", "Bearer nope"); code != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/projects with a wrong token = %d", code)
	}
	// The scopes still decide: settings are never a phone's.
	if code, _ := app.do("PATCH", "/api/v1/lan", `{}`, auth...); code != http.StatusForbidden {
		t.Errorf("PATCH /api/v1/lan with the token = %d", code)
	}
	if code, _ := app.do("POST", "/lan/unpair", "", auth...); code != http.StatusNoContent {
		t.Errorf("unpairing with the token = %d", code)
	}
	if code, _ := app.do("GET", "/lan/session", "", auth...); code != http.StatusUnauthorized {
		t.Errorf("GET /lan/session after unpairing = %d", code)
	}
}

// The files that install the web app on a phone's home screen are served as
// what they are, and its service worker with the version it belongs to.
func TestServeLANWebInstallFiles(t *testing.T) {
	dir := t.TempDir()
	s := &Server{cfg: Config{Paths: paths.Paths{Data: dir}}}
	install := func(version string, files map[string]string) {
		for name, body := range files {
			path := filepath.Join(dir, "lan-web", version, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "lan-web", "current"), []byte(version+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.serveLANWeb(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	install("1.0.0-abc", map[string]string{
		"web.html":              "<html><head></head></html>",
		"manifest.webmanifest":  `{"name":"AgentBox"}`,
		"icon-192.png":          "\x89PNG",
		"icon.svg":              "<svg/>",
		"sw.js":                 `const v="__AGENTBOX_LAN_WEB_VERSION__";caches.open("agentbox-shell-"+"__AGENTBOX_LAN_WEB_VERSION__")`,
		"assets/web-abc.js":     "console.log(1)",
		"assets/web-abc.js.map": "{}",
	})
	for _, c := range []struct{ path, typ, body string }{
		{"/manifest.webmanifest", "application/manifest+json", `{"name":"AgentBox"}`},
		{"/icon-192.png", "image/png", "\x89PNG"},
		{"/icon.svg", "image/svg+xml", "<svg/>"},
		{"/sw.js", "text/javascript; charset=utf-8", `const v="1.0.0-abc";caches.open("agentbox-shell-"+"1.0.0-abc")`},
	} {
		w := get(c.path)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != c.typ || w.Body.String() != c.body {
			t.Errorf("GET %s = %d %q %q, want %q %q", c.path, w.Code, w.Header().Get("Content-Type"), w.Body.String(), c.typ, c.body)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("GET %s: Cache-Control %q", c.path, cc)
		}
	}
	// One the version doesn't have isn't the page in its place.
	if w := get("/icon-1024.png"); w.Code != http.StatusNotFound {
		t.Errorf("GET a missing icon = %d %q", w.Code, w.Body.String())
	}
	// Everything else is still the page.
	if w := get("/web.html.png/../x"); !strings.Contains(w.Body.String(), "<html>") {
		t.Errorf("GET a page = %d %q", w.Code, w.Body.String())
	}

	// A new version is a new worker.
	install("1.1.0-def", map[string]string{"web.html": "<html></html>", "sw.js": `"__AGENTBOX_LAN_WEB_VERSION__"`})
	if w := get("/sw.js"); w.Body.String() != `"1.1.0-def"` {
		t.Errorf("GET /sw.js after an update = %q", w.Body.String())
	}
	if w := get("/manifest.webmanifest"); w.Code != http.StatusNotFound {
		t.Errorf("GET another version's manifest = %d", w.Code)
	}
}
