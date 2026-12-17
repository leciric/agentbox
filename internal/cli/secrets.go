package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"agentbox/internal/api"
)

// newSecretsCmd hands API keys and tokens to agents.
//
// A value never arrives as an argument, here or anywhere else: arguments land
// in your shell history and in `ps` for every process on the machine to read.
// It comes from stdin, or from a prompt that doesn't echo.
func newSecretsCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secrets",
		Short: "Give agents API keys and tokens",
		Long: `A secret is a name and a value. AgentBox stores it encrypted, and no command
or page reads the value back.

How it reaches the agents is up to you (agentbox secrets deliver):
  - mapped to a host: AgentBox adds it as a header to the agents' HTTPS requests
    to that host, from outside their machines. The value never enters them;
    their $NAME holds a stand-in. Known API keys (OPENAI_API_KEY and others)
    start mapped to their service.
  - in the environment: the value is a variable in the agents' machines, where
    anything they run can read it. Off unless you turn it on for that secret.
A secret with neither reaches no agent.

A project's secrets go to every agent of the project, including the ones you
make later. An agent's own secrets go to that agent alone.

The value is read from stdin, or asked for without echoing it. It is never
taken as an argument: that would leave it in your shell history and in ps.`,
	}
	cmd.AddCommand(newSecretsSetCmd(a), newSecretsListCmd(a), newSecretsDeliverCmd(a), newSecretsRemoveCmd(a))
	return cmd
}

