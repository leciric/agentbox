package agent

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A setup waiting for another one of the same machine gives up with its own
// context, and the lock is there for the next once it is let go of.
func TestLockMachineGivesUpWithItsContext(t *testing.T) {
	t.Parallel()
	const machine = "ab-lock-test-agent-01"
	unlock, err := lockMachine(context.Background(), machine)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := lockMachine(ctx, machine); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("lockMachine() of a held machine = %v, want its deadline", err)
	}
	other, err := lockMachine(context.Background(), machine+"-other")
	if err != nil {
		t.Errorf("lockMachine() of another machine = %v", err)
	} else {
		other()
	}
	unlock()
	again, err := lockMachine(context.Background(), machine)
	if err != nil {
		t.Fatalf("lockMachine() once let go of = %v", err)
	}
	again()
}
