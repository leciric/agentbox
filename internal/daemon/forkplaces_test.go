package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// An agent for a stranger's pull request runs on this computer, whatever the
// project's default place is, and whoever asked is told so. Where this
// computer isn't allowed it is refused before a job starts, saying which
// fork's pull request that is about.
func TestAForksAgentRunsHereOrIsRefused(t *testing.T) {
	t.Parallel()
	ft := newForkTest(t)
	ctx := context.Background()
	s := ft.d.srv
	if _, err := ft.d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: fakeHub(t, 200), Token: hubapi.PoolTokenPrefix + "x"}); err != nil {
		t.Fatal(err)
	}
	places := func(def string, allowed ...string) {
		t.Helper()
		no := false
		if err := s.store.SetProjectPlaces(ctx, "hello-stack", state.ProjectPlacesChange{PlacesChange: state.PlacesChange{AllComputers: &no, Allowed: &allowed, Default: &def}}); err != nil {
			t.Fatal(err)
		}
	}
	create := func(req api.CreateAgentRequest) (api.Job, error) {
		req.Project, req.AI = "hello-stack", "none"
		w := httptest.NewRecorder()
		if err := s.createAgentFrom(w, httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/agents", nil), req, true); err != nil {
			return api.Job{}, err
		}
		var j api.Job
		return j, json.Unmarshal(w.Body.Bytes(), &j)
	}
	testutil.Git(t, ft.root, "branch", "their-branch", ft.fetched(t))
	asks := map[string]api.CreateAgentRequest{
		"by number":            {Title: "Review", Task: "Review it", Pull: 12},
		"in the task":          {Title: "Review", Task: "Have a look at #12"},
		"in the goal":          {Title: "Review", Goal: &api.GoalSpec{Objective: "PR 12 is reviewed"}},
		"from its branch":      {Title: "Carry on", Task: "Finish it", From: "their-branch"},
		"naming a pool itself": {Title: "Review", Task: "Review it", Pull: 12, Placement: "pool:gke"},
	}
	// The other computer isn't there to answer: one asked for anything would
	// say so in the notice.
	for _, def := range []string{"pool:gke", "machine:other"} {
		places(def, state.PlaceLocal, "pool:gke", "machine:other")
		for name, req := range asks {
			if def == "machine:other" && (name == "in the task" || name == "naming a pool itself") {
				continue // the fixture has nine machines
			}
			j, err := create(req)
			a := ft.made(t, j, err)
			if a.Untrusted == nil || a.Untrusted.Number != 12 || (a.Placement != "" && a.Placement != state.PlaceLocal) {
				t.Errorf("%s, by default on %s: Untrusted %+v, on %q", name, def, a.Untrusted, a.Placement)
			}
			if !strings.Contains(j.Notice, "It runs on this computer, as every agent for a fork") || strings.Contains(j.Notice, "gke") || strings.Contains(j.Notice, "other,") {
				t.Errorf("%s, by default on %s: whoever asked was told %q", name, def, j.Notice)
			}
		}
	}
	for _, def := range []string{"pool:gke", "machine:other"} {
		places(def, "pool:gke", "machine:other")
		for name, req := range asks {
			if _, err := create(req); err == nil || !strings.Contains(err.Error(), "pull request #12, from a fork (mallory/hello-stack") || !strings.Contains(err.Error(), "can only run on this computer") {
				t.Errorf("%s, with this computer not allowed: %v, want it refused, naming the fork", name, err)
			}
		}
	}
}

// Nor is it sent to a computer that somebody names, alone or in a group.
func TestAForksAgentIsNotSentToAnotherComputer(t *testing.T) {
	t.Parallel()
	ft := newForkTest(t)
	for body, refused := range map[string]bool{
		`{"title":"Review","pull":12}`:                                   true,
		`{"title":"Review","task":"Have a look at #12"}`:                 true,
		`{"title":"Review","task":"PR 12","variants":[{"ai":"claude"}]}`: true,
		`{"title":"Review","goal":{"objective":"#12 is reviewed"}}`:      true,
		`{"title":"Review","task":"Have a look at #13"}`:                 false,
		`{"title":"Reminders","task":"Add a page"}`:                      false,
	} {
		r := httptest.NewRequest(http.MethodPost, "/v1/project/agents", strings.NewReader(body))
		err := ft.d.srv.checkSentCreate(r, "hello-stack", "connect:mB", "Laptop")
		if (err != nil) != refused || (refused && (!strings.Contains(err.Error(), "pull request #12, from a fork") || !strings.Contains(err.Error(), "not on Laptop"))) {
			t.Errorf("%s: %v, want it refused: %v", body, err, refused)
		}
		if left, _ := io.ReadAll(r.Body); string(left) != body {
			t.Errorf("%s: the computer it goes to would get %q", body, left)
		}
	}
}