func newSecretsSetCmd(a *app) *cobra.Command {
	var fromStdin bool
	cmd := &cobra.Command{
		Use:   "set <project | project/agent> NAME",
		Short: "Store a secret and write it into the agents that get it",
		Long: `Reads the value from stdin when stdin is a pipe or a file, and otherwise asks
for it without echoing it. --value-stdin always reads stdin.

  agentbox secrets set pawly OPENAI_API_KEY < key.txt
  pass show openai/key | agentbox secrets set pawly OPENAI_API_KEY --value-stdin
  agentbox secrets set pawly/agent-03 STRIPE_SECRET_KEY      # asks for the value

Setting a secret again replaces the value. Running agents get the new one
written in straight away; their shells and their AI tool see it the next time
they start.`,
		// A third argument is someone trying to pass the value. Saying why it
		// isn't taken matters more than a usage line: by the time this runs,
		// that value is already in the shell's history.
		Args: func(_ *cobra.Command, args []string) error {
			switch {
			case len(args) < 2:
				return errors.New("which secret? Pass a name: agentbox secrets set <project | project/agent> NAME")
			case len(args) > 2:
				return errors.New("a secret's value is never an argument: it would stay in your shell history and be readable in ps while this runs. Pipe it in instead (agentbox secrets set … NAME < key.txt), or leave it out to be asked for it")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			target, name := args[0], args[1]
			value, err := secretValue(cmd, name, fromStdin)
			if err != nil {
				return err
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			secret, err := c.SetSecret(cmd.Context(), target, name, value)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if secret.Scope == "project" {
				_, _ = fmt.Fprintf(out, "Stored %s for every agent of %s\n", secret.Name, secret.Project)
			} else {
				_, _ = fmt.Fprintf(out, "Stored %s for %s/%s\n", secret.Name, secret.Project, secret.Agent)
			}
			if len(secret.Agents) == 0 {
				_, _ = fmt.Fprintln(out, "No agent has it yet: the ones you make next do.")
			} else {
				_, _ = fmt.Fprintf(out, "Written into %s: %s\n", agentsWord(len(secret.Agents)), strings.Join(secret.Agents, ", "))
			}
			_, _ = fmt.Fprintf(out, "Delivered %s; the value can't be read back, here or in the app.\n", deliveryText(secret.Delivery))
			if secret.Delivery.Host == "" && !secret.Delivery.Env {
				_, _ = fmt.Fprintf(out, "Say how agents get it: agentbox secrets deliver %s %s --host <api host> --header Authorization --prefix 'Bearer '\n", target, secret.Name)
			}
			if secret.Warning != "" {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Note: %s\n", secret.Warning)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fromStdin, "value-stdin", false, "read the value from stdin, even when stdin is a terminal")
	// Deliberately no --value flag: see the package comment above.
	return cmd
}

func newSecretsListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list <project | project/agent>",
		Short: "List the secrets of a project, or the ones an agent has",
		Long: `Names, scopes and when each value was last set. Values are never listed.

A project lists its own secrets. An agent lists everything it has: its
project's secrets and its own, with the scope of each.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			secrets, err := c.Secrets(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(secrets) == 0 {
				_, _ = fmt.Fprintf(out, "No secrets for %s yet. Add one with: agentbox secrets set %s NAME\n", args[0], args[0])
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			_, _ = fmt.Fprintln(w, "NAME\tSCOPE\tUPDATED\tDELIVERED\tIN")
			for _, s := range secrets {
				_, _ = fmt.Fprintf(w, "$%s\t%s\t%s\t%s\t%s\n", s.Name, s.Scope, ago(s.UpdatedAt), deliveryText(s.Delivery), agentsIn(s))
			}
			return w.Flush()
		},
	}
}

func newSecretsDeliverCmd(a *app) *cobra.Command {
	var host, header, prefix string
	var env, noEnv, noHost bool
	cmd := &cobra.Command{
		Use:   "deliver <project | project/agent> NAME",
		Short: "Say how a secret reaches its agents: added to requests to a host, or in their environment",
		Long: `Maps a secret to an HTTPS host, so that AgentBox adds it as a header to the
agents' requests to that host from outside their machines, and the value never
enters them; or puts the value in their environment, where anything they run
can read it; or both. Flags you leave out keep what the secret had.

  agentbox secrets deliver pawly OPENAI_API_KEY --host api.openai.com --header Authorization --prefix 'Bearer '
  agentbox secrets deliver pawly ANTHROPIC_API_KEY --host api.anthropic.com --header x-api-key
  agentbox secrets deliver pawly NPM_TOKEN --env         # a value the agent's tools read themselves
  agentbox secrets deliver pawly NPM_TOKEN --no-env      # back out of the environment
  agentbox secrets deliver pawly OPENAI_API_KEY --no-host

Only HTTPS on port 443 is proxied, to the host by name. Running agents are
rewired at once.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			var d api.SecretDelivery
			found := false
			list, err := c.Secrets(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			for _, s := range list {
				if s.Name == args[1] && (!strings.Contains(args[0], "/") || s.Scope == "agent") {
					d, found = s.Delivery, true
				}
			}
			if !found {
				return fmt.Errorf("%s has no secret %s of its own: agentbox secrets list %s", args[0], args[1], args[0])
			}
			f := cmd.Flags()
			if f.Changed("host") {
				d.Host = host
			}
			if f.Changed("header") {
				d.Header = header
			}
			if f.Changed("prefix") {
				d.Prefix = prefix
			}
			if noHost {
				d.Host, d.Header, d.Prefix = "", "", ""
			}
			if env {
				d.Env = true
			}
			if noEnv {
				d.Env = false
			}
			secret, err := c.SetSecretDelivery(cmd.Context(), args[0], args[1], d)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s is delivered %s\n", secret.Name, deliveryText(secret.Delivery))
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "host", "", "the HTTPS host whose requests get the secret, like api.openai.com")
	cmd.Flags().StringVar(&header, "header", "", "the header it goes in, like Authorization or x-api-key")
	cmd.Flags().StringVar(&prefix, "prefix", "", "what goes before the value in the header, like 'Bearer '")
	cmd.Flags().BoolVar(&noHost, "no-host", false, "map it to no host")
	cmd.Flags().BoolVar(&env, "env", false, "put the value in the agents' environment, where anything they run can read it")
	cmd.Flags().BoolVar(&noEnv, "no-env", false, "take the value out of the agents' environment")
	cmd.MarkFlagsMutuallyExclusive("env", "no-env")
	cmd.MarkFlagsMutuallyExclusive("host", "no-host")
	return cmd
}

// deliveryText says how a secret reaches its agents.
func deliveryText(d api.SecretDelivery) string {
	var ways []string
	if d.Host != "" {
		ways = append(ways, fmt.Sprintf("to %s as %s", d.Host, d.Header))
	}
	if d.Env {
		ways = append(ways, "in the environment")
	}
	if len(ways) == 0 {
		return "to no agent"
	}
	return strings.Join(ways, ", and ")
}

func newSecretsRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "rm <project | project/agent> NAME",
		Aliases: []string{"remove"},
		Short:   "Forget a secret and take it out of the agents that have it",
		Long: `The variable leaves the agents that got it: their file is written again without
it, and their next shell and their AI tool no longer see it. A process that is
already running keeps the value it read at startup.

Removing a project's secret takes it out of every agent of the project. Removing
an agent's own leaves the project's, which the agent then gets instead.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if err := c.RemoveSecret(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed %s from %s\n", args[1], args[0])
			return nil
		},
	}
}

// secretValue reads a secret's value: stdin when it is a pipe or a file (or
// --value-stdin), and otherwise a prompt that doesn't echo. One trailing
// newline, which every pipe and editor adds, is dropped; nothing else is
// touched, so a value with spaces, quotes or its own newlines arrives whole.
func secretValue(cmd *cobra.Command, name string, fromStdin bool) (string, error) {
	if !fromStdin && term.IsTerminal(int(os.Stdin.Fd())) {
		value, err := readSecret(fmt.Sprintf("Value of %s (not shown): ", name))
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(value) == "" {
			return "", errors.New("no value: nothing was typed")
		}
		return value, nil
	}
	data, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return "", err
	}
	value := strings.TrimRight(string(data), "\r\n")
	if value == "" {
		return "", fmt.Errorf("no value for %s on stdin: pipe one in (pass show … | agentbox secrets set … --value-stdin), or run this in a terminal to be asked for it", name)
	}
	return value, nil
}

// agentsIn is the "IN" column: which agents hold a secret right now. A
// project's secret in many agents is counted rather than listed, because the
// answer people want from that column is "all of them".
func agentsIn(s api.Secret) string {
	switch {
	case len(s.Agents) == 0:
		return "no agent yet"
	case s.Scope == "project" && len(s.Agents) > 2:
		return agentsWord(len(s.Agents))
	}
	return strings.Join(s.Agents, ", ")
}

func agentsWord(n int) string {
	if n == 1 {
		return "1 agent"
	}
	return strconv.Itoa(n) + " agents"
}
