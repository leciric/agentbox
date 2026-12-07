package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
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
	return cmd
}
