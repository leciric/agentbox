package agentrt

import (
	"context"
	"io"
	"maps"
	"net"
	"os"
	"time"

	"agentbox/internal/incus"
)

// Ports is what a runtime whose machines are reached over a network, not
// attached to devices on this host, has instead: a connection to a port on a
// machine's loopback address (its desktop's VNC server, Chromium's DevTools),
// and a unix socket in the machine whose connections come here (the agent's
// socket to AgentBox), which Incus makes with proxy devices.
type Ports interface {
	DialPort(ctx context.Context, name string, port int) (net.Conn, error)
	// ServeSocket listens on the unix socket path in the machine and brings
	// every connection to it here, to one dial makes, until ctx ends or the
	// machine goes.
	ServeSocket(ctx context.Context, name, path string, dial func() (net.Conn, error)) error
}

// Remote is a Runtime of machines somewhere else, which knows which machines
// are its own.
type Remote interface {
	Runtime
	Has(name string) bool
}

// Placed is the Runtime of an AgentBox whose agents' machines run in more
// than one place: each call about a machine goes to Remote when Remote has it,
// and to Local otherwise. Remote's machines lack Local's capabilities, and
// asking for one answers ErrUnsupported.
type Placed struct {
	Local  Runtime
	Remote Remote
}

var (
	_ Runtime   = Placed{}
	_ Devices   = Placed{}
	_ Snapshots = Placed{}
	_ Storage   = Placed{}
)

// on is the runtime name runs on.
func (p Placed) on(name string) Runtime {
	if p.Remote != nil && p.Remote.Has(name) {
		return p.Remote
	}
	return p.Local
}

func (p Placed) remote(name string) bool { return p.Remote != nil && p.Remote.Has(name) }

func (p Placed) Instance(ctx context.Context, name string) (incus.Instance, error) {
	return p.on(name).Instance(ctx, name)
}

// Instances is both runtimes' machines, listed at the same time. Remote
// failing leaves its machines out and fails nothing: Local's are there
// whatever becomes of the network. Whoever knows a machine to be Remote's
// must take its absence for unknown, not for gone.
func (p Placed) Instances(ctx context.Context) ([]incus.Instance, error) {
	return both(ctx, p, Runtime.Instances, func(local, remote []incus.Instance) []incus.Instance {
		return append(local, remote...)
	})
}

// Statuses is both runtimes' machines, as Instances is.
func (p Placed) Statuses(ctx context.Context) (map[string]string, error) {
	return both(ctx, p, Runtime.Statuses, func(local, remote map[string]string) map[string]string {
		out := maps.Clone(local)
		if out == nil {
			out = map[string]string{}
		}
		maps.Copy(out, remote)
		return out
	})
}

// both is list of p's two runtimes at once, joined: Local's alone when
// Remote's fails.
func both[T any](ctx context.Context, p Placed, list func(Runtime, context.Context) (T, error), join func(local, remote T) T) (T, error) {
	if p.Remote == nil {
		return list(p.Local, ctx)
	}
	type answer struct {
		out T
		err error
	}
	remote := make(chan answer, 1)
	go func() {
		out, err := list(p.Remote, ctx)
		remote <- answer{out, err}
	}()
	out, err := list(p.Local, ctx)
	if err != nil {
		return out, err
	}
	if r := <-remote; r.err == nil {
		out = join(out, r.out)
	}
	return out, ctx.Err()
}

func (p Placed) WaitReady(ctx context.Context, name string, timeout time.Duration) (incus.Instance, error) {
	return p.on(name).WaitReady(ctx, name, timeout)
}
func (p Placed) Start(ctx context.Context, name string) error { return p.on(name).Start(ctx, name) }
func (p Placed) Stop(ctx context.Context, name string) error  { return p.on(name).Stop(ctx, name) }
func (p Placed) StopWithin(ctx context.Context, name string, timeout time.Duration) error {
	return p.on(name).StopWithin(ctx, name, timeout)
}
func (p Placed) ForceStop(ctx context.Context, name string) error {
	return p.on(name).ForceStop(ctx, name)
}
func (p Placed) Pause(ctx context.Context, name string) error  { return p.on(name).Pause(ctx, name) }
func (p Placed) Resume(ctx context.Context, name string) error { return p.on(name).Resume(ctx, name) }
func (p Placed) Rename(ctx context.Context, name, to string) error {
	return p.on(name).Rename(ctx, name, to)
}
func (p Placed) Delete(ctx context.Context, name string) error { return p.on(name).Delete(ctx, name) }

