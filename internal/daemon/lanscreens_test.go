package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// A phone's request to the LAN handler, with no port: ask is what one with
// these scopes gets back.
type phoneAsk func(method, path, body string) (int, string, http.Header)

func phoneWith(t *testing.T, d testDaemon, scopes ...string) phoneAsk {
	t.Helper()
	ctx := context.Background()
	if err := d.srv.store.SetFlag(ctx, state.SettingLAN, true); err != nil {
		t.Fatal(err)
	}
	p, token, err := d.srv.store.AddPhone(ctx, "Pixel")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.srv.store.SetPhoneScopes(ctx, p.ID, scopes); err != nil {
		t.Fatal(err)
	}
	h := d.srv.lanHandler(lanDirect)
	return func(method, path, body string) (int, string, http.Header) {
		r := httptest.NewRequest(method, "http://phone.test/api"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String(), w.Header()
	}
}

func wantCode(t *testing.T, ask phoneAsk, code int, method, path, body string) string {
	t.Helper()
	got, out, _ := ask(method, path, body)
	if got != code {
		t.Errorf("%s %s %s from a phone = %d %s, want %d", method, path, body, got, out, code)
	}
	return out
}

// The routes behind the phone's past agents, pages, issues, search,
// notifications, media and Resume all, and the scope each takes.
func TestLANScreenRoutes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ method, path, scope string }{
		{"GET", "/v1/archived-agents", "read"},
		{"GET", "/v1/archived-agents/p/a", "read"},
		{"POST", "/v1/archived-agents/p/a/restore", "chat"},
		{"DELETE", "/v1/archived-agents/p/a", ""},
		{"POST", "/v1/archived-agents/delete", ""},
		{"GET", "/v1/archived-agents/p/a/files", ""},
		{"GET", "/v1/archived-agents/p/a/files/read", ""},
		{"GET", "/v1/archived-agents/p/a/diff", ""},
		{"GET", "/v1/projects/p/artifacts/Q3", "read"},
		{"GET", "/v1/projects/p/artifacts/Q3/page", "read"},
		{"POST", "/v1/projects/p/chat/publish", ""},
		{"GET", "/v1/projects/p/issues", "read"},
		{"GET", "/v1/search", "read"},
		{"GET", "/v1/work", ""},
		{"POST", "/v1/notifications/seen", "read"},
		{"POST", "/v1/agents/p/a/decline", "merge"},
		{"PATCH", "/v1/media/m1", "chat"},
		{"DELETE", "/v1/media/m1", "chat"},
		{"GET", "/v1/media/m1", ""},
		{"POST", "/v1/projects/p/media/delete", ""},
		{"POST", "/v1/agents/p/a/media/delete", ""},
		{"GET", "/v1/restart-hold", "read"},
		{"POST", "/v1/restart-hold/resume", "chat"},
		{"POST", "/v1/agents/p/a/restore", ""},
	} {
		if got := lanRouteOf(c.method, c.path); got.scope != c.scope {
			t.Errorf("%s %s takes %q, want %q", c.method, c.path, got.scope, c.scope)
		}
	}
	if !lanRouteOf("POST", "/v1/agents/p/a/decline").confirm {
		t.Error("a phone's decline needs no confirming")
	}
}

