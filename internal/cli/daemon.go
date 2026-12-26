package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
	"agentbox/internal/daemon"
	"agentbox/internal/hostos"
	"agentbox/internal/inagent"
	"agentbox/internal/incus"
	"agentbox/internal/paths"
)

func newDaemonCmd(a *app) *cobra.Command {
	var poolOnly, hub, dataDir string
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Run the AgentBox daemon in the foreground (other commands start it on demand)",
		Long: `Run the AgentBox daemon in the foreground (other commands start it on demand).

With --pool-only, it runs as an AgentBox server does: with no Incus and no VM,
every project's agents placed on that pool, and what needs Incus (snapshots,
devices, Android, base images, nesting, local machines) refused. The pool is
one connected already (agentbox pool connect), or the hub given with --hub and
the pool token in AGENTBOX_POOL_TOKEN (and its connect key, when it is
encrypted, in AGENTBOX_POOL_KEY: none for one that no longer is). Projects are added from GitHub links
(agentbox add https://github.com/owner/repo) and cloned under its data
directory: --data-dir keeps all of it in one directory, whose socket is
<dir>/data/run/agentbox.sock (point AGENTBOX_SOCKET at it).`,
		Example: `  AGENTBOX_POOL_TOKEN=abx_k_… agentbox daemon --pool-only team --hub https://hub.example.com --data-dir /t/server`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p := a.paths
			if dataDir != "" {
				abs, err := filepath.Abs(dataDir)
				if err != nil {
					return err
				}
				p = paths.In(abs)
			}
			if daemon.ServerData(p.Data) {
				return fmt.Errorf("%s is an AgentBox server's, whose daemon runs in agentbox-hub --agentbox: it isn't started on its own", p.Data)
			}
			if hub != "" && poolOnly == "" {
				return errors.New("--hub is the hub of --pool-only's pool: give that too")
			}
			token := os.Getenv("AGENTBOX_POOL_TOKEN")
			if hub != "" && token == "" {
				return errors.New("--hub needs the pool's token in AGENTBOX_POOL_TOKEN")
			}
			poolKey, err := daemon.PoolKeyFromEnv()
			if err != nil {
				return err
			}
			u, err := hostUser()
			if err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			srv, err := daemon.New(daemon.Config{
				Paths:  p,
				Incus:  incus.Client{},
				User:   u,
				Binary: exe,
				Log:    cmd.ErrOrStderr(),
				// Pointed somewhere else to try the check against a
				// local server; empty is the real one.
				UpdateURL:   os.Getenv("AGENTBOX_UPDATE_URL"),
				ReleasesURL: os.Getenv("AGENTBOX_RELEASES_URL"),
				PreviewAddr: os.Getenv("AGENTBOX_PREVIEW_ADDR"),
				TraceDir:    filepath.Dir(p.StateDB()),
				FetchImage:  hostos.InVM(),
				CrashOutput: true,
				PoolOnly:    poolOnly,
				PoolHub:     hub,
				PoolToken:   token,
				PoolKey:     poolKey,
			})
			if err != nil {
				return err
			}
			// SIGHUP is a stop like SIGTERM: on Windows the daemon runs under a
			// detached wsl.exe, and when that dies the daemon is sent SIGHUP.
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGHUP)
			defer stop()
			return srv.Run(ctx)
		},
	}
	cmd.Flags().StringVar(&poolOnly, "pool-only", "", "run as an AgentBox server: no Incus, every agent on this pool")
	cmd.Flags().StringVar(&hub, "hub", "", "with --pool-only, the pool's hub (its token in AGENTBOX_POOL_TOKEN)")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "keep the daemon's configuration and data in this one directory")
	cmd.AddCommand(newDaemonStartCmd(a), newDaemonStopCmd(a), newDaemonInstallCmd(), newDaemonUninstallCmd())
	return cmd
}

func newDaemonStartCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: "Start the daemon in the background, unless it's already running",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c := api.NewClient(a.paths.Socket())
			if c.Ping(cmd.Context()) != nil {
				if err := a.launchDaemon(cmd, c); err != nil {
					return err
				}
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "The AgentBox daemon is running on %s\n", c.Socket())
			return nil
		},
	}
}

func newDaemonStopCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the running daemon (running jobs are cancelled and rolled back)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c := api.NewClient(a.paths.Socket())
			if err := c.Shutdown(cmd.Context()); err != nil {
				return fmt.Errorf("no daemon is answering on %s: %w", c.Socket(), err)
			}
			// It stops answering before it's gone: it rolls its jobs back
			// first, and a daemon started meanwhile would lose its socket.
			if daemon.WaitStopped(c.Socket(), daemon.StopWait) {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Stopped the AgentBox daemon")
				return nil
			}
			return fmt.Errorf("the daemon%s is still running after %s", daemon.StillRunning(c.Socket()), daemon.StopWait)
		},
	}
}

func unitPath() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, "systemd", "user", "agentbox.service"), nil
}

func newDaemonInstallCmd() *cobra.Command {
	var print bool
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Run the daemon as a systemd user service, started at login",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			unit := fmt.Sprintf(`[Unit]
Description=AgentBox daemon

[Service]
ExecStart=%s daemon
Restart=on-failure

[Install]
WantedBy=default.target
`, exe)
			if print {
				_, _ = fmt.Fprint(cmd.OutOrStdout(), unit)
				return nil
			}
			path, err := unitPath()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(unit), 0o644); err != nil {
				return err
			}
			for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", "--now", "agentbox.service"}} {
				if out, err := exec.CommandContext(cmd.Context(), "systemctl", args...).CombinedOutput(); err != nil {
					return fmt.Errorf("systemctl %v: %w: %s", args, err, out)
				}
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Installed %s and started agentbox.service\n", path)
			return nil
		},
	}
	cmd.Flags().BoolVar(&print, "print", false, "only print the unit file")
	return cmd
}

func newDaemonUninstallCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Stop and remove the systemd user service",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := unitPath()
			if err != nil {
				return err
			}
			_ = exec.CommandContext(cmd.Context(), "systemctl", "--user", "disable", "--now", "agentbox.service").Run()
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			_ = exec.CommandContext(cmd.Context(), "systemctl", "--user", "daemon-reload").Run()
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Removed agentbox.service")
			return nil
		},
	}
}

// insideAgent reports whether this process runs on an agent's own machine
// (inagent.Inside).
func insideAgent() bool { return inagent.Inside() }

// onAgentMachine is insideAgent without its hostname fallback: what a guard
// that refuses work uses, so a host that happens to be named ab-… isn't
// taken for an agent.
func onAgentMachine() bool {
	if _, err := os.Stat(inagent.Marker()); err == nil {
		return true
	}
	_, err := os.Stat(inAgentSocket())
	return err == nil
}

// inAgentSocket is api.InAgentSocket, unless AGENTBOX_IN_AGENT_SOCKET says
// otherwise: a seam so tests can point whoami at a path they control instead
// of the real in-agent socket, which may or may not exist on the machine
// running the tests.
func inAgentSocket() string { return inagent.Socket() }

func newWhoamiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Inside an agent: show which agent this is",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			socket := inAgentSocket()
			if _, err := os.Stat(socket); err != nil {
				return fmt.Errorf("not inside an AgentBox agent (%s doesn't exist)", socket)
			}
			self, err := api.NewClient(socket).Self(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintln(out, self.Ref)
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintf(w, "  branch\t%s\n", self.Branch)
			_, _ = fmt.Fprintf(w, "  worktree\t%s\n", self.Worktree)
			_, _ = fmt.Fprintf(w, "  ip\t%s\n", self.IP)
			return w.Flush()
		},
	}
}
