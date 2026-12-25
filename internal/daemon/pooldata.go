package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"agentbox/internal/hostos"
	"agentbox/internal/pkgcache"
	"agentbox/internal/testguard"
)

// AgentBox's data on the VM's pool disk. A Cloud Hypervisor VM has two disks:
// its system disk (root.raw, 20 GiB, which nothing grows) and the agents' disk
// (pool.raw, Incus's btrfs pool, which `agentbox vm resize --disk` and
// Settings grow). What AgentBox keeps that grows, its caches, the leads' AI
// tools, the projects' lead homes and agents' worktrees (placeWorktrees),
// goes on the agents' disk: a btrfs
// subvolume of the pool, agentbox-data, mounted at poolDataMount by the VM's
// fstab, with each directory in the data directory a symlink to its place in
// it. state.db, the log and run/ stay where they are, on the system disk.
//
// A symlink rather than paths of their own, so every path AgentBox has
// written down (a lead's Claude Code session, a chat image's) stays good,
// and the data directory can still be moved as a whole.

var (
	// poolDevice is the agents' disk in a Cloud Hypervisor VM, by the serial
	// the VM gives it (chv's PoolDevice). Lima, WSL and host installs have
	// none, and keep everything where it was.
	poolDevice = testguard.Path(poolDevicePath)
	// poolDataMount is where the agentbox-data subvolume is mounted. It is the
	// installation's: only the VM's own daemon touches it (vmowner.go). Both
	// are paths that aren't there in tests, which set their own.
	poolDataMount = testguard.Path(poolDataPath)
)

// poolMounted reports whether the agents' disk's data is mounted; tests
// replace it.
var poolMounted = func() bool { return isMountpoint(poolDataMount) }

const (
	poolDevicePath = "/dev/disk/by-id/virtio-agentbox-pool"
	poolDataPath   = "/var/lib/agentbox"
	// poolDataSubvolume is the subvolume's name at the top of the pool's
	// file system, beside Incus's own directories, which Incus leaves alone.
	poolDataSubvolume = "agentbox-data"
)

// poolItem is one directory of the data directory that goes on the agents'
// disk. A cache is started afresh there rather than copied: copying a cache
// of many GiB of small files would hold the daemon's start up for minutes,
// for what is downloaded again on demand.
type poolItem struct {
	name string
	copy bool
}

var poolItems = []poolItem{
	{"package-cache", false},
	{"node-modules", false},
	{"image-cache", false},
	{"tools", true},
	{"projects", true},
	{"machines", true},
	// Copied, not started afresh: what is in it is agents' work. In a VM
	// whose front end kept worktrees on the share it's empty, or not there.
	{"worktrees", true},
}

// poolData moves poolItems from data to mount.
type poolData struct {
	data, mount string
	// copyDir copies the directory src to dst, which doesn't exist yet.
	copyDir func(ctx context.Context, src, dst string) error
	logf    func(format string, args ...any)
}

// move puts every item on the agents' disk, and returns what's left of the
// old copies, for removing in the background: an item that can't move stays
// where it is, and is tried again at the next start.
func (p poolData) move(ctx context.Context) (aside []string, err error) {
	var errs []error
	for _, it := range poolItems {
		old, err := p.moveOne(ctx, it)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", it.name, err))
			continue
		}
		if old != "" {
			aside = append(aside, old)
		}
	}
	return aside, errors.Join(errs...)
}

