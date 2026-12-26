package hostos

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync/atomic"

	"agentbox/internal/testguard"
)

// Whose the VM is. AgentBox's VM belongs to one daemon, the installation's:
// its agents' disk, its shared cgroups, its Incus's settings and its root.
// Another daemon in the VM (a test's, or one started by hand with a data
// directory of its own) has only its data directory. Which one a daemon is,
// package daemon decides (daemon/vmowner.go); nothing is the owner until it
// says so, so whatever doesn't ask is refused rather than let through.

var vmOwner atomic.Bool

// SetVMOwner says whether this process is the VM's own daemon. Only package
// daemon calls it, once it holds that daemon's lock, and tests, for which it
// opens nothing: Sudo refuses them all the same (internal/testguard).
func SetVMOwner(own bool) { vmOwner.Store(own) }

// OwnsVM reports whether this process is the daemon of the installation whose
// VM it runs in. False outside a VM.
func OwnsVM() bool { return InVM() && vmOwner.Load() }

// ErrNotVMOwner is what a process in AgentBox's VM that isn't its own daemon
// is refused with.
var ErrNotVMOwner = errors.New("this isn't the VM's own AgentBox daemon, so it leaves the VM as it is")

// MachineWide is nil when this process may change what everything on this
// machine shares, and why not otherwise: in AgentBox's VM only its own daemon
// may, and a test never.
func MachineWide() error {
	switch {
	case testguard.On():
		return testguard.Err
	case InVM() && !OwnsVM():
		return ErrNotVMOwner
	}
	return nil
}

// Sudo is a command run as root, never asking for a password. Every sudo
// AgentBox runs on its own machine is made here: one MachineWide refuses fails
// with that as it starts.
func Sudo(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "sudo", append([]string{"-n"}, args...)...)
	if err := MachineWide(); err != nil {
		cmd.Err = err
	}
	return cmd
}

// Cgroups is where cgroup2 is mounted; in a test, a directory that isn't there.
var Cgroups = testguard.Path(sysCgroups)

const sysCgroups = "/sys/fs/cgroup"

// MayWrite is MachineWide for a file of the kernel's, whose files are the
// machine's (its cgroups, disks and sysctls), and nil for any other.
func MayWrite(path string) error {
	if strings.HasPrefix(path, "/sys/") || strings.HasPrefix(path, "/proc/sys/") {
		return MachineWide()
	}
	return nil
}
