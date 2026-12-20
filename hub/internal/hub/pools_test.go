package hub

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
)

func TestParsePools(t *testing.T) {
	t.Parallel()
	pools, err := ParsePools(`[
		{"name":"default","arch":"amd64","isolation":"runc","spot":true,"nodeSize":"Standard_E4pds_v6","maxRunners":20},
		{"name":"arm-kata","description":"Kata VMs on Arm","arch":"arm64","isolation":"kata","maxRunners":4,
		 "cost":{"nodeSize":"Standard_D4ps_v6","spotPerHour":0.05,"maxNodes":2,"node":{"cpu":"4"},"runner":{"cpu":"1"}}}]`)
	if err != nil {
		t.Fatal(err)
	}
	want := hubapi.PoolDescriptor{Description: "Kata VMs on Arm", Arch: "arm64", Isolation: "kata", NodeSize: "Standard_D4ps_v6", MaxRunners: 4}
	if len(pools) != 2 || pools[0].Name != "default" || !pools[0].Default || pools[1].Default || !pools[0].Spot || pools[0].Cost != nil || pools[1].PoolDescriptor != want ||
		pools[1].Cost == nil || pools[1].Cost.perNode != 4 {
		t.Fatalf("pools = %+v", pools)
	}
	marked, err := ParsePools(`[{"name":"kata"},{"name":"spaces","default":true}]`)
	if err != nil || marked[0].Default || !marked[1].Default {
		t.Errorf("marked = %+v, %v", marked, err)
	}
	for _, bad := range []string{
		``, `[]`, `{}`, `[{"name":""}]`, `[{"name":"Big"}]`, `[{"name":"a"},{"name":"a"}]`,
		`[{"name":"a","arch":"386"}]`, `[{"name":"a","isolation":"gvisor"}]`, `[{"name":"a","maxRunners":-1}]`,
		`[{"name":"a","colour":"red"}]`, `[{"name":"a","cost":{"spotPerHour":1}}]`,
		`[{"name":"a","default":true},{"name":"b","default":true}]`,
	} {
		if _, err := ParsePools(bad); err == nil {
			t.Errorf("ParsePools(%s) = nil error", bad)
		}
	}
}

// A hub given no pools serves one, "default", with PoolMax and PoolCost's
// nodes; given some, the default one takes them: the one marked, else the
// first.
func TestServerPools(t *testing.T) {
	t.Parallel()
	cost, err := ParsePoolCost(aksOrganicDev)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{PoolMax: 40, PoolCost: cost}
	if got := s.pools(); len(got) != 1 || got[0].Name != hubapi.PoolDefault || got[0].MaxRunners != 40 ||
		got[0].Cost != &cost.NodeCost || got[0].NodeSize != "Standard_E4pds_v6" {
		t.Fatalf("pools = %+v", got)
	}
	// Given pools, the first is the default, and takes the one pool's
	// figures; another marked default takes over both.
	s.Pools = []HubPool{{Name: "gpu"}, {Name: "arm"}}
	if got := s.pools(); len(got) != 2 || !got[0].Default || got[1].Default || got[0].MaxRunners != 40 || got[1].MaxRunners != 0 || got[1].Cost != nil {
		t.Fatalf("pools = %+v", got)
	}
	if p, err := s.hubPool(""); err != nil || p.Name != "gpu" {
		t.Errorf("no pool named = %+v, %v", p, err)
	}
	s.Pools = []HubPool{{Name: "gpu"}, {Name: "arm", Default: true}}
	if got := s.pools(); got[0].Default || !got[1].Default || got[0].MaxRunners != 0 || got[1].MaxRunners != 40 {
		t.Fatalf("pools = %+v", got)
	}
	if p, err := s.hubPool(""); err != nil || p.Name != "arm" {
		t.Errorf("no pool named = %+v, %v", p, err)
	}
	if p, err := s.hubPool("gpu"); err != nil || p.Name != "gpu" {
		t.Errorf("gpu = %+v, %v", p, err)
	}
	if _, err := s.hubPool(hubapi.PoolDefault); err == nil || !strings.Contains(err.Error(), "serves gpu, arm") {
		t.Errorf("default, which it doesn't serve = %v", err)
	}
	// Only the fixed part, for pools that price their own nodes.
	if c, err := ParsePoolCost(`{"hubPerHour":0.06,"budgetPerMonth":100}`); err != nil || c.Nodes() != nil {
		t.Errorf("fixed only = %+v, %v", c, err)
	}
}

