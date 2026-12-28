package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/hubapi/connecttest"
	"agentbox/internal/api"
	"agentbox/internal/pool"
	"agentbox/internal/poolkey"
	"agentbox/internal/state"
)

// hubBinaryDir holds hubBinary, for TestMain to remove.
var hubBinaryDir string

// hubBinary is agentbox-hub, built once for the tests that run a real one.
var hubBinary = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "abhub")
	if err != nil {
		return "", err
	}
	hubBinaryDir = dir
	bin := filepath.Join(dir, "agentbox-hub")
	cmd := exec.Command("go", "build", "-o", bin, "./hub/cmd/agentbox-hub")
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building agentbox-hub: %w: %s", err, out)
	}
	return bin, nil
})

// realHub is agentbox-hub itself, on its own database, claimed by its owner.
type realHub struct {
	t       *testing.T
	url     string
	db      string
	env     []string
	session string // its owner's
	cmd     *exec.Cmd
	log     *syncBuffer
}

func startRealHub(t *testing.T, svc *connecttest.Service, env ...string) *realHub {
	t.Helper()
	h := &realHub{t: t, url: fmt.Sprintf("http://127.0.0.1:%d", freePort(t)), db: filepath.Join(t.TempDir(), "hub.db"),
		env: append(env, "AGENTBOX_HUB_CONNECT_SERVICES="+svc.URL)}
	h.start()
	t.Cleanup(h.stop)
	link := regexp.MustCompile(`#(` + hubapi.SetupSecretPrefix + `\S+)`)
	waitFor(t, "the hub's setup link", func() bool { return link.MatchString(h.log.String()) })
	body, _ := json.Marshal(hubapi.HubSetupRequest{Secret: link.FindStringSubmatch(h.log.String())[1], Label: "test"})
	res, err := http.Post(h.url+hubapi.PathSetup, "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var s hubapi.HubSession
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil || s.Token == "" {
		t.Fatalf("claiming the hub: %d %v", res.StatusCode, err)
	}
	h.session = s.Token
	return h
}

func (h *realHub) start() {
	h.t.Helper()
	bin, err := hubBinary()
	if err != nil {
		h.t.Fatal(err)
	}
	h.log = &syncBuffer{}
	h.cmd = exec.Command(bin, "--listen", strings.TrimPrefix(h.url, "http://"), "--db", "sqlite:"+h.db, "--url", h.url)
	h.cmd.Env = append(os.Environ(), h.env...)
	h.cmd.Stdout, h.cmd.Stderr = h.log, h.log
	if err := h.cmd.Start(); err != nil {
		h.t.Fatal(err)
	}
	waitFor(h.t, "the hub to answer", func() bool {
		res, err := http.Get(h.url + hubapi.PathInfo)
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == http.StatusOK
	})
}

func (h *realHub) stop() {
	if h.cmd != nil {
		_ = h.cmd.Process.Kill()
		_ = h.cmd.Wait()
		h.cmd = nil
	}
}

// allow is the hub's owner allowing the account on the page the user was sent to.
func (h *realHub) allow(page string) {
	h.t.Helper()
	u, err := url.Parse(page)
	if err != nil || u.Scheme+"://"+u.Host != h.url || u.Path != hubapi.PathAccountPage {
		h.t.Fatalf("the page to allow it on is %q", page)
	}
	form := u.Query()
	form.Set("decision", "allow")
	req, _ := http.NewRequest(http.MethodPost, h.url+u.Path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", h.url)
	req.AddCookie(&http.Cookie{Name: hubapi.SessionCookie, Value: h.session})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if b, _ := io.ReadAll(res.Body); res.StatusCode != 200 || !strings.Contains(string(b), "can use this hub") {
		h.t.Fatalf("allowing the account: %d %s", res.StatusCode, b)
	}
}

// tokens are the labels of the hub's pool tokens.
func (h *realHub) tokens() (out []string) {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, h.url+hubapi.PathPoolTokens, nil)
	req.Header.Set("Authorization", "Bearer "+h.session)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var all []hubapi.PoolToken
	if err := json.NewDecoder(res.Body).Decode(&all); err != nil {
		h.t.Fatal(err)
	}
	for _, t := range all {
		out = append(out, t.Label)
	}
	return out
}

// accountComputer is a daemon signed in to the stand-in service as name.
func accountComputer(t *testing.T, svc *connecttest.Service, name string) testDaemon {
	t.Helper()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	_, find := fakeCloudflared(t)
	d.srv.connect.mu.Lock()
	d.srv.connect.cloudflared, d.srv.connect.port = find, freePort(t)
	d.srv.connect.mu.Unlock()
	signIn(t, d, svc, name)
	return d
}

func signIn(t *testing.T, d testDaemon, svc *connecttest.Service, name string) {
	t.Helper()
	if _, err := d.client.LinkConnect(context.Background(), api.ConnectLinkRequest{Service: svc.URL, Name: name}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, name+" to be signed in", func() bool { st, err := d.client.Connect(context.Background()); return err == nil && st.Linked })
}

func poolNames(t *testing.T, d testDaemon) (out []string) {
	t.Helper()
	pools, err := pool.Load(d.srv.poolsPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pools {
		out = append(out, p.Name)
	}
	return out
}

func syncHubs(t *testing.T, d testDaemon) {
	t.Helper()
	if err := d.srv.syncAccountHubs(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// addHub puts hub on the account from d, its owner allowing it.
func addHub(t *testing.T, d testDaemon, h *realHub, name string) string {
	t.Helper()
	st, err := d.client.AddConnectHub(context.Background(), api.AddConnectHubRequest{URL: h.url, Name: name})
	if err != nil || st.Adding == nil {
		t.Fatalf("adding the hub: %+v %v", st, err)
	}
	h.allow(st.Adding.ApproveURL)
	waitFor(t, "the hub on the account", func() bool {
		st, err = d.client.ConnectHubs(context.Background())
		return err == nil && st.Adding == nil && len(st.Hubs) > 0 && len(st.Hubs[0].Pools) > 0
	})
	return st.Hubs[0].ID
}

func placement(key string) hubapi.PoolPlacementRequest {
	return hubapi.PoolPlacementRequest{IdempotencyKey: key, Label: "app/" + key, Repo: "https://github.com/acme/app.git", Branch: "agentbox/" + key}
}

// The whole of it, with the real hub: one computer adds it, another that signs
// in later places an agent there with the first one off, and is refused once
// it is unlinked.
func TestAccountHubWithTheRealHub(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := connecttest.New()
	t.Cleanup(svc.Close)
	h := startRealHub(t, svc)

	desk := accountComputer(t, svc, "Desk")
	id := addHub(t, desk, h, "Team")
	if got := poolNames(t, desk); !slices.Equal(got, []string{"team"}) {
		t.Fatalf("the first computer's pools = %v", got)
	}
	desk.stop() // switched off from here on

	laptop := accountComputer(t, svc, "Laptop")
	waitFor(t, "the pool on the second computer", func() bool { return slices.Equal(poolNames(t, laptop), []string{"team"}) })
	if got := h.tokens(); !slices.Equal(got, []string{"Desk", "Laptop"}) {
		t.Fatalf("the hub's pool tokens = %v", got)
	}
	// It is a place, on the account, that every profile allowing computers has;
	// new agents still go to this computer.
	places, err := laptop.client.Places(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hub, pl := placeOf(t, places, "pool:team")
	if hub.AccountHub != id || hub.AccountName != "Team" || hub.State != api.PlaceOnline || !pl.FromAccount || len(pl.Profiles) == 0 || pl.Profiles[0].Default {
		t.Fatalf("the place = %+v %+v", hub, pl)
	}
	repo := laptop.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", helloStackRepo)
	if _, err := laptop.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	p, err := laptop.srv.store.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := laptop.srv.checkAgentPlacement(p, "pool:team"); err != nil || got != "pool:team" || p.Places.Default != state.PlaceLocal {
		t.Fatalf("placing there: %q %v, default %s", got, err, p.Places.Default)
	}
	pools, err := leadClient(t, laptop).ProjectPools(ctx)
	if err != nil || len(pools) != 1 || pools[0].Name != "team" || !pools[0].FromAccount {
		t.Fatalf("the lead's pools = %+v %v", pools, err)
	}

	cfg, err := pool.Find(laptop.srv.poolsPath(), "team")
	if err != nil {
		t.Fatal(err)
	}
	c := &pool.Client{Pool: cfg}
	placed, err := c.Place(ctx, placement("one"))
	if err != nil || placed.Status != hubapi.PoolQueued {
		t.Fatalf("placing an agent: %+v %v", placed, err)
	}

	if said := svc.Unlink("Laptop"); said[0] != "" {
		t.Fatal(said)
	}
	if _, err := c.Placement(ctx, placed.ID); !pool.Refused(err) {
		t.Fatalf("its placement, once unlinked: %v", err)
	}
	if _, err := c.Place(ctx, placement("two")); !pool.Refused(err) {
		t.Fatalf("placing once unlinked: %v", err)
	}
	if got := h.tokens(); !slices.Equal(got, []string{"Desk"}) {
		t.Fatalf("the hub's pool tokens after = %v", got)
	}
	// And here the pool goes with the account.
	laptop.srv.connectHeartbeat(ctx)
	if got := poolNames(t, laptop); len(got) != 0 {
		t.Fatalf("pools after being unlinked = %v", got)
	}
}

// A hub that was off while a computer was unlinked refuses it from the moment
// it is back.
func TestAccountHubThatWasOff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := connecttest.New()
	t.Cleanup(svc.Close)
	h := startRealHub(t, svc)
	desk := accountComputer(t, svc, "Desk")
	addHub(t, desk, h, "Team")
	cfg, _ := pool.Find(desk.srv.poolsPath(), "team")

	h.stop()
	syncHubs(t, desk)
	st, err := desk.client.ConnectHubs(ctx)
	if err != nil || len(st.Hubs) != 1 || st.Hubs[0].Online || st.Hubs[0].Error == "" || !slices.Equal(st.Hubs[0].Pools, []string{"team"}) {
		t.Fatalf("a hub that is off = %+v %v", st, err)
	}
	desk.srv.forgetPoolInfo()
	places, _ := desk.client.Places(ctx)
	if hub, pl := placeOf(t, places, "pool:team"); hub.State != api.PlaceOffline || pl.State != api.PlaceOffline {
		t.Fatalf("its place = %+v", hub)
	}
	// The tokens it gave are older than the margin it leaves for new ones.
	db, err := sql.Open("sqlite", "file:"+h.db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE connect_account_tokens SET issued_at = issued_at - 3600000`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if said := svc.Unlink("Desk"); said[0] == "" {
		t.Fatal("a hub that is off was told")
	}
	h.start()
	// Asked before the hub has itself, it answers 503; never as if it were let in.
	waitFor(t, "the hub to refuse it", func() bool {
		_, err := (&pool.Client{Pool: cfg}).Pools(ctx)
		if err == nil {
			t.Fatal("an unlinked computer was let in after the hub was off")
		}
		return pool.Refused(err)
	})
}

// Pools connected by hand and the account's side by side, encrypted ones, and
// what is left as a hub goes.
func TestAccountPoolsHere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := connecttest.New()
	t.Cleanup(svc.Close)
	h := startRealHub(t, svc, `AGENTBOX_HUB_POOLS=[{"name":"arm","default":true},{"name":"kata","encrypted":true}]`)
	desk := accountComputer(t, svc, "Desk")

	// The hub's default pool, connected by hand before the hub is on the account.
	req, _ := http.NewRequest(http.MethodPost, h.url+hubapi.PathPoolTokens, strings.NewReader(`{"kind":"pool","label":"by hand"}`))
	req.Header.Set("Authorization", "Bearer "+h.session)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var made hubapi.PoolTokenCreated
	_ = json.NewDecoder(res.Body).Decode(&made)
	_ = res.Body.Close()
	if _, err := desk.client.ConnectPool(ctx, "mine", api.PoolConnectRequest{Hub: h.url, Token: made.Secret}); err != nil {
		t.Fatal(err)
	}
	id := addHub(t, desk, h, "Team")
	if got := poolNames(t, desk); !slices.Equal(got, []string{"mine", "team-kata"}) {
		t.Fatalf("pools = %v: the one connected by hand is listed once", got)
	}
	profiles, _ := desk.client.AccountProfiles(ctx)
	if got := profiles[0].Places; !got.AllComputers || !slices.Equal(got.AccountPools, []string{"pool:team-kata"}) || len(got.Allowed) != 0 {
		t.Fatalf("the profile's places = %+v", got)
	}

	// Encrypted, with no key: said, and refused before anything is asked of the hub.
	pools, _ := desk.client.Pools(ctx)
	i := slices.IndexFunc(pools, func(p api.Pool) bool { return p.Name == "team-kata" })
	if e := pools[i].Encryption; e == nil || e.State != api.PoolNeedsKey || pools[i].Problem == "" {
		t.Fatalf("an encrypted pool without its key = %+v", pools[i])
	}
	if _, err := desk.srv.checkPool("pool:team-kata"); !errors.Is(err, pool.ErrNeedsKey) {
		t.Fatalf("placing there: %v", err)
	}
	runner, _ := poolkey.New()
	key, _ := runner.ConnectKey("desk")
	if _, err := desk.client.SetPoolKey(ctx, "team-kata", "abx_ck_nonsense"); err == nil {
		t.Fatal("a key that isn't one was taken")
	}
	p, err := desk.client.SetPoolKey(ctx, "team-kata", key.String())
	if err != nil || p.Encryption.State != api.PoolEncrypted || p.Problem != "" {
		t.Fatalf("with its key = %+v %v", p, err)
	}
	syncHubs(t, desk)
	if _, err := desk.srv.checkPool("pool:team-kata"); err != nil {
		t.Fatalf("the key was lost: %v", err)
	}

	// The account's can't be disconnected here alone; one by hand can, and the
	// account's takes its place.
	if err := desk.client.DisconnectPool(ctx, "team-kata"); err == nil || !strings.Contains(err.Error(), "hub remove") {
		t.Fatalf("disconnecting the account's pool: %v", err)
	}
	if err := desk.client.DisconnectPool(ctx, "mine"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the account's pool", func() bool { return slices.Equal(poolNames(t, desk), []string{"team", "team-kata"}) })

	// Taken off the account with an agent on one of them: that one stays for
	// the agent, and takes no other.
	if err := desk.srv.store.AddProject(ctx, state.Project{Name: "app", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := desk.srv.store.AddAgent(ctx, state.Agent{Project: "app", Name: "one", Instance: "ab-one", Branch: "agentbox/one", BaseRef: "main", Worktree: "/workspace",
		Status: state.AgentReady, CreatedAt: time.Now(), Placement: "pool:team"}); err != nil {
		t.Fatal(err)
	}
	st, err := desk.client.RemoveConnectHub(ctx, id)
	if err != nil || len(st.Hubs) != 0 {
		t.Fatalf("removing the hub: %+v %v", st, err)
	}
	if got := poolNames(t, desk); !slices.Equal(got, []string{"team"}) {
		t.Fatalf("pools after = %v", got)
	}
	if _, err := desk.srv.checkPool("pool:team"); err == nil || !strings.Contains(err.Error(), "no longer on your") {
		t.Fatalf("placing on a pool that went: %v", err)
	}
	if got := h.tokens(); !slices.Equal(got, []string{"by hand"}) {
		t.Fatalf("the hub's pool tokens = %v", got)
	}
	// Back on the account, it is the same pool again.
	addHub(t, desk, h, "Team")
	if _, err := desk.srv.checkPool("pool:team"); err != nil || !slices.Equal(poolNames(t, desk), []string{"team", "team-kata"}) {
		t.Fatalf("the hub back: %v %v", poolNames(t, desk), err)
	}
}

// What a service that somebody took over, or that is old, or down, does here.
func TestAccountHubsWithABadService(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := connecttest.New()
	t.Cleanup(svc.Close)
	h := startRealHub(t, svc)
	desk := accountComputer(t, svc, "Desk")

	svc.SetNoHubs(true)
	syncHubs(t, desk)
	if st, err := desk.client.ConnectHubs(ctx); err != nil || !strings.Contains(st.Unsupported, "too old") {
		t.Fatalf("an old service = %+v %v", st, err)
	}
	if _, err := desk.client.AddConnectHub(ctx, api.AddConnectHubRequest{URL: h.url}); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("adding one there: %v", err)
	}
	svc.SetNoHubs(false)
	old := fakeHub(t, 200)
	if _, err := desk.client.AddConnectHub(ctx, api.AddConnectHubRequest{URL: old}); err == nil || !strings.Contains(err.Error(), "update it (agentbox-hub)") {
		t.Fatalf("adding an old hub: %v", err)
	}
	id := addHub(t, desk, h, "Team")
	before, _ := pool.Find(desk.srv.poolsPath(), "team")

	// Down, or old again: nothing here changes.
	svc.SetDown(true)
	if err := desk.srv.syncAccountHubs(ctx); err == nil {
		t.Fatal("a service that is down said nothing")
	}
	svc.SetDown(false)
	svc.SetNoHubs(true)
	syncHubs(t, desk)
	svc.SetNoHubs(false)
	if after, err := pool.Find(desk.srv.poolsPath(), "team"); err != nil || after.Token != before.Token {
		t.Fatalf("the pool after = %+v %v", after, err)
	}

	// The same hub said to be elsewhere: the token doesn't follow.
	var sent []string
	var mu sync.Mutex
	evil := newRecorder(t, &mu, &sent)
	svc.MoveHub(id, evil)
	syncHubs(t, desk)
	after, err := pool.Find(desk.srv.poolsPath(), "team")
	if err != nil || after.Hub != before.Hub || after.Token != before.Token {
		t.Fatalf("the pool after the hub was moved = %+v %v", after, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 0 {
		t.Fatalf("the new address was sent %v", sent)
	}
	if st, _ := desk.client.ConnectHubs(ctx); !strings.Contains(st.Hubs[0].Error, "now says") {
		t.Fatalf("what is said = %+v", st)
	}
}

// newRecorder is a server that notes what it is sent.
func newRecorder(t *testing.T, mu *sync.Mutex, sent *[]string) string {
	t.Helper()
	port := freePort(t)
	srv := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		*sent = append(*sent, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		http.NotFound(w, r)
	})}
	go func() { _ = srv.ListenAndServe() }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + srv.Addr
}

// A name a profile still sends agents to isn't given to another hub's pool.
func TestAccountPoolTakesNoNameInUse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := connecttest.New()
	t.Cleanup(svc.Close)
	first, second := startRealHub(t, svc), startRealHub(t, svc)
	desk := accountComputer(t, svc, "Desk")
	id := addHub(t, desk, first, "Team")
	def := "pool:team"
	if err := desk.srv.store.SetAccountProfilePlaces(ctx, 1, state.PlacesChange{Default: &def}); err != nil {
		t.Fatal(err)
	}
	if _, err := desk.client.RemoveConnectHub(ctx, id); err != nil {
		t.Fatal(err)
	}
	addHub(t, desk, second, "Team")
	if got := poolNames(t, desk); !slices.Equal(got, []string{"team-2"}) {
		t.Fatalf("another hub of that name got %v", got)
	}
}
