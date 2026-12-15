package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// The phone reads a chat lean (?lean=1) and an item whole when it opens one.
func TestAChatIsReadLeanAndItsItemsWhole(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	if err := (credentials.Store{Dir: d.paths.Credentials()}).SaveClaudeToken("", "test-token"); err != nil {
		t.Fatal(err)
	}
	// No AI tool starts in a test: the turn fails, the message stands.
	d.srv.chat.Launch = func(context.Context, state.Agent, func(string)) (*chat.Process, error) {
		return nil, errors.New("this test starts no AI tool")
	}
	item, err := d.client.SendChat(ctx, "hello-stack", "hello from the phone")
	if err != nil {
		t.Fatal(err)
	}

	get := func(path string) (int, []byte) {
		req, _ := http.NewRequest(http.MethodGet, "http://agentbox"+path, nil)
		resp, err := d.client.HTTPClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, body
	}
	code, body := get("/v1/projects/hello-stack/chat?lean=1&limit=20")
	var thread api.ChatThread
	if code != http.StatusOK || json.Unmarshal(body, &thread) != nil || len(thread.Items) == 0 || thread.Items[0].ID != item.ID {
		t.Fatalf("GET the chat lean = %d %s", code, body)
	}
	if code, body = get("/v1/projects/hello-stack/chat?lean=1&limit=20&from=" + item.ID); code != http.StatusOK || !strings.Contains(string(body), item.ID) {
		t.Errorf("GET the chat lean again from its first item = %d %s", code, body)
	}
	code, body = get("/v1/projects/hello-stack/chat/items/" + item.ID)
	var whole api.ChatItem
	if code != http.StatusOK || json.Unmarshal(body, &whole) != nil || whole.Text != "hello from the phone" {
		t.Errorf("GET the item = %d %s", code, body)
	}
	if code, _ := get("/v1/projects/hello-stack/chat/items/nowhere"); code != http.StatusNotFound {
		t.Errorf("GET an item the chat doesn't have = %d, want 404", code)
	}
}

// A lean stream's chat events carry their items Lean; other events pass.
func TestLeanChatEventsLeaveOutputsOut(t *testing.T) {
	t.Parallel()
	data, _ := json.Marshal(api.ChatEvent{Agent: "p/a", Seq: 3, Item: &api.ChatItem{ID: "t", Kind: "tool", Tool: &api.ChatTool{Title: "ls", Output: strings.Repeat("x", 8<<10)}}})
	ev := leanChatEvent(api.Event{Type: api.EventChat, Time: time.Now(), Data: data})
	var got api.ChatEvent
	if err := json.Unmarshal(ev.Data, &got); err != nil || got.Seq != 3 || got.Item.Tool.Output != "" || !got.Item.Trimmed {
		t.Errorf("leanChatEvent = %s, %v", ev.Data, err)
	}
	appended, _ := json.Marshal(api.ChatEvent{Agent: "p/a", Seq: 4, Append: &api.ChatAppend{ID: "a", Text: "more"}})
	if ev := leanChatEvent(api.Event{Type: api.EventChat, Data: appended}); string(ev.Data) != string(appended) {
		t.Errorf("leanChatEvent changed an append: %s", ev.Data)
	}
}
