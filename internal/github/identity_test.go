package github_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"agentbox/internal/github"
)

func TestIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, user, emails string
		wantEmail          string
		wantOwned          []string
	}{
		{
			name:      "public email",
			user:      `{"id":7,"login":"octo","name":"Octo Cat","email":"octo@work.example"}`,
			wantEmail: "octo@work.example",
			wantOwned: []string{"OCTO@work.example", "7+octo@users.noreply.github.com", "octo@users.noreply.github.com"},
		},
		{
			// No public email and no user:email scope: the noreply address,
			// never a guess at the private one.
			name:      "private email, no scope",
			user:      `{"id":7,"login":"octo","name":"","email":null}`,
			wantEmail: "7+octo@users.noreply.github.com",
		},
		{
			name:      "verified emails readable",
			user:      `{"id":7,"login":"octo","email":null}`,
			emails:    `[{"email":"octo@home.example","verified":true,"primary":true},{"email":"old@x.example","verified":false}]`,
			wantEmail: "7+octo@users.noreply.github.com",
			wantOwned: []string{"octo@home.example"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "" {
					t.Error("no token sent")
				}
				switch r.URL.Path {
				case "/user":
					_, _ = w.Write([]byte(tc.user))
				case "/user/emails":
					if tc.emails == "" {
						w.WriteHeader(http.StatusNotFound)
						_, _ = w.Write([]byte(`{"message":"Not Found"}`))
						return
					}
					_, _ = w.Write([]byte(tc.emails))
				default:
					t.Errorf("unexpected %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			id, err := github.Client{Token: "t", BaseURL: srv.URL}.Identity(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got := id.CommitEmail(); got != tc.wantEmail {
				t.Errorf("CommitEmail = %q, want %q", got, tc.wantEmail)
			}
			if id.CommitName() == "" {
				t.Error("no commit name")
			}
			for _, e := range tc.wantOwned {
				if !id.Owns(e) {
					t.Errorf("Owns(%q) = false", e)
				}
			}
			if id.Owns("someone@else.example") || id.Owns("old@x.example") {
				t.Error("owns an address that isn't its")
			}
		})
	}
}
