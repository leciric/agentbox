package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
	"agentbox/internal/pool"
)

// newPoolCmd is the pools agents can run on, through a hub: agentbox pool.
func newPoolCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pool",
		Short: "Pools of machines on a hub that agents can run on",
		Long: `A pool is a Kubernetes cluster behind a hub, whose admin gives out a pool
token (abx_k_…). Connect it, then place a project's agents on it with
agentbox project placement <project> pool:<name>, or one agent with
agentbox create --placement pool:<name>.`,
	}
	var token string
	var tokenStdin bool
	connect := &cobra.Command{
		Use:   "connect <name> <hub URL>",
		Short: "Connect a pool with its token",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if tokenStdin {
				line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if err != nil && !errors.Is(err, io.EOF) {
					return err
				}
				token = line
			}
			if strings.TrimSpace(token) == "" {
				return errors.New("a pool needs its token: --token abx_k_…, or --token-stdin")
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			p, err := c.ConnectPool(cmd.Context(), args[0], api.PoolConnectRequest{Hub: args[1], Token: token})
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Connected pool %s on %s. Place agents on it with --placement %s%s.\n", p.Name, p.Hub, pool.PoolPrefix, p.Name)
			return nil
		},
	}
	connect.Flags().StringVar(&token, "token", "", "the pool's token, abx_k_…")
	connect.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read the token from stdin")

	list := &cobra.Command{
		Use:   "list",
		Short: "List the connected pools and the projects placed on them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			pools, err := c.Pools(cmd.Context())
			if err != nil {
				return err
			}
			projects, err := c.Projects(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(pools) == 0 {
				_, _ = fmt.Fprintln(out, "No pools connected: agentbox pool connect <name> <hub URL> --token abx_k_…")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "NAME\tHUB\tPROJECTS")
			for _, p := range pools {
				var used []string
				for _, pr := range projects {
					if pr.Placement == pool.PoolPrefix+p.Name {
						used = append(used, pr.Name)
					}
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", p.Name, p.Hub, strings.Join(used, ", "))
			}
			return tw.Flush()
		},
	}

	disconnect := &cobra.Command{
		Use:   "disconnect <name>",
		Short: "Forget a pool, once no project or agent is placed on it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if err := c.DisconnectPool(cmd.Context(), args[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Disconnected pool %s.\n", args[0])
			return nil
		},
	}
	cmd.AddCommand(connect, list, disconnect, newPoolExecCmd(a))
	return cmd
}
