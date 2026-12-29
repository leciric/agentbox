package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"agentbox/internal/api"
)

// A project's chat has a shell that reaches the daemon's socket, and may not
// send the project's secrets off this computer through it.
func TestAChatMayNotSendFilesOffTheComputer(t *testing.T) {
	t.Parallel()
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	// A process that can't be told is taken for a chat's (fromLead).
	ctx := context.WithValue(context.Background(), peerKey{}, gone.Process.Pid)
	r := httptest.NewRequestWithContext(ctx, http.MethodPut, "/v1/projects/web/agent-files", nil)
	if err := (&Server{}).setAgentFiles(httptest.NewRecorder(), r); !errors.Is(err, errFilesUserOnly) {
		t.Fatalf("setAgentFiles() = %v", err)
	}
}

// The brief preview lists what an agent made now would be given: what the
// .worktreeinclude adds, without what it leaves out.
func TestBriefPreviewListsWhatAnAgentWouldBeGiven(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	root := d.fixtureRepo(t, "hello-stack")
	for name, content := range map[string]string{
		".git/info/exclude": ".env.*\n*.pem\n", ".worktreeinclude": "certs/*.pem\n!.env.local\n",
		".env.local": "A=1\n", ".env.test": "B=1\n", "certs/dev.pem": "cert\n",
	} {
		writeFile(t, root, name, content)
	}
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: root}); err != nil {
		t.Fatal(err)
	}
	brief, err := d.client.Brief(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"`certs/dev.pem`": true, "`.env.test`": true, "`.env.local`": false} {
		if strings.Contains(brief, name) != want {
			t.Errorf("the preview lists %s: %v, want %v", name, !want, want)
		}
	}
}