// What a phone may put in a request to those routes.
func TestLANScreenRefusal(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, target, body string
		ok                   bool
	}{
		{"GET", "/v1/archived-agents?project=p&limit=50", "", true},
		{"GET", "/v1/archived-agents", "", false},
		{"GET", "/v1/archived-agents?project=p&q=x", "", false},
		{"GET", "/v1/projects/p/issues", "", true},
		{"GET", "/v1/projects/p/issues?refresh=1", "", false},
		{"GET", "/v1/search?q=x&archived=true", "", true},
		{"GET", "/v1/search?q=x&kinds=agents,chats,pulls,projects", "", true},
		{"GET", "/v1/search?q=x&kinds=agents,memories", "", false},
		{"GET", "/v1/search?q=x&kinds=notes", "", false},
		{"GET", "/v1/search?q=x&kinds=agents&kinds=notes", "", false},
		{"POST", "/v1/archived-agents/p/a/restore", ``, true},
		{"POST", "/v1/archived-agents/p/a/restore", `{"x":1}`, false},
		{"POST", "/v1/notifications/seen", `{"kind":"question"}`, true},
		{"POST", "/v1/notifications/seen", `{"ids":["n1"]}`, false},
		{"POST", "/v1/notifications/seen", `{"kind":"question","ids":["n1"]}`, false},
		{"POST", "/v1/notifications/seen", `{}`, false},
		{"POST", "/v1/notifications/seen", ``, false},
		{"POST", "/v1/notifications/seen", `{"all":true}`, false},
		{"POST", "/v1/notifications/seen", `{"allMedia":true}`, false},
		{"POST", "/v1/notifications/seen", `{"media":["m1"]}`, false},
		{"POST", "/v1/notifications/seen", `{"kind":"finished"}`, false},
		{"PATCH", "/v1/media/m1", `{"favorite":true}`, true},
		{"PATCH", "/v1/media/m1", `{"favorite":true,"name":"x"}`, false},
		{"DELETE", "/v1/media/m1", ``, true},
		{"DELETE", "/v1/media/m1?force=1", ``, false},
		{"POST", "/v1/agents/p/a/decline", `{"confirmed":true,"fingerprint":"{}"}`, true},
		{"POST", "/v1/agents/p/a/decline", `{"confirmed":true,"force":true}`, false},
		// Not one of these routes: not theirs to refuse.
		{"GET", "/v1/projects?x=1", "", true},
	} {
		r := httptest.NewRequest(c.method, c.target, strings.NewReader(c.body))
		why, err := lanScreenRefusal(r, r.URL.Path)
		if err != nil || (why == "") != c.ok {
			t.Errorf("%s %s %.60s = %q, %v; want allowed %v", c.method, c.target, c.body, why, err, c.ok)
		}
		if left, err := io.ReadAll(r.Body); c.ok && (err != nil || string(left) != c.body) {
			t.Errorf("%s %s: its body wasn't put back: %q, %v", c.method, c.target, left, err)
		}
	}
}

func TestHidePaths(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"moving agentbox/a1 on: open /home/ana/.local/share/x.db: no such file": "moving agentbox/a1 on: open …/x.db: no such file",
		`git -C "/home/ana/my app" failed`:                                      `git -C "…/my app" failed`,
		"see https://github.com/acme/app/pull/9":                                "see https://github.com/acme/app/pull/9",
		"1/2 done, and/or not":                                                  "1/2 done, and/or not",
		"":                                                                      "",
	} {
		if got := hidePaths(in); got != want {
			t.Errorf("hidePaths(%q) = %q, want %q", in, got, want)
		}
	}
}

// The event stream tells a phone nothing of where things are on the disk, no
// job's log, and only which agent a job made.
func TestPhoneEvent(t *testing.T) {
	t.Parallel()
	event := func(typ string, data any) api.Event {
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		return api.Event{Type: typ, Data: raw}
	}
	made, _ := json.Marshal(api.Agent{Ref: "p/a1", Project: "p", Name: "a1", Title: "Login", Worktree: "/home/ana/w/a1"})
	for _, c := range []struct {
		ev         api.Event
		has, hides string
	}{
		{event(api.EventJob, api.Job{ID: "j1", Status: api.JobSucceeded, Result: made}), `"ref":"p/a1"`, "/home/ana"},
		{event(api.EventJob, api.Job{ID: "j1", Status: api.JobFailed, Error: "open /home/ana/w/a1: gone"}), "…/a1: gone", "/home/ana"},
		{event(api.EventMedia, api.MediaItem{ID: "m1", Path: "/home/ana/media/m1"}), `"id":"m1"`, "/home/ana"},
		{event(api.EventNotification, api.Notification{ID: "n1", Media: &api.MediaItem{ID: "m1", Path: "/home/ana/media/m1"}}), `"id":"n1"`, "/home/ana"},
		{event(api.EventRestartHold, api.RestartHold{Why: "see /home/ana/log/vm.log", Agents: []string{"p/a1"}}), "p/a1", "/home/ana"},
		{event(api.EventReview, "p"), `"p"`, "/home/ana"},
	} {
		got, ok := phoneEvent(c.ev)
		if data := string(got.Data); !ok || !strings.Contains(data, c.has) || strings.Contains(data, c.hides) {
			t.Errorf("%s to a phone = %v %s", c.ev.Type, ok, data)
		}
	}
	if got, ok := phoneEvent(event(api.EventJobLog, api.JobLogLine{Job: "j1", Line: "cloning"})); ok {
		t.Errorf("a phone was sent a job's log: %s", got.Data)
	}
}

