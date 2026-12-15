package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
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

	t.Run("the whole computer is an environment", func(t *testing.T) {
		code, body := socketGet(t, m.desk, "/v1/connect/machines/mB/api/v1/projects")
		if code != 200 || !strings.Contains(body, `"hello-stack"`) {
			t.Errorf("laptop's projects through desk: %d %s", code, body)
		}
		code, body = socketGet(t, m.desk, "/v1/connect/machines/mB/api/v1/connect/status")
		if code != http.StatusForbidden || !strings.Contains(body, "only its agents, projects and chats") {
			t.Errorf("laptop's Connect sign-in through desk: %d %s", code, body)
		}
	})

	t.Run("a computer that is off is listed offline, read-only", func(t *testing.T) {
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
	time.Sleep(300 * time.Millisecond)
	b.srv.sessionStatusChanged("hello-stack")
	a.srv.sessionStatusChanged("hello-stack")
	sawBoth := false
	for deadline := time.After(10 * time.Second); !sawBoth; {
		select {
		case list := <-lists:
			own, laptops := false, false
			for _, ls := range list {
				own = own || (ls.Topic == "Plan the release" && ls.Computer == nil)
				laptops = laptops || (ls.Topic == "Laptop's chores" && ls.Computer != nil)
			}
			if !own || !laptops {
				t.Errorf("a status list on Desk lacks its own or Laptop's sessions: %+v", list)
			}
			sawBoth = own && laptops
		case <-deadline:
			t.Fatal("no session status reached Desk")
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
	if _, err := b.client.SendChat(ctx, off[0].Ref, "still there?"); err == nil || !strings.Contains(err.Error(), "Desk is offline") {
		t.Errorf("writing to Desk's session with it off: %v", err)
	}
}
