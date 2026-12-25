package runners

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDocker is a machine's Docker as far as Runners uses it.
type fakeDocker struct {
	mu         sync.Mutex
	images     map[string]string // image -> its label's base ID
	containers map[string]string // name -> state
	dirs       map[string]bool   // the data directory's
	calls      []string
	cantEnc    string // why runner-disk check fails
	disk       string // what the data directory is on; "" when it isn't there
	failRun    error
}

func (f *fakeDocker) do(_ context.Context, stdin string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(args, " ")
	f.calls = append(f.calls, line+stdin)
	last := args[len(args)-1]
	switch {
	case args[0] == "image":
		if id, ok := f.images[last]; ok {
			return id, nil
		}
		return "", errors.New("no such image")
	case args[0] == "pull":
		f.images[last] = "sha256:new"
	case args[0] == "build":
		f.images[args[slices.Index(args, "-t")+1]] = "sha256:new"
	case args[0] == "images":
		var out []string
		for i := range f.images {
			if strings.HasPrefix(i, prepared+":") {
				out = append(out, i)
			}
		}
		return strings.Join(out, "\n"), nil
	case args[0] == "rmi":
		delete(f.images, last)
	case args[0] == "ps":
		var out strings.Builder
		for n, s := range f.containers {
			_, _ = fmt.Fprintf(&out, `{"Names":%q,"State":%q,"Status":"Exited (0) 1 second ago"}`+"\n", n, s)
		}
		return out.String(), nil
	case args[0] == "rm":
		delete(f.containers, last)
	case args[0] == "run" && args[1] == "-d":
		name := args[slices.Index(args, "--name")+1]
		if !f.dirs[name] {
			return "", fmt.Errorf("%s has no directory to start with", name)
		}
		if f.failRun != nil {
			f.containers[name] = "created"
			return "", f.failRun
		}
		f.containers[name] = "running"
	case slices.Contains(args, "runner-disk"):
		sub := args[slices.Index(args, "runner-disk")+1:]
		if f.disk == "" {
			return "", &commandError{"run", errors.New("exit status 125"), "invalid mount config for type \"bind\": bind source path does not exist: /data/ab"}
		}
		switch sub[0] {
		case "check":
			if f.cantEnc != "" && slices.Contains(sub, "required") {
				return "", errors.New(f.cantEnc)
			}
			if name := sub[slices.Index(sub, "--make")+1]; name != "" {
				f.dirs[name] = true
			}
			return "fscrypt " + f.disk + "\n", nil
		case "list":
			var out []string
			for d := range f.dirs {
				out = append(out, d)
			}
			return strings.Join(out, "\n"), nil
		case "remove":
			for _, n := range sub[2:] {
				if _, there := f.containers[n]; there {
					return "", fmt.Errorf("%s was removed with its container there", n)
				}
				delete(f.dirs, n)
			}
		}
	}
	return "", nil
}

func (f *fakeDocker) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for n := range f.containers {
		out = append(out, n)
	}
	return out
}

type fixture struct {
	*Runners
	docker  *fakeDocker
	log     *bytes.Buffer
	pending int
	claimed map[string]bool
	failed  []string
}

