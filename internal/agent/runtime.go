package agent

import (
	"context"

	"agentbox/internal/agentrt"
	"agentbox/internal/image"
	"agentbox/internal/incus"
)

// devices is m.Runtime's devices and configuration: the worktree's mounts,
// the proxies to AgentBox's sockets, the GPU, limits. On a runtime without
// them every call fails with agentrt.ErrUnsupported.
func (m *Manager) devices() agentrt.Devices { return agentrt.DevicesOf(m.Runtime) }

// snapshots is m.Runtime's snapshots, which checkpoints and project bases are,
// and which new machines are copied from. On a runtime without them every
// call fails with agentrt.ErrUnsupported.
func (m *Manager) snapshots() agentrt.Snapshots { return agentrt.SnapshotsOf(m.Runtime) }

// storage is m.Runtime's storage pool, which disk usage is measured in. On a
// runtime without one every call fails with agentrt.ErrUnsupported.
func (m *Manager) storage() agentrt.Storage { return agentrt.StorageOf(m.Runtime) }

// hasDevices reports whether m.Runtime attaches devices to its machines: what
// only keeps a machine's devices as they should be (the GPU, the old limits)
// has nothing to do on one that doesn't.
func (m *Manager) hasDevices() bool {
	_, ok := m.Runtime.(agentrt.Devices)
	return ok
}

// hasSnapshots reports whether m.Runtime's machines take snapshots.
func (m *Manager) hasSnapshots() bool {
	_, ok := m.Runtime.(agentrt.Snapshots)
	return ok
}

// incusClient is the Incus behind m.Runtime, for the base image machines are
// copied from (internal/image), which only machines that are Incus instances
// have.
func (m *Manager) incusClient() (incus.Client, error) {
	if c, ok := agentrt.IncusOf(m.Runtime); ok {
		return c, nil
	}
	return incus.Client{}, agentrt.Unsupported("base image")
}

// baseReady is image.Ready: whether the base image is there to copy.
func (m *Manager) baseReady(ctx context.Context) (bool, error) {
	inc, err := m.incusClient()
	if err != nil {
		return false, err
	}
	return image.Ready(ctx, inc)
}

// installedBuild is image.InstalledBuild: what the base image was built with.
func (m *Manager) installedBuild(ctx context.Context) (image.Installed, error) {
	inc, err := m.incusClient()
	if err != nil {
		return image.Installed{}, err
	}
	return image.InstalledBuild(ctx, inc)
}

// An incusStep is one change to an instance, made later: steps are worked out
// from what an instance has, then made one after another.
type incusStep func(context.Context, stepRuntime) error

// stepRuntime is what incusSteps change a machine through: its devices and
// configuration, and copies of snapshots. What m.Runtime lacks answers
// agentrt.ErrUnsupported (forSteps).
type stepRuntime interface {
	agentrt.Runtime
	agentrt.Devices
	agentrt.Snapshots
}

// forSteps is m.Runtime as a stepRuntime.
func (m *Manager) forSteps() stepRuntime {
	return withCapabilities{m.Runtime, m.devices(), m.snapshots()}
}

type (
	deviceCapability   = agentrt.Devices
	snapshotCapability = agentrt.Snapshots
)

// withCapabilities is a Runtime with its Devices and Snapshots, or their
// stand-ins.
type withCapabilities struct {
	agentrt.Runtime
	deviceCapability
	snapshotCapability
}

// editsOf gathers what steps change of a machine's devices and configuration,
// for one Edit to make at once rather than a call for each.
func (m *Manager) editsOf(ctx context.Context, steps []incusStep) ([]incus.Edit, error) {
	g := &gatherEdits{stepRuntime: m.forSteps()}
	for _, step := range steps {
		if err := step(ctx, g); err != nil {
			return nil, err
		}
	}
	return g.edits, nil
}

// gatherEdits is a stepRuntime that keeps the changes steps make instead of
// making them.
type gatherEdits struct {
	stepRuntime
	edits []incus.Edit
}

func (g *gatherEdits) AddDevice(_ context.Context, _, device, kind string, options ...string) error {
	g.edits = append(g.edits, incus.AddDeviceEdit(device, kind, options...))
	return nil
}

func (g *gatherEdits) RemoveDevice(_ context.Context, _, device string) error {
	g.edits = append(g.edits, incus.RemoveDeviceEdit(device))
	return nil
}

func (g *gatherEdits) SetConfig(_ context.Context, _ string, pairs ...string) error {
	g.edits = append(g.edits, incus.SetConfigEdit(pairs...))
	return nil
}

func (g *gatherEdits) UnsetConfig(_ context.Context, _, key string) error {
	g.edits = append(g.edits, incus.UnsetConfigEdit(key))
	return nil
}
