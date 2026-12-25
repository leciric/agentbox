package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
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
