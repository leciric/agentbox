package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPoolsConfig(t *testing.T) {
	t.Setenv("AGENTBOX_HUB_POOLS", "")
	t.Setenv("AGENTBOX_HUB_POOLS_FILE", "")
	if pools, err := poolsConfig("", ""); err != nil || pools != nil {
		t.Fatalf("none = %+v, %v", pools, err)
	}
	t.Setenv("AGENTBOX_HUB_POOLS", `[{"name":"default","arch":"amd64","isolation":"runc","spot":true,"nodeSize":"E4","maxRunners":20},{"name":"arm","arch":"arm64"}]`)
	pools, err := poolsConfig("", "")
	if err != nil || len(pools) != 2 || pools[1].Name != "arm" || pools[0].MaxRunners != 20 {
		t.Fatalf("env = %+v, %v", pools, err)
	}
	file := filepath.Join(t.TempDir(), "pools.json")
	if err := os.WriteFile(file, []byte(`[{"name":"kata","isolation":"kata"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := poolsConfig("", file); err == nil {
		t.Error("pools given twice were taken")
	}
	t.Setenv("AGENTBOX_HUB_POOLS", "")
	if pools, err := poolsConfig("", file); err != nil || len(pools) != 1 || pools[0].Isolation != "kata" {
		t.Fatalf("file = %+v, %v", pools, err)
	}
	if _, err := poolsConfig(`[{"name":"Bad"}]`, ""); err == nil {
		t.Error("a bad pool name was taken")
	}
}