// A page an agent made reaches a phone from the origin its session is on, so
// it is sandboxed whatever its own policy says, and only the app frames it.
func TestPhoneOpensAPageSandboxed(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	addTestAgent(t, d)
	hatch := newFakeHatch(t)
	hatch.policy = "default-src * 'unsafe-inline'; connect-src *; sandbox allow-scripts allow-same-origin allow-top-navigation"
	u, _ := url.Parse(hatch.URL)
	d.srv.hatchHost = u.Host
	now := time.Now().UTC()
	data, _ := json.Marshal(api.ChatItem{ID: "l1", Kind: "tool", CreatedAt: now, UpdatedAt: now, Tool: &api.ChatTool{
		Name: "mcp__hatch__publish_page", Status: "completed", Page: &api.ChatPage{Title: "Q3 report"}, Output: `Published "Q3 report" (id Q3, version 1): http://` + u.Host + "/p/Q3",
	}})
	if err := d.srv.store.SaveChatItems(ctx, "hello-stack", "agent-01", []state.ChatItem{{ID: "l1", Position: 1, Data: data}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.SetConnector(ctx, "", "hatch", api.SetConnectorRequest{URL: hatch.URL + "/mcp", Secret: "HATCH_TOKEN", SecretValue: "shr_1"}); err != nil {
		t.Fatal(err)
	}
	ask := phoneWith(t, d, state.PhoneScopeRead)

	if out := wantCode(t, ask, http.StatusOK, "GET", "/v1/projects/hello-stack/artifacts", ""); !strings.Contains(out, `"id":"Q3"`) {
		t.Errorf("the project's pages = %s", out)
	}
	out := wantCode(t, ask, http.StatusOK, "GET", "/v1/projects/hello-stack/artifacts/Q3", "")
	if !strings.Contains(out, `"page":true`) || strings.Contains(out, "signed-") || strings.Contains(out, "shr_1") {
		t.Errorf("the page's preview = %s", out)
	}
	code, out, h := ask("GET", "/v1/projects/hello-stack/artifacts/Q3/page", "")
	if code != http.StatusOK || !strings.Contains(out, "<h1>Page Q3</h1>") {
		t.Fatalf("the page = %d %s", code, out)
	}
	policies := h.Values("Content-Security-Policy")
	if len(policies) != 2 || policies[1] != phonePagePolicy {
		t.Fatalf("the page's policies = %q, want its own and the phone's", policies)
	}
	for _, need := range []string{"sandbox allow-scripts ", "connect-src 'none'", "form-action 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(policies[1], need) {
			t.Errorf("the phone's policy %q has no %q", policies[1], need)
		}
	}
	for _, never := range []string{"allow-same-origin", "allow-top-navigation", "allow-forms"} {
		if strings.Contains(policies[1], never) {
			t.Errorf("the phone's policy %q has %q", policies[1], never)
		}
	}
	if got := h.Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Errorf("X-Frame-Options = %q: the app couldn't frame it", got)
	}
	// Every other answer still can't be framed at all.
	if _, _, h := ask("GET", "/v1/projects", ""); h.Get("X-Frame-Options") != "DENY" {
		t.Errorf("GET /v1/projects X-Frame-Options = %q", h.Get("X-Frame-Options"))
	}
	wantCode(t, ask, http.StatusNotFound, "GET", "/v1/projects/hello-stack/artifacts/Theirs/page", "")
	// The desktop app's stays as it was.
	resp, err := d.client.HTTPClient().Get("http://agentbox/v1/projects/hello-stack/artifacts/Q3/page")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if n := len(resp.Header.Values("Content-Security-Policy")); n != 1 {
		t.Errorf("the desktop's page has %d policies", n)
	}
}

