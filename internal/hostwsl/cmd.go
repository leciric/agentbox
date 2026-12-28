package hostwsl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/homehost"
	"agentbox/internal/hostcmd"
)

// Main is the agentbox command on Windows: the `wsl` commands and the relay
// here, and every other command in the distro, where AgentBox runs.
func Main(args []string, version string) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-v") {
		fmt.Printf("agentbox version %s\n", version)
		return 0
	}
	// The Home chat's tool runs here on Windows, for the daemon in the distro.
	if len(args) > 0 && args[0] == "home-host" {
		return homehost.Main(args[1:], version)
	}
	// The daemon runs a connector's Windows program through this.
	if len(args) > 0 && args[0] == hostcmd.WindowsRunArg {
		return hostcmd.RunWindows(os.Stdin, os.Stdout, os.Stderr)
	}
	// Editors' SSH connections to agents' machines (agentbox ssh-config) are a
	// Mac's and Linux's so far: here the ssh config would have to be Windows',
	// its ProxyCommand agentbox.exe, and the user the distro's.
	if len(args) > 0 && args[0] == "ssh-config" {
		fmt.Fprintln(os.Stderr, "error: opening agents in an editor over SSH isn't on Windows yet")
		return 1
	}
	if len(args) == 0 || (args[0] != "wsl" && args[0] != "relay" && !vmCommand(args)) {
		d, err := New()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		code, err := d.Forward(context.Background(), args)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var root *cobra.Command
	switch args[0] {
	case "relay":
		root = newRelayCmd()
	case "vm":
		root = newVMCmd()
	default:
		root = newWSLCmd(version)
	}
	root.SetArgs(args[1:])
	if err := root.ExecuteContext(ctx); err != nil {
		var code exitCode
		if errors.As(err, &code) {
			return int(code)
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// distro is New for the commands that can work without everything New finds:
// status says what's missing rather than failing on it.
func distro() (*Distro, error) {
	d, err := New()
	if err != nil && d.WSL == "" {
		return d, err
	}
	return d, nil
}

func newWSLCmd(version string) *cobra.Command {
	root := &cobra.Command{
		Use:   "agentbox wsl",
		Short: "Manage the WSL distro AgentBox runs in on this computer",
		Long: `On Windows, AgentBox runs in a WSL 2 distro of its own, AgentBox: the daemon, Incus
and every agent are in there, and every agentbox command other than these runs there too.
Projects live on the distro's disk: clone them there (agentbox wsl shell).`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version,
	}
	root.AddCommand(newFixCmd(), newRestartCmd(), newInitCmd(), newAutoSetupCmd(), newStartCmd(), newStopCmd(), newStatusCmd(), newShellCmd(), newUpgradeCmd(), newDeleteCmd())
	return root
}

// newFixCmd is `agentbox wsl fix` (once `agentbox wsl install`): WSL itself
// and what WSL 2 needs of Windows, which take an administrator, where `init`
// and everything after it don't.
func newFixCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "fix",
		Aliases: []string{"install"},
		Short:   "Install or update WSL and turn on what WSL 2 needs, with one administrator prompt",
		Long: `Does everything Windows can do for WSL 2, behind one prompt from Windows: installs WSL
(wsl --install --no-distribution), turns on the Windows Subsystem for Linux and Virtual Machine
Platform features (dism), updates WSL (wsl --update) and makes WSL 2 the default
(wsl --set-default-version 2). Safe to run again.

Exits with status 3 when Windows has to restart to finish (agentbox wsl restart), and 4 when
what's left can't be done from Windows: virtualization off in the BIOS/UEFI settings, or a
virtual machine whose host doesn't pass it on. agentbox wsl status says which.
Then: agentbox wsl init.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, _ := distro()
			err := d.Fix(cmd.Context())
			var setup *SetupError
			switch {
			case errors.Is(err, ErrRestartWindows):
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), err)
				return exitCode(restartExit)
			case errors.As(err, &setup):
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), err)
				return exitCode(manualExit)
			case err != nil:
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "WSL is ready. Next: agentbox wsl init")
			return nil
		},
	}
}

// newRestartCmd is `agentbox wsl restart`: Windows restarted to finish
// setting up, into its BIOS/UEFI settings with --firmware.
func newRestartCmd() *cobra.Command {
	var firmware bool
	var open string
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Restart Windows to finish setting up WSL, or into the BIOS/UEFI settings (--firmware)",
		Long: `Restarts Windows now, asking programs to close first, and remembers that setup goes on
afterwards: the app carries on by itself when it opens. --firmware restarts into the BIOS/UEFI
settings (shutdown /r /fw, behind an administrator prompt), to turn virtualization on.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, _ := distro()
			return d.Restart(cmd.Context(), firmware, open)
		},
	}
	cmd.Flags().BoolVar(&firmware, "firmware", false, "restart into the BIOS/UEFI settings")
	cmd.Flags().StringVar(&open, "open", "", "a program for Windows to open once you sign in again")
	return cmd
}

func newInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Make the distro, set AgentBox up in it and start its daemon (safe to run again)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := New()
			if err != nil {
				return err
			}
			if err := d.initNoting(cmd.Context()); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), `AgentBox's distro, %s, is ready. Next:
  agentbox image build          the machine every agent is copied from (the app's Setup page does this too)
  agentbox auth claude          a Claude Code login for your agents
  agentbox wsl shell            then git clone your project in there, and agentbox add it
`, d.Name)
			return nil
		},
	}
}

// newAutoSetupCmd is `agentbox wsl auto-setup on|off`: whether the app starts
// `agentbox wsl init` by itself when there's no distro. install.ps1 runs it,
// off with -NoSetup.
func newAutoSetupCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "auto-setup on|off",
		Short: "Say whether the app makes the distro by itself when there is none (it does)",
		Long: `When WSL 2 works and AgentBox's distro isn't there, or is half made, the app downloads and
sets it up as it opens, about 2 GB. "off" has it wait for you to press its button instead, until
you do, or run agentbox wsl init or agentbox wsl fix.`,
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			d, _ := distro()
			return d.setAutoSetup(cmd.Context(), args[0] == "on")
		},
	}
}

// autoSetupWait is how long auto-setup waits for a running init, which takes
// minutes: install.ps1 waits for it. A variable for tests.
var autoSetupWait = 10 * time.Second

// setAutoSetup saves whether the app starts setup by itself, keeping init out
// meanwhile: written from marks read before init's own, it would erase them.
func (d *Distro) setAutoSetup(ctx context.Context, on bool) error {
	wait, cancel := context.WithTimeout(ctx, autoSetupWait)
	defer cancel()
	unlock, err := d.lockSetup(wait)
	if err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%s is being set up right now: run this again when that ends", d.Name)
		}
		return err
	}
	defer unlock()
	return d.editMarks(func(m *setupMarks) { m.Manual = !on })
}

func newStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: "Start the distro and its daemon, bringing its agentbox up to date",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := New()
			if err != nil {
				return err
			}
			if err := d.ready(cmd.Context()); err != nil {
				return err
			}
			if d.readMarks().Unfinished {
				return ErrUnfinished
			}
			if _, err := d.EnsureBinary(cmd.Context()); err != nil {
				return err
			}
			return d.StartDaemon(cmd.Context())
		},
	}
}

func newStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the distro, and with it the daemon and every agent",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := distro()
			if err != nil {
				return err
			}
			return d.Stop(cmd.Context())
		},
	}
}

func newStatusCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Say whether WSL and the distro are there, and what to do when they aren't",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, _ := distro()
			st := d.Status(cmd.Context())
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(st)
			}
			w := cmd.OutOrStdout()
			if st.WSL != "" {
				_, _ = fmt.Fprintf(w, "WSL %s\n", st.WSL)
			}
			if st.Exists {
				_, _ = fmt.Fprintf(w, "%s: %s, WSL %d, user %s\n", st.Name, st.State.State, st.Version, st.User)
			}
			if st.Problem != "" {
				_, _ = fmt.Fprintln(w, st.Problem)
				return exitCode(1)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print it as JSON, for the app")
	return cmd
}

func newShellCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "shell",
		Short: "Open a shell in the distro",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := New()
			if err != nil {
				return err
			}
			code, err := d.Shell(cmd.Context())
			if err == nil && code != 0 {
				return exitCode(code)
			}
			return err
		},
	}
}

func newUpgradeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "upgrade",
		Short: "Bring the distro's agentbox up to date with this one and restart the daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := New()
			if err != nil {
				return err
			}
			return d.Upgrade(cmd.Context())
		},
	}
}

func newDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete the distro: every project, agent and setting AgentBox has on this computer",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := distro()
			if err != nil {
				return err
			}
			if !yes {
				return fmt.Errorf("this deletes %s and everything in it, pushed or not: run it again with --yes", d.Name)
			}
			return d.Unregister(cmd.Context())
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "delete it")
	return cmd
}

// newRelayCmd is `agentbox relay`, what the app connects to the daemon
// through (relay.go). It prints where it listens and serves until its stdin
// closes, which is when the app that started it has gone.
func newRelayCmd() *cobra.Command {
	return &cobra.Command{
		Use:           "agentbox relay",
		Short:         "Carry this user's connections to the daemon in the distro, for the app",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := New()
			if err != nil {
				return err
			}
			d.Log = cmd.ErrOrStderr()
			return RunRelay(cmd.Context(), d, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}

// RunRelay listens where only this user can connect, says where on out, and
// serves until in ends or ctx does.
func RunRelay(ctx context.Context, d *Distro, in io.Reader, out io.Writer) error {
	ln, path, err := listenPrivate()
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, in)
		cancel()
	}()
	if _, err := fmt.Fprintf(out, "listening %s\n", path); err != nil {
		return err
	}
	r := &Relay{Distro: d}
	go r.runLAN(ctx)
	go r.reportHostLoad(ctx)
	return r.Serve(ctx, ln)
}
