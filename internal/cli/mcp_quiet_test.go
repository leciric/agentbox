package cli

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/chat"
)

// message_user is a quiet lead's alone, posts what it is given to the lead's
// own chat, and is loaded from the start in Claude Code.
func TestMessageUserTool(t *testing.T) {
	var said []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/project/chat/say", func(w http.ResponseWriter, r *http.Request) {
		var req api.ChatSayRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		said = append(said, req.Text)
		_, _ = w.Write([]byte("{}"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) })
	socket := filepath.Join(t.TempDir(), "lead.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	c := api.NewClient(socket)
	plain, quiet := namesOf(projectTools(context.Background(), c)), namesOf(quietTools(context.Background(), c))
	if slices.Contains(plain, chat.MessageUserTool) {
		t.Error("every lead has message_user")
	}
	if want := append([]string{chat.MessageUserTool}, plain...); !slices.Equal(quiet, want) {
		t.Errorf("a quiet lead's tools = %v, want every lead's and message_user", quiet)
	}
	tool := messageUserTool(context.Background(), c)
	if tool.Meta["anthropic/alwaysLoad"] != true {
		t.Error("Claude Code would keep it behind a search")
	}
	if _, err := tool.Run(json.RawMessage(`{"message":"  "}`)); err == nil {
		t.Error("an empty message was sent")
	}
	if _, err := tool.Run(json.RawMessage(`{"message":"The CSV export is **merged**."}`)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(said, []string{"The CSV export is **merged**."}) {
		t.Errorf("said %q", said)
	}
}
