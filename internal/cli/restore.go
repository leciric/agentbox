package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// restoreLong is agentbox restore's help: a past agent, or a snapshot.
const restoreLong = `With one argument, restore brings back a past agent — one destroyed, retired
or removed by cleanup — under its own name: a new machine, its worktree on its
branch with any uncommitted work it had, and its chat as it was, which a new
session of its AI tool is handed. The agent is project/agent, or just its name
when only one past agent has it.

Its work is looked for, in this order: its branch in this repository; the WIP
ref kept when it was removed (its uncommitted files); its worktree, while it is
still in the worktree trash; then every remote, origin first, for its branch
and its WIP ref. The newest commit found is where its branch starts. When none
of its work is left anywhere, restore says so and changes nothing.

With two, restore puts a live agent back to one of its snapshots: machine,
branch and files.`

// restorePast restores the past agent arg names.
func restorePast(cmd *cobra.Command, a *app, arg string) error {
	start := time.Now()
	c, err := a.client(cmd)
	if err != nil {
		return err
	}
	ref, err := pastRef(cmd.Context(), c, arg)
	if err != nil {
		return err
	}
	j, err := c.RestoreArchived(cmd.Context(), ref)
	if err != nil {
		return err
	}
	return finishAgentJob(cmd, c, j, start)
}

// pastRef is the past agent arg names: project/agent as it is, or a bare name
// when exactly one past agent has it.
func pastRef(ctx context.Context, c *api.Client, arg string) (string, error) {
	if strings.Contains(arg, "/") {
		return arg, nil
	}
	past, err := c.ArchivedAgents(ctx, api.ArchivedOptions{Query: arg})
	if err != nil {
		return "", err
	}
	var refs []string
	for _, p := range past {
		if p.Name == arg {
			refs = append(refs, p.Ref)
		}
	}
	switch len(refs) {
	case 0:
		return "", fmt.Errorf("no past agent is named %s: agentbox past list shows them", arg)
	case 1:
		return refs[0], nil
	}
	return "", fmt.Errorf("%d past agents are named %s (%s): name one as project/agent", len(refs), arg, strings.Join(refs, ", "))
}
