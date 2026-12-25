package state

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Every profile keeps every computer. A pool goes to the profiles whose
// projects use it now, never to one whose project only was let onto it once,
// and a project placed on one stays placed there.
func TestPlacesMigration(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	at := slices.IndexFunc(migrations, func(q string) bool {
		return strings.HasPrefix(q, "ALTER TABLE account_profiles ADD COLUMN all_computers")
	})
	if at < 0 {
		t.Fatal("no migration adds places to profiles")
	}
	run := func(qs ...string) {
		t.Helper()
		for _, q := range qs {
			if _, err := db.ExecContext(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	run(migrations[:at]...)
	run(`INSERT INTO account_profiles (id, name) VALUES (2, 'Work'), (3, 'Client')`,
		`INSERT INTO projects (name, root, created_at, placement, account_profile) VALUES
			('app', '/a', 0, 'pool:aks', 2), ('web', '/w', 0, '', 2), ('cli', '/c', 0, '', 1), ('shop', '/s', 0, '', 3)`,
		`INSERT INTO pool_projects (pool, project) VALUES ('aks', 'app'), ('gke', 'web'), ('aks', 'shop')`,
		`INSERT INTO agents (project, name, instance, ai, autonomous, branch, base_ref, base_commit, worktree, status, created_at, placement)
			VALUES ('web', 'agent-01', 'i1', 'claude', 0, 'b1', 'main', 'c', '/w1', 'ready', 0, 'pool:gke'),
			       ('cli', 'agent-02', 'i2', 'claude', 0, 'b2', 'main', 'c', '/w2', 'ready', 0, '')`)
	run(migrations[at:]...)

	st := &Store{db: db}
	profiles, err := st.AccountProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"Default": nil, "Work": {"pool:aks", "pool:gke"}, "Client": nil}
	for _, a := range profiles {
		if !a.Places.AllComputers || a.Places.Default != PlaceLocal || !slices.Equal(a.Places.Allowed, want[a.Name]) {
			t.Errorf("%s's places = %+v, want every computer and %v, on this one by default", a.Name, a.Places, want[a.Name])
		}
	}
	for name, want := range map[string]string{"app": "pool:aks", "web": "local", "cli": "local", "shop": "local"} {
		p, err := st.Project(ctx, name)
		if err != nil || p.Places.Default != want || p.PlaceProblem() != "" || p.OwnPlaces {
			t.Errorf("%s: default %q, own %v, problem %q, %v; want default %q from its profile's places", name, p.Places.Default, p.OwnPlaces, p.PlaceProblem(), err, want)
		}
	}
	got, err := st.PoolProjects(ctx)
	if want := map[string][]string{"aks": {"app", "web"}, "gke": {"app", "web"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("pool projects after the migration = %v, %v; want %v", got, err, want)
	}
}

func placesTest(t *testing.T) (*Store, AccountProfile) {
	t.Helper()
	ctx := context.Background()
	st := openRemoveTest(t)
	work, err := st.AddAccountProfile(ctx, "Work", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "api"} {
		if err := st.AddProject(ctx, Project{Name: name, Root: "/src/" + name, CreatedAt: time.Now(), AccountProfile: work.ID}); err != nil {
			t.Fatal(err)
		}
	}
	return st, work
}

func ptr[T any](v T) *T { return &v }

// A project follows its profile's places, and overrides which are allowed and
// its default apart from each other.
func TestProjectPlacesFollowTheProfile(t *testing.T) {
	ctx := context.Background()
	st, work := placesTest(t)
	project := func() Project {
		t.Helper()
		p, err := st.Project(ctx, "web")
		if err != nil {
			t.Fatal(err)
		}
		all, err := st.Projects(ctx)
		if i := slices.IndexFunc(all, func(q Project) bool { return q.Name == "web" }); err != nil || !reflect.DeepEqual(all[i].Places, p.Places) || all[i].Placement != p.Placement {
			t.Fatalf("Projects and Project disagree: %+v, %+v, %v", all[i].Places, p.Places, err)
		}
		return p
	}
	p := project()
	if !p.Places.Allows("local") || !p.Places.Allows("machine:connect:new") || p.Places.Allows("pool:eu") {
		t.Fatalf("a new profile allows %+v, want every computer and no pool", p.Places)
	}
	if err := p.CheckPlace("pool:eu", ""); !errors.Is(err, ErrPlaceRefused) || !strings.Contains(err.Error(), "its profile Work") {
		t.Errorf("CheckPlace = %v, want a refusal naming the profile", err)
	}

	if err := st.SetAccountProfilePlaces(ctx, work.ID, PlacesChange{Default: ptr("pool:eu")}); err == nil {
		t.Error("a default the profile doesn't allow was taken")
	}
	if err := st.SetAccountProfilePlaces(ctx, work.ID, PlacesChange{AllComputers: ptr(false), Allowed: &[]string{}}); err == nil {
		t.Error("a profile with nowhere to run was taken")
	}
	if err := st.SetAccountProfilePlaces(ctx, work.ID, PlacesChange{Allowed: &[]string{"pool:eu", "local,pool:x"}}); err == nil {
		t.Error("a place that isn't one was taken")
	}
	if err := st.SetAccountProfilePlaces(ctx, work.ID, PlacesChange{AllComputers: ptr(false), Allowed: &[]string{"pool:us", "pool:eu", "local", "pool:eu"}, Default: ptr("pool:eu")}); err != nil {
		t.Fatal(err)
	}
	if p = project(); p.Placement != "pool:eu" || !slices.Equal(p.Places.Allowed, []string{"local", "pool:eu", "pool:us"}) || p.Places.Allows("machine:connect:new") {
		t.Fatalf("the project didn't follow its profile: %q %+v", p.Placement, p.Places)
	}

	// Its own default leaves the list the profile's.
	if err := st.SetProjectPlaces(ctx, "web", ProjectPlacesChange{PlacesChange: PlacesChange{Default: ptr("pool:us")}}); err != nil {
		t.Fatal(err)
	}
	if p = project(); p.Placement != "pool:us" || !p.OwnDefaultPlace || p.OwnPlaces {
		t.Fatalf("own default: %+v", p)
	}
	// The profile taking that place away leaves the default refused, not
	// sent elsewhere.
	if err := st.SetAccountProfilePlaces(ctx, work.ID, PlacesChange{Allowed: &[]string{"local", "pool:eu"}}); err != nil {
		t.Fatal(err)
	}
	if p = project(); p.Places.Default != "pool:us" || p.PlaceProblem() == "" {
		t.Fatalf("a default its profile took away: %+v, problem %q", p.Places, p.PlaceProblem())
	}
	if err := st.SetProjectPlaces(ctx, "web", ProjectPlacesChange{OwnDefault: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if p = project(); p.Placement != "pool:eu" || p.OwnDefaultPlace || p.PlaceProblem() != "" {
		t.Fatalf("following the profile again: %+v", p.Places)
	}

	// Its own list stops following, and starts again.
	if err := st.SetProjectPlaces(ctx, "web", ProjectPlacesChange{PlacesChange: PlacesChange{Allowed: &[]string{"local"}}}); err == nil {
		t.Error("a list that leaves the default out was taken")
	}
	if err := st.SetProjectPlaces(ctx, "web", ProjectPlacesChange{PlacesChange: PlacesChange{Allowed: &[]string{"local"}, Default: ptr("local")}}); err != nil {
		t.Fatal(err)
	}
	if p = project(); p.Places.Allows("pool:eu") || !p.OwnPlaces || p.Placement != "" {
		t.Fatalf("own places: %+v", p.Places)
	}
	if err := p.CheckPlace("pool:eu", ""); err == nil || strings.Contains(err.Error(), "profile") {
		t.Errorf("CheckPlace = %v, want it to say the project's own list", err)
	}
	if err := st.SetProjectPlaces(ctx, "web", ProjectPlacesChange{OwnPlaces: ptr(false), OwnDefault: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if p = project(); p.OwnPlaces || p.OwnDefaultPlace || p.Placement != "pool:eu" {
		t.Fatalf("following the profile again: %+v", p)
	}

	// A copy takes the places along.
	dup, err := st.AddAccountProfile(ctx, "Copy", work.ID)
	if err != nil || !reflect.DeepEqual(dup.Places, Places{Allowed: []string{"local", "pool:eu"}, Default: "pool:eu"}) {
		t.Errorf("a copied profile's places = %+v, %v", dup.Places, err)
	}
}

// The endpoints that chose a pool's projects one by one act on each project's
// own places, and leave its profile's alone.
func TestPoolProjectsAreProjectPlaces(t *testing.T) {
	ctx := context.Background()
	st, work := placesTest(t)
	if err := st.SetPoolProjects(ctx, "aks", []string{"web", "api", "web"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.PoolProjects(ctx); !slices.Equal(got["aks"], []string{"api", "web"}) {
		t.Errorf("after SetPoolProjects: %v", got)
	}
	if err := st.DisallowPoolProject(ctx, "aks", "api"); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.PoolProjects(ctx); !slices.Equal(got["aks"], []string{"web"}) {
		t.Errorf("after DisallowPoolProject: %v", got)
	}
	if a, _ := st.AccountProfile(ctx, work.ID); len(a.Places.Allowed) != 0 {
		t.Errorf("the profile got %v", a.Places.Allowed)
	}
	if ok, err := st.PoolAllows(ctx, "aks", "nope"); ok || err != nil {
		t.Errorf("PoolAllows(unknown) = %v, %v", ok, err)
	}
}

// A place that goes is out of every list, and the default that was it is
// refused.
func TestForgetPlace(t *testing.T) {
	ctx := context.Background()
	st, work := placesTest(t)
	if err := st.SetAccountProfilePlaces(ctx, work.ID, PlacesChange{Allowed: &[]string{"pool:a", "pool:ab", "pool:b"}, Default: ptr("pool:a")}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectPlacement(ctx, "api", "pool:c"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"pool:a", "pool:c", "pool:nope"} {
		if err := st.ForgetPlace(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	web, _ := st.Project(ctx, "web")
	api, _ := st.Project(ctx, "api")
	if !slices.Equal(web.Places.Allowed, []string{"pool:ab", "pool:b"}) || web.PlaceProblem() == "" {
		t.Errorf("web: %+v, problem %q", web.Places, web.PlaceProblem())
	}
	if !slices.Equal(api.Places.Allowed, []string{"pool:ab", "pool:b"}) {
		t.Errorf("api: %+v", api.Places)
	}
	if api.PlaceProblem() == "" {
		t.Error("a default that was forgotten isn't refused")
	}
}
