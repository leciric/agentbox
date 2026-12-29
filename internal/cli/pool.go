package cli

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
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
token (abx_k_…). A pool you connect is in no profile, so no agent goes there
until you allow it: agentbox profile places <profile> --allow pool:<name>. The
profile's projects can then put an agent there with agentbox create --placement
pool:<name>, or all of their new ones with it as the default place.`,
	}
	var token, hubPool, key, keyFile string
	var tokenStdin bool
	connect := &cobra.Command{
		Use:   "connect <name> <hub URL>",
		Short: "Connect a pool with its token",
		Long: `Connect one of a hub's pools under a name of your own. A hub may serve
several pools (Kata or runc, x86 or arm, Spot or not): without --hub-pool, the
command lists them and connects none when there is more than one. Connect each
you want under its own name, with --hub-pool.

With the pool's connect key (abx_ck_…, from whoever runs the pool), everything
between this computer and the pool's machines is encrypted end to end, and never
goes any other way: the hub can't read or change it. Without it the hub can.`,
		Args: cobra.ExactArgs(2),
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
			if keyFile != "" {
				b, err := os.ReadFile(keyFile)
				if err != nil {
					return err
				}
				if key = strings.TrimSpace(string(b)); key == "" {
					return fmt.Errorf("%s is empty: it should hold the pool's connect key", keyFile)
				}
			} else if cmd.Flags().Changed("key") && strings.TrimSpace(key) == "" {
				return errors.New("--key is empty: leave it out to connect without encryption")
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if hubPool == "" {
				found, err := c.HubPools(cmd.Context(), api.HubPoolsRequest{Hub: args[1], Token: token})
				if err != nil {
					return err
				}
				if !found.Legacy && len(found.Pools) > 1 {
					out := cmd.OutOrStdout()
					_, _ = fmt.Fprintf(out, "%s serves %d pools: connect each you want with --hub-pool <pool>.\n", args[1], len(found.Pools))
					tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
					_, _ = fmt.Fprintln(tw, "HUB POOL\tWHAT")
					for _, hp := range found.Pools {
						_, _ = fmt.Fprintf(tw, "%s\t%s\n", hp.Name, poolDescriptor(&hp))
					}
					_ = tw.Flush()
					return errors.New("choose a pool with --hub-pool")
				}
				if !found.Legacy && len(found.Pools) == 1 {
					hubPool = found.Pools[0].Name
				}
			}
			p, err := c.ConnectPool(cmd.Context(), args[0], api.PoolConnectRequest{Hub: args[1], Token: token, HubPool: hubPool, Key: key})
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Connected pool %s on %s. No profile may use it yet: agentbox profile places <profile> --allow %s%s.\n", p.Name, p.Hub, pool.PoolPrefix, p.Name)
			if e := p.Encryption; e != nil && e.State == api.PoolEncrypted {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "It is encrypted end to end, with the machines of runner key %s.\n", e.Fingerprint)
			} else {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "It isn't encrypted end to end: its hub can read what goes to its agents. Connect it with --key to change that.")
			}
			return nil
		},
	}
	connect.Flags().StringVar(&token, "token", "", "the pool's token, abx_k_…")
	connect.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read the token from stdin")
	connect.Flags().StringVar(&key, "key", "", "the pool's connect key, abx_ck_…, which encrypts it end to end")
	connect.Flags().StringVar(&keyFile, "key-file", "", "a file that holds the connect key")
	connect.MarkFlagsMutuallyExclusive("key", "key-file")
	connect.Flags().StringVar(&hubPool, "hub-pool", "", "which of the hub's pools; the hub's only one when left out")

	list := &cobra.Command{
		Use:   "list",
		Short: "List the connected pools, the projects that may use them and those whose default they are",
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
				_, _ = fmt.Fprintln(out, "No pools connected: agentbox pool connect <name> <hub URL> --token abx_k_…, or put a hub of yours on your AgentBox Connect account with agentbox connect hub add <hub URL>")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "NAME\tHUB\tHUB POOL\tENCRYPTION\tWHAT\tSERVES\tPLACED")
			for _, p := range pools {
				var used []string
				for _, pr := range projects {
					if pr.Placement == pool.PoolPrefix+p.Name {
						used = append(used, pr.Name)
					}
				}
				what := cmp.Or(poolDescriptor(p.Info), "-")
				if p.InfoError != "" {
					what = "(the hub didn't answer)"
				}
				hub := p.Hub
				if p.FromAccount {
					hub += " (your account)"
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", p.Name, hub, cmp.Or(p.HubPool, "(default)"), poolEncryption(p.Encryption), what, cmp.Or(strings.Join(p.Projects, ", "), "(none)"), strings.Join(used, ", "))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			for _, p := range pools {
				if p.Problem != "" {
					_, _ = fmt.Fprintf(out, "%s: %s\n", p.Name, p.Problem)
				} else if p.Encryption != nil && p.Encryption.Reason != "" {
					_, _ = fmt.Fprintf(out, "%s: %s\n", p.Name, p.Encryption.Reason)
				}
			}
			return nil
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
		Short: "List the projects that may use a pool",
		Long: `Which projects may use a pool is their profile's to say (agentbox profile
places), or their own (agentbox project places). With no action, lists them.

add and remove change it for one project, which then has its own list of places
instead of its profile's. Removed, its agents already on the pool keep running;
nothing new is placed there.`,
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
				_, _ = fmt.Fprintf(out, "Pool %s serves no project: agentbox profile places <profile> --allow %s%s\n", p.Name, pool.PoolPrefix, p.Name)
				return nil
			}
			_, _ = fmt.Fprintf(out, "Pool %s serves %s.\n", p.Name, strings.Join(p.Projects, ", "))
			return nil
		},
	}
	cmd.AddCommand(connect, list, disconnect, projects, newPoolKeyCmd(a), newPoolExecCmd(a), newPoolBenchCmd(a))
	return cmd
}

// poolEncryption says a pool's encryption in a word or two.
func poolEncryption(e *api.PoolEncryption) string {
	if e == nil {
		return "none: the hub can read it"
	}
	switch e.State {
	case api.PoolEncrypted:
		return "end to end"
	case api.PoolEncryptionFailing:
		return "FAILING (see below)"
	case api.PoolNeedsKey:
		return "NEEDS ITS KEY (see below)"
	}
	return "none: the hub can read it"
}
