package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

const (
	offComputer = "phxdcq3ufs"
	offMachine  = connectOriginPrefix + offComputer
)

// reachDaemon is a daemon with the project riftbound, whose other computers
// answer as answers says, given up on after grace.
func reachDaemon(t *testing.T, grace time.Duration) (d testDaemon, answers *atomic.Bool) {
	t.Helper()
	answers = new(atomic.Bool)
	d = startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{setup: func(s *Server) {
		s.reach.grace = grace
		s.reach.probe = func(context.Context, string) bool { return answers.Load() }
		s.mounts.fetch = func(string, string) {}
	}})
	if err := d.srv.store.AddProject(context.Background(), state.Project{Name: "riftbound", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return d, answers
}

func saveRemote(t *testing.T, d testDaemon, rows ...state.RemoteAgent) {
	t.Helper()
	for _, a := range rows {
		a.Project = "riftbound"
		if a.MachineID == "" {
			a.MachineID, a.MachineName = offMachine, "ab-desktop-3lkg3ki"
		}
		if a.UpdatedAt.IsZero() {
			a.UpdatedAt = time.Now()
		}
		if err := d.srv.store.SaveRemoteAgent(context.Background(), a); err != nil {
			t.Fatal(err)
		}
	}
}

func remoteAgentNames(list []api.RemoteAgent) []string {
	var out []string
	for _, a := range list {
		out = append(out, a.Name)
	}
	slices.Sort(out)
	return out
}

func putReview(t *testing.T, d testDaemon, items ...api.ReviewItem) {
	t.Helper()
	l := mountList{at: time.Now(), tried: time.Now(), agents: []api.Agent{}}
	for _, it := range items {
		raw, _ := json.Marshal(it)
		l.review = append(l.review, raw)
		l.agents = append(l.agents, api.Agent{Ref: it.Ref, Project: it.Project, Name: it.Agent, Title: it.Title, Computer: &api.OnComputer{ID: offComputer}})
	}
	d.srv.mounts.mu.Lock()
	d.srv.mounts.lists = map[string]*mountList{mountKey(offComputer, "riftbound"): &l}
	d.srv.mounts.mu.Unlock()
	d.srv.keepReviews(context.Background(), mountMachine{ID: offComputer, Name: "ab-desktop-3lkg3ki"}, "riftbound", l)
}

func reviewOf(agent, finish string, at time.Time) api.ReviewItem {
	name := agent + mountSep + offComputer
	return api.ReviewItem{Project: "riftbound", Agent: name, Ref: "riftbound/" + name, Title: "Oath cards", FinishedAt: at, Fingerprint: reviewMark{Finish: finish, Tip: "c0ffee"}.String()}
}

func waiting(t *testing.T, d testDaemon) []api.ReviewItem {
	t.Helper()
	ctx := context.Background()
	page, err := d.client.ReviewPage(ctx, "", false, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != len(page.Items) {
		t.Errorf("the page's total is %d of %d items", page.Total, len(page.Items))
	}
	mine, err := d.client.ReadyToReview(ctx, "riftbound")
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != len(page.Items) {
		t.Errorf("the project lists %d to review, every project's page %d", len(mine), len(page.Items))
	}
	return page.Items
}

// Agents of a computer that stops answering stay for the grace period, then
// leave every list and count for the fleet's Away, and are back with it; its
// reviews too, as nothing new. A daemon that starts goes on from there.
func TestAgentsOfAComputerThatIsOffAreAway(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, answers := reachDaemon(t, 1500*time.Millisecond)
	saveRemote(t, d, state.RemoteAgent{Agent: "agent-131", Title: "Oath cards", Branch: "agentbox/agent-131", Status: state.RemoteDone},
		state.RemoteAgent{Agent: "agent-132", Branch: "agentbox/agent-132", Status: state.RemoteWorking})
	fleet := func() api.Fleet {
		t.Helper()
		f, err := d.client.Fleet(ctx, "riftbound")
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	listed := func() bool {
		agents, err := d.client.Agents(ctx, "riftbound")
		if err != nil {
			t.Fatal(err)
		}
		return hasRef(agents, "riftbound/agent-131@"+offComputer)
	}

	// Never heard of: neither here nor called off.
	if f := fleet(); len(f.Remote) != 0 || len(f.Away) != 2 || f.Away[0].Reach != api.ReachUnknown {
		t.Fatalf("before it was heard of: remote %+v, away %+v", f.Remote, f.Away)
	}
	answers.Store(true)
	d.srv.noteReach(offMachine, true)
	putReview(t, d, reviewOf("agent-131", "ev1", time.Now().Add(-time.Minute)))
	if f := fleet(); !listed() || len(f.Remote) != 2 || len(f.Away) != 0 || f.Remote[0].Reach != api.ReachOnline {
		t.Fatalf("with it on: listed %v, remote %+v, away %+v", listed(), f.Remote, f.Away)
	}
	if got := waiting(t, d); len(got) != 1 || got[0].Returned {
		t.Fatalf("to review with it on = %+v", got)
	}

	// One failure that a last try doesn't bear out is no computer that is off.
	d.srv.noteReach(offMachine, false)
	time.Sleep(2 * time.Second)
	if !listed() {
		t.Error("a brief drop took its agents out of the list")
	}

	answers.Store(false)
	d.srv.noteReach(offMachine, false)
	if !listed() || len(waiting(t, d)) != 1 {
		t.Error("its agents or review left before the grace period ended")
	}
	waitFor(t, "its agents to leave the list", func() bool { return !listed() })
	f := fleet()
	if len(f.Remote) != 0 || !slices.Equal(remoteAgentNames(f.Away), []string{"agent-131", "agent-132"}) {
		t.Fatalf("with it off: remote %+v, away %+v", f.Remote, f.Away)
	}
	for _, a := range f.Away {
		if a.Reach != api.ReachOffline || a.Review != (a.Name == "agent-131") {
			t.Errorf("away: %+v", a)
		}
	}
	if got := waiting(t, d); len(got) != 0 {
		t.Errorf("to review with it off = %+v", got)
	}
	for _, path := range []string{"/v1/work", "/v1/projects/riftbound/work?filter=review"} {
		if code, body := socketGet(t, d, path); code != 200 || strings.Contains(body, "agent-131") {
			t.Errorf("GET %s with it off = %d %s", path, code, body)
		}
	}
	// It opens still, from what was last heard.
	d.srv.mounts.mu.Lock()
	d.srv.mounts.down = map[string]time.Time{offComputer: time.Now()}
	d.srv.mounts.mu.Unlock()
	if a, err := d.client.Agent(ctx, "riftbound/agent-131@"+offComputer); err != nil || a.Title != "Oath cards" {
		t.Errorf("opening it with its computer off = %+v, %v", a, err)
	}

	// A daemon started now knows it is off, from the first list.
	restart := func() {
		d.srv.reach.mu.Lock()
		d.srv.reach.loaded, d.srv.reach.machines = false, nil
		d.srv.reach.mu.Unlock()
		d.srv.mounts.mu.Lock()
		d.srv.mounts.lists = nil
		d.srv.mounts.mu.Unlock()
	}
	restart()
	if f := fleet(); listed() || len(f.Away) != 2 || f.Away[0].Reach != api.ReachOffline || !f.Away[0].Review {
		t.Errorf("after a restart with it off: listed %v, away %+v", listed(), f.Away)
	}

	answers.Store(true)
	d.srv.noteReach(offMachine, true)
	if !listed() || len(fleet().Away) != 0 {
		t.Error("back on, its agents aren't listed")
	}
	// Its review, before the computer lists it again and after: not news.
	if got := waiting(t, d); len(got) != 1 || !got[0].Returned || got[0].Fingerprint == "" {
		t.Errorf("to review once it is back = %+v", got)
	}
	putReview(t, d, reviewOf("agent-131", "ev1", time.Now().Add(-time.Minute)), reviewOf("agent-132", "ev2", time.Now()))
	for _, it := range waiting(t, d) {
		if it.Returned != strings.HasPrefix(it.Agent, "agent-131") {
			t.Errorf("%s once it is back: returned %v; only what was listed before is no news", it.Agent, it.Returned)
		}
	}
	// And one started with it on lists them at once.
	restart()
	if !listed() || len(waiting(t, d)) != 2 {
		t.Error("after a restart with it on, its agents or reviews aren't listed")
	}
}

// A hub machine and a paired AgentBox's computer follow the same rule.
func TestReachOfHubAndPairedMachines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, _ := reachDaemon(t, 50*time.Millisecond)
	d.srv.reach.mu.Lock()
	d.srv.reach.probe = nil
	d.srv.reach.mu.Unlock()
	var on atomic.Bool
	on.Store(true)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]hubapi.HubEnvironment{{ID: "env_vps", Name: "vps", Online: on.Load()}})
	}))
	t.Cleanup(hub.Close)
	if err := d.srv.saveRemoteConfig(remoteConfig{Hub: hub.URL, Token: "t"}); err != nil {
		t.Fatal(err)
	}
	saveRemote(t, d,
		state.RemoteAgent{MachineID: "env_vps", MachineName: "vps", Agent: "agent-01", Branch: "b", Status: state.RemoteWorking},
		state.RemoteAgent{MachineID: shareOriginPrefix + "bob", MachineName: "Bob", Agent: "agent-02", Branch: "b", Status: state.RemoteWorking})
	reach := func() map[string]string {
		on, away := d.srv.remoteAgents(ctx, "riftbound")
		got := map[string]string{}
		for _, a := range append(on, away...) {
			got[a.Name] = a.Reach
		}
		return got
	}
	waitFor(t, "the hub's machine on, and the unpaired one off", func() bool {
		got := reach()
		return got["agent-01"] == api.ReachOnline && got["agent-02"] == api.ReachOffline
	})
	on.Store(false)
	waitFor(t, "the hub's machine off", func() bool {
		d.srv.reach.mu.Lock()
		d.srv.reachLocked(ctx, "env_vps").heard = time.Time{}
		d.srv.reach.mu.Unlock()
		d.srv.peerState.mu.Lock()
		d.srv.peerState.listed = time.Time{}
		d.srv.peerState.mu.Unlock()
		return reach()["agent-01"] == api.ReachOffline
	})
}

