package hostwsl

import (
	"archive/tar"
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agentbox/internal/paths"
	"agentbox/internal/setupfunnel"
)

//go:embed configure.sh
var configureScript string

// RootfsURL is the Ubuntu 24.04 image for WSL that `agentbox wsl init`
// imports: Canonical's own, the one the Store's Ubuntu 24.04 installs. Its
// SHA256SUMS is beside it. AGENTBOX_WSL_ROOTFS names another, a URL or a file,
// which is then used without a checksum.
const RootfsURL = "https://cloud-images.ubuntu.com/wsl/releases/24.04/current/ubuntu-noble-wsl-amd64-wsl.rootfs.tar.gz"

// Init makes the distro when there isn't one, and sets AgentBox up in it:
// the user, systemd, the Linux agentbox, `agentbox host setup` (Incus, its
// storage and network), the user's git identity and the daemon. Safe to run
// again, which is how a half-done setup is finished.
func (d *Distro) Init(ctx context.Context) error {
	if d.WSL == "" {
		return d.explainSetup(ctx, errNoWSL)
	}
	v, err := d.Version(ctx)
	if err != nil {
		return d.explainSetup(ctx, err)
	}
	_, _ = fmt.Fprintf(d.Log, "==> WSL %s\n", v)
	if err := d.fitMemory(); err != nil {
		_, _ = fmt.Fprintf(d.Log, "note: %v\n", err)
	}
	// One at a time: an app that quit leaves its init running, and the next
	// launch starts another.
	unlock, err := d.lockSetup(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	// Running it is asking for setup, whatever was said before.
	if err := d.editMarks(func(m *setupMarks) { m.Manual = false }); err != nil {
		return err
	}
	st, err := d.State(ctx)
	if err != nil {
		return err
	}
	// A first install downloads the base image on Windows meanwhile, or
	// carries on with what an earlier init got (prefetch.go).
	var pf *prefetch
	if !st.Exists || d.hasPrefetch() {
		d.downloads = newMeter(d.Log)
		defer func() { d.downloads = nil }()
		pf = d.startPrefetch(ctx, d.downloads)
		defer pf.stop()
	}
	if !st.Exists {
		if err := d.explainSetup(ctx, nil); err != nil {
			return err
		}
		// From here a setup cut short leaves a distro to finish, not to use.
		// Not saved, it would be taken for a complete one: stop before making it.
		if err := d.editMarks(func(m *setupMarks) { m.Unfinished = true }); err != nil {
			return err
		}
		if err := d.Import(ctx); err != nil {
			if errors.Is(err, ErrNoVirtualization) {
				d.markNoWSL2(ctx)
				if s := d.Diagnose(ctx); s.Step == StepNestedOff || s.Step == StepFirmwareOff {
					return &SetupError{s}
				}
			}
			return err
		}
		if err := d.editMarks(func(m *setupMarks) { m.NoWSL2 = "" }); err != nil {
			return err
		}
	} else if st.Version == 1 {
		if err := d.explainSetup(ctx, nil); err != nil {
			return err
		}
		if err := d.convert(ctx); err != nil {
			return err
		}
	}

	_, _ = fmt.Fprintf(d.Log, "==> Making %s's user, %s, and turning systemd on\n", d.Name, d.User)
	if _, err := d.exec(ctx, true, strings.NewReader(configureScript), "sh", "-s", d.User); err != nil {
		return fmt.Errorf("configuring %s: %w", d.Name, err)
	}
	// wsl.conf is read when the distro boots: restart it unless it booted
	// with this wsl.conf already, with systemd and with the user as its
	// default. Ubuntu's image has systemd on, so systemd alone doesn't say so,
	// and a distro still defaulting to root would start the daemon as root.
	init, _ := d.exec(ctx, true, nil, "cat", "/proc/1/comm")
	who, _ := d.exec(ctx, false, nil, "id", "-un")
	if strings.TrimSpace(init) != "systemd" || strings.TrimSpace(who) != d.User {
		_, _ = fmt.Fprintf(d.Log, "==> Restarting %s with systemd, and %s as its user\n", d.Name, d.User)
		d.stopDaemon(ctx)
		if err := d.Shutdown(ctx); err != nil {
			return err
		}
	}
	if err := d.waitSystemd(ctx); err != nil {
		return err
	}

	if _, err := d.EnsureBinary(ctx); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(d.Log, "==> Host setup in the distro: Incus, its storage and network, and the user mapping")
	if err := d.execLog(ctx, true, "agentbox", "host", "setup", "--user", d.User); err != nil {
		return fmt.Errorf("host setup in %s: %w", d.Name, err)
	}
	d.copyGitIdentity(ctx)
	// The daemon builds the base image as soon as it starts: from here on
	// the download is its, starting from what the prefetch got.
	pf.handOver(d.Log)
	_, _ = fmt.Fprintln(d.Log, "==> Starting the daemon")
	if err := d.StartDaemon(ctx); err != nil {
		return err
	}
	return d.writeMarks(setupMarks{}) // nothing left to resume
}

// convert moves the distro from WSL 1 to WSL 2, which is what the user would
// be told to do. Nothing of AgentBox's has run in it: Incus can't in WSL 1.
func (d *Distro) convert(ctx context.Context) error {
	if err := d.editMarks(func(m *setupMarks) { m.Unfinished = true }); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(d.Log, "==> Converting %s from WSL 1 to WSL 2\n", d.Name)
	_ = d.Shutdown(ctx) // a running one can't be converted
	if _, err := d.run(ctx, nil, "--set-version", d.Name, "2"); err != nil {
		return explainImport(err)
	}
	return nil
}

// lockSetup waits for any other init to end, and keeps others out until the
// function it returns runs.
func (d *Distro) lockSetup(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(d.Dir, "setup.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	for said := false; !tryLock(f); said = true {
		if !said {
			d.progress("Another setup of %s is still running: waiting for it to end", d.Name)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return func() { _ = f.Close() }, nil // which unlocks it
}

// explainSetup is what stops init before it makes the distro: the first
// step Diagnose finds in the way, or else err (nil to go on).
// AGENTBOX_WSL_SKIP_CHECKS=1 skips it, for a Windows that answers wrong.
func (d *Distro) explainSetup(ctx context.Context, err error) error {
	if os.Getenv("AGENTBOX_WSL_SKIP_CHECKS") != "" {
		return err
	}
	if s := d.Diagnose(ctx); blocks(s.Step) {
		return &SetupError{s}
	}
	return err
}

// initNoting is Init, kept for the setup funnel as the VM's making, with what
// was kept handed to the daemon once it is up (package setupfunnel).
func (d *Distro) initNoting(ctx context.Context) error {
	began := time.Now()
	err := d.Init(ctx)
	p, perr := paths.Default()
	if perr != nil {
		return err
	}
	outcome := setupfunnel.OK
	if err != nil {
		outcome = setupfunnel.Failed
	}
	setupfunnel.Note(p, setupfunnel.VMReady, outcome, began, err)
	if err == nil {
		setupfunnel.Hand(ctx, p, func(ctx context.Context, report io.Reader) error {
			_, err := d.exec(ctx, false, report, "agentbox", "setup-funnel")
			return err
		})
	}
	return err
}

// waitSystemd waits for systemd to finish booting. "degraded" (a unit
// failed) is booted too: WSL's images always have a unit or two that can't
// start in WSL.
func (d *Distro) waitSystemd(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	out, _ := d.exec(ctx, true, nil, "systemctl", "is-system-running", "--wait")
	switch state := strings.TrimSpace(out); state {
	case "running", "degraded":
		return nil
	default:
		if ctx.Err() != nil {
			return fmt.Errorf("systemd didn't finish starting in %s within 3 minutes", d.Name)
		}
		return fmt.Errorf("systemd isn't running in %s (%q): check /etc/wsl.conf has [boot] systemd=true, and that WSL is 0.67.6 or later", d.Name, state)
	}
}

// Import downloads Ubuntu's WSL image, checks it, and makes the distro from
// it, with its disk in d.Dir.
func (d *Distro) Import(ctx context.Context) error {
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		return err
	}
	if err := d.checkVirtualization(ctx); err != nil {
		return err
	}
	tarball, err := d.rootfs(ctx)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(d.Log, "==> Making the %s distro in %s\n", d.Name, d.Dir)
	if _, err := d.run(ctx, nil, "--import", d.Name, d.Dir, tarball, "--version", "2"); err != nil {
		return explainImport(err)
	}
	if tarball == filepath.Join(d.Dir, "rootfs.tar.gz") {
		_ = os.Remove(tarball)
	}
	return nil
}

// rootfs is the image to import, downloaded and checked into d.Dir.
func (d *Distro) rootfs(ctx context.Context) (string, error) {
	src, check := os.Getenv("AGENTBOX_WSL_ROOTFS"), true
	if src == "" {
		src = RootfsURL
	} else {
		check = false
		if !strings.Contains(src, "://") {
			return src, nil
		}
	}
	var want string
	if check {
		sums, err := fetch(ctx, src[:strings.LastIndex(src, "/")+1]+"SHA256SUMS")
		if err != nil {
			return "", fmt.Errorf("fetching the Ubuntu image's checksums: %w", err)
		}
		want = findSum(string(sums), src[strings.LastIndex(src, "/")+1:])
		if want == "" {
			return "", fmt.Errorf("no checksum for %s in its SHA256SUMS", src)
		}
	}
	dst := filepath.Join(d.Dir, "rootfs.tar.gz")
	// What an earlier try downloaded, and failed to import.
	if want != "" && fileDigest(dst) == want {
		_, _ = fmt.Fprintf(d.Log, "==> Using the Ubuntu image downloaded before\n")
		return dst, nil
	}
	_, _ = fmt.Fprintf(d.Log, "==> Downloading %s\n", src)
	if err := download(ctx, src, dst, d.downloads); err != nil {
		return "", err
	}
	if check {
		if got := fileDigest(dst); got != want {
			_ = os.Remove(dst)
			return "", fmt.Errorf("the Ubuntu image's checksum is %s, not the %s its SHA256SUMS says", got, want)
		}
	}
	return dst, nil
}

// fileDigest is a file's SHA-256, "" for one that can't be read.
func fileDigest(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	sum, _ := digest(f)
	return sum
}

func findSum(sums, name string) string {
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return f[0]
		}
	}
	return ""
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return resp, nil
}

