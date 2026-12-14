package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

func newHooksCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "hooks",
		Aliases: []string{"hook"},
		Short:   "Calls to a connector's tool before an agent is created or after it is retired",
		Long: `A hook is a call AgentBox makes itself to one of a project's connectors' tools
(agentbox connector list): before_create, before each agent is created (open a
ticket for its task), or after_retire, after one is retired, stopped or
destroyed (close it). Every way of creating an agent runs them. A failed hook
doesn't stop anything, except a --required before_create one, which refuses
the create. A hook is addressed by its name or id.

The arguments are a JSON template, with {{title}}-style variables of the agent;
after_retire ones read a before_create hook's result as {{before.<name>}}.
Give them with --args '<json>', or --args-file <path> (- for stdin).

    agentbox hooks create web linear-ticket --event before_create --connector linear \
        --tool create_issue --args '{"title":"{{title}}","description":"{{task}}"}' --required
    agentbox hooks test web linear-ticket --agent agent-3 --call
The project's chat makes them too, with its hooks tool.`,
	}
	cmd.AddCommand(newHooksListCmd(a), newHooksShowCmd(a), newHooksCreateCmd(a), newHooksEditCmd(a),
		newHooksDeleteCmd(a), newHooksTestCmd(a))
	return cmd
}

func printJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func newHooksListCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list <project>",
		Aliases: []string{"ls"},
		Short:   "List a project's hooks, in the order they run",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			list, err := c.Hooks(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if asJSON {
				if list == nil {
					list = []api.Hook{}
				}
				return printJSON(cmd, list)
			}
			out := cmd.OutOrStdout()
			if len(list) == 0 {
				_, _ = fmt.Fprintf(out, "%s has no hooks. Add one with: agentbox hooks create %s <name> --event before_create --connector <connector> --tool <tool>\n", args[0], args[0])
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "NAME\tEVENT\tTOOL\tREQUIRED\tTIMEOUT\tLAST RUN\tRUNS\tFAILED")
			for _, h := range list {
				req := "no"
				if h.Required {
					req = "yes"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s/%s\t%s\t%ds\t%s\t%d\t%d\n", h.Name, h.Event, h.Connector, h.Tool, req, h.TimeoutSeconds, lastHookRun(h.LastRun), h.Runs, h.Failed)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the hooks as JSON")
	return cmd
}

func lastHookRun(r *api.HookRun) string {
	if r == nil {
		return "never"
	}
	s := r.At.Local().Format(time.DateTime)
	if r.OK {
		return s + " ok"
	}
	return s + " failed"
}

func newHooksShowCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show <project> <hook>",
		Short: "Show one hook, its arguments template and last run",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			list, err := c.Hooks(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			for _, h := range list {
				if h.ID != args[1] && h.Name != args[1] {
					continue
				}
				if asJSON {
					return printJSON(cmd, h)
				}
				out := cmd.OutOrStdout()
				_, _ = fmt.Fprintf(out, "%s (id %s)\nevent:     %s\ncalls:     %s's %s\nrequired:  %t\ntimeout:   %ds\n", h.Name, h.ID, h.Event, h.Connector, h.Tool, h.Required, h.TimeoutSeconds)
				if h.When != "" {
					_, _ = fmt.Fprintf(out, "when:      %s\n", h.When)
				}
				_, _ = fmt.Fprintf(out, "runs:      %d, %d failed\narguments: %s\n", h.Runs, h.Failed, h.Arguments)
				if r := h.LastRun; r != nil {
					_, _ = fmt.Fprintf(out, "last run:  %s", lastHookRun(r))
					if r.Agent != "" {
						_, _ = fmt.Fprintf(out, " for %s", r.Agent)
					}
					if r.Test {
						_, _ = fmt.Fprint(out, " (a test)")
					}
					if r.Error != "" {
						_, _ = fmt.Fprintf(out, ": %s", r.Error)
					}
					_, _ = fmt.Fprintln(out)
				}
				return nil
			}
			return fmt.Errorf("%s has no hook %q: agentbox hooks list %s shows them", args[0], args[1], args[0])
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the hook as JSON")
	return cmd
}

// maxHookArgs is the most a hook's arguments may be, read from a file or stdin.
const maxHookArgs = 1 << 20

// hookFlags are the fields create and edit share.
type hookFlags struct {
	event, connector, tool, args, argsFile, when string
	timeout                                      int
	required                                     bool
}

func (h *hookFlags) add(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&h.event, "event", "", "when it runs: before_create or after_retire")
	f.StringVar(&h.connector, "connector", "", "the connector whose tool it calls")
	f.StringVar(&h.tool, "tool", "", "the tool it calls")
	f.StringVar(&h.args, "args", "", "the arguments, a JSON template")
	f.StringVar(&h.argsFile, "args-file", "", "read the arguments from this file (- for stdin)")
	f.StringVar(&h.when, "when", "", `run only when vars.<name> is set, or !vars.<name> is not ("" clears it)`)
	f.IntVar(&h.timeout, "timeout", 0, "seconds one call may take")
	f.BoolVar(&h.required, "required", false, "a failing before_create hook refuses the create (--required=false clears it)")
}

