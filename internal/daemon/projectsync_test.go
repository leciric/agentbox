package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connect"
	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// syncComputers is two daemons signed in to one Connect account, each
// answering as one of the account's computers to the other: Desk (A,
// m1abcdefgh) and Laptop (B, m2laptop).
type syncComputers struct {
	a, b testDaemon
	ctx  context.Context
}

const laptopID = "m2laptop"

func newSyncComputers(t *testing.T) syncComputers {
	t.Helper()
	ctx := context.Background()
	b, fb, originB, _ := linkedDaemon(t)
	a, fa, originA, _ := linkedDaemon(t)
	// The fake service links every machine as m1abcdefgh: B is another.
	if err := b.srv.store.SetSetting(ctx, state.SettingConnectMachine, laptopID); err != nil {
		t.Fatal(err)
	}
	linkB := fb.link()
	linkB.Machine = laptopID
	// Each fake service lists the other computer and mints credentials for
	// this one with it, as the real one relays.
	serve := func(f *fakeConnect, other connect.Peer, otherKey *fakeConnect, otherLink connect.Link, otherOrigin string, me connect.Device) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET /v1/machine/machines":
				other.LastSeenAt = time.Now().Unix()
				_ = json.NewEncoder(w).Encode(map[string]any{"machines": []connect.Peer{other}})
			case "POST /v1/machine/machines/" + other.ID + "/bootstrap":
				proof, err := connect.VerifyDPoP(r.Header.Get("DPoP"), http.MethodPost, f.srv.URL+r.URL.Path, time.Now(), &connect.Nonces{})
				if err != nil {
					w.WriteHeader(401)
					return
				}
				dev := me
				dev.JKT = proof.JKT
				msg, _ := connect.TestRelay(otherKey.key, otherLink, "mint", &dev, time.Now())
				// Not connectPost, which fails the test: a round in the
				// background asks as the test ends too, when the other
				// computer has stopped, and a relay answers that with a 502.
				resp, body, err := connectSend(otherOrigin, "/connect/relay", msg, nil)
				if err != nil {
					w.WriteHeader(502)
					return
				}
				var reply connect.Reply
				if resp.StatusCode != 200 || connect.Verify(body, connect.TypReply, otherKey.machine, &reply) != nil {
					w.WriteHeader(502)
					return
				}
				_ = json.NewEncoder(w).Encode(connect.Bootstrap{Credential: reply.Credential, ExpiresAt: reply.ExpiresAt, RedeemURL: "https://" + connectHost + "/connect/redeem"})
			default:
				http.NotFound(w, r)
			}
		}
	}
	fa.other = serve(fa, connect.Peer{ID: laptopID, Name: "Laptop", URL: "https://" + connectHost}, fb, linkB, originB,
		connect.Device{ID: "machine_m1abcdefgh", Name: "Desk"})
	fb.other = serve(fb, connect.Peer{ID: "m1abcdefgh", Name: "Desk", URL: "https://" + connectHost}, fa, fa.link(), originA,
		connect.Device{ID: "machine_" + laptopID, Name: "Laptop"})
	route := func(d testDaemon, to string) {
		target, _ := url.Parse(to)
		d.srv.connect.mu.Lock()
		d.srv.connect.http = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if strings.HasPrefix(addr, connectHost+":") {
				addr = target.Host
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}}}
		d.srv.connect.mu.Unlock()
		httpsToHTTP(d.srv.connect.http, connectHost)
	}
	route(a, originB)
	route(b, originA)

	// A has hello-stack; B clones it when it takes the project on.
	repo := a.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", helloStackRepo)
	if _, err := a.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	fixture := b.fixtureRepo(t, "hello-stack")
	b.srv.cloneHook = func(_ context.Context, repo, dest string) error {
		if out, err := exec.Command("git", "clone", "--quiet", fixture, dest).CombinedOutput(); err != nil {
			return fmt.Errorf("git clone: %w: %s", err, out)
		}
		if out, err := exec.Command("git", "-C", dest, "remote", "set-url", "origin", repo).CombinedOutput(); err != nil {
			return fmt.Errorf("git remote: %w: %s", err, out)
		}
		return nil
	}
	b.srv.cloneRoot = filepath.Join(b.root, "src")
	return syncComputers{a: a, b: b, ctx: ctx}
}

// round runs one round on each, A first.
func (c syncComputers) round() {
	c.a.srv.syncRound(c.ctx)
	c.b.srv.syncRound(c.ctx)
}