// Dropping another computer's review is this computer's alone: with it off
// and no fingerprint, it stays dropped when the computer is back and lists it
// again, until the agent finishes new work.
func TestDropAnotherComputersReview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, answers := reachDaemon(t, 50*time.Millisecond)
	saveRemote(t, d, state.RemoteAgent{Agent: "agent-131", Title: "Oath cards", Branch: "agentbox/agent-131", Status: state.RemoteDone})
	const ref = "riftbound/agent-131@" + offComputer
	d.srv.noteReach(offMachine, false)
	away := func() api.RemoteAgent {
		f, err := d.client.Fleet(ctx, "riftbound")
		if err != nil || len(f.Away) != 1 {
			t.Fatalf("fleet = %+v, %v", f, err)
		}
		return f.Away[0]
	}
	waitFor(t, "it to be off", func() bool { return away().Reach == api.ReachOffline })
	if !away().Review {
		t.Error("a finished agent whose review was never read isn't marked as waiting for review")
	}
	if err := d.client.Review(ctx, ref, api.ReviewRequest{Verdict: api.ReviewDismissed}); err != nil {
		t.Fatalf("dropping it with its computer off: %v", err)
	}
	if away().Review {
		t.Error("dropped, it is still marked as waiting for review")
	}
	// Approving it is still its computer's, which is off.
	if err := d.client.Review(ctx, ref, api.ReviewRequest{Verdict: api.ReviewReviewed}); err == nil {
		t.Error("approving it with its computer off went through")
	}

	answers.Store(true)
	d.srv.noteReach(offMachine, true)
	old := time.Now().Add(-time.Hour)
	putReview(t, d, reviewOf("agent-131", "ev1", old))
	if got := waiting(t, d); len(got) != 0 {
		t.Errorf("back on, the dropped review is to review again: %+v", got)
	}
	if got, err := d.client.Reviewed(ctx, "riftbound"); err != nil || len(got) != 1 || got[0].Verdict != api.ReviewDismissed {
		t.Errorf("reviewed = %+v, %v; want it dismissed", got, err)
	}
	// A finish from before the drop, heard of only now, isn't new work.
	putReview(t, d, reviewOf("agent-131", "ev2", old.Add(time.Minute)))
	if got := waiting(t, d); len(got) != 0 {
		t.Errorf("work finished before the drop came back: %+v", got)
	}
	putReview(t, d, reviewOf("agent-131", "ev3", time.Now().Add(time.Second)))
	if got := waiting(t, d); len(got) != 1 || got[0].Returned {
		t.Errorf("its new work = %+v, want it to review, as news", got)
	}

	// Online, dropped by its fingerprint.
	if err := d.client.Review(ctx, ref, api.ReviewRequest{Verdict: api.ReviewDismissed, Fingerprint: waiting(t, d)[0].Fingerprint}); err != nil {
		t.Fatal(err)
	}
	if got := waiting(t, d); len(got) != 0 {
		t.Errorf("dropped with its computer on, it is still to review: %+v", got)
	}
}

