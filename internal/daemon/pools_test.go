package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/poolkey"
	"agentbox/internal/state"
)

// fakeHub answers what a hub answers without a session: its info.
func fakeHub(t *testing.T, status int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != hubapi.PathInfo {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestPoolsConnectListDisconnect(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	hub := fakeHub(t, 200)
	token := hubapi.PoolTokenPrefix + "secret"

	if _, err := d.client.ConnectPool(ctx, "Bad Name", api.PoolConnectRequest{Hub: hub, Token: token}); err == nil {
		t.Error("a bad pool name was accepted")
	}
	if _, err := d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: hub, Token: "nope"}); err == nil {
		t.Error("a token that isn't a pool's was accepted")
	}
	if _, err := d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: fakeHub(t, 500), Token: token}); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("a hub answering 500: %v", err)
	}
	if _, err := d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: "http://127.0.0.1:1", Token: token}); err == nil || !strings.Contains(err.Error(), "doesn't answer") {
		t.Errorf("a hub that doesn't answer: %v", err)
	}
	p, err := d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: hub + "/", Token: token})
	if err != nil || p.Name != "gke" || p.Hub != hub {
		t.Fatalf("ConnectPool = %+v, %v", p, err)
	}
	pools, err := d.client.Pools(ctx)
	if err != nil || len(pools) != 1 || pools[0].Name != "gke" || pools[0].Hub != hub || pools[0].Projects == nil || len(pools[0].Projects) != 0 {
		t.Fatalf("Pools = %+v, %v", pools, err)
	}
	if err := d.client.DisconnectPool(ctx, "nope"); err == nil {
		t.Error("disconnecting an unknown pool worked")
	}
	if err := d.client.DisconnectPool(ctx, "gke"); err != nil {
		t.Fatal(err)
	}
	if pools, _ := d.client.Pools(ctx); len(pools) != 0 {
		t.Errorf("Pools after disconnect = %+v", pools)
	}
}

