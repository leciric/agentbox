package daemon

import (
	"context"
	"path/filepath"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/testutil"
)

// A project added with a remote has its agents open their own pull requests
// unless the request says no; one with no remote never does.
func TestAddProjectAgentPRsDefault(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	off := false

	withRemote := d.fixtureRepo(t, "hello-stack")
	testutil.Git(t, withRemote, "remote", "add", "origin", "https://github.com/acme/pushable.git")
	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: withRemote})
	if err != nil || !p.AgentPRs {
		t.Fatalf("AddProject(with a remote) = %+v, %v; want AgentPRs on", p, err)
	}

	optedOut := d.fixtureRepo(t, "hello-stack")
	testutil.Git(t, optedOut, "remote", "add", "origin", "https://github.com/acme/private.git")
	p, err = d.client.AddProject(ctx, api.AddProjectRequest{Path: optedOut, Name: "private", AgentPRs: &off})
	if err != nil || p.AgentPRs {
		t.Fatalf("AddProject(AgentPRs false) = %+v, %v; want it off", p, err)
	}

	p, err = d.client.AddProject(ctx, api.AddProjectRequest{Path: filepath.Join(t.TempDir(), "fresh"), Create: true})
	if err != nil || p.AgentPRs || !p.NoRemote {
		t.Fatalf("AddProject(no remote) = %+v, %v; want it off", p, err)
	}
}
