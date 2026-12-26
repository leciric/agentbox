package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A phone keeps a project's todo list with "todos", and works a pull request
// (its labels, merging it when green) with "merge"; starting a todo, which
// creates an agent, takes "agents".
func TestLANTodoAndPullRoutes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, path, scope string
		confirm             bool
	}{
		{"GET", "/v1/projects/p/todos", "read", false},
		{"GET", "/v1/todos/counts", "read", false},
		{"POST", "/v1/projects/p/todos", "todos", false},
		{"PATCH", "/v1/projects/p/todos/t1", "todos", false},
		{"DELETE", "/v1/projects/p/todos/t1", "todos", false},
		{"PUT", "/v1/projects/p/todos/order", "todos", false},
		{"POST", "/v1/projects/p/todos/t1/start", "agents", false},
		{"POST", "/v1/projects/p/todos/t1", "", false},
		{"PUT", "/v1/projects/p/todos/t1", "", false},
		{"PATCH", "/v1/projects/p/todos/t1/x", "", false},
		{"GET", "/v1/projects/p/todos/t1", "", false},
		{"POST", "/v1/todos/counts", "", false},

		{"GET", "/v1/projects/p/pulls/12", "read", false},
		{"GET", "/v1/projects/p/labels", "read", false},
		{"GET", "/v1/projects/p/pulls/image", "", false},
		{"POST", "/v1/projects/p/pulls/12/merge", "merge", true},
		{"POST", "/v1/projects/p/pulls/12/merge-when-green", "merge", true},
		{"DELETE", "/v1/projects/p/pulls/12/merge-when-green", "merge", false},
		{"POST", "/v1/projects/p/pulls/12/labels", "merge", false},
		{"DELETE", "/v1/projects/p/pulls/12/labels", "", false},
		{"POST", "/v1/projects/p/pulls/x/labels", "", false},
		{"POST", "/v1/projects/p/labels", "", false},
	} {
		got := lanRouteOf(c.method, c.path)
		if got.never != "" || got.scope != c.scope || got.confirm != c.confirm {
			t.Errorf("lanRouteOf(%s %s) = %+v, want scope %q, confirm %v", c.method, c.path, got, c.scope, c.confirm)
		}
	}
	// "todos" lets a phone do nothing else, and nothing else lets it keep
	// the list.
	todos := state.Phone{Scopes: []string{state.PhoneScopeTodos}}
	for _, route := range []string{"POST /v1/projects/p/chat/messages", "POST /v1/projects/p/questions/q/answer", "POST /v1/projects/p/pulls/1/labels", "GET /v1/projects/p/todos"} {
		method, path, _ := strings.Cut(route, " ")
		if lanRouteOf(method, path).allows(todos) {
			t.Errorf("a phone with only todos may %s", route)
		}
	}
	others := state.Phone{Scopes: []string{state.PhoneScopeRead, state.PhoneScopeChat, state.PhoneScopeAnswer, state.PhoneScopeMerge}}
	if lanRouteOf("POST", "/v1/projects/p/todos").allows(others) {
		t.Error("a phone without todos may add one")
	}
}

