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
