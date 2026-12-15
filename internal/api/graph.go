package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Graph is how the projects and their agents connect, across every project:
// GET /v1/graph, the Home Dashboard's Graph. The daemon builds it whole, so
// the app only lays it out.
type Graph struct {
	Nodes []GraphNode `json:"nodes"`
	Edges []GraphEdge `json:"edges"`
	// Since is where the window of messages between projects starts
	// (?days=, a week by default).
	Since time.Time `json:"since"`
	Days  int       `json:"days"`
}

// Kinds of GraphNode.
const (
	GraphProject = "project"
	GraphAgent   = "agent"
	GraphSession = "session" // a session of a project's chat (its lead)
	GraphGroup   = "group"   // a fan-out: one task run on several agents
)

// Kinds of GraphEdge.
const (
	GraphStack    = "stack"    // Source's branch is Target's base: Target stands on Source
	GraphFanOut   = "fanOut"   // Source is a group and Target one of its agents
	GraphMade     = "made"     // Source is the chat session that made agent Target
	GraphMessages = "messages" // the leads of projects Source and Target talked, Weight times
)

// Placements of an agent node. Pool and machine ones carry a name after
// the colon: "pool:<name>", "machine:<name>".
const (
	GraphLocal         = "local"
	GraphPoolPrefix    = "pool:"
	GraphMachinePrefix = "machine:"
)

// GraphNode is a project, an agent, a chat session or a group. Every node
// but a project has Project, the project it belongs to, and the app groups
// them in it.
type GraphNode struct {
	// ID is unique in the graph: "project:<name>", "agent:<ref>",
	// "remote:<project>/<machine>/<name>", "session:<project>/<id>",
	// "group:<id>".
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Project string `json:"project"`
	// Name is the project's or the agent's name, the session's or the
	// group's id; Title what the user calls it (an agent's title, a project's
	// display name, a session's topic, a group's title), when it has one.
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	// Ref is an agent's ref, to open it; empty for one on another machine.
	Ref string `json:"ref,omitempty"`
	// Status is an agent's state (running, stopped…, or what its last
	// notice said for one on another machine, retired for a past one), a
	// session's open or closed, a group's open or settled.
	Status string `json:"status,omitempty"`
	// Placement is where an agent runs: GraphLocal, "pool:<name>" or
	// "machine:<name>"; where a project's new agents run, for a project.
	Placement string `json:"placement,omitempty"`
	// Retired says the agent is a past one (?retired=1).
	Retired bool `json:"retired,omitempty"`
	// Branch is an agent's branch.
	Branch string `json:"branch,omitempty"`
}

// GraphEdge joins two nodes by ID.
type GraphEdge struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Target string `json:"target"`
	// Weight is how many messages, for GraphMessages; 1 otherwise.
	Weight int `json:"weight"`
}

// Graph is how projects and agents connect, across every project: past
// agents too with retired, and messages between projects over the last days
// (0 for the default week).
func (c *Client) Graph(ctx context.Context, retired bool, days int) (Graph, error) {
	q := url.Values{}
	if retired {
		q.Set("retired", "1")
	}
	if days > 0 {
		q.Set("days", strconv.Itoa(days))
	}
	path := "/v1/graph"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out Graph
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}
