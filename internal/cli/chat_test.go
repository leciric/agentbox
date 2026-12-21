package cli_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"agentbox/internal/api"
)

// chatDaemon answers every chat route by its last path element and records
// "METHOD path" for each call.
func chatDaemon(t *testing.T, thread *api.ChatThread, calls *[]string, bodies *[]string) {
	t.Helper()
	fakeDaemon(t, func(m *http.ServeMux) {
		m.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
			*calls = append(*calls, r.Method+" "+r.URL.Path)
			var raw map[string]any
			_ = json.NewDecoder(r.Body).Decode(&raw)
			b, _ := json.Marshal(raw)
			*bodies = append(*bodies, string(b))
			switch {
			case strings.HasSuffix(r.URL.Path, "/messages"):
				reply(w, api.ChatItem{ID: "i1"})
			case strings.HasSuffix(r.URL.Path, "/cancel"), strings.HasSuffix(r.URL.Path, "/start"):
				reply(w, thread.Session)
			case strings.Contains(r.URL.Path, "/options/"):
				id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
				if id == "mode" {
					replyErr(w, http.StatusBadRequest, "not a choice")
					return
				}
				reply(w, thread.Session)
			case r.Method == http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			case strings.HasSuffix(r.URL.Path, "/chat") && r.Method == http.MethodGet:
				reply(w, thread)
			default:
				http.NotFound(w, r)
			}
		})
	})
}

func TestChatArgumentErrors(t *testing.T) {
	chatDaemon(t, &api.ChatThread{}, new([]string), new([]string))
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"chat", "p/agent-01", "--session", "x"}, "--session is for a project's chat"},
		{[]string{"chat", "p/agent-01", "--to", "agent-02", "hi"}, "--to is for a project's chat"},
		{[]string{"chat", "p", "--to", "agent-02"}, "--to needs a message"},
		{[]string{"chat"}, "requires at least 1 arg"},
	} {
		if _, err := run(t, "", tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestChatSendToStopNewAndShow(t *testing.T) {
	thread := &api.ChatThread{}
	var calls, bodies []string
	chatDaemon(t, thread, &calls, &bodies)

	out, err := run(t, "", "chat", "pawly", "--to", "agent-31", "use", "the table")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Sent to agent-31; the lead reads it at its next turn. Follow it: agentbox chat pawly/agent-31")
	if !strings.Contains(bodies[0], `"to":"agent-31"`) || !strings.Contains(bodies[0], `"text":"use the table"`) {
		t.Errorf("body %s", bodies[0])
	}

	out, err = run(t, "", "chat", "pawly", "--stop")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Stopped the running turn")

	out, err = run(t, "", "chat", "pawly/agent-01", "--new")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Started a new conversation")
	if !strings.HasPrefix(calls[len(calls)-1], "DELETE ") {
		t.Errorf("calls %v", calls)
	}

	out, err = run(t, "", "chat", "pawly", "--session", "prod")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "No messages yet. Send one with: agentbox chat pawly --session prod \"<message>\"")
	if !strings.Contains(calls[len(calls)-1], "pawly") {
		t.Errorf("calls %v", calls)
	}
	out, _ = run(t, "", "chat", "--home")
	mustContain(t, out, "agentbox chat --home \"<message>\"")

	thread.Items = []api.ChatItem{{ID: "1", Turn: "1", Kind: "user", Text: "hello there"}, {ID: "2", Turn: "1", Kind: "assistant", Text: "general answer"}}
	out, _ = run(t, "", "chat", "pawly")
	mustContain(t, out, "hello there", "general answer")
}

func TestChatSetOptions(t *testing.T) {
	thread := &api.ChatThread{Session: api.ChatSession{State: api.ChatReady, Options: []api.ChatOption{
		{ID: "model", Name: "Model", Type: "select", Choices: []api.ChatOptionChoice{{Value: "haiku"}, {Value: "opus"}}},
		{ID: "mode", Name: "Mode", Type: "select", Choices: []api.ChatOptionChoice{{Value: "plan"}, {Value: "auto"}}},
		{ID: "fast", Name: "Fast", Type: "boolean"},
	}}}
	var calls, bodies []string
	chatDaemon(t, thread, &calls, &bodies)

	out, err := run(t, "", "chat", "p/agent-01", "--set", "model=haiku")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Model: haiku")
	found := false
	for i, c := range calls {
		if strings.HasPrefix(c, "PUT ") && strings.HasSuffix(c, "/options/model") && bodies[i] == `{"value":"haiku"}` {
			found = true
		}
	}
	if !found {
		t.Errorf("calls %v bodies %v", calls, bodies)
	}

	if _, err := run(t, "", "chat", "p/agent-01", "--set", "model"); err == nil || !strings.Contains(err.Error(), "use name=value") {
		t.Errorf("no value: %v", err)
	}
	if _, err := run(t, "", "chat", "p/agent-01", "--set", "color=red"); err == nil || !strings.Contains(err.Error(), `no setting "color": the settings are model, mode, fast`) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := run(t, "", "chat", "p/agent-01", "--set", "mode=x"); err == nil || !strings.Contains(err.Error(), "(choices: plan, auto)") {
		t.Errorf("rejected: %v", err)
	}

	thread.Session = api.ChatSession{State: api.ChatError, Error: "tool crashed"}
	if _, err := run(t, "", "chat", "p/agent-01", "--set", "model=haiku"); err == nil || err.Error() != "tool crashed" {
		t.Errorf("error state: %v", err)
	}
}
