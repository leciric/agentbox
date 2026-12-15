package daemon

import (
	"context"
	"io"
	"net/http"
	"os"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/hubtest"
)

// The listener an AgentBox server's hub gives its daemon is served what any
// environment serves its hub, plus the phones' routes, which the hub is the
// only way to; the daemon's own socket, for its leads and the CLI, is still
// the socket's whole API, to this user alone.
func TestEmbeddedServesTheHubWhatARemoteDoes(t *testing.T) {
	t.Parallel()
	hub := hubtest.New(t)
	d := startTestDaemon(t, t.TempDir(), recordIncus, testConfig{
		poolOnly: "team", poolHub: hub.URL, poolToken: hub.PoolToken(), listen: true,
		phoneURL: "https://hub.example.com/phone/",
	})
	ctx := context.Background()
	do := func(c *api.Client, method, path string) (int, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, "http://daemon"+path, nil)
		resp, err := c.HTTPClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return resp.StatusCode, string(b)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/debug/pprof/"},
		{"GET", "/debug/pprof/heap"},
		{"GET", "/debug/stats"},
		{"POST", "/v1/shutdown"},
		{"GET", "/v1/remote"},
		{"POST", "/v1/remote/pair"},
		{"GET", "/v1/pools"},
		{"PUT", "/v1/pools/team"},
		{"PUT", "/v1/lan/host"},
	} {
		if code, b := do(d.hub, c.method, c.path); code < 400 {
			t.Errorf("%s %s from the hub = %d %s", c.method, c.path, code, b)
		}
	}
	if info, err := d.hub.Version(ctx); err != nil || info.Server == nil {
		t.Errorf("version from the hub = %+v, %v", info, err)
	}
	on := true
	if _, err := d.hub.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on}); err != nil {
		t.Errorf("phones on, from the hub: %v", err)
	}
	if p, err := d.hub.PairLAN(ctx); err != nil || len(p.URLs) == 0 {
		t.Errorf("pairing a phone from the hub = %+v, %v", p, err)
	}
	if code, b := do(d.hub, "GET", lanNetPrefix+"/lan/session"); code != http.StatusUnauthorized {
		t.Errorf("an unpaired phone's session from the hub = %d %s", code, b)
	}

	// The socket: all of it, and this user's alone.
	if code, b := do(d.client, "GET", "/debug/stats"); code != 200 {
		t.Errorf("/debug/stats on the socket = %d %s", code, b)
	}
	if fi, err := os.Stat(d.paths.Socket()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the socket = %v, %v", fi, err)
	}
	if !ServerData(d.paths.Data) {
		t.Error("the data isn't marked as an AgentBox server's")
	}
}
