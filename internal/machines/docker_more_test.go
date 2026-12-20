package machines

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// script is a container runtime named name in a fresh directory, whose body
// is a shell script; each call is logged to $dir/log first.
func script(t *testing.T, name, body string) (bin string, log func() string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, name)
	src := "#!/bin/sh\n[ -n \"$WARMUP\" ] && exit 0\ndir=$(dirname \"$0\")\nprintf '%s\\n' \"$*\" >>\"$dir/log\"\n" + body
	if err := os.WriteFile(bin, []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	// Another test's fork can hold the script's write end open for an
	// instant, and exec then fails with "text file busy": run it once, and
	// retry until it doesn't.
	for range 50 {
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), "WARMUP=1")
		if err := cmd.Run(); !errors.Is(err, syscall.ETXTBSY) {
			break
		}
		runtime.Gosched()
	}
	return bin, func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "log"))
		return string(b)
	}
}

func TestDetectDockerFindsTheRuntime(t *testing.T) {
	// Not parallel: it sets PATH and the environment.
	t.Run("none installed", func(t *testing.T) {
		t.Setenv("AGENTBOX_MACHINES_RUNTIME", "")
		t.Setenv("PATH", t.TempDir())
		if _, err := DetectDocker(context.Background()); err == nil || !strings.Contains(err.Error(), "neither is installed") {
			t.Errorf("err = %v", err)
		}
	})
	for _, tc := range []struct {
		name, bin, info      string
		wantEngine, wantUser string
		wantRootless         bool
	}{
		{"podman wins over docker", "podman", "true", "podman", "0:0", true},
		{"rootful podman", "podman", "false", "podman", "", false},
		{"rootless docker", "docker", `["name=seccomp","name=rootless"]`, "docker", "0:0", true},
		{"rootful docker", "docker", `["name=seccomp"]`, "docker", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, _ := script(t, tc.bin, "[ \"$1\" = info ] && echo '"+tc.info+"'\n")
			if tc.bin == "docker" {
				// docker must be picked even though podman is absent.
				t.Setenv("PATH", filepath.Dir(bin)+":/usr/bin:/bin")
			} else {
				dockerBin, _ := script(t, "docker", "echo '[\"name=rootless\"]'\n")
				t.Setenv("PATH", filepath.Dir(bin)+":"+filepath.Dir(dockerBin)+":/usr/bin:/bin")
			}
			t.Setenv("AGENTBOX_MACHINES_RUNTIME", "")
			d, err := DetectDocker(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if d.Engine != tc.wantEngine || d.Rootless != tc.wantRootless || d.Name() != tc.wantEngine {
				t.Errorf("detected %+v", d)
			}
			if tc.wantRootless && d.user() != "0:0" {
				t.Errorf("user = %s", d.user())
			}
			if !tc.wantRootless && d.user() != strconv.Itoa(d.UID)+":"+strconv.Itoa(d.GID) {
				t.Errorf("user = %s", d.user())
			}
		})
	}
}

func TestRuntimeErrorsCarryItsStderr(t *testing.T) {
	t.Parallel()
	bin, _ := script(t, "docker", "echo 'Error: boom' >&2\nexit 3\n")
	d := &Docker{Bin: bin, Engine: "docker"}
	if _, err := d.run(context.Background(), nil, "ps"); err == nil || err.Error() != "docker ps: Error: boom" {
		t.Errorf("err = %v", err)
	}
	quiet, _ := script(t, "podman", "exit 3\n")
	d = &Docker{Bin: quiet, Engine: "podman"}
	if _, err := d.run(context.Background(), nil, "ps"); err == nil || !strings.Contains(err.Error(), "podman ps: exit status 3") {
		t.Errorf("err = %v", err)
	}
}

func TestEnsureImageBuildsOnlyWhenMissing(t *testing.T) {
	t.Parallel()
	have, log := script(t, "docker", "exit 0\n")
	d := &Docker{Bin: have, Engine: "docker"}
	if err := d.EnsureImage(context.Background(), "img:1", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log(), "build") {
		t.Errorf("rebuilt an image that is there:\n%s", log())
	}

	missing, log := script(t, "docker", `case "$1" in
image) echo 'Error: No such image' >&2; exit 1 ;;
build) echo 'step 1'; echo 'step 2' >&2 ;;
esac
`)
	var lines []string
	d = &Docker{Bin: missing, Engine: "docker"}
	if err := d.EnsureImage(context.Background(), "img:2", func(l string) { lines = append(lines, l) }); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(lines, ","); !strings.Contains(got, "step 1") || !strings.Contains(got, "step 2") {
		t.Errorf("progress = %v", lines)
	}
	var build string
	for _, l := range strings.Split(log(), "\n") {
		if strings.HasPrefix(l, "build ") {
			build = l
		}
	}
	for _, want := range []string{"-t img:2", "--build-arg PLAYWRIGHT_MCP=", "--progress plain"} {
		if !strings.Contains(build, want) {
			t.Errorf("build line %q lacks %q", build, want)
		}
	}

	// Podman has no --progress.
	pod, plog := script(t, "podman", "[ \"$1\" = image ] && exit 1\nexit 0\n")
	if err := (&Docker{Bin: pod, Engine: "podman"}).Build(context.Background(), "img:3", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plog(), "--progress") {
		t.Errorf("podman was given --progress:\n%s", plog())
	}
}