func newFixture(t *testing.T, limit int) *fixture {
	t.Helper()
	f := &fixture{docker: &fakeDocker{images: map[string]string{}, containers: map[string]string{}, dirs: map[string]bool{}, disk: "vdb"}, log: &bytes.Buffer{}, claimed: map[string]bool{}}
	r, err := New(Config{
		Max: limit, Memory: "2g", Data: "/data/ab", Encryption: EncryptionRequired, Image: "reg/runner:1.2.3", HubURL: "http://hub",
		Secret: "abx_q_topsecret", SecretDir: t.TempDir(), Log: f.log, Docker: f.docker.do,
		Pending:    func(context.Context) (int, error) { return f.pending, nil },
		Claimed:    func(_ context.Context, names []string) (map[string]bool, error) { return f.claimed, nil },
		FailQueued: func(_ context.Context, why string) error { f.failed = append(f.failed, why); f.pending = 0; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	f.Runners = r
	return f
}

func (f *fixture) look(t *testing.T) {
	t.Helper()
	if err := f.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.reaps.Wait()
}

// One runner for each queued agent, counting those that haven't claimed yet,
// up to the most at once.
func TestStartsWhatIsQueued(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 3)
	f.pending = 2
	f.look(t)
	f.look(t) // the same two are still queued: their runners are on their way
	names := f.docker.names()
	if len(names) != 2 {
		t.Fatalf("%d runners for 2 queued agents", len(names))
	}
	f.claimed[names[0]] = true
	f.look(t) // two queued again, one runner about to claim
	if n := len(f.docker.names()); n != 3 {
		t.Fatalf("%d runners, want 3", n)
	}
	f.pending = 10
	f.look(t)
	if n := len(f.docker.names()); n != 3 {
		t.Fatalf("%d runners, over the most at once, 3", n)
	}
}

// A runner whose agent ended still counts as one that claimed while it goes.
func TestClaimedStaysClaimed(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 5)
	f.pending = 1
	f.look(t)
	f.claimed[f.docker.names()[0]] = true
	f.pending = 0
	f.look(t)
	clear(f.claimed)
	f.pending = 1
	f.look(t)
	if n := len(f.docker.names()); n != 2 {
		t.Fatalf("%d runners, want a second for the agent now queued", n)
	}
}

// A runner's files go after its container, never before; what a machine that
// went down left goes when the hub starts, and nothing else there does.
func TestCleansUp(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 2)
	f.pending = 1
	f.look(t)
	name := f.docker.names()[0]
	f.docker.containers[name] = "exited"
	f.pending = 0
	f.look(t)
	if len(f.docker.names()) != 0 || f.docker.dirs[name] {
		t.Fatalf("left behind: %v, %v\n%s", f.docker.names(), f.docker.dirs, f.log)
	}
	if _, err := os.Stat(filepath.Join(f.cfg.SecretDir, name)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its secret's directory: %v", err)
	}

	f.docker.dirs = map[string]bool{namePrefix + "old": true, namePrefix + "live": true, "photos": true}
	f.docker.containers[namePrefix+"live"] = "running"
	if err := f.prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.reaps.Wait()
	if f.docker.dirs[namePrefix+"old"] || !f.docker.dirs[namePrefix+"live"] || !f.docker.dirs["photos"] {
		t.Fatalf("swept to %v", f.docker.dirs)
	}
}

// A machine that can't encrypt runs nothing and says why; with encryption
// off it isn't asked.
func TestRefusesToRunUnencrypted(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 2)
	f.docker.cantEnc = "this machine can't encrypt agents' files"
	f.pending = 1
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	for end := time.Now().Add(5 * time.Second); f.Refused() == "" && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if f.Refused() != f.docker.cantEnc || len(f.docker.names()) != 0 {
		t.Fatalf("refused %q, with %v running", f.Refused(), f.docker.names())
	}
	if len(f.failed) == 0 || f.failed[0] != f.docker.cantEnc {
		t.Errorf("what was queued ended with %q", f.failed)
	}
	f.cfg.Encryption = EncryptionOff
	if err := f.prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.log.String(), "NOT encrypted") {
		t.Errorf("it doesn't say that files aren't encrypted:\n%s", f.log)
	}
}

// The disk is looked at again before each runner: gone, another one, or one
// that can't encrypt any more, it starts none and tells the queued agents, and
// goes on once the disk is right.
func TestChecksTheDiskBeforeEachRunner(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		breaks func(*fakeDocker)
		why    string
	}{
		"unmounted":     {func(d *fakeDocker) { d.disk = "" }, "isn't there"},
		"another disk":  {func(d *fakeDocker) { d.disk = "vda" }, "isn't on the disk it was on"},
		"can't encrypt": {func(d *fakeDocker) { d.cantEnc = "this machine can't encrypt" }, "can't encrypt"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, 3)
			ctx := context.Background()
			if err := f.prepare(ctx); err != nil {
				t.Fatal(err)
			}
			f.pending = 1
			f.look(t)
			f.claimed[f.docker.names()[0]] = true

			c.breaks(f.docker)
			f.pending = 1
			if err := f.tick(ctx); err == nil || !strings.Contains(err.Error(), c.why) {
				t.Fatalf("err = %v, want %q", err, c.why)
			}
			if n := len(f.docker.names()); n != 1 || len(f.docker.dirs) != 1 {
				t.Fatalf("%d runners, %v; want the one from before alone", n, f.docker.dirs)
			}
			if len(f.failed) != 1 || !strings.Contains(f.failed[0], c.why) || !strings.Contains(f.Refused(), c.why) {
				t.Fatalf("queued agents were told %q, new ones %q", f.failed, f.Refused())
			}

			f.docker.disk, f.docker.cantEnc = "vdb", ""
			f.after = time.Time{}
			f.look(t)
			if f.Refused() != "" {
				t.Fatalf("still refuses: %s", f.Refused())
			}
			f.pending = 1
			f.look(t)
			if n := len(f.docker.names()); n != 2 {
				t.Fatalf("%d runners once the disk is back, want 2", n)
			}
		})
	}
}

