package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/github"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

const continueSync = "sync_continue"

// continuePair is two of the user's computers, home (Connect machine
// m_home) and work (m_work), syncing hello-stack, whose GitHub repository is
// the bare repository it answers. home runs agent-01, at work on its branch
// with a commit, an uncommitted change, an untracked file and a chat.
func continuePair(t *testing.T) (home, work testDaemon, wt, bare string) {
	t.Helper()
	ctx := context.Background()
	bare = filepath.Join(t.TempDir(), "origin.git")
	remote := func(s *Server) { s.poolRemote = func(github.Repo) string { return "file://" + bare } }
	home = startTestDaemon(t, t.TempDir(), movingIncus, testConfig{instances: movingInstances, setup: remote})
	work = startTestDaemon(t, t.TempDir(), movingIncus, testConfig{instances: movingInstances, setup: remote})

	src := home.fixtureRepo(t, "hello-stack")
	testutil.Git(t, src, "init", "-q", "--bare", bare)
	testutil.Git(t, src, "push", "-q", bare, "HEAD:refs/heads/main")
	testutil.Git(t, src, "remote", "add", "origin", movingOrigin)
	clone := filepath.Join(work.root, "repos", "hello-stack")
	if out, err := exec.Command("git", "clone", "--quiet", "-b", "main", bare, clone).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
	testutil.Git(t, clone, "remote", "set-url", "origin", movingOrigin)
	for _, c := range []struct {
		d       testDaemon
		path, m string
	}{{home, src, "m_home"}, {work, clone, "m_work"}} {
		if _, err := c.d.client.AddProject(ctx, api.AddProjectRequest{Path: c.path}); err != nil {
			t.Fatal(err)
		}
		if err := c.d.srv.store.SetSetting(ctx, state.SettingConnectMachine, c.m); err != nil {
			t.Fatal(err)
		}
		if err := c.d.srv.store.SaveSyncProject(ctx, state.SyncProject{Project: "hello-stack", SyncID: continueSync, Owner: "m_home", OwnerName: "Home", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := work.srv.store.SaveSyncPeer(ctx, state.SyncPeer{SyncID: continueSync, MachineID: "m_home", Name: "Home", LastSynced: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := home.srv.store.SaveSyncPeer(ctx, state.SyncPeer{SyncID: continueSync, MachineID: "m_work", Name: "Work", LastSynced: time.Now()}); err != nil {
		t.Fatal(err)
	}

	base := strings.TrimSpace(testutil.Git(t, src, "rev-parse", "HEAD"))
	wt = filepath.Join(home.root, "worktrees", "agent-01")
	testutil.Git(t, src, "worktree", "add", "--quiet", "-b", "agentbox/agent-01", wt, base)
	writeFile(t, wt, "committed.txt", "committed on its branch\n")
	testutil.Git(t, wt, "add", "committed.txt")
	testutil.Git(t, wt, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "--quiet", "-m", "its work")
	writeFile(t, wt, "untracked.txt", "not added yet\n")
	writeFile(t, wt, "committed.txt", "changed since\n")
	a := state.Agent{Project: "hello-stack", Name: "agent-01", ID: "agt_cont", Title: "Fix the login", Instance: "ab-hello-stack-agent-01", AI: "none",
		Branch: "agentbox/agent-01", BaseRef: "main", BaseCommit: base, Worktree: wt, Status: state.AgentReady, CreatedAt: time.Now().Add(-time.Hour)}
	if err := home.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := home.srv.store.SaveChatItems(ctx, "hello-stack", "agent-01", []state.ChatItem{
		{ID: "i1", Position: 1, Data: []byte(`{"id":"i1","kind":"user","text":"fix the login"}`)},
		{ID: "i2", Position: 2, Data: []byte(`{"id":"i2","kind":"assistant","text":"on it"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	return home, work, wt, bare
}

// syncOnce has from publish its records of hello-stack and to pull them, as
// a round of computer sync does over their Connect session.
func syncOnce(t *testing.T, from, to testDaemon) {
	t.Helper()
	ctx := context.Background()
	fsp, err := from.srv.store.SyncProjectOf(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if err := from.srv.syncPublish(ctx, fsp, from.srv.syncSelf(ctx)); err != nil {
		t.Fatal(err)
	}
	tsp, err := to.srv.store.SyncProjectOf(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	self := to.srv.syncSelf(ctx)
	have, err := to.srv.store.SyncVector(ctx, continueSync)
	if err != nil {
		t.Fatal(err)
	}
	all, _, err := from.srv.store.SyncRecordsAfter(ctx, continueSync, have, 1000, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	var recs []state.SyncRecord
	prev := map[string][]byte{}
	for _, r := range all {
		if r.Owner == self {
			continue
		}
		if r.Deleted {
			if h, err := to.srv.store.SyncRecord(ctx, continueSync, r.Owner, r.Kind, r.Key); err == nil {
				prev[r.Kind+r.Key] = h.Body
			}
		}
		recs = append(recs, r)
	}
	if err := to.srv.store.PutSyncRecords(ctx, recs); err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if err := to.srv.syncApply(ctx, tsp, r, prev[r.Kind+r.Key], map[string]string{}); err != nil {
			t.Errorf("applying %s %s: %v", r.Kind, r.Key, err)
		}
	}
	to.srv.reconcileSyncedAgents(ctx, "hello-stack")
}

// An agent one computer ran is carried on on another while the first is off:
// from its synced record and its work on GitHub. The first, back, hands it
// over, pushing the work it did after its last push to a ref of its own, and
// the second's chat is told where that is.
func TestContinueAgentOnAnotherComputer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, work, wt, bare := continuePair(t)
	head := strings.TrimSpace(testutil.Git(t, wt, "rev-parse", "HEAD"))

	// Made with --no-env, which goes with it.
	if _, err := home.srv.store.DB().Exec(`UPDATE agents SET no_files = 1 WHERE project = 'hello-stack' AND name = 'agent-01'`); err != nil {
		t.Fatal(err)
	}
	// Home syncs once, pushing its work in progress; then does more, which
	// it never pushes, and goes off.
	syncOnce(t, home, work)
	writeFile(t, wt, "late.txt", "after the last push\n")

	elsewhere, err := work.client.SyncedAgents(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if len(elsewhere) != 1 || elsewhere[0].ID != "agt_cont" || elsewhere[0].ComputerName != "Home" || elsewhere[0].WIP == "" || elsewhere[0].UpdatedAt.IsZero() {
		t.Fatalf("synced agents on work = %+v; want home's agent-01 with its work in progress", elsewhere)
	}

	res, j := moveJob(t, work, "hello-stack/agent-01", "local")
	if j.Status != api.JobSucceeded {
		t.Fatalf("continue job = %s: %s", j.Status, j.Error)
	}
	if res.Head != head || res.WIP == "" || res.From != "computer:m_home" {
		t.Errorf("MoveResult = %+v; want from m_home at %s with its work in progress", res, head)
	}
	a, err := work.srv.store.Agent(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "agt_cont" || a.Status != state.AgentReady || a.Title != "Fix the login" || a.Branch != "agentbox/agent-01" {
		t.Errorf("continued agent = %+v", a)
	}
	if !a.NoFiles {
		t.Error("continued, it forgot it was made with --no-env")
	}
	if got := strings.TrimSpace(testutil.Git(t, a.Worktree, "rev-parse", "HEAD")); got != head {
		t.Errorf("its HEAD here = %s, want %s", got, head)
	}
	for name, want := range map[string]string{"committed.txt": "changed since\n", "untracked.txt": "not added yet\n"} {
		if got, err := os.ReadFile(filepath.Join(a.Worktree, name)); err != nil || string(got) != want {
			t.Errorf("%s here = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(a.Worktree, "late.txt")); !os.IsNotExist(err) {
		t.Errorf("work home never pushed came along: %v", err)
	}
	wdb := work.srv.store.DB()
	var n int
	if err := wdb.QueryRow(`SELECT count(*) FROM chat_items WHERE project = 'hello-stack' AND agent = 'agent-01' AND id IN ('i1', 'i2')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("its chat here = %d items, %v; want 2", n, err)
	}
	if err := wdb.QueryRow(`SELECT count(*) FROM chat_items WHERE project = 'hello-stack' AND agent = 'agent-01' AND data LIKE '%carried on here from Home%'`).Scan(&n); err != nil || n != 1 {
		rows, _ := wdb.Query(`SELECT id, data FROM chat_items WHERE project = 'hello-stack'`)
		for rows.Next() {
			var id, d string
			_ = rows.Scan(&id, &d)
			t.Logf("item %s: %s", id, d)
		}
		_ = rows.Close()
		t.Errorf("its chat saying where it came from = %d, %v", n, err)
	}
	if !work.srv.takeMovedChat(a.Ref()) {
		t.Error("its chat doesn't start a new session told the conversation, with no session carried")
	}
	if elsewhere, _ := work.client.SyncedAgents(ctx, "hello-stack"); len(elsewhere) != 0 {
		t.Errorf("synced agents on work after continuing = %+v; want none", elsewhere)
	}
	if _, err := work.client.Move(ctx, "hello-stack/agt_cont", api.MoveRequest{To: "local"}); err == nil {
		t.Error("continuing it again by id was accepted")
	}

	// Home is back: it hears work carries the agent on, hands it over and
	// retires its copy, keeping the work it never pushed.
	syncOnce(t, work, home)
	if _, err := home.srv.store.Agent(ctx, "hello-stack", "agent-01"); err == nil {
		t.Fatal("home still runs the agent work carries on")
	}
	hdb := home.srv.store.DB()
	if err := hdb.QueryRow(`SELECT count(*) FROM archived_agents WHERE project = 'hello-stack' AND name = 'agent-01'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("archived on home = %d, %v", n, err)
	}
	if err := hdb.QueryRow(`SELECT count(*) FROM chat_items WHERE project = 'hello-stack' AND agent = 'agent-01' AND data LIKE '%Carried on on Work%'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("its past chat on home saying where it went = %d, %v", n, err)
	}
	left := agent.LeftRef("m_home", "agentbox/agent-01")
	if got := strings.TrimSpace(testutil.Git(t, bare, "show", left+":late.txt")); got != "after the last push" {
		t.Errorf("late.txt on %s = %q", left, got)
	}
	if got := strings.TrimSpace(testutil.Git(t, bare, "rev-parse", runnerapi.WIPRef("agentbox/agent-01")+"^1")); got != head {
		t.Errorf("the WIP ref, work's now, moved: its HEAD = %s", got)
	}

	// Work hears where that went, and says so in the agent's chat, once.
	syncOnce(t, home, work)
	syncOnce(t, home, work)
	if err := wdb.QueryRow(`SELECT count(*) FROM chat_items WHERE project = 'hello-stack' AND agent = 'agent-01' AND data LIKE ?`, "%"+left+"%").Scan(&n); err != nil || n != 1 {
		t.Errorf("its chat on work told of the work home had = %d, %v; want once", n, err)
	}
	// And home shows it as work's.
	if elsewhere, _ := home.client.SyncedAgents(ctx, "hello-stack"); len(elsewhere) != 1 || elsewhere[0].Computer != "m_work" {
		t.Errorf("synced agents on home = %+v; want it on work", elsewhere)
	}
}

// With nothing of the agent's work on GitHub, it isn't carried on, and
// nothing of it is made.
func TestContinueAgentWithNothingPushed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, work, _, bare := continuePair(t)
	syncOnce(t, home, work)
	testutil.Git(t, bare, "update-ref", "-d", runnerapi.WIPRef("agentbox/agent-01"))
	_, j := moveJob(t, work, "hello-stack/agent-01", "local")
	if j.Status == api.JobSucceeded || !strings.Contains(j.Error, "nothing of its work") {
		t.Fatalf("continue with nothing pushed = %s: %s", j.Status, j.Error)
	}
	if _, err := work.srv.store.Agent(ctx, "hello-stack", "agent-01"); err == nil {
		t.Error("an agent was left on work")
	}
	if elsewhere, _ := work.client.SyncedAgents(ctx, "hello-stack"); len(elsewhere) != 1 {
		t.Errorf("synced agents on work = %+v; want home's still", elsewhere)
	}
}
