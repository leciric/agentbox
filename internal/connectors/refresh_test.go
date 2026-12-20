package connectors

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// tokenServer is a scripted token endpoint: it answers each request the way
// answer says, and counts them.
type tokenServer struct {
	*httptest.Server
	mu    sync.Mutex
	hits  int
	forms []url.Values
}

func newTokenServer(t *testing.T, answer func(form url.Values) (int, string)) *tokenServer {
	t.Helper()
	ts := &tokenServer{}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		ts.mu.Lock()
		ts.hits++
		ts.forms = append(ts.forms, r.PostForm)
		ts.mu.Unlock()
		code, body := answer(r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (ts *tokenServer) count() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.hits
}

type seedOpt func(*state.Connector)

// seed stores an OAuth connector that is signed in: its tokens sealed, its
// token endpoint at endpoint.
func seed(t *testing.T, s *Service, endpoint string, opts ...seedOpt) state.Connector {
	t.Helper()
	access, err := s.Secrets.Seal("old-access")
	if err != nil {
		t.Fatal(err)
	}
	refresh, _ := s.Secrets.Seal("old-refresh")
	c := state.Connector{
		Project: "pawly", Name: "notion", URL: "https://mcp.example.test/mcp", Auth: api.ConnectorOAuth, Enabled: true,
		TokenEndpoint: endpoint, ClientID: "cid", Resource: "https://mcp.example.test/mcp",
		AccessToken: access, RefreshToken: refresh, ExpiresAt: time.Now().Add(time.Hour), UpdatedAt: time.Now(),
	}
	for _, o := range opts {
		o(&c)
	}
	if err := s.State.SetConnector(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c
}

func expiresIn(d time.Duration) seedOpt {
	return func(c *state.Connector) { c.ExpiresAt = time.Now().Add(d) }
}
func noRefresh() seedOpt { return func(c *state.Connector) { c.RefreshToken = nil } }

func reread(t *testing.T, s *Service, c state.Connector) state.Connector {
	t.Helper()
	got, err := s.State.Connector(context.Background(), c.Project, c.Agent, c.Name)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func ok(access, refresh string) func(url.Values) (int, string) {
	return func(url.Values) (int, string) {
		body := `{"access_token":"` + access + `","token_type":"Bearer","expires_in":3600`
		if refresh != "" {
			body += `,"refresh_token":"` + refresh + `"`
		}
		return 200, body + `}`
	}
}

func TestHeaderRefreshOutcomes(t *testing.T) {
	t.Parallel()
	grant := func(url.Values) (int, string) {
		return 400, `{"error":"invalid_grant","error_description":"refresh token revoked"}`
	}
	down := func(url.Values) (int, string) { return 503, `upstream down` }
	for _, tc := range []struct {
		name      string
		answer    func(url.Values) (int, string)
		opts      []seedOpt
		force     bool
		wantToken string // the bearer token the request goes with, "" for an error
		wantErr   string
		wantHits  int
		wantMark  string // what's recorded on the connector
	}{
		{name: "good for hours: untouched", answer: down, wantToken: "old-access"},
		{name: "about to expire: refreshed", answer: ok("new-access", "new-refresh"), opts: []seedOpt{expiresIn(time.Minute)}, wantToken: "new-access", wantHits: 1},
		{name: "forced while still good", answer: ok("new-access", ""), force: true, wantToken: "new-access", wantHits: 1},
		{name: "refresh token revoked", answer: grant, opts: []seedOpt{expiresIn(time.Minute)}, wantErr: "no longer accepts its sign-in", wantHits: 1, wantMark: "refresh token revoked"},
		{name: "server down, token still works", answer: down, opts: []seedOpt{expiresIn(time.Minute)}, wantToken: "old-access", wantHits: 1},
		{name: "server down, token expired", answer: down, opts: []seedOpt{expiresIn(-time.Minute)}, wantErr: "couldn't renew notion's sign-in", wantHits: 1},
		{name: "server down, forced after a refusal", answer: down, force: true, wantErr: "couldn't renew", wantHits: 1},
		{name: "expired with nothing to renew it", answer: down, opts: []seedOpt{expiresIn(-time.Second), noRefresh()}, wantErr: "gave no way to renew it", wantMark: "gave no way to renew it"},
		{name: "forced with nothing to renew it", answer: down, opts: []seedOpt{noRefresh()}, force: true, wantErr: "gave no way to renew it", wantMark: "gave no way to renew it"},
		{name: "expiring but can't be renewed yet works", answer: down, opts: []seedOpt{expiresIn(time.Minute), noRefresh()}, wantToken: "old-access"},
		{name: "a token that never expires isn't refreshed", answer: down, opts: []seedOpt{func(c *state.Connector) { c.ExpiresAt = time.Time{} }}, wantToken: "old-access"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newService(t)
			ts := newTokenServer(t, tc.answer)
			c := seed(t, s, ts.URL, tc.opts...)
			name, value, err := s.Header(context.Background(), c, "", tc.force)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil || name != "Authorization" || value != "Bearer "+tc.wantToken {
				t.Fatalf("Header = %q %q, %v; want Bearer %s", name, value, err, tc.wantToken)
			}
			if ts.count() != tc.wantHits {
				t.Errorf("token endpoint hit %d times, want %d", ts.count(), tc.wantHits)
			}
			got := reread(t, s, c)
			if tc.wantMark == "" && got.Error != "" {
				t.Errorf("connector marked %q after a failure that may pass", got.Error)
			}
			if tc.wantMark != "" {
				if !strings.Contains(got.Error, tc.wantMark) {
					t.Errorf("connector error = %q, want %q", got.Error, tc.wantMark)
				}
				if status, why := s.Status(context.Background(), got, ""); status != api.ConnectorError || why != got.Error {
					t.Errorf("Status = %s, %q", status, why)
				}
				// Once marked, nothing is sent to the server again.
				hits := ts.count()
				if _, _, err := s.Header(context.Background(), got, "", true); !errors.Is(err, ErrNotConnected) {
					t.Errorf("Header on a marked connector = %v", err)
				}
				if ts.count() != hits {
					t.Error("a marked connector still asked the token endpoint")
				}
			}
		})
	}
}

func TestRefreshKeepsOrRotatesTheRefreshToken(t *testing.T) {
	t.Parallel()
	s := newService(t)
	rotating := true
	ts := newTokenServer(t, func(f url.Values) (int, string) {
		if rotating {
			return ok("a2", "r2")(f)
		}
		return ok("a3", "")(f)
	})
	c := seed(t, s, ts.URL, expiresIn(time.Minute), func(c *state.Connector) { c.Granted = "read write" })
	ctx := context.Background()
	if _, _, err := s.Header(ctx, c, "", false); err != nil {
		t.Fatal(err)
	}
	got := reread(t, s, c)
	if r, _ := s.Secrets.Open(got.RefreshToken); r != "r2" || got.Granted != "read write" {
		t.Errorf("after a rotating refresh: refresh %q, scopes %q", r, got.Granted)
	}
	if f := ts.forms[0]; f.Get("grant_type") != "refresh_token" || f.Get("refresh_token") != "old-refresh" || f.Get("client_id") != "cid" || f.Get("resource") == "" {
		t.Errorf("the refresh sent %v", f)
	}
	// A server that doesn't rotate keeps the old refresh token.
	rotating = false
	got.ExpiresAt = time.Now().Add(time.Second)
	if err := s.State.UpdateConnector(ctx, got); err != nil {
		t.Fatal(err)
	}
	if _, v, err := s.Header(ctx, got, "", false); err != nil || v != "Bearer a3" {
		t.Fatalf("Header = %q, %v", v, err)
	}
	if r, _ := s.Secrets.Open(reread(t, s, c).RefreshToken); r != "r2" {
		t.Errorf("refresh token = %q, want r2 kept", r)
	}
}

func TestForcedRefreshAfterAnotherRequestAlreadyReplacedTheToken(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ts := newTokenServer(t, ok("never", ""))
	stale := seed(t, s, ts.URL)
	// Another request refreshed meanwhile: the stored token isn't the one the 401 was for.
	newer := stale
	newer.AccessToken, _ = s.Secrets.Seal("replaced")
	if err := s.State.UpdateConnector(context.Background(), newer); err != nil {
		t.Fatal(err)
	}
	_, v, err := s.Header(context.Background(), stale, "", true)
	if err != nil || v != "Bearer replaced" || ts.count() != 0 {
		t.Fatalf("Header = %q, %v after %d refreshes", v, err, ts.count())
	}
}

func TestHeaderWithoutASignIn(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ctx := context.Background()
	for _, tc := range []struct {
		project, agent, want string
	}{
		{"pawly", "", "agentbox connector connect pawly notion"},
		{"pawly", "agent-1", "agentbox connector connect pawly/agent-1 notion"},
		{"", "", "agentbox connector connect --global notion"},
	} {
		c := state.Connector{Project: tc.project, Agent: tc.agent, Name: "notion", URL: "https://x.test/mcp", Auth: api.ConnectorOAuth, Enabled: true}
		if err := s.State.SetConnector(ctx, c); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Header(ctx, c, "", false); !errors.Is(err, ErrNotConnected) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err = %v, want %q", tc, err, tc.want)
		}
		if status, _ := s.Status(ctx, c, ""); status != api.ConnectorDisconnected {
			t.Errorf("status = %s", status)
		}
	}
	// A connector that was removed while the request was on its way.
	if _, _, err := s.Header(ctx, state.Connector{Project: "pawly", Name: "gone", Auth: api.ConnectorOAuth}, "", false); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestSecretConnectorsHeaderAndStatus(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ctx := context.Background()
	c, err := s.Set(ctx, "pawly", "", "figma", api.SetConnectorRequest{URL: "https://mcp.figma.test/mcp", Secret: "FIGMA", Header: "X-Figma-Token"})
	if err != nil {
		t.Fatal(err)
	}
	if status, why := s.Status(ctx, c, ""); status != api.ConnectorError || !strings.Contains(why, "agentbox secrets set pawly FIGMA") {
		t.Errorf("unset secret: %s, %q", status, why)
	}
	if _, _, err := s.Header(ctx, c, "", false); !errors.Is(err, ErrNotConnected) || !strings.Contains(err.Error(), "FIGMA") {
		t.Errorf("Header with the secret unset = %v", err)
	}
	if _, err := s.Secrets.Set(ctx, "pawly", "", "FIGMA", "tok"); err != nil {
		t.Fatal(err)
	}
	if n, v, err := s.Header(ctx, c, "", false); err != nil || n != "X-Figma-Token" || v != "tok" {
		t.Errorf("Header = %q %q, %v", n, v, err)
	}
	// The default is a bearer Authorization, and an agent's own value wins for its requests.
	b, err := s.Set(ctx, "pawly", "", "linear", api.SetConnectorRequest{URL: "https://mcp.linear.test/mcp", Secret: "LINEAR"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.Secrets.Set(ctx, "pawly", "", "LINEAR", "project-key")
	_, _ = s.Secrets.Set(ctx, "pawly", "agent-1", "LINEAR", "agent-key")
	if n, v, _ := s.Header(ctx, b, "", false); n != "Authorization" || v != "Bearer project-key" {
		t.Errorf("project value: %q %q", n, v)
	}
	if _, v, _ := s.Header(ctx, b, "agent-1", false); v != "Bearer agent-key" {
		t.Errorf("agent value: %q", v)
	}
	// No auth sends nothing.
	n, err := s.Set(ctx, "pawly", "", "open", api.SetConnectorRequest{URL: "https://mcp.open.test/mcp", Auth: api.ConnectorNone})
	if err != nil {
		t.Fatal(err)
	}
	if h, v, err := s.Header(ctx, n, "", false); h != "" || v != "" || err != nil {
		t.Errorf("none: %q %q %v", h, v, err)
	}
	if status, _ := s.Status(ctx, n, ""); status != api.ConnectorConnected {
		t.Errorf("none status = %s", status)
	}
}

func TestWideSecretConnectorsShareAValueUntilTheLastGoes(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ctx := context.Background()
	var changes []string
	s.OnChange = func(c state.Connector, removed bool) {
		changes = append(changes, c.Name+map[bool]string{true: " removed", false: ""}[removed])
	}
	a, err := s.Set(ctx, "", "", "a", api.SetConnectorRequest{URL: "https://a.test/mcp", Secret: "SHARED"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(ctx, "", "", "b", api.SetConnectorRequest{URL: "https://b.test/mcp", Secret: "SHARED"}); err != nil {
		t.Fatal(err)
	}
	if status, why := s.Status(ctx, a, ""); status != api.ConnectorError || !strings.Contains(why, "add it again with its value") {
		t.Errorf("before the value: %s %q", status, why)
	}
	if err := s.SetSecret(ctx, "SHARED", "v"); err != nil {
		t.Fatal(err)
	}
	if status, _ := s.Status(ctx, a, "any-agent"); status != api.ConnectorConnected {
		t.Errorf("status = %s", status)
	}
	if _, v, err := s.Header(ctx, a, "agent-1", false); err != nil || v != "Bearer v" {
		t.Errorf("Header = %q, %v", v, err)
	}
	if err := s.Remove(ctx, "", "", "a"); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Secrets.Resolve(ctx, "", "", "SHARED"); err != nil || v != "v" {
		t.Errorf("the value went with the first connector: %q, %v", v, err)
	}
	if err := s.Remove(ctx, "", "", "b"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Secrets.Resolve(ctx, "", "", "SHARED"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("the value outlived its last connector: %v", err)
	}
	if err := s.Remove(ctx, "", "", "b"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("removing twice = %v", err)
	}
	if got := strings.Join(changes, ","); got != "a,b,a removed,b removed" {
		t.Errorf("OnChange saw %q", got)
	}
}

func TestInfo(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ts := newTokenServer(t, ok("x", ""))
	now := time.Now().Round(time.Second)
	c := seed(t, s, ts.URL, func(c *state.Connector) { c.ConnectedAt = now; c.Granted = "read"; c.Issuer = "https://issuer.test" })
	got := s.Info(context.Background(), c, nil)
	if got.Name != "notion" || got.Scope != "project" || got.Status != api.ConnectorConnected || got.Agents == nil || len(got.Agents) != 0 ||
		got.ExpiresAt == nil || got.ConnectedAt == nil || !got.ConnectedAt.Equal(now) || got.Scopes != "read" || got.Issuer != "https://issuer.test" {
		t.Errorf("Info = %+v", got)
	}
	// A connector without a token shows no expiry, and one that failed says why.
	c.AccessToken, c.Error, c.ConnectedAt = nil, "connect it again", time.Time{}
	got = s.Info(context.Background(), c, []string{"agent-1"})
	if got.ExpiresAt != nil || got.ConnectedAt != nil || got.Status != api.ConnectorError || got.Error != "connect it again" || len(got.Agents) != 1 {
		t.Errorf("Info = %+v", got)
	}
	if w := s.Info(context.Background(), state.Connector{Name: "w", Auth: api.ConnectorNone}, nil); w.Scope != state.ScopeAgentBox {
		t.Errorf("wide scope = %q", w.Scope)
	}
}

func TestRefreshDueSweep(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ctx := context.Background()
	ts := newTokenServer(t, func(f url.Values) (int, string) {
		if f.Get("refresh_token") == "old-refresh" {
			return ok("swept", "")(f)
		}
		return 400, `{"error":"invalid_grant"}`
	})
	mk := func(name string, opts ...seedOpt) {
		seed(t, s, ts.URL, append([]seedOpt{func(c *state.Connector) { c.Name = name }}, opts...)...)
	}
	mk("due", expiresIn(5*time.Minute))
	mk("far", expiresIn(time.Hour))
	mk("never", func(c *state.Connector) { c.ExpiresAt = time.Time{} })
	mk("norefresh", expiresIn(time.Minute), noRefresh())
	mk("failed", expiresIn(time.Minute), func(c *state.Connector) { c.Error = "connect again" })
	mk("revoked", expiresIn(time.Minute), func(c *state.Connector) { c.RefreshToken, _ = s.Secrets.Seal("revoked-one") })
	// A connector that isn't OAuth is not the sweep's business.
	if err := s.State.SetConnector(ctx, state.Connector{Project: "pawly", Name: "key", URL: "https://k.test/mcp", Auth: api.ConnectorSecret, Secret: "K", Header: "Authorization"}); err != nil {
		t.Fatal(err)
	}
	err := s.RefreshDue(ctx)
	if err == nil || !strings.Contains(err.Error(), "pawly/revoked") || strings.Contains(err.Error(), "due") || strings.Contains(err.Error(), "far") {
		t.Fatalf("RefreshDue = %v, want only revoked's failure", err)
	}
	if ts.count() != 2 {
		t.Errorf("the sweep asked the token endpoint %d times, want 2 (due, revoked)", ts.count())
	}
	if c, _ := s.State.Connector(ctx, "pawly", "", "due"); func() string { v, _ := s.Secrets.Open(c.AccessToken); return v }() != "swept" {
		t.Error("the due connector wasn't refreshed")
	}
	if c, _ := s.State.Connector(ctx, "pawly", "", "revoked"); c.Error == "" {
		t.Error("the revoked connector wasn't marked")
	}
	if err := s.RefreshDue(ctx); err == nil || ts.count() != 2 {
		// revoked is marked now, so it is skipped; due was refreshed an hour ahead.
		if err != nil {
			t.Errorf("second sweep = %v", err)
		}
		if ts.count() != 2 {
			t.Errorf("second sweep asked again: %d", ts.count())
		}
	}
}

func TestOpenSealedValuesFailCleanly(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ts := newTokenServer(t, ok("x", ""))
	c := seed(t, s, ts.URL, expiresIn(time.Minute), func(c *state.Connector) { c.RefreshToken = []byte("not sealed at all") })
	if _, _, err := s.Header(context.Background(), c, "", false); err == nil || ts.count() != 0 {
		t.Errorf("a refresh token that doesn't open: err = %v, hits %d", err, ts.count())
	}
	c = seed(t, s, ts.URL, func(c *state.Connector) { c.AccessToken = []byte("garbage") })
	if _, _, err := s.Header(context.Background(), c, "", false); err == nil {
		t.Error("an access token that doesn't open was sent")
	}
	// A client secret that doesn't open.
	c = seed(t, s, ts.URL, expiresIn(time.Minute), func(c *state.Connector) { c.ClientSecret = []byte("garbage") })
	if _, _, err := s.Header(context.Background(), c, "", false); err == nil {
		t.Error("a client secret that doesn't open was used")
	}
	// One that does is sent as the client's secret.
	sealed, _ := s.Secrets.Seal("csecret")
	c = seed(t, s, ts.URL, expiresIn(time.Minute), func(c *state.Connector) { c.ClientSecret = sealed; c.TokenAuth = "client_secret_post" })
	if _, _, err := s.Header(context.Background(), c, "", false); err != nil {
		t.Fatal(err)
	}
	if f := ts.forms[len(ts.forms)-1]; f.Get("client_secret") != "csecret" {
		t.Errorf("sent %v", f)
	}
}
