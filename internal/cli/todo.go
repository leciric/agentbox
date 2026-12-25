package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// theChat is what a todo added by the lead is said to be added by.
const theChat = "the project's chat"

func newTodoCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "todo",
		Aliases: []string{"todos"},
		Short:   "A project's todo list",
		Long: `The same list as the app's Todos tab, which the project's chat keeps too. A todo
marked with spare is started by AgentBox itself when the week's Claude quota is
about to reset with some left (agentbox quota).`,
	}
	change := func(use, short string, req api.TodoRequest) *cobra.Command {
		return &cobra.Command{
			Use: use + " <project> <id>", Short: short, Args: cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := a.client(cmd)
				if err != nil {
					return err
				}
				t, err := c.UpdateTodo(cmd.Context(), args[0], args[1], req)
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), todoLine(t, theChat))
				return nil
			},
		}
	}
	yes, no := true, false
	cmd.AddCommand(newTodoListCmd(a), newTodoAddCmd(a),
		change("done", "Check a todo off", api.TodoRequest{Done: &yes}),
		change("reopen", "Put a todo back to do", api.TodoRequest{Done: &no}),
		change("spare", "Run a todo when there's quota to spare", api.TodoRequest{Spare: &yes}),
		change("unspare", "Take that mark off a todo", api.TodoRequest{Spare: &no}),
	)
	return cmd
}

func newTodoListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use: "list <project>", Aliases: []string{"ls"}, Short: "List a project's todos, in their order", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			list, err := c.Todos(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if len(list) == 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s has no todos. Add one with: agentbox todo add %s \"<what to do>\"\n", args[0], args[0])
				return nil
			}
			for _, t := range list {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), todoLine(t, theChat))
			}
			return nil
		},
	}
}

func newTodoAddCmd(a *app) *cobra.Command {
	var spare bool
	cmd := &cobra.Command{
		Use: "add <project> <text>", Short: "Add a todo at the end of the list", Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			t, err := c.AddTodo(cmd.Context(), args[0], strings.Join(args[1:], " "))
			if err == nil && spare {
				t, err = c.UpdateTodo(cmd.Context(), args[0], t.ID, api.TodoRequest{Spare: &spare})
			}
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Added. "+todoLine(t, theChat))
			return nil
		},
	}
	cmd.Flags().BoolVar(&spare, "spare", false, "run it when there's quota to spare")
	return cmd
}
