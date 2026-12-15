package incus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// While Health says Incus isn't answering, every call fails at once, without
// asking it, and says why; Probe still asks.
func TestHealthFailsCallsAtOnce(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	c := fakeIncus(t, `echo "$*" >> `+calls+`
case "$1" in list) echo '[]' ;; esac`)
	c.Health = new(Health)
	ctx := context.Background()

	c.Health.SetNotAnswering("it hasn't answered since 02:41:54")
	for name, call := range map[string]func() error{
		"Ping":      func() error { return c.Ping(ctx) },
		"Instances": func() error { _, err := c.Instances(ctx); return err },
		"Start":     func() error { return c.Start(ctx, "ab-agent-01") },
	} {
		err := call()
		if !errors.Is(err, ErrNotAnswering) || !strings.Contains(err.Error(), "since 02:41:54") {
			t.Errorf("%s = %v, want ErrNotAnswering and why", name, err)
		}
	}
	if b, _ := os.ReadFile(calls); len(b) != 0 {
		t.Errorf("Incus was asked: %s", b)
	}
	if err := c.Probe(ctx); err != nil {
		t.Errorf("Probe = %v", err)
	}

	c.Health.SetNotAnswering("")
	if _, err := c.Instances(ctx); err != nil {
		t.Errorf("after the mark is cleared: %v", err)
	}
	// A Client without Health is never gated.
	if err := (Client{Bin: c.Bin}).Ping(ctx); err != nil {
		t.Error(err)
	}
}

// A Client with Absent set asks nothing, not even with Probe, and every call
// says why there is no Incus.
func TestAbsentFailsEveryCall(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	c := fakeIncus(t, `echo "$*" >> `+calls)
	c.Absent = "not on an AgentBox server"
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"Ping":     func() error { return c.Ping(ctx) },
		"Probe":    func() error { return c.Probe(ctx) },
		"Start":    func() error { return c.Start(ctx, "ab-agent-01") },
		"Instance": func() error { _, err := c.Instance(ctx, "ab-agent-01"); return err },
	} {
		if err := call(); !errors.Is(err, ErrAbsent) || !strings.Contains(err.Error(), "AgentBox server") {
			t.Errorf("%s = %v, want ErrAbsent and why", name, err)
		}
	}
	if c.Reachable() {
		t.Error("Reachable = true")
	}
	// With no Incus there are no machines in it, which isn't an error: the
	// daemon lists a pool's beside them.
	if list, err := c.Instances(ctx); err != nil || len(list) != 0 {
		t.Errorf("Instances = %v, %v; want none", list, err)
	}
	if st, err := c.Statuses(ctx); err != nil || len(st) != 0 {
		t.Errorf("Statuses = %v, %v; want none", st, err)
	}
	if b, _ := os.ReadFile(calls); len(b) != 0 {
		t.Errorf("Incus was asked: %s", b)
	}
}
