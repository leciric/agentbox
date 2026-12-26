package cli_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentbox/hubapi"
	"agentbox/internal/testutil"
)

func TestPoolCmds(t *testing.T) {
	isolate(t)
	startDaemon(t)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != hubapi.PathInfo {
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hub.Close)

	if _, err := run(t, "", "pool", "connect", "gke", hub.URL); err == nil || !strings.Contains(err.Error(), "needs its token") {
		t.Errorf("pool connect without a token: %v", err)
	}
	out, err := run(t, "", "pool", "connect", "gke", hub.URL, "--token", hubapi.PoolTokenPrefix+"x")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Connected pool gke", "agentbox profile places <profile> --allow pool:gke")
	if out, err = run(t, "", "pool", "list"); err != nil || !strings.Contains(out, "gke") || !strings.Contains(out, hub.URL) || strings.Contains(out, hubapi.PoolTokenPrefix) {
		t.Errorf("pool list = %q, %v", out, err)
	}

	repo := testutil.FixtureRepo(t, "hello-stack")
	if _, err := run(t, "", "add", repo); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, "", "project", "placement", "hello-stack"); err != nil || !strings.Contains(out, "local") {
		t.Errorf("project placement = %q, %v", out, err)
	}
	if _, err := run(t, "", "project", "placement", "hello-stack", "pool:gke"); err == nil || !strings.Contains(err.Error(), "origin is on GitHub") {
		t.Errorf("placing a project with no GitHub origin: %v", err)
	}
	if out, err = run(t, "", "pool", "projects", "gke"); err != nil || !strings.Contains(out, "serves no project") {
		t.Errorf("pool projects = %q, %v", out, err)
	}
	if out, err = run(t, "", "pool", "projects", "gke", "add", "hello-stack"); err != nil || !strings.Contains(out, "Pool gke serves hello-stack.") {
		t.Errorf("pool projects add = %q, %v", out, err)
	}
	if out, err = run(t, "", "pool", "list"); err != nil || !strings.Contains(out, "SERVES") || !strings.Contains(out, "hello-stack") {
		t.Errorf("pool list = %q, %v", out, err)
	}
	if _, err := run(t, "", "pool", "projects", "gke", "drop", "hello-stack"); err == nil {
		t.Error("an unknown action was accepted")
	}
	if out, err = run(t, "", "pool", "projects", "gke", "remove", "hello-stack"); err != nil || !strings.Contains(out, "serves no project") {
		t.Errorf("pool projects remove = %q, %v", out, err)
	}
	// The project follows its profile's places, whatever pool projects said.
	step := func(want string, args ...string) {
		t.Helper()
		out, err := run(t, "", args...)
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("agentbox %s = %q, %v; want %q", strings.Join(args, " "), out, err, want)
		}
	}
	step("(its profile Default's)", "project", "places", "hello-stack", "--follow-profile")
	step("- local: ", "places")
	step("pool:gke: online; in no profile", "places")
	step("Default: every computer, pool:gke; new agents go to local", "profile", "places", "default", "--allow", "gke")
	step("places: every computer, pool:gke; new agents go to local", "profile", "create", "Copy", "--from", "Default")
	step("Moved hello-stack to Copy.", "profile", "move", "Copy", "hello-stack")
	step("Copy: every computer; new agents go to local", "profile", "places", "Copy", "--disallow", "gke")
	if _, err := run(t, "", "project", "places", "hello-stack", "--default", "pool:gke"); err == nil || !strings.Contains(err.Error(), "must be one of the places allowed") {
		t.Errorf("a default the profile doesn't allow = %v", err)
	}
	step("local; new agents go to local (its own places; the default is its profile Copy's)", "project", "places", "hello-stack", "--disallow", "computers", "--allow", "local")
	step("hello-stack now use the default profile", "profile", "delete", "copy")
	if err := func() error { _, err := run(t, "", "pool", "disconnect", "gke"); return err }(); err != nil {
		t.Fatal(err)
	}
	if out, _ = run(t, "", "pool", "list"); strings.Contains(out, "gke") {
		t.Errorf("pool list after disconnect = %q", out)
	}
}
