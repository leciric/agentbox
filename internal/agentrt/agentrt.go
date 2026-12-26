// Package agentrt is what runs agents' machines, as agent.Manager sees it: a
// Runtime that starts and stops a machine, runs commands in it and moves files
// in and out, and, when it can, the optional capabilities Incus has —
// devices and configuration, snapshots, and storage.
//
// Incus (incus.go) is the one Runtime today. The interface is cut so that a
// machine with no Incus behind it — a runner pod that dials back through the
// hub — can be one too: it names a machine by a string, speaks the plain data
// types of internal/incus (Instance, Snapshot, Details, ExitError and
// ErrNotFound carry no connection to Incus), and leaves out what only a host
// with Incus on it has. A runtime without Devices, Snapshots or Storage just
// doesn't implement them; DevicesOf, SnapshotsOf and StorageOf give callers a
// stand-in that answers ErrUnsupported, so nothing that asks can crash.
package agentrt

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"agentbox/internal/incus"
	"agentbox/internal/runnerapi"
)

// Runtime runs agents' machines: every runtime has these.
type Runtime interface {
	Lifecycle
	Exec
	Files
}

// Lifecycle is a machine's existence and state.
//
// A machine is named by the string its runtime knows it by (an agent's
// Instance). Instance fails with an error wrapping ErrNotFound for a machine
// that isn't there, which is how callers tell that from failing to ask.
type Lifecycle interface {
	// Instance is the machine name: its status (Running, Stopped, Frozen…),
	// and, while it runs, what it uses. Config and Devices are filled in only
	// by a runtime with Devices.
	Instance(ctx context.Context, name string) (incus.Instance, error)
	// Instances is every machine this runtime has, agents' or not. One it
	// has but can't ask about now is there too, as last known and marked
	// Unreachable.
	Instances(ctx context.Context) ([]incus.Instance, error)
	// Statuses is each machine's status, by name, which is cheaper to ask
	// than Instances.
	Statuses(ctx context.Context) (map[string]string, error)
	// WaitReady waits, up to timeout, until the machine name runs and can
	// run commands, and returns it.
	WaitReady(ctx context.Context, name string, timeout time.Duration) (incus.Instance, error)

	Start(ctx context.Context, name string) error
	// Stop stops the machine, waiting for it to shut down cleanly.
	Stop(ctx context.Context, name string) error
	// StopWithin is Stop, failing when the machine hasn't stopped within
	// timeout.
	StopWithin(ctx context.Context, name string, timeout time.Duration) error
	// ForceStop stops the machine at once.
	ForceStop(ctx context.Context, name string) error
	// Pause freezes the machine's processes where they are; Resume lets them
	// go on.
	Pause(ctx context.Context, name string) error
	Resume(ctx context.Context, name string) error
	Rename(ctx context.Context, name, to string) error
	// Delete removes the machine, stopping it first.
	Delete(ctx context.Context, name string) error
}

// Exec runs commands in a machine.
//
// A command that exits with a status other than 0 fails with an error
// incus.ExitCode reads (anything with an ExitCode() int, such as
// *incus.ExitError).
type Exec interface {
	// Exec runs command as root and returns its stdout. It fails with the
	// command's stderr.
	Exec(ctx context.Context, name string, command ...string) (string, error)
	// ExecInput is Exec with stdin, which the command reads with no terminal
	// in the way.
	ExecInput(ctx context.Context, stdin io.Reader, name string, command ...string) (string, error)
	// UserExec runs a bash command in a login shell of user.
	UserExec(ctx context.Context, name, user, command string, stdin io.Reader, stdout, stderr io.Writer) error
	// UserStart starts what UserExec would run and returns while it runs,
	// with its stdin and stdout; what it writes to stderr goes to stderr.
	UserStart(name, user, command string, stderr io.Writer) (*Proc, error)
	// UserArgs is the command line, run on this machine, that runs command
	// as UserExec does, attached to the terminal it runs in when tty is set,
	// and with plain pipes otherwise.
	UserArgs(name, user, command string, tty bool) []string
	// RootArgs is the command line, run on this machine, that runs the bash
	// command as root in the machine, with plain pipes: what carries a byte
	// stream to a process in it (the sshd agentbox ssh-proxy starts).
	RootArgs(name, command string) []string
}

