package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

func TestSplitMount(t *testing.T) {
	for name, want := range map[string][2]string{
		"agent-03@k3j2h1g0f9":  {"agent-03", "k3j2h1g0f9"},
		"lead.main@m2laptop":   {"lead.main", "m2laptop"},
		"agent-03":             {},
		"@k3j2":                {},
		"agent-03@not an id":   {},
		"agent-03@a@m1abcdefg": {"agent-03@a", "m1abcdefg"},
	} {
		base, m, ok := splitMount(name)
		if ok != (want[0] != "") || base != want[0] || m != want[1] {
			t.Errorf("splitMount(%q) = %q %q %v, want %q", name, base, m, ok, want)
		}
	}
}

func TestMountRenamer(t *testing.T) {
	rn := mountRenamer{local: "pawly", remote: "pawly-2", machine: "mb", on: &api.OnComputer{ID: "mb", Name: "Laptop", Online: true}}
	if out := string(rn.rename([]byte(`{"id":"m1","agent":"pawly-2/agent-03","kind":"screenshot"}`))); !strings.Contains(out, `"id":"m1@mb"`) || !strings.Contains(out, `"agent":"pawly/agent-03@mb"`) {
		t.Errorf("a media item = %s", out)
	}
	in := `[{"ref":"pawly-2/agent-03","project":"pawly-2","name":"agent-03","worktree":"/w","n":12345678901234567},` +
		`{"ref":"pawly-2/lead","id":"main","topic":"Release","project":"pawly-2"},` +
		`{"agent":"pawly-2/lead.x1","seq":3,"item":{"text":"pawly-2/agent-03 is a ref in words"}}]`
	out := rn.rename([]byte(in))
	if !strings.Contains(string(out), `"n":12345678901234567`) {
		t.Errorf("a number changed: %s", out)
	}
	var got []map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	a, s, ev := got[0], got[1], got[2]
	if a["ref"] != "pawly/agent-03@mb" || a["name"] != "agent-03@mb" || a["project"] != "pawly" || a["computer"].(map[string]any)["name"] != "Laptop" {
		t.Errorf("agent = %v", a)
	}
	if s["ref"] != "pawly/lead.main@mb" || s["id"] != "main@mb" || s["computer"] == nil {
		t.Errorf("session = %v", s)
	}
	if ev["agent"] != "pawly/lead.x1@mb" || ev["item"].(map[string]any)["text"] != "pawly-2/agent-03 is a ref in words" {
		t.Errorf("event = %v", ev)
	}
	body := string(rn.unrename([]byte(`{"ref":"pawly/agent-03@mb","to":"pawly/lead.main@mb","session":"main@mb"}`)))
	if body != `{"ref":"pawly-2/agent-03","to":"pawly-2/lead","session":"main"}` {
		t.Errorf("unrename = %s", body)
	}
	q := rn.unrenameQuery(map[string][]string{"session": {"x1@mb"}, "ref": {"pawly/agent-03@mb"}, "limit": {"50"}})
	if q.Get("session") != "x1" || q.Get("ref") != "pawly-2/agent-03" || q.Get("limit") != "50" {
		t.Errorf("unrenameQuery = %v", q)
	}
}

