// Package runnerdisk puts everything a pool runner's container writes in one
// directory it is given, on a disk the machine's owner chose, and encrypts it
// there with a key made for that one agent, which only the kernel's memory
// holds and which goes with the agent. `agentbox runner-disk` runs it, in the
// runner's container, before anything else there.
//
// Two ways to encrypt, tried in this order (Method):
//
//   - fscrypt, the filesystem's own encryption (ext4, f2fs), needs nothing but
//     a kernel built with it and the filesystem's `encrypt` feature: a machine
//     whose kernel loads no modules has it. Files are as fast to make and
//     delete as before, and take the space they need.
//   - dm-crypt, on a loop device over a sparse file, for the other filesystems:
//     a Kubernetes node's ext4 without the feature, xfs, Kata's virtio-fs.
//
// Rejected: gocryptfs and other FUSE filesystems (overlayfs, so Docker, can't
// write on them, and small files cost several times more), eCryptfs (gone from
// distributions' kernels) and a tmpfs (an agent's files outgrow memory).
//
// Neither falls back to plain files: encryption is required, or it is off.
package runnerdisk

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	filesDir = "files" // in the runner's directory: what the agent writes
	image    = "disk.img"
	// newRoot is where the container's root goes together before it takes over.
	newRoot = "/agentbox/root"
)

// binds are the directories that are the disk's own, and not in the overlay
// on the container's root: the big and busy ones, and Docker's, whose
// overlayfs can't write on another. What is on them in the image is hidden, so
// only those it leaves empty are here.
var binds = []struct {
	path, dir string
	mode      os.FileMode
}{
	{"/workspace", "workspace", 0o755},
	{"/home", "home", 0o755},
	{"/tmp", "tmp", 0o777 | os.ModeSticky},
	{"/var/lib/docker", "docker", 0o710},
}

// Config is the disk of one runner.
type Config struct {
	// Dir is the runner's own directory, mounted from the machine's disk.
	Dir string
	// Encrypt encrypts it, or fails.
	Encrypt bool
	// MaxBytes caps dm-crypt's file; 0 takes 90% of the free space.
	MaxBytes int64
	Log      io.Writer
}

func (c Config) logf(format string, args ...any) {
	if c.Log != nil {
		_, _ = fmt.Fprintf(c.Log, "agentbox-runner: "+format+"\n", args...)
	}
}

// Enter makes the runner's disk, moves the container's root onto it and
// becomes command, for which every write from then on lands on the disk, but
// for the memory-backed mounts it was given. It returns only if it fails.
func Enter(c Config, env, command []string) error {
	if c.Encrypt {
		if err := noSwap(); err != nil {
			return err
		}
		// A core dump is an agent's memory, which the machine's own handler
		// (systemd-coredump) would keep on its disk.
		if err := unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}); err != nil {
			return fmt.Errorf("turning core dumps off: %w", err)
		}
	}
	// What is mounted here stays here, and goes with the container.
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("the runner's container must be privileged to set its disk up: %w", err)
	}
	files, method, err := c.prepare()
	if err != nil {
		return err
	}
	if err := c.moveRoot(files); err != nil {
		return fmt.Errorf("moving the container's files to %s: %w", c.Dir, err)
	}
	if method == Off {
		c.logf("the agent's files are NOT encrypted on this machine's disk")
	} else {
		c.logf("the agent's files are encrypted on disk (%s), with a key of its own, kept in memory", method)
	}
	path, err := exec.LookPath(command[0])
	if err != nil {
		return err
	}
	return syscall.Exec(path, command, append(env, MethodEnv+"="+method))
}

// prepare makes the directory the agent's files go to under c.Dir, encrypted
// when it is to be, and says how.
func (c Config) prepare() (files, method string, err error) {
	files = filepath.Join(c.Dir, filesDir)
	// A container started again: its key is gone, so its files are too.
	if err := errors.Join(os.RemoveAll(files), os.RemoveAll(filepath.Join(c.Dir, image))); err != nil {
		return "", "", err
	}
	if err := os.Mkdir(files, 0o755); err != nil {
		return "", "", err
	}
	if !c.Encrypt {
		return files, Off, nil
	}
	ferr := fscryptEncrypt(files)
	if ferr == nil {
		if ferr = overlayWorks(files); ferr == nil {
			return files, Fscrypt, nil
		}
		_ = ForgetKey(files)
		if err := os.RemoveAll(files); err != nil {
			return "", "", err
		}
		if err := os.Mkdir(files, 0o755); err != nil {
			return "", "", err
		}
	}
	size, err := c.imageBytes()
	if err != nil {
		return "", "", err
	}
	derr := dmcryptMount(filepath.Join(c.Dir, image), size, files)
	if derr == nil {
		if derr = overlayWorks(files); derr == nil {
			return files, DMCrypt, nil
		}
		_ = unix.Unmount(files, unix.MNT_DETACH)
	}
	_ = os.Remove(filepath.Join(c.Dir, image))
	return "", "", &CannotEncryptError{Dir: c.Dir, Fscrypt: ferr, DMCrypt: derr}
}

