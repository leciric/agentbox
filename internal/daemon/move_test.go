package daemon

import (
	"context"
	"strings"
	"testing"

	"agentbox/internal/api"
)

// A move that can't happen is refused before it starts, and before the
// agent's turn is ended: to where it runs, or to a pool that isn't there.
func TestMoveIsAJob(t *testing.T) {
	t.Parallel()
	d, _ := secretsDaemon(t)
	ctx := context.Background()
	if _, err := d.client.Move(ctx, "hello-stack/agent-01", api.MoveRequest{}); err == nil || !strings.Contains(err.Error(), "pool:<name>") {
		t.Errorf("a move to nowhere = %v", err)
	}
	if _, err := d.client.Move(ctx, "hello-stack/agent-01", api.MoveRequest{To: "local"}); err == nil || !strings.Contains(err.Error(), "runs there already") {
		t.Errorf("a move to where it runs = %v", err)
	}
	if _, err := d.client.Move(ctx, "hello-stack/agent-01", api.MoveRequest{To: "pool:nope"}); err == nil {
		t.Error("a move to a pool that isn't connected was taken")
	}
	if d.srv.isMoving("hello-stack/agent-01") {
		t.Error("a refused move left the agent marked moving")
	}
	if d.srv.takeMovedChat("hello-stack/agent-01") {
		t.Error("a refused move marked the agent's chat as moved")
	}
}
