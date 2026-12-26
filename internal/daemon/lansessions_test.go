package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A phone keeps a chat's sessions in order with "chat"; what loses one, or
// is a tab group's own, stays refused.
func TestLANSessionRoutes(t *testing.T) {
	t.Parallel()
	const p = "/v1/projects/p"
	reader := state.Phone{Scopes: []string{state.PhoneScopeRead, state.PhoneScopeAnswer, state.PhoneScopeTodos, state.PhoneScopeMerge}}
	for _, c := range []struct{ method, path, scope string }{
		{"GET", p + "/sessions", "read"},
		{"GET", p + "/session-groups", "read"},
		{"POST", p + "/sessions", "chat"},
		{"PATCH", p + "/sessions/s", "chat"},
		{"PATCH", "/v1/projects/_home/sessions/s", "chat"},
		{"PUT", p + "/sessions/order", "chat"},
		{"POST", p + "/sessions/s/close", "chat"},
		{"POST", p + "/sessions/s/reopen", "chat"},
		{"POST", p + "/sessions/s/snooze", "chat"},
		{"POST", p + "/session-groups", "chat"},
		// Adjacent, and refused.
		{"DELETE", p + "/sessions/s", ""},
		{"DELETE", p + "/sessions/s/chat", ""},
		{"DELETE", p + "/sessions/s/lead", ""},
		{"DELETE", p + "/chat", ""},
		{"DELETE", p + "/lead", ""},
		{"POST", p + "/chat/rollover", ""},
		{"POST", p + "/sessions/s/chat/rollover", ""},
		{"POST", p + "/chat/publish", ""},
		{"POST", p + "/sessions/s/chat/publish", ""},
		{"PATCH", p + "/session-groups/g", ""},
		{"DELETE", p + "/session-groups/g", ""},
		{"PUT", p + "/session-groups/order", ""},
		{"PUT", p + "/sessions/s", ""},
		{"POST", p + "/sessions/s/close/x", ""},
		{"PATCH", p + "/sessions/s/x", ""},
	} {
		got := lanRouteOf(c.method, c.path)
		if got.never != "" || got.scope != c.scope {
			t.Errorf("lanRouteOf(%s %s) = %+v, want scope %q", c.method, c.path, got, c.scope)
		}
		if c.scope == state.PhoneScopeChat && got.allows(reader) {
			t.Errorf("a phone without chat may %s %s", c.method, c.path)
		}
	}
}

// A session's PATCH reaches phones whole, so a field added to it does too:
// decide on it for phones (lan.go), then name it here.
func TestLANSessionPatchFields(t *testing.T) {
	t.Parallel()
	var got []string
	for _, f := range reflect.VisibleFields(reflect.TypeFor[api.LeadSessionPatch]()) {
		got = append(got, f.Name)
	}
	if want := []string{"Topic", "Pinned", "Group"}; !slices.Equal(got, want) {
		t.Errorf("a session's PATCH takes %v, and phones may send %v", got, want)
	}
}

// A paired phone renames, pins, groups, orders, snoozes, closes and reopens
// a session through the LAN port, can't delete one, and without "chat" does
// none of it.
func TestPhoneManagesSessions(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if err := d.srv.store.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	a, err := d.client.NewLeadSession(ctx, "p", "Login")
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.client.NewLeadSession(ctx, "p", "Release")
	if err != nil {
		t.Fatal(err)
	}
	do, id := pairBearerPhone(t, d)
	const base = "/api/v1/projects/p"
	send := func(method, path, body string, status int, into any) {
		t.Helper()
		code, out := do(method, base+path, body)
		if code != status {
			t.Fatalf("%s %s = %d %s, want %d", method, path, code, out, status)
		}
		if into != nil {
			if err := json.Unmarshal([]byte(out), into); err != nil {
				t.Fatalf("%s %s: %v: %s", method, path, err, out)
			}
		}
	}
	one := "/sessions/" + a.ID
	patch := func(body string) (s api.LeadSession) {
		t.Helper()
		send("PATCH", one, body, http.StatusOK, &s)
		return s
	}
	list := func(query string) (ids []string) {
		t.Helper()
		var all []api.LeadSession
		send("GET", "/sessions"+query, "", http.StatusOK, &all)
		for _, s := range all {
			if s.ID == a.ID || s.ID == b.ID {
				ids = append(ids, s.ID)
			}
		}
		return ids
	}

	if s := patch(`{"topic":"Login redirect"}`); s.Topic != "Login redirect" {
		t.Errorf("renamed: %+v", s)
	}
	if s := patch(`{"pinned":true}`); !s.Pinned {
		t.Errorf("pinned: %+v", s)
	}
	patch(`{"pinned":false}`)
	send("PUT", "/sessions/order", `{"ids":["`+b.ID+`","`+a.ID+`"]}`, http.StatusOK, nil)
	if got := list(""); !slices.Equal(got, []string{b.ID, a.ID}) {
		t.Errorf("ordered: %v", got)
	}
	var g api.LeadSessionGroup
	send("POST", "/session-groups", `{"name":"Auth","sessions":["`+a.ID+`"]}`, http.StatusCreated, &g)
	if s := patch(`{"group":""}`); g.Name != "Auth" || s.Group != "" {
		t.Errorf("grouped in %+v, then out: %+v", g, s)
	}
	var s api.LeadSession
	send("POST", one+"/snooze", `{"until":"`+time.Now().Add(time.Hour).Format(time.RFC3339)+`"}`, http.StatusOK, &s)
	if s.SnoozedUntil == nil {
		t.Errorf("snoozed: %+v", s)
	}
	send("POST", one+"/snooze", `{}`, http.StatusOK, nil)
	send("POST", one+"/close", "", http.StatusOK, nil)
	if got := list("?closed=true"); !slices.Equal(got, []string{a.ID}) {
		t.Errorf("closed: %v", got)
	}
	send("DELETE", one, "", http.StatusForbidden, nil)
	send("POST", one+"/reopen", "", http.StatusOK, nil)
	if got := list(""); !slices.Contains(got, a.ID) {
		t.Errorf("reopened: %v", got)
	}

	if _, err := d.client.UpdateLANPhone(ctx, id, api.UpdateLANPhoneRequest{Scopes: []string{"read"}}); err != nil {
		t.Fatal(err)
	}
	code, out := do("POST", base+one+"/close", "")
	if code != http.StatusForbidden || !strings.Contains(out, "may not chat") {
		t.Errorf("closing without chat = %d %s", code, out)
	}
}
