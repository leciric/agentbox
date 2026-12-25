package runnerdisk

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// dmcryptMount mounts on dir an ext4 of its own in the sparse file image,
// encrypted by the kernel's dm-crypt with a new key that only the kernel has.
// The device removes itself, its key with it, once dir isn't mounted any more
// (when the runner's container goes, however it goes).
func dmcryptMount(image string, size int64, dir string) error {
	f, err := os.OpenFile(image, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := f.Truncate(size); err != nil {
		return err
	}
	loop, err := loopDevice(f)
	if err != nil {
		return err
	}
	defer func() { _ = loop.Close() }() // dm-crypt holds it from here on
	name := "agentbox-" + strings.ToLower(rand.Text()[:16])
	// Plain: no header, so nothing about the key is on the disk.
	err = inLockedPage(func(page []byte) error {
		key := page[:keySize]
		if _, err := rand.Read(key); err != nil {
			return err
		}
		cmd := cryptsetup("open", "--type", "plain", "--cipher", "aes-xts-plain64", "--key-size", "512",
			"--key-file", "-", "--keyfile-size", "64", "--sector-size", "4096", "--allow-discards", loop.Name(), name)
		in, err := cmd.StdinPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		_, werr := in.Write(key)
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			return fmt.Errorf("dm-crypt: %w: %s", err, said(cmd))
		}
		return werr
	})
	if err != nil {
		return err
	}
	dev := filepath.Join("/dev/mapper", name)
	err = run("mkfs.ext4", "-q", "-m", "0", "-E", "lazy_itable_init=1,lazy_journal_init=1,nodiscard", dev)
	if err == nil {
		// discard: what the agent deletes goes back to the disk.
		err = os.NewSyscallError("mounting the encrypted disk", unix.Mount(dev, dir, "ext4", unix.MS_NOATIME, "discard"))
	}
	c := cryptsetup("close", "--deferred", name)
	if cerr := c.Run(); cerr != nil && err == nil {
		_ = unix.Unmount(dir, unix.MNT_DETACH)
		err = fmt.Errorf("dm-crypt: %w: %s", cerr, said(c))
	}
	return err
}

// cryptsetup is a command that doesn't wait for udev, which a container has
// none of.
func cryptsetup(args ...string) *exec.Cmd {
	c := exec.Command("cryptsetup", append([]string{"--batch-mode"}, args...)...)
	c.Env = append(os.Environ(), "DM_DISABLE_UDEV=1")
	c.Stdout = &bytes.Buffer{}
	c.Stderr = c.Stdout
	return c
}

func said(c *exec.Cmd) string { return strings.TrimSpace(c.Stdout.(*bytes.Buffer).String()) }

func run(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// loopDevice puts f behind a loop device, which goes when it is last closed.
// A container's /dev may lack nodes the kernel has: they are made.
func loopDevice(f *os.File) (*os.File, error) {
	const none = "the kernel has no loop devices for dm-crypt to use"
	if err := unix.Mknod("/dev/loop-control", unix.S_IFCHR|0o660, int(unix.Mkdev(10, 237))); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, fmt.Errorf("%s: %w", none, err)
	}
	control, err := os.OpenFile("/dev/loop-control", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", none, err)
	}
	defer func() { _ = control.Close() }()
	for range 20 { // another runner may take the free one first
		n, err := unix.IoctlRetInt(int(control.Fd()), unix.LOOP_CTL_GET_FREE)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", none, err)
		}
		path := fmt.Sprintf("/dev/loop%d", n)
		if err := unix.Mknod(path, unix.S_IFBLK|0o660, int(unix.Mkdev(7, uint32(n)))); err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, fmt.Errorf("%s: %w", none, err)
		}
		loop, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", none, err)
		}
		// Direct I/O: the data is cached once, decrypted.
		config := unix.LoopConfig{Fd: uint32(f.Fd()), Size: 4096, Info: unix.LoopInfo64{Flags: unix.LO_FLAGS_AUTOCLEAR | unix.LO_FLAGS_DIRECT_IO}}
		err = unix.IoctlLoopConfigure(int(loop.Fd()), &config)
		if errors.Is(err, unix.EINVAL) { // a filesystem without direct I/O
			config.Info.Flags = unix.LO_FLAGS_AUTOCLEAR
			err = unix.IoctlLoopConfigure(int(loop.Fd()), &config)
		}
		if err == nil {
			return loop, nil
		}
		_ = loop.Close()
		if !errors.Is(err, unix.EBUSY) {
			return nil, fmt.Errorf("a loop device for %s: %w", f.Name(), err)
		}
	}
	return nil, errors.New("every loop device was taken")
}