func TestPoolStoreNamedPools(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Millisecond)
		place := func(id, pool string) Placement {
			p, created, err := s.CreatePlacement(ctx, Placement{ID: id, Pool: pool, TokenID: "tok", IdempotencyKey: id, Repo: "r", Branch: id, CreatedAt: now})
			if err != nil || !created {
				t.Fatalf("placing %s: %v", id, err)
			}
			return p
		}
		a, b, c := place("a", hubapi.PoolDefault), place("b", "arm"), place("c", "arm")
		if a.Pool != hubapi.PoolDefault || b.Pool != "arm" || b.Request().Pool != "arm" {
			t.Fatalf("pools = %q %q", a.Pool, b.Pool)
		}
		for _, tc := range []struct {
			pool string
			seq  int64
			want int
		}{{hubapi.PoolDefault, a.Seq, 1}, {"arm", b.Seq, 1}, {"arm", c.Seq, 2}} {
			if n, err := s.QueuePosition(ctx, tc.pool, tc.seq); err != nil || n != tc.want {
				t.Errorf("position in %q = %d, %v; want %d", tc.pool, n, err, tc.want)
			}
		}
		if n, _ := s.CountQueued(ctx, "arm"); n != 2 {
			t.Errorf("arm queued = %d", n)
		}
		if n, _ := s.CountQueued(ctx, "gpu"); n != 0 {
			t.Errorf("gpu queued = %d", n)
		}
		// A runner claims only from its own pool's queue.
		if _, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: "gpu", Runner: "g", RunnerTokenHash: "hg", Now: now}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("gpu claimed: %v", err)
		}
		got, err := s.ClaimPlacement(ctx, RunnerClaim{Pool: "arm", Runner: "r1", Node: "n1", RunnerTokenHash: "h1", Now: now})
		if err != nil || got.ID != b.ID {
			t.Fatalf("arm claimed %+v, %v", got, err)
		}
		got, err = s.ClaimPlacement(ctx, RunnerClaim{Pool: hubapi.PoolDefault, Runner: "r2", RunnerTokenHash: "h2", Now: now})
		if err != nil || got.ID != a.ID {
			t.Fatalf("default claimed %+v, %v", got, err)
		}
		claimed, err := s.ClaimedRunners(ctx)
		if want := map[string]ClaimedRunner{"a": {Pool: hubapi.PoolDefault}, "b": {Pool: "arm", Node: "n1"}}; err != nil || !reflect.DeepEqual(claimed, want) {
			t.Errorf("claimed = %+v, %v", claimed, err)
		}
		all, _ := s.PoolCounts(ctx, "", now, now)
		arm, _ := s.PoolCounts(ctx, "arm", now, now)
		def, _ := s.PoolCounts(ctx, hubapi.PoolDefault, now, now)
		if all != (PoolCounts{Queued: 1, Claimed: 2}) || arm != (PoolCounts{Queued: 1, Claimed: 1}) || def != (PoolCounts{Claimed: 1}) {
			t.Errorf("counts = %+v, arm %+v, default %+v", all, arm, def)
		}
		rep, err := s.ReportPlacements(ctx, PoolReportFilter{From: now.Add(-time.Hour), To: now.Add(time.Hour), Pool: "arm"})
		if err != nil || len(rep) != 2 {
			t.Errorf("arm's report = %d placements, %v", len(rep), err)
		}
		if opts, err := s.ReportOptions(ctx, now.Add(-time.Hour), now.Add(time.Hour)); err != nil || !reflect.DeepEqual(opts.Pools, []string{"arm", "default"}) {
			t.Errorf("options' pools = %v, %v", opts.Pools, err)
		}
	})
}

