// Package runners runs the agent pool's runners on the hub's own machine, with
// its Docker: what KEDA does on a Kubernetes cluster (packaging/helm). Every
// couple of seconds it starts one privileged container for each queued agent
// that no runner is about to claim, up to a number of them, and once a
// container is gone it deletes what was on the disk of it.
//
// It never touches the data directory itself, whose files belong to root and
// to the agents' users: the runner image's `agentbox runner-disk` does, in
// containers. So the hub needs only to be let use Docker (which is as good as
// root, as a runner's privileged container is).
//
// Containers outlive the hub: a hub that starts again finds its own by their
// label and carries on, and an agent at work doesn't notice.
package runners

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
)

// Encryption of agents' files on the machine's disk.
const (
	EncryptionRequired = "required"
	EncryptionOff      = "off"
)

const (
	// labelData marks the containers of the hub whose data directory it
	// names: another hub's on the same machine are left alone.
	labelData = "agentbox.hub.runners"
	// labelBase marks a prepared image, with the image it was made from, and
	// labelBaseID that one's ID, which tells a tag that moved.
	labelBase   = "agentbox.hub.base"
	labelBaseID = "agentbox.hub.base-id"
	// prepared is the repository of prepared images. No registry has it.
	prepared = "agentbox-hub-runner"

	mounted   = "/agentbox/runners" // the data directory, in runner-disk's containers
	secretDir = "/run/agentbox/start"
	// stopTimeout is how long a runner told to stop has to push its work.
	stopTimeout = 120
	// recheckEvery is how often a disk that failed its check is looked at
	// again, and startGrace how long a machine may take to be ready after the
	// hub started before agents are told that it isn't.
	recheckEvery = 15 * time.Second
	startGrace   = time.Minute
)

// Config is how the hub runs runners on its machine.
type Config struct {
	Max    int    // the most at once
	Memory string // each one's, as Docker takes it: 4g
	Data   string // the directory agents' files go in, one directory a runner
	// Encryption is EncryptionRequired or EncryptionOff.
	Encryption string
	Image      string // the runner image: published by the hub's own version
	HubURL     string // where containers reach the hub
	Pool       string // the hub's pool they serve; "" is its default
	Secret     string // the runner secret they claim with
	// KeyFile holds the pool's runner key, for a pool encrypted from end to
	// end; "" for one that isn't. Each runner gets an identity made from it.
	KeyFile string
	// SecretDir is a directory in memory for the secret on its way to a
	// container: Docker would keep an environment variable on its disk.
	SecretDir string
	Log       io.Writer

	// Pending counts the queued agents of the pool.
	Pending func(ctx context.Context) (int, error)
	// Claimed answers which of the runners named have ever claimed one.
	Claimed func(ctx context.Context, names []string) (map[string]bool, error)
	// FailQueued ends the agents queued in the pool with a reason, when their
	// files can't be kept on the machine's disk as they should.
	FailQueued func(ctx context.Context, why string) error

	Every  time.Duration // 2 seconds when zero
	Docker Docker        // the docker command when nil
}

// Runners is the machine's runners.
type Runners struct {
	cfg   Config
	grace time.Duration // startGrace
	image string        // the prepared one
	disk  string        // the filesystem Data was on at the first check

	mu      sync.Mutex
	refused string // why no runner can start here; "" when they can

	claimed map[string]bool // runners seen to have claimed: they stay so
	reaping map[string]bool // under mu
	reaps   sync.WaitGroup
	// failures counts the runners in a row that failed before claiming, and
	// after is when the next may start.
	failures int
	after    time.Time
}