func fetch(ctx context.Context, url string) ([]byte, error) {
	resp, err := get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// download fetches url into dst, its progress going to m, which may be nil.
func download(ctx context.Context, url, dst string, m *meter) error {
	resp, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	f, err := os.Create(dst + ".part")
	if err != nil {
		return err
	}
	var w io.Writer = f
	if m != nil && resp.ContentLength > 0 {
		w = io.MultiWriter(f, &counting{m: m, name: meterUbuntu, total: resp.ContentLength})
	}
	_, err = io.Copy(w, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst + ".part")
		return fmt.Errorf("downloading %s: %w", url, err)
	}
	return os.Rename(dst+".part", dst)
}

// execLog runs a command in the distro with its output going to d.Log, for
// the long steps whose progress is worth seeing.
func (d *Distro) execLog(ctx context.Context, root bool, command ...string) error {
	cmd := d.command(ctx, d.execArgs(root, "", command...)...)
	cmd.Stdout, cmd.Stderr = d.Log, d.Log
	return cmd.Run()
}

// copyGitIdentity gives the distro's user the Windows user's git name and
// email, which the daemon commits snapshots with. Best effort: Windows may
// have no git, and the user can set them in the distro.
func (d *Distro) copyGitIdentity(ctx context.Context) {
	git, err := exec.LookPath("git")
	if err != nil {
		return
	}
	for _, key := range []string{"user.name", "user.email"} {
		cmd := exec.CommandContext(ctx, git, "config", "--global", key)
		hideWindow(cmd)
		out, err := cmd.Output()
		value := strings.TrimSpace(string(out))
		if err != nil || value == "" {
			continue
		}
		if have, _ := d.exec(ctx, false, nil, "git", "config", "--global", key); strings.TrimSpace(have) != "" {
			continue
		}
		_, _ = d.exec(ctx, false, nil, "git", "config", "--global", key, value)
	}
}

