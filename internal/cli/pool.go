package cli

import (
	"bufio"
	"cmp"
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
token (abx_k_…). Connect it, choose the projects it serves with agentbox
pool projects <name> add <project>, then place a project's agents on it with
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
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Connected pool %s on %s. It serves no project yet: agentbox pool projects %s add <project>, then place agents on it with --placement %s%s.\n", p.Name, p.Hub, p.Name, pool.PoolPrefix, p.Name)
			return nil
		},
	}
	connect.Flags().StringVar(&token, "token", "", "the pool's token, abx_k_…")
	connect.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read the token from stdin")

	list := &cobra.Command{
		Use:   "list",
		Short: "List the connected pools, the projects they serve and those placed on them",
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
			_, _ = fmt.Fprintln(tw, "NAME\tHUB\tSERVES\tPLACED")
			for _, p := range pools {
				var used []string
				for _, pr := range projects {
					if pr.Placement == pool.PoolPrefix+p.Name {
						used = append(used, pr.Name)
					}
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Name, p.Hub, cmp.Or(strings.Join(p.Projects, ", "), "(none)"), strings.Join(used, ", "))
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
	projects := &cobra.Command{
		Use:   "projects <pool> [add|remove <project>]",
		Short: "List, add or remove the projects a pool serves",
		Long: `A pool serves only the projects chosen for it: placing any other project's
agents on it is refused. With no action, lists the projects it serves.
Removing a project leaves its agents already on the pool running; nothing new
is placed there.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 || (len(args) == 3 && (args[1] == "add" || args[1] == "remove")) {
				return nil
			}
			return errors.New("usage: agentbox pool projects <pool> [add|remove <project>]")
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			var p api.Pool
			switch {
			case len(args) == 1:
				pools, err := c.Pools(cmd.Context())
				if err != nil {
					return err
				}
				found := false
				for _, q := range pools {
					if q.Name == args[0] {
						p, found = q, true
					}
				}
				if !found {
					return fmt.Errorf("there is no pool %q: agentbox pool list", args[0])
				}
			case args[1] == "add":
				if p, err = c.AllowPoolProject(cmd.Context(), args[0], args[2]); err != nil {
					return err
				}
			default:
				if p, err = c.DisallowPoolProject(cmd.Context(), args[0], args[2]); err != nil {
					return err
				}
			}
			if len(p.Projects) == 0 {
				_, _ = fmt.Fprintf(out, "Pool %s serves no project: agentbox pool projects %s add <project>\n", p.Name, p.Name)
				return nil
			}
			_, _ = fmt.Fprintf(out, "Pool %s serves %s.\n", p.Name, strings.Join(p.Projects, ", "))
			return nil
		},
	}
	cmd.AddCommand(connect, list, disconnect, projects, newPoolExecCmd(a), newPoolBenchCmd(a))
	return cmd
}
