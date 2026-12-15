package incus

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync/atomic"
	"time"

	incusclient "github.com/lxc/incus/v7/client"
)

// An Incus that has died while systemd still holds its socket (incus.service
// stuck starting, say) accepts every connection and answers none: each call
// waits until its context ends, and a call with no deadline waits forever. So
// the daemon watches Incus (daemon/incuswatch.go), and while it finds it not
// answering it says so in the Client's Health, and every call fails at once with
// ErrNotAnswering, and why, instead of joining the wait.

// ErrNotAnswering is what every Incus call returns while Incus is marked as
// not answering.
var ErrNotAnswering = errors.New("Incus isn't answering")

// ErrAbsent is what every Incus call returns on a machine that has none
// (Client.Absent).
var ErrAbsent = errors.New("there is no Incus here")

// Health is whether Incus answers, as the daemon's watch last found it.
type Health struct{ why atomic.Pointer[string] }

// SetNotAnswering marks Incus as not answering, for why; an empty why clears
// the mark.
func (h *Health) SetNotAnswering(why string) {
	if why == "" {
		h.why.Store(nil)
		return
	}
	h.why.Store(&why)
}

// notAnsweringErr is the error calls fail with now, if any.
func (c Client) notAnsweringErr() error {
	if c.Absent != "" {
		return fmt.Errorf("%w: %s", ErrAbsent, c.Absent)
	}
	if c.Health == nil {
		return nil
	}
	if why := c.Health.why.Load(); why != nil {
		return fmt.Errorf("%w: %s", ErrNotAnswering, *why)
	}
	return nil
}

// Probe is Ping past the mark: how the watch finds out whether Incus answers
// again. It asks on a connection of its own, made for this probe, rather than
// the shared one: Ping goes through do and server, which fail at once while
// the mark is set, so a probe made that way never reached Incus again, and
// the watch, finding it still "not answering", went on to restart a healthy
// incus.service every few minutes (2026-10-11). Connecting reads /1.0, which
// is the probe; a fresh one also means nothing the shared connection holds
// can keep it failing.
func (c Client) Probe(ctx context.Context) error {
	args := []string{"query", "/1.0"}
	if c.Absent != "" {
		return c.fail(args, c.notAnsweringErr())
	}
	if c.cli() {
		_, err := c.runUnchecked(ctx, nil, args...)
		return err
	}
	if _, err := exec.LookPath(c.Path()); err != nil {
		return c.fail(args, err)
	}
	s, err := incusclient.ConnectIncusUnixWithContext(ctx, "", &incusclient.ConnectionArgs{
		UserAgent:     "agentbox",
		SkipGetEvents: true,
	})
	if err != nil {
		return c.fail(args, err)
	}
	s.Disconnect()
	return nil
}

// connectTimeout bounds making the shared connection, which holds the lock
// every other call waits on: a caller with no deadline would otherwise keep
// them all waiting on an Incus that doesn't answer.
const connectTimeout = 10 * time.Second