func TestProjectPlacementAndDisconnectRefusal(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	set := func(placement string) (api.Project, error) { return d.client.SetPlacement(ctx, p.Name, placement) }

	if _, err := set("mars"); err == nil {
		t.Error("a placement that is neither local nor a pool was accepted")
	}
	if _, err := set("pool:gke"); err == nil || !strings.Contains(err.Error(), "no pool") {
		t.Errorf("an unknown pool: %v", err)
	}
	if _, err := d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: fakeHub(t, 200), Token: hubapi.PoolTokenPrefix + "x"}); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repo, "remote", "remove", "origin").CombinedOutput(); err != nil {
		t.Logf("no origin to remove: %s", out)
	}
	if _, err := set("pool:gke"); err == nil || !strings.Contains(err.Error(), "origin is on GitHub") {
		t.Errorf("a project with no GitHub origin: %v", err)
	}
	if out, err := exec.Command("git", "-C", repo, "remote", "add", "origin", "https://github.com/acme/app.git").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// A pool serves no project until one chooses it as its placement, which
	// gives that project access in the same save.
	if pools, _ := d.client.Pools(ctx); len(pools) != 1 || len(pools[0].Projects) != 0 {
		t.Fatalf("a new pool serves %+v", pools)
	}
	if _, err := d.client.AllowPoolProject(ctx, "gke", "nope"); err == nil {
		t.Error("allowing a project that doesn't exist worked")
	}
	got, err := set("pool:gke")
	if err != nil || got.Placement != "pool:gke" {
		t.Fatalf("setting pool:gke: %+v, %v", got, err)
	}
	if again, _ := d.client.Project(ctx, p.Name); again.Placement != "pool:gke" {
		t.Errorf("stored placement = %q", again.Placement)
	}
	if pools, _ := d.client.Pools(ctx); len(pools) != 1 || !slices.Equal(pools[0].Projects, []string{p.Name}) {
		t.Errorf("choosing the pool didn't let the project onto it: %+v", pools)
	}
	if err := d.client.DisconnectPool(ctx, "gke"); err == nil || !strings.Contains(err.Error(), p.Name) {
		t.Errorf("disconnecting a pool a project is on: %v", err)
	}
	if got, err := set("local"); err != nil || got.Placement != "" {
		t.Errorf("setting local: %+v, %v", got, err)
	}
	a := state.Agent{Project: p.Name, Name: "agent-01", Instance: "i1", Status: state.AgentCreating, CreatedAt: time.Now(), Placement: "pool:gke"}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := d.client.DisconnectPool(ctx, "gke"); err == nil || !strings.Contains(err.Error(), a.Ref()) {
		t.Errorf("disconnecting a pool an agent is on: %v", err)
	}
	if err := d.srv.store.RemoveAgent(ctx, p.Name, a.Name); err != nil {
		t.Fatal(err)
	}
	if pl, err := d.client.DisallowPoolProject(ctx, "gke", p.Name); err != nil || len(pl.Projects) != 0 {
		t.Fatalf("DisallowPoolProject = %+v, %v", pl, err)
	}
	// An agent goes only to a pool its project chose: the lead can't send
	// one to a pool the project doesn't use.
	if _, err := d.srv.checkAgentPlacement(ctx, mustProject(t, d, p.Name), "pool:gke"); err == nil || !strings.Contains(err.Error(), "doesn't serve project "+p.Name) {
		t.Errorf("an agent on a pool its project didn't choose: %v", err)
	}
	if _, err := d.client.SetPoolProjects(ctx, "gke", []string{p.Name}); err != nil {
		t.Fatal(err)
	}
	if got, err := d.srv.checkAgentPlacement(ctx, mustProject(t, d, p.Name), "pool:gke"); err != nil || got != "pool:gke" {
		t.Errorf("an agent on a pool its project may use: %q, %v", got, err)
	}
	if err := d.client.DisconnectPool(ctx, "gke"); err != nil {
		t.Errorf("disconnecting a pool nothing uses: %v", err)
	}
	// Connected again, it starts from no projects.
	if _, err := d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: fakeHub(t, 200), Token: hubapi.PoolTokenPrefix + "x"}); err != nil {
		t.Fatal(err)
	}
	if pools, _ := d.client.Pools(ctx); len(pools) != 1 || len(pools[0].Projects) != 0 {
		t.Errorf("a reconnected pool kept its projects: %+v", pools)
	}
}

