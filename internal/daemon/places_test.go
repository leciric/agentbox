package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

func ptrTo[T any](v T) *T { return &v }

// placesDaemon is a daemon with a project on GitHub in the default profile,
// and a connected pool "gke" no profile has.
func placesDaemon(t *testing.T, tc ...testConfig) (testDaemon, string) {
	t.Helper()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus, tc...)
	repo := d.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", helloStackRepo)
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	hub := fakeHub(t, 200)
	if _, err := d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: hub, Token: hubapi.PoolTokenPrefix + "x"}); err != nil {
		t.Fatal(err)
	}
	return d, hub
}

func placeOf(t *testing.T, places api.Places, id string) (api.Place, api.PlacePool) {
	t.Helper()
	for _, p := range places.Places {
		if p.ID == id {
			return p, api.PlacePool{}
		}
		for _, pl := range p.Pools {
			if pl.ID == id {
				return p, pl
			}
		}
	}
	t.Fatalf("no place %s among %+v", id, places)
	return api.Place{}, api.PlacePool{}
}

// A profile's places decide where its projects' agents may be made and moved,
// and a new pool is in none until it is put there.
func TestProfilePlaces(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, hub := placesDaemon(t)
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "hello-stack's agents can't run on the pool gke: its profile Default doesn't allow it") {
			t.Errorf("%s on a pool no profile has = %v", what, err)
		}
	}
	_, err := d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Placement: "pool:gke"})
	refused("creating", err)
	_, err = leadClient(t, d).CreateProjectAgent(ctx, api.CreateAgentRequest{Title: "x", Task: "y", Placement: "pool:gke"})
	refused("the lead creating", err)
	_, err = d.client.FanOut(ctx, api.FanOutRequest{Project: "hello-stack", Title: "x", Task: "y", Placement: "pool:gke", Variants: []api.FanOutVariant{{}, {}}})
	refused("fanning out", err)

	places, err := d.client.Places(ctx)
	if err != nil {
		t.Fatal(err)
	}
	here, _ := placeOf(t, places, api.PlaceLocal)
	if places.Places[0].ID != api.PlaceLocal || !here.Self || !here.CanOpen || here.State != api.PlaceOnline || here.Load == nil || len(here.Profiles) != 1 || !here.Profiles[0].Default {
		t.Errorf("this computer = %+v", here)
	}
	h, gke := placeOf(t, places, "pool:gke")
	if h.Kind != api.PlaceKindHub || h.URL != hub || len(gke.Profiles) != 0 || len(gke.Projects) != 0 {
		t.Errorf("a new pool = %+v on %+v; want it in no profile", gke, h)
	}

	set := func(req api.UpdateProfilePlaces) (api.AccountProfile, error) {
		return d.client.UpdateAccountProfile(ctx, 1, api.UpdateAccountProfileRequest{Places: &req})
	}
	if _, err := set(api.UpdateProfilePlaces{Allowed: &[]string{"pool:nope"}}); err == nil || !strings.Contains(err.Error(), "no pool is connected") {
		t.Errorf("allowing an unknown pool = %v", err)
	}
	if _, err := set(api.UpdateProfilePlaces{Default: ptrTo("gke")}); err == nil {
		t.Error("a default that isn't allowed was saved")
	}
	// Refused in one part, a change makes none of it.
	if _, err := d.client.UpdateAccountProfile(ctx, 1, api.UpdateAccountProfileRequest{Name: ptrTo("Work"), Places: &api.UpdateProfilePlaces{Default: ptrTo("gke")}}); err == nil {
		t.Error("a rename with a refused default was saved")
	}
	if a, err := d.srv.store.AccountProfile(ctx, 1); err != nil || a.Name != "Default" {
		t.Errorf("a refused change renamed the profile to %q, %v", a.Name, err)
	}
	a, err := set(api.UpdateProfilePlaces{Allowed: &[]string{"gke"}})
	if err != nil || !a.Places.AllComputers || !slices.Equal(a.Places.Allowed, []string{"pool:gke"}) || a.Places.Default != "local" {
		t.Fatalf("allowing gke = %+v, %v", a.Places, err)
	}
	// The project's default stays; any allowed place can take one agent.
	p, err := d.client.Project(ctx, "hello-stack")
	if err != nil || p.Placement != "" || p.Places.Default != "local" || p.Places.OwnAllowed || p.Places.OwnDefault {
		t.Errorf("the project = %q %+v, %v", p.Placement, p.Places, err)
	}
	if got, err := d.srv.checkAgentPlacement(mustProject(t, d, "hello-stack"), "pool:gke"); err != nil || got != "pool:gke" {
		t.Errorf("one agent on an allowed pool = %q, %v", got, err)
	}

	// Its default is in use: neither disconnected nor made another pool.
	if _, err := set(api.UpdateProfilePlaces{Default: ptrTo("pool:gke")}); err != nil {
		t.Fatal(err)
	}
	if p, _ = d.client.Project(ctx, "hello-stack"); p.Placement != "pool:gke" {
		t.Errorf("the project didn't follow its profile's default: %q", p.Placement)
	}
	other := api.PoolConnectRequest{Hub: fakeHub(t, 200), Token: hubapi.PoolTokenPrefix + "x"}
	if err := d.client.DisconnectPool(ctx, "gke"); err == nil || !strings.Contains(err.Error(), "profiles Default") {
		t.Errorf("disconnecting a profile's default pool = %v", err)
	}
	if _, err := d.client.ConnectPool(ctx, "gke", other); err == nil || !strings.Contains(err.Error(), "still used") {
		t.Errorf("connecting another hub under a used name = %v", err)
	}
	// Only allowed, its name can go to another hub's pool, which no profile
	// then has.
	if _, err := set(api.UpdateProfilePlaces{Default: ptrTo("this computer")}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.ConnectPool(ctx, "gke", other); err != nil {
		t.Fatal(err)
	}
	if got, err := d.client.AccountProfiles(ctx); err != nil || len(got[0].Places.Allowed) != 0 {
		t.Errorf("another hub's pool under the old name is allowed: %+v, %v", got[0].Places, err)
	}
}

