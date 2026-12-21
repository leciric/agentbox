package connectors

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/connectors/connectorstest"
	"agentbox/internal/state"
)

// browser answers what the browser coming back to the daemon gets. It keeps
// no connection open, so a sign-in's own listener can close.
func browser(t *testing.T, target string) (int, string) {
	t.Helper()
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := c.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// comeBack is the browser returning to a sign-in's redirect URI with query.
func comeBack(t *testing.T, res api.ConnectResult, query url.Values) (int, string) {
	t.Helper()
	return browser(t, res.RedirectURI+"?"+query.Encode())
}

func stateOf(t *testing.T, res api.ConnectResult) string {
	t.Helper()
	u, err := url.Parse(res.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state")
}

func connecting(t *testing.T, s *Service, fake *connectorstest.Server) api.ConnectResult {
	t.Helper()
	ctx := context.Background()
	if _, err := s.Set(ctx, "pawly", "", "notion", api.SetConnectorRequest{URL: fake.MCP()}); err != nil {
		t.Fatal(err)
	}
	res, _, err := s.Connect(ctx, "pawly", "", "notion")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func statusOf(t *testing.T, s *Service) (string, string) {
	t.Helper()
	c, err := s.State.Connector(context.Background(), "pawly", "", "notion")
	if err != nil {
		t.Fatal(err)
	}
	return s.Status(context.Background(), c, "")
}

func TestCallbackRefusals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		query      func(state string) url.Values
		wantCode   int
		wantPage   string
		wantStatus string // the connector's status once the browser has been and gone
		wantError  string
	}{
		{"somebody else's state", func(string) url.Values { return url.Values{"state": {"guess"}, "code": {"x"}} },
			http.StatusBadRequest, "the sign-in AgentBox is waiting for", api.ConnectorConnecting, ""},
		{"no state at all", func(string) url.Values { return url.Values{"code": {"x"}} },
			http.StatusBadRequest, "the sign-in AgentBox is waiting for", api.ConnectorConnecting, ""},
		{"the user said no", func(st string) url.Values {
			return url.Values{"state": {st}, "error": {"access_denied"}, "error_description": {"User cancelled <b>it</b>"}}
		}, http.StatusOK, "User cancelled &lt;b&gt;it&lt;/b&gt;", api.ConnectorError, "signing in failed: the sign-in was refused: User cancelled"},
		{"an error without a description", func(st string) url.Values { return url.Values{"state": {st}, "error": {"server_error"}} },
			http.StatusOK, "the sign-in was refused: server_error", api.ConnectorError, "refused: server_error"},
		{"no code", func(st string) url.Values { return url.Values{"state": {st}} },
			http.StatusBadRequest, "without a code", api.ConnectorError, "without a code"},
		{"another issuer", func(st string) url.Values {
			return url.Values{"state": {st}, "code": {"x"}, "iss": {"https://evil.test"}}
		},
			http.StatusBadRequest, "different server", api.ConnectorError, "came back from https://evil.test"},
		{"a code the server doesn't know", func(st string) url.Values { return url.Values{"state": {st}, "code": {"forged"}} },
			http.StatusOK, "Not connected", api.ConnectorError, "signing in failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := connectorstest.New()
			defer fake.Close()
			s := newService(t)
			res := connecting(t, s, fake)
			code, body := comeBack(t, res, tc.query(stateOf(t, res)))
			if code != tc.wantCode || !strings.Contains(body, tc.wantPage) {
				t.Errorf("the browser got %d\n%s", code, body)
			}
			status, why := statusOf(t, s)
			if status != tc.wantStatus || !strings.Contains(why, tc.wantError) {
				t.Errorf("status = %s (%s), want %s (%s)", status, why, tc.wantStatus, tc.wantError)
			}
			if tc.wantStatus == api.ConnectorConnecting {
				// Still waiting: its own sign-in goes through after the stranger's request.
				if code, page, err := connectorstest.SignIn(res.AuthorizationURL); err != nil || code != 200 || !strings.Contains(page, "Connected") {
					t.Errorf("the real sign-in after it: %d %v %s", code, err, page)
				}
			}
		})
	}
}

func TestAbandonedSignInKeepsTheEarlierOne(t *testing.T) {
	t.Parallel()
	fake := connectorstest.New()
	defer fake.Close()
	s := newService(t)
	connected(t, s, fake)
	res, _, err := s.Connect(context.Background(), "pawly", "", "notion")
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := comeBack(t, res, url.Values{"state": {stateOf(t, res)}, "error": {"access_denied"}}); code != 200 {
		t.Fatalf("code %d", code)
	}
	if status, why := statusOf(t, s); status != api.ConnectorConnected || why != "" {
		t.Errorf("a refused second sign-in left %s (%s)", status, why)
	}
}