// The protocol across pools: a daemon lists them, places in one, and
// a runner of each claims only its own; a request with no pool is
// default's, as an older daemon or runner sends it.
func TestPoolNamedPoolsOverHTTP(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		cost, err := ParsePoolCost(`{"hubPerHour":0.1,"budgetPerMonth":500}`)
		if err != nil {
			t.Fatal(err)
		}
		armCost, err := ParseNodeCost([]byte(`{"nodeSize":"D4ps","spotPerHour":0.5,"maxNodes":3,"node":{"cpu":"4"},"runner":{"cpu":"1"}}`))
		if err != nil {
			t.Fatal(err)
		}
		h.server.PoolCost = cost
		h.server.Pools = []HubPool{
			{Name: hubapi.PoolDefault, PoolDescriptor: hubapi.PoolDescriptor{Arch: "amd64", Isolation: "runc", Spot: true, MaxRunners: 10}},
			{Name: "arm", PoolDescriptor: hubapi.PoolDescriptor{Description: "Arm", Arch: "arm64", Isolation: "kata", MaxRunners: 4}, Cost: armCost},
		}
		placeIn := func(key, pool string) (*http.Response, hubapi.PoolPlacement) {
			resp := h.do("POST", hubapi.PathPoolPlacements, h.token, hubapi.PoolPlacementRequest{IdempotencyKey: key, Repo: "https://github.com/o/r.git", Branch: key, Pool: pool})
			if resp.StatusCode >= 300 {
				return resp, hubapi.PoolPlacement{}
			}
			return resp, decode[hubapi.PoolPlacement](t, resp, resp.StatusCode)
		}
		claimIn := func(host, pool string) hubapi.PoolClaim {
			resp := h.do("POST", hubapi.PathPoolClaim, h.secret, hubapi.PoolClaimRequest{Hostname: host, Node: "node-" + host, Pool: pool})
			if resp.StatusCode == http.StatusNoContent {
				_ = resp.Body.Close()
				return hubapi.PoolClaim{}
			}
			return decode[hubapi.PoolClaim](t, resp, 200)
		}
		pending := func(query string) int {
			return decode[hubapi.PoolPending](t, h.do("GET", hubapi.PathPoolPending+query, h.secret, nil), 200).Pending
		}

		_, old := placeIn("old", "") // an older daemon names no pool
		_, a1 := placeIn("a1", "arm")
		_, a2 := placeIn("a2", "arm")
		if old.Pool != hubapi.PoolDefault || a1.Pool != "arm" || a2.QueuePosition != 2 || old.QueuePosition != 1 {
			t.Fatalf("placed %+v %+v %+v", old, a1, a2)
		}
		if resp, _ := placeIn("x", "gpu"); status(resp) != http.StatusBadRequest {
			t.Errorf("an unknown pool = %d", resp.StatusCode)
		}
		if pending("") != 1 || pending("?pool=default") != 1 || pending("?pool=arm") != 2 {
			t.Errorf("pending = %d %d %d", pending(""), pending("?pool=default"), pending("?pool=arm"))
		}
		if code := status(h.do("GET", hubapi.PathPoolPending+"?pool=gpu", h.secret, nil)); code != http.StatusBadRequest {
			t.Errorf("pending of an unknown pool = %d", code)
		}

		pools := decode[[]hubapi.PoolInfo](t, h.do("GET", hubapi.PathPoolPools, h.token, nil), 200)
		want := []hubapi.PoolInfo{
			{Name: "default", Default: true, PoolDescriptor: h.server.Pools[0].PoolDescriptor, Queued: 1},
			{Name: "arm", PoolDescriptor: h.server.Pools[1].PoolDescriptor, Queued: 2},
		}
		if !reflect.DeepEqual(pools, want) {
			t.Errorf("pools = %+v\nwant %+v", pools, want)
		}
		if code := status(h.do("GET", hubapi.PathPoolPools, h.secret, nil)); code != http.StatusUnauthorized {
			t.Errorf("pools with a runner secret = %d", code)
		}

		if c := claimIn("r1", "arm"); c.Placement.ID != a1.ID || c.Request.Pool != "arm" {
			t.Fatalf("arm's runner claimed %+v", c.Placement)
		}
		if c := claimIn("r2", ""); c.Placement.ID != old.ID { // an older runner
			t.Fatalf("default's runner claimed %+v", c.Placement)
		}
		if c := claimIn("r3", ""); c.Placement.ID != "" {
			t.Fatalf("default's runner claimed arm's %+v", c.Placement)
		}
		if code := status(h.do("POST", hubapi.PathPoolClaim, h.secret, hubapi.PoolClaimRequest{Hostname: "g", Pool: "gpu"})); code != http.StatusBadRequest {
			t.Errorf("claim of an unknown pool = %d", code)
		}
		if p := h.placement(a2.ID); p.QueuePosition != 1 {
			t.Errorf("a2 = %+v", p)
		}

		owner := h.signIn("owner@example.com")
		stats := decode[hubapi.PoolStats](t, h.do("GET", hubapi.PathPoolStats, owner, nil), 200)
		if stats.Queued != 1 || stats.Starting != 2 || stats.Max != 14 || len(stats.Pools) != 2 {
			t.Fatalf("stats = %+v", stats)
		}
		def, arm := stats.Pools[0], stats.Pools[1]
		if def.Name != "default" || def.Starting != 1 || def.Queued != 0 || def.Cost != nil ||
			arm.Name != "arm" || arm.Starting != 1 || arm.Queued != 1 || arm.Arch != "arm64" || arm.Cost == nil {
			t.Fatalf("by pool = %+v / %+v", def, arm)
		}
		// arm: 1 runner on 1 node of 4; the whole: the fixed part and arm's.
		if arm.Cost.FixedPerHour != 0 || arm.Cost.Now.Nodes != 1 || !near(arm.Cost.Now.PerHour, 0.5) ||
			!near(stats.Cost.Now.PerHour, 0.6) || stats.Cost.BudgetPerMonth != 500 || stats.Cost.MaxNodes != 3 || !near(stats.Cost.Worst.PerHour, 1.6) {
			t.Errorf("cost = arm %+v, all %+v", arm.Cost, stats.Cost)
		}

		rep := decode[hubapi.PoolReport](t, h.do("GET", hubapi.PathPoolReport, owner, nil), 200)
		if len(rep.Pools) != 2 || rep.Pools[0].Name != "default" || rep.Pools[0].Placements != 1 || rep.Pools[1].Placements != 2 ||
			!rep.Pools[1].Configured || rep.Pools[1].Arch != "arm64" || rep.MaxRunners != 14 || rep.MaxNodes != 3 {
			t.Errorf("report's pools = %+v (max %d runners, %d nodes)", rep.Pools, rep.MaxRunners, rep.MaxNodes)
		}
		rep = decode[hubapi.PoolReport](t, h.do("GET", hubapi.PathPoolReport+"?pool=arm", owner, nil), 200)
		if rep.Totals.Placements != 2 {
			t.Errorf("arm's report = %+v", rep.Totals)
		}
	})
}