// A project overrides its profile's places through its settings, and follows
// them again.
func TestProjectPlaces(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, _ := placesDaemon(t)
	set := func(req api.UpdateProjectPlaces) (api.Project, error) {
		return d.client.UpdateProject(ctx, "hello-stack", api.UpdateProjectRequest{Places: &req})
	}
	p, err := set(api.UpdateProjectPlaces{AllComputers: ptrTo(false), Allowed: &[]string{"pool:gke"}, Default: ptrTo("pool:gke")})
	if err != nil || !p.Places.OwnAllowed || !p.Places.OwnDefault || p.Placement != "pool:gke" {
		t.Fatalf("own places = %+v, %v", p.Places, err)
	}
	if _, err := d.srv.checkAgentPlacement(mustProject(t, d, "hello-stack"), "local"); !errors.Is(err, state.ErrPlaceRefused) {
		t.Errorf("this computer, left out = %v", err)
	}
	places, err := d.client.Places(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, gke := placeOf(t, places, "pool:gke"); len(gke.Profiles) != 0 || !slices.Equal(gke.Projects, []api.PlaceProject{{Name: "hello-stack", Default: true}}) {
		t.Errorf("gke = %+v, want the project alone", gke)
	}
	if p, err = set(api.UpdateProjectPlaces{OwnAllowed: ptrTo(false), OwnDefault: ptrTo(false)}); err != nil || p.Places.OwnAllowed || p.Places.OwnDefault || p.Placement != "" || !p.Places.AllComputers {
		t.Errorf("following the profile again = %+v, %v", p.Places, err)
	}
}

// What a chat changes in the profiles applies at once, but for letting a pool
// in and deleting one, which wait for the user; and all of it is logged with
// the chat that did it.
func TestChatProfiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	out := &syncBuffer{}
	d, _ := placesDaemon(t, testConfig{log: out})
	if err := d.srv.serveLeadAPI(state.HomeProject); err != nil {
		t.Fatal(err)
	}
	type card struct {
		project string
		req     api.ChatPermission
	}
	var asked []card
	say := false
	var during func()
	d.srv.approve = func(_ context.Context, project string, req api.ChatPermission) (bool, error) {
		asked = append(asked, card{project, req})
		if during != nil {
			during()
		}
		return say, nil
	}
	lead, home := leadClient(t, d), api.NewClient(d.srv.leadSocketPath(state.HomeProject))

	work, err := lead.CreateAccountProfile(ctx, api.CreateAccountProfileRequest{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := home.UpdateAccountProfile(ctx, work.ID, api.UpdateAccountProfileRequest{Name: ptrTo("Client")}); err != nil {
		t.Fatal(err)
	}
	if err := home.AssignAccountProfile(ctx, work.ID, []string{"hello-stack"}); err != nil {
		t.Fatal(err)
	}
	if _, err := home.UpdateAccountProfile(ctx, work.ID, api.UpdateAccountProfileRequest{Places: &api.UpdateProfilePlaces{AllComputers: ptrTo(false), Allowed: &[]string{"local"}}}); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 0 {
		t.Fatalf("the user was asked about %+v", asked)
	}
	if p, _ := d.client.Project(ctx, "hello-stack"); p.AccountProfileName != "Client" || p.Places.AllComputers {
		t.Errorf("the project = %s %+v", p.AccountProfileName, p.Places)
	}

	pools := api.UpdateAccountProfileRequest{Name: ptrTo("Renamed"), Places: &api.UpdateProfilePlaces{Allowed: &[]string{"local", "gke"}}}
	profile := func() api.AccountProfile {
		t.Helper()
		all, err := d.client.AccountProfiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range all {
			if a.ID == work.ID {
				return a
			}
		}
		return api.AccountProfile{}
	}
	if _, err := lead.UpdateAccountProfile(ctx, work.ID, pools); err == nil || !strings.Contains(err.Error(), "the user refused") {
		t.Errorf("a pool the user refused = %v", err)
	}
	if a := profile(); a.Name != "Client" || !slices.Equal(a.Places.Allowed, []string{"local"}) {
		t.Errorf("a refused change was made: %+v", a)
	}
	if len(asked) != 1 || asked[0].project != "hello-stack" || asked[0].req.Approval != approvalProfile || asked[0].req.Title != "Allow the pool gke in the profile Client" || !strings.Contains(asked[0].req.Detail, "hello-stack") {
		t.Errorf("the card = %+v", asked)
	}
	// What the user approves is the profile the card showed.
	say = true
	during = func() {
		if _, err := d.client.UpdateAccountProfile(ctx, work.ID, api.UpdateAccountProfileRequest{Places: &api.UpdateProfilePlaces{AllComputers: ptrTo(true)}}); err != nil {
			t.Error(err)
		}
	}
	if _, err := lead.UpdateAccountProfile(ctx, work.ID, pools); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Errorf("a profile changed under the card = %v", err)
	}
	during = nil
	if a, err := lead.UpdateAccountProfile(ctx, work.ID, pools); err != nil || a.Name != "Renamed" || !slices.Contains(a.Places.Allowed, "pool:gke") {
		t.Errorf("an approved pool = %+v, %v", a, err)
	}
	// Once in, making it the default or saving the same list asks nothing;
	// copying the profile does.
	n := len(asked)
	if _, err := lead.UpdateAccountProfile(ctx, work.ID, api.UpdateAccountProfileRequest{Places: &api.UpdateProfilePlaces{Allowed: pools.Places.Allowed, Default: ptrTo("pool:gke")}}); err != nil || len(asked) != n {
		t.Errorf("a pool the profile has: asked %d more times, %v", len(asked)-n, err)
	}
	say = false
	if _, err := home.CreateAccountProfile(ctx, api.CreateAccountProfileRequest{Name: "Copy", From: work.ID}); err == nil || asked[len(asked)-1].project != state.HomeProject {
		t.Errorf("copying a profile with a pool = %v, asked %+v", err, asked[len(asked)-1])
	}
	// Every computer brings the pools of the account's hubs with it, so
	// allowing it asks too; without any, it doesn't.
	every := api.UpdateAccountProfileRequest{Places: &api.UpdateProfilePlaces{AllComputers: ptrTo(true)}}
	some := api.UpdateAccountProfileRequest{Places: &api.UpdateProfilePlaces{AllComputers: ptrTo(false)}}
	for _, of := range [][]string{nil, {"team"}} {
		if _, err := d.client.UpdateAccountProfile(ctx, work.ID, some); err != nil {
			t.Fatal(err)
		}
		d.srv.store.SetAccountPools(of)
		n := len(asked)
		_, err := lead.UpdateAccountProfile(ctx, work.ID, every)
		if of == nil && (err != nil || len(asked) != n) || of != nil && (err == nil || len(asked) != n+1 || asked[n].req.Title != "Allow the pool team in the profile Renamed") {
			t.Errorf("every computer, with the account's pools %v = %v, asked %+v", of, err, asked[n:])
		}
	}
	if err := home.DeleteAccountProfile(ctx, work.ID); err == nil || profile().ID == 0 {
		t.Errorf("a delete the user refused = %v", err)
	}
	say = true
	if err := home.DeleteAccountProfile(ctx, work.ID); err != nil || profile().ID != 0 {
		t.Errorf("an approved delete = %v", err)
	}
	if err := home.DeleteAccountProfile(ctx, 1); err == nil || !strings.Contains(err.Error(), "can't be removed") {
		t.Errorf("deleting the default profile = %v", err)
	}
	log := out.String()
	for _, want := range []string{"hello-stack's chat (session ", "made the profile Work", "the Home chat (session ", "moved hello-stack to the profile Client", "deleted the profile Renamed, with the user's approval"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log doesn't say %q", want)
		}
	}
}

