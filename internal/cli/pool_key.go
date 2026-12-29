package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/poolkey"
	"agentbox/internal/runnerapi"
)

// newPoolKeyCmd is agentbox pool key: the keys that encrypt a pool. Making them,
// for whoever sets up its machines, asks nothing of a daemon or a hub; use gives
// this computer its own.
func newPoolKeyCmd(a *app) *cobra.Command {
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
agentbox pool connect with the pool token, or to agentbox pool key use for a pool
that came with a hub on its AgentBox Connect account.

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
	var clearKey bool
	use := &cobra.Command{
		Use:   "use <pool> [connect key file]",
		Short: "Give this computer a pool's connect key",
		Long: `Gives this computer the connect key (abx_ck_…) of a pool it has already, read
from the file or, without one, from stdin. A pool that came with a hub on your
AgentBox Connect account comes without it: the key goes through neither the
service nor the hub, so each computer is given its own.`,
		Example: `  agentbox pool key use team-kata < connect.key`,
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := ""
			if !clearKey {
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
				if key = strings.TrimSpace(string(b)); key == "" {
					return errors.New("that is empty: it should be the pool's connect key (abx_ck_…)")
				}
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			p, err := c.SetPoolKey(cmd.Context(), args[0], key)
			if err != nil {
				return err
			}
			if clearKey {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "This computer forgot the connect key of %s.\n", p.Name)
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s is encrypted end to end from this computer.\n", p.Name)
			return err
		},
	}
	use.Flags().BoolVar(&clearKey, "clear", false, "forget the key this computer has")
	cmd.AddCommand(newKey, connect, use)
	return cmd
}
