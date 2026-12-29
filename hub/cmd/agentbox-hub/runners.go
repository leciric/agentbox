package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/spf13/pflag"

	"agentbox/hub/internal/hub"
	"agentbox/hub/internal/runners"
	"agentbox/hubapi"
)

// runnerImage is where the runner image is published, with the hub's own
// version for a tag (.github/workflows/pool-images.yml).
const runnerImage = "ghcr.io/leciric/agentbox-runner"

// runnersLabel is the runner secret the hub makes for its own runners: a new
// one each time it starts, in its memory only.
const runnersLabel = "this hub's machine (--runners)"

// runnerFlags are --runners and the flags about it.
type runnerFlags struct {
	max                                                int
	memory, data, encryption, image, hubURL, pool, key string
}

func (f *runnerFlags) add(fs *pflag.FlagSet) {
	fs.IntVar(&f.max, "runners", 0, "run the agent pool's runners on this machine with its Docker, this many at once at most: no Kubernetes needed. Each is a privileged container, so whoever places agents here is trusted with the machine (default: $AGENTBOX_HUB_RUNNERS; none: something else, like KEDA, starts runners)")
	fs.StringVar(&f.data, "runner-data", "", "with --runners, the directory agents' files go in, on a disk with room for them (default: $AGENTBOX_HUB_RUNNER_DATA)")
	fs.StringVar(&f.memory, "runner-memory", "4g", "with --runners, the memory each runner has, without swap (default: $AGENTBOX_HUB_RUNNER_MEMORY, or 4g)")
	fs.StringVar(&f.encryption, "runner-disk-encryption", runners.EncryptionRequired, "with --runners, required: agents' files are encrypted on disk, each agent's with a key of its own that is only in memory, and no runner starts on a machine that can't; or off (default: $AGENTBOX_HUB_RUNNER_DISK_ENCRYPTION, or required)")
	fs.StringVar(&f.image, "runner-image", "", "with --runners, the runner image (default: $AGENTBOX_HUB_RUNNER_IMAGE, or "+runnerImage+" of the hub's own version)")
	fs.StringVar(&f.hubURL, "runner-hub-url", "", "with --runners, where the runners' containers reach the hub (default: $AGENTBOX_HUB_RUNNER_HUB_URL, or --url)")
	fs.StringVar(&f.pool, "runner-pool", "", "with --runners, which of --pools they serve (default: $AGENTBOX_HUB_RUNNER_POOL, or the default pool)")
	fs.StringVar(&f.key, "runner-key-file", "", "with --runners, a file with the pool's runner key (agentbox pool key new), for a pool encrypted from end to end, past the hub (default: $AGENTBOX_HUB_RUNNER_KEY_FILE; none: not encrypted)")
}

// fromEnv takes from the environment what no flag said.
func (f *runnerFlags) fromEnv(changed func(flag string) bool) error {
	for _, v := range []struct {
		flag, env string
		to        *string
	}{
		{"runner-data", "AGENTBOX_HUB_RUNNER_DATA", &f.data},
		{"runner-memory", "AGENTBOX_HUB_RUNNER_MEMORY", &f.memory},
		{"runner-disk-encryption", "AGENTBOX_HUB_RUNNER_DISK_ENCRYPTION", &f.encryption},
		{"runner-image", "AGENTBOX_HUB_RUNNER_IMAGE", &f.image},
		{"runner-hub-url", "AGENTBOX_HUB_RUNNER_HUB_URL", &f.hubURL},
		{"runner-pool", "AGENTBOX_HUB_RUNNER_POOL", &f.pool},
		{"runner-key-file", "AGENTBOX_HUB_RUNNER_KEY_FILE", &f.key},
	} {
		if s := os.Getenv(v.env); s != "" && !changed(v.flag) {
			*v.to = s
		}
	}
	if s := os.Getenv("AGENTBOX_HUB_RUNNERS"); s != "" && !changed("runners") {
		n, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("$AGENTBOX_HUB_RUNNERS is %q: the most runners at once, a number", s)
		}
		f.max = n
	}
	if f.max < 0 {
		return errors.New("--runners is the most runners at once: 0 for none here")
	}
	return nil
}