// Another computer is a place too: one a profile leaves out takes no agent,
// and one that is the default takes those that name no place.
func TestPlacesOnAConnectComputer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := startConnectPair(t)
	repo := m.laptop.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", helloStackRepo)
	if _, err := m.laptop.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	set := func(req api.UpdateProfilePlaces) {
		t.Helper()
		if _, err := m.desk.client.UpdateAccountProfile(ctx, 1, api.UpdateAccountProfileRequest{Places: &req}); err != nil {
			t.Fatal(err)
		}
	}
	laptop := func() api.Place {
		t.Helper()
		places, err := m.desk.client.Places(ctx)
		if err != nil || len(places.Errors) != 0 {
			t.Fatalf("places = %+v, %v", places, err)
		}
		p, _ := placeOf(t, places, "machine:connect:mB")
		return p
	}
	// Not asked anything before desk has a session with it.
	if p := laptop(); p.State != api.PlaceOnline || p.Load != nil || p.Name != "Laptop" || len(p.Profiles) != 1 || len(m.desk.srv.connectPeers(ctx)) != 0 {
		t.Errorf("Laptop, never opened = %+v", p)
	}

	set(api.UpdateProfilePlaces{AllComputers: ptrTo(false), Allowed: &[]string{"local"}})
	task := api.CreateAgentRequest{Title: "Reminders", Task: "add it", Branch: "reminders"}
	if _, err := m.lead.OnMachine("Laptop").CreateProjectAgent(ctx, task); err == nil || !strings.Contains(err.Error(), "can't run on the computer Laptop") {
		t.Errorf("the lead creating on a computer left out = %v", err)
	}
	app := task
	app.Project, app.Machine = "hello-stack", "connect:mB"
	if _, err := m.desk.client.CreateAgent(ctx, app); err == nil || !strings.Contains(err.Error(), "can't run on the computer Laptop") {
		t.Errorf("the app creating on a computer left out = %v", err)
	}
	if _, err := m.lead.OnMachine("Laptop").ProjectFleet(ctx); err != nil {
		t.Errorf("agents already there can't be listed: %v", err)
	}

	// Each computer the other's default: laptop makes desk's agent itself.
	set(api.UpdateProfilePlaces{Allowed: &[]string{"local", "laptop"}, Default: ptrTo("Laptop")})
	if err := m.laptop.srv.store.SetAccountProfilePlaces(ctx, 1, state.PlacesChange{Default: ptrTo("machine:connect:mA")}); err != nil {
		t.Fatal(err)
	}
	job, err := m.lead.CreateProjectAgent(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if job.Machine != "connect:mB" || !strings.Contains(job.Notice, "the computer Laptop") {
		t.Errorf("the reply doesn't say where: %+v", job)
	}
	// The job answered is one here, for what follows it: ended, and saying so.
	if j, err := m.desk.client.Job(ctx, job.ID); err != nil || j.Status != api.JobSucceeded {
		t.Errorf("the job answered = %+v, %v", j, err)
	}
	waitFor(t, "laptop to make desk's agent", func() bool {
		o, err := m.laptop.srv.store.PeerAgent(ctx, "hello-stack", "agent-01")
		return err == nil && o.OriginID == "connect:mA"
	})
	// One that names the computer is that computer's job too, and says so.
	named := api.CreateAgentRequest{Project: "hello-stack", Machine: "connect:mB", Title: "Settings", Task: "add it"}
	if j, err := m.desk.client.CreateAgent(ctx, named); err != nil || j.Machine != "connect:mB" || j.Notice != "" {
		t.Errorf("the reply to a create that names Laptop = %+v, %v", j, err)
	} else if err := m.laptop.client.FollowJobLog(ctx, j.ID, io.Discard); err != nil {
		t.Error(err)
	}
	if p := laptop(); p.State != api.PlaceOnline || !p.CanOpen || p.Load == nil || p.Load.Running == 0 || !p.Profiles[0].Default {
		t.Errorf("Laptop = %+v, load %+v", p, p.Load)
	}
	m.off.Store(true)
	m.desk.srv.placeLoads.mu.Lock()
	m.desk.srv.placeLoads.byID = nil
	m.desk.srv.placeLoads.mu.Unlock()
	if p := laptop(); p.State != api.PlaceOffline || p.CanOpen || p.Error == "" || p.Load != nil {
		t.Errorf("Laptop, off = %+v", p)
	}
}

