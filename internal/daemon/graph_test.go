package daemon

import (
	"context"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// TestGraphJoinsProjectsAndAgents builds two projects with a stack, a
// session's agents, a fan-out, an agent on another machine and messages
// between their leads, and checks GET /v1/graph returns each as a node or an
// edge, past agents only when asked.
func TestGraphJoinsProjectsAndAgents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{})
	st := d.srv.store
	now := time.Now()
	for _, p := range []state.Project{
		{Name: "shop", DisplayName: "Shop", Root: t.TempDir(), CreatedAt: now},
		{Name: "api", Root: t.TempDir(), CreatedAt: now, Placement: "pool:spot"},
	} {
		if err := st.AddProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	session, err := st.AddLeadSession(ctx, "shop", "Checkout", now)
	if err != nil {
		t.Fatal(err)
	}
	add := func(a state.Agent) state.Agent {
		t.Helper()
		a.AI, a.Status, a.CreatedAt, a.Worktree = "none", state.AgentReady, now, t.TempDir()
		a.Instance = "ab-" + a.Project + "-" + a.Name
		if err := st.AddAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	add(state.Agent{Project: "shop", Name: "a1", Title: "Cart", Branch: "agentbox/cart", BaseRef: "main", CreatedBySession: session.ID})
	add(state.Agent{Project: "shop", Name: "a2", Title: "Cart totals", Branch: "agentbox/cart-totals", BaseRef: "agentbox/cart", CreatedBySession: session.ID})
	add(state.Agent{Project: "api", Name: "b1", Branch: "agentbox/b1", BaseRef: "main", Placement: "pool:spot"})
	add(state.Agent{Project: "api", Name: "b2", Branch: "agentbox/b2", BaseRef: "main"})
	// A same-named branch in another project stacks nothing.
	add(state.Agent{Project: "api", Name: "b3", Branch: "agentbox/b3", BaseRef: "agentbox/cart"})
	// A past agent, stacked on a1, retired an hour ago.
	past := state.Agent{Project: "shop", Name: "a0", Title: "Old cart", Branch: "agentbox/old", BaseRef: "agentbox/cart", AI: "none", CreatedAt: now}
	if err := st.ArchiveAgent(ctx, past, "task", state.ArchivedPR{}, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGroup(ctx, state.Group{Project: "api", Title: "Rate limits", Members: []state.GroupMember{{AI: "none", Agent: "b1"}, {AI: "none", Agent: "b2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRemoteAgent(ctx, state.RemoteAgent{Project: "shop", MachineID: "m1", MachineName: "laptop", Agent: "agent-03", Title: "Search", Status: "working", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRemoteAgent(ctx, state.RemoteAgent{Project: "shop", MachineID: "m1", MachineName: "laptop", Agent: "agent-04", Status: "retired", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	// Three messages between shop and api in the window, one older.
	thread := state.ProjectThread{ID: "t1", Project: "shop", Peer: "api", Kind: state.ThreadMessage, Status: state.ThreadOpen, CreatedAt: now, UpdatedAt: now}
	if err := st.AddProjectThread(ctx, thread, state.ProjectMessage{ID: "m1", Thread: "t1", Project: "shop", Peer: "api", Text: "hi", CreatedAt: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for i, m := range []state.ProjectMessage{
		{ID: "m2", Project: "api", Peer: "shop", CreatedAt: now.Add(-2 * time.Hour)},
		{ID: "m3", Project: "shop", Peer: "api", CreatedAt: now.Add(-3 * time.Hour)},
		{ID: "m4", Project: "shop", Peer: "api", CreatedAt: now.Add(-10 * 24 * time.Hour)},
	} {
		m.Thread, m.Text, m.Hop = "t1", "reply", i+1
		if err := st.AddProjectMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}

	got, err := d.client.Graph(ctx, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Days != 7 {
		t.Errorf("days = %d, want the default 7", got.Days)
	}
	nodes := map[string]api.GraphNode{}
	for _, n := range got.Nodes {
		nodes[n.ID] = n
	}
	edges := map[string]api.GraphEdge{}
	for _, e := range got.Edges {
		edges[e.ID] = e
	}
	for id, want := range map[string]api.GraphNode{
		"project:shop":               {Kind: api.GraphProject, Title: "Shop", Placement: api.GraphLocal},
		"project:api":                {Kind: api.GraphProject, Placement: "pool:spot"},
		"agent:shop/a1":              {Kind: api.GraphAgent, Project: "shop", Title: "Cart", Ref: "shop/a1", Placement: api.GraphLocal},
		"agent:api/b1":               {Kind: api.GraphAgent, Project: "api", Ref: "api/b1", Placement: "pool:spot"},
		"remote:shop/m1/agent-03":    {Kind: api.GraphAgent, Project: "shop", Status: "working", Placement: "machine:laptop"},
		"session:shop/" + session.ID: {Kind: api.GraphSession, Project: "shop", Title: "Checkout", Status: "open"},
		"group:" + g.ID:              {Kind: api.GraphGroup, Project: "api", Title: "Rate limits", Status: "open"},
	} {
		n, ok := nodes[id]
		if !ok {
			t.Errorf("no node %s in %v", id, got.Nodes)
			continue
		}
		if n.Kind != want.Kind || n.Placement != want.Placement || (want.Title != "" && n.Title != want.Title) ||
			(want.Ref != "" && n.Ref != want.Ref) || (want.Status != "" && n.Status != want.Status) ||
			(want.Project != "" && n.Project != want.Project) {
			t.Errorf("node %s = %+v, want %+v", id, n, want)
		}
	}
	for _, id := range []string{"agent:shop/a0", "remote:shop/m1/agent-04"} {
		if _, ok := nodes[id]; ok {
			t.Errorf("past agent %s shown without retired", id)
		}
	}
	for _, id := range []string{
		"stack:agent:shop/a1->agent:shop/a2",
		"made:session:shop/" + session.ID + "->agent:shop/a1",
		"made:session:shop/" + session.ID + "->agent:shop/a2",
		"fanOut:group:" + g.ID + "->agent:api/b1",
		"fanOut:group:" + g.ID + "->agent:api/b2",
	} {
		if _, ok := edges[id]; !ok {
			t.Errorf("no edge %s in %v", id, got.Edges)
		}
	}
	if e, ok := edges["messages:project:api->project:shop"]; !ok || e.Weight != 3 {
		t.Errorf("messages edge = %+v (found %v), want api↔shop weighing the window's 3", e, ok)
	}
	for _, e := range got.Edges {
		if e.Kind == api.GraphStack && e.Target == "agent:api/b3" {
			t.Errorf("stack across projects: %+v", e)
		}
	}

	// With retired agents and a longer window: the past one, stacked on a1,
	// the retired remote one, and the older message.
	got, err = d.client.Graph(ctx, true, 30)
	if err != nil {
		t.Fatal(err)
	}
	nodes, edges = map[string]api.GraphNode{}, map[string]api.GraphEdge{}
	for _, n := range got.Nodes {
		nodes[n.ID] = n
	}
	for _, e := range got.Edges {
		edges[e.ID] = e
	}
	if n := nodes["agent:shop/a0"]; !n.Retired || n.Status != "retired" {
		t.Errorf("past agent = %+v, want it retired", n)
	}
	if n := nodes["remote:shop/m1/agent-04"]; !n.Retired {
		t.Errorf("retired remote agent = %+v, want it shown retired", n)
	}
	if _, ok := edges["stack:agent:shop/a1->agent:shop/a0"]; !ok {
		t.Errorf("no stack from a1 to the past a0 in %v", got.Edges)
	}
	if e := edges["messages:project:api->project:shop"]; e.Weight != 4 {
		t.Errorf("messages over 30 days = %d, want 4", e.Weight)
	}

	if _, err := d.client.Graph(ctx, false, 1000); err == nil {
		t.Error("days=1000 accepted, want it refused")
	}
}
