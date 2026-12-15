package codex

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryPinnedReleaseHasItsChecksums(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		target, err := Installer{Arch: arch}.target()
		if err != nil {
			t.Fatal(err)
		}
		if len(sums[Version+"/codex-"+target+".tar.gz"]) != 64 {
			t.Errorf("tools.txt pins codex %s, but install.go has no sha256 for its %s build", Version, target)
		}
	}
}

func tarball(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The VM has no Codex, so `agentbox auth codex` used to fail there: Ensure is
// what gives it one, the pinned release, checked against its sha256.
func TestEnsureInstallsThePinnedReleaseWithNoCodexOnPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	const target = "x86_64-unknown-linux-musl"
	good := tarball(t, "codex-"+target, []byte("#!/bin/sh\necho "+Version+"\n"))
	sum := sha256.Sum256(good)
	key := Version + "/codex-" + target + ".tar.gz"
	was := sums[key]
	t.Cleanup(func() { sums[key] = was })
	sums[key] = hex.EncodeToString(sum[:])

	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		_, _ = w.Write(good)
	}))
	defer srv.Close()
	dir := t.TempDir()
	// An older version's leftovers go once the new one is in.
	if err := os.MkdirAll(filepath.Join(dir, "codex", "0.1.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	i := Installer{Dir: dir, Releases: srv.URL, Arch: "amd64"}
	got, err := i.Ensure(context.Background(), func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if got != i.Path() || asked != "/rust-v"+Version+"/codex-"+target+".tar.gz" {
		t.Errorf("Ensure = %s after asking for %s", got, asked)
	}
	if st, err := os.Stat(got); err != nil || st.Mode()&0o111 == 0 {
		t.Errorf("no executable codex at %s: %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "codex", "0.1.0")); !os.IsNotExist(err) {
		t.Errorf("the old version was kept: %v", err)
	}

	// A tampered download is refused, and with no codex on PATH that's an error.
	sums[key] = strings.Repeat("0", 64)
	if _, err := (Installer{Dir: t.TempDir(), Releases: srv.URL, Arch: "amd64"}).Ensure(context.Background(), func(string) {}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("a download that doesn't match its checksum: err = %v", err)
	}
}

// A codex on PATH at the pinned version is used as it is (the AgentBox
// server's image has one); another version is not, and the pinned one is
// downloaded.
func TestEnsureUsesThePinnedCodexOnPath(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	write := func(version string) string {
		path := filepath.Join(bin, Command)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho codex-cli "+version+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no downloads here", http.StatusNotFound)
	}))
	defer srv.Close()
	path := write(Version)
	got, err := Installer{Dir: t.TempDir(), Releases: srv.URL, Arch: "amd64"}.Ensure(context.Background(), func(string) {})
	if err != nil || got != path {
		t.Errorf("Ensure = %q, %v; want the PATH's %s", got, err, path)
	}
	write("0.1.0")
	var downloaded bool
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloaded = true
		http.Error(w, "no", http.StatusNotFound)
	})
	_, _ = Installer{Dir: t.TempDir(), Releases: srv.URL, Arch: "amd64"}.Ensure(context.Background(), func(string) {})
	if !downloaded {
		t.Error("an older codex on PATH was used rather than downloading the pinned one")
	}
}

// Run reads the page and the device code out of what Codex prints, colours
// and all, and keeps the auth.json it writes.
func TestLoginReportsTheDeviceCodeAndKeepsTheLogin(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(t.TempDir(), "codex")
	body := "#!/bin/sh\necho \"$@\" >" + filepath.Join(dir, "args") + "\n" +
		"printf '1. Open this link\\n   \\033[94mhttps://auth.openai.com/codex/device\\033[0m\\n'\n" +
		"printf '2. Enter this one-time code \\033[90m(expires in 15 minutes)\\033[0m\\n   \\033[94m1GGO-D7PWF\\033[0m\\n'\n" +
		"printf '{\"auth_mode\":\"chatgpt\"}' >\"$CODEX_HOME/auth.json\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var url, code string
	var out bytes.Buffer
	auth, err := Login{Command: script, DeviceAuth: true, Output: &out, Page: func(u, c string) { url, code = u, c }}.Run(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://auth.openai.com/codex/device" || code != "1GGO-D7PWF" {
		t.Errorf("Page(%q, %q)", url, code)
	}
	if string(auth) != `{"auth_mode":"chatgpt"}` || !strings.Contains(out.String(), "one-time code") {
		t.Errorf("auth = %s, output = %q", auth, out.String())
	}
	if args, _ := os.ReadFile(filepath.Join(dir, "args")); strings.TrimSpace(string(args)) != "login --device-auth" {
		t.Errorf("ran codex %s", args)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("the login's CODEX_HOME was left behind: %v", entries)
	}
}

// The browser login's page is the one Codex says to navigate to, not its
// local server's address.
func TestLoginReportsTheBrowserPage(t *testing.T) {
	script := filepath.Join(t.TempDir(), "codex")
	body := "#!/bin/sh\necho 'Starting local login server on http://localhost:1455.'\n" +
		"echo 'If your browser did not open, navigate to this URL to authenticate:'\necho\n" +
		"echo 'https://auth.openai.com/oauth/authorize?response_type=code&state=x'\n" +
		"printf '{}' >\"$CODEX_HOME/auth.json\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var url string
	if _, err := (Login{Command: script, Page: func(u, _ string) { url = u }}).Run(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if url != "https://auth.openai.com/oauth/authorize?response_type=code&state=x" {
		t.Errorf("Page(%q)", url)
	}
}

func TestLoginThatFailsSaysWhy(t *testing.T) {
	script := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Error logging in: device code login is not enabled'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Login{Command: script, DeviceAuth: true}.Run(context.Background(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "device code login is not enabled") {
		t.Errorf("err = %v", err)
	}
}
