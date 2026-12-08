//go:build linux

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"agentbox/hubapi"
)

func TestNodeLoadParsing(t *testing.T) {
	a, ok := parseCPUTimes("cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3 4\n")
	if !ok || a.total != 1000 || a.idle != 800 {
		t.Fatalf("cpu times = %+v, %t", a, ok)
	}
	b, _ := parseCPUTimes("cpu  400 0 200 1000 200 0 0 0 0 0\n")
	if got := busy(a, b); got != 50 { // 1000 more ticks, 500 of them idle
		t.Errorf("busy = %v", got)
	}
	if got := busy(b, a); got != 0 {
		t.Errorf("busy backwards = %v", got)
	}
	for _, bad := range []string{"", "intr 1 2 3", "cpu x y z w v"} {
		if _, ok := parseCPUTimes(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	pct, total := memoryUsed("MemTotal:       8000000 kB\nMemFree:  100 kB\nMemAvailable:   2000000 kB\n")
	if pct != 75 || total != 8000000*1024 {
		t.Errorf("memory = %v%% of %d", pct, total)
	}
	if pct, _ := memoryUsed("MemTotal: 100 kB\n"); pct != 0 {
		t.Errorf("without MemAvailable = %v", pct)
	}
}

func TestNodeLoadSample(t *testing.T) {
	proc := t.TempDir()
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(proc, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("meminfo", "MemTotal: 1000 kB\nMemAvailable: 900 kB\n")
	write("stat", "cpu 0 0 0 100 0 0 0 0\n")
	n := &nodeLoad{proc: proc}
	if _, ok := n.sample(nil); ok {
		t.Error("the first sample has nothing to measure against")
	}
	write("stat", "cpu 75 0 0 125 0 0 0 0\n")
	got, ok := n.sample(nil)
	if !ok || got.NodeCPU != 75 || got.NodeMemory != 10 || got.NodeMemoryBytes != 1000*1024 || got.NodeCores == 0 {
		t.Errorf("sample = %+v, %t", got, ok)
	}
}

func TestSendLoad(t *testing.T) {
	var got hubapi.PoolRunnerLoad
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != hubapi.PathPoolRunnerLoad || r.Header.Get("Authorization") != "Bearer abx_r_x" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hub.Close()
	cfg := Config{Hub: hub.URL, HTTP: hub.Client()}
	if err := sendLoad(context.Background(), cfg, "abx_r_x", hubapi.PoolRunnerLoad{NodeCPU: 42, PodMemory: 7}); err != nil || got.NodeCPU != 42 || got.PodMemory != 7 {
		t.Errorf("sent %+v: %v", got, err)
	}
	// An older hub doesn't know the path.
	if err := sendLoad(context.Background(), cfg, "abx_r_old", hubapi.PoolRunnerLoad{}); !errors.Is(err, errNoLoad) {
		t.Errorf("to an older hub = %v", err)
	}
}