// TestConnectComputersAgentsOpenHere is desk showing an agent its lead made
// on laptop as one of its project's own: listed with the computer, its chat
// read and written through desk's socket, its events streamed while it is
// open, laptop's whole API reached as an environment, and, laptop off, the
// agent still listed, offline.
func TestConnectComputersAgentsOpenHere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := startConnectPair(t)
	repo := m.laptop.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", "git@github.com:acme/hello-stack.git")
	if _, err := m.laptop.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	job, err := m.lead.OnMachine("Laptop").CreateProjectAgent(ctx, api.CreateAgentRequest{Title: "Reminders", Task: "add it", Branch: "reminders"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.laptop.client.FollowJobLog(ctx, job.ID, io.Discard); err != nil {
		t.Fatal(err)
	}
	const ref = "hello-stack/agent-01@mB"
	mounted := func() (api.Agent, bool) {
		agents, err := m.desk.client.Agents(ctx, "hello-stack")
		if err != nil {
			return api.Agent{}, false
		}
		for _, a := range agents {
			if a.Ref == ref {
				return a, true
			}
		}
		return api.Agent{}, false
	}
	waitFor(t, "desk to list agent-01 on Laptop as its own", func() bool {
		a, ok := mounted()
		return ok && a.Computer != nil && a.Computer.Online && a.Computer.Name == "Laptop" && a.Project == "hello-stack" && a.Branch == "agentbox/reminders" && a.Worktree != ""
	})
	if all, err := m.desk.client.Agents(ctx, ""); err != nil || !hasRef(all, ref) {
		t.Errorf("every project's agents lack it: %v", err)
	}
	if got, err := m.desk.client.Agent(ctx, ref); err != nil || got.Ref != ref || got.Computer == nil {
		t.Errorf("GET the agent = %+v, %v", got, err)
	}

	thread, err := m.desk.client.Chat(ctx, ref)
	if err != nil || thread.Agent != ref {
		t.Fatalf("its chat through desk = %+v, %v", thread.Agent, err)
	}

	// Its events come through desk while it is open, named as desk knows it.
	ectx, cancel := context.WithCancel(ctx)
	defer cancel()
	seen := make(chan string, 64)
	go func() {
		_ = m.desk.client.Events(ectx, func(ev api.Event) error {
			if ev.Type == api.EventChat {
				var ce api.ChatEvent
				if json.Unmarshal(ev.Data, &ce) == nil {
					seen <- ce.Agent
				}
			}
			return nil
		})
	}()
	waitFor(t, "desk to follow laptop's events", func() bool {
		m.desk.srv.mounts.mu.Lock()
		defer m.desk.srv.mounts.mu.Unlock()
		return m.desk.srv.mounts.relays[mountKey("mB", "hello-stack")] != nil
	})
	time.Sleep(300 * time.Millisecond) // its stream opens
	start := time.Now()
	if _, err := m.desk.client.SendChat(ctx, ref, "Use the existing date picker."); err != nil {
		t.Fatalf("writing to it through desk: %v", err)
	}
	deadline := time.After(20 * time.Second)
	for got := ""; got != ref; {
		select {
		case got = <-seen:
		case <-deadline:
			t.Fatal("no chat event for it reached desk")
		}
	}
	t.Logf("a message to it, and its chat event back, took %s", time.Since(start).Round(time.Millisecond))
	if thread, err := m.laptop.client.Chat(ctx, "hello-stack/agent-01"); err != nil || !chatSays(thread, "Use the existing date picker.") {
		t.Errorf("laptop's chat of agent-01 lacks the message: %v", err)
	}

	t.Run("its questions and pull request count here as a local agent's", func(t *testing.T) {
		q := state.Question{ID: "q-remote-1", Project: "hello-stack", Agent: "agent-01", Text: "Which date format?", Status: state.QuestionEscalated, CreatedAt: time.Now()}
		if err := m.laptop.srv.store.AddQuestion(ctx, q); err != nil {
			t.Fatal(err)
		}
		var got api.Question
		waitFor(t, "desk to list agent-01's question", func() bool {
			qs, err := m.desk.client.Questions(ctx, "hello-stack", false)
			if err != nil {
				return false
			}
			for _, x := range qs {
				if x.Ref == ref {
					got = x
					return true
				}
			}
			return false
		})
		if got.ID != "q-remote-1@mB" || got.Agent != "agent-01@mB" || got.Question != "Which date format?" {
			t.Errorf("the question here = %+v", got)
		}
		if _, err := m.desk.client.AnswerQuestion(ctx, "hello-stack", got.ID, "ISO 8601"); err != nil {
			t.Fatalf("answering it through desk: %v", err)
		}
		if after, err := m.laptop.srv.store.Question(ctx, "q-remote-1"); err != nil || after.Answer != "ISO 8601" {
			t.Errorf("laptop's question after the answer = %+v, %v", after, err)
		}
		fleet, err := m.desk.client.Fleet(ctx, "hello-stack")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, a := range fleet.Agents {
			found = found || a.Ref == ref
		}
		if !found {
			t.Errorf("desk's fleet lacks %s", ref)
		}
	})

	t.Run("its media", func(t *testing.T) {
		note, err := m.desk.client.AddNote(ctx, ref, api.NoteRequest{Text: "Picker done"})
		if err != nil || note.ID == "" || !strings.HasSuffix(note.ID, "@mB") || note.Agent != ref {
			t.Fatalf("a note through desk = %+v, %v", note, err)
		}
		items, err := m.desk.client.Media(ctx, ref)
		if err != nil || len(items) == 0 || items[0].ID != note.ID {
			t.Fatalf("its media through desk = %+v, %v", items, err)
		}
		if got, err := m.desk.client.MediaItem(ctx, note.ID); err != nil || got.ID != note.ID {
			t.Errorf("the item by its id through desk = %+v, %v", got, err)
		}
	})

	t.Run("the whole computer is an environment", func(t *testing.T) {
		code, body := socketGet(t, m.desk, "/v1/connect/machines/mB/api/v1/projects")
		if code != 200 || !strings.Contains(body, `"hello-stack"`) {
			t.Errorf("laptop's projects through desk: %d %s", code, body)
		}
		code, body = socketGet(t, m.desk, "/v1/connect/machines/mB/api/v1/secrets")
		if code != http.StatusForbidden || !strings.Contains(body, "can't reach secrets") {
			t.Errorf("laptop's secrets through desk: %d %s", code, body)
		}
		// Showing its agents reaches only what that needs.
		err := m.desk.srv.connectCall(ctx, connect.Peer{ID: "mB", Name: "Laptop"}, http.MethodGet, connectAPIPath+"/v1/projects", nil, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "only its agents and chats") {
			t.Errorf("laptop's projects through the agents' path: %v", err)
		}
		code, body = socketGet(t, m.desk, "/v1/connect/machines/mB/api/v1/connect/status")
		if code != http.StatusForbidden || !strings.Contains(body, "can't reach the AgentBox Connect sign-in") {
			t.Errorf("laptop's Connect sign-in through desk: %d %s", code, body)
		}
	})

	t.Run("a computer that just went off is listed offline, read-only", func(t *testing.T) {
		m.off.Store(true)
		defer m.off.Store(false)
		m.desk.srv.mountReached("mB", false)
		a, ok := mounted()
		if !ok || a.Computer == nil || a.Computer.Online {
			t.Fatalf("listed with Laptop off = %+v %v", a, ok)
		}
		_, err := m.desk.client.SendChat(ctx, ref, "anyone?")
		var apiErr *api.StatusError
		if err == nil || !strings.Contains(err.Error(), "Laptop is offline") || (errors.As(err, &apiErr) && apiErr.Code != http.StatusServiceUnavailable) {
			t.Errorf("writing to it with Laptop off: %v", err)
		}
	})
}

func hasRef(agents []api.Agent, ref string) bool {
	for _, a := range agents {
		if a.Ref == ref {
			return true
		}
	}
	return false
}

func chatSays(t api.ChatThread, text string) bool {
	for _, it := range t.Items {
		if it.Text == text {
			return true
		}
	}
	return false
}

// socketGet is a GET on d's socket's handler.
func socketGet(t *testing.T, d testDaemon, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	d.srv.socketHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

// TestSyncedComputersShowEachOthersLeadSessions is a synced project's lead
// sessions on both computers, each showing the other's: live while it is
// on, from the synced copy while it is off.
func TestSyncedComputersShowEachOthersLeadSessions(t *testing.T) {
	t.Parallel()
	c := newSyncComputers(t)
	ctx, a, b := c.ctx, c.a, c.b
	for _, d := range []testDaemon{a, b} {
		if err := (credentials.Store{Dir: d.paths.Credentials()}).SaveClaudeToken("default", "sk-ant-oat01-test"); err != nil {
			t.Fatal(err)
		}
		fakeLeadTools(t, d)
	}
	say := func(d testDaemon, session, text string) {
		t.Helper()
		ls, err := d.client.NewLeadSession(ctx, "hello-stack", session)
		if err != nil {
			t.Fatal(err)
		}
		lead, err := d.srv.sessionLead(ctx, "hello-stack", ls.ID)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(api.ChatItem{ID: "u1", Kind: "user", Text: text})
		if err := d.srv.store.SaveChatItems(ctx, "hello-stack", lead.Name, []state.ChatItem{{ID: "u1", Position: 1, Data: data}}); err != nil {
			t.Fatal(err)
		}
	}
	say(a, "Plan the release", "Cut 1.4 on Friday.")
	if _, err := a.client.SetProjectSync(ctx, "hello-stack", api.ProjectSyncRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	c.round()
	say(b, "Laptop's chores", "Clean up the fixtures.")
	c.round()
	c.round()

	other := func(d testDaemon, machine string) []api.LeadSession {
		got, err := d.client.LeadSessions(ctx, "hello-stack")
		if err != nil {
			t.Fatal(err)
		}
		var out []api.LeadSession
		for _, ls := range got {
			if ls.Computer != nil && ls.Computer.ID == machine {
				out = append(out, ls)
			}
		}
		return out
	}
	for _, side := range []struct {
		d             testDaemon
		machine, name string
		topic, text   string
	}{
		{b, "m1abcdefgh", "Desk", "Plan the release", "Cut 1.4 on Friday."},
		{a, laptopID, "Laptop", "Laptop's chores", "Clean up the fixtures."},
	} {
		var ls api.LeadSession
		waitFor(t, side.name+"'s session to show on the other computer, live", func() bool {
			for _, s := range other(side.d, side.machine) {
				if s.Topic == side.topic && s.Computer.Online && strings.HasSuffix(s.ID, "@"+side.machine) {
					ls = s
					return true
				}
			}
			return false
		})
		thread, err := side.d.client.Chat(ctx, ls.Ref)
		if err != nil || thread.Agent != ls.Ref || !chatSays(thread, side.text) {
			t.Fatalf("%s's session through the other computer = %+v, %v", side.name, thread, err)
		}
	}

	// A session's status on Laptop reaches Desk as Desk's whole list, its
	// own sessions and Laptop's, which the app takes for the tabs.
	lists := make(chan []api.LeadSession, 16)
	sctx, stop := context.WithCancel(ctx)
	go func() {
		_ = a.client.Events(sctx, func(ev api.Event) error {
			var ch api.LeadSessionStatusChange
			if ev.Type == api.EventLeadSessionStatus && json.Unmarshal(ev.Data, &ch) == nil {
				lists <- ch.Sessions
			}
			return nil
		})
	}()
	// Said again until Desk hears it: its subscription to events may not be
	// up yet when the first is sent. A daemon publishes only a standing that
	// moved, and one it published already on its own (a session saved
	// above) wouldn't be again: each is made to forget what it last said.
	changed := func() {
		for _, d := range []testDaemon{b, a} {
			d.srv.sessionStatus.mu.Lock()
			d.srv.sessionStatus.last = nil
			d.srv.sessionStatus.mu.Unlock()
			d.srv.sessionStatusChanged("hello-stack")
		}
	}
	changed()
	again := time.NewTicker(100 * time.Millisecond)
	defer again.Stop()
	sawBoth := false
	var last []api.LeadSession
	for deadline := time.After(10 * time.Second); !sawBoth; {
		select {
		case <-again.C:
			changed()
		case list := <-lists:
			own, laptops := false, false
			for _, ls := range list {
				own = own || (ls.Topic == "Plan the release" && ls.Computer == nil)
				laptops = laptops || (ls.Topic == "Laptop's chores" && ls.Computer != nil)
			}
			sawBoth = own && laptops
			last = list
		case <-deadline:
			if last == nil {
				t.Fatal("no session status reached Desk")
			}
			t.Fatalf("no status list on Desk had both its own and Laptop's sessions; the last: %+v", last)
		}
	}
	stop()

	// Each follows the other's events now: what one relays from the other
	// isn't sent back, so two quiet computers stay quiet.
	quiet := func(d testDaemon) int {
		ectx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		n := 0
		_ = d.client.Events(ectx, func(api.Event) error { n++; return nil })
		return n
	}
	time.Sleep(time.Second)
	if n := quiet(a); n > 30 {
		t.Errorf("Desk had %d events in 3 quiet seconds: the computers pass events back and forth", n)
	}

	// Desk off, as Laptop sees it: its session reads from the synced copy.
	b.srv.connect.mu.Lock()
	b.srv.connect.http = &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}}}
	b.srv.connect.mu.Unlock()
	b.srv.mounts.mu.Lock()
	b.srv.mounts.lists = nil
	b.srv.mounts.mu.Unlock()
	b.srv.stopMountRelays()
	b.srv.mountReached("m1abcdefgh", false)
	off := other(b, "m1abcdefgh")
	if len(off) != 1 || off[0].Computer.Online || off[0].Topic != "Plan the release" {
		t.Fatalf("Desk's sessions with it off = %+v", off)
	}
	thread, err := b.client.Chat(ctx, off[0].Ref)
	if err != nil || !chatSays(thread, "Cut 1.4 on Friday.") {
		t.Fatalf("Desk's session from the synced copy = %+v, %v", thread, err)
	}
	// Its options and commands come as [], as every chat's do: null took
	// the app's agent list down (AgentLine read session.options.find).
	if thread.Session.State != api.ChatOff || thread.Session.Options == nil || thread.Session.Commands == nil {
		t.Errorf("Desk's session from the synced copy has session %+v: options and commands must be [], not null", thread.Session)
	}
	if _, err := b.client.SendChat(ctx, off[0].Ref, "still there?"); err == nil || !strings.Contains(err.Error(), "Desk is offline") {
		t.Errorf("writing to Desk's session with it off: %v", err)
	}
}

