package codex

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

const amd64Target = "x86_64-unknown-linux-musl"

// release serves tarball at the pinned release's path and vouches for it in
// sums. Tests using it change a package variable, so none run in parallel.
func release(t *testing.T, tarball []byte, status int) (url string, hits *int) {
	t.Helper()
	key := Version + "/codex-" + amd64Target + ".tar.gz"
	was := sums[key]
	t.Cleanup(func() { sums[key] = was })
	sum := sha256.Sum256(tarball)
	sums[key] = hex.EncodeToString(sum[:])
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if status != 0 && status != http.StatusOK {
			http.Error(w, "nope", status)
			return
		}
		_, _ = w.Write(tarball)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &n
}

func rawTar(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range entries {
		body := "content of " + h.Name
		h.Size = int64(len(body))
		if h.Typeflag != tar.TypeReg {
			h.Size = 0
			body = ""
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestInstallFailuresLeaveNothingBehind(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no codex anywhere
	good := tarball(t, "codex-"+amd64Target, []byte("bin"))
	for name, tc := range map[string]struct {
		body   []byte
		status int
		want   string
	}{
		"server error":      {good, http.StatusBadGateway, "502"},
		"not found":         {good, http.StatusNotFound, "404"},
		"not a tarball":     {[]byte("<html>captive portal</html>"), 0, "unpacking"},
		"binary is missing": {tarball(t, "something-else", []byte("x")), 0, "no codex-" + amd64Target},
		"binary is a link": {rawTar(t, tar.Header{Name: "codex-" + amd64Target, Typeflag: tar.TypeSymlink, Linkname: "/bin/sh", Mode: 0o755}),
			0, "no codex-" + amd64Target},
	} {
		t.Run(name, func(t *testing.T) {
			url, _ := release(t, tc.body, tc.status)
			dir := t.TempDir()
			i := Installer{Dir: dir, Releases: url + "/", Arch: "amd64"} // a trailing slash is fine
			_, err := i.Ensure(context.Background(), func(string) {})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if _, err := os.Stat(i.Path()); !os.IsNotExist(err) {
				t.Errorf("a failed install left %s", i.Path())
			}
			// No download or staging leftovers beside it.
			entries, _ := os.ReadDir(filepath.Join(dir, "codex"))
			for _, e := range entries {
				t.Errorf("left behind: %s", e.Name())
			}
		})
	}
}

func TestInstallRefusesWhatItCannotVouchFor(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := Installer{Dir: t.TempDir(), Arch: "riscv64"}.Ensure(context.Background(), func(string) {})
	if err == nil || !strings.Contains(err.Error(), "no Codex build for linux/riscv64") {
		t.Errorf("err = %v", err)
	}
	was := Version
	t.Cleanup(func() { Version = was })
	Version = "0.0.1-unlisted"
	_, err = Installer{Dir: t.TempDir(), Arch: "arm64", Releases: "http://127.0.0.1:1"}.Ensure(context.Background(), func(string) {})
	if err == nil || !strings.Contains(err.Error(), "no checksum") {
		t.Errorf("an unlisted version: err = %v", err)
	}
}

func TestEnsureFallsBackToAnyCodexOnPathWhenTheDownloadFails(t *testing.T) {
	bin := t.TempDir()
	stub := filepath.Join(bin, "codex")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho codex-cli 0.0.1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	url, hits := release(t, nil, http.StatusInternalServerError)
	got, err := Installer{Dir: t.TempDir(), Releases: url, Arch: "amd64"}.Ensure(context.Background(), func(string) {})
	if err != nil || got != stub {
		t.Fatalf("Ensure = %q, %v; want the codex on PATH", got, err)
	}
	if *hits != 1 {
		t.Errorf("tried the download %d times", *hits)
	}
}

func TestEnsureReusesOwnInstallOnlyWhenExecutable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	i := Installer{Dir: dir, Arch: "amd64", Releases: "http://127.0.0.1:1"} // unreachable: must not be asked
	if err := os.MkdirAll(filepath.Dir(i.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(i.Path(), []byte("x"), 0o644); err != nil { // not executable
		t.Fatal(err)
	}
	if _, err := i.Ensure(context.Background(), func(string) {}); err == nil {
		t.Fatal("a file that can't run was taken as Codex")
	}
	if err := os.Chmod(i.Path(), 0o755); err != nil {
		t.Fatal(err)
	}
	var said []string
	got, err := i.Ensure(context.Background(), func(s string) { said = append(said, s) })
	if err != nil || got != i.Path() || len(said) != 0 {
		t.Fatalf("Ensure = %q, %v, said %v", got, err, said)
	}
}

func TestEnsureCancelled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	url, _ := release(t, tarball(t, "codex-"+amd64Target, []byte("x")), 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Installer{Dir: t.TempDir(), Releases: url, Arch: "amd64"}).Ensure(ctx, func(string) {}); err == nil {
		t.Fatal("a cancelled install succeeded")
	}
}

func TestInstallKeepsDotDirsAndFilesOfOtherVersions(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	good := tarball(t, "./codex-"+amd64Target, []byte("#!/bin/sh\n")) // ./ prefix, as some tars write
	url, _ := release(t, good, 0)
	dir := t.TempDir()
	parent := filepath.Join(dir, "codex")
	for _, d := range []string{"0.1.0", "0.2.0", ".other-process"} {
		if err := os.MkdirAll(filepath.Join(parent, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A file isn't a version directory, so it isn't swept.
	if err := os.WriteFile(filepath.Join(parent, "notes"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Installer{Dir: dir, Releases: url, Arch: "amd64"}).Ensure(context.Background(), func(string) {}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(parent)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	if want := []string{".other-process", Version, "notes"}; !slices.Equal(names, want) {
		t.Errorf("kept %v, want %v", names, want)
	}
}

func TestExtract(t *testing.T) {
	t.Parallel()
	dst := filepath.Join(t.TempDir(), "codex")
	// Directories and links of the same name are skipped; the regular file wins.
	tgz := rawTar(t,
		tar.Header{Name: "codex-x", Typeflag: tar.TypeDir, Mode: 0o755},
		tar.Header{Name: "codex-x", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		tar.Header{Name: "other", Typeflag: tar.TypeReg, Mode: 0o644},
		tar.Header{Name: "./codex-x", Typeflag: tar.TypeReg, Mode: 0o600},
	)
	if err := extract(bytes.NewReader(tgz), "codex-x", dst); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dst)
	st, _ := os.Stat(dst)
	if string(b) != "content of ./codex-x" || st.Mode().Perm() != 0o755 {
		t.Errorf("wrote %q with mode %v", b, st.Mode())
	}
	if err := extract(bytes.NewReader(tgz), "absent", dst); err == nil || !strings.Contains(err.Error(), "no absent") {
		t.Errorf("missing file: %v", err)
	}
	if err := extract(strings.NewReader("plain text"), "x", dst); err == nil {
		t.Error("plain text unpacked")
	}
	// Truncated in the middle of the entry.
	if err := extract(bytes.NewReader(tgz[:len(tgz)/2]), "codex-x", dst); err == nil {
		t.Error("a truncated tarball unpacked")
	}
	if err := extract(bytes.NewReader(tgz), "codex-x", filepath.Join(t.TempDir(), "no", "dir", "codex")); err == nil {
		t.Error("wrote into a missing directory")
	}
}

func fakeCodex(t *testing.T, body string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n[ -n \"$FAKE_CODEX_WARMUP\" ] && exit 0\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	// A fork in a parallel test can hold the script's write end open for an
	// instant, and exec then fails with "text file busy": run it once with
	// nothing to do, and retry until it doesn't.
	for range 50 {
		cmd := exec.Command(script)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "FAKE_CODEX_WARMUP=1"}
		if err := cmd.Run(); !errors.Is(err, syscall.ETXTBSY) {
			break
		}
		runtime.Gosched()
	}
	return script
}

func TestLoginArgs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		l    Login
		want string
	}{
		{Login{}, "login"},
		{Login{DeviceAuth: true}, "login --device-auth"},
		{Login{APIKey: strings.NewReader("k")}, "login --with-api-key"},
		{Login{DeviceAuth: true, APIKey: strings.NewReader("k")}, "login --with-api-key"}, // a key wins
	} {
		if got := strings.Join(tc.l.Args(), " "); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.l, got, tc.want)
		}
	}
}

func TestLoginWithAPIKeyReadsItFromStdinAndReportsNoPage(t *testing.T) {
	t.Parallel()
	script := fakeCodex(t, "read key\necho \"saw https://example.com/page\"\nprintf '{\"OPENAI_API_KEY\":\"%s\"}' \"$key\" >\"$CODEX_HOME/auth.json\"\n")
	paged := false
	auth, err := Login{Command: script, APIKey: strings.NewReader("sk-test\n"), Page: func(string, string) { paged = true }}.Run(context.Background(), t.TempDir())
	if err != nil || string(auth) != `{"OPENAI_API_KEY":"sk-test"}` {
		t.Fatalf("auth = %s, %v", auth, err)
	}
	if paged {
		t.Error("an API key login reported a page to open")
	}
}

func TestLoginDeviceCodeWaitsForBothPageAndCode(t *testing.T) {
	t.Parallel()
	script := fakeCodex(t, "echo 'visit https://auth.openai.com/codex/device'\necho 'code: AB12-CD34'\necho 'again https://other.example/x AB12-CD34'\nprintf '{}' >\"$CODEX_HOME/auth.json\"\n")
	var calls [][2]string
	_, err := Login{Command: script, DeviceAuth: true, Page: func(u, c string) { calls = append(calls, [2]string{u, c}) }}.Run(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != [2]string{"https://auth.openai.com/codex/device", "AB12-CD34"} {
		t.Errorf("Page calls = %v", calls)
	}
}

func TestLoginErrors(t *testing.T) {
	t.Parallel()
	t.Run("no CLI", func(t *testing.T) {
		t.Parallel()
		_, err := Login{Command: "codex-surely-not-installed"}.Run(context.Background(), t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "no Codex CLI at") {
			t.Errorf("err = %v", err)
		}
		// A missing absolute path isn't ErrNotFound, so it comes through as the OS error.
		missing := filepath.Join(t.TempDir(), "nope")
		if _, err := (Login{Command: missing}).Run(context.Background(), t.TempDir()); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("not executable", func(t *testing.T) {
		t.Parallel()
		p := filepath.Join(t.TempDir(), "codex")
		_ = os.WriteFile(p, []byte("x"), 0o644)
		if _, err := (Login{Command: p}).Run(context.Background(), t.TempDir()); err == nil {
			t.Error("ran a file that isn't executable")
		}
	})
	t.Run("exits 0 without auth.json", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		_, err := Login{Command: fakeCodex(t, "echo done\n")}.Run(context.Background(), dir)
		if err == nil || !strings.Contains(err.Error(), "stored no login") {
			t.Errorf("err = %v", err)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("left %v", entries)
		}
	})
	t.Run("failure keeps only the last lines, colours stripped", func(t *testing.T) {
		t.Parallel()
		body := "for i in 1 2 3 4 5 6; do printf '\\033[31mline %s\\033[0m\\n' $i; done\n\necho\nexit 3\n"
		_, err := Login{Command: fakeCodex(t, body)}.Run(context.Background(), t.TempDir())
		if err == nil || !strings.Contains(err.Error(), ": line 3 / line 4 / line 5 / line 6") || strings.Contains(err.Error(), "\x1b") || strings.Contains(err.Error(), "line 2") {
			t.Errorf("err = %v", err)
		}
		if !strings.Contains(err.Error(), "exit status 3") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		started := make(chan struct{})
		var once bool
		go func() { <-started; cancel() }()
		_, err := Login{Command: fakeCodex(t, "echo https://auth.openai.com/x\nexec sleep 30\n"), Page: func(string, string) {
			if !once {
				once = true
				close(started)
			}
		}}.Run(ctx, t.TempDir())
		if err != context.Canceled {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	})
}

func TestLoginEnvironment(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "env")
	script := fakeCodex(t, "echo \"$CODEX_HOME|$KEEP|$CODEX_HOME_X\" >"+out+"\nprintf '{}' >\"$CODEX_HOME/auth.json\"\n")
	_, err := Login{Command: script, Env: []string{"CODEX_HOME=/home/user/.codex", "KEEP=yes", "CODEX_HOME_X=y", "PATH=/usr/bin:/bin"}}.Run(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	parts := strings.Split(strings.TrimSpace(string(b)), "|")
	if strings.Contains(parts[0], "/home/user") || !strings.Contains(parts[0], ".codex-login-") || parts[1] != "yes" || parts[2] != "y" {
		t.Errorf("env = %q", b)
	}
}

func TestWithoutVarsAndLastLines(t *testing.T) {
	t.Parallel()
	got := withoutVars([]string{"A=1", "AB=2", "A=3", "noequals", "B=x=y"}, "A", "B")
	if !slices.Equal(got, []string{"AB=2", "noequals"}) {
		t.Errorf("got %v", got)
	}
	var l lastLines
	if l.String() != "" {
		t.Error("empty tail wrote text")
	}
	l.add("")
	if l.String() != "" {
		t.Error("blank line kept")
	}
}
