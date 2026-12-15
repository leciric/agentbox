package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeGitHub answers as GitHub does for an account with emails.
func fakeGitHub(t *testing.T, emails []map[string]any) *GitHub {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != "good" || r.Form.Get("client_secret") != "shh" || r.Form.Get("code_verifier") == "" {
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "gho_x"})
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"login": "octo"})
	})
	mux.HandleFunc("GET /user/emails", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gho_x" {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(emails)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &GitHub{ClientID: "id", ClientSecret: "shh", AuthURL: srv.URL + "/authorize", TokenURL: srv.URL + "/token", APIURL: srv.URL}
}

func (h *testHub) signInWithGitHub(next string) (*http.Response, string) {
	h.t.Helper()
	c := h.browser("")
	resp, _ := send(h.t, c, "GET", h.http.URL+"/hub/auth/github/login?next="+url.QueryEscape(next))
	to, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || to.Query().Get("code_challenge") == "" {
		h.t.Fatalf("login: %d to %s", resp.StatusCode, to)
	}
	return send(h.t, c, "GET", h.http.URL+"/hub/auth/github/callback?code=good&state="+url.QueryEscape(to.Query().Get("state")))
}

func TestSignInWithGitHub(t *testing.T) {
	h := newTestHub(t)
	h.server.GitHub = fakeGitHub(t, []map[string]any{
		{"email": "unverified@example.com", "verified": false, "primary": false},
		{"email": "me@example.com", "verified": true, "primary": true},
	})
	h.http.Config.Handler = h.server.Handler()

	// Nobody added the email: refused, and no account is made.
	resp, body := h.signInWithGitHub("/connect/link")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "octo") {
		t.Fatalf("not added: %d %s", resp.StatusCode, body)
	}
	if err := h.store.CreateUser(context.Background(), User{ID: newID("usr_"), Email: "me@example.com", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	resp, _ = h.signInWithGitHub("/connect/link")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/connect/link" {
		t.Fatalf("added: %d to %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	var tok string
	for _, c := range resp.Cookies() {
		if c.Name == cookieName {
			tok = c.Value
		}
	}
	if !strings.HasPrefix(tok, sessionPrefix) {
		t.Fatalf("no session cookie: %v", resp.Cookies())
	}

	// An unverified email isn't enough.
	h.server.GitHub = fakeGitHub(t, []map[string]any{{"email": "me@example.com", "verified": false, "primary": true}})
	h.http.Config.Handler = h.server.Handler()
	if resp, _ := h.signInWithGitHub("/hub/"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unverified: %d", resp.StatusCode)
	}
}