func (p Placed) Exec(ctx context.Context, name string, command ...string) (string, error) {
	return p.on(name).Exec(ctx, name, command...)
}
func (p Placed) ExecInput(ctx context.Context, stdin io.Reader, name string, command ...string) (string, error) {
	return p.on(name).ExecInput(ctx, stdin, name, command...)
}
func (p Placed) UserExec(ctx context.Context, name, user, command string, stdin io.Reader, stdout, stderr io.Writer) error {
	return p.on(name).UserExec(ctx, name, user, command, stdin, stdout, stderr)
}
func (p Placed) UserStart(name, user, command string, stderr io.Writer) (*Proc, error) {
	return p.on(name).UserStart(name, user, command, stderr)
}
func (p Placed) UserArgs(name, user, command string, tty bool) []string {
	return p.on(name).UserArgs(name, user, command, tty)
}
func (p Placed) RootArgs(name, command string) []string {
	return p.on(name).RootArgs(name, command)
}

func (p Placed) WriteFile(ctx context.Context, name, path string, content []byte, uid, gid int, mode os.FileMode) error {
	return p.on(name).WriteFile(ctx, name, path, content, uid, gid, mode)
}
func (p Placed) PushFile(ctx context.Context, local, name, file string, mode os.FileMode) error {
	return p.on(name).PushFile(ctx, local, name, file, mode)
}
func (p Placed) PullFile(ctx context.Context, name, file, target string) error {
	return p.on(name).PullFile(ctx, name, file, target)
}
func (p Placed) PullDir(ctx context.Context, name, from, dir string) error {
	return p.on(name).PullDir(ctx, name, from, dir)
}

// devices is name's runtime's Devices.
func (p Placed) devices(name string) Devices {
	if p.remote(name) {
		return DevicesOf(p.Remote)
	}
	return DevicesOf(p.Local)
}

func (p Placed) Devices(ctx context.Context, name string) (map[string]map[string]string, error) {
	return p.devices(name).Devices(ctx, name)
}
func (p Placed) AddDevice(ctx context.Context, name, device, kind string, options ...string) error {
	return p.devices(name).AddDevice(ctx, name, device, kind, options...)
}
func (p Placed) RemoveDevice(ctx context.Context, name, device string) error {
	return p.devices(name).RemoveDevice(ctx, name, device)
}
func (p Placed) Details(ctx context.Context, name string) (incus.Details, error) {
	return p.devices(name).Details(ctx, name)
}
func (p Placed) Config(ctx context.Context, name string) (map[string]string, error) {
	return p.devices(name).Config(ctx, name)
}
func (p Placed) SetConfig(ctx context.Context, name string, pairs ...string) error {
	return p.devices(name).SetConfig(ctx, name, pairs...)
}
func (p Placed) UnsetConfig(ctx context.Context, name, key string) error {
	return p.devices(name).UnsetConfig(ctx, name, key)
}
func (p Placed) Edit(ctx context.Context, name string, edits ...incus.Edit) error {
	return p.devices(name).Edit(ctx, name, edits...)
}

// snapshots is name's runtime's Snapshots.
func (p Placed) snapshots(name string) Snapshots {
	if p.remote(name) {
		return SnapshotsOf(p.Remote)
	}
	return SnapshotsOf(p.Local)
}

func (p Placed) Snapshots(ctx context.Context, name string) ([]incus.Snapshot, error) {
	return p.snapshots(name).Snapshots(ctx, name)
}
func (p Placed) HasSnapshot(ctx context.Context, name, snapshot string) (bool, error) {
	return p.snapshots(name).HasSnapshot(ctx, name, snapshot)
}
func (p Placed) CreateSnapshot(ctx context.Context, name, snapshot string) error {
	return p.snapshots(name).CreateSnapshot(ctx, name, snapshot)
}
func (p Placed) RestoreSnapshot(ctx context.Context, name, snapshot string) error {
	return p.snapshots(name).RestoreSnapshot(ctx, name, snapshot)
}
func (p Placed) DeleteSnapshot(ctx context.Context, name, snapshot string) error {
	return p.snapshots(name).DeleteSnapshot(ctx, name, snapshot)
}

// Copy makes name from source on Local: a pool's machines are made by
// placing them, never copied.
func (p Placed) Copy(ctx context.Context, source, name string) error {
	return SnapshotsOf(p.Local).Copy(ctx, source, name)
}

// Storage is Local's: a pool's machines have no disk here to measure.
func (p Placed) VolumeUsage(ctx context.Context, pool, name string) (int64, error) {
	if p.remote(name) {
		return 0, Unsupported("storage")
	}
	return StorageOf(p.Local).VolumeUsage(ctx, pool, name)
}
func (p Placed) PoolSpace(ctx context.Context, pool string) (int64, int64, error) {
	return StorageOf(p.Local).PoolSpace(ctx, pool)
}

// PortsOf is name's runtime's Ports, when it has them: ok is false for a
// machine whose runtime reaches it through devices instead.
func PortsOf(rt Runtime, name string) (Ports, bool) {
	if p, ok := rt.(Placed); ok {
		rt = p.on(name)
	}
	ports, ok := rt.(Ports)
	return ports, ok
}

// IsRemote reports whether name runs on a Placed runtime's Remote.
func IsRemote(rt Runtime, name string) bool {
	p, ok := rt.(Placed)
	return ok && p.remote(name)
}
