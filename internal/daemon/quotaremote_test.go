package daemon

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A todo marked to run when there's quota to spare starts an agent by itself,
// with the text it has then. A phone that can't start agents, and a paired
// AgentBox, decide none of that: not the mark, the plan, the text, or whether
// it is open.
func TestMarkedTodosFromElsewhere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	todo, err := d.client.AddTodo(ctx, "hello-stack", "Tidy the README")
	if err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	mark := func(done bool) {
		t.Helper()
		if _, err := d.client.UpdateTodo(ctx, "hello-stack", todo.ID, api.TodoRequest{Spare: &yes, Done: &done}); err != nil {
			t.Fatal(err)
		}
	}
	text := func() state.Todo {
		t.Helper()
		got, err := d.srv.store.TodoByID(ctx, "hello-stack", todo.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	phone, phoneID := pairBearerPhone(t, d)
	peer, token, err := d.srv.store.AddSharePeer(ctx, "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.srv.store.SetSharePeer(ctx, peer.ID, false, []string{"hello-stack"}, -1); err != nil {
		t.Fatal(err)
	}
	lan, err := d.client.LAN(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := &phoneClient{t: t, base: "http://127.0.0.1:" + strconv.Itoa(lan.Port), http: &http.Client{Timeout: 10 * time.Second}}
	share := func(method, path, body string) (int, string) {
		t.Helper()
		return other.do(method, "/share/api"+path, body, "Authorization", "Bearer "+token)
	}
	want := func(what string, want, code int, out string) {
		t.Helper()
		if code != want {
			t.Errorf("%s = %d %s, want %d", what, code, out, want)
		}
	}
	const p = "/v1/projects/hello-stack"
	one := p + "/todos/" + todo.ID

	for _, c := range []struct {
		who    string
		do     func(method, path, body string) (int, string)
		prefix string
	}{{"a phone", phone, "/api"}, {"a paired AgentBox", share, ""}} {
		do := func(method, path, body string) (int, string) { return c.do(method, c.prefix+path, body) }
		mark(false)
		for _, r := range [][3]string{
			{"POST", p + "/todos", `{"text":"x","spare":true}`},
			{"PATCH", one, `{"spare":true}`},
			{"PATCH", one, `{"text":"Something else"}`},
			{"GET", p + "/quota-plan", ""},
			{"PATCH", p + "/quota-plan", `{"on":true}`},
		} {
			code, out := do(r[0], r[1], r[2])
			want(c.who+": "+r[0]+" "+r[1]+" "+r[2], http.StatusForbidden, code, out)
		}
		// What changes nothing that would run is still theirs.
		code, out := do("PATCH", one, `{"text":"Tidy the README","done":true}`)
		want(c.who+" checking it off", http.StatusOK, code, out)
		code, out = do("PATCH", one, `{"done":false}`)
		want(c.who+" reopening it", http.StatusForbidden, code, out)
		if got := text(); got.Text != "Tidy the README" || !got.Done || !got.Spare {
			t.Errorf("after %s: %+v", c.who, got)
		}
		// Unmarked while the planner makes its agent, and marked again should
		// that fail.
		if _, err := d.client.UpdateTodo(ctx, "hello-stack", todo.ID, api.TodoRequest{Spare: &no, Done: &no}); err != nil {
			t.Fatal(err)
		}
		d.srv.quotaCreating.Store("hello-stack", todo.ID)
		code, out = do("PATCH", one, `{"text":"Something else"}`)
		want(c.who+" editing it as it starts", http.StatusForbidden, code, out)
		d.srv.quotaCreating.Delete("hello-stack")
		code, out = do("PATCH", one, `{"text":"Tidy the README"}`)
		want(c.who+" editing an unmarked todo", http.StatusOK, code, out)
	}

	// A phone that may start agents may say what a marked one starts.
	if _, err := d.client.UpdateLANPhone(ctx, phoneID, api.UpdateLANPhoneRequest{Scopes: append([]string{state.PhoneScopeAgents}, state.DefaultPhoneScopes...)}); err != nil {
		t.Fatal(err)
	}
	mark(true)
	code, out := phone("PATCH", "/api"+one, `{"text":"Tidy every README","done":false}`)
	want("a phone that starts agents", http.StatusOK, code, out)
	if got := text(); got.Text != "Tidy every README" || got.Done || !got.Spare {
		t.Errorf("after it: %+v", got)
	}
}
