package daemon

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// The Home Dashboard's Graph (GET /v1/graph): every project with its agents,
// its chat's sessions and its fan-outs, and what joins them — an agent
// stacked on another's branch, the session that made an agent, a group's
// agents, and two projects whose leads talked. Built here whole, so the app
// only lays it out. Where an agent runs is a node's Placement, never an edge.

// graphDays is the default window of messages between projects, and of
// past agents with ?retired=1; maxGraphDays the longest asked for.
const (
	graphDays    = 7
	maxGraphDays = 365
)

func (s *Server) graph(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	days := graphDays
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxGraphDays {
			return fmt.Errorf("days %q: give a number of days from 1 to %d", v, maxGraphDays)
		}
		days = n
	}
	retired := q.Get("retired") == "1" || q.Get("retired") == "true"
	g, err := s.buildGraph(r.Context(), retired, days, time.Now())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, g)
}

// graphBuilder gathers nodes once each, and edges whose two ends are nodes.
type graphBuilder struct {
	g     api.Graph
	nodes map[string]bool
	edges map[string]bool
}

func (b *graphBuilder) node(n api.GraphNode) {
	if b.nodes[n.ID] {
		return
	}
	b.nodes[n.ID] = true
	b.g.Nodes = append(b.g.Nodes, n)
}

func (b *graphBuilder) edge(kind, source, target string, weight int) {
	id := kind + ":" + source + "->" + target
	if source == target || !b.nodes[source] || !b.nodes[target] || b.edges[id] {
		return
	}
	b.edges[id] = true
	b.g.Edges = append(b.g.Edges, api.GraphEdge{ID: id, Kind: kind, Source: source, Target: target, Weight: weight})
}

func graphProjectID(project string) string     { return "project:" + project }
func graphAgentID(ref string) string           { return "agent:" + ref }
func graphSessionID(project, id string) string { return "session:" + project + "/" + id }
func graphGroupID(id string) string            { return "group:" + id }
func graphRemoteID(a state.RemoteAgent) string {
	return "remote:" + a.Project + "/" + a.MachineID + "/" + a.Agent
}
func graphPlacement(placement string) string {
	if placement == "" || placement == "local" {
		return api.GraphLocal
	}
	return placement
}

// graphAgent is what a stack or a session needs of an agent node, live or
// past.
type graphAgent struct {
	id, project, branch, baseRef, session string
}