// New checks cfg.
func New(cfg Config) (*Runners, error) {
	switch {
	case cfg.Max <= 0:
		return nil, errors.New("say how many runners at most")
	case cfg.Memory == "":
		return nil, errors.New("say how much memory each runner has")
	case !filepath.IsAbs(cfg.Data) || filepath.Clean(cfg.Data) == "/" || strings.ContainsAny(cfg.Data, ":,"):
		return nil, fmt.Errorf("the runners' data directory is %q: a full path of its own, like /data/agentbox-runners, with no : or , in it", cfg.Data)
	case cfg.Encryption != EncryptionRequired && cfg.Encryption != EncryptionOff:
		return nil, fmt.Errorf("the runners' disk encryption is %q: %s or %s", cfg.Encryption, EncryptionRequired, EncryptionOff)
	case cfg.KeyFile != "" && (!filepath.IsAbs(cfg.KeyFile) || strings.ContainsAny(cfg.KeyFile, ":,")):
		return nil, fmt.Errorf("the runner key's file is %q: a full path, with no : or , in it", cfg.KeyFile)
	case cfg.HubURL == "":
		return nil, errors.New("say where the runners reach the hub")
	}
	cfg.Data = filepath.Clean(cfg.Data)
	cfg.Every = cmp.Or(cfg.Every, 2*time.Second)
	if cfg.Docker == nil {
		cfg.Docker = dockerCommand
	}
	return &Runners{cfg: cfg, grace: startGrace, claimed: map[string]bool{}, reaping: map[string]bool{}}, nil
}

func (r *Runners) logf(format string, args ...any) {
	if r.cfg.Log != nil {
		_, _ = fmt.Fprintf(r.cfg.Log, "runners: "+format+"\n", args...)
	}
}

// Refused is why this machine can start no runner, for the agents that ask
// for one, or "": it can, or it isn't known yet.
func (r *Runners) Refused() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.refused
}

// refuse has agents that ask for a runner told err, and with queued ends those
// that wait for one with it: they would wait for ever.
func (r *Runners) refuse(ctx context.Context, err error, queued bool) {
	r.mu.Lock()
	r.refused = err.Error()
	r.mu.Unlock()
	if queued {
		if err := r.cfg.FailQueued(ctx, err.Error()); err != nil {
			r.logf("ending what is queued: %v", err)
		}
	}
}

func (r *Runners) accept() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refused = ""
}