func TestSecondCallbackIsTooLate(t *testing.T) {
	t.Parallel()
	fake := connectorstest.New()
	defer fake.Close()
	s := newService(t)
	// The browser comes back through the daemon's preview proxy.
	mux := http.NewServeMux()
	mux.HandleFunc(CallbackPath, s.ServeCallback)
	daemon := httptest.NewServer(mux)
	defer daemon.Close()
	s.Callback = func() string { return daemon.URL + CallbackPath }
	res := connecting(t, s, fake)
	if res.RedirectURI != daemon.URL+CallbackPath {
		t.Fatalf("redirect = %s", res.RedirectURI)
	}
	if code, page, err := connectorstest.SignIn(res.AuthorizationURL); err != nil || code != 200 || !strings.Contains(page, "signed in to notion") {
		t.Fatalf("sign-in: %d %v %s", code, err, page)
	}
	// The same URL again: nothing waits for it any more.
	code, body := comeBack(t, res, url.Values{"state": {stateOf(t, res)}, "code": {"x"}})
	if code != http.StatusBadRequest || !strings.Contains(body, "a sign-in AgentBox is waiting for") {
		t.Errorf("replay: %d %s", code, body)
	}
	// No state is no sign-in, whatever is pending.
	if code, _ := browser(t, daemon.URL+CallbackPath); code != http.StatusBadRequest {
		t.Errorf("stateless: %d", code)
	}
}

func TestConnectAgainReplacesTheWaitingSignIn(t *testing.T) {
	t.Parallel()
	fake := connectorstest.New()
	defer fake.Close()
	s := newService(t)
	mux := http.NewServeMux()
	mux.HandleFunc(CallbackPath, s.ServeCallback)
	daemon := httptest.NewServer(mux)
	defer daemon.Close()
	s.Callback = func() string { return daemon.URL + CallbackPath }
	first := connecting(t, s, fake)
	second, _, err := s.Connect(context.Background(), "pawly", "", "notion")
	if err != nil {
		t.Fatal(err)
	}
	if stateOf(t, first) == stateOf(t, second) {
		t.Fatal("two sign-ins share a state")
	}
	if code, _ := comeBack(t, first, url.Values{"state": {stateOf(t, first)}, "code": {"x"}}); code != http.StatusBadRequest {
		t.Errorf("the first sign-in's tab was answered %d", code)
	}
	if code, page, err := connectorstest.SignIn(second.AuthorizationURL); err != nil || code != 200 || !strings.Contains(page, "Connected") {
		t.Errorf("second: %d %v", code, err)
	}
}

func TestCloseEndsWaitingSignIns(t *testing.T) {
	t.Parallel()
	fake := connectorstest.New()
	defer fake.Close()
	s := newService(t)
	res := connecting(t, s, fake)
	if status, _ := statusOf(t, s); status != api.ConnectorConnecting {
		t.Fatalf("status = %s", status)
	}
	s.Close()
	if status, _ := statusOf(t, s); status != api.ConnectorDisconnected {
		t.Errorf("after Close: %s", status)
	}
	// Its listener went with it.
	if _, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Get(res.RedirectURI + "?state=x"); err == nil {
		t.Error("the sign-in's listener outlived Close")
	}
}

func TestConnectRefusals(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ctx := context.Background()
	if _, err := s.Set(ctx, "pawly", "", "figma", api.SetConnectorRequest{URL: "https://f.test/mcp", Secret: "FIGMA"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(ctx, "pawly", "", "open", api.SetConnectorRequest{URL: "https://o.test/mcp", Auth: api.ConnectorNone}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"figma": "the secret FIGMA", "open": "no credentials"} {
		if _, _, err := s.Connect(ctx, "pawly", "", name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Connect(%s) = %v, want %q", name, err, want)
		}
	}
	if _, _, err := s.Connect(ctx, "pawly", "", "absent"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("Connect(absent) = %v", err)
	}
	// A server with no OAuth to find.
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if _, err := s.Set(ctx, "pawly", "", "plain", api.SetConnectorRequest{URL: plain.URL + "/mcp"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Connect(ctx, "pawly", "", "plain"); err == nil || !strings.Contains(err.Error(), "won't register AgentBox") {
		t.Errorf("Connect(plain) = %v", err)
	}
}

func TestFailMarksTheConnector(t *testing.T) {
	t.Parallel()
	s := newService(t)
	ts := newTokenServer(t, ok("x", ""))
	c := seed(t, s, ts.URL)
	var told []string
	s.OnChange = func(c state.Connector, _ bool) { told = append(told, c.Error) }
	err := s.fail(context.Background(), c, "the server said no")
	if !errors.Is(err, ErrNotConnected) || !strings.Contains(err.Error(), "notion: the server said no") {
		t.Errorf("fail = %v", err)
	}
	if got := reread(t, s, c); got.Error != "the server said no" || len(told) != 1 || told[0] != got.Error {
		t.Errorf("stored %q, told %v", got.Error, told)
	}
	// A connector that is gone isn't brought back by being failed.
	if err := s.Remove(context.Background(), "pawly", "", "notion"); err != nil {
		t.Fatal(err)
	}
	if err := s.fail(context.Background(), c, "again"); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("fail on a removed connector = %v", err)
	}
	if _, err := s.State.Connector(context.Background(), "pawly", "", "notion"); !errors.Is(err, state.ErrNotFound) {
		t.Error("fail brought the connector back")
	}
}
