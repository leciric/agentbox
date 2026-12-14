package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"agentbox/hub/internal/hub"
	"agentbox/hubapi"
)

// newPoolCmd manages the agent pool from the hub's machine, with the hub's
// --db, as agentbox-hub link does: the tokens users and runner pods use, and
// what is queued. The hub's page does the same for its owner.
func newPoolCmd(db, publicURL *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pool",
		Short: "Manage the agent pool: pool tokens for users, runner secrets for the pods, and the queue",
		Long: `A hub brokers a Kubernetes agent pool: a user's AgentBox places agents with a
pool token, and runner pods, which KEDA starts while placements are queued,
claim them with the pool's runner secret. The hub never calls Kubernetes.

Run these on the hub's machine, with the hub's --db. The hub's page
(/hub/, signed in as its owner) does the same.`,
	}
	hubURL := func() string {
		return strings.TrimRight(cmp.Or(*publicURL, os.Getenv("AGENTBOX_HUB_URL"), "<this hub's address>"), "/")
	}

	token := &cobra.Command{
		Use:   "token <label>",
		Short: "Make a pool token for a user's AgentBox, which places agents on the pool",
		Long: `Makes a pool token and prints it, once. The label says whose it is, like
ana-laptop: the hub shows it beside their placements. Each token sees and
ends only the placements it made; agentbox-hub pool revoke ends them all.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openStore(cmd.Context(), *db)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			t, secret, err := hub.NewPoolToken(cmd.Context(), store, hubapi.PoolTokenUser, args[0], "")
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "A pool token for %s (%s). It is shown once:\n\n  %s\n\n", t.Label, t.ID, secret)
			_, _ = fmt.Fprintf(out, "Give it to them with the hub's address. On their machine, AgentBox connects\nto the pool with (pasting the token when it waits for it):\n\n  agentbox pool connect <name> %s --token-stdin\n", hubURL())
			return nil
		},
	}

	runnerSecret := &cobra.Command{
		Use:   "runner-secret [label]",
		Short: "Make a runner secret, which the pool's runner pods claim placements with",
		Long: `Makes a runner secret and prints it, once. Every runner pod of the pool
needs it, in $AGENTBOX_RUNNER_SECRET from a Kubernetes Secret, and KEDA's
metrics-api scaler sends it as its bearer token to read ` + hubapi.PathPoolPending + `.

To change it, make another, put it in the Secret, and revoke the old one:
runners that claimed already keep their placements.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openStore(cmd.Context(), *db)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			t, secret, err := hub.NewPoolToken(cmd.Context(), store, hubapi.PoolTokenRunner, strings.Join(args, ""), "")
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "A runner secret, %s (%s). It is shown once:\n\n  %s\n\n", t.Label, t.ID, secret)
			_, _ = fmt.Fprintf(out, "Put it in the Kubernetes Secret the runner pods and KEDA read, for instance:\n\n  kubectl create secret generic agentbox-runner --from-literal=secret=<the secret>\n\nThe pods reach the hub at %s, and KEDA reads %s%s.\n", hubURL(), hubURL(), hubapi.PathPoolPending)
			return nil
		},
	}

	list := &cobra.Command{
		Use:   "tokens",
		Short: "List the pool tokens and runner secrets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := openStore(cmd.Context(), *db)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			tokens, err := store.PoolTokens(cmd.Context())
			if err != nil {
				return err
			}
			if len(tokens) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No pool tokens or runner secrets: make one with agentbox-hub pool token <label> or agentbox-hub pool runner-secret.")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "ID\tKIND\tLABEL\tMADE\tLAST USED")
			for _, t := range tokens {
				kind := "pool token"
				if t.Kind == hubapi.PoolTokenRunner {
					kind = "runner secret"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t.ID, kind, t.Label, ago(t.CreatedAt), ago(t.LastUsedAt))
			}
			return w.Flush()
		},
	}

	revoke := &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke a pool token or a runner secret; a pool token's placements end with it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openStore(cmd.Context(), *db)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			t, ended, err := hub.RevokePoolToken(cmd.Context(), store, args[0])
			if errors.Is(err, hub.ErrNotFound) {
				return fmt.Errorf("no pool token or runner secret has the ID %s: agentbox-hub pool tokens lists them", args[0])
			} else if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Revoked %s (%s).", t.ID, t.Label)
			if len(ended) > 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), " Ended its %d placements: a running hub closes their runners' tunnels within a minute, and the runners push their work and exit.", len(ended))
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout())
			return nil
		},
	}

	queue := &cobra.Command{
		Use:   "queue",
		Short: "List the placements that haven't ended, and those that ended today",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := openStore(cmd.Context(), *db)
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			all, err := store.PoolQueue(cmd.Context(), time.Now().Add(-24*time.Hour))
			if err != nil {
				return err
			}
			printQueue(cmd.OutOrStdout(), all)
			return nil
		},
	}
	cmd.AddCommand(token, runnerSecret, list, revoke, queue)
	return cmd
}

// printQueue lists placements. What is claimed may be connected: whose
// tunnel is up only the running hub knows, so this says when it last was.
func printQueue(out io.Writer, all []hub.QueuedPlacement) {
	if len(all) == 0 {
		_, _ = fmt.Fprintln(out, "Nothing queued, running or ended today.")
		return
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tSTATUS\tFOR\tTOKEN\tRUNNER\tQUEUED")
	for _, p := range all {
		status := p.Status
		switch {
		case p.Status == hubapi.PoolClaimed && !p.ConnectedAt.IsZero():
			status = "claimed, connected " + ago(p.ConnectedAt)
		case p.Status == hubapi.PoolQueued && time.Since(p.CreatedAt) > hubapi.PoolWaitingAfter:
			status = "queued, waiting for a machine"
		case p.Error != "":
			status += ": " + p.Error
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", p.ID, status, cmp.Or(p.Label, p.Branch), cmp.Or(p.TokenLabel, "(revoked)"), cmp.Or(p.Runner, "-"), ago(p.CreatedAt))
	}
	_ = w.Flush()
}

// ago says how long ago t was, roughly.
func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := time.Since(t)
	switch {
	case d < 90*time.Second:
		return "just now"
	case d < 90*time.Minute:
		return fmt.Sprintf("%d min ago", int(d.Minutes()+0.5))
	case d < 36*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()+0.5))
	}
	return t.Local().Format(time.DateOnly)
}
