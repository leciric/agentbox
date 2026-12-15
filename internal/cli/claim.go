package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// newClaimCmd is agentbox claim: what an agent says its work does, one
// checkable sentence each, which the review is built around (L1 of the Case
// Review). Media names the claims it proves with --claim <id>.
func newClaimCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "claim",
		Short: "Say what the agent's work does, one claim at a time, for its review",
		Long: `A claim is one thing the work does, in a sentence a reviewer can check: "Settings' tabs wrap
at 800x600". Give each a short id and take its proof with --claim <id> on agentbox media
(screenshot, record, add), with --focus on a screenshot for the part that shows it. The review
lists the claims first, as written, each with its proof, and the finish reviewer checks them.
Inside an agent, leave out the agent: the commands work on its own claims.`,
	}
	cmd.AddCommand(newClaimAddCmd(a), newClaimListCmd(a), newClaimRmCmd(a))
	return cmd
}

func newClaimAddCmd(a *app) *cobra.Command {
	var kind string
	cmd := &cobra.Command{
		Use:   `add [agent] <id> "<text>"`,
		Short: "Add a claim, or rewrite the one with this id",
		Example: `  agentbox claim add tabs-wrap "Settings' tabs wrap onto two rows at 800x600" --kind visual
  agentbox media screenshot --name tabs-after --after --claim tabs-wrap --focus "[role=tablist]"`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, rest := splitRef(args, 2)
			if len(rest) < 2 {
				return errors.New(`usage: agentbox claim add [agent] <id> "<text>"`)
			}
			c, err := a.scopedClient(cmd, ref)
			if err != nil {
				return err
			}
			claim, err := c.AddClaim(cmd.Context(), ref, api.AddClaimRequest{ID: rest[0], Text: strings.Join(rest[1:], " "), Kind: kind})
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Claimed %s: %s\nProve it with --claim %s on agentbox media screenshot, record or add.\n", claim.ID, claim.Text, claim.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "visual (something people see), behaviour (something that happens when used) or code")
	return cmd
}

func newClaimListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "list [agent]",
		Aliases: []string{"ls"},
		Short:   "List the claims, oldest first",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := optionalRef(args)
			c, err := a.scopedClient(cmd, ref)
			if err != nil {
				return err
			}
			claims, err := c.Claims(cmd.Context(), ref)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(claims) == 0 {
				_, _ = fmt.Fprintln(out, `No claims yet: agentbox claim add <id> "<what the work does>"`)
				return nil
			}
			for _, cl := range claims {
				kind := ""
				if cl.Kind != "" {
					kind = " (" + cl.Kind + ")"
				}
				_, _ = fmt.Fprintf(out, "%s%s: %s\n", cl.ID, kind, cl.Text)
			}
			return nil
		},
	}
}

func newClaimRmCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "rm [agent] <id>",
		Aliases: []string{"remove"},
		Short:   "Take a claim back",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, rest := splitRef(args, 1)
			if len(rest) != 1 {
				return errors.New("usage: agentbox claim rm [agent] <id>")
			}
			c, err := a.scopedClient(cmd, ref)
			if err != nil {
				return err
			}
			if err := c.RemoveClaim(cmd.Context(), ref, rest[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Took back %s.\n", rest[0])
			return nil
		},
	}
}
