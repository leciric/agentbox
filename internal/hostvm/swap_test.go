package hostvm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/api"
)

const GiB = int64(1) << 30

func TestSwapOffScript(t *testing.T) {
	off := swapOffScript()
	for _, want := range []string{"swapoff \"$f\"", "rm -f", "/etc/fstab"} {
		if !strings.Contains(off, want) {
			t.Errorf("off doesn't %q:\n%s", want, off)
		}
	}
	if strings.Contains(off, "mkswap") || strings.Contains(off, "swapon") {
		t.Errorf("off makes swap:\n%s", off)
	}
}

func TestSwapOff(t *testing.T) {
	vm, dir := newFake(t)
	ctx := context.Background()
	if err := vm.SwapOff(ctx); err == nil || !strings.Contains(err.Error(), "isn't set up") {
		t.Fatalf("no VM: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "list"), []byte(`{"name":"agentbox","status":"Stopped"}`+"\n"), 0o644)
	if err := vm.SwapOff(ctx); err == nil || !strings.Contains(err.Error(), "is stopped: start it") {
		t.Fatalf("a stopped VM: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "list"), []byte(`{"name":"agentbox","status":"Running"}`+"\n"), 0o644)
	if err := writeSwapSize(vm.Paths, vm.Name, 8*GiB); err != nil {
		t.Fatal(err)
	}
	if err := vm.SwapOff(ctx); err != nil {
		t.Fatal(err)
	}
	if log := strings.Join(calls(t, dir), "\n"); !strings.Contains(log, "shell agentbox -- sudo sh -c set -e") || !strings.Contains(log, "swapoff") || strings.Contains(log, "mkswap") {
		t.Errorf("off ran:\n%s", log)
	}
	if got := SwapSize(vm.Paths, vm.Name); got != 0 {
		t.Errorf("the host still keeps %d", got)
	}
}

func TestWithSwap(t *testing.T) {
	vm, _ := newFake(t)
	if err := writeSwapSize(vm.Paths, "agentbox", 6*GiB); err != nil {
		t.Fatal(err)
	}
	st := api.VMStatus{Mode: api.ModeVM, Name: "agentbox", State: api.VMRunning, Swap: &api.VMSwap{Total: 6 * GiB, Used: GiB}}
	withSwap(&st, vm.Paths)
	if *st.Swap != (api.VMSwap{Size: 6 * GiB, Total: 6 * GiB, Used: GiB}) {
		t.Errorf("running: %+v", *st.Swap)
	}
	off := api.VMStatus{Mode: api.ModeVM, Name: "agentbox", State: api.VMOff}
	withSwap(&off, vm.Paths)
	if off.Swap == nil || off.Swap.Size != 6*GiB {
		t.Errorf("off: %+v", off.Swap)
	}
	missing := api.VMStatus{Mode: api.ModeVM, Name: "agentbox", State: api.VMMissing}
	if withSwap(&missing, vm.Paths); missing.Swap != nil {
		t.Errorf("missing: %+v", missing.Swap)
	}
	for sw, want := range map[api.VMSwap]string{
		{}:              "no swap",
		{Size: 8 * GiB}: "has 8GiB of swap.",
		{Size: 8 * GiB, Total: 8 * GiB, Used: GiB}: "1GiB of it in use",
		{Total: 2 * GiB}: "didn't make",
	} {
		if got := describeSwap(sw); !strings.Contains(got, want) {
			t.Errorf("describeSwap(%+v) = %q, want %q", sw, got, want)
		}
	}
}
