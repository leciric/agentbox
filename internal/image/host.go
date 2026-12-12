package image

import (
	"context"
	"io"

	"agentbox/internal/hostincus"
	"agentbox/internal/incus"
)

// HostError is Incus missing what agents need, which EnsureHost couldn't make.
type HostError = hostincus.HostError

// EnsureHost makes sure Incus has what the image and every agent made from it
// are created with — a storage pool, incusbr0, the default profile's root disk
// and eth0 — making what host setup should have and didn't (hostincus).
func EnsureHost(ctx context.Context, inc incus.Client, log io.Writer) error {
	return hostincus.Ensure(ctx, inc, log)
}