// `agentbox shell` and `agentbox exec` on a pool agent run what the daemon's
// runtime answers, `agentbox pool exec` with the machine's placement, not
// `incus exec` on a machine this one doesn't have.
func TestTerminalCommandOfAPoolAgent(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	p, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	a := state.Agent{Project: p.Name, Name: "agent-01", Instance: "i1", Status: state.AgentReady, CreatedAt: time.Now(), Placement: "pool:gke", Worktree: "/workspace/app"}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	d.srv.pools.Add(a.Instance, pool.Machine{Pool: "gke", Placement: "pl-1"})

	shell, err := d.client.TerminalCommand(ctx, a.Ref(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(shell[1:], " "); !strings.HasPrefix(got, "pool exec --pools-file ") ||
		!strings.Contains(got, " --pool gke --placement pl-1 --user ") || !strings.Contains(got, " --tty -- tmux new-session -A -s ") ||
		!strings.HasSuffix(got, " -c '/workspace/app'") {
		t.Errorf("shell = %q", shell)
	}
	run, err := d.client.TerminalCommand(ctx, a.Ref(), "git status && ls", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(run[1:], " "); !strings.Contains(got, " --pool gke --placement pl-1 ") || strings.Contains(got, "--tty") ||
		!strings.HasSuffix(got, " -- cd '/workspace/app' && git status && ls") {
		t.Errorf("exec = %q", run)
	}
	if run, _ := d.client.TerminalCommand(ctx, a.Ref(), "ls", true); !strings.Contains(strings.Join(run, " "), " --tty -- cd ") {
		t.Errorf("exec on a terminal = %q", run)
	}

	// `agentbox ssh-proxy` runs its sshd as root, anywhere in the machine, with
	// plain pipes: no user's login shell, no terminal, no worktree.
	root, err := d.client.RootCommand(ctx, a.Ref(), "sh -c 'sshd -i' sh")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(root[1:], " "); !strings.HasPrefix(got, "pool exec --pools-file ") ||
		!strings.HasSuffix(got, " --pool gke --placement pl-1 -- sh -c 'sshd -i' sh") || strings.Contains(got, "--user") || strings.Contains(got, "--tty") {
		t.Errorf("root = %q", root)
	}
	if _, err := d.client.RootCommand(ctx, a.Ref(), ""); err == nil || !strings.Contains(err.Error(), "needs its ?command") {
		t.Errorf("a root command with no command: %v", err)
	}
}

func mustProject(t *testing.T, d testDaemon, name string) state.Project {
	t.Helper()
	p, err := d.srv.store.Project(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A pool may name the hub's pool it places on: only one the hub serves, and
// the pools list says what the hub says that pool is.
func TestPoolsConnectToANamedHubPool(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	hub := hubtest.New(t)
	req := api.PoolConnectRequest{Hub: hub.URL, Token: hub.PoolToken(), HubPool: "arm"}
	if _, err := d.client.ConnectPool(ctx, "arm", req); err == nil || !strings.Contains(err.Error(), "older than named pools") {
		t.Errorf("a hub with one pool: %v", err)
	}
	desc := hubapi.PoolDescriptor{Arch: "arm64", Isolation: hubapi.PoolIsolationKata, MaxRunners: 4}
	hub.SetPools([]hubapi.PoolInfo{{Name: hubapi.PoolDefault}, {Name: "arm", PoolDescriptor: desc}})
	var se *api.StatusError
	if _, err := d.client.ConnectPool(ctx, "gpu", api.PoolConnectRequest{Hub: hub.URL, Token: hub.PoolToken(), HubPool: "gpu"}); !errors.As(err, &se) || se.Code != http.StatusBadRequest || !strings.Contains(err.Error(), "no pool") {
		t.Errorf("a hub pool the hub doesn't serve: %v", err)
	}
	p, err := d.client.ConnectPool(ctx, "arm", req)
	if err != nil || p.HubPool != "arm" || p.Info == nil || p.Info.PoolDescriptor != desc || p.InfoError != "" {
		t.Fatalf("ConnectPool = %+v, %v", p, err)
	}
	if c, err := pool.Find(pool.File(d.srv.cfg.Paths.Config), "arm"); err != nil || c.HubPool != "arm" {
		t.Errorf("saved = %+v, %v", c, err)
	}
	pools, err := d.client.Pools(ctx)
	if err != nil || len(pools) != 1 || pools[0].Info == nil || pools[0].Info.Arch != "arm64" {
		t.Fatalf("Pools = %+v, %v", pools, err)
	}
}

// Discovering lists a hub's pools for the token, saving nothing; a hub older
// than named pools has one, unnamed.
func TestPoolsDiscover(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	hub := hubtest.New(t)
	found, err := d.client.HubPools(ctx, api.HubPoolsRequest{Hub: hub.URL, Token: hub.PoolToken()})
	if err != nil || !found.Legacy || len(found.Pools) != 1 {
		t.Errorf("a hub with one unnamed pool = %+v, %v", found, err)
	}
	desc := hubapi.PoolDescriptor{Arch: "amd64", Isolation: hubapi.PoolIsolationKata, Spot: true, NodeSize: "Standard_D16ds_v5", MaxRunners: 8}
	hub.SetPools([]hubapi.PoolInfo{{Name: hubapi.PoolDefault}, {Name: "kata", PoolDescriptor: desc, Running: 3, Queued: 2}})
	found, err = d.client.HubPools(ctx, api.HubPoolsRequest{Hub: hub.URL, Token: hub.PoolToken()})
	if err != nil || found.Legacy || len(found.Pools) != 2 || found.Pools[1].PoolDescriptor != desc {
		t.Fatalf("HubPools = %+v, %v", found, err)
	}
	if _, err := d.client.HubPools(ctx, api.HubPoolsRequest{Hub: hub.URL, Token: "nope"}); err == nil {
		t.Error("discovering with a token that isn't a pool's worked")
	}
	if pools, err := d.client.Pools(ctx); err != nil || len(pools) != 0 {
		t.Errorf("discovering saved pools: %+v, %v", pools, err)
	}
}

// TestPoolsEncryption connects a pool that is encrypted end to end: without its
// key it is refused, saying what it needs; with it, it says so, and it is
// never connected again without it; and its key doesn't change under agents
// that hold machines there. The API never answers the key.
func TestPoolsEncryption(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	hub := hubtest.New(t)
	hub.SetPools([]hubapi.PoolInfo{{Name: "open"}, {Name: "safe", PoolDescriptor: hubapi.PoolDescriptor{Encrypted: true}}})
	runner, err := poolkey.New()
	if err != nil {
		t.Fatal(err)
	}
	keyFor := func(label string) string {
		k, err := runner.ConnectKey(label)
		if err != nil {
			t.Fatal(err)
		}
		return k.String()
	}
	key := keyFor("me")
	connect := func(name, hubPool, key string) (api.Pool, error) {
		return d.client.ConnectPool(ctx, name, api.PoolConnectRequest{Hub: hub.URL, Token: hub.PoolToken(), HubPool: hubPool, Key: key})
	}

	if p, err := connect("open", "open", ""); err != nil || p.Encryption == nil || p.Encryption.State != api.PoolInTheClear {
		t.Fatalf("a pool in the clear = %+v, %v", p.Encryption, err)
	}
	if _, err := connect("safe", "safe", ""); err == nil || !strings.Contains(err.Error(), "connect key") {
		t.Fatalf("an encrypted pool with no key = %v, want what it needs", err)
	}
	if _, err := connect("safe", "safe", runner.String()); err == nil || !strings.Contains(err.Error(), "machines only") {
		t.Fatalf("the runner key given as a connect key = %v", err)
	}
	p, err := connect("safe", "safe", key)
	if err != nil || p.Encryption == nil || p.Encryption.State != api.PoolEncrypted || p.Encryption.Fingerprint != runner.Fingerprint() {
		t.Fatalf("an encrypted pool = %+v, %v", p.Encryption, err)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), poolkey.ConnectPrefix) {
		t.Errorf("the API answers the key: %s", b)
	}
	// A hub that says otherwise later changes nothing.
	hub.SetPools([]hubapi.PoolInfo{{Name: "open"}, {Name: "safe"}})
	if _, err := connect("safe", "safe", ""); err == nil {
		t.Error("an encrypted pool was connected again in the clear")
	}
	// A pool connected in the clear that its admin encrypted since says it
	// needs a key.
	hub.SetPools([]hubapi.PoolInfo{{Name: "open", PoolDescriptor: hubapi.PoolDescriptor{Encrypted: true}}, {Name: "safe"}})
	d.srv.forgetPoolInfo()
	pools, err := d.client.Pools(ctx)
	if err != nil || len(pools) != 2 || pools[0].Encryption.State != api.PoolNeedsKey || pools[0].Encryption.Reason == "" || pools[1].Encryption.State != api.PoolEncrypted {
		t.Fatalf("pools = %+v, %v", pools, err)
	}

	// An agent holds a machine there.
	repo := d.fixtureRepo(t, "hello-stack")
	proj, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	a := state.Agent{Project: proj.Name, Name: "agent-1", Placement: pool.PoolPrefix + "safe", PoolPlacement: "plc_1", Instance: "ab-1", Branch: "b", AI: "claude", Status: state.AgentReady}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.SetAgentPoolPlacement(ctx, a.Project, a.Name, a.PoolPlacement); err != nil {
		t.Fatal(err)
	}
	if _, err := connect("safe", "safe", keyFor("other")); err == nil || !strings.Contains(err.Error(), a.Ref()) {
		t.Errorf("a new key under a running agent = %v, want it refused naming the agent", err)
	}
	if _, err := connect("safe", "safe", key); err != nil {
		t.Errorf("connecting it again with the same key: %v", err)
	}
}
