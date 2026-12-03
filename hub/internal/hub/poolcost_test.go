package hub

import (
	"math"
	"testing"

	"agentbox/hubapi"
)

// aksOrganicDev is the chart's default hub.cost: aks-organic-dev, eastus2.
const aksOrganicDev = `{"hubPerHour":0.062,"hubDiskPerMonth":9.9,"databasePerMonth":10,
	"nodeSize":"Standard_E4pds_v6","spotPerHour":0.043243,"payAsYouGoPerHour":0.234,"minNodes":0,"maxNodes":7,
	"node":{"cpu":"3860m","memory":"28Gi","ephemeral-storage":"180Gi"},
	"runner":{"cpu":"100m","memory":"2Gi","ephemeral-storage":"5Gi"},"budgetPerMonth":300}`

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestPoolCostEstimate(t *testing.T) {
	c, err := ParsePoolCost(aksOrganicDev)
	if err != nil {
		t.Fatal(err)
	}
	// Memory packs them: 28Gi / 2Gi = 14, before disk (36) and CPU (38).
	if c.perNode != 14 {
		t.Fatalf("runners per node = %d, want 14", c.perNode)
	}
	fixed := 0.062 + 19.9/730
	for _, tc := range []struct {
		runners, max, nodes, fullRunners, fullNodes int
	}{
		{0, 40, 0, 40, 3},
		{1, 40, 1, 40, 3},
		{14, 40, 1, 40, 3},
		{15, 40, 2, 40, 3},
		{200, 0, 7, 98, 7}, // capped at maxNodes; no Max: what 7 nodes hold
	} {
		e := c.Estimate(tc.runners, tc.max)
		if e.Now.Nodes != tc.nodes || e.Full.Runners != tc.fullRunners || e.Full.Nodes != tc.fullNodes {
			t.Errorf("Estimate(%d, %d) = now %d nodes, full %d runners on %d nodes; want %d, %d on %d",
				tc.runners, tc.max, e.Now.Nodes, e.Full.Runners, e.Full.Nodes, tc.nodes, tc.fullRunners, tc.fullNodes)
		}
		if want := fixed + float64(tc.nodes)*0.043243; !near(e.Now.PerHour, want) || !near(e.Now.PerMonth, want*730) {
			t.Errorf("Estimate(%d) now = %+v, want %v/h", tc.runners, e.Now, want)
		}
		if want := fixed + 7*0.234; e.Worst.Nodes != 7 || !near(e.Worst.PerHour, want) {
			t.Errorf("worst = %+v, want 7 nodes at %v/h", e.Worst, want)
		}
	}
	// The fixed part alone, an empty pool: $0.062 × 730 + $9.9 + $10.
	if e := c.Estimate(0, 40); !near(e.Now.PerMonth, 45.26+19.9) || e.BudgetPerMonth != 300 {
		t.Errorf("empty pool = %+v", e)
	}
}

func TestParsePoolCost(t *testing.T) {
	for _, bad := range []string{
		`{}`,
		`{"spotPerHour":0.04,"maxNodes":0,"node":{"memory":"32Gi"},"runner":{"memory":"2Gi"}}`,
		`{"spotPerHour":0.04,"maxNodes":3,"minNodes":4,"node":{"memory":"32Gi"},"runner":{"memory":"2Gi"}}`,
		`{"spotPerHour":0.04,"maxNodes":3,"node":{"cpu":"4"},"runner":{"memory":"2Gi"}}`,
		`{"spotPerHour":0.04,"maxNodes":3,"node":{"memory":"1Gi"},"runner":{"memory":"2Gi"}}`,
		`{"spotPerHour":0.04,"maxNodes":3,"node":{"memory":"lots"},"runner":{"memory":"2Gi"}}`,
		`{"spotPerHour":-1,"maxNodes":3,"node":{"memory":"32Gi"},"runner":{"memory":"2Gi"}}`,
		`{"spotPrice":0.04}`,
	} {
		if _, err := ParsePoolCost(bad); err == nil {
			t.Errorf("ParsePoolCost(%s) = nil error", bad)
		}
	}
	// No pay-as-you-go price: the worst case is the Spot one.
	c, err := ParsePoolCost(`{"spotPerHour":0.5,"maxNodes":2,"node":{"cpu":"4"},"runner":{"cpu":"1"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if e := c.Estimate(5, 0); e.Now.Nodes != 2 || !near(e.Worst.PerHour, 1) || e.Full.Runners != 8 {
		t.Errorf("estimate = %+v", e)
	}
	for q, want := range map[string]float64{"100m": 0.1, "2Gi": 2 << 30, "4": 4, "1.5G": 1.5e9, "512Mi": 512 << 20} {
		if got, err := parseQuantity(q); err != nil || got != want {
			t.Errorf("parseQuantity(%q) = %v, %v; want %v", q, got, err, want)
		}
	}
}

// TestPoolStatsCost: the stats carry the estimate only when the hub has
// prices, and count starting pods as taking a node's room.
func TestPoolStatsCost(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h, owner := adminHub(t, s)
		h.server.PoolMax = 40
		if stats := decode[hubapi.PoolStats](t, h.do("GET", hubapi.PathPoolStats, owner, nil), 200); stats.Cost != nil {
			t.Errorf("with no prices, cost = %+v", stats.Cost)
		}
		c, err := ParsePoolCost(aksOrganicDev)
		if err != nil {
			t.Fatal(err)
		}
		h.server.PoolCost = c
		h.place(h.token, "starting")
		h.claim("pod-1", 0)
		res := h.do("GET", hubapi.PathPoolStats, owner, nil)
		stats := decode[hubapi.PoolStats](t, res, 200)
		if stats.Cost == nil || stats.Cost.Now.Runners != 1 || stats.Cost.Now.Nodes != 1 || stats.Cost.Full.Nodes != 3 {
			t.Errorf("cost = %+v", stats.Cost)
		}
	})
}
