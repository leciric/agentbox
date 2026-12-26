package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// newPRSteeringCmd shows or changes who may steer a project's agents with a
// comment on their pull request.
func newPRSteeringCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "pr-steering <project> [on|off|add <login>|remove <login>]",
		Short: "Who may steer a project's agents from comments on their pull requests",
		Long: `Shows or changes which GitHub users may steer a project's agents by commenting
on an agent's open pull request. Off by default, with nobody listed.

A listed user's comment that begins with ` + api.PRSteerPrefix + ` reaches the agent as a message
from them: "` + api.PRSteerPrefix + ` rename the flag to --quiet". It starts the agent's machine if it
was stopped. It can't approve anything for you or answer what the agent asked
you, and everybody else's comments start nothing.

A comment doesn't count when it was edited, sent by email, written before the
setting was turned on or its author added, or left on a pull request from a
fork. GitHub accounts AgentBox is signed in to can't be listed: agents comment
as them, so their comments can't be told from yours.

Users are kept by GitHub's account number, so a renamed login stays listed and
whoever takes the old one isn't. It needs "Watch agents' pull requests" on.`,
		Args: cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ctx, project := cmd.Context(), args[0]
			var got api.PRSteering
			switch {
			case len(args) == 1:
				got, err = c.PRSteering(ctx, project)
			case len(args) == 2 && (args[1] == "on" || args[1] == "off"):
				got, err = c.SetPRSteering(ctx, project, args[1] == "on")
			case len(args) == 3 && args[1] == "add":
				got, err = c.AddPRSteerUser(ctx, project, args[2])
			case len(args) == 3 && args[1] == "remove":
				if got, err = c.PRSteering(ctx, project); err != nil {
					return err
				}
				login := strings.TrimPrefix(args[2], "@")
				var id int64
				for _, u := range got.Users {
					if strings.EqualFold(u.Login, login) {
						id = u.ID
					}
				}
				if id == 0 {
					return fmt.Errorf("%s isn't listed in %s", login, project)
				}
				got, err = c.RemovePRSteerUser(ctx, project, id)
			default:
				return fmt.Errorf("use on, off, add <login> or remove <login>")
			}
			if err != nil {
				return err
			}
			printPRSteering(cmd.OutOrStdout(), project, got)
			return nil
		},
	}
}

func printPRSteering(out io.Writer, project string, st api.PRSteering) {
	state := "off — comments on its agents' pull requests start nothing"
	if st.On {
		state = "on — a listed user's comment that begins with " + st.Prefix + " steers the agent"
	}
	_, _ = fmt.Fprintf(out, "%s: %s\n", project, state)
	if st.Problem != "" {
		_, _ = fmt.Fprintf(out, "It can't work here: %s\n", st.Problem)
	}
	if st.On && !st.Watching {
		_, _ = fmt.Fprintln(out, `Nothing steers while "Watch agents' pull requests" is off for this project.`)
	}
	if len(st.Users) == 0 {
		_, _ = fmt.Fprintln(out, "Nobody is listed.")
	}
	for _, u := range st.Users {
		_, _ = fmt.Fprintf(out, "  @%s (GitHub account %d), since %s\n", u.Login, u.ID, u.AddedAt.Local().Format("2 Jan 2006 15:04"))
	}
}
