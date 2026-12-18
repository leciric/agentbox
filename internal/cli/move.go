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
		Use:   "move <project/agent> --to <local|pool:NAME|AGENTBOX>",
		Short: "Move an agent to another machine, where it carries on from where it was",
		Long: `Move an agent between this machine and a pool, or to another AgentBox paired
with this one, where it carries on from where it was: a turn the move cuts
short continues there.

` + movedTravels + `

To a paired AgentBox (one whose link this AgentBox pasted, in Settings → Other AgentBoxes),
name it as Settings → Other AgentBoxes does, or by its ID. It must have turned on "May send
agents here" for this AgentBox, and share the agent's project (the same GitHub
repository) with it. The agent goes with its chat, timeline, checkpoints, pull
request watch and review, runs there on that AgentBox's AI accounts and GitHub
login, and is a past agent here. Only an agent on this machine goes; one on a
pool moves here first.

An agent another of your computers runs, in a project synced with it ("Sync with
my computers"), continues here with --to local, by its name there or its ID,
even with that computer off: from the copy of it sync last brought, and its
branch and work in progress as last pushed to GitHub. When that computer is
back, it stops its copy and pushes any work it had that didn't come along.`,
		Example: `  agentbox move pawly/agent-01 --to pool:aks
  agentbox move pawly/agent-01 --to local
  agentbox move pawly/agent-01 --to "Ana's laptop"
  agentbox move pawly/agt_7f3a --to local   # an agent from another of your computers`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(to) == "" {
				return fmt.Errorf("--to is required: local, pool:<name>, or a paired AgentBox")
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
	cmd.Flags().StringVar(&to, "to", "", `where: "local" for this machine, "pool:<name>", or a paired AgentBox by name or ID`)
	return cmd
}

// describeMove says in a line or two how a move went.
func describeMove(agent string, res api.MoveResult) string {
	var b strings.Builder
	if res.AgentBox != "" {
		fmt.Fprintf(&b, "%s moved to %s, where it is %s, on %s with its work in progress. It is a past agent here.", agent, res.AgentBox, res.Ref, short(res.Head))
	} else {
		fmt.Fprintf(&b, "%s moved from %s to %s, on %s with its work in progress.", agent, res.From, res.To, short(res.Head))
	}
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