// A hub whose pools have none called default, as aks-organic-dev's: what
// names no pool (an older daemon, an older runner, a ScaledJob with no
// ?pool=) is the pool marked default, and what was queued before the hub had
// named pools moves there.
func TestPoolOlderClientsOnAHubWithoutADefaultPool(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		h := newPoolHub(t, s)
		h.server.Pools = []HubPool{{Name: "kata"}, {Name: "spaces", Default: true}}
		// Queued before the upgrade: the migration put it in "default".
		before, _, err := s.CreatePlacement(context.Background(), Placement{Pool: hubapi.PoolDefault, ID: "plc_before", TokenID: "tok", IdempotencyKey: "before",
			Repo: "https://github.com/o/r.git", Branch: "before", CreatedAt: time.Now().Add(-time.Minute)})
		if err != nil {
			t.Fatal(err)
		}

		resp := h.do("POST", hubapi.PathPoolPlacements, h.token, hubapi.PoolPlacementRequest{IdempotencyKey: "old", Repo: "https://github.com/o/r.git", Branch: "old"})
		old := decode[hubapi.PoolPlacement](t, resp, http.StatusCreated)
		if old.Pool != "spaces" {
			t.Fatalf("an older daemon's placement = %+v", old)
		}
		pools := decode[[]hubapi.PoolInfo](t, h.do("GET", hubapi.PathPoolPools, h.token, nil), 200)
		if len(pools) != 2 || pools[0].Default || !pools[1].Default || pools[1].Queued != 2 {
			t.Fatalf("pools = %+v", pools)
		}
		pending := func(query string) int {
			return decode[hubapi.PoolPending](t, h.do("GET", hubapi.PathPoolPending+query, h.secret, nil), 200).Pending
		}
		if pending("") != 2 || pending("?pool=spaces") != 2 || pending("?pool=kata") != 0 {
			t.Errorf("pending = %d %d %d", pending(""), pending("?pool=spaces"), pending("?pool=kata"))
		}
		if code := status(h.do("GET", hubapi.PathPoolPending+"?pool=default", h.secret, nil)); code != http.StatusBadRequest {
			t.Errorf("pending of default, which it doesn't serve = %d", code)
		}
		claim := func(host string) hubapi.PoolClaim { // an older runner: no pool
			resp := h.do("POST", hubapi.PathPoolClaim, h.secret, hubapi.PoolClaimRequest{Hostname: host})
			if resp.StatusCode == http.StatusNoContent {
				_ = resp.Body.Close()
				return hubapi.PoolClaim{}
			}
			return decode[hubapi.PoolClaim](t, resp, 200)
		}
		if c := claim("r1"); c.Placement.ID != before.ID {
			t.Fatalf("an older runner claimed %+v, want the one queued before the upgrade", c.Placement)
		}
		if c := claim("r2"); c.Placement.ID != old.ID || c.Placement.Pool != "spaces" {
			t.Fatalf("an older runner claimed %+v", c.Placement)
		}
	})
}
