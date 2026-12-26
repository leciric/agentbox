package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// movingIncus is recordingIncus whose `list` says every agent of hello-stack
// runs, so a machine made for an arriving agent is up at once.
const movingIncus = `case "$1" in
  list) cat "$INCUS_INSTANCES_FILE" ;;
  query)
    case "$2" in
      */agentbox-base/snapshots) echo '["/1.0/instances/agentbox-base/snapshots/ready"]' ;;
      */snapshots) echo '[]' ;;
      */instances/ab-hello-stack-*recursion=1) echo '{"name":"x","status":"Running","config":{},"devices":{},"state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.7"}]}}}}' ;;
      *) echo '{"config": {}, "devices": {}}' ;;
    esac ;;
  copy)
    if [ -n "$COPY_FAILS" ]; then echo "Error: simulated copy failure" >&2; exit 1; fi ;;
  delete) echo "$*" >> "$INCUS_LOG" ;;
esac
exit 0
`

// movingInstances says agent-01 to agent-09 of hello-stack run.
var movingInstances = func() string {
	var out []string
	for i := 1; i < 10; i++ {
		out = append(out, fmt.Sprintf(`{"name":"ab-hello-stack-agent-%02d","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.%d"}]}}}}`, i, i))
	}
	return "[" + strings.Join(out, ",") + "]"
}()

const movingOrigin = "https://github.com/acme/hello-stack.git"