func TestPhoneKeepsATodoList(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if err := d.srv.store.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	do, id := pairBearerPhone(t, d)
	want := func(what string, status int, code int, out string) {
		t.Helper()
		if code != status {
			t.Fatalf("%s = %d %s, want %d", what, code, out, status)
		}
	}
	todo := func(out string) api.Todo {
		t.Helper()
		var x api.Todo
		if err := json.Unmarshal([]byte(out), &x); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return x
	}

	// Pairing gives "todos".
	code, out := do("GET", "/lan/session", "")
	want("the session", http.StatusOK, code, out)
	if !strings.Contains(out, `"scopes":["read","chat","answer","todos"]`) {
		t.Errorf("a new phone's session = %s", out)
	}

	code, out = do("POST", "/api/v1/projects/p/todos", `{"text":"Fix the login redirect"}`)
	want("adding a todo", http.StatusCreated, code, out)
	a := todo(out)
	code, out = do("POST", "/api/v1/projects/p/todos", `{"text":"Write the release notes"}`)
	want("adding another", http.StatusCreated, code, out)
	b := todo(out)
	code, out = do("PATCH", "/api/v1/projects/p/todos/"+a.ID, `{"done":true}`)
	want("checking one off", http.StatusOK, code, out)
	if !todo(out).Done {
		t.Errorf("checked off: %s", out)
	}
	code, out = do("PUT", "/api/v1/projects/p/todos/order", `{"ids":["`+b.ID+`","`+a.ID+`"]}`)
	want("reordering", http.StatusOK, code, out)
	code, out = do("POST", "/api/v1/projects/p/todos/"+b.ID+"/start", `{}`)
	want("starting one", http.StatusForbidden, code, out)
	code, out = do("DELETE", "/api/v1/projects/p/todos/"+a.ID, "")
	want("deleting one", http.StatusNoContent, code, out)
	code, out = do("GET", "/api/v1/projects/p/todos", "")
	want("the list", http.StatusOK, code, out)
	var list []api.Todo
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 1 || list[0].ID != b.ID || list[0].Position != 1 {
		t.Errorf("the list after it all = %s (%v)", out, err)
	}
	code, out = do("GET", "/api/v1/todos/counts", "")
	want("the counts", http.StatusOK, code, out)
	if !strings.Contains(out, `"p":1`) {
		t.Errorf("counts = %s", out)
	}

	// Without "todos" the list is read, not changed; with "merge" a merge
	// when green is confirmed on the phone, and taking it back isn't.
	if _, err := d.client.UpdateLANPhone(ctx, id, api.UpdateLANPhoneRequest{Scopes: []string{"read", "merge"}}); err != nil {
		t.Fatal(err)
	}
	code, out = do("POST", "/api/v1/projects/p/todos", `{"text":"x"}`)
	want("adding without todos", http.StatusForbidden, code, out)
	if !strings.Contains(out, "todo lists") {
		t.Errorf("the refusal says %s", out)
	}
	code, out = do("GET", "/api/v1/projects/p/todos", "")
	want("reading without todos", http.StatusOK, code, out)
	code, out = do("POST", "/api/v1/projects/p/pulls/7/merge-when-green", `{"method":"squash"}`)
	want("an unconfirmed merge when green", http.StatusPreconditionRequired, code, out)
	code, out = do("POST", "/api/v1/projects/p/pulls/7/merge-when-green", `{"method":"squash","confirmed":true}`)
	if code == http.StatusForbidden || code == http.StatusPreconditionRequired {
		t.Errorf("a confirmed merge when green = %d %s, want it to reach the API", code, out)
	}
	code, out = do("DELETE", "/api/v1/projects/p/pulls/7/merge-when-green", "")
	want("taking a merge when green back", http.StatusNoContent, code, out)

	audit, err := d.client.LANPhoneAudit(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, e := range audit.Entries {
		lines = append(lines, e.Result+" "+e.Scope+" "+e.Route)
	}
	if got := strings.Join(lines, "\n"); !strings.Contains(got, "refused todos POST /v1/projects/p/todos\n") || !strings.Contains(got, "ok todos DELETE /v1/projects/p/todos/"+a.ID) || !strings.Contains(got, "refused agents POST /v1/projects/p/todos/"+b.ID+"/start") {
		t.Errorf("audit =\n%s", got)
	}
}

// pairBearerPhone pairs a phone as the phone app does, with a bearer token,
// and returns how it makes a request and its id.
func pairBearerPhone(t *testing.T, d testDaemon) (func(method, path, body string) (int, string), string) {
	t.Helper()
	ctx := context.Background()
	d.srv.lan.mu.Lock()
	d.srv.lan.own = true
	d.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	d.srv.lan.mu.Unlock()
	port := freePort(t)
	on := true
	if _, err := d.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port}); err != nil {
		t.Fatal(err)
	}
	pairing, err := d.client.PairLAN(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(api.LANPairRequest{Secret: secretOf(t, pairing), Name: "Pixel", Bearer: true})
	phone := &phoneClient{t: t, base: "http://127.0.0.1:" + strconv.Itoa(port), http: &http.Client{Timeout: 10 * time.Second}}
	code, out := phone.do("POST", "/lan/pair", string(body))
	if code != http.StatusOK {
		t.Fatalf("pairing = %d %s", code, out)
	}
	var session api.LANSession
	if err := json.Unmarshal([]byte(out), &session); err != nil {
		t.Fatal(err)
	}
	return func(method, path, body string) (int, string) {
		t.Helper()
		return phone.do(method, path, body, "Authorization", "Bearer "+session.Token)
	}, session.Phone.ID
}

// The project's pull requests say which wait to be merged when green, as the
// review's items do: the phone's Pull requests screen shows it, and its way
// out.
func TestPullRequestsSayWhichWaitToMergeWhenGreen(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	pullsProject(t, d)
	stub := httptest.NewServer((&labelGitHub{}).serve(t))
	defer stub.Close()
	d.setGitHub(t, stub.URL)
	if err := d.srv.store.SetMergeWhenGreen(ctx, state.MergeWhenGreen{Project: "hello-stack", Number: 9, Method: "squash", HeadSHA: "abc", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	out := pullsOf(t, d, "hello-stack")
	if len(out.PullRequests) != 1 {
		t.Fatalf("ProjectPullRequests() = %+v", out)
	}
	if m := out.PullRequests[0].MergeWhenGreen; m == nil || m.Number != 9 || m.Method != "squash" || m.Error != "" {
		t.Errorf("#9's mark = %+v, want it waiting to be squashed", m)
	}
	if err := d.client.CancelMergeWhenGreen(ctx, "hello-stack", 9); err != nil {
		t.Fatal(err)
	}
	if out := pullsOf(t, d, "hello-stack"); out.PullRequests[0].MergeWhenGreen != nil {
		t.Errorf("taken back, #9's mark = %+v", out.PullRequests[0].MergeWhenGreen)
	}
}
