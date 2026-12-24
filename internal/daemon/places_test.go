package daemon

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"agentbox/hubapi"
	"agentbox/internal/api"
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
	a, err := set(api.UpdateProfilePlaces{Allowed: &[]string{"gke"}})
	if err != nil || !a.Places.AllComputers || !slices.Equal(a.Places.Allowed, []string{"pool:gke"}) || a.Places.Default != "local" {
		t.Fatalf("allowing gke = %+v, %v", a.Places, err)
	}
	// The project's default stays; any allowed place can take one agent.
	p, err := d.client.Project(ctx, "hello-stack")
	if err != nil || p.Placement != "" || p.Places.Default != "local" || p.Places.OwnAllowed || p.Places.OwnDefault {
		t.Errorf("the project = %q %+v, %v", p.Placement, p.Places, err)
	}
	if got, err := d.srv.checkAgentPlacement(mustProject(t, d, "hello-stack"), "pool:gke", false); err != nil || got != "pool:gke" {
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
	if _, err := d.srv.checkAgentPlacement(mustProject(t, d, "hello-stack"), "local", false); !errors.Is(err, state.ErrPlaceRefused) {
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
	if err := m.laptop.client.FollowJobLog(ctx, job.ID, io.Discard); err != nil {
		t.Fatal(err)
	}
	if o, err := m.laptop.srv.store.PeerAgent(ctx, "hello-stack", "agent-01"); err != nil || o.OriginID != "connect:mA" {
		t.Errorf("laptop's record of who made agent-01 = %+v, %v", o, err)
	}
	// What must run here says so instead of running here anyway.
	if _, err := m.lead.ProjectFanOut(ctx, api.FanOutRequest{Title: "x", Task: "y", Variants: []api.FanOutVariant{{}, {}}}); err == nil || !strings.Contains(err.Error(), "another computer by default") {
		t.Errorf("a group on another computer = %v", err)
	}
	for what, req := range map[string]api.CreateAgentRequest{"an issue": {Project: "hello-stack", Issue: 7}, "a base's refresh": {Project: "hello-stack", CatchUp: true}} {
		if s := req; m.desk.srv.goesToDefaultMachine(ctx, &s) || s.Machine != "" {
			t.Errorf("%s goes to another computer", what)
		}
	}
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