// CannotEncryptError is a machine that can't encrypt an agent's files.
type CannotEncryptError struct {
	Dir              string
	Fscrypt, DMCrypt error
}

func (e *CannotEncryptError) Error() string {
	return fmt.Sprintf("this machine can't encrypt agents' files, and encryption is required: fscrypt: %v; dm-crypt: %v", e.Fscrypt, e.DMCrypt)
}

// imageBytes is the size of dm-crypt's sparse file, in whole MiB.
func (c Config) imageBytes() (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(c.Dir, &st); err != nil {
		return 0, err
	}
	n := int64(st.Bavail) * st.Bsize
	if c.MaxBytes > 0 {
		n = min(n, c.MaxBytes)
	}
	return n / 10 * 9 >> 20 << 20, nil
}

// overlayWorks tries what Docker and the container's root need of the disk:
// an overlay that is written to, over a layer that is on it as well. Linux 6.1
// and 6.12 can on fscrypt; not every kernel could.
func overlayWorks(dir string) error {
	try, err := os.MkdirTemp(dir, ".try-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(try) }()
	at := func(p string) string { return filepath.Join(try, p) }
	for _, d := range []string{"lower", "upper", "work", "merged"} {
		if err := os.Mkdir(at(d), 0o755); err != nil {
			return err
		}
	}
	for _, f := range []string{"changed", "removed"} {
		if err := os.WriteFile(at("lower/"+f), []byte("lower"), 0o600); err != nil {
			return err
		}
	}
	if err := mountOverlay(at("lower"), at("upper"), at("work"), at("merged")); err != nil {
		return fmt.Errorf("the kernel can't mount an overlay on it, which Docker needs: %w", err)
	}
	defer func() { _ = unix.Unmount(at("merged"), unix.MNT_DETACH) }()
	if err := errors.Join(
		os.WriteFile(at("merged/changed"), []byte("upper"), 0o600),
		os.Remove(at("merged/removed")),
		os.Rename(at("merged/changed"), at("merged/moved")),
	); err != nil {
		return fmt.Errorf("writing on an overlay on it: %w", err)
	}
	return nil
}

func mountOverlay(lower, upper, work, on string) error {
	return unix.Mount("overlay", on, "overlay", 0, "lowerdir="+lower+",upperdir="+upper+",workdir="+work)
}

// moveRoot makes the container's root an overlay whose writes go to files,
// with binds and what the runtime mounted (/proc, /dev, /etc/hosts, the
// secrets' tmpfs) in their places. The image stays as it is, read-only and
// shared by every runner.
func (c Config) moveRoot(files string) error {
	at := func(p string) string { return filepath.Join(files, p) }
	for _, d := range []string{"root", "root-work"} {
		if err := os.Mkdir(at(d), 0o755); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(newRoot, 0o755); err != nil {
		return err
	}
	mounts, err := mountPoints("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	if err := mountOverlay("/", at("root"), at("root-work"), newRoot); err != nil {
		return fmt.Errorf("an overlay on the container's root: %w", err)
	}
	for _, b := range binds {
		if err := os.Mkdir(at(b.dir), 0o700); err != nil {
			return err
		}
		if err := os.Chmod(at(b.dir), b.mode); err != nil { // past the umask
			return err
		}
		if err := os.MkdirAll(newRoot+b.path, 0o755); err != nil {
			return err
		}
		if err := unix.Mount(at(b.dir), newRoot+b.path, "", unix.MS_BIND, ""); err != nil {
			return fmt.Errorf("%s: %w", b.path, err)
		}
	}
	for _, m := range topMounts(mounts, c.Dir) {
		if err := unix.Mount(m, newRoot+m, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("%s: %w", m, err)
		}
	}
	// The old root goes, and with it the way to c.Dir.
	if err := os.Chdir(newRoot); err != nil {
		return err
	}
	if err := unix.PivotRoot(".", "."); err != nil {
		return fmt.Errorf("pivot_root: %w", err)
	}
	if err := unix.Unmount(".", unix.MNT_DETACH); err != nil {
		return err
	}
	return os.Chdir("/workspace")
}

// topMounts are the mount points to carry over: those the container was
// started with, less its root, the runner's own directory, those under
// another (a recursive bind brings them) and those binds are in place of.
func topMounts(mounts []string, dir string) []string {
	under := func(p, d string) bool { return p == d || strings.HasPrefix(p, d+"/") }
	var out []string
next:
	for _, m := range mounts {
		if m == "/" || under(m, dir) || under(m, newRoot) {
			continue
		}
		for _, b := range binds {
			if under(m, b.path) {
				continue next
			}
		}
		for _, o := range mounts {
			if o != "/" && o != m && under(m, o) {
				continue next
			}
		}
		for _, o := range out {
			if o == m { // mounted over
				continue next
			}
		}
		out = append(out, m)
	}
	return out
}

func mountPoints(mountinfo string) ([]string, error) {
	mounts, err := readMounts(mountinfo)
	out := make([]string, len(mounts))
	for i, m := range mounts {
		out[i] = m.point
	}
	return out, err
}

// mount is a line of /proc/self/mountinfo: what of its filesystem (root) is
// mounted where (point).
type mount struct{ root, point string }

func readMounts(mountinfo string) ([]mount, error) {
	f, err := os.Open(mountinfo)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var out []mount
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if fields := strings.Fields(lines.Text()); len(fields) > 4 {
			out = append(out, mount{unescape.Replace(fields[3]), unescape.Replace(fields[4])})
		}
	}
	return out, lines.Err()
}

// noSwap makes sure the container's memory is never written to a swap on
// disk, which no agent's key covers. A container can't change its own limit:
// whoever starts it does (docker run --memory-swap equal to --memory).
func noSwap() error {
	swaps, err := os.ReadFile("/proc/swaps")
	if err != nil {
		return err
	}
	if !swapOnDisk(string(swaps)) {
		return nil
	}
	if limit, err := os.ReadFile("/sys/fs/cgroup/memory.swap.max"); err == nil && strings.TrimSpace(string(limit)) == "0" {
		return nil
	}
	return errors.New("this machine has swap on disk, which would hold an agent's memory unencrypted, and the runner's container may use it: turn it off with swapoff -a, or for the container")
}

// swapOnDisk reports whether /proc/swaps lists any but compressed memory.
func swapOnDisk(swaps string) bool {
	for i, l := range strings.Split(strings.TrimSpace(swaps), "\n") {
		if i > 0 && l != "" && !strings.HasPrefix(l, "/dev/zram") {
			return true
		}
	}
	return false
}

// Check finds out whether an agent's files can be kept, and encrypted, under
// dir, a directory mounted from the machine's disk, by doing it. It answers how
// they are encrypted, and which filesystem dir is on, by which a later check
// tells that it is still the same. With name, it makes that runner's own
// directory there, which its container then can't be started without: a disk
// unmounted since the check takes the directory with it.
func Check(dir, name string, encrypt bool, log io.Writer) (method, disk string, err error) {
	mounts, err := readMounts("/proc/self/mountinfo")
	if err != nil {
		return "", "", err
	}
	for _, m := range mounts {
		if m.point == dir && m.root == "/" {
			return "", "", errors.New("the runners' data directory is where a disk is mounted: give a directory in it, which isn't there while the disk isn't mounted")
		}
	}
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return "", "", err
	}
	disk = fmt.Sprintf("%x-%08x%08x", st.Type, uint32(st.Fsid.Val[0]), uint32(st.Fsid.Val[1]))
	method, err = tryDisk(dir, encrypt, log)
	if err == nil && name != "" {
		err = os.Mkdir(filepath.Join(dir, name), 0o700)
	}
	return method, disk, err
}