// TestConnectRefusal is what another computer of the account may send: its
// agents' and sessions' routes through /lan/peer/api/, and the whole
// computer through /lan/peer/env/ but for each group connectNever keeps.
func TestConnectRefusal(t *testing.T) {
	agentView := []string{
		"GET /v1/agents",
		"GET /v1/agents/pawly/agent-01",
		"GET /v1/agents/pawly/agent-01/chat",
		"POST /v1/agents/pawly/agent-01/chat/messages",
		"GET /v1/agents/pawly/agent-01/terminal",
		"GET /v1/agents/pawly/agent-01/files/list",
		"GET /v1/agents/pawly/agent-01/diff",
		"GET /v1/agents/pawly/agent-01/browser/view",
		"GET /v1/agents/pawly/agent-01/media",
		"GET /v1/media/20261215T221040-bb642f/file",
		"POST /v1/agents/pawly/agent-01/review",
		"POST /v1/agents/pawly/agent-01/stop",
		"GET /v1/archived-agents/pawly/agent-01/chat",
		"GET /v1/projects/pawly/sessions",
		"POST /v1/projects/pawly/sessions/plan/seen",
		"GET /v1/projects/pawly/chat",
		"POST /v1/projects/pawly/chat/messages",
		"GET /v1/projects/pawly/questions",
		"POST /v1/projects/pawly/questions/q1/answer",
		"GET /v1/projects/pawly/review",
		"GET /v1/projects/pawly/fleet",
	}
	for _, line := range agentView {
		method, route, _ := strings.Cut(line, " ")
		for _, whole := range []bool{false, true} {
			if why := connectRefusal(method, route, whole); why != "" {
				t.Errorf("%s (whole %v) refused: %s", line, whole, why)
			}
		}
	}
	// The rest of the computer: only a window switched to it.
	for _, line := range []string{"GET /v1/projects", "GET /v1/settings", "PATCH /v1/projects/pawly", "POST /v1/projects/pawly/sessions", "GET /v1/jobs", "GET /v1/media"} {
		method, route, _ := strings.Cut(line, " ")
		if why := connectRefusal(method, route, false); !strings.Contains(why, "only its agents and chats") {
			t.Errorf("%s through /lan/peer/api/: %q", line, why)
		}
		if why := connectRefusal(method, route, true); why != "" {
			t.Errorf("%s through /lan/peer/env/ refused: %s", line, why)
		}
	}
	// Never, by group, through either.
	for group, lines := range map[string][]string{
		"secrets":                                  {"GET /v1/secrets", "PUT /v1/secrets/GH", "GET /v1/projects/pawly/secrets", "GET /v1/agents/pawly/agent-01/secrets"},
		"AI accounts' credentials and logins":      {"GET /v1/auth/claude", "POST /v1/auth/codex/login", "GET /v1/auth/account-profiles", "GET /v1/projects/pawly/browser-cookies", "GET /v1/agents/pawly/agent-01/credentials"},
		"the AgentBox Connect sign-in and linking": {"GET /v1/connect/status", "POST /v1/connect/link", "POST /v1/connect/machines/m1/open"},
		"pairing and sharing":                      {"POST /v1/lan/pairings", "POST /v1/share/pairings", "PUT /v1/remote", "GET /v1/paired-leads"},
		"minting tokens":                           {"PUT /v1/pools/gpu", "GET /v1/pools"},
		"debugging":                                {"GET /debug/pprof/heap", "GET /v1/diagnostics/files", "GET /v1/processes"},
		"files outside the agents' worktrees":      {"POST /v1/projects", "POST /v1/projects/clone", "GET /v1/projects/pawly/files/read", "POST /v1/transfer/export", "POST /v1/skills/scan", "POST /v1/reports", "GET /v1/preview"},
	} {
		for _, line := range lines {
			method, route, _ := strings.Cut(line, " ")
			for _, whole := range []bool{false, true} {
				if why := connectRefusal(method, route, whole); !strings.Contains(why, "can't reach "+group) {
					t.Errorf("%s (whole %v): %q, want refused as %s", line, whole, why, group)
				}
			}
		}
	}
}

