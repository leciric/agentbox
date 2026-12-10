package state

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A project's and an agent's placement, and the placement an agent holds on
// a hub, round trip through the store; both default to this machine.
func TestPlacementIsStored(t *testing.T) {
	ctx := context.Background()
	st := openRemoveTest(t)
	if err := st.AddProject(ctx, Project{Name: "pawly", Root: "/src/pawly", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	p, err := st.Project(ctx, "pawly")
	if err != nil || p.Placement != "" {
		t.Fatalf("a new project's placement = %q, %v", p.Placement, err)
	}
	if err := st.SetProjectPlacement(ctx, "pawly", "pool:gke"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectPlacement(ctx, "nope", "pool:gke"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetProjectPlacement(unknown) = %v", err)
	}
	if p, _ = st.Project(ctx, "pawly"); p.Placement != "pool:gke" {
		t.Errorf("project placement = %q", p.Placement)
	}
	if ps, _ := st.Projects(ctx); len(ps) != 1 || ps[0].Placement != "pool:gke" {
		t.Errorf("Projects() = %+v", ps)
	}

	a := Agent{Project: "pawly", Name: "agent-01", Instance: "i1", Status: AgentCreating, CreatedAt: time.Now(), Placement: "pool:gke"}
	if err := st.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentPoolPlacement(ctx, "pawly", "agent-01", "plc_123"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentPoolPlacement(ctx, "pawly", "agent-09", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetAgentPoolPlacement(unknown) = %v", err)
	}
	got, err := st.Agent(ctx, "pawly", "agent-01")
	if err != nil || got.Placement != "pool:gke" || got.PoolPlacement != "plc_123" {
		t.Errorf("agent = %q, %q, %v", got.Placement, got.PoolPlacement, err)
	}
}

// Choosing a pool as a project's placement lets the project onto it; moving
// off it leaves that access, since the project's agents there must still
// start again.
func TestSetProjectPlacementGrantsThePool(t *testing.T) {
	ctx := context.Background()
	st := openRemoveTest(t)
	if err := st.AddProject(ctx, Project{Name: "pawly", Root: "/src/pawly", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.PoolAllows(ctx, "gke", "pawly"); ok {
		t.Fatal("a pool allowed a project before it was chosen")
	}
	if err := st.SetProjectPlacement(ctx, "pawly", "pool:gke"); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.PoolAllows(ctx, "gke", "pawly"); !ok || err != nil {
		t.Errorf("choosing pool:gke didn't allow it: %v, %v", ok, err)
	}
	if err := st.SetProjectPlacement(ctx, "pawly", ""); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.PoolAllows(ctx, "gke", "pawly"); !ok {
		t.Error("moving the project off the pool took its access away")
	}
	if err := st.SetProjectPlacement(ctx, "nope", "pool:aks"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetProjectPlacement(unknown) = %v", err)
	}
	if ok, _ := st.PoolAllows(ctx, "aks", "nope"); ok {
		t.Error("an unknown project's placement was granted")
	}
}
