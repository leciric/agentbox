package cli

import (
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
)

// newPoolExecCmd runs a command in a pool agent's runner: what pool.Runtime's
// UserArgs give the daemon to run for an agent's terminal and its chat's
// adapter, as `incus exec` is for a machine on Incus.
func newPoolExecCmd(_ *app) *cobra.Command {
	var poolsFile, poolName, placement, user string
	var tty bool
	cmd := &cobra.Command{
		Use:    "exec --pools-file <file> --pool <name> --placement <id> [--user <user>] [--tty] -- <command>",
		Short:  "Run a command in a pool agent's machine (for AgentBox itself)",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if poolName == "" || placement == "" {
				return errors.New("this agent's machine holds no placement in a pool: start it first")
			}
			c, err := pool.ClientFor(poolsFile, poolName)
			if err != nil {
				return err
			}
			req := runnerapi.ExecRequest{Command: []string{args[0]}, User: user, TTY: tty}
			if user == "" {
				req.Command = []string{"bash", "-c", args[0]}
			}
			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()
			var resize chan runnerapi.Resize
			in := int(os.Stdin.Fd())
			if tty && term.IsTerminal(in) {
				state, err := term.MakeRaw(in)
				if err != nil {
					return err
				}
				defer func() { _ = term.Restore(in, state) }()
				if cols, rows, err := term.GetSize(in); err == nil {
					req.Rows, req.Cols = rows, cols
				}
				resize = make(chan runnerapi.Resize, 1)
				stop := watchResize(in, resize)
				defer stop()
			}
			code, err := c.Run(ctx, placement, req, os.Stdin, os.Stdout, os.Stderr, resize)
			if err != nil {
				return err
			}
			if code != 0 {
				return exitCodeError(code)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&poolsFile, "pools-file", "", "the daemon's pools file")
	cmd.Flags().StringVar(&poolName, "pool", "", "the pool the machine is on")
	cmd.Flags().StringVar(&placement, "placement", "", "the machine's placement in the pool")
	cmd.Flags().StringVar(&user, "user", "", "run the command in a login shell of this user, rather than with bash as root")
	cmd.Flags().BoolVar(&tty, "tty", false, "run it on a terminal")
	return cmd
}
