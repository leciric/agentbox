package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/poolkey"
	"agentbox/internal/runner"
	"agentbox/internal/runnerapi"
	"agentbox/internal/runnerdisk"
)

// RunnerSecretEnv is where a runner pod finds its pool's runner secret: an
// environment variable from a Kubernetes Secret, never a flag, which every
// process in the pod could read off its command line.
const RunnerSecretEnv = "AGENTBOX_RUNNER_SECRET"

// RunnerSecretFileEnv names a file with the secret instead, which the runner
// deletes once read: Docker keeps a container's environment on its disk.
const RunnerSecretFileEnv = RunnerSecretEnv + "_FILE"

// runnerSecret is the pool's runner secret, taken out of where it was given.
func runnerSecret() (string, error) {
	secret := os.Getenv(RunnerSecretEnv)
	// Nothing the runner starts may see it.
	_ = os.Unsetenv(RunnerSecretEnv)
	path := os.Getenv(RunnerSecretFileEnv)
	_ = os.Unsetenv(RunnerSecretFileEnv)
	if secret != "" || path == "" {
		return secret, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("the pool's runner secret: %w", err)
	}
	if err := os.Remove(path); err != nil {
		return "", fmt.Errorf("the pool's runner secret must not outlive its reading: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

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

The pool's runner secret comes from $` + RunnerSecretEnv + `, or from the file
$` + RunnerSecretFileEnv + ` names, which it deletes.

With the pool's runner key (agentbox pool key new), or an identity made from it
(agentbox runner identity), in $` + runnerapi.SecureKeyEnv + ` or the file
$` + runnerapi.SecureKeyFileEnv + ` names, it serves only computers with a connect key
of the same pool, encrypted from end to end: the hub can't read any of it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if os.Getenv(runnerdisk.MethodEnv) == runnerdisk.Fscrypt {
				// The runner over, however it ends: the agent's key goes
				// before its container does.
				defer func() {
					if err := runnerdisk.ForgetKey(cfg.Workspace); err != nil {
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "the agent's disk: %v\n", err)
					}
				}()
			}
			var err error
			if cfg.Secret, err = runnerSecret(); err != nil {
				return err
			}
			if cfg.Key, err = runnerKey(); err != nil {
				return err
			}
			if cfg.Hub == "" {
				return errors.New("say which hub with --hub, or $AGENTBOX_POOL_HUB")
			}
			if cfg.Secret == "" {
				return fmt.Errorf("the runner needs its pool's runner secret in $%s, or a file that has it in $%s", RunnerSecretEnv, RunnerSecretFileEnv)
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
			err = runner.Run(ctx, cfg)
			if errors.Is(err, runner.ErrNothingToClaim) {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Nothing to claim: another runner took the placement this one was started for.")
				return nil
			}
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&cfg.Hub, "hub", os.Getenv("AGENTBOX_POOL_HUB"), "the hub's URL")
	f.StringVar(&cfg.Workspace, "workspace", runnerapi.Workspace, "where the repository is cloned")
	f.StringVar(&cfg.SecretsDir, "secrets-dir", runnerapi.SecretsDir, "the tmpfs credentials and secrets go to")
	f.StringVar(&prepare, "prepare", os.Getenv("AGENTBOX_RUNNER_PREPARE"), "a shell command run once a placement is claimed, before serving it (the pod's tool setup)")
	f.StringVar(&cfg.ReadyFile, "ready-file", os.Getenv("AGENTBOX_RUNNER_READY_FILE"), "a file written once a placement is claimed, for the pod's readiness probe")
	f.DurationVar(&cfg.ClaimFor, "claim-for", time.Minute, "how long to wait for a placement to claim before exiting")
	f.DurationVar(&cfg.IdleAfter, "idle", 2*time.Hour, "exit after this long with nothing to do")
	f.DurationVar(&cfg.PushEvery, "push-every", 10*time.Minute, "how often to push the work in progress")
	cmd.AddCommand(newRunnerIdentityCmd())
	return cmd
}

// runnerKey is the key in the runner's environment, or in the file it names;
// "" when it was given none. One that is set and empty, or a file that isn't
// there, is an error: a pool meant to be encrypted never runs in the clear
// because its Secret went missing.
func runnerKey() (string, error) {
	key, given := os.LookupEnv(runnerapi.SecureKeyEnv)
	file, inFile := os.LookupEnv(runnerapi.SecureKeyFileEnv)
	_ = os.Unsetenv(runnerapi.SecureKeyEnv)
	if inFile && !given {
		b, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("the runner's key ($%s): %w", runnerapi.SecureKeyFileEnv, err)
		}
		key, given = string(b), true
	}
	if key = strings.TrimSpace(key); given && key == "" {
		return "", fmt.Errorf("the runner's key ($%s or $%s) is empty: unset it to run without encryption", runnerapi.SecureKeyEnv, runnerapi.SecureKeyFileEnv)
	}
	return key, nil
}

// newRunnerIdentityCmd is agentbox runner identity, which the chart runs in an
// init container: the pool's runner key stays there, and the container the
// agent works in gets only this one machine's identity.
func newRunnerIdentityCmd() *cobra.Command {
	var out string
	var goodFor time.Duration
	cmd := &cobra.Command{
		Use:   "identity",
		Short: "Make one machine's identity from its pool's runner key",
		Long: `Makes one machine's identity from the pool's runner key in $` + runnerapi.SecureKeyEnv + `
(or the file $` + runnerapi.SecureKeyFileEnv + ` names), to run agentbox runner with instead of
the key: an agent has root on its machine and could read whatever is there. An
identity is good for being a machine of the pool, for a while, and can't make
others or a connect key.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			key, err := runnerKey()
			if err != nil {
				return err
			}
			if key == "" {
				return fmt.Errorf("give the pool's runner key in $%s", runnerapi.SecureKeyEnv)
			}
			k, err := poolkey.ParseRunnerKey(key)
			if err != nil {
				return err
			}
			id, err := k.Identity(goodFor)
			if err != nil {
				return err
			}
			if out == "" {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), id)
				return err
			}
			return os.WriteFile(out, []byte(id.String()+"\n"), 0o600)
		},
	}
	cmd.Flags().StringVar(&out, "out", "", "the file to write it to; stdout when left out")
	cmd.Flags().DurationVar(&goodFor, "good-for", poolkey.IdentityFor, "how long it is good for: longer than the machine lives")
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