// Removing an agent on another computer takes it out of every list and drops
// its review; a notice of it brings it back, one about stopping it doesn't.
func TestRemoveRemoteAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, answers := reachDaemon(t, time.Minute)
	answers.Store(true)
	saveRemote(t, d, state.RemoteAgent{Agent: "agent-131", Title: "Oath cards", Branch: "agentbox/agent-131", Status: state.RemoteDone},
		state.RemoteAgent{MachineID: "env_vps", MachineName: "vps", Agent: "agent-01", Branch: "b", Status: state.RemoteDone})
	d.srv.noteReach(offMachine, true)
	d.srv.noteReach("env_vps", true)
	putReview(t, d, reviewOf("agent-131", "ev1", time.Now().Add(-time.Hour)))

	if err := d.client.RemoveRemoteAgent(ctx, "riftbound", offMachine, "agent-99"); err == nil {
		t.Error("removing an agent nobody has went through")
	}
	for machine, name := range map[string]string{offMachine: "agent-131", "env_vps": "agent-01"} {
		if err := d.client.RemoveRemoteAgent(ctx, "riftbound", machine, name); err != nil {
			t.Fatalf("removing %s: %v", name, err)
		}
	}
	gone := func(when string) {
		t.Helper()
		f, err := d.client.Fleet(ctx, "riftbound")
		if err != nil || len(f.Remote)+len(f.Away) != 0 {
			t.Errorf("%s: remote %+v, away %+v, %v", when, f.Remote, f.Away, err)
		}
		if agents, _ := d.client.Agents(ctx, "riftbound"); len(agents) != 0 {
			t.Errorf("%s: agents %+v", when, agents)
		}
		if got := waiting(t, d); len(got) != 0 {
			t.Errorf("%s: to review %+v", when, got)
		}
	}
	gone("removed")

	// Its computer lists it still, as it did.
	putReview(t, d, reviewOf("agent-131", "ev1", time.Now().Add(-time.Hour)))
	gone("listed again by its computer")
	body, _ := json.Marshal(api.RetireResult{How: api.RetireStop, Retired: []api.RetiredAgent{{Name: "agent-01"}}})
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(string(body))), Request: httptest.NewRequest(http.MethodPost, "/", nil)}
	d.srv.noteRemoteRetired(resp, "riftbound", hubapi.HubEnvironment{ID: "env_vps", Name: "vps"}, []string{"agent-01"})
	gone("stopped by the lead")

	if err := d.srv.saveRemoteEvent(ctx, offMachine, "ab-desktop-3lkg3ki", peerEvent{Project: "riftbound", Agent: "agent-131", Branch: "agentbox/agent-131", Status: state.RemoteWorking}); err != nil {
		t.Fatal(err)
	}
	f, err := d.client.Fleet(ctx, "riftbound")
	if err != nil || !slices.Equal(remoteAgentNames(f.Remote), []string{"agent-131"}) {
		t.Errorf("at work again: remote %+v, %v", f.Remote, err)
	}
	// Its old finish was dropped with it; only another is to review.
	if got := waiting(t, d); len(got) != 0 {
		t.Errorf("at work again, its old review is back: %+v", got)
	}
}