// request builds the request from the flags the user gave.
func (h *hookFlags) request(cmd *cobra.Command) (api.HookRequest, error) {
	var req api.HookRequest
	fl := cmd.Flags()
	for _, f := range []struct {
		name string
		into **string
		val  *string
	}{{"event", &req.Event, &h.event}, {"connector", &req.Connector, &h.connector}, {"tool", &req.Tool, &h.tool}, {"when", &req.When, &h.when}} {
		if fl.Changed(f.name) {
			*f.into = f.val
		}
	}
	if fl.Changed("required") {
		req.Required = &h.required
	}
	if fl.Changed("timeout") {
		req.TimeoutSeconds = &h.timeout
	}
	if fl.Changed("args") && fl.Changed("args-file") {
		return req, errors.New("give --args or --args-file, not both")
	}
	text := h.args
	if fl.Changed("args-file") {
		var b []byte
		var err error
		if h.argsFile == "-" {
			b, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), maxHookArgs+1))
		} else {
			b, err = os.ReadFile(h.argsFile)
		}
		if err != nil {
			return req, err
		}
		if len(b) > maxHookArgs {
			return req, fmt.Errorf("the arguments are over %d bytes", maxHookArgs)
		}
		text = string(b)
	}
	if fl.Changed("args") || fl.Changed("args-file") {
		text = strings.TrimSpace(text)
		if !json.Valid([]byte(text)) {
			return req, errors.New("the arguments aren't valid JSON")
		}
		req.Arguments = &text
	}
	return req, nil
}

func newHooksCreateCmd(a *app) *cobra.Command {
	var hf hookFlags
	cmd := &cobra.Command{
		Use:   "create <project> <name>",
		Short: "Make a hook",
		Long: `The name is lowercase-with-dashes, like linear-ticket; after_retire hooks read
its result as {{before.<name>}}. --event, --connector and --tool are required.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := hf.request(cmd)
			if err != nil {
				return err
			}
			if hf.event == "" || hf.connector == "" || hf.tool == "" {
				return errors.New("--event, --connector and --tool are required")
			}
			req.Name = &args[1]
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			h, err := c.AddHook(cmd.Context(), args[0], req)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Created %s.\nTest it before you rely on it: agentbox hooks test %s %s\n", describeHook(h), args[0], h.Name)
			return nil
		},
	}
	hf.add(cmd)
	return cmd
}

func newHooksEditCmd(a *app) *cobra.Command {
	var hf hookFlags
	var rename string
	cmd := &cobra.Command{
		Use:   "edit <project> <hook>",
		Short: "Change a hook; what you leave out stays",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := hf.request(cmd)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("name") {
				req.Name = &rename
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			h, err := c.UpdateHook(cmd.Context(), args[0], args[1], req)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Changed "+describeHook(h))
			return nil
		},
	}
	hf.add(cmd)
	cmd.Flags().StringVar(&rename, "name", "", "rename it")
	return cmd
}

func newHooksDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <project> <hook>",
		Aliases: []string{"rm", "remove"},
		Short:   "Delete a hook",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if err := c.RemoveHook(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deleted %s.\n", args[1])
			return nil
		},
	}
}

func newHooksTestCmd(a *app) *cobra.Command {
	var agent, pr string
	var before, vars []string
	var call, asJSON bool
	cmd := &cobra.Command{
		Use:   "test <project> <hook>",
		Short: "Render a hook's arguments for a sample agent, or make the real call",
		Long: `Without --call only the arguments are rendered, and nothing is called. The
sample is --agent's facts, or made-up ones. --before name=json stands in for a
before_create hook's result, for an after_retire hook; --var name=value sets
one of the agent's hook variables.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := api.HookTestRequest{Agent: agent, PRURL: pr, Call: call}
			var err error
			if req.Before, err = keyValues("--before", before); err != nil {
				return err
			}
			if req.Vars, err = keyValues("--var", vars); err != nil {
				return err
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			run, err := c.TestHook(cmd.Context(), args[0], args[1], req)
			if err != nil {
				return err
			}
			if asJSON {
				err = printJSON(cmd, run)
			} else {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), describeHookTest(run))
			}
			if err == nil && !run.OK {
				// The daemon answers 200 for a test that failed: say so to a script.
				return exitCodeError(1)
			}
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&agent, "agent", "", "use this existing agent's facts as the sample")
	f.StringArrayVar(&before, "before", nil, "a before_create hook's result, name=json (repeatable)")
	f.StringArrayVar(&vars, "var", nil, "a hook variable, name=value (repeatable)")
	f.StringVar(&pr, "pr", "", "the sample's pull request URL")
	f.BoolVar(&call, "call", false, "make the real call to the connector's tool")
	f.BoolVar(&asJSON, "json", false, "print the run as JSON")
	return cmd
}

// keyValues reads repeated name=value flags.
func keyValues(flag string, in []string) (map[string]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	for _, kv := range in {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%s wants name=value, not %q", flag, kv)
		}
		out[k] = v
	}
	return out, nil
}
