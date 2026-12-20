package pool_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
)

// A pool names the hub pool its agents go to; none is the hub's default.
func TestHubPoolConfig(t *testing.T) {
	t.Parallel()
	c := pool.Config{Name: "aks", Hub: "https://hub.example.com/", Token: hubapi.PoolTokenPrefix + "x", HubPool: " default "}
	if err := c.Check(); err != nil || c.HubPool != "" || c.HubPoolName() != hubapi.PoolDefault {
		t.Fatalf("default = %+v, %v", c, err)
	}
	c.HubPool = "arm-kata"
	if err := c.Check(); err != nil || c.HubPoolName() != "arm-kata" {
		t.Fatalf("arm-kata = %+v, %v", c, err)
	}
	c.HubPool = "Arm Kata"
	if err := c.Check(); err == nil {
		t.Error("a bad hub pool name was taken")
	}
}

// A daemon places in its hub pool and reads what the hub says it is; against
// a hub older than named pools, its default pool still works, and another is
// refused rather than quietly placed in the one pool there is.
func TestClientHubPools(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hub := hubtest.New(t)
	old := &pool.Client{Pool: pool.Config{Name: "aks", Hub: hub.URL, Token: hub.PoolToken()}}
	if info, err := old.HubPool(ctx); err != nil || info != nil {
		t.Fatalf("an older hub's default = %+v, %v", info, err)
	}
	if _, err := old.Pools(ctx); !errors.Is(err, pool.ErrNoNamedPools) {
		t.Fatalf("an older hub's pools: %v", err)
	}
	arm := &pool.Client{Pool: pool.Config{Name: "arm", Hub: hub.URL, Token: hub.PoolToken(), HubPool: "arm"}}
	if _, err := arm.HubPool(ctx); err == nil || !strings.Contains(err.Error(), "older than named pools") {
		t.Fatalf("arm on an older hub: %v", err)
	}

	desc := hubapi.PoolDescriptor{Description: "Arm, in Kata VMs", Arch: "arm64", Isolation: hubapi.PoolIsolationKata, MaxRunners: 4}
	hub.SetPools([]hubapi.PoolInfo{{Name: hubapi.PoolDefault, PoolDescriptor: hubapi.PoolDescriptor{Arch: "amd64", Spot: true}}, {Name: "arm", PoolDescriptor: desc}})
	placed, err := arm.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "k", Repo: "https://github.com/o/r.git", Branch: "b"})
	if err != nil || placed.Pool != "arm" {
		t.Fatalf("placed %+v, %v", placed, err)
	}
	info, err := arm.HubPool(ctx)
	if err != nil || info.PoolDescriptor != desc || info.Queued != 1 {
		t.Fatalf("arm = %+v, %v", info, err)
	}
	if info, err := old.HubPool(ctx); err != nil || info.Name != hubapi.PoolDefault || info.Queued != 0 {
		t.Fatalf("default = %+v, %v", info, err)
	}
	gpu := &pool.Client{Pool: pool.Config{Name: "gpu", Hub: hub.URL, Token: hub.PoolToken(), HubPool: "gpu"}}
	if _, err := gpu.HubPool(ctx); err == nil || !strings.Contains(err.Error(), "serves default, arm") {
		t.Fatalf("gpu: %v", err)
	}
	if _, err := gpu.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "g", Repo: "r", Branch: "b"}); err == nil {
		t.Fatal("placed in a pool the hub doesn't serve")
	}
}
