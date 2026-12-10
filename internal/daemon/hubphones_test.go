package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A phone the hub passes through is held to what a phone paired on the local
// network may do, is listed among the phones, and is removed for good from
// the computer.
func TestPhoneThroughTheHub(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	// What the tunnel serves to the hub; LAN pairing stays off throughout.
	tunnel := httptest.NewServer(d.srv.hubHandler())
	t.Cleanup(tunnel.Close)
	hub := &phoneClient{t: t, base: tunnel.URL, http: tunnel.Client()}
	as := func(session string) []string {
		return []string{hubapi.HeaderPhone, session, hubapi.HeaderPhoneName, "Pixel 9", hubapi.HeaderPhoneAccount, "reviewer@example.com", hubapi.HeaderPhoneAddr, "203.0.113.9"}
	}
	phone := as("dev_one")
	under := hubapi.EnvironmentPhonePath

	// Only the hub says a request is a phone's, and only below its path.
	if code, body := hub.do("GET", under+"/api/v1/projects", ""); code != http.StatusForbidden {
		t.Errorf("a phone's path without the hub's header = %d %s", code, body)
	}
	if code, body := hub.do("GET", "/v1/settings", "", phone...); code != http.StatusForbidden || !strings.Contains(body, under) {
		t.Errorf("the phone's header on the account's own path = %d %s", code, body)
	}

	code, body := hub.do("GET", under+"/lan/session", "", phone...)
	var session api.LANSession
	if code != http.StatusOK || json.Unmarshal([]byte(body), &session) != nil {
		t.Fatalf("GET /lan/session = %d %s", code, body)
	}
	p := session.Phone
	if p.Name != "Pixel 9" || p.Hub != "reviewer@example.com" || strings.Join(p.Scopes, ",") != strings.Join(state.DefaultPhoneScopes, ",") || p.LastAddr != "203.0.113.9" {
		t.Errorf("the hub's phone = %+v; want the scopes a new pairing gets", p)
	}
	st, err := d.client.LAN(ctx)
	if err != nil || len(st.Phones) != 1 || st.Phones[0].ID != p.ID || st.Phones[0].Hub == "" {
		t.Fatalf("LAN().Phones = %+v, %v", st.Phones, err)
	}
	if code, body := hub.do("GET", under+"/api/v1/projects", "", phone...); code != http.StatusOK {
		t.Errorf("reading projects = %d %s", code, body)
	}

	// The LAN's allowlist, refusals and audit, as they are.
	for _, c := range []struct{ method, path, body string }{
		{"PATCH", "/v1/lan", `{}`},
		{"POST", "/v1/projects", `{"name":"x"}`},
		{"POST", "/v1/remote/connect", `{}`},
		{"GET", "/v1/agents/p/a/terminal", ``},
	} {
		if code, body := hub.do(c.method, under+"/api"+c.path, c.body, phone...); code != http.StatusForbidden {
			t.Errorf("%s %s from the hub's phone = %d %s; want 403", c.method, c.path, code, body)
		}
		if lanRouteOf(c.method, c.path).allows(state.Phone{Scopes: state.PhoneScopes}) {
			t.Errorf("%s %s is one a phone may make: pick another for this test", c.method, c.path)
		}
	}
	if _, err := d.client.UpdateLANPhone(ctx, p.ID, api.UpdateLANPhoneRequest{Scopes: []string{state.PhoneScopeRead}}); err != nil {
		t.Fatal(err)
	}
	if code, body := hub.do("POST", under+"/api/v1/projects/nope/chat/messages", `{"text":"hi"}`, phone...); code != http.StatusForbidden || !strings.Contains(body, "may not chat") {
		t.Errorf("chatting without the chat scope = %d %s", code, body)
	}
	audit, err := d.client.LANPhoneAudit(ctx, p.ID, 0)
	if err != nil || len(audit.Entries) == 0 || audit.Entries[0].Result != "refused" || audit.Entries[0].Addr != "203.0.113.9" {
		t.Errorf("the phone's audit = %+v, %v", audit, err)
	}

	// Removed on the computer, its session can't come back; another can.
	if err := d.client.RemoveLANPhone(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if code, body := hub.do("GET", under+"/api/v1/projects", "", phone...); code != http.StatusUnauthorized || !strings.Contains(body, "removed") {
			t.Errorf("the removed phone's session = %d %s; want 401", code, body)
		}
	}
	if st, _ := d.client.LAN(ctx); len(st.Phones) != 0 {
		t.Errorf("the removed phone came back: %+v", st.Phones)
	}
	again := as("dev_two")
	if code, body := hub.do("GET", under+"/lan/session", "", again...); code != http.StatusOK {
		t.Errorf("a new sign-in = %d %s", code, body)
	}
	// Unpairing from the phone is the same.
	if code, _ := hub.do("POST", under+"/lan/unpair", "", again...); code != http.StatusNoContent {
		t.Errorf("unpairing = %d", code)
	}
	if code, _ := hub.do("GET", under+"/lan/session", "", again...); code != http.StatusUnauthorized {
		t.Errorf("after unpairing = %d", code)
	}
}
