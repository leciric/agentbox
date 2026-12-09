package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// TestLANRunnerRoutes: choosing what a chat runs on is chatting; signing in
// and managing accounts never reach a phone.
func TestLANRunnerRoutes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ method, path, scope string }{
		{"PUT", "/v1/projects/p/chat/runner", "chat"},
		{"PUT", "/v1/projects/p/sessions/s1/chat/runner", "chat"},
		{"PUT", "/v1/agents/p/a/chat/runner", "chat"},
		{"GET", "/v1/projects/p/chat/runners", "read"},
		{"GET", "/v1/projects/p/sessions/s1/chat/runners", "read"},
		{"GET", "/v1/agents/p/a/chat/runners", "read"},
		// Adjacent, and refused.
		{"POST", "/v1/projects/p/chat/runner", ""},
		{"DELETE", "/v1/projects/p/chat/runner", ""},
		{"PUT", "/v1/projects/p/chat/runners", ""},
		{"PUT", "/v1/projects/p/chat/runner/x", ""},
		{"GET", "/v1/projects/p/chat/runner", ""},
		{"PATCH", "/v1/projects/p", ""},
		{"GET", "/v1/claude-accounts", ""},
		{"GET", "/v1/accounts", ""},
	} {
		got := lanRouteOf(c.method, c.path)
		if got.never != "" || got.scope != c.scope {
			t.Errorf("lanRouteOf(%s %s) = %+v, want scope %q", c.method, c.path, got, c.scope)
		}
	}
	// Signing in, adding and removing accounts and their tokens: never.
	for _, route := range []string{
		"POST /v1/auth/claude", "GET /v1/auth/claude", "DELETE /v1/auth/claude/work", "POST /v1/auth/codex",
		"GET /v1/auth/accounts", "PUT /v1/auth/claude/default",
		"GET /v1/projects/p/credentials", "GET /v1/agents/p/a/secrets",
	} {
		method, path, _ := strings.Cut(route, " ")
		if got := lanRouteOf(method, path); got.never == "" {
			t.Errorf("lanRouteOf(%s) = %+v, want it refused to every phone", route, got)
		}
	}
	reader := state.Phone{Scopes: []string{state.PhoneScopeRead, state.PhoneScopeAnswer, state.PhoneScopeMerge}}
	if lanRouteOf("PUT", "/v1/projects/p/chat/runner").allows(reader) {
		t.Error("a phone without chat may choose a chat's account")
	}
}

