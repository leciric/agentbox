package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// newReviewCmd is agentbox review: an agent's side of its review. When the
// user sends work back with notes, the agent answers each with what it did,
// and the user reads the answers beside their notes in round two (L3 of the
// Case Review).
func newReviewCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Answer the notes the user sent the agent's work back with",
	}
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