// Proc is a command running in a machine, which UserStart started.
type Proc struct {
	Stdin  io.WriteCloser
	Stdout io.ReadCloser
	Running
}

// Running is a command that runs: Wait waits for it to end and returns how it
// ended, and Kill ends it.
type Running interface {
	Wait() error
	Kill()
}

// Files moves files in and out of a machine.
type Files interface {
	// WriteFile writes content to path in the machine, owned by uid:gid with
	// mode.
	WriteFile(ctx context.Context, name, path string, content []byte, uid, gid int, mode os.FileMode) error
	// PushFile copies the local file into the machine as file, with mode.
	PushFile(ctx context.Context, local, name, file string, mode os.FileMode) error
	// PullFile copies file out of the machine to the local path target.
	PullFile(ctx context.Context, name, file, target string) error
	// PullDir copies the directory from out of the machine into the local
	// directory dir.
	PullDir(ctx context.Context, name, from, dir string) error
}

// Devices is what a runtime that attaches things to its machines from the
// host has (Incus): devices — the worktree's mounts, the proxies to AgentBox's
// sockets, a GPU — and configuration keys, its limits and what a machine
// records about itself. Incus keeps both in a machine's configuration, which
// Details reads at once.
type Devices interface {
	// Devices are the machine's own devices, by name, each its options.
	Devices(ctx context.Context, name string) (map[string]map[string]string, error)
	// AddDevice adds a device of kind, its options key=value pairs.
	AddDevice(ctx context.Context, name, device, kind string, options ...string) error
	RemoveDevice(ctx context.Context, name, device string) error
	// Details are the machine's configuration and devices.
	Details(ctx context.Context, name string) (incus.Details, error)
	// Config is the machine's own configuration.
	Config(ctx context.Context, name string) (map[string]string, error)
	// SetConfig sets key=value pairs on the machine.
	SetConfig(ctx context.Context, name string, pairs ...string) error
	UnsetConfig(ctx context.Context, name, key string) error
	// Edit makes several of these changes in one call, all of them or none.
	Edit(ctx context.Context, name string, edits ...incus.Edit) error
}

// Snapshots is what a runtime that keeps a machine's state to go back to,
// and makes machines from it, has.
type Snapshots interface {
	Snapshots(ctx context.Context, name string) ([]incus.Snapshot, error)
	HasSnapshot(ctx context.Context, name, snapshot string) (bool, error)
	CreateSnapshot(ctx context.Context, name, snapshot string) error
	RestoreSnapshot(ctx context.Context, name, snapshot string) error
	DeleteSnapshot(ctx context.Context, name, snapshot string) error
	// Copy makes the machine name from source, a machine or one of its
	// snapshots ("machine/snapshot").
	Copy(ctx context.Context, source, name string) error
}

// Storage is what a runtime that keeps its machines' disks in a pool of its
// own, and can measure them, has.
type Storage interface {
	// VolumeUsage is how many bytes the machine name's disk in pool uses.
	VolumeUsage(ctx context.Context, pool, name string) (int64, error)
	// PoolSpace is how much of pool is used, and its size, in bytes.
	PoolSpace(ctx context.Context, pool string) (used, total int64, err error)
}

// ErrNotFound is what a runtime answers, wrapped, about a machine it doesn't
// have. It is incus.ErrNotFound, so either matches with errors.Is.
var ErrNotFound = incus.ErrNotFound

// ErrUnreachable is what a runtime whose machines are somewhere else answers,
// wrapped, when it can't be asked about one now: the network or the hub in
// between is down. The machine may well be running, so nothing may stop,
// replace or remove an agent over it. A list has such machines marked
// incus.Instance.Unreachable instead.
var ErrUnreachable = errors.New("it can't be reached right now")