// A phone's search finds projects, agents, chats and pull requests, and
// nothing of the project's memory, media, skills, connectors or notes.
func TestPhoneSearches(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	store, mem := d.srv.store, d.srv.memory()
	now := time.Now()
	if err := store.SetAgentTitle(ctx, a.Project, a.Name, "Hatch preset"); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.AppendEvent(ctx, memory.Event{Project: a.Project, Agent: a.Name, Type: "agent_created", Payload: json.RawMessage(`{"task":"zebra crossing"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.AddMemory(ctx, memory.Memory{Project: a.Project, Kind: memory.KindIssue, Title: "Hatch memory", Content: "secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.AddReport(ctx, memory.Report{Project: a.Project, Agent: a.Name, Task: "Hatch report", Status: "done", Summary: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddMedia(ctx, state.Media{ID: "m1", Project: a.Project, Agent: a.Name, Kind: "note", Name: "Hatch media", Source: "agent", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetConnector(ctx, state.Connector{Name: "hatch", URL: "https://hatch.example/mcp", Auth: "none", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(api.ChatItem{ID: "u1", Kind: "user", Text: "open the hatch please", CreatedAt: now, UpdatedAt: now})
	if err := store.SaveChatItems(ctx, a.Project, a.Name, []state.ChatItem{{ID: "u1", Position: 1, Data: data}}); err != nil {
		t.Fatal(err)
	}
	ask := phoneWith(t, d, state.PhoneScopeRead)
	kindsOf := func(query string) []string {
		t.Helper()
		var res api.SearchResults
		if err := json.Unmarshal([]byte(wantCode(t, ask, http.StatusOK, "GET", "/v1/search?"+query, "")), &res); err != nil {
			t.Fatal(err)
		}
		kinds := []string{}
		for _, g := range res.Groups {
			kinds = append(kinds, g.Kind)
			for _, h := range g.Hits {
				if h.Memory != nil || h.Event != nil || h.Report != nil || h.Media != nil {
					t.Errorf("a phone was sent %+v", h)
				}
			}
		}
		return kinds
	}
	if got := kindsOf("q=hatch&archived=true"); !slices.Equal(got, []string{api.SearchAgents, api.SearchChats}) {
		t.Errorf("a phone's search found %v, want agents and chats", got)
	}
	if got := kindsOf("q=hatch&kinds=agents"); !slices.Equal(got, []string{api.SearchAgents}) {
		t.Errorf("a phone's search of agents found %v", got)
	}
	// A project is found, without where it is on the disk, which the app is told.
	p, err := store.Project(ctx, a.Project)
	if err != nil {
		t.Fatal(err)
	}
	if out := wantCode(t, ask, http.StatusOK, "GET", "/v1/search?q="+a.Project, ""); !strings.Contains(out, `"kind":"projects"`) || strings.Contains(out, p.Root) {
		t.Errorf("a phone's search of a project = %s", out)
	}
	if res, err := d.client.Search(ctx, a.Project, 5); err != nil || len(res.Groups) == 0 || res.Groups[0].Hits[0].Detail != p.Root {
		t.Errorf("the computer's search of a project = %+v, %v; want its folder", res, err)
	}
	if got := kindsOf("kinds=projects&q=" + url.QueryEscape(filepath.Dir(p.Root))); len(got) != 0 {
		t.Errorf("a phone found %v by a folder on the disk", got)
	}
	// An agent's task is read from the project's memory: the app's search
	// finds it there, a phone's doesn't.
	if got := kindsOf("q=zebra"); len(got) != 0 {
		t.Errorf("a phone's search found %v by memory", got)
	}
	wantCode(t, ask, http.StatusForbidden, "GET", "/v1/search?q=hatch&kinds=memories", "")
}

// Starring and deleting one item takes "chat", and neither tells the phone
// where it is.
func TestPhoneStarsAndDeletesMedia(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	dir := filepath.Join(d.srv.manager(nil).MediaDir(a.Project, a.Name), "shot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cart.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.AddMedia(ctx, state.Media{ID: "shot", Project: a.Project, Agent: a.Name, Kind: "screenshot", Name: "cart", File: "shot/cart.png", Source: "agent", Meta: "{}", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	reads := phoneWith(t, d, state.PhoneScopeRead)
	wantCode(t, reads, http.StatusForbidden, "PATCH", "/v1/media/shot", `{"favorite":true}`)
	wantCode(t, reads, http.StatusForbidden, "DELETE", "/v1/media/shot", "")

	ask := phoneWith(t, d, state.PhoneScopeRead, state.PhoneScopeChat)
	var item api.MediaItem
	if err := json.Unmarshal([]byte(wantCode(t, ask, http.StatusOK, "PATCH", "/v1/media/shot", `{"favorite":true}`)), &item); err != nil || !item.Favorite || item.Path != "" {
		t.Errorf("starred = %+v, %v; want a favourite with no path", item, err)
	}
	wantCode(t, ask, http.StatusNoContent, "DELETE", "/v1/media/shot", "")
	if _, err := d.srv.store.MediaItem(ctx, "shot"); err == nil {
		t.Error("the item is still there")
	}
}

// Opening the phone's list of questions marks them seen in the daemon, so on
// the computer too, with nothing more than reading.
func TestPhoneMarksQuestionsSeen(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	d.srv.notify(ctx, api.Notification{Kind: api.NotifyQuestion, Project: a.Project, Agent: a.Name, Text: "Which colour?", At: time.Now()})
	// A new screenshot's mark, on the computer's Media view, isn't the phone's.
	if err := d.srv.store.AddMedia(ctx, state.Media{ID: "shot", Project: a.Project, Agent: a.Name, Kind: "screenshot", Name: "cart", Source: "agent", Meta: "{}", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	d.srv.notifyMedia(ctx, a, api.MediaItem{ID: "shot", Kind: "screenshot", Name: "cart", CreatedAt: time.Now()})
	marked, err := d.srv.store.UnseenMedia(ctx)
	if err != nil || len(marked) != 1 {
		t.Fatalf("unseen media at first = %v, %v; want the one", marked, err)
	}
	ask := phoneWith(t, d, state.PhoneScopeRead)
	unseen := func() int {
		t.Helper()
		var page api.NotificationPage
		if err := json.Unmarshal([]byte(wantCode(t, ask, http.StatusOK, "GET", "/v1/notifications?limit=20&unseen=1", "")), &page); err != nil {
			t.Fatal(err)
		}
		return page.Total
	}
	if n := unseen(); n != 1 {
		t.Fatalf("%d unseen at first, want 1", n)
	}
	wantCode(t, ask, http.StatusForbidden, "POST", "/v1/notifications/seen", `{"all":true}`)
	wantCode(t, ask, http.StatusOK, "POST", "/v1/notifications/seen", `{"kind":"question"}`)
	if n := unseen(); n != 0 {
		t.Errorf("%d unseen after the phone's list was opened, want none", n)
	}
	wantCode(t, ask, http.StatusForbidden, "POST", "/v1/notifications/seen", `{"media":["shot"]}`)
	if marked, err := d.srv.store.UnseenMedia(ctx); err != nil || len(marked) != 1 {
		t.Errorf("unseen media after the phone's list was opened = %v, %v; want it still marked", marked, err)
	}
}

// A past agent is listed, read and brought back from a phone with "chat",
// and never deleted from one.
func TestPhoneRestoresAPastAgent(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgent01})
	ctx := context.Background()
	_, a, _ := restoreFixture(t, d)
	if err := d.client.DestroyAgent(ctx, a.Ref(), true, true, false); err != nil {
		t.Fatal(err)
	}
	past := "/v1/archived-agents/" + a.Ref()

	reads := phoneWith(t, d, state.PhoneScopeRead)
	wantCode(t, reads, http.StatusForbidden, "GET", "/v1/archived-agents", "")
	for _, path := range []string{"/v1/archived-agents?project=hello-stack", past} {
		if out := wantCode(t, reads, http.StatusOK, "GET", path, ""); !strings.Contains(out, `"ref":"`+a.Ref()+`"`) || strings.Contains(out, d.root) || strings.Contains(out, a.BaseCommit) {
			t.Errorf("GET %s = %s", path, out)
		}
	}
	wantCode(t, reads, http.StatusForbidden, "POST", past+"/restore", "")
	wantCode(t, reads, http.StatusForbidden, "POST", past+"/continue", "{}")

	ask := phoneWith(t, d, state.PhoneScopeRead, state.PhoneScopeChat)
	wantCode(t, ask, http.StatusForbidden, "DELETE", past, "")
	wantCode(t, ask, http.StatusForbidden, "POST", "/v1/archived-agents/delete", `{"refs":["`+a.Ref()+`"]}`)
	// Continuing it makes a new agent, which "chat" doesn't allow.
	wantCode(t, ask, http.StatusForbidden, "POST", past+"/continue", "{}")
	var job api.Job
	if err := json.Unmarshal([]byte(wantCode(t, ask, http.StatusAccepted, "POST", past+"/restore", "")), &job); err != nil {
		t.Fatal(err)
	}
	if j := waitJobDone(t, d, job.ID); j.Status != api.JobSucceeded {
		t.Fatalf("a phone's restore = %s: %s", j.Status, j.Error)
	}
	if _, err := d.srv.store.Agent(ctx, a.Project, a.Name); err != nil {
		t.Errorf("the agent isn't back: %v", err)
	}
}

// A phone's Continue starts a new agent on the past one's work, so it takes
// "agents", as creating one does, and only a message.
func TestPhoneContinuesAPastAgent(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgent01})
	ctx := context.Background()
	_, a, _ := restoreFixture(t, d)
	if err := d.client.DestroyAgent(ctx, a.Ref(), true, false, false); err != nil {
		t.Fatal(err)
	}
	path := "/v1/archived-agents/" + a.Ref() + "/continue"
	wantCode(t, phoneWith(t, d, state.PhoneScopeRead, state.PhoneScopeChat, state.PhoneScopeAnswer, state.PhoneScopeTodos, state.PhoneScopeMerge), http.StatusForbidden, "POST", path, `{"message":"finish it"}`)
	ask := phoneWith(t, d, state.PhoneScopeRead, state.PhoneScopeAgents)
	wantCode(t, ask, http.StatusForbidden, "POST", path, `{"message":"finish it","ai":"codex"}`)
	var job api.Job
	if err := json.Unmarshal([]byte(wantCode(t, ask, http.StatusAccepted, "POST", path, `{"message":"finish it"}`)), &job); err != nil || job.ID == "" {
		t.Fatalf("a phone's continue = %+v, %v", job, err)
	}
	waitJobDone(t, d, job.ID)
}

// A phone reads a project's issues without the computer's GitHub account.
func TestPhoneReadsIssues(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), recordingIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	d.setGitHub(t, issuesStub(t).URL)
	ask := phoneWith(t, d, state.PhoneScopeRead)
	var got api.ProjectIssues
	if err := json.Unmarshal([]byte(wantCode(t, ask, http.StatusOK, "GET", "/v1/projects/hello-stack/issues", "")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Issues) != 2 || got.GitHubAccount != "" {
		t.Errorf("a phone's issues = %+v, want two and no account", got)
	}
	wantCode(t, ask, http.StatusForbidden, "GET", "/v1/projects/hello-stack/issues?refresh=1", "")

	out := api.ProjectIssues{GitHubAccount: "work", GitHubError: &api.GitHubError{Account: "work", Login: "ana"}, Issues: []api.Issue{{Handed: &api.IssueHandoff{Agent: "agent-01", Job: "j1"}}}}
	phoneIssues(context.WithValue(ctx, lanPhoneKey{}, "p1"), &out)
	if out.GitHubAccount != "" || out.GitHubError.Account != "" || out.GitHubError.Login != "" || out.Issues[0].Handed.Job != "" || out.Issues[0].Handed.Agent != "agent-01" {
		t.Errorf("phoneIssues left %+v", out)
	}
}

// Declining takes "merge", confirmed on the phone.
func TestPhoneDeclinesAnAgentsWork(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	a, err := w.srv.store.Agent(ctx, "hello-stack", "agent-02")
	if err != nil {
		t.Fatal(err)
	}
	g := w.githubWith(t, commitIn(t, a), true)
	w.srv.record(ctx, finishedEvent(a, api.AgentChanges{}, nil, "Added the settings page.", time.Now()))
	waitFor(t, "the list to know the pull request", func() bool {
		list := readyToReview(t, w.testDaemon, "hello-stack")
		return len(list) == 1 && list[0].PR != nil
	})
	path := "/v1/agents/" + a.Ref() + "/decline"
	wantCode(t, phoneWith(t, w.testDaemon, state.PhoneScopeRead, state.PhoneScopeChat, state.PhoneScopeAnswer), http.StatusForbidden, "POST", path, `{"confirmed":true}`)
	ask := phoneWith(t, w.testDaemon, state.PhoneScopeRead, state.PhoneScopeMerge)
	wantCode(t, ask, http.StatusPreconditionRequired, "POST", path, `{}`)
	if got := g.saw(); len(got) != 0 {
		t.Fatalf("GitHub writes before it was confirmed: %v", got)
	}
	if out := wantCode(t, ask, http.StatusOK, "POST", path, `{"confirmed":true}`); !strings.Contains(out, `"closed"`) {
		t.Errorf("a phone's decline = %s", out)
	}
	assertDeleted(t, w, a)
}

// A crash's notice is read with "read", and Resume all takes "chat".
func TestPhoneResumesAll(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	ctx := context.Background()
	a := addTestAgent(t, d)
	if err := d.srv.store.SetHold(ctx, a.Project, a.Name, state.HoldRestart); err != nil {
		t.Fatal(err)
	}
	record, _ := json.Marshal(restartHoldRecord{Unexpected: true, Why: "the VM stopped, see /home/ana/vm/console.log", Since: time.Now()})
	if err := d.srv.store.SetSetting(ctx, state.SettingRestartHold, string(record)); err != nil {
		t.Fatal(err)
	}
	reads := phoneWith(t, d, state.PhoneScopeRead)
	var hold api.RestartHold
	if err := json.Unmarshal([]byte(wantCode(t, reads, http.StatusOK, "GET", "/v1/restart-hold", "")), &hold); err != nil {
		t.Fatal(err)
	}
	if !hold.Unexpected || !slices.Equal(hold.Agents, []string{a.Ref()}) || hold.Why != "the VM stopped, see …/console.log" {
		t.Errorf("a phone's restart hold = %+v", hold)
	}
	wantCode(t, reads, http.StatusForbidden, "POST", "/v1/restart-hold/resume", "")
	ask := phoneWith(t, d, state.PhoneScopeRead, state.PhoneScopeChat)
	if out := wantCode(t, ask, http.StatusOK, "POST", "/v1/restart-hold/resume", ""); !strings.Contains(out, `"agents":1`) {
		t.Errorf("a phone's Resume all = %s", out)
	}
}
