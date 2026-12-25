package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/hub/internal/runners"
)

// Where agentbox-hub install puts the hub.
const (
	installedBin  = "/usr/local/bin/agentbox-hub"
	installedUnit = "/etc/systemd/system/agentbox-hub.service"
	installedEnv  = "/etc/agentbox-hub.env"
	installedDB   = "sqlite:/var/lib/agentbox-hub/hub.db"
	serviceUser   = "agentbox-hub"
	// unitRunnerData is a line of the unit that systemd ignores, by which
	// uninstall finds the runners.
	unitRunnerData = "X-AgentBox-RunnerData="
)

// newInstallCmd is agentbox-hub install, which makes the hub a systemd
// service. Run again, from a newer hub, it updates it.
func newInstallCmd() *cobra.Command {
	var printUnit bool
	var image string
	cmd := &cobra.Command{
		Use:   "install [-- <the hub's flags>]",
		Short: "Install the hub on this machine as a systemd service, or update it",
		Long: `Copies this program to ` + installedBin + ` and runs it as the systemd
service agentbox-hub, with the flags given after --, as a user of its own.
Its data is in /var/lib/agentbox-hub. Run it as root:

  sudo ./agentbox-hub install -- --url https://hub.example.com \
    --runners 3 --runner-memory 4g --runner-data /data/agentbox

With --disk-image 12g, agents' files go in an ext4 image of that size, made in
--runner-data and mounted before the hub at every boot: for a disk that can't
encrypt files itself and can't be unmounted to turn that on.

Settings that are secrets, like $AGENTBOX_HUB_CLOUDFLARE_TOKEN, go in
` + installedEnv + `, one NAME=value a line.

To update the hub, install it again from the newer version with the same
flags: agents at work go on. agentbox-hub uninstall undoes it.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var imageBytes int64
			if image != "" {
				var err error
				if imageBytes, err = parseSize(image); err != nil {
					return err
				}
			}
			unit, rf, dir, err := makeUnit(args, image != "")
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if printUnit {
				if image != "" {
					unit += "\n" + diskUnit(dir)
				}
				_, err := io.WriteString(out, unit)
				return err
			}
			if err := canInstall(); err != nil {
				return err
			}
			if rf.max > 0 {
				if _, err := user.LookupGroup("docker"); err != nil {
					return errors.New("--runners needs Docker on this machine, and its docker group: install Docker Engine first")
				}
				// The hub doesn't make it: at a start with its disk not
				// mounted, it would be on the system disk.
				if err := os.MkdirAll(dir, 0o700); err != nil {
					return err
				}
				if image != "" {
					if err := makeImage(dir, imageBytes); err != nil {
						return err
					}
				}
			}
			if _, err := user.Lookup(serviceUser); err != nil {
				if err := runCmd("useradd", "--system", "--home-dir", "/var/lib/agentbox-hub", "--shell", "/usr/sbin/nologin", serviceUser); err != nil {
					return err
				}
			}
			if err := installSelf(); err != nil {
				return err
			}
			if err := os.WriteFile(installedUnit, []byte(unit), 0o644); err != nil {
				return err
			}
			if image != "" {
				if err := os.WriteFile(installedDisk, []byte(diskUnit(dir)), 0o644); err != nil {
					return err
				}
				for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", diskService}} {
					if err := runCmd("systemctl", args...); err != nil {
						return err
					}
				}
			}
			for _, args := range [][]string{{"daemon-reload"}, {"enable", "agentbox-hub"}, {"restart", "agentbox-hub"}} {
				if err := runCmd("systemctl", args...); err != nil {
					return err
				}
			}
			_, _ = fmt.Fprintf(out, `The hub %s runs as the service agentbox-hub.

  journalctl -fu agentbox-hub     its log: a new hub prints its setup link there
`, version)
			if rf.max > 0 {
				_, _ = fmt.Fprintf(out, "\nIt gets the runner image next, which takes a few minutes the first time: the log says when the runners are ready, or why they can't be.\n")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&image, "disk-image", "", "put agents' files in a disk image of this size, like 12g, in --runner-data, for a disk that can't encrypt them itself")
	cmd.Flags().BoolVar(&printUnit, "print", false, "print the systemd unit, and change nothing")
	return cmd
}

func canInstall() error {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return errors.New("this machine doesn't run systemd: start agentbox-hub with those flags from its own service manager")
	}
	if os.Geteuid() != 0 {
		return errors.New("installing a service takes root: run it with sudo")
	}
	return nil
}

// makeUnit is the systemd unit of a hub with these flags, once they are
// checked, and the runners' directory they name. With image, a disk image is
// mounted in that, and the hub is given the directory in it instead.
func makeUnit(args []string, image bool) (unit string, rf runnerFlags, dir string, err error) {
	hub := newServerCmd()
	if err := hub.ParseFlags(args); err != nil {
		return "", rf, "", err
	}
	if rest := hub.Flags().Args(); len(rest) > 0 {
		return "", rf, "", fmt.Errorf("%q isn't a flag of the hub", rest[0])
	}
	get := func(name string) string { return hub.Flag(name).Value.String() }
	max, err := hub.Flags().GetInt("runners")
	if err != nil {
		return "", rf, "", err
	}
	rf = runnerFlags{max: max, memory: get("runner-memory"), data: get("runner-data"), encryption: get("runner-disk-encryption"), image: get("runner-image"), hubURL: get("runner-hub-url"), pool: get("runner-pool"), key: get("runner-key-file")}
	if rf.max > 0 {
		if err := rf.check(get("url")); err != nil {
			return "", rf, "", err
		}
		if _, err := runners.New(rf.config(get("url"))); err != nil {
			return "", rf, "", err
		}
	}
	dir = rf.data
	if image {
		if rf.max == 0 {
			return "", rf, "", errors.New("--disk-image is for agents' files: it needs --runners")
		}
		rf.data = filepath.Join(dir, imageData)
		args = withFlag(args, "runner-data", rf.data)
	}
	var b strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format+"\n", args...) }
	line("# Made by agentbox-hub install: run it again to change it.")
	line("[Unit]")
	line("Description=AgentBox hub")
	line("Wants=network-online.target")
	line("After=network-online.target docker.service")
	if rf.max > 0 {
		// Not before its disk is there, which would put agents' files under
		// the mount point, on the system disk.
		if image {
			line("Wants=%s", diskService)
			line("After=%s", diskService)
		} else {
			line("RequiresMountsFor=%s", unitQuote(dir))
		}
		line("%s%s", unitRunnerData, rf.data)
	}
	line("")
	line("[Service]")
	line("User=%s", serviceUser)
	if rf.max > 0 {
		line("SupplementaryGroups=docker")
	}
	line("StateDirectory=agentbox-hub")
	line("StateDirectoryMode=0700")
	line("Environment=HOME=/var/lib/agentbox-hub")
	line("Environment=AGENTBOX_HUB_DB=%s", installedDB)
	line("EnvironmentFile=-%s", installedEnv)
	quoted := make([]string, 0, len(args)+1)
	for _, a := range append([]string{installedBin}, args...) {
		quoted = append(quoted, unitQuote(a))
	}
	line("ExecStart=%s", strings.Join(quoted, " "))
	line("Restart=always")
	line("RestartSec=5")
	line("TimeoutStopSec=150")
	line("NoNewPrivileges=yes")
	line("ProtectSystem=full")
	line("")
	line("[Install]")
	line("WantedBy=multi-user.target")
	return b.String(), rf, dir, nil
}

// withFlag is args with the flag name set to value.
func withFlag(args []string, name, value string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--"+name:
			i++ // and its value
		case strings.HasPrefix(args[i], "--"+name+"="):
		default:
			out = append(out, args[i])
		}
	}
	return append(out, "--"+name, value)
}

// unitQuote is s as one word of a systemd unit's command.
func unitQuote(s string) string {
	s = strings.NewReplacer(`%`, `%%`, `$`, `$$`).Replace(s)
	if s != "" && !strings.ContainsAny(s, " \t\n\"'\\;") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

// installSelf copies this program into place, whole or not at all, also over
// one that is running.
func installSelf() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil || self == installedBin {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp := installedBin + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Chmod(0o755), out.Close()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, installedBin)
}

func newUninstallCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the service agentbox-hub install made, and its runners; the hub's data stays",
		Long: `Stops the service, tells its runners to push their agents' work and stop,
deletes the agents' files, with the disk image made for them, and removes the
service and the program. The hub's
data (/var/lib/agentbox-hub) and ` + installedEnv + ` stay: install finds them again.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := canInstall(); err != nil {
				return err
			}
			unit, err := os.ReadFile(installedUnit)
			if err != nil {
				return fmt.Errorf("the hub isn't installed as a service here: %w", err)
			}
			// The hub first, or it would start others. Runners push to the
			// repository themselves; only their agents' sessions, which they
			// keep on the hub, can't be saved again.
			out := cmd.OutOrStdout()
			if err := runCmd("systemctl", "disable", "--now", "agentbox-hub"); err != nil {
				return err
			}
			for l := range strings.Lines(string(unit)) {
				if data, ok := strings.CutPrefix(strings.TrimSpace(l), unitRunnerData); ok {
					if err := runners.StopAll(cmd.Context(), data, out); err != nil {
						return err
					}
				}
			}
			if err := removeDisk(); err != nil {
				return err
			}
			if err := errors.Join(os.Remove(installedUnit), os.Remove(installedBin), runCmd("systemctl", "daemon-reload")); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(out, "The hub is not a service here any more. Its data is still in /var/lib/agentbox-hub, and its settings in %s: delete them if you're done with it.\n", installedEnv)
			return nil
		},
	}
}

// removeDisk removes the disk image and its service, if there is one. Only
// agents' files were in it, and their runners are gone.
func removeDisk() error {
	unit, err := os.ReadFile(installedDisk)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := runCmd("systemctl", "disable", "--now", diskService); err != nil {
		return err
	}
	for l := range strings.Lines(string(unit)) {
		dir, ok := strings.CutPrefix(strings.TrimSpace(l), unitImageDir)
		if !ok {
			continue
		}
		if mounted(filepath.Join(dir, imageMount)) {
			return fmt.Errorf("%s is still in use: not deleting its image", filepath.Join(dir, imageMount))
		}
		if err := errors.Join(os.RemoveAll(filepath.Join(dir, imageFile)), os.Remove(filepath.Join(dir, imageMount))); err != nil {
			return err
		}
	}
	return os.Remove(installedDisk)
}

func runCmd(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
