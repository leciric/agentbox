package cli

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

func newInstructionsCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "instructions",
		Short: "What every agent and chat is told, in every project",
		Long: `Global instructions are written once and folded into the brief of every
agent and every project's chat, in every project, before the project's notes:
how you like work done, whatever the repository. A project's notes win where
the two disagree.

They are sent with every model call, so keep them short; they are capped.
Running agents and chats get a change at their next start.`,
	}
	cmd.AddCommand(newInstructionsGetCmd(a), newInstructionsSetCmd(a))
	return cmd
}

func newInstructionsGetCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "get",
		Short: "Print the global instructions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			in, err := c.Instructions(cmd.Context())
			if err != nil {
				return err
			}
			if in.Text == "" {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "No global instructions yet. Write some with: agentbox instructions set < instructions.md")
				return nil
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), in.Text)
			return nil
		},
	}
}

func newInstructionsSetCmd(a *app) *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Replace the global instructions with what comes in on stdin",
		Long: `Replaces the global instructions with what it reads from stdin:

    agentbox instructions set < instructions.md

An empty stdin is refused; clear them with --clear.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			var text string
			if !clear {
				piped, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				// Emptying them is a thing to do on purpose, not something an
				// empty pipe does by accident.
				if text = strings.TrimSpace(string(piped)); text == "" {
					return fmt.Errorf("nothing came in on stdin: pipe the instructions in (agentbox instructions set < instructions.md), or clear them with --clear")
				}
			}
			in, err := c.SetInstructions(cmd.Context(), text)
			if err != nil {
				return err
			}
			if in.Text == "" {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Cleared the global instructions.")
				return nil
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Saved the global instructions (%d of %d characters). New agents and chats start with them; running ones get them at their next start.\n",
				utf8.RuneCountInString(in.Text), in.Limit)
			return nil
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "remove the global instructions")
	return cmd
}
