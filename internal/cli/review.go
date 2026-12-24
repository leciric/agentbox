package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// newReviewCmd is agentbox review: what waits for the user's review, in the
// app's order, and an agent's side of its own. When the user sends work back
// with notes, the agent answers each with what it did, and the user reads the
// answers beside their notes in round two (L3 of the Case Review).
func newReviewCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "review [project]",
		Short: "List the work ready for review, riskiest first, or answer the notes on an agent's",
		Long: `Lists the agents that finished and wait for you to look at their work, with why each ranks
where it does: files that make tools run code, failing or flaky checks, what a reviewer
found, a big diff, weak proof. What couldn't be read counts as unknown, not as safe.
"agentbox review order newest" lists the newest first instead, here and in the app.`,
		Example: "  agentbox review\n  agentbox review pawly",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			project := ""
			if len(args) > 0 {
				project = args[0]
			}
			return printReviewQueue(cmd, c, project)
		},
	}
	cmd.AddCommand(&cobra.Command{
		Use:       "order <risk|newest>",
		Short:     "Choose the order of the work ready for review, in every client",
		Example:   "  agentbox review order newest",
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{api.ReviewByRisk, api.ReviewNewest},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if err := c.SetReviewOrder(cmd.Context(), args[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Work ready for review is listed %s now.\n", reviewOrderWords(args[0]))
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:     `answer [agent] <note> "<what you did>"`,
		Short:   "Say what you did about a note from the review, which the user reads beside it",
		Example: `  agentbox review answer 12 "Labels wrap now; the after screenshot shows pt-BR at 800x600"`,
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, rest := splitRef(args, 2)
			if len(rest) < 2 {
				return errors.New(`usage: agentbox review answer [agent] <note> "<what you did>"`)
			}
			note, err := strconv.ParseInt(strings.TrimPrefix(rest[0], "#"), 10, 64)
			if err != nil {
				return fmt.Errorf("%q isn't a note's number: the message with the notes gives each one's (Note 12: …)", rest[0])
			}
			c, err := a.scopedClient(cmd, ref)
			if err != nil {
				return err
			}
			if err := c.AnswerNote(cmd.Context(), ref, note, strings.Join(rest[1:], " ")); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Answered note %d.\n", note)
			return nil
		},
	})
	cmd.AddCommand(newReviewHeadlineCmd(a))
	return cmd
}

// newReviewHeadlineCmd is agentbox review headline: replacing the title and
// description the review opens on, which AgentBox makes once and keeps, when
// the work really changed since.
func newReviewHeadlineCmd(a *app) *cobra.Command {
	var title, description string
	var bullets []string
	cmd := &cobra.Command{
		Use:   "headline [agent] --title <title> --description <sentence>",
		Short: "Replace the title and description the review opens on, when the work really changed",
		Long: `AgentBox writes the review's title and description once, when the work first comes up for
review, and keeps them through later pushes and finishes. Replace them when what the work
does has really changed. The title is a short plain phrase (about 70 characters at most, no
trailing period); the description one plain sentence saying what changed for the user, with up
to three short --bullet lines only when one sentence isn't enough. Inside an agent, leave out
the agent: it sets its own.`,
		Example: `  agentbox review headline --title "Settings tabs wrap on small windows" \
    --description "Settings' tabs now wrap onto two rows instead of scrolling off at 800x600."`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := optionalRef(args)
			c, err := a.scopedClient(cmd, ref)
			if err != nil {
				return err
			}
			h, err := c.SetReviewHeadline(cmd.Context(), ref, api.SetReviewHeadlineRequest{Title: title, Description: description, Bullets: bullets})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "The review now reads:\n  %s\n  %s\n", h.Title, h.Description)
			for _, b := range h.Bullets {
				_, _ = fmt.Fprintf(out, "  - %s\n", b)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "a short plain phrase naming the change")
	cmd.Flags().StringVar(&description, "description", "", "one plain sentence saying what changed for the user")
	cmd.Flags().StringArrayVar(&bullets, "bullet", nil, "a short bullet under the sentence (at most 3, only when needed)")
	_ = cmd.MarkFlagRequired("title")
	_ = cmd.MarkFlagRequired("description")
	return cmd
}