// ErrUnsupported matches, with errors.Is, what a runtime answers when its
// machines lack a capability (Unsupported), as the stand-ins from DevicesOf,
// SnapshotsOf and StorageOf do. errors.ErrUnsupported matches it too.
var ErrUnsupported = errors.New("agents' machines here can't do that")

// Unsupported is the error for a runtime whose machines lack capability, such
// as "snapshots".
func Unsupported(capability string) error { return unsupportedError(capability) }

type unsupportedError string

func (e unsupportedError) Error() string { return "agents' machines here have no " + string(e) }

func (e unsupportedError) Is(target error) bool {
	return target == ErrUnsupported || target == errors.ErrUnsupported
}

// DevicesOf is rt's Devices, or, when it has none, a Devices whose every call
// fails with ErrUnsupported.
func DevicesOf(rt Runtime) Devices {
	if d, ok := rt.(Devices); ok {
		return d
	}
	return unsupported{"devices"}
}

// SnapshotsOf is rt's Snapshots, or, when it has none, a Snapshots whose every
// call fails with ErrUnsupported.
func SnapshotsOf(rt Runtime) Snapshots {
	if s, ok := rt.(Snapshots); ok {
		return s
	}
	return unsupported{"snapshots"}
}

// StorageOf is rt's Storage, or, when it has none, a Storage whose every call
// fails with ErrUnsupported.
func StorageOf(rt Runtime) Storage {
	if s, ok := rt.(Storage); ok {
		return s
	}
	return unsupported{"storage"}
}

// unsupported stands in for a capability a runtime lacks.
type unsupported struct{ capability string }

func (u unsupported) err() error { return Unsupported(u.capability) }

func (u unsupported) Devices(context.Context, string) (map[string]map[string]string, error) {
	return nil, u.err()
}
func (u unsupported) AddDevice(context.Context, string, string, string, ...string) error {
	return u.err()
}
func (u unsupported) RemoveDevice(context.Context, string, string) error { return u.err() }
func (u unsupported) Details(context.Context, string) (incus.Details, error) {
	return incus.Details{}, u.err()
}
func (u unsupported) Config(context.Context, string) (map[string]string, error) {
	return nil, u.err()
}
func (u unsupported) SetConfig(context.Context, string, ...string) error { return u.err() }
func (u unsupported) UnsetConfig(context.Context, string, string) error  { return u.err() }
func (u unsupported) Edit(context.Context, string, ...incus.Edit) error  { return u.err() }

func (u unsupported) Snapshots(context.Context, string) ([]incus.Snapshot, error) {
	return nil, u.err()
}
func (u unsupported) HasSnapshot(context.Context, string, string) (bool, error) {
	return false, u.err()
}
func (u unsupported) CreateSnapshot(context.Context, string, string) error  { return u.err() }
func (u unsupported) RestoreSnapshot(context.Context, string, string) error { return u.err() }
func (u unsupported) DeleteSnapshot(context.Context, string, string) error  { return u.err() }
func (u unsupported) Copy(context.Context, string, string) error            { return u.err() }

func (u unsupported) VolumeUsage(context.Context, string, string) (int64, error) {
	return 0, u.err()
}
func (u unsupported) PoolSpace(context.Context, string) (int64, int64, error) {
	return 0, 0, u.err()
}

// Reported is a runtime whose machines measure what they use themselves and
// report it, as a pool's runner does of its pod: nothing on this host can read
// their cgroups. Has says whether name is one of them.
type Reported interface {
	Has(name string) bool
	// Usage is name's latest report, taken no longer than maxAge ago when it
	// can be: an older one is asked for again.
	Usage(ctx context.Context, name string, maxAge time.Duration) (runnerapi.Usage, error)
}

// ReportedOf is rt's Reported, or nil when no machine of rt reports its own.
func ReportedOf(rt Runtime) Reported {
	if p, ok := rt.(Placed); ok {
		rt = p.Remote
	}
	if r, ok := rt.(Reported); ok {
		return r
	}
	return nil
}