func tryDisk(dir string, encrypt bool, log io.Writer) (method string, err error) {
	if encrypt {
		if err := noSwap(); err != nil {
			return "", err
		}
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return "", fmt.Errorf("the check must run in a privileged container: %w", err)
	}
	try, err := os.MkdirTemp(dir, ".check-")
	if err != nil {
		return "", fmt.Errorf("writing in the runners' data directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(try) }()
	files, method, err := Config{Dir: try, Encrypt: encrypt, MaxBytes: 256 << 20, Log: log}.prepare()
	if err != nil {
		return "", err
	}
	if method == DMCrypt {
		return method, unix.Unmount(files, 0)
	}
	return method, ForgetKey(files)
}

// List answers the runners' directories under root.
func List(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Remove forgets the key of the runner's directory dir and deletes it. Only
// for a runner whose container is gone: it refuses a directory with something
// mounted under it, and never crosses into another filesystem.
func Remove(dir string) error {
	mounts, err := mountPoints("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	for _, m := range mounts {
		if m == dir || strings.HasPrefix(m, dir+"/") {
			return fmt.Errorf("%s is mounted: not removing %s", m, dir)
		}
	}
	kerr := ForgetKey(filepath.Join(dir, filesDir))
	if errors.Is(kerr, os.ErrNotExist) {
		kerr = nil
	}
	return errors.Join(kerr, run("rm", "-rf", "--one-file-system", "--", dir))
}
