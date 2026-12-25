package agent_test

import (
	"context"
	"strings"
	"testing"

	"agentbox/internal/agent"
	"agentbox/internal/api"
)

// An untrusted agent's machine is made in the order every machine is: the package
// caches are never mounted, not even until it has booted, and the project's
// memory is never searched for it.
func TestAnUntrustedAgentsMachineIsMadeWithoutWhatIsShared(t *testing.T) {
	for _, untrusted := range []*api.UntrustedPull{nil, stranger} {
		inc, log := loggingIncus(t, createScript)
		f := setup(t, inc)
		shared := t.TempDir()
		f.m.PackageCacheDir = func(context.Context) string { return shared }
		read := false
		f.m.SetReadingMemory(func() { read = true })
		if _, err := f.m.Create(context.Background(), "hello-stack", agent.CreateOptions{AI: "none", Untrusted: untrusted}); err != nil {
			t.Fatal(err)
		}
		calls := strings.Join(log(), "\n")
		if mounted := strings.Contains(calls, shared); mounted != (untrusted == nil) {
			t.Errorf("untrusted %v: the package caches were mounted: %v", untrusted != nil, mounted)
		}
		if read != (untrusted == nil) {
			t.Errorf("untrusted %v: the project's memory was read: %v", untrusted != nil, read)
		}
	}
}