// agentMovePair is a peer with hello-stack/agent-01, at work on its branch with
// a commit, an uncommitted change, an untracked file, a checkpoint, a chat
// and a pull request watched, and an owner with the same repository, which
// shares hello-stack with the peer. config is the owner's.
func agentMovePair(t *testing.T, config testConfig) (owner, peer testDaemon, wt string) {
	t.Helper()
	ctx := context.Background()
	peer = startTestDaemon(t, t.TempDir(), movingIncus, testConfig{instances: movingInstances})
	config.instances = movingInstances
	owner = startTestDaemon(t, t.TempDir(), movingIncus, config)

	src := peer.fixtureRepo(t, "hello-stack")
	testutil.Git(t, src, "remote", "add", "origin", movingOrigin)
	clone := filepath.Join(owner.root, "repos", "hello-stack")
	if out, err := exec.Command("git", "clone", "--quiet", src, clone).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
	testutil.Git(t, clone, "remote", "set-url", "origin", movingOrigin)
	for _, c := range []struct {
		d    testDaemon
		path string
	}{{peer, src}, {owner, clone}} {
		if _, err := c.d.client.AddProject(ctx, api.AddProjectRequest{Path: c.path}); err != nil {
			t.Fatal(err)
		}
	}

	base := strings.TrimSpace(testutil.Git(t, src, "rev-parse", "HEAD"))
	wt = filepath.Join(peer.root, "worktrees", "agent-01")
	testutil.Git(t, src, "worktree", "add", "--quiet", "-b", "agentbox/agent-01", wt, base)
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(wt, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("committed.txt", "committed on its branch\n")
	testutil.Git(t, wt, "add", "committed.txt")
	testutil.Git(t, wt, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "--quiet", "-m", "its work")
	write("untracked.txt", "not added yet\n")
	write("committed.txt", "changed since\n")
	// A checkpoint, as the agent's turns leave them.
	testutil.Git(t, wt, "update-ref", "refs/agentbox/snapshots/agent-01/turn-1", "HEAD")

	a := state.Agent{Project: "hello-stack", Name: "agent-01", ID: "agt_moving", Title: "Fix the login", Instance: "ab-hello-stack-agent-01", AI: "none",
		Branch: "agentbox/agent-01", BaseRef: "main", BaseCommit: base, Worktree: wt, Status: state.AgentReady, CreatedAt: time.Now().Add(-time.Hour)}
	if err := peer.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	db := peer.srv.store.DB()
	for _, q := range []string{
		`INSERT INTO chat_items (project, agent, id, position, data) VALUES ('hello-stack', 'agent-01', 'i1', 1, '{"id":"i1","kind":"user","text":"fix the login"}')`,
		`INSERT INTO chat_items (project, agent, id, position, data) VALUES ('hello-stack', 'agent-01', 'i2', 2, '{"id":"i2","kind":"assistant","text":"on it"}')`,
		`INSERT INTO pr_watches (project, number, agent, agent_id, head_sha, updated_at) VALUES ('hello-stack', 7, 'agent-01', 'agt_moving', 'abc', 1)`,
		`INSERT INTO agent_reviews (project, agent, verdict, fingerprint, at) VALUES ('hello-stack', 'agent-01', 'approved', 'f', 1)`,
		`INSERT INTO checkpoints (project, agent, id, kind, ref, commit_id, created_at) VALUES ('hello-stack', 'agent-01', 'c1', 'turn', 'refs/agentbox/snapshots/agent-01/turn-1', 'x', 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return owner, peer, wt
}

func moveJob(t *testing.T, d testDaemon, ref, to string, others ...testDaemon) (api.MoveResult, api.Job) {
	t.Helper()
	defer func() {
		if !t.Failed() {
			return
		}
		for _, o := range others {
			jobs, _ := o.srv.store.Jobs(context.Background(), 10)
			for _, j := range jobs {
				t.Logf("owner job %s %s %s: %s\n%s", j.Kind, j.Target, j.Status, j.Error, j.Log)
			}
		}
	}()
	j, err := d.client.Move(context.Background(), ref, api.MoveRequest{To: to})
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	fctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := d.client.FollowJobLog(fctx, j.ID, &log); err != nil {
		t.Fatalf("following the move: %v\n%s", err, log.String())
	}
	if j, err = d.client.Job(context.Background(), j.ID); err != nil {
		t.Fatal(err)
	}
	t.Logf("move log:\n%s", log.String())
	var res api.MoveResult
	if j.Status == api.JobSucceeded {
		if err := json.Unmarshal(j.Result, &res); err != nil {
			t.Fatal(err)
		}
	}
	return res, j
}

// An agent moves to a paired AgentBox once that AgentBox lets it: it arrives
// there with its branch, its uncommitted and untracked files, its checkpoint,
// its chat, its pull request watch and its review, and is a past agent here.
func TestMoveAgentToPairedAgentBox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	owner, peer, wt := agentMovePair(t, testConfig{})
	// The owner has an agent-01 of its own: the one that arrives is renamed.
	if err := owner.srv.store.AddAgent(ctx, state.Agent{Project: "hello-stack", Name: "agent-01", Instance: "ab-hello-stack-agent-01", AI: "none",
		Branch: "agentbox/mine", Worktree: filepath.Join(owner.root, "mine"), Status: state.AgentReady, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	_, p := syncPair(t, owner, peer, "Owner")
	head := strings.TrimSpace(testutil.Git(t, wt, "rev-parse", "HEAD"))

	// Not until the owner says so, and nothing changes here.
	if _, err := peer.client.Move(ctx, "hello-stack/agent-01", api.MoveRequest{To: "Owner"}); err == nil || !strings.Contains(err.Error(), "May send agents here") {
		t.Fatalf("a move before the owner allowed it = %v", err)
	}
	if _, err := peer.client.Move(ctx, "hello-stack/agent-01", api.MoveRequest{To: "Nobody"}); err == nil || !strings.Contains(err.Error(), `"Owner"`) {
		t.Errorf("a move to an AgentBox it isn't paired with = %v; want the paired ones named", err)
	}
	on := true
	if _, err := owner.client.UpdateSharePeer(ctx, p.ID, api.UpdateSharePeerRequest{Agents: &on}); err != nil {
		t.Fatal(err)
	}

	// A gitignored file, which only goes because the project sends them.
	project, err := peer.srv.store.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	peerRepo := project.Root
	for name, content := range map[string]string{".git/info/exclude": ".env.local\n.env.mine\n", ".env.local": "SECRET=1\n", ".env.mine": "SECRET=2\n"} {
		if err := os.WriteFile(filepath.Join(peerRepo, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The owner has a file of the same name as one sent, which it hasn't
	// ignored: the move mustn't hide it.
	writeFile(t, filepath.Join(owner.root, "repos", "hello-stack"), ".env.mine", "OWNERS=1\n")
	if err := peer.srv.store.SetProjectSendFiles(ctx, "hello-stack", true); err != nil {
		t.Fatal(err)
	}

	res, j := moveJob(t, peer, "hello-stack/agent-01", "Owner", owner)
	if j.Status != api.JobSucceeded {
		t.Fatalf("move job = %s: %s", j.Status, j.Error)
	}
	if res.AgentBox != "Owner" || res.Ref != "hello-stack/agent-02" || res.Head != head || res.WIP == "" {
		t.Errorf("MoveResult = %+v; want it on Owner as hello-stack/agent-02 at %s", res, head)
	}

	// There: the same agent, its work and records.
	a, err := owner.srv.store.Agent(ctx, "hello-stack", "agent-02")
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != state.AgentReady || a.ID != "agt_moving" || a.Title != "Fix the login" || a.Branch != "agentbox/agent-01" {
		t.Errorf("arrived agent = %+v", a)
	}
	if got := strings.TrimSpace(testutil.Git(t, a.Worktree, "rev-parse", "HEAD")); got != head {
		t.Errorf("its HEAD there = %s, want %s", got, head)
	}
	for name, want := range map[string]string{"committed.txt": "changed since\n", "untracked.txt": "not added yet\n", ".env.local": "SECRET=1\n"} {
		if got, err := os.ReadFile(filepath.Join(a.Worktree, name)); err != nil || string(got) != want {
			t.Errorf("%s there = %q, %v; want %q", name, got, err, want)
		}
	}
	// Nothing there ignored .env.local: it must not arrive as a file to commit.
	if status := testutil.Git(t, a.Worktree, "status", "--porcelain", "--untracked-files=all"); strings.Contains(status, ".env") {
		t.Errorf("the .env.local sent is there to be committed:\n%s", status)
	}
	ownerRepo := filepath.Join(owner.root, "repos", "hello-stack")
	if status := testutil.Git(t, ownerRepo, "status", "--porcelain", "--untracked-files=all"); !strings.Contains(status, ".env.mine") {
		t.Errorf("the owner's own .env.mine was hidden from it:\n%s", status)
	}
	if _, err := exec.Command("git", "-C", ownerRepo, "rev-parse", "--verify", "refs/agentbox/snapshots/agent-02/turn-1").Output(); err != nil {
		t.Errorf("its checkpoint's ref didn't come along under its new name: %v", err)
	}
	odb := owner.srv.store.DB()
	for q, want := range map[string]int{
		`SELECT count(*) FROM chat_items WHERE project = 'hello-stack' AND agent = 'agent-02' AND id IN ('i1', 'i2')`:                               2,
		`SELECT count(*) FROM pr_watches WHERE project = 'hello-stack' AND number = 7 AND agent = 'agent-02' AND agent_id = 'agt_moving'`:           1,
		`SELECT count(*) FROM agent_reviews WHERE project = 'hello-stack' AND agent = 'agent-02' AND verdict = 'approved'`:                          1,
		`SELECT count(*) FROM checkpoints WHERE project = 'hello-stack' AND agent = 'agent-02' AND ref = 'refs/agentbox/snapshots/agent-02/turn-1'`: 1,
		`SELECT count(*) FROM agent_arrivals WHERE project = 'hello-stack' AND agent = 'agent-02'`:                                                  1,
	} {
		var n int
		if err := odb.QueryRow(q).Scan(&n); err != nil || n != want {
			t.Errorf("%s = %d, %v; want %d", q, n, err, want)
		}
	}
	// The sender asking again how a move went, as it does when the answer
	// didn't come back, hears it is there; of a move that never came, that
	// it didn't.
	var move string
	if err := odb.QueryRow(`SELECT id FROM agent_arrivals`).Scan(&move); err != nil {
		t.Fatal(err)
	}
	c := peer.srv.remoteConns()[0]
	if got, err := peer.srv.awaitArrival(ctx, c, move, nil); err != nil || got.Agent != "agent-02" {
		t.Errorf("asking how the move went = %+v, %v", got, err)
	}
	if got, err := peer.srv.awaitArrival(ctx, c, "nope", nil); err == nil || !strings.Contains(err.Error(), "no agent of that move") {
		t.Errorf("asking about a move that never came = %+v, %v", got, err)
	}
	if mine, err := owner.srv.store.Agent(ctx, "hello-stack", "agent-01"); err != nil || mine.Branch != "agentbox/mine" {
		t.Errorf("the owner's own agent-01 = %+v, %v; want it untouched", mine, err)
	}

	// Here: a past agent, its pull request no longer watched, its worktree
	// gone and its branch kept.
	if _, err := peer.srv.store.Agent(ctx, "hello-stack", "agent-01"); err == nil {
		t.Error("the agent is still live on the AgentBox it left")
	}
	pdb := peer.srv.store.DB()
	var n int
	if err := pdb.QueryRow(`SELECT count(*) FROM archived_agents WHERE project = 'hello-stack' AND name = 'agent-01'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("archived here = %d, %v", n, err)
	}
	if err := pdb.QueryRow(`SELECT count(*) FROM pr_watches WHERE project = 'hello-stack'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("pull requests still watched here = %d, %v", n, err)
	}
	if err := pdb.QueryRow(`SELECT count(*) FROM chat_items WHERE project = 'hello-stack' AND agent = 'agent-01' AND data LIKE '%Moved to Owner%'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("its chat here saying where it went = %d, %v", n, err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("its worktree here is still there: %v", err)
	}
}

// A move the owner fails to make leaves the agent where it was, stopped, with
// its work in its worktree, and nothing of it on the owner.
func TestMoveAgentToPairedAgentBoxFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	owner, peer, wt := agentMovePair(t, testConfig{env: map[string]string{"COPY_FAILS": "1"}})
	_, p := syncPair(t, owner, peer, "Owner")
	on := true
	if _, err := owner.client.UpdateSharePeer(ctx, p.ID, api.UpdateSharePeerRequest{Agents: &on}); err != nil {
		t.Fatal(err)
	}
	_, j := moveJob(t, peer, "hello-stack/agent-01", "agentbox:Owner")
	if j.Status != api.JobFailed || !strings.Contains(j.Error, "simulated copy failure") {
		t.Fatalf("move job = %s: %s; want the owner's failure", j.Status, j.Error)
	}
	if a, err := peer.srv.store.Agent(ctx, "hello-stack", "agent-01"); err != nil || a.Status != state.AgentReady {
		t.Errorf("the agent here after a failed move = %+v, %v", a, err)
	}
	if got, err := os.ReadFile(filepath.Join(wt, "untracked.txt")); err != nil || string(got) != "not added yet\n" {
		t.Errorf("its untracked file here = %q, %v", got, err)
	}
	if agents, err := owner.srv.store.Agents(ctx, "hello-stack"); err != nil || len(agents) != 0 {
		t.Errorf("agents on the owner after a failed arrival = %+v, %v", agents, err)
	}
	var n int
	_ = owner.srv.store.DB().QueryRow(`SELECT count(*) FROM chat_items WHERE project = 'hello-stack' AND agent != 'lead'`).Scan(&n)
	if n != 0 {
		t.Errorf("chat items left on the owner = %d", n)
	}
	refs := testutil.Git(t, filepath.Join(owner.root, "repos", "hello-stack"), "for-each-ref", "refs/agentbox/", "refs/heads/agentbox/")
	if strings.TrimSpace(refs) != "" {
		t.Errorf("refs left on the owner:\n%s", refs)
	}
}
