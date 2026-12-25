package daemon

import (
	"context"
	"testing"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Where an agent for a stranger's pull request (#1199) goes in a project whose
// default place is a pool (#1192).
func TestAForksAgentInAProjectOnAPool(t *testing.T) {
	t.Parallel()
	ft := newForkTest(t)
	ctx := context.Background()
	s := ft.d.srv
	if _, err := ft.d.client.ConnectPool(ctx, "gke", api.PoolConnectRequest{Hub: fakeHub(t, 200), Token: hubapi.PoolTokenPrefix + "x"}); err != nil {
		t.Fatal(err)
	}
	both, def := []string{state.PlaceLocal, "pool:gke"}, "pool:gke"
	if err := s.store.SetProjectPlaces(ctx, "hello-stack", state.ProjectPlacesChange{PlacesChange: state.PlacesChange{Allowed: &both, Default: &def}}); err != nil {
		t.Fatal(err)
	}
	req := api.CreateAgentRequest{Project: "hello-stack", AI: "none", Title: "Review", Task: "Review it", Pull: 12}
	j, err := ft.lead.CreateProjectAgent(ctx, req)
	a := ft.made(t, j, err)
	if a.Untrusted == nil || a.Placement != "" && a.Placement != state.PlaceLocal {
		t.Errorf("Untrusted %+v, placed on %q", a.Untrusted, a.Placement)
	}
	t.Logf("NOTICE pool default: %q", j.Notice)
	t.Logf("REACH of a create for a fork's pull request: all=%v", s.reachFor(ctx, req, true, true) == reachAll)

	no := false
	only := []string{"pool:gke"}
	if err := s.store.SetProjectPlaces(ctx, "hello-stack", state.ProjectPlacesChange{PlacesChange: state.PlacesChange{AllComputers: &no, Allowed: &only, Default: &def}}); err != nil {
		t.Fatal(err)
	}
	j, err = ft.lead.CreateProjectAgent(ctx, req)
	if err != nil {
		t.Logf("REFUSED before the job: %v", err)
		return
	}
	waitFor(t, "the job", func() bool { j, err = ft.d.client.Job(ctx, j.ID); return err == nil && j.Done() })
	t.Logf("POOL ONLY: accepted with %q, then %s: %s", j.Notice, j.Status, j.Error)
}