// With Connect out of reach after a restart, the account's computers are still
// the places a profile names, not gone ones, and nothing says they couldn't be
// listed: the list says how old it is (listConnectMachines).
func TestPlacesAfterARestartOffline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := startConnectPair(t)
	set := api.UpdateProfilePlaces{Allowed: &[]string{"local", "machine:connect:mA"}}
	if _, err := m.laptop.client.UpdateAccountProfile(ctx, 1, api.UpdateAccountProfileRequest{Places: &set}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.laptop.client.Places(ctx); err != nil {
		t.Fatal(err)
	}
	m.fl.other = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }
	m.laptop.restarted()
	places, err := m.laptop.client.Places(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := placeOf(t, places, "machine:connect:mA"); p.Name != "Desk" || p.State != api.PlaceOffline || p.CanOpen || len(places.Errors) != 0 {
		t.Errorf("Desk = %+v, errors %q", p, places.Errors)
	}
}

// The card for a pool is a real one, in the chat whose turn asked, a project's
// and the Home chat's alike: the tool call waits until the user answers it.
func TestChatProfilesWaitOnACardInTheirChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, _ := placesDaemon(t, testConfig{setup: func(s *Server) { s.chat.Launch = (&hangTool{}).launch }})
	leadReadyToChat(t, d, "hello-stack")
	for _, project := range []string{"hello-stack", state.HomeProject} {
		if err := d.srv.serveLeadAPI(project); err != nil {
			t.Fatal(err)
		}
		if _, err := d.srv.sessionLead(ctx, project, state.MigratedSession); err != nil {
			t.Fatal(err)
		}
		if _, err := d.client.SendChat(ctx, project, "Let a new profile use gke."); err != nil {
			t.Fatalf("%s: %v", project, err)
		}
		chat := api.NewClient(d.srv.leadSocketPath(project))
		a, err := chat.CreateAccountProfile(ctx, api.CreateAccountProfileRequest{Name: "For " + project})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := chat.UpdateAccountProfile(ctx, a.ID, api.UpdateAccountProfileRequest{Places: &api.UpdateProfilePlaces{Allowed: &[]string{"gke"}}})
			done <- err
		}()
		var card api.ChatItem
		waitFor(t, "the card in "+project+"'s chat", func() bool {
			select {
			case err := <-done:
				t.Fatalf("%s: the change didn't wait for the user: %v", project, err)
			default:
			}
			th, err := d.client.Chat(ctx, project)
			if err != nil {
				return false
			}
			i := slices.IndexFunc(th.Items, func(it api.ChatItem) bool { return it.Permission != nil })
			if i >= 0 {
				card = th.Items[i]
			}
			return i >= 0
		})
		if card.Permission.Approval != approvalProfile || card.Permission.Title != "Allow the pool gke in the profile For "+project {
			t.Errorf("%s: the card = %+v", project, card.Permission)
		}
		if _, err := d.client.AnswerChat(ctx, project, card.ID, api.ApproveOption); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Errorf("%s: an approved pool = %v", project, err)
		}
		if got, err := d.srv.store.AccountProfile(ctx, a.ID); err != nil || !got.Places.Allows("pool:gke") {
			t.Errorf("%s: the profile = %+v, %v", project, got.Places, err)
		}
	}
}

