package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentbox/internal/incus"
	"agentbox/internal/runnerapi"
	"agentbox/internal/state"
)

type fakeReported map[string]runnerapi.Usage

func (f fakeReported) Has(name string) bool { _, ok := f[name]; return ok || name == "broken" }
func (f fakeReported) Usage(_ context.Context, name string, _ time.Duration) (runnerapi.Usage, error) {
	if u, ok := f[name]; ok {
		return u, nil
	}
	return runnerapi.Usage{}, errors.New("no answer")
}

func TestReadPodsAndWithPod(t *testing.T) {
	if got := readPods(context.Background(), nil, []state.Agent{{Instance: "a"}}); len(got) != 0 {
		t.Fatalf("no runtime = %v", got)
	}
	rt := fakeReported{"pod": {CPUUsec: 5, Memory: 7, Processes: 3}}
	got := readPods(context.Background(), rt, []state.Agent{{Instance: "pod"}, {Instance: "local"}, {Instance: "broken"}, {}})
	if len(got) != 1 || got["pod"].Memory != 7 {
		t.Fatalf("pods = %v", got)
	}
	inst := withPod(incus.Instance{Name: "pod", Status: "Running"}, got["pod"])
	if inst.State == nil || inst.State.CPU.Usage != 5000 || inst.State.Memory.Usage != 7 || inst.State.Processes != 3 {
		t.Fatalf("instance = %+v", inst.State)
	}
	if stopped := withPod(incus.Instance{Status: "Starting"}, got["pod"]); stopped.State != nil {
		t.Fatal("a machine that isn't running got a state")
	}
}