// Upgrade brings the distro's agentbox up to date and restarts the daemon on
// it, which is what a new version of the app needs.
func (d *Distro) Upgrade(ctx context.Context) error {
	if err := d.ready(ctx); err != nil {
		return err
	}
	if d.readMarks().Unfinished {
		return ErrUnfinished
	}
	installed, err := d.EnsureBinary(ctx)
	if err != nil {
		return err
	}
	if !installed {
		_, _ = fmt.Fprintf(d.Log, "%s's agentbox is up to date\n", d.Name)
	} else if d.daemonAnswers(ctx, 0) {
		_, _ = fmt.Fprintln(d.Log, "==> Restarting the daemon on the new agentbox")
		if _, err := d.exec(ctx, false, nil, "agentbox", "daemon", "stop"); err != nil {
			return err
		}
	}
	return d.StartDaemon(ctx)
}

// Unregister deletes the distro and its disk: every agent, project and
// setting AgentBox has on this computer.
func (d *Distro) Unregister(ctx context.Context) error {
	st, err := d.State(ctx)
	if err != nil {
		return err
	}
	if !st.Exists {
		return errors.New(d.Name + " doesn't exist")
	}
	if _, err := d.run(ctx, nil, "--unregister", d.Name); err != nil {
		return err
	}
	// They were about the distro that's gone, but for Manual, the user's choice.
	return d.editMarks(func(m *setupMarks) { *m = setupMarks{Manual: m.Manual} })
}

