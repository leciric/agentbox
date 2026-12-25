package cli

import (
	"strings"
	"testing"

	"agentbox/internal/api"
)

func TestMachineStateSaysWhenItIsOnlyTheLastKnown(t *testing.T) {
	t.Parallel()
	if got := machineState(api.Agent{State: "running"}); got != "running" {
		t.Errorf("reachable = %q", got)
	}
	if got := machineState(api.Agent{State: "running", Unreachable: true}); !strings.Contains(got, "last known") {
		t.Errorf("unreachable = %q, want it said to be the last known", got)
	}
}
