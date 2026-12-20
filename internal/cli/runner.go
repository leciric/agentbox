package cli

import (
	"agentbox/hubapi"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/runner"
	"agentbox/internal/runnerapi"
)

// RunnerSecretEnv is where a runner pod finds its pool's runner secret: an
// environment variable from a Kubernetes Secret, never a flag, which every
// process in the pod could read off its command line.
const RunnerSecretEnv = "AGENTBOX_RUNNER_SECRET"

// newRunnerCmd is agentbox runner, which a pool's pod runs.
func newRunnerCmd() *cobra.Command {
	cfg := runner.Config{Version: version}
	var prepare string
	cmd := &cobra.Command{
		Use:   "runner",
		Short: "Run one pool agent's machine: what a pool's runner pod runs",
		Long: `Claims one placement from the hub's pool, opens a tunnel back to the hub,
and serves the agent's machine over it: the daemon sends its credentials and
secrets (kept in memory, in ` + runnerapi.SecretsDir + `), it clones the
repository into ` + runnerapi.Workspace + ` and checks the agent's branch out,
and the daemon runs the agent through it.

Its work in progress is pushed every few minutes and when it ends, to
` + runnerapi.WIPRef("<branch>") + `, never to the branch itself. It ends when the
daemon releases it, when its placement ends, after --idle with nothing to do,
or on SIGTERM, pushing first each time.

The pool's runner secret comes from $` + RunnerSecretEnv + `.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg.Secret = os.Getenv(RunnerSecretEnv)
			// Nothing the runner starts may see it.
			_ = os.Unsetenv(RunnerSecretEnv)
			if cfg.Hub == "" {
				return errors.New("say which hub with --hub, or $AGENTBOX_POOL_HUB")
			}
			if cfg.Secret == "" {
				return fmt.Errorf("the runner needs its pool's runner secret in $%s", RunnerSecretEnv)
			}
			cfg.Log = cmd.ErrOrStderr()
			if prepare != "" {
				cfg.Prepare = func(ctx context.Context) error {
					c := prepareCommand(ctx, prepare)
					c.Stdout, c.Stderr = cmd.ErrOrStderr(), cmd.ErrOrStderr()
					return c.Run()
				}
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGTERM, os.Interrupt)
			defer stop()
			err := runner.Run(ctx, cfg)
			if errors.Is(err, runner.ErrNothingToClaim) {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Nothing to claim: another runner took the placement this one was started for.")
				return nil
			}
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&cfg.Hub, "hub", os.Getenv("AGENTBOX_POOL_HUB"), "the hub's URL")
	f.StringVar(&cfg.Pool, "pool", os.Getenv(hubapi.PoolRunnerPoolEnv), "the hub pool whose placements to claim (default: $"+hubapi.PoolRunnerPoolEnv+"; none: the hub's default pool)")
	f.StringVar(&cfg.Workspace, "workspace", runnerapi.Workspace, "where the repository is cloned")
	f.StringVar(&cfg.SecretsDir, "secrets-dir", runnerapi.SecretsDir, "the tmpfs credentials and secrets go to")
	f.StringVar(&prepare, "prepare", os.Getenv("AGENTBOX_RUNNER_PREPARE"), "a shell command run once a placement is claimed, before serving it (the pod's tool setup)")
	f.StringVar(&cfg.ReadyFile, "ready-file", os.Getenv("AGENTBOX_RUNNER_READY_FILE"), "a file written once a placement is claimed, for the pod's readiness probe")
	f.DurationVar(&cfg.ClaimFor, "claim-for", time.Minute, "how long to wait for a placement to claim before exiting")
	f.DurationVar(&cfg.IdleAfter, "idle", 2*time.Hour, "exit after this long with nothing to do")
	f.DurationVar(&cfg.PushEvery, "push-every", 10*time.Minute, "how often to push the work in progress")
	return cmd
}

// prepareCommand is the pod's tool setup as a command that can't litter the
// workspace: it runs from a directory of its own, not the one the repository
// is cloned into, and with core dumps off (a crashed install once left a
// 600 MB root-owned core.N where the clone then went).
func prepareCommand(ctx context.Context, prepare string) *exec.Cmd {
	c := exec.CommandContext(ctx, "/bin/sh", "-c", "ulimit -c 0 2>/dev/null; exec /bin/sh -c \"$1\"", "prepare", prepare)
	c.Dir = os.TempDir()
	return c
}
