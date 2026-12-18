package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/github"
)

// TestSavingAGitHubTokenLearnsWhoItCommitsAs covers the identity saved with a
// token, from the same call that checks it, and the project's own override.
func TestSavingAGitHubTokenLearnsWhoItCommitsAs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			_, _ = w.Write([]byte(`{"id":42,"login":"dev-work","name":"Dev","email":null}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(stub.Close)
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	d.setGitHub(t, stub.URL)
	if _, err := d.client.SaveGitHubToken(ctx, "work", "gho_work"); err != nil {
		t.Fatal(err)
	}
	data, err := credentials.Store{Dir: d.paths.Credentials()}.GitHubIdentity("work")
	if err != nil {
		t.Fatal(err)
	}
	var id github.Identity
	if err := json.Unmarshal(data, &id); err != nil || id.CommitEmail() != "42+dev-work@users.noreply.github.com" || id.CommitName() != "Dev" {
		t.Errorf("identity kept = %s (%v)", data, err)
	}

	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	name, email := " Dev W ", "dev@work.example"
	p, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{CommitName: &name, CommitEmail: &email})
	if err != nil || p.CommitName != "Dev W" || p.CommitEmail != email {
		t.Fatalf("UpdateProject = %q <%s>, %v", p.CommitName, p.CommitEmail, err)
	}
	bad := "not an email"
	if _, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{CommitEmail: &bad}); err == nil {
		t.Error("a commit email that isn't one was accepted")
	}
	empty := ""
	if p, err := d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{CommitEmail: &empty}); err != nil || p.CommitName != "Dev W" || p.CommitEmail != "" {
		t.Errorf("clearing the email = %q <%s>, %v", p.CommitName, p.CommitEmail, err)
	}
}
