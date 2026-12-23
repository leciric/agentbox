// Package testguard keeps a test binary off the machine it runs on. Tests are
// run anywhere: in CI, on an agent's machine, and in a project chat's shell,
// which is in AgentBox's VM beside the installation the user works with. On 23
// Dec 2026 the tests' daemons, run there, killed two project chats, deleted
// Claude Code and emptied the package caches.
//
// It is on in every test binary that links a package which could reach the
// machine (hostos, paths, incus, hostsetup and what imports them), without the
// test asking for it. A package that reaches it without one of those imports
// this one itself:
//
//   - the variables AgentBox's front end sets in the VM (which machine this
//     is, where the user's worktrees and media are, the daemon's socket) are
//     cleared, so a test starts as on a machine with no AgentBox. One that is
//     about the VM sets its own, with t.Setenv;
//   - Incus's socket is one that isn't there;
//   - fixed paths of the machine's, given through Path, are ones that aren't
//     there: its cgroups, the agents' disk's mount and the files that say this
//     is the VM;
//   - hostos.Sudo refuses.
//
// The builds that are about the real machine (the tags integration,
// chvintegration and pressurelab) are let through, except in AgentBox's VM,
// where nothing lifts it.
package testguard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// env marks what a guarded test starts, so a test binary started again as a
// command keeps the variables the test gave it, and an agentbox built and run
// by a test is guarded too.
const env = "AGENTBOX_TEST_GUARD"

// missing is a directory nothing makes.
const missing = "/nonexistent/agentbox-test"

// Err is what a guarded test is refused with.
var Err = errors.New("this is a test: it must not change the machine it runs on (internal/testguard)")

// theirs are the variables of the installation a test may be run beside.
var theirs = []string{
	"AGENTBOX_HOST_OS", "AGENTBOX_HOST_HOME", "AGENTBOX_VM_DISKS",
	"AGENTBOX_SOCKET", "AGENTBOX_WORKTREES", "AGENTBOX_SHARED_WORKTREES", "AGENTBOX_MEDIA",
}

// vmMarkers are in AgentBox's VMs and nowhere else (hostos.markers).
var vmMarkers = []string{"/etc/agentbox/vm", "/etc/agentbox/host-guard.nft"}

var on = guard()

func guard() bool {
	if os.Getenv(env) != "" {
		return true
	}
	if !testing.Testing() || (realMachine && !inVM(os.Getenv, vmMarkers)) {
		return false
	}
	for _, name := range theirs {
		_ = os.Unsetenv(name)
	}
	_ = os.Setenv("INCUS_SOCKET", Missing("incus.socket"))
	_ = os.Setenv(env, "1")
	return true
}

func inVM(getenv func(string) string, markers []string) bool {
	if getenv("AGENTBOX_HOST_OS") != "" {
		return true
	}
	for _, m := range markers {
		if _, err := os.Stat(m); err == nil {
			return true
		}
	}
	// WSL2's kernel, which a distro of AgentBox's own is one with.
	release, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.Contains(strings.ToLower(string(release)), "microsoft")
}

// On reports whether this process is a guarded test, or was started by one.
func On() bool { return on }

// Path is real, a fixed path of this machine's, or one that isn't there while
// the guard is on.
func Path(real string) string {
	if !on {
		return real
	}
	return Missing(real)
}

// Missing is a path that isn't there, named after name.
func Missing(name string) string { return filepath.Join(missing, name) }