// A disk that is mounted a little after the hub starts costs no agent, queued
// or new; one that doesn't come is told.
func TestWaitsForALateDisk(t *testing.T) {
	t.Parallel()
	for name, late := range map[string]bool{"within the grace": true, "past it": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, 1)
			f.docker.disk = ""
			if !late {
				f.grace = 0
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); f.Run(ctx) }()
			looked := func() bool {
				f.docker.mu.Lock()
				defer f.docker.mu.Unlock()
				return slices.ContainsFunc(f.docker.calls, func(c string) bool { return strings.Contains(c, "runner-disk check") })
			}
			for end := time.Now().Add(5 * time.Second); !looked() && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond) // what it makes of it
			refused := f.Refused()
			cancel()
			<-done
			if late && (refused != "" || len(f.failed) != 0) {
				t.Errorf("refused %q and ended the queue with %q", refused, f.failed)
			}
			if !late && (!strings.Contains(refused, "isn't there") || len(f.failed) != 1) {
				t.Errorf("refused %q and ended the queue with %q; want the reason", refused, f.failed)
			}
		})
	}
}

// The tools are installed in an image once for each version of the base, and
// earlier versions' images go.
func TestPreparesOneImage(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 1)
	ctx := context.Background()
	f.docker.images[prepared+":1.2.2"] = "sha256:old"
	builds := func() (n int) {
		for _, c := range f.docker.calls {
			if strings.HasPrefix(c, "build ") {
				n++
			}
		}
		return n
	}
	for range 2 {
		if err := f.prepare(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if builds() != 1 || f.image != prepared+":1.2.3" {
		t.Fatalf("%d builds of %s", builds(), f.image)
	}
	if _, there := f.docker.images[prepared+":1.2.2"]; there {
		t.Error("the earlier version's image is still there")
	}
	f.docker.images[f.cfg.Image] = "sha256:moved" // the same tag, another image
	if err := f.prepare(ctx); err != nil || builds() != 2 {
		t.Fatalf("%d builds after the base moved, %v", builds(), err)
	}
}

// No runner may swap, and its secret never reaches Docker's configuration.
func TestRunArgs(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 1)
	f.pending = 1
	f.look(t)
	all := strings.Join(f.docker.calls, "\n")
	for _, want := range []string{"--memory 2g --memory-swap 2g", "--ulimit core=0", "AGENTBOX_RUNNER_DISK_ENCRYPTION=required", ",dst=/agentbox/disk"} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in %s", want, all)
		}
	}
	if strings.Contains(all, f.cfg.Secret) {
		t.Error("the runner secret is in a docker command")
	}
	b, err := os.ReadFile(filepath.Join(f.cfg.SecretDir, f.docker.names()[0], "secret"))
	if err != nil || string(b) != f.cfg.Secret {
		t.Errorf("the secret's file: %q, %v", b, err)
	}
}

// A runner that won't start leaves nothing, and isn't tried again at once.
func TestBacksOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t, 3)
	f.pending = 3
	f.docker.failRun = errors.New("no")
	if err := f.tick(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if err := f.tick(context.Background()); err != nil {
		t.Fatalf("tried again at once: %v", err)
	}
	if len(f.docker.names()) != 0 || len(f.docker.dirs) != 0 {
		t.Errorf("left behind: %v, %v", f.docker.names(), f.docker.dirs)
	}
}

func TestNewChecks(t *testing.T) {
	t.Parallel()
	good := Config{Max: 1, Memory: "1g", Data: "/data", Encryption: EncryptionRequired, HubURL: "http://hub"}
	if _, err := New(good); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]func(*Config){
		"a relative directory": func(c *Config) { c.Data = "data" },
		"the root":             func(c *Config) { c.Data = "/x/.." },
		"another mode":         func(c *Config) { c.Encryption = "try" },
		"no memory":            func(c *Config) { c.Memory = "" },
	} {
		c := good
		bad(&c)
		if _, err := New(c); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestTagOf(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"ghcr.io/x/runner:0.21.0": "0.21.0", "localhost:5000/runner": "latest", "r@sha256:abc": "abc", "localhost:5000/r:1": "1",
	} {
		if got := tagOf(in); got != want {
			t.Errorf("tagOf(%s) = %s, want %s", in, got, want)
		}
	}
}