func (s *Server) buildGraph(ctx context.Context, retired bool, days int, now time.Time) (api.Graph, error) {
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	b := &graphBuilder{nodes: map[string]bool{}, edges: map[string]bool{}}
	b.g = api.Graph{Nodes: []api.GraphNode{}, Edges: []api.GraphEdge{}, Since: since, Days: days}

	projects, err := s.store.Projects(ctx)
	if err != nil {
		return api.Graph{}, err
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Name < projects[j].Name })
	for _, p := range projects {
		placement := graphPlacement(p.Placement)
		if defaultMachine(p) != "" {
			placement = api.GraphMachinePrefix + strings.TrimPrefix(s.placeCalled(ctx, p.Places.Default), "the computer ")
		}
		b.node(api.GraphNode{ID: graphProjectID(p.Name), Kind: api.GraphProject, Project: p.Name, Name: p.Name,
			Title: p.DisplayName, Placement: placement})
	}

	// Agents: the live ones with the state their machine is in, then, when
	// asked, those retired in the window.
	var agents []graphAgent
	statuses, err := s.manager(nil).List(ctx, "")
	if err != nil {
		return api.Graph{}, err
	}
	for _, st := range statuses {
		if st.IsLead() || !b.nodes[graphProjectID(st.Project)] {
			continue
		}
		id := graphAgentID(st.Ref())
		b.node(api.GraphNode{ID: id, Kind: api.GraphAgent, Project: st.Project, Name: st.Name, Title: st.Title, Ref: st.Ref(),
			Status: st.State, Placement: graphPlacement(st.Placement), Branch: st.Branch})
		agents = append(agents, graphAgent{id: id, project: st.Project, branch: st.Branch, baseRef: st.BaseRef, session: st.CreatedBySession})
	}
	if retired {
		past, err := s.store.ArchivedAgents(ctx, state.ArchivedQuery{Since: since})
		if err != nil {
			return api.Graph{}, err
		}
		for _, a := range past {
			id := graphAgentID(a.Ref())
			if b.nodes[id] || !b.nodes[graphProjectID(a.Project)] {
				continue // continued since, or of a project gone
			}
			b.node(api.GraphNode{ID: id, Kind: api.GraphAgent, Project: a.Project, Name: a.Name, Title: a.Title, Ref: a.Ref(),
				Status: "retired", Placement: api.GraphLocal, Retired: true, Branch: a.Branch})
			agents = append(agents, graphAgent{id: id, project: a.Project, branch: a.Branch, baseRef: a.BaseRef, session: a.CreatedBySession})
		}
	}
	// Agents a project's lead made on other machines, by their last notice.
	for _, p := range projects {
		remote, err := s.store.RemoteAgents(ctx, p.Name)
		if err != nil {
			return api.Graph{}, err
		}
		for _, a := range remote {
			gone := a.Status == "retired"
			if gone && !retired {
				continue
			}
			id := graphRemoteID(a)
			b.node(api.GraphNode{ID: id, Kind: api.GraphAgent, Project: a.Project, Name: a.Agent, Title: a.Title,
				Status: a.Status, Placement: api.GraphMachinePrefix + a.MachineName, Retired: gone, Branch: a.Branch})
			agents = append(agents, graphAgent{id: id, project: a.Project, branch: a.Branch})
		}
	}

	// Stacks: an agent whose base is another agent's branch, in its project.
	byBranch := map[string]string{}
	for _, a := range agents {
		if a.branch != "" {
			byBranch[a.project+"\x00"+a.branch] = a.id
		}
	}
	for _, a := range agents {
		if a.baseRef == "" {
			continue
		}
		if parent, ok := byBranch[a.project+"\x00"+a.baseRef]; ok {
			b.edge(api.GraphStack, parent, a.id, 1)
		}
	}

	// Sessions: each project's open ones, and a closed one that made an
	// agent shown.
	for _, p := range projects {
		open, err := s.store.LeadSessions(ctx, p.Name)
		if err != nil {
			return api.Graph{}, err
		}
		for _, ls := range open {
			b.node(graphSessionNode(ls))
		}
	}
	for _, a := range agents {
		if a.session == "" {
			continue
		}
		sid := graphSessionID(a.project, a.session)
		if !b.nodes[sid] {
			ls, err := s.store.LeadSession(ctx, a.project, a.session)
			if err != nil {
				continue // forgotten since
			}
			b.node(graphSessionNode(ls))
		}
		b.edge(api.GraphMade, sid, a.id, 1)
	}

	// Fan-outs with at least one agent shown.
	var window time.Duration
	if !retired {
		window = recentGroups
	}
	groups, err := s.store.Groups(ctx, "", window)
	if err != nil {
		return api.Graph{}, err
	}
	for i := len(groups) - 1; i >= 0; i-- { // oldest first, as the rest
		g := groups[i]
		var members []string
		for _, m := range g.Members {
			if m.Agent != "" && b.nodes[graphAgentID(g.Project+"/"+m.Agent)] {
				members = append(members, graphAgentID(g.Project+"/"+m.Agent))
			}
		}
		if len(members) == 0 {
			continue
		}
		status := "open"
		if g.Settled() {
			status = "settled"
		}
		id := graphGroupID(g.ID)
		b.node(api.GraphNode{ID: id, Kind: api.GraphGroup, Project: g.Project, Name: g.ID, Title: g.Title, Status: status})
		for _, m := range members {
			b.edge(api.GraphFanOut, id, m, 1)
		}
	}

	// Projects whose leads talked in the window, the Home chat among them.
	pairs, err := s.store.ProjectMessagePairs(ctx, since)
	if err != nil {
		return api.Graph{}, err
	}
	for _, pr := range pairs {
		for _, name := range []string{pr.A, pr.B} {
			if name == state.HomeProject {
				b.node(api.GraphNode{ID: graphProjectID(name), Kind: api.GraphProject, Project: name, Name: name, Placement: api.GraphLocal})
			}
		}
		b.edge(api.GraphMessages, graphProjectID(pr.A), graphProjectID(pr.B), pr.Messages)
	}
	return b.g, nil
}

func graphSessionNode(ls state.LeadSession) api.GraphNode {
	status := "open"
	if !ls.ClosedAt.IsZero() {
		status = "closed"
	}
	return api.GraphNode{ID: graphSessionID(ls.Project, ls.ID), Kind: api.GraphSession, Project: ls.Project, Name: ls.ID, Title: ls.Topic, Status: status}
}