// moveOne moves one item. Each step leaves something the next start can carry
// on from: the new copy is made whole under another name first, and the old
// directory is renamed aside before the symlink takes its place. What is
// already at the new place is removed only when an earlier start of this same
// move made it and nothing came to use it (madeFile); anything else there with
// something in it is set aside, never deleted.
func (p poolData) moveOne(ctx context.Context, it poolItem) (aside string, err error) {
	src := filepath.Join(p.data, it.name)
	dst := filepath.Join(p.mount, it.name)
	aside = filepath.Join(p.data, "."+it.name+".moved")
	info, err := os.Lstat(src)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		// Moved at an earlier start; one that stopped short left the old copy.
		if _, err := os.Lstat(aside); err == nil {
			return aside, nil
		}
		return "", nil
	case errors.Is(err, fs.ErrNotExist):
		// Never made, or renamed aside by a start that stopped before the
		// symlink: dst is whole by then.
		if err := os.MkdirAll(dst, 0o700); err != nil {
			return "", err
		}
		// In use from here, as below.
		if err := os.Remove(madeFile(dst)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if err := os.Symlink(dst, src); err != nil {
			return "", err
		}
		if _, err := os.Lstat(aside); err == nil {
			return aside, nil
		}
		return "", nil
	case err != nil:
		return "", err
	case !info.IsDir():
		return "", fmt.Errorf("%s isn't a directory", src)
	}
	if it.copy {
		tmp := dst + ".moving"
		if err := os.RemoveAll(tmp); err != nil {
			return "", err
		}
		p.logf("moving %s to the agents' disk (%s)", src, dst)
		start := time.Now()
		if err := p.copyDir(ctx, src, tmp); err != nil {
			_ = os.RemoveAll(tmp)
			return "", err
		}
		if err := p.clearPlace(dst, src); err != nil {
			_ = os.RemoveAll(tmp)
			return "", err
		}
		if err := os.WriteFile(madeFile(dst), []byte(src), 0o600); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, dst); err != nil {
			return "", err
		}
		p.logf("moved %s in %s", src, time.Since(start).Round(time.Second))
	} else {
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return "", err
		}
		p.logf("%s starts afresh on the agents' disk (%s); the old one is removed", src, dst)
	}
	if err := pkgcache.RemoveAll(aside); err != nil {
		return "", err
	}
	if err := os.Rename(src, aside); err != nil {
		return "", err
	}
	// From here dst is in use: a later start mustn't take it for its own to
	// replace.
	err = os.Remove(madeFile(dst))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err == nil {
		err = os.Symlink(dst, src)
	}
	if err != nil {
		if back := os.Rename(aside, src); back != nil {
			return "", fmt.Errorf("%w (and putting it back: %v)", err, back)
		}
		return "", err
	}
	return aside, nil
}

// madeFile says, beside dst, which directory a move copied it from, from
// before it is there until the symlink to it is made: until then it is only a
// copy, and the directory it came from is still the one in use.
func madeFile(dst string) string {
	return filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".made-from")
}

// clearPlace makes way for a new dst: an empty directory goes, and so does a
// copy of src a start before this one made and never came to use. Anything
// else is renamed beside it and logged: nothing says whose it is.
func (p poolData) clearPlace(dst, src string) error {
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if from, err := os.ReadFile(madeFile(dst)); err == nil && string(from) == src {
		return os.RemoveAll(dst)
	}
	// Removes a directory only when it's empty.
	if syscall.Rmdir(dst) == nil {
		return nil
	}
	kept := dst + ".kept-" + time.Now().UTC().Format("20060102-150405.000000")
	if err := os.Rename(dst, kept); err != nil {
		return fmt.Errorf("%s has something in it that isn't this move's, and setting it aside failed: %w", dst, err)
	}
	p.logf("%s had something in it that isn't from %s: kept as %s, nothing deleted; remove it if you don't need it", dst, src, kept)
	return nil
}