// A synced agent removed here stays removed over syncs that say nothing new
// of it, one from the start included, and nothing says so to its computer,
// where it stays as it is; its chat going on brings it back. Until it is
// removed it can be continued here with its computer off.
func TestRemovedSyncedAgentReturnsOnlyWithNews(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, work, _, _ := continuePair(t)
	work.srv.reach.mu.Lock()
	work.srv.reach.grace, work.srv.reach.probe = 50*time.Millisecond, func(context.Context, string) bool { return false }
	work.srv.reach.mu.Unlock()
	syncOnce(t, home, work)
	fleet := func() api.Fleet {
		t.Helper()
		f, err := work.client.Fleet(ctx, "hello-stack")
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	work.srv.noteReach("connect:m_home", false)
	waitFor(t, "home to be off", func() bool { f := fleet(); return len(f.Away) == 1 && f.Away[0].Reach == api.ReachOffline })
	if a := fleet().Away[0]; !a.Synced || a.Name != "agent-01" {
		t.Errorf("away = %+v, want agent-01, which can be continued here", a)
	}
	if got, err := work.client.SyncedAgents(ctx, "hello-stack"); err != nil || len(got) != 1 {
		t.Fatalf("synced agents with home off = %+v, %v", got, err)
	}

	if err := work.client.RemoveRemoteAgent(ctx, "hello-stack", "connect:m_home", "agent-01"); err != nil {
		t.Fatal(err)
	}
	gone := func(when string) {
		t.Helper()
		got, err := work.client.SyncedAgents(ctx, "hello-stack")
		if f := fleet(); err != nil || len(got) != 0 || len(f.Remote)+len(f.Away)+len(f.Elsewhere) != 0 {
			t.Errorf("%s: synced %+v, fleet %+v %+v %+v, %v", when, got, f.Remote, f.Away, f.Elsewhere, err)
		}
	}
	gone("removed")

	syncOnce(t, home, work)
	gone("synced again")
	// Its record written again for something that isn't the agent at work.
	if err := home.srv.store.SaveChatItems(ctx, "hello-stack", "agent-01", []state.ChatItem{
		{ID: "i3", Position: 3, Data: []byte(`{"id":"i3","kind":"notice","text":"AgentBox restarted"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := home.srv.store.SetAgentTitle(ctx, "hello-stack", "agent-01", "Fix the login page"); err != nil {
		t.Fatal(err)
	}
	syncOnce(t, home, work)
	gone("synced with a new title and a notice")
	if _, err := work.srv.store.DB().ExecContext(ctx, `DELETE FROM sync_records WHERE owner = 'm_home'`); err != nil {
		t.Fatal(err)
	}
	syncOnce(t, home, work)
	gone("synced from the start")

	// Nothing of it goes out: home holds its agent, and no tombstone.
	syncOnce(t, work, home)
	if _, err := home.srv.store.Agent(ctx, "hello-stack", "agent-01"); err != nil {
		t.Errorf("home's agent after the removal on work: %v", err)
	}
	for _, d := range []testDaemon{home, work} {
		recs, err := d.srv.store.SyncRecordsOfKind(ctx, continueSync, syncKindAgent)
		if err != nil || len(recs) != 1 || recs[0].Owner != "m_home" || recs[0].Deleted {
			t.Errorf("its records = %+v, %v; want home's alone, not deleted", recs, err)
		}
	}

	at := time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
	if err := home.srv.store.SaveChatItems(ctx, "hello-stack", "agent-01", []state.ChatItem{
		{ID: "i4", Position: 4, Data: []byte(`{"id":"i4","kind":"user","text":"and the logout","createdAt":"` + at + `"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := home.srv.store.DB().ExecContext(ctx, `UPDATE sync_records SET updated_at = 0 WHERE owner = 'm_home'`); err != nil {
		t.Fatal(err) // its chat alone is written at most every syncChatEvery
	}
	syncOnce(t, home, work)
	if got, err := work.client.SyncedAgents(ctx, "hello-stack"); err != nil || len(got) != 1 || len(fleet().Away) != 1 {
		t.Errorf("with its chat going on: synced %+v, away %+v, %v", got, fleet().Away, err)
	}
}

func TestHasNews(t *testing.T) {
	removed := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	item := func(id, kind string, at time.Time) syncItem {
		data, _ := json.Marshal(map[string]any{"id": id, "kind": kind, "createdAt": at})
		return syncItem{ID: id, Data: data}
	}
	r := state.RemovedRemoteAgent{AgentID: "agt_1", LastItem: "i1", Activity: "working", RemovedAt: removed}
	for name, c := range map[string]struct {
		a    syncAgent
		want bool
	}{
		"the same":                      {syncAgent{ID: "agt_1", Activity: "done", Chat: []syncItem{item("i1", "user", removed)}}, false},
		"what it did before, heard now": {syncAgent{ID: "agt_1", Chat: []syncItem{item("i2", "assistant", removed.Add(-time.Second))}}, false},
		"a turn since":                  {syncAgent{ID: "agt_1", Chat: []syncItem{item("i2", "assistant", removed.Add(time.Second))}}, true},
		"a notice since":                {syncAgent{ID: "agt_1", Chat: []syncItem{item("i1", "user", removed), item("i2", "notice", removed.Add(time.Second))}}, false},
		"another agent of its name":     {syncAgent{ID: "agt_2"}, true},
		"taken on there since":          {syncAgent{ID: "agt_1", ContinuedAt: removed.Add(time.Hour)}, true},
		"no chat, its turn ended":       {syncAgent{ID: "agt_1", Activity: "done"}, true},
		"no chat, the same":             {syncAgent{ID: "agt_1", Activity: "working"}, false},
	} {
		if got := hasNews(r, c.a); got != c.want {
			t.Errorf("%s: hasNews = %v, want %v", name, got, c.want)
		}
	}
}

// A create_agent that failed on another computer is told to the lead and kept
// as no agent, from an AgentBox before peerEvent.Unmade too; an agent that
// failed, or that a failed create left behind, is one.
func TestFailedCreateElsewhereIsNotKept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, _ := reachDaemon(t, time.Minute)
	for _, ev := range []peerEvent{
		{Agent: "Lampwright third Oath", Title: "Lampwright third Oath", Status: state.RemoteFailed, Summary: "create_agent failed: no disk", Unmade: true},
		{Agent: "Fix #123 smoke failure (SafetyNet)", Status: state.RemoteFailed,
			Summary: `create_agent failed: "0123" is not a commit in /home/u/` + strings.Repeat("long/", 60) + `. Nothing was created, so trying again is safe.`},
		{Agent: "agent-07", Title: "Half made", Status: state.RemoteFailed, Summary: "create_agent failed: boom. p/agent-07 still exists: retire it rather than create the agent again."},
		{Agent: "agent-08", Branch: "agentbox/agent-08", Status: state.RemoteFailed, Summary: "the tests don't pass"},
	} {
		ev.Project = "riftbound"
		if err := d.srv.saveRemoteEvent(ctx, offMachine, "ab-desktop-3lkg3ki", ev); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := d.srv.store.RemoteAgents(ctx, "riftbound")
	if err != nil || len(rows) != 2 || rows[0].Agent != "agent-07" || rows[1].Agent != "agent-08" {
		t.Errorf("kept %+v, %v; want only the agents that exist", rows, err)
	}
}

// The computer where a create asked for from another one fails says no agent
// was made, with the notice its lead gets.
func TestFailedCreateSaysNothingWasMade(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	var sent []peerEvent
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{setup: func(s *Server) {
		s.peerEventSent = func(_ string, ev peerEvent) { mu.Lock(); sent = append(sent, ev); mu.Unlock() }
	}})
	if err := (credentials.Store{Dir: d.paths.Credentials()}).SaveClaudeToken("default", "sk-ant-oat01-default"); err != nil {
		t.Fatal(err)
	}
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	addAgent(t, d, repo, "hello-stack", "agent-01", "Reminders page") // its branch is taken
	if err := d.srv.store.RemoveAgent(ctx, "hello-stack", "agent-01"); err != nil {
		t.Fatal(err)
	}
	j, err := d.srv.createAgentJob(ctx, api.CreateAgentRequest{Project: "hello-stack", Name: "agent-01", Title: "Another one", Task: "add it",
		OriginID: "connect:m_desk", OriginName: "Desk", OriginProject: "hello-stack"}, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = d.client.FollowJobLog(ctx, j.ID, io.Discard)
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || !sent[0].Unmade || !sent[0].Act || !strings.Contains(sent[0].Notice, "create_agent failed") {
		t.Errorf("sent %+v, want one notice of a create that made nothing", sent)
	}
}

func TestRemoveRemoteAgentPath(t *testing.T) {
	// A failed create's leftover is named by its title.
	got := "/v1/projects/p/remote-agents/" + url.PathEscape("connect:x") + "/" + url.PathEscape("Fix #123 smoke/failure (SafetyNet)")
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /v1/projects/{project}/remote-agents/{machine}/{agent}", func(_ http.ResponseWriter, r *http.Request) {
		if r.PathValue("machine") != "connect:x" || r.PathValue("agent") != "Fix #123 smoke/failure (SafetyNet)" {
			t.Errorf("path values %q %q", r.PathValue("machine"), r.PathValue("agent"))
		}
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, got, nil))
	if rec.Code != http.StatusOK {
		t.Errorf("DELETE %s = %d", got, rec.Code)
	}
}