func memoryTitle(t *testing.T, d testDaemon, project, id string) string {
	t.Helper()
	var title string
	err := d.srv.store.DB().QueryRow(`SELECT title FROM memories WHERE id = ? AND project = ?`, id, project).Scan(&title)
	if err != nil {
		return ""
	}
	return title
}

func TestComputerSyncKeepsAProjectInStepAcrossTwoComputers(t *testing.T) {
	t.Parallel()
	c := newSyncComputers(t)
	ctx, a, b := c.ctx, c.a, c.b

	if _, err := a.client.SetNotes(ctx, "hello-stack", "Run make test before pushing."); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.SetSecret(ctx, "hello-stack", "STRIPE_SECRET_KEY", "sk_test_123"); err != nil {
		t.Fatal(err)
	}
	mem, err := a.srv.memory().AddMemory(ctx, memory.Memory{Project: "hello-stack", Title: "Tests need Postgres", Content: "docker compose up db first"})
	if err != nil {
		t.Fatal(err)
	}
	agentA := state.Agent{Project: "hello-stack", Name: "agent-01", Instance: "ab-hello-stack-agent-01", AI: "claude",
		Branch: "agentbox/agent-01", Status: state.AgentCreating, CreatedAt: time.Now(), Title: "Fix the login page"}
	if err := a.srv.store.AddAgent(ctx, agentA); err != nil {
		t.Fatal(err)
	}

	// Nobody syncs anything yet: neither computer reaches the other.
	c.round()
	for _, d := range []testDaemon{a, b} {
		if phones, _ := d.srv.store.Phones(ctx); len(phones) != 0 {
			t.Fatalf("a computer opened a session with no project synced: %+v", phones)
		}
	}

	st, err := a.client.SetProjectSync(ctx, "hello-stack", api.ProjectSyncRequest{Enabled: true})
	if err != nil || !st.Enabled || !st.OwnerHere || !st.Linked {
		t.Fatalf("turning sync on: %+v %v", st, err)
	}
	c.round()

	// B took the project on, cloned, and holds A's settings, notes, secret,
	// memory and agent.
	sp, err := b.srv.store.SyncProjectOf(ctx, "hello-stack")
	if err != nil || sp.Owner != "m1abcdefgh" || sp.OwnerName != "Desk" || !sp.Enabled {
		t.Fatalf("B's sync of hello-stack: %+v %v", sp, err)
	}
	if n, err := b.client.Notes(ctx, "hello-stack"); err != nil || !strings.Contains(n.Text, "Run make test") {
		t.Fatalf("B's notes: %+v %v", n, err)
	}
	if v, err := b.srv.secrets().Resolve(ctx, "hello-stack", "", "STRIPE_SECRET_KEY"); err != nil || v != "sk_test_123" {
		t.Fatalf("B's secret: %q %v", v, err)
	}
	if got := memoryTitle(t, b, "hello-stack", mem.ID); got != "Tests need Postgres" {
		t.Fatalf("B's copy of A's memory: %q", got)
	}
	fleet, err := b.client.Fleet(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet.Remote) != 1 || fleet.Remote[0].Name != "agent-01" || !fleet.Remote[0].Synced || fleet.Remote[0].Machine != "Desk" ||
		fleet.Remote[0].MachineID != "connect:m1abcdefgh" || fleet.Remote[0].Status != "creating" || fleet.Remote[0].Title != "Fix the login page" {
		t.Fatalf("B's remote agents: %+v", fleet.Remote)
	}
	// Its record carries its chat and who owns it, for part 2.
	if rec, err := b.srv.store.SyncRecord(ctx, sp.SyncID, "m1abcdefgh", syncKindAgent, agentIDOf(t, a, "agent-01")); err != nil ||
		!strings.Contains(string(rec.Body), `"computer":"m1abcdefgh"`) {
		t.Fatalf("B's agent record: %s %v", rec.Body, err)
	}

	// The owner's notes are read-only elsewhere.
	if _, err := b.client.SetNotes(ctx, "hello-stack", "mine"); err == nil || !strings.Contains(err.Error(), "kept on Desk") {
		t.Fatalf("B changed the owner's notes: %v", err)
	}
	// Last synced, per computer.
	bs, err := b.client.ProjectSync(ctx, "hello-stack")
	if err != nil || bs.OwnerHere || bs.Owner == nil || bs.Owner.Name != "Desk" || len(bs.Computers) != 1 || bs.Computers[0].LastSynced == nil || bs.Computers[0].Error != "" {
		t.Fatalf("B's sync: %+v %v", bs, err)
	}

	// A memory written on B is B's, and reaches A.
	memB, err := b.srv.memory().AddMemory(ctx, memory.Memory{Project: "hello-stack", Title: "The laptop has no GPU", Content: "skip the CUDA tests"})
	if err != nil {
		t.Fatal(err)
	}
	c.round()
	c.a.srv.syncRound(ctx)
	if got := memoryTitle(t, a, "hello-stack", memB.ID); got != "The laptop has no GPU" {
		t.Fatalf("A's copy of B's memory: %q", got)
	}
	// ...and B doesn't publish A's memory as its own.
	if recs, _ := b.srv.store.SyncRecordsOf(ctx, sp.SyncID, laptopID); hasKey(recs, mem.ID) {
		t.Fatal("B republished A's memory as its own")
	}

	// B was off while A changed things: it catches up on its next round.
	if _, err := a.client.SetNotes(ctx, "hello-stack", "Run make check now."); err != nil {
		t.Fatal(err)
	}
	if err := a.srv.store.RemoveAgent(ctx, "hello-stack", "agent-01"); err != nil {
		t.Fatal(err)
	}
	a.srv.syncRound(ctx)
	a.srv.syncRound(ctx)
	b.srv.syncRound(ctx)
	if n, _ := b.client.Notes(ctx, "hello-stack"); !strings.Contains(n.Text, "make check") {
		t.Fatalf("B didn't catch up on the notes: %q", n.Text)
	}
	if fleet, _ := b.client.Fleet(ctx, "hello-stack"); len(fleet.Remote) != 0 {
		t.Fatalf("A's agent is gone, but B still lists it: %+v", fleet.Remote)
	}

	// Turned off on A, nothing more comes from A.
	if _, err := a.client.SetProjectSync(ctx, "hello-stack", api.ProjectSyncRequest{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.SetNotes(ctx, "hello-stack", "Not synced."); err != nil {
		t.Fatal(err)
	}
	c.round()
	if n, _ := b.client.Notes(ctx, "hello-stack"); strings.Contains(n.Text, "Not synced") {
		t.Fatal("A's notes reached B with sync off")
	}

	// Removed on B, it isn't cloned back.
	if err := b.client.RemoveProject(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.SetProjectSync(ctx, "hello-stack", api.ProjectSyncRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	c.round()
	if _, err := b.srv.store.Project(ctx, "hello-stack"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("B took a project it removed on again: %v", err)
	}
}

func agentIDOf(t *testing.T, d testDaemon, name string) string {
	t.Helper()
	a, err := d.srv.store.Agent(context.Background(), "hello-stack", name)
	if err != nil {
		t.Fatal(err)
	}
	return a.ID
}

func hasKey(recs []state.SyncRecord, needle string) bool {
	for _, r := range recs {
		if strings.Contains(r.Key, needle) {
			return true
		}
	}
	return false
}

// A computer asked by a session that isn't one of the account's computers —
// a phone's — refuses, and gives secrets only to the key its session is
// bound to.
func TestComputerSyncServesOnlyTheAccountsComputers(t *testing.T) {
	t.Parallel()
	c := newSyncComputers(t)
	ctx, a := c.ctx, c.a
	if _, err := a.client.SetSecret(ctx, "hello-stack", "STRIPE_SECRET_KEY", "sk_test_123"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.SetProjectSync(ctx, "hello-stack", api.ProjectSyncRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	a.srv.syncRound(ctx)
	sp, _ := a.srv.store.SyncProjectOf(ctx, "hello-stack")

	_, token, err := a.srv.store.AddConnectPhone(ctx, "Ana's phone", "phonejkt", "")
	if err != nil {
		t.Fatal(err)
	}
	conn := &syncConnTo{origin: "https://" + connectHost, token: token, client: c.b.srv.connect.http}
	if _, err := conn.projects(ctx); !errors.Is(err, errResession) {
		t.Fatalf("a phone listed the synced projects: %v", err)
	}

	// A computer's session, but asking with another key than its own: no
	// secrets come.
	_, token, err = a.srv.store.AddConnectPhone(ctx, "Laptop", "notthiskey", laptopID)
	if err != nil {
		t.Fatal(err)
	}
	conn.token = token
	k, _ := connect.NewClientKey()
	x, y := connect.ClientPublic(k)
	var reply syncPullReply
	if err := conn.do(ctx, http.MethodPost, "/sync/pull", syncPullRequest{SyncID: sp.SyncID, Have: map[string]int64{}, X: x, Y: y}, &reply); err != nil {
		t.Fatal(err)
	}
	for _, r := range reply.Records {
		if r.Kind == syncKindSecrets || r.Sealed != "" {
			t.Fatalf("secrets sent to a key the session isn't bound to: %+v", r)
		}
	}
}
