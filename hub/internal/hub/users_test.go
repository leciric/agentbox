package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
)

func TestOnlyTheOwnerManagesUsers(t *testing.T) {
	h := newTestHub(t)
	owner := h.claim()
	member := h.signIn("bo@example.com")
	ana := decode[hubapi.HubUserEntry](t, h.do("POST", hubapi.PathUsers, owner, hubapi.HubAddUserRequest{Email: "ana@example.com"}), http.StatusCreated)

	for _, c := range []struct{ method, path string }{
		{"GET", hubapi.PathUsers},
		{"POST", hubapi.PathUsers},
		{"DELETE", hubapi.PathUsers + "/" + ana.ID},
	} {
		var body any
		if c.method == "POST" {
			body = hubapi.HubAddUserRequest{Email: "eve@example.com"}
		}
		if code := status(h.do(c.method, c.path, member, body)); code != http.StatusForbidden {
			t.Errorf("a member's %s %s: %d, want 403", c.method, c.path, code)
		}
		if code := status(h.do(c.method, c.path, "", body)); code != http.StatusUnauthorized {
			t.Errorf("a signed-out %s %s: %d, want 401", c.method, c.path, code)
		}
	}
	if _, err := h.store.UserByEmail(context.Background(), "eve@example.com"); err == nil {
		t.Error("a member added a user")
	}
	if _, err := h.store.UserByID(context.Background(), ana.ID); err != nil {
		t.Errorf("a member removed a user: %v", err)
	}
	// The page: not there for a member, and in the owner's navigation only.
	if resp, _ := send(t, h.browser(member), "GET", h.http.URL+"/hub/users"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a member's /hub/users: %d, want 404", resp.StatusCode)
	}
	if _, body := send(t, h.browser(member), "GET", h.http.URL+"/hub/devices"); strings.Contains(body, `href="/hub/users"`) {
		t.Error("a member's navigation links to Users")
	}
	if resp, _ := send(t, h.browser(""), "GET", h.http.URL+"/hub/users"); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("a signed-out /hub/users: %d, want a redirect", resp.StatusCode)
	}
	resp, body := send(t, h.browser(owner), "GET", h.http.URL+"/hub/users")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="user-form"`) || !strings.Contains(body, "<title>Users · ") {
		t.Errorf("the owner's /hub/users: %d", resp.StatusCode)
	}
	// A form on another site can't add a user with the owner's cookie.
	if resp, _ := send(t, h.browser(owner), "POST", h.http.URL+hubapi.PathUsers, "Origin", "https://evil.example"); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site POST: %d, want 403", resp.StatusCode)
	}
}

func TestAddingAndRemovingUsers(t *testing.T) {
	h := newTestHub(t)
	owner := h.claim()
	add := func(email string) *http.Response {
		return h.do("POST", hubapi.PathUsers, owner, hubapi.HubAddUserRequest{Email: email, Name: "  Ana  Lima "})
	}
	ana := decode[hubapi.HubUserEntry](t, add(" Ana@Example.com "), http.StatusCreated)
	if ana.Email != "ana@example.com" || ana.Name != "Ana Lima" || ana.Owner || ana.CreatedAt.IsZero() {
		t.Fatalf("added %+v", ana)
	}
	if code := status(add("ANA@example.com")); code != http.StatusConflict {
		t.Errorf("adding her twice: %d, want 409", code)
	}
	for _, bad := range []string{"", "ana", "Ana <ana@example.com>", "a@b@c"} {
		if code := status(add(bad)); code != http.StatusBadRequest {
			t.Errorf("adding %q: %d, want 400", bad, code)
		}
	}

	// Added, she has no password: signing in with an empty one fails as an
	// unknown email does.
	resp := h.do("POST", hubapi.PathLogin, "", hubapi.HubLoginRequest{Email: "ana@example.com", Password: ""})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a password sign-in for a user with none: %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	users := decode[[]hubapi.HubUserEntry](t, h.do("GET", hubapi.PathUsers, owner, nil), 200)
	if len(users) != 2 || !users[0].Owner || users[0].Email != "" || users[1].ID != ana.ID {
		t.Fatalf("users %+v", users)
	}

	// The owner can't remove themselves.
	if code := status(h.do("DELETE", hubapi.PathUsers+"/"+users[0].ID, owner, nil)); code != http.StatusBadRequest {
		t.Errorf("removing the owner: %d, want 400", code)
	}
	if code := status(h.do("DELETE", hubapi.PathUsers+"/usr_missing", owner, nil)); code != http.StatusNotFound {
		t.Errorf("removing nobody: %d, want 404", code)
	}

	// Removing a user signs them out of every device, and their
	// environment's connection ends.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u, _ := h.store.UserByID(ctx, ana.ID)
	sess, token, err := h.server.newSession(ctx, u, "phone")
	if err != nil {
		t.Fatal(err)
	}
	env, envToken, err := h.server.addEnvironment(ctx, u, "laptop", false)
	if err != nil {
		t.Fatal(err)
	}
	conn := h.connectEnvironment(ctx, envToken)
	if code := status(h.do("GET", hubapi.PathMe, token, nil)); code != http.StatusOK {
		t.Fatalf("her session before: %d", code)
	}
	if code := status(h.do("DELETE", hubapi.PathUsers+"/"+ana.ID, owner, nil)); code != http.StatusNoContent {
		t.Fatalf("removing her: %d", code)
	}
	if code := status(h.do("GET", hubapi.PathMe, token, nil)); code != http.StatusUnauthorized {
		t.Errorf("her session after: %d, want 401", code)
	}
	if _, err := h.store.Session(ctx, sess.TokenHash, sess.CreatedAt); err == nil {
		t.Error("her session is still stored")
	}
	for deadline := time.Now().Add(5 * time.Second); h.server.heldEnvironment(env.ID) != nil || conn.Status().Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("her environment is still connected")
		}
	}
	if envs, _ := h.store.Environments(ctx, ana.ID); len(envs) != 0 {
		t.Errorf("her environments are left: %+v", envs)
	}
	if code := status(h.do("GET", hubapi.PathMe, owner, nil)); code != http.StatusOK {
		t.Errorf("the owner was signed out too: %d", code)
	}
}

// With EveryoneAdmin, every signed-in user has the owner's rights, but for
// the two kept to the owner: being removed, and the setup link.
func TestEveryoneAdmin(t *testing.T) {
	h := newTestHub(t)
	h.server.EveryoneAdmin = true
	owner := h.claim()
	member := h.signIn("bo@example.com")
	other := h.signIn("cy@example.com")

	// Users: listed, with the owner marked, added and removed by a member.
	users := decode[[]hubapi.HubUserEntry](t, h.do("GET", hubapi.PathUsers, member, nil), http.StatusOK)
	if len(users) != 3 || !users[0].Owner || users[1].Owner || users[2].Owner {
		t.Fatalf("a member's users = %+v", users)
	}
	ownerID := users[0].ID
	ana := decode[hubapi.HubUserEntry](t, h.do("POST", hubapi.PathUsers, member, hubapi.HubAddUserRequest{Email: "ana@example.com"}), http.StatusCreated)
	if ana.Owner {
		t.Errorf("an added user is the owner: %+v", ana)
	}
	for _, id := range []string{ana.ID, users[2].ID} {
		if code := status(h.do("DELETE", hubapi.PathUsers+"/"+id, member, nil)); code != http.StatusNoContent {
			t.Errorf("a member removing %s: %d, want 204", id, code)
		}
	}
	if code := status(h.do("GET", hubapi.PathMe, other, nil)); code != http.StatusUnauthorized {
		t.Errorf("a removed user's session: %d, want 401", code)
	}
	// Kept to the owner: nobody removes them.
	if code := status(h.do("DELETE", hubapi.PathUsers+"/"+ownerID, member, nil)); code != http.StatusBadRequest {
		t.Errorf("a member removing the owner: %d, want 400", code)
	}
	if _, err := h.store.UserByID(context.Background(), ownerID); err != nil {
		t.Fatalf("the owner is gone: %v", err)
	}

	// The pool: tokens, queue, stats, history, report and ending a placement.
	tok := decode[hubapi.PoolTokenCreated](t, h.do("POST", hubapi.PathPoolTokens, member, hubapi.PoolTokenRequest{Kind: hubapi.PoolTokenUser, Label: "team"}), http.StatusCreated)
	for _, path := range []string{hubapi.PathPoolTokens, hubapi.PathPoolQueue, hubapi.PathPoolStats, hubapi.PathPoolHistory, hubapi.PathPoolReport} {
		if code := status(h.do("GET", path, member, nil)); code != http.StatusOK {
			t.Errorf("a member's GET %s: %d, want 200", path, code)
		}
	}
	if code := status(h.do("DELETE", hubapi.PathPoolQueue+"/pl_none", member, nil)); code != http.StatusNotFound {
		t.Errorf("a member ending a placement that isn't: %d, want 404 (not 403)", code)
	}
	if code := status(h.do("DELETE", hubapi.PathPoolTokens+"/"+tok.ID, member, nil)); code != http.StatusNoContent {
		t.Errorf("a member revoking a token: %d, want 204", code)
	}

	// The pages show a member the owner's controls, as an admin.
	for _, page := range []string{"agents", "pool", "secrets", "users"} {
		if resp, _ := send(t, h.browser(member), "GET", h.http.URL+"/hub/"+page); resp.StatusCode != http.StatusOK {
			t.Errorf("a member's /hub/%s: %d, want 200", page, resp.StatusCode)
		}
	}
	_, body := send(t, h.browser(member), "GET", h.http.URL+"/hub/devices")
	if !strings.Contains(body, `href="/hub/users"`) || !strings.Contains(body, `href="/hub/agents"`) || !strings.Contains(body, "<span>Admin") || !strings.Contains(body, "const admin =  true ") {
		t.Error("a member's navigation lacks the admin's pages, or doesn't call them Admin")
	}
	if _, body := send(t, h.browser(owner), "GET", h.http.URL+"/hub/devices"); !strings.Contains(body, "<span>Owner") {
		t.Error("the owner isn't called Owner")
	}

	// What is each user's own stays theirs: a member sees only their devices.
	if devices := decode[[]hubapi.HubDevice](t, h.do("GET", hubapi.PathDevices, member, nil), http.StatusOK); len(devices) != 1 || !devices[0].Current {
		t.Errorf("a member's devices = %+v, want only their own", devices)
	}

	// Kept to the owner: a setup link signs the owner in, never an admin.
	link, claim, err := NewSetupLink(context.Background(), h.store, h.http.URL)
	if err != nil || claim {
		t.Fatalf("NewSetupLink: %v, claim %v", err, claim)
	}
	_, secret, _ := strings.Cut(link, "#")
	if s := decode[hubapi.HubSession](t, h.do("POST", hubapi.PathSetup, "", hubapi.HubSetupRequest{Secret: secret, Label: "recovered"}), http.StatusOK); s.User.ID != ownerID {
		t.Errorf("the setup link signed in %s, want the owner %s", s.User.ID, ownerID)
	}
}

// Off, the default, a member is no admin, and the pages say Member.
func TestMemberIsNoAdminByDefault(t *testing.T) {
	h := newTestHub(t)
	h.claim()
	member := h.signIn("bo@example.com")
	_, body := send(t, h.browser(member), "GET", h.http.URL+"/hub/devices")
	if !strings.Contains(body, "<span>Member") || !strings.Contains(body, "const admin =  false ") || strings.Contains(body, `href="/hub/agents"`) {
		t.Error("a member is shown the admin's controls")
	}
	for _, path := range []string{hubapi.PathPoolTokens, hubapi.PathPoolStats, hubapi.PathUsers} {
		if code := status(h.do("GET", path, member, nil)); code != http.StatusForbidden {
			t.Errorf("a member's GET %s: %d, want 403", path, code)
		}
	}
}