// TestFailedCreateIsNoMountedAgent is an offline Connect computer's agents as
// the remote agent rows here know them: those its lead's notices named, but
// not a create that failed there, which a notice names by the agent's title
// ("Lampwright third Oath") and which once showed as an agent of that name.
func TestFailedCreateIsNoMountedAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{})
	st := d.srv.store
	now := time.Now()
	if err := st.AddProject(ctx, state.Project{Name: "riftbound", Root: t.TempDir(), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	machine := connectOriginPrefix + "phxdcq3ufs"
	for _, a := range []state.RemoteAgent{
		{Agent: "agent-116", Title: "Map the Oath cards", Branch: "agentbox/agent-116", Status: state.RemoteWorking},
		{Agent: "agent-117", Title: "Deck import", Branch: "agentbox/agent-117", Status: state.RemoteFailed},
		{Agent: "Lampwright third Oath", Title: "Lampwright third Oath", Status: state.RemoteFailed, Summary: "create_agent failed: no disk"},
		{Agent: "named-by-lead", Title: "Named, failed to create", Status: state.RemoteFailed},
	} {
		a.Project, a.MachineID, a.MachineName, a.UpdatedAt = "riftbound", machine, "ab-desktop-3lkg3ki", now
		if err := st.SaveRemoteAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	d.srv.noteReach(machine, true)
	var names []string
	for _, a := range d.srv.mountedAgents(ctx, "riftbound") {
		names = append(names, a.Name)
		if a.Computer == nil || a.Computer.ID != "phxdcq3ufs" {
			t.Errorf("%s is on %+v", a.Name, a.Computer)
		}
	}
	slices.Sort(names)
	if want := []string{"agent-116@phxdcq3ufs", "agent-117@phxdcq3ufs"}; !slices.Equal(names, want) {
		t.Errorf("mounted agents = %q, want %q: a failed create is no agent", names, want)
	}
}

// TestConnectComputersAgentsAreInTheReviewLists is desk listing the work an
// agent finished on laptop where its own is: the review list and the Work
// page (/v1/work, which listed only desk's own), with the computer on each
// item. A verdict given on desk goes to laptop, and, laptop never answered
// or off, the finished agent still shows from what desk knows of it.
func TestConnectComputersAgentsAreInTheReviewLists(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := startConnectPair(t)
	repo := m.laptop.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", "git@github.com:acme/hello-stack.git")
	if _, err := m.laptop.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	job, err := m.lead.OnMachine("Laptop").CreateProjectAgent(ctx, api.CreateAgentRequest{Title: "Reminders", Task: "add it", Branch: "reminders"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.laptop.client.FollowJobLog(ctx, job.ID, io.Discard); err != nil {
		t.Fatal(err)
	}
	a, err := m.laptop.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	// The hanging tool keeps its first turn open; the turn ends as it would.
	m.laptop.srv.chat.Forget(a.Ref())
	m.laptop.srv.record(ctx, finishedEvent(a, api.AgentChanges{}, nil, "Added reminders.", time.Now()))

	if own, err := m.laptop.client.ReadyToReview(ctx, "hello-stack"); err != nil || len(own) != 1 {
		t.Fatalf("laptop's own review list = %+v, %v", own, err)
	}
	const ref = "hello-stack/agent-01@mB"
	onDesk := func() (api.ReviewItem, bool) {
		items, err := m.desk.client.ReadyToReview(ctx, "")
		if err != nil {
			return api.ReviewItem{}, false
		}
		for _, it := range items {
			if it.Ref == ref {
				return it, true
			}
		}
		return api.ReviewItem{}, false
	}
	var item api.ReviewItem
	waitFor(t, "desk to list laptop's finished agent for review", func() bool {
		var ok bool
		item, ok = onDesk()
		return ok
	})
	if item.Computer == nil || item.Computer.Name != "Laptop" || !item.Computer.Online || item.Project != "hello-stack" || item.Fingerprint == "" {
		t.Errorf("the review item = %+v, computer %+v", item, item.Computer)
	}

	for _, path := range []string{"/v1/work?filter=review", "/v1/projects/hello-stack/work?filter=review"} {
		code, body := socketGet(t, m.desk, path)
		var page api.WorkPage
		if err := json.Unmarshal([]byte(body), &page); code != 200 || err != nil {
			t.Fatalf("GET %s = %d %s", path, code, body)
		}
		if len(page.Items) != 1 || page.Items[0].Item.Ref != ref || page.Items[0].Status != api.WorkReview || page.Items[0].Item.Computer == nil || page.Counts[api.WorkFilterReview] != 1 {
			t.Errorf("GET %s = %+v", path, page)
		}
	}

	// Reviewing it on desk is reviewing it on laptop.
	if err := m.desk.client.Review(ctx, ref, api.ReviewRequest{Verdict: api.ReviewReviewed, Fingerprint: item.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	left, err := m.laptop.client.ReadyToReview(ctx, "hello-stack")
	if err != nil || len(left) != 0 {
		t.Errorf("laptop's review list after desk's verdict = %+v, %v", left, err)
	}
	waitFor(t, "desk's lists to drop it once laptop answers again", func() bool {
		_, ok := onDesk()
		_, body := socketGet(t, m.desk, "/v1/work?filter=review")
		return !ok && !strings.Contains(body, ref)
	})
}
