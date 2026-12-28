package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
	"agentbox/internal/pool"
)

// newConnectHubCmd is agentbox connect hub: the hubs on the account.
func newConnectHubCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hub",
		Short: "The hubs on your AgentBox Connect account, whose pools every computer on it can use",
		Long: `Put a hub you run on your AgentBox Connect account, and every computer signed in
to that account, now or later, can place agents on its pools: no pool token to
paste. Each computer gets one of its own from the hub itself, which ends when
the computer or the hub leaves the account.

One of the hub's admins allows it, on a page of the hub. The hub has to be
reachable from the internet, over https. A profile that allows every computer
allows these pools too; new agents still go to the profile's default place.`,
	}
	var name string
	var noBrowser bool
	add := &cobra.Command{
		Use:   "add <hub URL>",
		Short: "Put a hub on your account, for every computer on it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			st, err := c.AddConnectHub(ctx, api.AddConnectHubRequest{URL: args[0], Name: name})
			if err != nil {
				return err
			}
			if st.Adding == nil {
				return errors.New("AgentBox didn't start adding the hub")
			}
			adding := *st.Adding
			_, _ = fmt.Fprintf(out, "Open this page of the hub, signed in as its owner or an admin, and allow your account:\n\n  %s\n\n", adding.ApproveURL)
			if !noBrowser {
				openBrowser(cmd, adding.ApproveURL)
			}
			_, _ = fmt.Fprintln(out, "Waiting for it to be allowed… (Ctrl+C to stop)")
			for {
				select {
				case <-ctx.Done():
					_ = c.CancelConnectHub(context.Background())
					return ctx.Err()
				case <-time.After(time.Second):
				}
				if st, err = c.ConnectHubs(ctx); err != nil {
					return err
				}
				if st.Adding == nil || st.Adding.ApproveURL != adding.ApproveURL {
					break
				}
				if st.Adding.Error != "" {
					return errors.New(st.Adding.Error)
				}
			}
			for _, h := range st.Hubs {
				if pool.SameHub(h.URL, adding.URL) {
					_, _ = fmt.Fprintf(out, "%s is on your account.\n", h.Name)
					switch {
					case h.Error != "":
						_, _ = fmt.Fprintf(out, "This computer couldn't get its pools yet: %s\n", h.Error)
					case len(h.Pools) > 0:
						_, _ = fmt.Fprintf(out, "Agents can go to %s%s from here, and from your other computers in a few minutes.\n", pool.PoolPrefix, strings.Join(h.Pools, ", "+pool.PoolPrefix))
					}
					return nil
				}
			}
			return errors.New("the hub wasn't added")
		},
	}
	add.Flags().StringVar(&name, "name", "", "what your account calls the hub, and its pools are named after (default: its host)")
	add.Flags().BoolVar(&noBrowser, "no-browser", false, "only print the link; don't open a browser")

	list := &cobra.Command{
		Use:   "list",
		Short: "List the hubs on your account, and their pools here",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			st, err := c.ConnectHubs(cmd.Context())
			if err != nil {
				return err
			}
			printConnectHubs(cmd.OutOrStdout(), st)
			return nil
		},
	}

	remove := &cobra.Command{
		Use:   "remove <hub>",
		Short: "Take a hub off your account, for every computer on it",
		Long: `Takes a hub off your account, by its name, address or ID. The hub ends the pool
token of every computer on the account, and what they placed there with it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			st, err := c.ConnectHubs(cmd.Context())
			if err != nil {
				return err
			}
			h, err := connectHubNamed(st, args[0])
			if err != nil {
				return err
			}
			if _, err := c.RemoveConnectHub(cmd.Context(), h.ID); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s is off your account.\n", h.Name)
			return nil
		},
	}
	cmd.AddCommand(add, list, remove)
	return cmd
}

// connectHubNamed is the account's hub a person means: by its ID, name or
// address.
func connectHubNamed(st api.ConnectHubs, named string) (api.ConnectHub, error) {
	var found []api.ConnectHub
	var names []string
	for _, h := range st.Hubs {
		names = append(names, h.Name)
		_, host, _ := strings.Cut(h.URL, "://")
		if h.ID == named || strings.EqualFold(h.Name, named) || strings.EqualFold(host, named) || pool.SameHub(h.URL, named) {
			found = append(found, h)
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return api.ConnectHub{}, fmt.Errorf("%q is more than one hub: name it by its address", named)
	case st.Unsupported != "":
		return api.ConnectHub{}, errors.New(st.Unsupported)
	case len(names) == 0:
		return api.ConnectHub{}, errors.New("there is no hub on your account")
	}
	return api.ConnectHub{}, fmt.Errorf("no hub on your account is called %q: there are %s", named, strings.Join(names, ", "))
}

func printConnectHubs(w io.Writer, st api.ConnectHubs) {
	switch {
	case st.Unsupported != "":
		_, _ = fmt.Fprintln(w, st.Unsupported)
	case len(st.Hubs) == 0 && st.Error == "":
		_, _ = fmt.Fprintln(w, "No hub is on your account: agentbox connect hub add https://hub.example.com")
	}
	if len(st.Hubs) > 0 {
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "NAME\tADDRESS\tSTATE\tPOOLS HERE")
		for _, h := range st.Hubs {
			state := "on"
			if !h.Online {
				state = "not answering (see below)"
			}
			pools := "-"
			if len(h.Pools) > 0 {
				pools = strings.Join(h.Pools, ", ")
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", h.Name, h.URL, state, pools)
		}
		_ = tw.Flush()
		for _, h := range st.Hubs {
			if h.Error != "" {
				_, _ = fmt.Fprintf(w, "%s: %s\n", h.Name, h.Error)
			}
		}
	}
	if st.Adding != nil && st.Adding.Error == "" {
		_, _ = fmt.Fprintf(w, "%s waits to be allowed: %s\n", st.Adding.Name, st.Adding.ApproveURL)
	}
	if st.Error != "" {
		_, _ = fmt.Fprintf(w, "The account's hubs couldn't be read just now: %s\n", st.Error)
	}
}