func TestBuildFailureShowsTheLastLines(t *testing.T) {
	t.Parallel()
	bin, _ := script(t, "docker", `[ "$1" = build ] || exit 0
i=1; while [ $i -le 30 ]; do echo "line $i"; i=$((i+1)); done
exit 1
`)
	err := (&Docker{Bin: bin, Engine: "docker"}).Build(context.Background(), "img", nil)
	if err == nil || !strings.Contains(err.Error(), "building the machine image") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "line 30") || !strings.Contains(err.Error(), "line 16") || strings.Contains(err.Error(), "line 15\n") {
		t.Errorf("not the last 15 lines:\n%q", err.Error())
	}
}

func TestRemoveToleratesWhatIsAlreadyGone(t *testing.T) {
	t.Parallel()
	gone, log := script(t, "docker", "echo 'Error: No such container: x' >&2; exit 1\n")
	if err := (&Docker{Bin: gone, Engine: "docker"}).Remove(context.Background(), "/wt"); err != nil {
		t.Errorf("Remove of nothing = %v", err)
	}
	if !strings.Contains(log(), "volume rm -f "+containerName("/wt")+"-docker") {
		t.Errorf("the volume wasn't removed:\n%s", log())
	}
	bad, _ := script(t, "docker", "echo 'permission denied' >&2; exit 1\n")
	if err := (&Docker{Bin: bad, Engine: "docker"}).Remove(context.Background(), "/wt"); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("Remove = %v", err)
	}
	// The volume failing for another reason is reported too.
	vol, _ := script(t, "docker", "[ \"$1\" = volume ] && { echo 'in use' >&2; exit 1; }\nexit 0\n")
	if err := (&Docker{Bin: vol, Engine: "docker"}).Remove(context.Background(), "/wt"); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("Remove = %v", err)
	}
}

func TestMemoryUsage(t *testing.T) {
	t.Parallel()
	bin, log := script(t, "docker", "printf '/a\\t312.4MiB / 4GiB\\nb\\t1GiB / 4GiB\\ngarbage\\n'\n")
	d := &Docker{Bin: bin, Engine: "docker"}
	got, err := d.MemoryUsage(context.Background(), []string{"a", "b"})
	if err != nil || len(got) != 2 || got["a"] != "312.4MiB" || got["b"] != "1GiB" {
		t.Errorf("usage = %v, %v", got, err)
	}
	if none, err := d.MemoryUsage(context.Background(), nil); err != nil || len(none) != 0 || strings.Count(log(), "\n") != 1 {
		t.Errorf("no names ran the runtime: %v %v\n%s", none, err, log())
	}
	fail, _ := script(t, "docker", "echo down >&2; exit 1\n")
	if _, err := (&Docker{Bin: fail, Engine: "docker"}).MemoryUsage(context.Background(), []string{"a"}); err == nil {
		t.Error("a failing stats was not reported")
	}
}

func TestWaitReadyGivesUpWhenCancelled(t *testing.T) {
	t.Parallel()
	bin, _ := script(t, "docker", "exit 1\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := (&Docker{Bin: bin, Engine: "docker"}).waitReady(ctx, "/wt")
	if err == nil {
		t.Error("a cancelled wait succeeded")
	}
	// A ready machine needs no wait.
	ready, _ := script(t, "docker", "exit 0\n")
	if err := (&Docker{Bin: ready, Engine: "docker"}).waitReady(context.Background(), "/wt"); err != nil {
		t.Errorf("ready: %v", err)
	}
}

func TestImageContextAndBuildArgs(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "ctx", "deeper")
	if err := WriteContext(dir); err != nil {
		t.Fatal(err)
	}
	files := buildContext()
	if len(files) == 0 {
		t.Fatal("empty build context")
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != string(want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if BuildArgs()["PLAYWRIGHT_MCP"] != playwrightMCP() {
		t.Errorf("args = %v", BuildArgs())
	}
	// Under a file there is no directory to make.
	file := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(file, nil, 0o644)
	if err := WriteContext(filepath.Join(file, "x")); err == nil {
		t.Error("WriteContext under a file succeeded")
	}
}

func TestTargets(t *testing.T) {
	// Not parallel: environment.
	home := t.TempDir()
	t.Setenv("PATH", t.TempDir()) // no claude or codex command
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	if got := Targets(home); len(got) != 0 {
		t.Errorf("targets with nothing installed = %v", got)
	}
	_ = os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{}"), 0o600)
	_ = os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	got := Targets(home)
	if len(got) != 2 || got[0] != (Target{"claude", filepath.Join(home, ".claude.json")}) ||
		got[1] != (Target{"codex", filepath.Join(home, ".codex", "config.toml")}) {
		t.Errorf("targets = %v", got)
	}
	// The environment moves both.
	cc, ch := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(cc, ".claude.json"), []byte("{}"), 0o600)
	t.Setenv("CLAUDE_CONFIG_DIR", cc)
	t.Setenv("CODEX_HOME", ch)
	got = Targets(home)
	if len(got) != 2 || got[0].Path != filepath.Join(cc, ".claude.json") || got[1].Path != filepath.Join(ch, "config.toml") {
		t.Errorf("targets = %v", got)
	}
	// A command on PATH is enough, with no configuration yet.
	bin := t.TempDir()
	_ = os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "absent"))
	got = Targets(home)
	if len(got) != 1 || got[0].Tool != "codex" {
		t.Errorf("targets = %v", got)
	}
}

func TestWriteFileKeepsTheModeAndLeavesNoTemp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg")
	if err := writeFile(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("new file mode = %v", fi.Mode().Perm())
	}
	_ = os.Chmod(path, 0o640)
	if err := writeFile(path, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "two" {
		t.Errorf("content = %s", b)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("leftovers: %v", ents)
	}
	if err := writeFile(filepath.Join(dir, "missing", "f"), nil); err == nil {
		t.Error("writing into a missing directory succeeded")
	}
}
