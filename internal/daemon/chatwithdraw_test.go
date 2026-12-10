package daemon

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// A message sent while the chat is busy can be edited and withdrawn over the
// API until the AI tool has it, and not after: 409 then, 404 for no message.
func TestChatMessageEditAndWithdraw(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	if err := (credentials.Store{Dir: d.paths.Credentials()}).SaveClaudeToken("", "test-token"); err != nil {
		t.Fatal(err)
	}
	// The AI tool takes as long to start as the test likes: the first message's
	// turn runs meanwhile, and what is sent after it waits.
	release := make(chan struct{})
	d.srv.chat.Launch = func(context.Context, state.Agent, func(string)) (*chat.Process, error) {
		<-release
		return nil, errors.New("this test starts no AI tool")
	}
	first, err := d.client.SendChat(ctx, "hello-stack", "start")
	if err != nil {
		t.Fatal(err)
	}
	keep, err := d.client.SendChat(ctx, "hello-stack", "keep this, typo")
	if err != nil {
		t.Fatal(err)
	}
	drop, err := d.client.SendChat(ctx, "hello-stack", "drop this")
	if err != nil {
		t.Fatal(err)
	}
	if keep.Kind != "aside" || drop.Kind != "aside" {
		t.Fatalf("the messages sent mid-turn = %s, %s, want asides", keep.Kind, drop.Kind)
	}

	edited, err := d.client.EditChatMessage(ctx, "hello-stack", keep.ID, "keep this")
	if err != nil {
		t.Fatalf("PATCH a waiting message: %v", err)
	}
	if edited.Text != "keep this" {
		t.Errorf("edited = %+v", edited)
	}
	gone, err := d.client.WithdrawChatMessage(ctx, "hello-stack", drop.ID)
	if err != nil {
		t.Fatalf("DELETE a waiting message: %v", err)
	}
	if gone.Delivery != api.ChatAsideWithdrawn || gone.Text != "" {
		t.Errorf("withdrawn = %+v", gone)
	}

	status := func(err error) int {
		var se *api.StatusError
		if errors.As(err, &se) {
			return se.Code
		}
		return 0
	}
	// The turn's own message went to the tool when the turn began.
	if _, err := d.client.EditChatMessage(ctx, "hello-stack", first.ID, "changed"); status(err) != http.StatusConflict {
		t.Errorf("PATCH a delivered message: %v, want 409", err)
	}
	if _, err := d.client.WithdrawChatMessage(ctx, "hello-stack", "0123456789abcdef"); status(err) != http.StatusNotFound {
		t.Errorf("DELETE a message that doesn't exist: %v, want 404", err)
	}
	close(release)

	// The edited text is what the chat now holds.
	deadline := time.Now().Add(5 * time.Second)
	for {
		th, err := d.client.Chat(ctx, "hello-stack")
		if err != nil {
			t.Fatal(err)
		}
		var text string
		for _, it := range th.Items {
			if it.ID == keep.ID {
				text = it.Text
			}
		}
		if text == "keep this" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the chat holds %q for the edited message", text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
