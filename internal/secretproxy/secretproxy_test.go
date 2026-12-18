package secretproxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// harness is a proxy for one agent, in front of a fake upstream that every
// host resolves to, and a client that trusts the proxy's CA as an agent does.
type harness struct {
	t        *testing.T
	ln       net.Listener
	pool     *x509.CertPool
	mu       sync.Mutex
	rules    []Rule
	got      http.Header
	gotHost  string
	upstream *httptest.Server
}

func newHarness(t *testing.T, rules ...Rule) *harness {
	t.Helper()
	dir := t.TempDir()
	ca, err := LoadCA(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key"))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, rules: rules, pool: x509.NewCertPool()}
	h.pool.AppendCertsFromPEM(ca.PEM())
	h.upstream = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.got, h.gotHost = r.Header.Clone(), r.Host
		h.mu.Unlock()
		_, _ = io.WriteString(w, "ok "+r.URL.Path)
	}))
	t.Cleanup(h.upstream.Close)
	transport := h.upstream.Client().Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, h.upstream.Listener.Addr().String())
	}
	// The fake upstream's certificate is for example.com; the real one
	// would be for the host itself.
	transport.TLSClientConfig.InsecureSkipVerify = true
	h.ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{CA: ca, Transport: transport}
	go func() {
		_ = p.Serve(h.ln, "p/agent", func(context.Context) ([]Rule, error) { h.mu.Lock(); defer h.mu.Unlock(); return h.rules, nil })
	}()
	t.Cleanup(func() { _ = h.ln.Close() })
	return h
}

// client reaches every host at the proxy, as /etc/hosts makes it inside a machine.
func (h *harness) client() *http.Client {
	return &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: h.pool},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, h.ln.Addr().String())
		},
		ForceAttemptHTTP2: true,
	}}
}

func TestProxySetsTheMappedHeader(t *testing.T) {
	h := newHarness(t, Rule{Host: "api.example.com", Header: "Authorization", Value: "Bearer sk-real"})
	req, _ := http.NewRequest("POST", "https://api.example.com/v1/chat", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer agentbox-proxied")
	req.Header.Set("X-Other", "kept")
	resp, err := h.client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "ok /v1/chat" {
		t.Fatalf("got %d %q", resp.StatusCode, body)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if got := h.got.Values("Authorization"); len(got) != 1 || got[0] != "Bearer sk-real" {
		t.Errorf("upstream got Authorization %q, want the real key and only it", got)
	}
	if h.got.Get("X-Other") != "kept" || h.gotHost != "api.example.com" {
		t.Errorf("upstream got X-Other %q, Host %q", h.got.Get("X-Other"), h.gotHost)
	}
}

func TestProxySendsTheSecretOnlyToItsHost(t *testing.T) {
	h := newHarness(t, Rule{Host: "api.example.com", Header: "x-api-key", Value: "k"})
	// A Host header naming another site goes to the mapped host anyway.
	req, _ := http.NewRequest("GET", "https://api.example.com/", nil)
	req.Host = "evil.example.net"
	resp, err := h.client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	h.mu.Lock()
	if h.gotHost != "api.example.com" {
		t.Errorf("upstream got Host %q", h.gotHost)
	}
	h.mu.Unlock()
	// A host no secret is mapped to gets no certificate.
	if _, err := h.client().Get("https://other.example.com/"); err == nil {
		t.Fatal("an unmapped host was served")
	}
}

func TestProxyFollowsTheRules(t *testing.T) {
	h := newHarness(t, Rule{Host: "api.example.com", Header: "x-api-key", Value: "old"})
	get := func() (*http.Response, error) {
		c := h.client() // a new connection each time
		return c.Get("https://api.example.com/")
	}
	resp, err := get()
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	h.mu.Lock()
	h.rules = []Rule{{Host: "api.example.com", Header: "x-api-key", Value: "new"}}
	h.mu.Unlock()
	resp, err = get()
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	h.mu.Lock()
	if got := h.got.Get("x-api-key"); got != "new" {
		t.Errorf("x-api-key = %q after the secret changed", got)
	}
	h.rules = nil
	h.mu.Unlock()
	if _, err := get(); err == nil {
		t.Error("a host whose secret was removed is still served")
	}
}

func TestLoadCAKeepsTheSameCA(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadCA(filepath.Join(dir, "c"), filepath.Join(dir, "k"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadCA(filepath.Join(dir, "c"), filepath.Join(dir, "k"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Fingerprint() != b.Fingerprint() {
		t.Error("a second load made a new CA")
	}
}