// cpDir copies with cp -a, which keeps what Go's copy wouldn't: symlinks,
// modes and times, as the leads' tools' node_modules need.
func cpDir(ctx context.Context, src, dst string) error {
	out, err := exec.CommandContext(ctx, "cp", "-a", "--", src, dst).CombinedOutput()
	if err != nil {
		return fmt.Errorf("copying: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// mountPoolDataScript makes the agentbox-data subvolume and mounts it, as
// root, idempotently: run at every start that finds it unmounted, it only
// mounts it, from the fstab line the first one wrote. It never formats: a
// pool disk that isn't btrfs yet (Incus makes it on the VM's first boot)
// exits 3, and is left for the next start. $1 and $2 are the owner's uid
// and gid.
const mountPoolDataScript = `set -eu
dev=` + poolDevicePath + `
mnt=` + poolDataPath + `
[ -b "$dev" ] || exit 3
[ "$(blkid -s TYPE -o value "$dev")" = btrfs ] || exit 3
if ! mountpoint -q "$mnt"; then
  if ! grep -qs "^[^#]*[[:space:]]$mnt[[:space:]]" /etc/fstab; then
    top=$(mktemp -d)
    mount -o subvolid=5 "$dev" "$top"
    [ -d "$top/` + poolDataSubvolume + `" ] || btrfs -q subvolume create "$top/` + poolDataSubvolume + `"
    umount "$top"
    rmdir "$top"
    echo "UUID=$(blkid -s UUID -o value "$dev") $mnt btrfs subvol=` + poolDataSubvolume + `,user_subvol_rm_allowed,nofail 0 0" >>/etc/fstab
    systemctl daemon-reload || true
  fi
  mkdir -p "$mnt"
  mount "$mnt"
fi
chown "$1:$2" "$mnt"
chmod 0700 "$mnt"
`

// startingFile is written while the daemon copies, migrates or moves data
// before it listens, so `agentbox daemon start` waits for it past its usual
// ten seconds (StartingSince).
func startingFile(data string) string { return filepath.Join(data, "run", "starting") }

// StartingSince is what a daemon still busy starting says it's doing, and
// when it last said so; "" when none is.
func StartingSince(data string) (what string, at time.Time) {
	f := startingFile(data)
	info, err := os.Stat(f)
	if err != nil {
		return "", time.Time{}
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return "", time.Time{}
	}
	return strings.TrimSpace(string(b)), info.ModTime()
}

// startingNote keeps startingFile saying what the daemon is doing, and fresh, so
// that a start waiting on it can tell a long copy from a daemon that died.
type startingNote struct {
	file string
	mu   sync.Mutex
	what string
	stop chan struct{} // nil until something is said
}

func newStartingNote(data string) *startingNote { return &startingNote{file: startingFile(data)} }

// say is what the daemon is doing from now on.
func (n *startingNote) say(what string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.what = what
	n.write()
	if n.stop != nil {
		return
	}
	stop := make(chan struct{})
	n.stop = stop
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
			n.mu.Lock()
			if n.stop != nil {
				n.write()
			}
			n.mu.Unlock()
		}
	}()
}

func (n *startingNote) write() {
	_ = os.MkdirAll(filepath.Dir(n.file), 0o700)
	// Renamed into place, so a reader never finds it half written. The pid
	// keeps two daemons starting at once off each other's file.
	tmp := n.file + "." + strconv.Itoa(os.Getpid())
	if os.WriteFile(tmp, []byte(n.what), 0o600) == nil {
		_ = os.Rename(tmp, n.file)
	}
}

// done removes the file, if anything was said.
func (n *startingNote) done() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stop == nil {
		return
	}
	close(n.stop)
	n.stop = nil
	_ = os.Remove(n.file)
}

// moveDataToPool puts AgentBox's data on the agents' disk in a Cloud
// Hypervisor VM, before the daemon listens, while nothing uses it. It returns
// the old copies, for dropMovedData. The disk is the installation's: only its
// own daemon mounts it or puts anything there.
func (s *Server) moveDataToPool(ctx context.Context) (aside []string) {
	if !hostos.OwnsVM() {
		return nil
	}
	if _, err := os.Stat(poolDevice); err != nil {
		return nil
	}
	if !poolMounted() {
		uid, gid := s.cfg.User.UID, s.cfg.User.GID
		if uid == 0 {
			uid, gid = os.Getuid(), os.Getgid()
		}
		mctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := hostos.Sudo(mctx, "sh", "-c", mountPoolDataScript, "sh", strconv.Itoa(uid), strconv.Itoa(gid)).CombinedOutput()
		cancel()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 3 {
			return nil // the pool isn't made yet
		}
		if err != nil {
			s.logf("AgentBox's data stays on the VM's system disk: mounting the agents' disk: %v: %s", err, strings.TrimSpace(string(out)))
			return nil
		}
	}
	starting := newStartingNote(s.cfg.Paths.Data)
	defer starting.done()
	starting.say("Moving AgentBox's data to the agents' disk")
	p := poolData{data: s.cfg.Paths.Data, mount: poolDataMount, copyDir: cpDir, logf: s.logf}
	aside, err := p.move(ctx)
	if err != nil {
		s.logf("moving AgentBox's data to the agents' disk: %v", err)
	}
	return aside
}

// dropMovedData removes the old copies moveDataToPool left. Running agents
// have the old package cache mounted: they're moved onto the new one first,
// so none of them loses it under a running install.
func (s *Server) dropMovedData(ctx context.Context, aside []string) {
	if len(aside) == 0 {
		return
	}
	s.applyPackageCache(ctx)
	for _, dir := range aside {
		if err := pkgcache.RemoveAll(dir); err != nil {
			s.logf("removing %s: %v", dir, err)
		}
	}
}
