// Package codex runs the Codex CLI on the machine the daemon runs on, for
// logging agents in to Codex.
//
// That machine is the VM on Linux, the Mac and Windows, which has no Codex of
// its own, nor Node or mise to install one with. So the Codex CLI is fetched
// on first use, the way OpenCode's is (internal/opencode): the version
// tools.txt pins for agents, so the login is written in the format the agents'
// Codex reads, the official release's static (musl) binary, checked against
// the sha256 recorded below, and kept under AgentBox's tools directory.
// Nothing goes on the user's PATH, and a VM made before this needs nothing
// rebuilt: the first login downloads it.
package codex

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agentbox/internal/image"
)

// Command is the Codex CLI's name, on PATH and in AgentBox's tools directory.
const Command = "codex"

// Version is the Codex AgentBox runs: the one tools.txt pins.
var Version = func() string {
	spec := image.Pin("codex")
	return spec[strings.LastIndex(spec, "@")+1:]
}()

// sums are the sha256 of each release tarball AgentBox may download, as GitHub
// lists them for the release's assets, kept here so a hash can't be swapped
// along with the tarball it vouches for. Moving the pin in tools.txt on means
// adding the new release's lines here (gh release view rust-v<version> -R
// openai/codex --json assets); a test fails until it does.
var sums = map[string]string{
	"0.155.0/codex-x86_64-unknown-linux-musl.tar.gz":  "e415cc3adb94ade16e8d44b4dd58a9201cc34b2ee51a5d6eddf2a3a00aecb6c0",
	"0.155.0/codex-aarch64-unknown-linux-musl.tar.gz": "8b4a9c356916c515f7c93f918a01b8fa1371bcc9758addbfa723b85fbec5694b",
	"0.177.4/codex-x86_64-unknown-linux-musl.tar.gz":  "ce7f935d57c42f85e579062da33705e99bd1f88dd174d2abd866db077e63d22c",
	"0.177.4/codex-aarch64-unknown-linux-musl.tar.gz": "191243322a421a9d6004051abae7258438566b726ac748d91a10c6aaf01bfeff",
}

// Releases is where Codex's release tarballs are downloaded from.
const Releases = "https://github.com/openai/codex/releases/download"

// installTimeout bounds the download: the tarball is about 100 MiB.
const installTimeout = 10 * time.Minute

// Installer fetches the Codex CLI into Dir.
type Installer struct {
	Dir      string // AgentBox's tools directory; codex goes in <Dir>/codex/<version>
	Releases string // "" is Releases; tests point it elsewhere
	Arch     string // "" is runtime.GOARCH
}

// Path is where the pinned Codex is once installed.
func (i Installer) Path() string {
	return filepath.Join(i.Dir, "codex", Version, Command)
}

// target is the release's name for this machine: its tarball is
// codex-<target>.tar.gz, holding one file, codex-<target>.
func (i Installer) target() (string, error) {
	arch := i.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	switch arch {
	case "amd64":
		return "x86_64-unknown-linux-musl", nil
	case "arm64":
		return "aarch64-unknown-linux-musl", nil
	}
	return "", fmt.Errorf("no Codex build for linux/%s: its releases publish only amd64 and arm64", arch)
}

// Ensure returns the path of a Codex CLI to run: the pinned one, downloaded
// the first time. When that download fails, a codex already on PATH will do;
// only with neither is it an error. status says what it is doing while it
// downloads.
func (i Installer) Ensure(ctx context.Context, status func(string)) (string, error) {
	own := i.Path()
	if st, err := os.Stat(own); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
		return own, nil
	}
	if path := pinnedOnPath(ctx); path != "" {
		return path, nil
	}
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	err := i.install(ctx, status)
	if err == nil {
		return own, nil
	}
	if path, lookErr := exec.LookPath(Command); lookErr == nil {
		return path, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("downloading Codex took longer than %s: check this machine's connection", installTimeout)
	}
	return "", fmt.Errorf("installing Codex %s: %w", Version, err)
}

// pinnedOnPath is a codex on the PATH that is the pinned version, which
// saves downloading the same one again: the AgentBox server's image
// (packaging/hub/Dockerfile) has it installed. "" when there is none, or it
// is another version.
func pinnedOnPath(ctx context.Context) string {
	path, err := exec.LookPath(Command)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	// "codex-cli 0.177.4"
	if f := strings.Fields(string(out)); len(f) == 0 || f[len(f)-1] != Version {
		return ""
	}
	return path
}

// install downloads the release tarball, checks its sha256, unpacks its one
// binary and only then moves it into place, so an interrupted install leaves
// nothing half done.
func (i Installer) install(ctx context.Context, status func(string)) error {
	target, err := i.target()
	if err != nil {
		return err
	}
	asset := "codex-" + target + ".tar.gz"
	want, ok := sums[Version+"/"+asset]
	if !ok {
		return fmt.Errorf("AgentBox has no checksum for %s %s", asset, Version)
	}
	base := i.Releases
	if base == "" {
		base = Releases
	}
	url := fmt.Sprintf("%s/rust-v%s/%s", strings.TrimSuffix(base, "/"), Version, asset)

	dir := filepath.Dir(i.Path())
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	tarball, err := os.CreateTemp(parent, ".download-*.tar.gz")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tarball.Name()) }()
	defer func() { _ = tarball.Close() }()

	status("Downloading Codex (about 100 MiB), once for this machine")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: %s", asset, resp.Status)
	}
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tarball, hash), io.LimitReader(resp.Body, 1<<30)); err != nil {
		return fmt.Errorf("downloading %s: %w", asset, err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return fmt.Errorf("%s doesn't match its checksum (got sha256 %s, want %s)", asset, got, want)
	}

	staging, err := os.MkdirTemp(parent, ".staging-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	if _, err := tarball.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := extract(tarball, "codex-"+target, filepath.Join(staging, Command)); err != nil {
		return fmt.Errorf("unpacking %s: %w", asset, err)
	}
	_ = os.RemoveAll(dir)
	if err := os.Rename(staging, dir); err != nil {
		return err
	}
	// Versions an older AgentBox installed are no use to anything now.
	if entries, err := os.ReadDir(parent); err == nil {
		for _, e := range entries {
			if e.IsDir() && e.Name() != Version && !strings.HasPrefix(e.Name(), ".") {
				_ = os.RemoveAll(filepath.Join(parent, e.Name()))
			}
		}
	}
	return nil
}

// extract writes the tarball's file called name to dst.
func extract(r io.Reader, name, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("it has no %s", name)
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg || strings.TrimPrefix(h.Name, "./") != name {
			continue
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, tr); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}
}
