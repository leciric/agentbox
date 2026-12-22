package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// TestDemoSyncedLeadChat runs two synced computers, Desk and Laptop, until
// $AGENTBOX_DEMO/stop exists, with their sockets at $AGENTBOX_DEMO/desk.sock
// and laptop.sock: the desktop app is started on each (AGENTBOX_SOCKET) to
// show one's lead chat on the other. While $AGENTBOX_DEMO/off exists, Desk
// can't reach Laptop, and takes it for off after a few seconds. Skipped unless
// AGENTBOX_DEMO is set.
func TestDemoSyncedLeadChat(t *testing.T) {
	dir := os.Getenv("AGENTBOX_DEMO")
	if dir == "" {
		t.Skip("AGENTBOX_DEMO isn't set")
	}
	c := newSyncComputers(t)
	ctx, a, b := c.ctx, c.a, c.b
	for _, side := range []struct {
		d    testDaemon
		name string
	}{{a, "Desk"}, {b, "Laptop"}} {
		if err := (credentials.Store{Dir: side.d.paths.Credentials()}).SaveClaudeToken("default", "sk-ant-oat01-demo"); err != nil {
			t.Fatal(err)
		}
		side.d.srv.chat.Launch = (&demoLead{name: side.name}).launch
	}
	say := func(d testDaemon, topic string, lines ...string) {
		ls, err := d.client.NewLeadSession(ctx, "hello-stack", topic)
		if err != nil {
			t.Fatal(err)
		}
		lead, err := d.srv.sessionLead(ctx, "hello-stack", ls.ID)
		if err != nil {
			t.Fatal(err)
		}
		var rows []state.ChatItem
		for i, text := range lines {
			kind := "user"
			if i%2 == 1 {
				kind = "assistant"
			}
			id := lead.Name + "-" + string(rune('a'+i))
			item := api.ChatItem{ID: id, Turn: lead.Name + "-a", Kind: kind, Text: text}
			if kind == "user" { // its turn over, or the chat shows it at work
				item.Result = &api.ChatTurnResult{State: "completed", EndedAt: time.Now()}
			}
			data, _ := json.Marshal(item)
			rows = append(rows, state.ChatItem{ID: id, Position: int64(i + 1), Data: data})
		}
		if err := d.srv.store.SaveChatItems(ctx, "hello-stack", lead.Name, rows); err != nil {
			t.Fatal(err)
		}
	}
	leadReadyToChat(t, a, "hello-stack")
	say(a, "Plan the 1.4 release", "Cut 1.4 on Friday, after the date picker lands.", "Noted. I'll start an agent on the changelog once the picker is merged.")
	if _, err := a.client.SetProjectSync(ctx, "hello-stack", api.ProjectSyncRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	c.round()
	leadReadyToChat(t, b, "hello-stack")
	say(b, "Clean up the test fixtures", "The fixtures under testdata/ are stale: regenerate them.", "On it: they're rebuilt from the schema in two steps.")
	c.round()
	c.round()
	for name, d := range map[string]testDaemon{"desk": a, "laptop": b} {
		link := filepath.Join(dir, name+".sock")
		_ = os.Remove(link)
		if err := os.Symlink(d.paths.Socket(), link); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("desk at %s, laptop at %s", filepath.Join(dir, "desk.sock"), filepath.Join(dir, "laptop.sock"))
	a.srv.reach.mu.Lock()
	a.srv.reach.grace = 3 * time.Second
	a.srv.reach.mu.Unlock()
	var online *http.Client // Desk's way to Laptop, while it is cut
	for {
		if _, err := os.Stat(filepath.Join(dir, "stop")); err == nil {
			return
		}
		_, err := os.Stat(filepath.Join(dir, "off"))
		if off := err == nil; off != (online != nil) {
			a.srv.connect.mu.Lock()
			if off {
				online, a.srv.connect.http = a.srv.connect.http, &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
					return nil, errors.New("connection refused")
				}}}
			} else {
				a.srv.connect.http, online = online, nil
			}
			a.srv.connect.mu.Unlock()
			if off {
				a.srv.stopMountRelays()
				a.srv.mountReached(laptopID, false)
				a.srv.publishMountChange("hello-stack", laptopID)
			} else {
				a.srv.mountReached(laptopID, true)
				a.srv.publishMountChange("hello-stack", laptopID)
			}
		}
		c.round()
		time.Sleep(2 * time.Second)
	}
}

// demoLead is a lead that answers each message, a few words at a time.
type demoLead struct{ name string }

func (l *demoLead) launch(_ context.Context, a state.Agent, _ func(string)) (*chat.Process, error) {
	toTool, fromChat := io.Pipe()
	toChat, fromTool := io.Pipe()
	exited := make(chan struct{})
	var once sync.Once
	h := &demoHandler{name: l.name}
	h.conn = acp.NewConn(toTool, fromTool, h)
	return &chat.Process{
		Stdin: fromChat, Stdout: toChat,
		Stop: func() {
			once.Do(func() {
				_ = fromTool.Close()
				_ = toTool.Close()
				close(exited)
			})
		},
		Wait:   func() error { <-exited; return nil },
		Stderr: func() string { return "" },
	}, nil
}

type demoHandler struct {
	name string
	conn *acp.Conn
}

func (h *demoHandler) Notify(string, json.RawMessage) {}

func (h *demoHandler) Request(method string, _ json.RawMessage, reply func(any, error)) {
	switch method {
	case acp.MethodInitialize:
		reply(map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{}}, nil)
	case acp.MethodSessionNew:
		reply(map[string]any{"sessionId": "s1"}, nil)
	case acp.MethodSessionPrompt:
		go func() {
			text := "Got it, from " + h.name + "'s lead: I'll fold that into this session's plan and report back here."
			for _, w := range strings.SplitAfter(text, " ") {
				chunk, _ := json.Marshal(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": w}})
				_ = h.conn.Notify(acp.MethodSessionUpdate, map[string]any{"sessionId": "s1", "update": json.RawMessage(chunk)})
				time.Sleep(120 * time.Millisecond)
			}
			reply(map[string]any{"stopReason": "end_turn"}, nil)
		}()
	default:
		reply(nil, &acp.Error{Code: acp.CodeMethodNotFound, Message: method})
	}
}
