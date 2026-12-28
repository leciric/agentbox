package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// AgentBox Connect: agentbox connect.

func newConnectCmd(a *app) *cobra.Command {
	var service, name string
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "connect",
		Short: "Sign this computer in to AgentBox Connect, to reach it from your phone and other computers",
		Long: `Sign this computer in to your AgentBox Connect account, so the phones and
computers signed in to the same account reach it from anywhere: no hub of your
own, no QR code, nothing to open on your router.

It prints a link and a code. Open the link on any device, sign in with GitHub or
Google, and check the code matches before you approve. This computer then gets an
address of its own, like https://ab-1a2b3c4d5e.useagentbox.dev, through a Cloudflare
Tunnel; the sign-in service is never in between your devices and this computer.

Signing in on the phone's AgentBox app with the same account is all it takes
there. Pairing with a QR code (agentbox phone) keeps working without an account.

A team's own hub is an AgentBox Connect service too: --service https://hub.example.com
signs in with the hub's accounts (Microsoft, GitHub), and this computer is reached
through the hub instead of a Cloudflare Tunnel.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			st, err := c.Connect(ctx)
			if err != nil {
				return err
			}
			if st.Linked {
				printConnectStatus(out, st)
				return nil
			}
			if st, err = c.LinkConnect(ctx, api.ConnectLinkRequest{Service: service, Name: name}); err != nil {
				return err
			}
			if st.Link == nil {
				return errors.New("AgentBox Connect didn't start a sign-in")
			}
			_, _ = fmt.Fprintf(out, "To link this computer, open\n\n  %s\n\nand check the code is\n\n  %s\n\n", st.Link.VerificationURI, st.Link.UserCode)
			if !noBrowser {
				openBrowser(cmd, st.Link.VerificationURI)
			}
			_, _ = fmt.Fprintln(out, "Waiting for you to approve it… (Ctrl+C to stop)")
			st, err = waitConnect(ctx, c, func(st api.ConnectStatus) bool {
				return st.Linked || st.Link == nil || st.Link.Error != ""
			})
			if err != nil {
				if ctx.Err() != nil {
					_ = c.CancelConnectLink(context.Background())
				}
				return err
			}
			if !st.Linked {
				if st.Link != nil && st.Link.Error != "" {
					return errors.New(st.Link.Error)
				}
				return errors.New("the sign-in was stopped")
			}
			_, _ = fmt.Fprintf(out, "Linked to %s.\n", connectAccountLabel(st.Account))
			st, _ = waitConnect(ctx, c, func(st api.ConnectStatus) bool { return st.Tunnel == "running" || st.Tunnel == "failed" }, 90*time.Second)
			printConnectStatus(out, st)
			return nil
		},
	}
	cmd.Flags().StringVar(&service, "service", "", "the AgentBox Connect service, or a hub's address (default https://connect.useagentbox.dev, or $AGENTBOX_CONNECT_URL)")
	cmd.Flags().StringVar(&name, "name", "", "what your devices list this computer as (default: its hostname)")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "only print the link; don't open a browser")

	var asJSON bool
	status := &cobra.Command{
		Use:   "status",
		Short: "Show whether this computer is signed in to AgentBox Connect, and its address",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			st, err := c.Connect(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(st)
			}
			printConnectStatus(cmd.OutOrStdout(), st)
			return nil
		},
	}
	status.Flags().BoolVar(&asJSON, "json", false, "print the status as JSON")

	logout := &cobra.Command{
		Use:     "logout",
		Aliases: []string{"sign-out", "unlink"},
		Short:   "Sign this computer out of AgentBox Connect: its address goes, and the sessions of devices that came through Connect end",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			st, err := c.UnlinkConnect(cmd.Context())
			if err != nil {
				return err
			}
			if st.Error != "" {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), st.Error)
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Signed out of AgentBox Connect.")
			return nil
		},
	}

	approve := &cobra.Command{
		Use:   "approve <code>",
		Short: "Let in a device waiting for approval, by the code it shows",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			st, err := c.ApproveConnect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Approved. %d device(s) approved on this computer.\n", len(st.Approved))
			return nil
		},
	}

	require := &cobra.Command{
		Use:       "require-approval on|off",
		Short:     "Make new devices wait for an approval on this computer before they connect",
		Long:      "With it on, a device signed in to your account connects only once you approve the code it shows, in Settings → Connect or with agentbox connect approve.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			var on bool
			switch args[0] {
			case "on":
				on = true
			case "off":
			default:
				return fmt.Errorf("%q: say on or off", args[0])
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if _, err := c.UpdateConnect(cmd.Context(), api.UpdateConnectRequest{RequireApproval: &on}); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "New devices need approval: %s.\n", args[0])
			return nil
		},
	}

	forget := &cobra.Command{
		Use:   "forget <key>",
		Short: "Forget an approved device and end its sessions here (its key, as status lists it)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			return c.RemoveConnectDevice(cmd.Context(), args[0])
		},
	}
	cmd.AddCommand(status, logout, approve, require, forget, newConnectHubCmd(a))
	return cmd
}

// waitConnect polls the status until done says so, ctx ends, or timeout
// (when given) passes.
func waitConnect(ctx context.Context, c interface {
	Connect(context.Context) (api.ConnectStatus, error)
}, done func(api.ConnectStatus) bool, timeout ...time.Duration) (api.ConnectStatus, error) {
	var deadline time.Time
	if len(timeout) > 0 {
		deadline = time.Now().Add(timeout[0])
	}
	for {
		st, err := c.Connect(ctx)
		if err != nil {
			return st, err
		}
		if done(st) || (!deadline.IsZero() && time.Now().After(deadline)) {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func connectAccountLabel(a *api.ConnectAccount) string {
	if a == nil {
		return "your account"
	}
	if a.Name != "" && a.Name != a.Email {
		return fmt.Sprintf("%s (%s)", a.Name, a.Email)
	}
	return a.Email
}

func printConnectStatus(w io.Writer, st api.ConnectStatus) {
	if !st.Linked {
		_, _ = fmt.Fprintln(w, "Not signed in to AgentBox Connect. Run agentbox connect to sign in.")
		if st.Link != nil && st.Link.Error == "" {
			_, _ = fmt.Fprintf(w, "A sign-in is waiting: open %s and approve %s.\n", st.Link.VerificationURI, st.Link.UserCode)
		}
		if st.Error != "" {
			_, _ = fmt.Fprintln(w, st.Error)
		}
		return
	}
	_, _ = fmt.Fprintf(w, "Signed in to AgentBox Connect as %s.\n", connectAccountLabel(st.Account))
	tunnel := st.Tunnel
	if st.TunnelError != "" {
		tunnel += ": " + st.TunnelError
	}
	_, _ = fmt.Fprintf(w, "Address:  %s (%s)\n", st.URL, tunnel)
	approval := "off"
	if st.RequireApproval {
		approval = "on"
	}
	_, _ = fmt.Fprintf(w, "New devices need approval: %s\n", approval)
	for _, p := range st.Pending {
		_, _ = fmt.Fprintf(w, "Waiting: %s, code %s (agentbox connect approve %s)\n", p.Name, p.Code, p.Code)
	}
	for _, d := range st.Approved {
		_, _ = fmt.Fprintf(w, "Approved: %s, key %s\n", d.Name, d.Key)
	}
	if st.Error != "" {
		_, _ = fmt.Fprintln(w, st.Error)
	}
	if strings.TrimSpace(st.Service) != "" && st.Service != "https://connect.useagentbox.dev" {
		_, _ = fmt.Fprintf(w, "Service:  %s\n", st.Service)
	}
}
