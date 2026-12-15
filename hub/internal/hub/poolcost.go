package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"agentbox/hubapi"
)

// HoursPerMonth is the month the pool's cost is estimated over, as cloud
// price lists count it.
const HoursPerMonth = 730

// PoolCost is what the agent pool's machines cost, which the owner's console
// estimates the pool from (hubapi.PoolCostEstimate): the chart's hub.cost,
// given to the hub as JSON in $AGENTBOX_HUB_POOL_COST. Prices are in dollars.
//
// A runner pod costs nothing of its own: the pool pays for its nodes, each of
// which holds as many runners as their requests fit in its allocatable
// resources, between MinNodes and MaxNodes of them (the node pool's
// autoscaler bounds).
type PoolCost struct {
	// The fixed part: the hub's node, its disk and the database.
	HubPerHour       float64 `json:"hubPerHour"`
	HubDiskPerMonth  float64 `json:"hubDiskPerMonth"`
	DatabasePerMonth float64 `json:"databasePerMonth"`

	// The runners' nodes: their size's name, their Spot price, and their
	// pay-as-you-go price, the worst case.
	NodeSize          string  `json:"nodeSize"`
	SpotPerHour       float64 `json:"spotPerHour"`
	PayAsYouGoPerHour float64 `json:"payAsYouGoPerHour"`
	MinNodes          int     `json:"minNodes"`
	MaxNodes          int     `json:"maxNodes"`

	// Node is a runner node's allocatable resources and Runner a runner
	// pod's requests, as Kubernetes quantities by resource name (cpu,
	// memory, ephemeral-storage).
	Node   map[string]string `json:"node"`
	Runner map[string]string `json:"runner"`

	BudgetPerMonth float64 `json:"budgetPerMonth"`

	perNode int
}

// ParsePoolCost reads a PoolCost from its JSON, and works out how many
// runners a node holds.
func ParsePoolCost(s string) (*PoolCost, error) {
	var c PoolCost
	d := json.NewDecoder(strings.NewReader(s))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return nil, fmt.Errorf("the pool's cost: %w", err)
	}
	for name, v := range map[string]float64{"hubPerHour": c.HubPerHour, "hubDiskPerMonth": c.HubDiskPerMonth,
		"databasePerMonth": c.DatabasePerMonth, "spotPerHour": c.SpotPerHour, "payAsYouGoPerHour": c.PayAsYouGoPerHour,
		"budgetPerMonth": c.BudgetPerMonth} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("the pool's cost: %s is %v, a price", name, v)
		}
	}
	switch {
	case c.SpotPerHour == 0:
		return nil, errors.New("the pool's cost: spotPerHour, a node's Spot price, is missing")
	case c.MaxNodes < 1:
		return nil, errors.New("the pool's cost: maxNodes, the most runner nodes, is missing")
	case c.MinNodes < 0 || c.MinNodes > c.MaxNodes:
		return nil, fmt.Errorf("the pool's cost: minNodes is %d, between 0 and maxNodes (%d)", c.MinNodes, c.MaxNodes)
	}
	if c.PayAsYouGoPerHour == 0 {
		c.PayAsYouGoPerHour = c.SpotPerHour
	}
	n, err := runnersPerNode(c.Node, c.Runner)
	if err != nil {
		return nil, fmt.Errorf("the pool's cost: %w", err)
	}
	c.perNode = n
	return &c, nil
}

// runnersPerNode is how many runners' requests fit in a node's allocatable
// resources: the fewest of any resource both give.
func runnersPerNode(node, runner map[string]string) (int, error) {
	fit := -1
	for name, req := range runner {
		alloc, ok := node[name]
		if !ok {
			continue
		}
		r, err := parseQuantity(req)
		if err != nil {
			return 0, fmt.Errorf("the runner's %s request: %w", name, err)
		}
		a, err := parseQuantity(alloc)
		if err != nil {
			return 0, fmt.Errorf("the node's %s: %w", name, err)
		}
		if r <= 0 {
			continue
		}
		if n := int(math.Floor(a/r + 1e-9)); fit < 0 || n < fit {
			fit = n
		}
	}
	switch {
	case fit < 0:
		return 0, errors.New("no resource (cpu, memory, ephemeral-storage) is in both the node's size and the runner's requests")
	case fit == 0:
		return 0, errors.New("a runner's requests don't fit on one node")
	}
	return fit, nil
}

// parseQuantity reads a Kubernetes quantity, like 100m, 2Gi or 4, in its
// base unit.
func parseQuantity(s string) (float64, error) {
	s = strings.TrimSpace(s)
	mult := 1.0
	for _, u := range []struct {
		suffix string
		mult   float64
	}{
		{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40}, {"Pi", 1 << 50}, {"Ei", 1 << 60},
		{"m", 1e-3}, {"k", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}, {"P", 1e15}, {"E", 1e18},
	} {
		if strings.HasSuffix(s, u.suffix) {
			s, mult = strings.TrimSuffix(s, u.suffix), u.mult
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, fmt.Errorf("%q is not a quantity, like 100m, 2Gi or 4", s)
	}
	return v * mult, nil
}

// nodes is how many runner nodes the autoscaler keeps for so many runner
// pods.
func (c *PoolCost) nodes(runners int) int {
	n := (runners + c.perNode - 1) / c.perNode
	return min(max(n, c.MinNodes), c.MaxNodes)
}

// UseReportedNodes puts the nodes the runners reported (hubapi.PoolStats.Nodes)
// in the estimate's Now case, when any did, and prices that. It is a count
// of nodes with a connected runner: a node the autoscaler keeps with none
// isn't seen, so the estimate's own floor of MinNodes still holds.
func (c *PoolCost) UseReportedNodes(e *hubapi.PoolCostEstimate, reported int) {
	if reported <= 0 {
		return
	}
	nodes := max(reported, c.MinNodes)
	h := e.FixedPerHour + float64(nodes)*c.SpotPerHour
	e.Now.Nodes, e.Now.Reported = nodes, true
	e.Now.PerHour, e.Now.PerMonth = h, h*HoursPerMonth
}

// Estimate is the pool's cost with so many runner pods now, and in a pool
// of at most max of them (0: as many as the nodes hold).
func (c *PoolCost) Estimate(runners, maxRunners int) *hubapi.PoolCostEstimate {
	fixed := c.HubPerHour + (c.HubDiskPerMonth+c.DatabasePerMonth)/HoursPerMonth
	full := c.MaxNodes * c.perNode
	if maxRunners > 0 {
		full = min(full, maxRunners)
	}
	at := func(runners, nodes int, perNode float64) hubapi.PoolCostCase {
		h := fixed + float64(nodes)*perNode
		return hubapi.PoolCostCase{Runners: runners, Nodes: nodes, PerHour: h, PerMonth: h * HoursPerMonth}
	}
	return &hubapi.PoolCostEstimate{
		FixedPerHour: fixed, NodeSize: c.NodeSize, RunnersPerNode: c.perNode,
		MinNodes: c.MinNodes, MaxNodes: c.MaxNodes, BudgetPerMonth: c.BudgetPerMonth,
		Now:   at(runners, c.nodes(runners), c.SpotPerHour),
		Full:  at(full, c.nodes(full), c.SpotPerHour),
		Worst: at(full, c.MaxNodes, c.PayAsYouGoPerHour),
	}
}
