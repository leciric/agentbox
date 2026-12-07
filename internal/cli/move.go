package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// movedTravels is what does and doesn't come along when an agent moves.
const movedTravels = `Its branch, its worktree (uncommitted changes and untracked files included,
ignored files not), its conversation and, for Claude Code, its session come
along. Running processes, Docker containers, anything outside the worktree, and
its desktop don't.`

func newMoveCmd(a *app) *cobra.Command {
	var to string
	cmd := &cobra.Command{
		Use:   "move <project/agent> --to <local|pool:NAME>",
		Short: "Move an agent to another machine, where it carries on from where it was",
		Long: `Move an agent between this machine and a pool, where it carries on from where
it was: a turn the move cuts short continues there.

` + movedTravels,
		Example: `  agentbox move pawly/agent-01 --to pool:aks
  agentbox move pawly/agent-01 --to local`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(to) == "" {
				return fmt.Errorf("--to is required: local, or pool:<name>")
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			j, err := c.Move(cmd.Context(), args[0], api.MoveRequest{To: to})
			if err != nil {
				return err
			}
			final, err := waitJob(cmd, c, j)
			if err != nil {
				return err
			}
			var res api.MoveResult
			if err := json.Unmarshal(final.Result, &res); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), describeMove(args[0], res))
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", `where: "local" for this machine, or "pool:<name>"`)
	return cmd
}

// describeMove says in a line or two how a move went.
func describeMove(agent string, res api.MoveResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s moved from %s to %s, on %s with its work in progress.", agent, res.From, res.To, short(res.Head))
	if res.SessionCarried {
		b.WriteString(" Its session came along.")
	} else {
		b.WriteString(" Its chat starts a new session there, told the conversation.")
	}
	if res.Resumed {
		b.WriteString(" The turn the move cut short carries on there.")
	}
	return b.String()
}