// check is what is wrong with the flags, for a hub reached at publicURL.
func (f *runnerFlags) check(publicURL string) error {
	if f.data == "" {
		return errors.New("--runners needs --runner-data: a directory for agents' files, on a disk with room for them")
	}
	if f.image == "" && !published(version) {
		return fmt.Errorf("this hub is a build of its own (%s), with no runner image published for it: name one with --runner-image", version)
	}
	reach := cmp.Or(f.hubURL, publicURL)
	if reach == "" {
		return errors.New("--runners needs the hub's address as its containers reach it: --url, or --runner-hub-url")
	}
	u, err := url.Parse(reach)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("the runners can't reach the hub at %q: it takes an address like https://hub.example.com", reach)
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback()) {
		return fmt.Errorf("the runners can't reach the hub at %s: in a container that is the container itself. Give the hub's own address with --runner-hub-url", reach)
	}
	return nil
}

func published(version string) bool {
	return version != "" && version[0] >= '0' && version[0] <= '9' && !strings.HasSuffix(version, "-dev")
}

// config is how the runners run, but for the hub they serve.
func (f *runnerFlags) config(publicURL string) runners.Config {
	return runners.Config{
		Max: f.max, Memory: f.memory, Data: f.data, Encryption: f.encryption, Pool: f.pool, KeyFile: f.key,
		Image:  cmp.Or(f.image, runnerImage+":"+version),
		HubURL: strings.TrimRight(cmp.Or(f.hubURL, publicURL), "/"),
	}
}

// runners are the hub's own, or nil without --runners.
func (f *runnerFlags) runners(ctx context.Context, s *hub.Server, replicas bool) (*runners.Runners, error) {
	// The secret of the hub's last run, which nothing knows any more. An
	// agent claimed with it goes on.
	if !replicas {
		tokens, err := s.Store.PoolTokens(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range tokens {
			if t.Kind == hubapi.PoolTokenRunner && t.Label == runnersLabel && t.CreatedBy == "" {
				if err := s.Store.DeletePoolToken(ctx, t.ID); err != nil {
					return nil, err
				}
			}
		}
	}
	if f.max == 0 {
		return nil, nil
	}
	if runtime.GOOS != "linux" {
		return nil, errors.New("--runners needs a Linux machine")
	}
	if replicas {
		return nil, errors.New("--runners is for a hub that is the only one: not one of several replicas (--internal-listen)")
	}
	if err := f.check(s.URL); err != nil {
		return nil, err
	}
	if _, err := s.PoolPending(ctx, f.pool); err != nil {
		return nil, fmt.Errorf("--runner-pool: %w", err)
	}
	if f.key != "" {
		s.EncryptPool(f.pool)
	}
	c := f.config(s.URL)
	var err error
	if _, c.Secret, err = hub.NewPoolToken(ctx, s.Store, hubapi.PoolTokenRunner, runnersLabel, ""); err != nil {
		return nil, err
	}
	// A tmpfs on every Linux, which Docker can mount from too.
	if c.SecretDir, err = os.MkdirTemp("/dev/shm", "agentbox-hub-"); err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { _ = os.RemoveAll(c.SecretDir) })
	c.Log = s.Log
	c.Pending = func(ctx context.Context) (int, error) { return s.PoolPending(ctx, f.pool) }
	c.Claimed = s.Store.RunnersClaimed
	c.FailQueued = func(ctx context.Context, why string) error { return s.FailQueued(ctx, f.pool, why) }
	r, err := runners.New(c)
	if err != nil {
		return nil, err
	}
	s.PoolRefuses = func(pool string) string {
		if !s.SamePool(pool, f.pool) {
			return ""
		}
		return r.Refused()
	}
	return r, nil
}
