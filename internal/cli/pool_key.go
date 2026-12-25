package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"agentbox/internal/poolkey"
	"agentbox/internal/runnerapi"
)

// newPoolKeyCmd is agentbox pool key: the keys that encrypt a pool, for
// whoever sets up its machines. It asks nothing of a daemon or a hub.
func newPoolKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "key",
		Short: "Make the keys that encrypt a pool end to end, past its hub",
		Long: `A pool with a runner key is encrypted end to end between each computer and its
agents' machines: the hub, and any proxy in front of it, can't read or change
what goes between them.

Whoever sets up the pool's machines makes its runner key once, with agentbox
pool key new, and gives it to the machines ($` + runnerapi.SecureKeyEnv + `, or the
chart's encryption.existingSecret). Each computer that uses the pool gets a
connect key made from it, with agentbox pool key connect, which it gives to
agentbox pool connect with the pool token.

Neither key may go through the hub: send a connect key as you would a password.`,
	}
	newKey := &cobra.Command{
		Use:   "new",
		Short: "Make a pool's runner key, for its machines only",
		Example: `  agentbox pool key new > runner.key
  kubectl create secret generic agentbox-runner-key --from-file=key=runner.key`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			k, err := poolkey.New()
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), k); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "That is the runner key of a new pool (%s). It is for the pool's machines, and for making connect keys with: keep it, and never give it to the hub.\n", k.Fingerprint())
			return nil
		},
	}
	connect := &cobra.Command{
		Use:   "connect <whose computer> [runner key file]",
		Short: "Make the connect key of one computer, from the pool's runner key",
		Long: `Makes the connect key of one computer from the pool's runner key, read from the
file or, without one, from stdin. Make one for each computer: an agent's machine
serves only the computer that started it, even among those of the same pool.`,
		Example: `  agentbox pool key connect ana-laptop < runner.key`,
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var b []byte
			var err error
			if len(args) == 2 {
				b, err = os.ReadFile(args[1])
			} else {
				b, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 64<<10))
			}
			if err != nil {
				return err
			}
			k, err := poolkey.ParseRunnerKey(string(b))
			if err != nil {
				return err
			}
			c, err := k.ConnectKey(args[0])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), c)
			return err
		},
	}
	cmd.AddCommand(newKey, connect)
	return cmd
}