// Run starts and cleans up after runners until ctx ends. Those running go on.
func (r *Runners) Run(ctx context.Context) {
	defer r.reaps.Wait()
	started := time.Now()
	for wait := 5 * time.Second; ; wait = min(2*wait, time.Minute) {
		err := r.prepare(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			break
		}
		r.logf("starting none on this machine: %v (trying again in %s)", err, wait)
		// Docker may still be starting, and a disk be mounted a little later
		// than the hub starts: agents wait that long. A disk that is there
		// and can't encrypt won't change.
		var bad diskError
		isDisk := errors.As(err, &bad)
		if (isDisk && !bad.missing) || time.Since(started) > r.grace {
			r.refuse(ctx, err, isDisk)
		}
		if !sleep(ctx, wait) {
			return
		}
	}
	r.accept()
	r.logf("ready: up to %d at once, %s of memory each, in %s", r.cfg.Max, r.cfg.Memory, r.cfg.Data)
	last := ""
	for {
		err := r.tick(ctx)
		if ctx.Err() != nil {
			return
		}
		if msg := fmt.Sprint(err); err != nil && msg != last {
			r.logf("%v", err)
			last = msg
		} else if err == nil {
			last = ""
		}
		if !sleep(ctx, r.cfg.Every) {
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// prepare gets the image ready, checks that the machine can do what is asked
// of it, and deletes what runners that are gone left behind.
func (r *Runners) prepare(ctx context.Context) error {
	if _, err := r.docker(ctx, "", "version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("this machine's Docker doesn't answer: %w", err)
	}
	if err := r.prepareImage(ctx); err != nil {
		return err
	}
	how, err := r.checkDisk(ctx, "")
	if err != nil {
		return err
	}
	if r.cfg.Encryption == EncryptionRequired {
		r.logf("agents' files are encrypted on disk with %s, each agent's with a key of its own", how)
	} else {
		r.logf("agents' files are NOT encrypted on disk: encryption is off")
	}
	return r.sweep(ctx)
}

// diskError is why the data directory can't hold agents' files as it should:
// it isn't there (missing), it is on another disk, or can't be encrypted.
type diskError struct {
	error
	missing bool
}

// checkDisk makes sure that the data directory is there, on the disk it was
// on, and that files on it can be encrypted if they are to be, answering how.
// It is for each runner, name, whose directory it makes then: a disk can be
// unmounted while the hub runs. It fails with a diskError, or because Docker
// did.
func (r *Runners) checkDisk(ctx context.Context, name string) (how string, err error) {
	out, err := r.runnerDisk(ctx, "check", "--encryption", r.cfg.Encryption, "--make", name, mounted)
	if err != nil {
		var ce *commandError
		if !errors.As(err, &ce) {
			if strings.Contains(err.Error(), "tune2fs") {
				err = fmt.Errorf("%w. If the disk can't be unmounted, install the hub again with --disk-image", err)
			}
			return "", diskError{error: err}
		}
		if strings.Contains(ce.said, "bind source path does not exist") {
			return "", diskError{fmt.Errorf("the runners' data directory, %s, isn't there: mount its disk, or make it", r.cfg.Data), true}
		}
		return "", err
	}
	how, disk, ok := strings.Cut(strings.TrimSpace(out), " ")
	if !ok {
		return "", fmt.Errorf("the disk check answered %q", out)
	}
	if r.disk == "" {
		r.disk = disk
	}
	if disk != r.disk {
		if name != "" {
			_, _ = r.runnerDisk(ctx, "remove", mounted, name)
		}
		return "", diskError{error: fmt.Errorf("the runners' data directory, %s, isn't on the disk it was on when the hub started: mount that again, or restart the hub if the disk was changed", r.cfg.Data)}
	}
	return how, nil
}

// prepareImage makes this machine's own image of the runner image, once: with
// the AI tools installed, which the published one may not carry and would
// install again for every agent. Not to be pushed anywhere, for the same
// reason. The hub's version is in both names, so a hub that was updated makes
// a new one, and the old goes once no runner uses it.
func (r *Runners) prepareImage(ctx context.Context) error {
	base := r.cfg.Image
	r.image = prepared + ":" + tagOf(base)
	inspect := func(image, format string) string {
		out, err := r.docker(ctx, "", "image", "inspect", "--format", format, image)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}
	have := inspect(r.image, fmt.Sprintf(`{{index .Config.Labels %q}}`, labelBaseID))
	id := inspect(base, "{{.Id}}")
	if have == "" || (id != "" && have != id) {
		if id == "" {
			r.logf("getting %s", base)
			if _, err := r.docker(ctx, "", "pull", "-q", base); err != nil {
				return fmt.Errorf("getting the runner image: %w", err)
			}
			id = inspect(base, "{{.Id}}")
		}
		r.logf("installing the AI tools in an image of this machine's own, %s, once", r.image)
		dockerfile := "FROM " + base + "\n" +
			"RUN [\"/usr/local/bin/agentbox-runner-entrypoint\", \"--bake-tools\"]\n" +
			"ENV AGENTBOX_RUNNER_PREPARE=\n"
		if _, err := r.docker(ctx, dockerfile, "build", "-q", "-t", r.image,
			"--label", labelBase+"="+base, "--label", labelBaseID+"="+id, "-"); err != nil {
			return fmt.Errorf("installing the AI tools in the runner image: %w", err)
		}
	}
	// Earlier versions', and the images they were made from. Docker refuses
	// to remove one that a container still uses: a later start does.
	out, err := r.docker(ctx, "", "images", "--filter", "label="+labelBase, "--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return err
	}
	for _, image := range strings.Fields(out) {
		if image == r.image || !strings.HasPrefix(image, prepared+":") {
			continue
		}
		from := inspect(image, fmt.Sprintf(`{{index .Config.Labels %q}}`, labelBase))
		if _, err := r.docker(ctx, "", "rmi", image); err == nil {
			r.logf("removed %s, an earlier version's", image)
			if from != "" && from != base {
				_, _ = r.docker(ctx, "", "rmi", from)
			}
		}
	}
	return nil
}

// tagOf is a tag for the prepared image of base: its own tag, or its digest.
func tagOf(base string) string {
	if _, digest, ok := strings.Cut(base, "@sha256:"); ok {
		return digest
	}
	if i := strings.LastIndex(base, ":"); i > strings.LastIndex(base, "/") {
		return base[i+1:]
	}
	return "latest"
}

// container is one of this hub's, as docker ps says it.
type container struct{ Names, State, Status string }

func (c container) gone() bool { return c.State == "exited" || c.State == "dead" }

func (r *Runners) containers(ctx context.Context) ([]container, error) {
	out, err := r.docker(ctx, "", "ps", "-a", "--no-trunc", "--filter", "label="+labelData+"="+r.cfg.Data, "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	var all []container
	for l := range strings.Lines(out) {
		if strings.TrimSpace(l) == "" {
			continue
		}
		var c container
		if err := json.Unmarshal([]byte(l), &c); err != nil {
			return nil, fmt.Errorf("what docker ps says: %w", err)
		}
		all = append(all, c)
	}
	return all, nil
}

// sweep deletes the files of runners whose containers are gone: the machine
// went down, or someone removed them. It runs before any runner starts.
func (r *Runners) sweep(ctx context.Context) error {
	all, err := r.containers(ctx)
	if err != nil {
		return err
	}
	has := map[string]bool{}
	for _, c := range all {
		if c.State == "created" { // the hub went away while starting it
			_, _ = r.docker(ctx, "", "rm", "-f", "-v", c.Names)
			continue
		}
		has[c.Names] = true
	}
	out, err := r.runnerDisk(ctx, "list", mounted)
	if err != nil {
		return err
	}
	var left []string
	for _, name := range strings.Fields(out) {
		// Only what New named: the directory may hold something else.
		if strings.HasPrefix(name, namePrefix) && !has[name] {
			left = append(left, name)
		}
	}
	if len(left) == 0 {
		return nil
	}
	r.logf("deleting the files of %d runners that are gone", len(left))
	r.reaps.Go(func() {
		if _, err := r.runnerDisk(context.WithoutCancel(ctx), append([]string{"remove", mounted}, left...)...); err != nil {
			r.logf("deleting the files of runners that are gone: %v", err)
		}
	})
	return nil
}

// tick looks once at what is queued and what runs, and does what it takes.
func (r *Runners) tick(ctx context.Context) error {
	all, err := r.containers(ctx)
	if err != nil {
		return err
	}
	var live []string
	for _, c := range all {
		if c.gone() {
			r.reap(ctx, c)
		} else {
			live = append(live, c.Names)
		}
	}
	// Before the queue is counted: one claimed in between is then counted as
	// starting for a moment, and starts no runner too many.
	if err := r.updateClaimed(ctx, live); err != nil {
		return err
	}
	pending, err := r.cfg.Pending(ctx)
	if err != nil {
		return err
	}
	if r.Refused() != "" { // since a check before a runner failed
		if time.Now().Before(r.after) {
			return nil
		}
		r.after = time.Now().Add(recheckEvery)
		if _, err := r.checkDisk(ctx, ""); err != nil {
			return err
		}
		r.after = time.Time{}
		r.accept()
		r.logf("agents can start on this machine again")
	}
	starting := 0
	for _, name := range live {
		if !r.claimed[name] {
			starting++
		}
	}
	for range min(pending-starting, r.cfg.Max-len(live)) {
		if time.Now().Before(r.after) {
			return nil
		}
		if err := r.start(ctx); err != nil {
			var bad diskError
			if errors.As(err, &bad) {
				r.refuse(ctx, err, true)
				r.after = time.Now().Add(recheckEvery)
				return fmt.Errorf("starting none on this machine: %w", err)
			}
			if ctx.Err() == nil {
				r.backOff()
			}
			return fmt.Errorf("starting a runner: %w", err)
		}
	}
	return nil
}

// updateClaimed learns which live runners have claimed an agent. One that has
// stays so, also once its agent ended and while it pushes its work.
func (r *Runners) updateClaimed(ctx context.Context, live []string) error {
	var ask []string
	keep := make(map[string]bool, len(live))
	for _, name := range live {
		if r.claimed[name] {
			keep[name] = true
		} else {
			ask = append(ask, name)
		}
	}
	r.claimed = keep
	if len(ask) == 0 {
		return nil
	}
	got, err := r.cfg.Claimed(ctx, ask)
	if err != nil {
		return err
	}
	for name, ok := range got {
		if ok {
			r.claimed[name] = true
			r.failures, r.after = 0, time.Time{}
		}
	}
	return nil
}

// backOff waits longer after each runner in a row that failed to start.
func (r *Runners) backOff() {
	r.failures++
	r.after = time.Now().Add(min(time.Minute, time.Second<<min(r.failures, 6)))
}

const namePrefix = "agentbox-runner-"

func (r *Runners) start(ctx context.Context) error {
	name := namePrefix + strings.ToLower(rand.Text()[:10])
	dir := filepath.Join(r.cfg.SecretDir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	err := os.WriteFile(filepath.Join(dir, "secret"), []byte(r.cfg.Secret), 0o600)
	if err == nil {
		err = r.identity(ctx, dir)
	}
	if err == nil {
		_, err = r.checkDisk(ctx, name) // last: the disk is still there now
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	if _, err := r.docker(ctx, "", r.runArgs(name, dir)...); err != nil {
		// Docker may have made the container and failed to start it.
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_, _ = r.docker(c, "", "rm", "-f", "-v", name)
		_ = os.RemoveAll(dir)
		_, _ = r.runnerDisk(c, "remove", mounted, name)
		return err
	}
	r.logf("started %s", name)
	return nil
}

// identity makes one runner's identity from the pool's runner key, in a
// container of its own: an agent is root on its machine, and must not find
// the key there.
func (r *Runners) identity(ctx context.Context, dir string) error {
	if r.cfg.KeyFile == "" {
		return nil
	}
	id, err := r.docker(ctx, "", "run", "--rm", "--network", "none", "--log-driver", "none",
		"--mount", "type=bind,readonly,src="+r.cfg.KeyFile+",dst=/run/runner-key",
		"-e", "AGENTBOX_RUNNER_KEY_FILE=/run/runner-key",
		"--entrypoint", "agentbox", r.image, "runner", "identity")
	if err != nil {
		return fmt.Errorf("a runner's identity from %s: %w", r.cfg.KeyFile, err)
	}
	return os.WriteFile(filepath.Join(dir, "identity"), []byte(id), 0o600)
}

// runArgs is the docker command that runs the runner name.
func (r *Runners) runArgs(name, secrets string) []string {
	node, _ := os.Hostname()
	args := []string{
		"run", "-d", "--name", name, "--hostname", name,
		"--label", labelData + "=" + r.cfg.Data,
		"--stop-timeout", strconv.Itoa(stopTimeout),
		// For the agent's Docker, and to set the disk up.
		"--privileged",
		// The same for both: no swap, which is on the machine's disk.
		"--memory", r.cfg.Memory, "--memory-swap", r.cfg.Memory,
		// A core dump is an agent's memory: the machine's own handler
		// (systemd-coredump) would keep it on the system disk.
		"--ulimit", "core=0",
		"--log-opt", "max-size=5m", "--log-opt", "max-file=1",
		"--tmpfs", "/run/agentbox/secrets:mode=0700",
		"--tmpfs", "/dev/shm:mode=1777,exec",
		"-v", secrets + ":" + secretDir,
		// Not -v, which makes a directory that isn't there: checkDisk made
		// this one, on the right disk.
		"--mount", "type=bind,src=" + filepath.Join(r.cfg.Data, name) + ",dst=/agentbox/disk",
	}
	for _, e := range [][2]string{
		{"AGENTBOX_POOL_HUB", r.cfg.HubURL},
		{"AGENTBOX_RUNNER_SECRET_FILE", secretDir + "/secret"},
		{"AGENTBOX_RUNNER_NODE", node},
		{hubapi.PoolRunnerPoolEnv, r.cfg.Pool},
		{"AGENTBOX_RUNNER_DOCKER", "1"},
		{"AGENTBOX_RUNNER_DISK", "/agentbox/disk"},
		{"AGENTBOX_RUNNER_DISK_ENCRYPTION", r.cfg.Encryption},
	} {
		args = append(args, "-e", e[0]+"="+e[1])
	}
	if r.cfg.KeyFile != "" {
		args = append(args, "-e", "AGENTBOX_RUNNER_KEY_FILE="+secretDir+"/identity")
	}
	return append(args, r.image)
}

// reap removes a runner's container and then its files: with the container
// go the mounts on them, so nothing is deleted through one.
func (r *Runners) reap(ctx context.Context, c container) {
	r.mu.Lock()
	busy := r.reaping[c.Names]
	r.reaping[c.Names] = true
	r.mu.Unlock()
	if busy {
		return
	}
	if !strings.HasPrefix(c.Status, "Exited (0)") {
		out, _ := r.docker(ctx, "", "logs", "--tail", "15", c.Names)
		r.logf("%s ended badly, %s; the end of its log:\n%s", c.Names, c.Status, strings.TrimSpace(out))
		if !r.claimed[c.Names] {
			// It may have claimed since the last look, which was seconds ago.
			if got, err := r.cfg.Claimed(ctx, []string{c.Names}); err == nil && !got[c.Names] {
				r.backOff()
			}
		}
	}
	r.reaps.Go(func() {
		defer func() {
			r.mu.Lock()
			delete(r.reaping, c.Names)
			r.mu.Unlock()
		}()
		stopping := ctx
		ctx := context.WithoutCancel(ctx)
		if _, err := r.docker(ctx, "", "rm", "-v", c.Names); err != nil {
			r.logf("removing %s: %v", c.Names, err)
			sleep(stopping, time.Minute) // then the next look tries again
			return
		}
		_ = os.RemoveAll(filepath.Join(r.cfg.SecretDir, c.Names))
		if _, err := r.runnerDisk(ctx, "remove", mounted, c.Names); err != nil {
			r.logf("deleting the files of %s: %v", c.Names, err)
			return
		}
		r.logf("%s is gone, and its files", c.Names)
	})
}

// runnerDisk runs `agentbox runner-disk` on the data directory, in a container.
func (r *Runners) runnerDisk(ctx context.Context, args ...string) (string, error) {
	limit := cmp.Or(r.cfg.Memory, "1g")
	out, err := r.docker(ctx, "", append([]string{
		"run", "--rm", "--privileged", "--network", "none", "--log-driver", "none",
		// As the runners have it: the check looks at whether it could swap.
		"--memory", limit, "--memory-swap", limit,
		// Not -v, as for the runners.
		"--mount", "type=bind,src=" + r.cfg.Data + ",dst=" + mounted, "--entrypoint", "agentbox", r.image, "runner-disk",
	}, args...)...)
	// What it says itself is for people, not that it ran in Docker (whose own
	// failures end with 125 and up).
	var ce *commandError
	var exit *exec.ExitError
	if errors.As(err, &ce) && errors.As(err, &exit) && exit.ExitCode() == 1 && ce.said != "" {
		return out, errors.New(ce.said)
	}
	return out, err
}

func (r *Runners) docker(ctx context.Context, stdin string, args ...string) (string, error) {
	return r.cfg.Docker(ctx, stdin, args...)
}

// StopAll tells every runner of the data directory to push its work and stop,
// waits for them, and deletes their files: for a machine that stops having
// runners. It needs no more of the Config than its Data.
func StopAll(ctx context.Context, data string, log io.Writer) error {
	r := &Runners{cfg: Config{Data: filepath.Clean(data), Docker: dockerCommand, Log: log}, claimed: map[string]bool{}, reaping: map[string]bool{}}
	all, err := r.containers(ctx)
	if err != nil {
		return err
	}
	for _, c := range all {
		r.reaps.Go(func() {
			r.logf("stopping %s, once its work is pushed", c.Names)
			if out, err := r.docker(ctx, "", "inspect", "--format", "{{.Config.Image}}", c.Names); err == nil {
				image := strings.TrimSpace(out)
				_, serr := r.docker(ctx, "", "stop", c.Names)
				_, rerr := r.docker(ctx, "", "rm", "-v", c.Names)
				if err := errors.Join(serr, rerr); err != nil {
					r.logf("%s: %v", c.Names, err)
					return
				}
				one := &Runners{cfg: r.cfg, image: image}
				if _, err := one.runnerDisk(ctx, "remove", mounted, c.Names); err != nil {
					r.logf("deleting the files of %s: %v", c.Names, err)
				}
			}
		})
	}
	r.reaps.Wait()
	return ctx.Err()
}