// TestPhoneSwitchesTheLeadsAccount: a paired phone lists the lead's tools and
// accounts, with no token and no reason naming the computer's logins, and
// moves the chat to another account already signed in; one the project may
// not use, or a tool with no login, is refused; and a phone that may only
// read can't.
func TestPhoneSwitchesTheLeadsAccount(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	creds := credentials.Store{Dir: d.paths.Credentials()}
	const token = "sk-ant-oat01-SECRET"
	for _, name := range []string{"default", "work", "other"} {
		if err := creds.SaveClaudeToken(name, token+name); err != nil {
			t.Fatal(err)
		}
	}
	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.UpdateProject(ctx, p.Name, api.UpdateProjectRequest{ClaudeAccounts: &[]string{"default", "work"}}); err != nil {
		t.Fatal(err)
	}

	d.srv.lan.mu.Lock()
	d.srv.lan.own = true
	d.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	d.srv.lan.mu.Unlock()
	port := freePort(t)
	on := true
	if _, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port}); err != nil {
		t.Fatal(err)
	}
	pairing, err := d.client.PairLAN(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(api.LANPairRequest{Secret: secretOf(t, pairing), Name: "Pixel", Bearer: true})
	phone := &phoneClient{t: t, base: "http://127.0.0.1:" + strconv.Itoa(port), http: &http.Client{Timeout: 10 * time.Second}}
	code, out := phone.do("POST", "/lan/pair", string(body))
	if code != http.StatusOK {
		t.Fatalf("pairing = %d %s", code, out)
	}
	var session api.LANSession
	if err := json.Unmarshal([]byte(out), &session); err != nil {
		t.Fatal(err)
	}
	auth := []string{"Authorization", "Bearer " + session.Token}
	chat := "/api/v1/projects/" + p.Name + "/chat"

	// The list: names and usage, nothing of a token, and no reason why a
	// tool isn't signed in (the computer is still told).
	code, out = phone.do("GET", chat+"/runners", "", auth...)
	if code != http.StatusOK {
		t.Fatalf("GET runners = %d %s", code, out)
	}
	for _, leak := range []string{token, "sk-ant", "agentbox auth", d.paths.Credentials(), `"reason"`} {
		if strings.Contains(out, leak) {
			t.Errorf("the phone's runners carry %q: %s", leak, out)
		}
	}
	var runners api.LeadRunners
	if err := json.Unmarshal([]byte(out), &runners); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range runners.Runners {
		if r.Tool == "claude" {
			for _, a := range r.Accounts {
				names = append(names, a.Name)
			}
		}
		if r.Tool == "codex" && r.Ready {
			t.Errorf("codex is ready with no login: %+v", r)
		}
	}
	if runners.Account != "default" || strings.Join(names, ",") != "default,work" {
		t.Errorf("the phone's runners = %+v, Claude Code's accounts %v", runners, names)
	}
	if host, err := d.client.ChatRunners(ctx, p.Name); err != nil || !strings.Contains(host.Runners[1].Reason+host.Runners[2].Reason+host.Runners[3].Reason, "agentbox auth") {
		t.Errorf("the computer's runners = %+v, %v; want it told how to sign in", host.Runners, err)
	}

	// Choosing: an account signed in and allowed moves the chat to it.
	code, out = phone.do("PUT", chat+"/runner", `{"tool":"claude","account":"work"}`, auth...)
	if code != http.StatusOK || strings.Contains(out, token) {
		t.Fatalf("PUT runner work = %d %s", code, out)
	}
	if r, err := d.client.ChatRunners(ctx, p.Name); err != nil || r.Chosen != "work" || r.Account != "work" {
		t.Errorf("after the phone chose work: %+v, %v", r, err)
	}
	// Refused: an account the project doesn't allow, one that isn't there,
	// and a tool with no login. None signs anything in.
	for _, req := range []string{`{"tool":"claude","account":"other"}`, `{"tool":"claude","account":"new"}`, `{"tool":"codex"}`} {
		if code, out := phone.do("PUT", chat+"/runner", req, auth...); code < 400 || strings.Contains(out, token) {
			t.Errorf("PUT runner %s = %d %s, want it refused", req, code, out)
		}
	}
	if r, err := d.client.ChatRunners(ctx, p.Name); err != nil || r.Chosen != "work" || r.Tool != "claude" {
		t.Errorf("after the refusals: %+v, %v; want still work", r, err)
	}
	// Signing in and managing accounts stay the computer's.
	for _, route := range [][2]string{{"POST", "/api/v1/auth/claude"}, {"GET", "/api/v1/auth/claude"}, {"DELETE", "/api/v1/auth/claude/work"}} {
		if code, out := phone.do(route[0], route[1], `{"name":"x","token":"y"}`, auth...); code != http.StatusForbidden {
			t.Errorf("%s %s = %d %s, want 403", route[0], route[1], code, out)
		}
	}

	// A phone that may only read sees the list but chooses nothing.
	if _, err := d.client.UpdateLANPhone(ctx, session.Phone.ID, api.UpdateLANPhoneRequest{Scopes: []string{state.PhoneScopeRead}}); err != nil {
		t.Fatal(err)
	}
	if code, out := phone.do("GET", chat+"/runners", "", auth...); code != http.StatusOK {
		t.Errorf("a reader's GET runners = %d %s", code, out)
	}
	if code, out := phone.do("PUT", chat+"/runner", `{"tool":"claude","account":"default"}`, auth...); code != http.StatusForbidden {
		t.Errorf("a reader's PUT runner = %d %s, want 403", code, out)
	}
	if r, err := d.client.ChatRunners(ctx, p.Name); err != nil || r.Chosen != "work" {
		t.Errorf("after the reader's try: %+v, %v", r, err)
	}
}