// Every way an agent is made goes through placeNew: one that names no place
// goes to its project's default when it can go that far, and else runs on this
// computer. The answer and the job's log say where, and why not the default.
func TestWhereEachCreateGoes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := startConnectPair(t)
	d := m.desk
	repo := m.laptop.fixtureRepo(t, "hello-stack")
	gitIn(t, repo, "remote", "add", "origin", helloStackRepo)
	if _, err := m.laptop.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	leadReadyToChat(t, d, "hello-stack")
	if err := d.srv.serveLeadAPI(state.HomeProject); err != nil {
		t.Fatal(err)
	}
	home := api.NewClient(d.srv.leadSocketPath(state.HomeProject))
	if _, err := d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: fakeHub(t, 200), Token: hubapi.PoolTokenPrefix + "x"}); err != nil {
		t.Fatal(err)
	}
	// Any issue is open, and free.
	githubTokenStub(t, d)
	rest := issuesStub(t).Config.Handler
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n, ok := strings.CutPrefix(r.URL.Path, "/repos/acme/hello-stack/issues/"); ok {
			if strings.HasSuffix(n, "/comments") {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"number":%s,"title":"Issue %s","state":"open"}`, n, n)
			return
		}
		rest.ServeHTTP(w, r)
	}))
	t.Cleanup(gh.Close)
	d.setGitHub(t, gh.URL)
	peer, _, err := d.srv.store.AddSharePeer(ctx, "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if peer, err = d.srv.store.SetSharePeer(ctx, peer.ID, true, nil, 64); err != nil {
		t.Fatal(err)
	}

	// What an agent can start from here: another agent, by its name, and a
	// branch nobody pushed.
	for _, branch := range []string{"agentbox/base-work", "unpushed"} {
		gitIn(t, mustProject(t, d, "hello-stack").Root, "branch", branch)
	}
	if err := d.srv.store.AddAgent(ctx, state.Agent{Project: "hello-stack", Name: "base-agent", Instance: "base", AI: "claude", Status: state.AgentReady, CreatedAt: time.Now(), Branch: "agentbox/base-work"}); err != nil {
		t.Fatal(err)
	}
	accounts, err := (credentials.Store{Dir: d.paths.Credentials()}).ClaudeAccounts()
	if err != nil || len(accounts) == 0 {
		t.Fatalf("Claude Code accounts = %v, %v", accounts, err)
	}

	n := 0
	next := func(what string) string { n++; return fmt.Sprintf("%s %d", what, n) }
	req := func() api.CreateAgentRequest {
		return api.CreateAgentRequest{Project: "hello-stack", Title: next("Agent"), Task: "do it", AI: "claude"}
	}
	past := func(placement string) string {
		t.Helper()
		a := state.Agent{Project: "hello-stack", Name: fmt.Sprintf("past-%d", n), Instance: next("i"), AI: "claude", Status: state.AgentReady, CreatedAt: time.Now(), Placement: placement}
		if err := d.srv.store.AddAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
		if err := d.srv.store.ArchiveAgent(ctx, a, "a task", state.ArchivedPR{}, time.Now()); err != nil {
			t.Fatal(err)
		}
		return a.Ref()
	}
	// handled runs a create as the daemon's own handler answers it, with ctx
	// saying who asks.
	handled := func(ctx context.Context, req api.CreateAgentRequest, byLead bool) (api.Job, error) {
		w := httptest.NewRecorder()
		if err := d.srv.createAgentFrom(w, httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/agents", nil), req, byLead); err != nil {
			return api.Job{}, err
		}
		var j api.Job
		return j, json.Unmarshal(w.Body.Bytes(), &j)
	}
	origin := func(id string) (api.Job, error) {
		r := req()
		r.OriginID, r.OriginName, r.OriginProject = id, "Other", "hello-stack"
		return d.srv.createAgentJob(ctx, r, true)
	}
	fanOut := func(run func(context.Context, api.FanOutRequest) (api.FanOutResult, error)) (api.Job, error) {
		out, err := run(ctx, api.FanOutRequest{Project: "hello-stack", Title: next("Group"), Task: "do it", Variants: []api.FanOutVariant{{AI: "claude"}, {AI: "claude"}}})
		if err != nil {
			return api.Job{}, err
		}
		j := out.Jobs[0]
		j.Notice = strings.Join(out.Notices, " ")
		return j, nil
	}

	const here, laptop, pool = "this computer", "the computer Laptop", "the pool gke"
	// How far each may go, or for a past agent, where it ran.
	paths := []struct {
		name string
		far  reach
		at   string // always there, whatever the default
		make func() (api.Job, error)
	}{
		{"the app, the command line and a phone", reachAll, "", func() (api.Job, error) { return d.client.CreateAgent(ctx, req()) }},
		{"a project's chat", reachAll, "", func() (api.Job, error) { return m.lead.CreateProjectAgent(ctx, req()) }},
		{"the Home chat", reachAll, "", func() (api.Job, error) { return home.CreateAgent(ctx, req()) }},
		{"a chat stacking one on an agent", reachPools, "", func() (api.Job, error) {
			r := req()
			r.From = "base-agent"
			return m.lead.CreateProjectAgent(ctx, r)
		}},
		{"the app starting from a branch here", reachPools, "", func() (api.Job, error) {
			r := req()
			r.From = "unpushed"
			return d.client.CreateAgent(ctx, r)
		}},
		{"the app naming an account", reachPools, "", func() (api.Job, error) {
			r := req()
			r.ClaudeAccount = accounts[0].Name
			return d.client.CreateAgent(ctx, r)
		}},
		{"an issue handed over", reachPools, "", func() (api.Job, error) {
			n++
			return d.client.CreateAgent(ctx, api.CreateAgentRequest{Project: "hello-stack", Issue: 100 + n, AI: "claude"})
		}},
		{"an issue picked up", reachPools, "", func() (api.Job, error) {
			n++
			return d.srv.issueAgentJob(ctx, api.CreateAgentRequest{Project: "hello-stack", Issue: 100 + n, AI: "claude"}, false, true)
		}},
		{"a todo", reachPools, "", func() (api.Job, error) {
			todo, err := d.client.AddTodo(ctx, "hello-stack", next("Todo"))
			if err != nil {
				return api.Job{}, err
			}
			out, err := d.client.StartTodo(ctx, "hello-stack", todo.ID, api.TodoStartRequest{AI: "claude"})
			return out.Job, err
		}},
		{"a todo the quota planner starts", reachPools, "", func() (api.Job, error) {
			todo, err := d.client.AddTodo(ctx, "hello-stack", next("Todo"))
			if err != nil {
				return api.Job{}, err
			}
			if _, err := d.client.UpdateTodo(ctx, "hello-stack", todo.ID, api.TodoRequest{Spare: new(true)}); err != nil {
				return api.Job{}, err
			}
			marked, err := d.srv.store.TodoByID(ctx, "hello-stack", todo.ID)
			if err != nil {
				return api.Job{}, err
			}
			_, job, err := d.srv.handTodo(ctx, marked, api.CreateAgentRequest{AI: "claude"}, false, true, time.Now())
			return job, err
		}},
		{"a schedule", reachPools, "", func() (api.Job, error) {
			var run state.ScheduleRun
			if err := d.srv.scheduleToAgent(ctx, state.Schedule{Project: "hello-stack", Title: next("Schedule"), Task: "do it"}, &run); err != nil {
				return api.Job{}, err
			}
			return d.client.Job(ctx, run.Job)
		}},
		{"the app's compare group", reachPools, "", func() (api.Job, error) { return fanOut(d.client.FanOut) }},
		{"a chat's compare group", reachPools, "", func() (api.Job, error) { return fanOut(m.lead.ProjectFanOut) }},
		{"another computer's chat", reachPools, "", func() (api.Job, error) { return origin("connect:mC") }},
		{"a paired AgentBox's chat, on its user's computer", reachHere, "", func() (api.Job, error) { return origin("share:remote") }},
		{"a share peer", reachHere, "", func() (api.Job, error) { return handled(context.WithValue(ctx, sharePeerKey{}, peer), req(), false) }},
		{"a chat a share peer wrote in", reachHere, "", func() (api.Job, error) {
			lead := state.Agent{Project: "hello-stack", Name: state.LeadSessionName(state.MigratedSession), Role: state.RoleLead}
			undo := d.srv.heardInChat(context.WithValue(ctx, sharePeerKey{}, peer), lead)
			defer undo()
			return m.lead.CreateProjectAgent(ctx, req())
		}},
		{"create --catch-up", reachHere, "", func() (api.Job, error) {
			r := req()
			r.CatchUp = true
			return d.client.CreateAgent(ctx, r)
		}},
		{"a new base", reachHere, here, func() (api.Job, error) {
			r := req()
			r.Placement = "local"
			return d.client.CreateAgent(ctx, r)
		}},
		{"continuing a past agent that ran here", reachPools, here, func() (api.Job, error) {
			return d.client.ContinueArchived(ctx, past(""), api.ContinueArchivedRequest{Message: "go on"})
		}},
		{"continuing one that ran on a pool", reachPools, pool, func() (api.Job, error) {
			return d.client.ContinueArchived(ctx, past("pool:gke"), api.ContinueArchivedRequest{Message: "go on"})
		}},
		{"continuing one whose pool isn't allowed", reachPools, here, func() (api.Job, error) {
			return d.client.ContinueArchived(ctx, past("pool:old"), api.ContinueArchivedRequest{Message: "go on"})
		}},
		{"restoring a past agent", reachHere, here, func() (api.Job, error) { return d.client.RestoreArchived(ctx, past("pool:gke")) }},
	}
	places := func(all bool, allowed []string, def string) {
		t.Helper()
		if err := d.srv.store.SetAccountProfilePlaces(ctx, 1, state.PlacesChange{AllComputers: &all, Allowed: &allowed, Default: &def}); err != nil {
			t.Fatal(err)
		}
	}
	for _, def := range []struct {
		name, id, called string
		off              bool
	}{
		{"this computer", "local", here, false},
		{"another computer", "machine:connect:mB", laptop, false},
		{"a hub's pool", "pool:gke", pool, false},
		{"a computer that is off", "machine:connect:mB", laptop, true},
	} {
		m.off.Store(def.off)
		places(true, []string{"pool:gke"}, def.id)
		for _, path := range paths {
			want := path.at
			if want == "" {
				want = here
				if def.called == pool && path.far >= reachPools || def.called == laptop && path.far == reachAll && !def.off {
					want = def.called
				}
			}
			j, err := path.make()
			if err != nil {
				t.Errorf("default %s, %s: %v", def.name, path.name, err)
				continue
			}
			line := placedIn(t, d, j.ID)
			if !strings.HasPrefix(line, "It runs on "+want) {
				t.Errorf("default %s, %s: its job's log says %q, want %s", def.name, path.name, line, want)
			}
			if (j.Machine != "") != (want == laptop) {
				t.Errorf("default %s, %s: machine %q, want %s", def.name, path.name, j.Machine, want)
			}
			fell := path.at == "" && want == here && def.called != here
			// A schedule's card shows its job; another computer's chat chose
			// this one.
			told := path.name != "a schedule" && !strings.HasPrefix(path.name, "another computer's") && !strings.HasPrefix(path.name, "a paired AgentBox's")
			if fell && (!strings.Contains(line, "not on "+def.called) || told && !strings.Contains(j.Notice, "not on "+def.called)) {
				t.Errorf("default %s, %s: %q, log %q; want both to say why it isn't on %s", def.name, path.name, j.Notice, line, def.called)
			}
			if def.called == laptop && strings.HasPrefix(path.name, "a chat stacking") && !strings.Contains(j.Notice, "it starts from base-agent") {
				t.Errorf("default %s, %s: %q doesn't say why", def.name, path.name, j.Notice)
			}
			if def.off && path.far == reachAll && !strings.Contains(j.Notice, "Laptop is off") {
				t.Errorf("default %s, %s: %q doesn't say Laptop is off", def.name, path.name, j.Notice)
			}
		}
	}

	// With this computer left out, what can't go to the default is refused,
	// and never goes to a pool instead.
	places(false, []string{"machine:connect:mB", "pool:gke"}, "machine:connect:mB")
	for _, path := range paths {
		if path.at == pool {
			continue
		}
		if j, err := path.make(); err == nil || !strings.Contains(err.Error(), "can't run on this computer") {
			t.Errorf("nowhere left, %s = %+v, %v; want refused", path.name, j, err)
		}
	}
}

// placedIn is the line of a job's log that says where its agent is made.
func placedIn(t *testing.T, d testDaemon, id string) string {
	t.Helper()
	var line string
	waitFor(t, "job "+id+" to say where", func() bool {
		log, err := d.client.JobLog(context.Background(), id)
		if err != nil {
			return false
		}
		for _, l := range strings.Split(log, "\n") {
			if strings.HasPrefix(l, "It runs on ") {
				line = l
				return true
			}
		}
		return false
	})
	return line
}