// Shell opens a login shell in the distro, in this console.
func (d *Distro) Shell(ctx context.Context) (int, error) {
	if err := d.ready(ctx); err != nil {
		return 1, err
	}
	cmd := d.command(ctx, "--distribution", d.Name, "--cd", "~")
	showWindow(cmd)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := runForeground(cmd)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

// ErrNoVirtualization is why WSL 2 can't start a distro: the Virtual Machine
// Platform feature is off, or virtualization is off in the firmware. Its text
// is what the app's setup card looks for to show the same steps with a copy
// button.
var ErrNoVirtualization = errors.New("WSL can't start a WSL 2 distro: Windows' Virtual Machine Platform is off, or virtualization is off in the BIOS/UEFI. " +
	"Run agentbox wsl fix (one administrator prompt), or in PowerShell, as administrator: wsl --install --no-distribution (or: dism.exe /online /enable-feature /featurename:VirtualMachinePlatform /all /norestart), then restart Windows. " +
	"If it still fails, turn on virtualization (Intel VT-x / AMD SVM) in the BIOS/UEFI: Task Manager > Performance > CPU shows \"Virtualization: Enabled\"")

// noVirtualization reports whether what wsl.exe said means WSL 2 can't create
// its VM for want of the Virtual Machine Platform or of virtualization. Its
// messages are translated, but its error codes (HCS_E_SERVICE_NOT_AVAILABLE,
// HCS_E_HYPERV_NOT_INSTALLED, WSL_E_VIRTUAL_MACHINE_PLATFORM_REQUIRED, …) and
// the 0x80370102 HRESULTs are not.
func noVirtualization(said string) bool {
	s := strings.ToLower(said)
	for _, m := range []string{
		"required feature is not installed",
		"virtual machine platform",
		"virtualmachineplatform",
		"hcs_e_service_not_available",
		"hcs_e_hyperv_not_installed",
		"wsl_e_virtual_machine_platform_required",
		"wsl_e_virtualization_not_enabled",
		"0x80370102",
		"0x80370114",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// explainImport turns a failed import into ErrNoVirtualization when that is why.
func explainImport(err error) error {
	var we *wslError
	if errors.As(err, &we) && noVirtualization(we.said) {
		return fmt.Errorf("%w (wsl said: %s)", ErrNoVirtualization, err)
	}
	return err
}

// probeTar writes the smallest archive newer WSL accepts as a distro: the
// top-level directories of a Linux root and an /etc/os-release. An empty one
// (two zero blocks) is rejected as "not a valid Linux distribution".
func probeTar(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(f)
	for _, dir := range []string{"bin/", "dev/", "etc/", "home/", "proc/", "root/", "run/", "sys/", "tmp/", "usr/", "usr/bin/", "var/"} {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: dir, Mode: 0o755}); err != nil {
			_ = f.Close()
			return err
		}
	}
	osRelease := []byte("NAME=\"AgentBox probe\"\nID=agentbox-probe\n")
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "etc/os-release", Mode: 0o644, Size: int64(len(osRelease))}); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := tw.Write(osRelease); err != nil {
		_ = f.Close()
		return err
	}
	if err := tw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// checkVirtualization imports a tiny image as a throwaway WSL 2 distro, which
// fails the way the real import would, so a machine that can't run WSL 2 is
// told before the 300 MB Ubuntu image is downloaded. It returns an error only
// for that; any other failure is the real import's to meet and say.
func (d *Distro) checkVirtualization(ctx context.Context) error {
	_, err := d.probeWSL2(ctx)
	return err
}

// probeWSL2 is checkVirtualization, and whether the probe was made: false with
// no error is a probe that failed for another reason, which says nothing of
// whether WSL 2 works.
func (d *Distro) probeWSL2(ctx context.Context) (bool, error) {
	probe := d.Name + "-probe"
	dir, err := os.MkdirTemp(d.Dir, "probe-")
	if err != nil {
		return false, nil
	}
	defer func() { _ = os.RemoveAll(dir) }()
	tarball := filepath.Join(dir, "probe.tar")
	if err := probeTar(tarball); err != nil {
		return false, nil
	}
	_, err = d.run(ctx, nil, "--import", probe, filepath.Join(dir, "disk"), tarball, "--version", "2")
	if err == nil {
		_, _ = d.run(ctx, nil, "--unregister", probe)
		return true, nil
	}
	var we *wslError
	if errors.As(err, &we) && noVirtualization(we.said) {
		return false, explainImport(err)
	}
	return false, nil
}
