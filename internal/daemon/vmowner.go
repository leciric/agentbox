package daemon

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"agentbox/internal/hostos"
	"agentbox/internal/paths"
	"agentbox/internal/testguard"
)

// Whose the VM is (hostos.OwnsVM). AgentBox's VM is one installation's, and
// so is what its daemon does to the whole of it: the agents' disk its data
// moves to (pooldata.go), the shared cgroups it sweeps and limits
// (sharedmemory.go), Incus, its base image and its bridge, the disks' trims,
// the memory of everything in it. Being in the VM used to be taken for being
// that daemon, but any agentbox run there is in it. On 23 Dec 2026 the test
// daemons of `go test ./internal/daemon ./internal/cli`, started from a project
// chat's shell, moved their empty data directories over the installation's,
// deleting its AI tools, cleared its package caches, and killed the chats of
// the daemon the user was working with.
//
// The rule: the VM's own daemon is the one on the default data directory of
// the user it runs as, by their passwd entry. HOME and XDG_DATA_HOME, which a
// test or a second daemon sets, don't count, and every front end starts the
// daemon that way. It holds a lock in that directory while it runs, whatever
// socket it was given, so there is one.
//
// Any other daemon in the VM is a guest: it works on its own data directory,
// and leaves the rest of the VM as it is.

// vmGuest is why this daemon isn't the VM's own, "" when it is or when there
// is no VM.
func vmGuest(cfg Config) string {
	if !hostos.InVM() {
		return ""
	}
	if cfg.PoolOnly != "" {
		return "it is an AgentBox server's"
	}
	if err := ownsInstallation(cfg.Paths.Data); err != nil {
		return err.Error()
	}
	return ""
}

// ownsInstallation is nil when data is the data directory of the installation
// this VM is for. Tests replace it; for theirs it never is.
var ownsInstallation = func(data string) error {
	if testguard.On() {
		return testguard.Err
	}
	uid := os.Getuid()
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return fmt.Errorf("the VM has no user %d: %w", uid, err)
	}
	disk := -1
	if poolMounted() {
		disk = dirOwner(poolDataMount)
	}
	return installationOf(data, uid, u.HomeDir, disk)
}

// installationOf is ownsInstallation for a daemon running as uid, whose passwd
// entry says home, with disk the user the agents' disk's data belongs to (-1
// when it isn't mounted).
func installationOf(data string, uid int, home string, disk int) error {
	if uid == 0 {
		return errors.New("it runs as root, and the VM's own daemon runs as the VM's user")
	}
	want := filepath.Join(home, ".local", "share", "agentbox")
	if resolveDir(data) != resolveDir(want) {
		return fmt.Errorf("its data is in %s, and the VM's own AgentBox keeps its in %s", data, want)
	}
	// Root's: mounted, and not given to its user yet (mountPoolDataScript).
	if disk > 0 && disk != uid {
		return fmt.Errorf("the VM's AgentBox data on %s belongs to user %d, and this daemon runs as %d", poolDataMount, disk, uid)
	}
	return nil
}

// resolveDir is dir with no symlink in it, as far as it exists.
func resolveDir(dir string) string {
	dir = filepath.Clean(dir)
	there := existingParent(dir)
	real, err := filepath.EvalSymlinks(there)
	if err != nil {
		return dir
	}
	return filepath.Join(real, strings.TrimPrefix(dir, there))
}

// enterAsGuest readies a guest's process and data directory. The front end
// says where the user's worktrees and media are in every shell of the VM, a
// project chat's too, and a daemon started there would sweep them: a guest
// keeps its own, in its data directory. One whose data directory has links to
// the VM's own data (what a daemon before this rule left in it) is refused:
// it would work on that data, and which of the two should go is the user's to
// say.
func enterAsGuest(data string) error {
	for _, name := range []string{"AGENTBOX_WORKTREES", paths.SharedWorktreesEnv, "AGENTBOX_MEDIA"} {
		_ = os.Unsetenv(name)
	}
	var linked []string
	for _, it := range poolItems {
		if to, err := os.Readlink(filepath.Join(data, it.name)); err == nil && within(poolDataMount, to) {
			linked = append(linked, it.name)
		}
	}
	if len(linked) == 0 {
		return nil
	}
	slices.Sort(linked)
	return fmt.Errorf("daemon: %s has links to the VM's own AgentBox data in %s (%s), which only its own daemon may use: remove those links, or start this daemon on another data directory",
		data, poolDataMount, strings.Join(linked, ", "))
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// claimVM makes this process the VM's own daemon, unless it is a guest or
// there is no VM, until the function it returns is called. Under a lock of the
// data directory's own: the daemon's (lockDaemon) goes by its socket, which
// AGENTBOX_SOCKET can move.
func (s *Server) claimVM() (release func(), err error) {
	if !hostos.InVM() {
		return func() {}, nil
	}
	if s.guest != "" {
		s.logf("this isn't the VM's own AgentBox daemon (%s): it leaves the VM's data, memory, disks and Incus settings alone", s.guest)
		return func() {}, nil
	}
	// Not made yet when AGENTBOX_SOCKET has the socket elsewhere.
	lock := filepath.Join(s.cfg.Paths.Data, "run", "vm")
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		return nil, err
	}
	unlock, err := lockDaemon(lock, StopWait)
	if err != nil {
		return nil, err
	}
	hostos.SetVMOwner(true)
	return func() {
		hostos.SetVMOwner(false)
		unlock()
	}, nil
}

// refuseGuest is the error of a request to change what the VM's daemons
// share, on one that isn't the VM's own.
func (s *Server) refuseGuest(what string) error {
	if s.guest == "" {
		return nil
	}
	return fmt.Errorf("%s: %w (%s)", what, hostos.ErrNotVMOwner, s.guest)
}
