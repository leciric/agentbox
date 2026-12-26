package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// A disk image is an ext4 of the runners' own, with fscrypt on, in a file: for
// a machine whose data disk can't be unmounted to turn fscrypt on, and whose
// kernel has no dm-crypt. In the directory the user gives there are the file,
// where it is mounted, and in that the directory the hub is given:
const (
	imageFile  = "agents.img"
	imageMount = "agents"
	// imageData isn't there while the image isn't mounted, by which the hub
	// tells (runners.Config.Data).
	imageData = "agents/runners"

	diskService   = "agentbox-hub-disk.service"
	installedDisk = "/etc/systemd/system/" + diskService
	unitImageDir  = "X-AgentBox-ImageDir="
)

func newDiskCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "disk",
		Short: "Make and mount a disk image that can encrypt agents' files, where the disk itself can't",
		Long: `An ext4 in a file, with the encryption of files (fscrypt) turned on, for
agents' files: for a data disk that can't be unmounted to turn it on there.
agentbox-hub install --disk-image does all this. On a machine without systemd,
run disk make once and disk mount before each start of the hub, as root, and
give the hub --runner-data <directory>/` + imageData + `.`,
	}
	var size string
	mk := &cobra.Command{
		Use:   "make --size 12g <directory>",
		Short: "Make the image in a directory, taking its whole size at once, unless it is there",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			bytes, err := parseSize(size)
			if err != nil {
				return err
			}
			return makeImage(args[0], bytes)
		},
	}
	mk.Flags().StringVar(&size, "size", "", "how big the image is, like 12g")
	cmd.AddCommand(mk, &cobra.Command{
		Use:   "mount <directory>",
		Short: "Mount the image, unless it is mounted",
		Args:  cobra.ExactArgs(1),
		RunE:  func(_ *cobra.Command, args []string) error { return mountImage(args[0]) },
	}, &cobra.Command{
		Use:   "unmount <directory>",
		Short: "Unmount the image, once no runner uses it",
		Args:  cobra.ExactArgs(1),
		RunE:  func(_ *cobra.Command, args []string) error { return unmountImage(args[0]) },
	})
	return cmd
}

var sizeRE = regexp.MustCompile(`^([0-9]{1,6})([gG]|[tT])([iI]?[bB])?$`)

// parseSize is a size like 12g, in bytes.
func parseSize(s string) (int64, error) {
	m := sizeRE.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("the image's size is %q: say it like 12g", s)
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, err
	}
	n <<= 30
	if strings.EqualFold(m[2], "t") {
		n <<= 10
	}
	if n < 2<<30 {
		return 0, fmt.Errorf("an image of %s is too small for an agent: 2g at least", s)
	}
	return n, nil
}

// makeImage makes the image in dir, unless it is there. It takes its size on
// the disk at once: one that grew would fail in the middle of agents' work
// when the disk filled up. It has its name only once it is whole.
func makeImage(dir string, size int64) error {
	path := filepath.Join(dir, imageFile)
	if fi, err := os.Stat(path); err == nil {
		if fi.Size() != size {
			return fmt.Errorf("%s is there already, of %d GiB: to change its size, uninstall the hub, which deletes it, and install it again", path, fi.Size()>>30)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	err := runCmd("fallocate", "-l", strconv.FormatInt(size, 10), tmp)
	if err == nil {
		// 4 KiB blocks whatever its size, which older kernels need to encrypt;
		// more inodes than usual, for node_modules; nodiscard, to keep the
		// space just taken.
		err = runCmd("mkfs.ext4", "-q", "-F", "-O", "encrypt", "-b", "4096", "-i", "8192", "-m", "0", "-L", "agentbox", "-E", "nodiscard", tmp)
	}
	if err == nil {
		err = errors.Join(os.Chmod(tmp, 0o600), runCmd("sync", tmp))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("making the disk image: %w", err)
	}
	return os.Rename(tmp, path)
}

// mounted is whether something is mounted on dir.
func mounted(dir string) bool {
	return exec.Command("mountpoint", "-q", dir).Run() == nil
}

// mountImage mounts the image in dir, unless it is mounted. After a crash,
// this is where ext4 recovers.
func mountImage(dir string) error {
	on := filepath.Join(dir, imageMount)
	if mounted(on) {
		return nil
	}
	image := filepath.Join(dir, imageFile)
	if _, err := os.Stat(image); err != nil {
		return fmt.Errorf("the disk image isn't there: is its disk mounted? %w", err)
	}
	if err := os.MkdirAll(on, 0o700); err != nil {
		return err
	}
	// Direct I/O keeps agents' files in memory once, not twice. Not every
	// filesystem has it.
	loop := func(args ...string) (string, error) {
		out, err := exec.Command("losetup", append(args, "--find", "--show", image)...).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("a loop device for %s: %w: %s", image, err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}
	dev, err := loop("--direct-io=on")
	if err != nil {
		if dev, err = loop(); err != nil {
			return err
		}
	}
	err = runCmd("mount", "-t", "ext4", "-o", "noatime", dev, on)
	// Detached at once, it goes when it is last unmounted.
	if derr := runCmd("losetup", "--detach", dev); err == nil {
		err = derr
	}
	if err != nil {
		return err
	}
	return os.MkdirAll(filepath.Join(dir, imageData), 0o700)
}

func unmountImage(dir string) error {
	on := filepath.Join(dir, imageMount)
	if !mounted(on) {
		return nil
	}
	return runCmd("umount", on)
}

// diskUnit is the systemd service that mounts the image in dir, before the
// hub. It tries again until it can: a provider may mount the disk that holds
// it late, in a way systemd doesn't know of, and the hub meanwhile says that
// its runners' directory isn't there.
func diskUnit(dir string) string {
	return `# Made by agentbox-hub install --disk-image: agentbox-hub uninstall removes it.
[Unit]
Description=AgentBox hub's disk image for agents' files
RequiresMountsFor=` + unitQuote(dir) + `
Before=docker.service agentbox-hub.service
` + unitImageDir + dir + `

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + installedBin + ` disk mount ` + unitQuote(dir) + `
ExecStop=` + installedBin + ` disk unmount ` + unitQuote(dir) + `
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`
}
