package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"agentbox/internal/api"
	"agentbox/internal/connectors"
	"agentbox/internal/hostcmd"
	"agentbox/internal/hostos"
)

// newConnectorCmd gives agents remote MCP servers — Notion, Linear, Figma… —
// signed in to once, here. The daemon keeps the sign-in and relays each
// agent's requests, so no token ever reaches an agent (internal/connectors).
func newConnectorCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "connector",
		Aliases: []string{"connectors"},
		Short:   "Give agents remote MCP servers, like Notion or Linear",
		Long: `A connector is a remote MCP server that agents get as tools. You sign in to it
once, in your browser; AgentBox keeps the sign-in on this machine, renews it,
and adds it to every request an agent makes. No token is ever written into an
agent.

A project's connectors go to every agent of the project. An agent's own go to
that agent alone, and replace a project connector of the same name.

  agentbox connector add pawly notion --url https://mcp.notion.com/mcp
  agentbox connector connect pawly notion

An AgentBox-wide connector (--global, in place of the project) is signed in to
once and goes to every project, unless a project turns it off or has its own
of the same name, which replaces it there:

  agentbox connector add --global linear --url https://mcp.linear.app/mcp
  agentbox connector connect --global linear
  agentbox connector override pawly linear off

A server that can't sign AgentBox in with OAuth — Figma's, for one — can be
sent one of the project's secrets as a header instead:

  agentbox secrets set pawly FIGMA_TOKEN
  agentbox connector add pawly figma --url https://mcp.figma.com/mcp --secret FIGMA_TOKEN --header X-Figma-Token

A connector can instead run a command on your computer (Linux or Windows, not
yet a Mac): a stdio MCP server, like Roblox Studio's. It is off until you approve it here and turn it
on for a project, whose agents then control that program:

  agentbox connector add --global roblox --command ~/.local/bin/roblox-studio-mcp
  agentbox connector approve roblox
  agentbox connector override pawly roblox on

On Windows it can be a Windows program, by its full path:

  agentbox connector add --global chrome --command "C:\Program Files\nodejs\npx.cmd" --arg -y --arg chrome-devtools-mcp@latest`,
	}
	cmd.AddCommand(newConnectorAddCmd(a), newConnectorListCmd(a), newConnectorConnectCmd(a),
		newConnectorDisconnectCmd(a), newConnectorRemoveCmd(a), newConnectorOverrideCmd(a), newConnectorMCPCmd(a),
		newConnectorToolsCmd(a), newConnectorCallCmd(a), newConnectorImportCmd(a), newConnectorApproveCmd(a), newConnectorCheckCmd(a))
	return cmd
}

// connectorArgs reads a command's scope and connector name: <target> NAME, or
// with --global NAME alone, for an AgentBox-wide connector (target "").
func connectorArgs(global bool, args []string) (target, name string, err error) {
	switch {
	case global && len(args) == 1:
		return "", args[0], nil
	case global:
		return "", "", errors.New("--global takes the connector's name alone, in place of a project")
	case len(args) == 2:
		return args[0], args[1], nil
	}
	return "", "", errors.New("which project? give <project | project/agent> NAME, or --global NAME for an AgentBox-wide connector")
}

// globalFlag is --global, on every command that takes a connector's scope.
func globalFlag(cmd *cobra.Command, global *bool) {
	cmd.Flags().BoolVarP(global, "global", "g", false, "an AgentBox-wide connector, which every project gets, in place of <project | project/agent>")
}

// scopeText is how a message names a connector's scope.
func scopeText(target string) string {
	if target == "" {
		return "every project"
	}
	return target
}

// scopeArg is how a command names it back.
func scopeArg(target string) string {
	if target == "" {
		return "--global"
	}
	return target
}

func newConnectorAddCmd(a *app) *cobra.Command {
	var req api.SetConnectorRequest
	var disabled, enabled, global, valueStdin bool
	var command string
	var commandArgs, commandEnv []string
	cmd := &cobra.Command{
		Use:   "add <project | project/agent | --global> NAME (--url URL | --command PROGRAM)",
		Short: "Add a connector, or change one",
		Long: `NAME is what agents' AI tools know it as: lowercase letters, digits, - and _.

--auth is oauth (the default: sign in with connect), secret (send the secret
named by --secret, as --header, "Authorization: Bearer <value>" by default), or
none. Changing the URL or --auth of a connector forgets its sign-in.

A project's or an agent's connector sends one of its secrets (agentbox secrets
set). An AgentBox-wide one (--global) keeps its own, asked for here, or read
from stdin with --value-stdin, and gives it to no agent as a variable.

--command, with --global, is a program on your computer instead of a server:
--arg is one argument, given as often as it has any, and --env the name of a
variable to give it, whose value is asked for, or read from stdin, a line each.
It runs without a shell, once you approve it (agentbox connector approve), and
needs approving again after any change. On Windows, PROGRAM is a Windows
program's full path (C:\...), run in your Windows home folder, or a program of
AgentBox's Linux distro; stopping it ends everything it started.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, name, err := connectorArgs(global, args)
			if err != nil {
				return err
			}
			switch {
			case disabled && enabled:
				return errors.New("--enabled and --disabled together")
			case disabled:
				req.Enabled = new(false)
			case enabled:
				req.Enabled = new(true)
			}
			switch {
			case command == "" && req.URL == "":
				return errors.New("give --url, a server's address, or --command, a program on your computer")
			case command == "" && len(commandArgs)+len(commandEnv) > 0:
				return errors.New("--arg and --env are for --command")
			case command != "":
				req.Command = &api.SetConnectorCommand{Command: command, Args: commandArgs, Env: map[string]*string{}}
				stdin := bufio.NewReader(cmd.InOrStdin())
				for _, name := range commandEnv {
					if strings.Contains(name, "=") {
						return errors.New("--env takes a variable's name alone, so its value isn't kept in your shell's history: it is asked for")
					}
					value, err := variableValue(stdin, name)
					if err != nil {
						return err
					}
					req.Command.Env[name] = &value
				}
			case global && req.Secret != "":
				if req.SecretValue, err = secretValue(cmd, req.Secret, valueStdin); err != nil {
					return err
				}
			case valueStdin:
				return errors.New("--value-stdin is for an AgentBox-wide connector's secret (--global --secret NAME): set a project's with agentbox secrets set")
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			conn, err := c.SetConnector(cmd.Context(), target, name, req)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if conn.Command != nil {
				_, _ = fmt.Fprintf(out, "%s is %s\n%s", conn.Name, describeConnector(conn), nextForCommand(conn.Name))
				return nil
			}
			_, _ = fmt.Fprintf(out, "%s is %s for %s\n", conn.Name, describeConnector(conn), scopeText(target))
			if conn.Auth == api.ConnectorOAuth && conn.Status != api.ConnectorConnected {
				_, _ = fmt.Fprintf(out, "Sign in to it with: agentbox connector connect %s %s\n", scopeArg(target), conn.Name)
			}
			return nil
		},
	}
	globalFlag(cmd, &global)
	cmd.Flags().BoolVar(&valueStdin, "value-stdin", false, "with --global and --secret, read the secret's value from stdin rather than ask for it")
	cmd.Flags().StringVar(&req.URL, "url", "", "the server's MCP endpoint (streamable HTTP), like https://mcp.notion.com/mcp")
	cmd.Flags().StringVar(&req.Auth, "auth", "", "oauth, secret or none (oauth unless --secret is given)")
	cmd.Flags().StringVar(&req.Secret, "secret", "", "the secret to send, for --auth secret")
	cmd.Flags().StringVar(&req.Header, "header", "", "the header the secret goes in (Authorization)")
	cmd.Flags().StringVar(&req.Scheme, "scheme", "", "what comes before the secret in the header (Bearer, for Authorization)")
	cmd.Flags().BoolVar(&disabled, "disabled", false, "keep it, but don't give it to agents")
	cmd.Flags().BoolVar(&enabled, "enabled", false, "give it to agents again")
	cmd.Flags().StringVar(&command, "command", "", "with --global, a program on your computer to run instead: a stdio MCP server")
	cmd.Flags().StringArrayVar(&commandArgs, "arg", nil, "one argument of --command (repeat for more)")
	cmd.Flags().StringArrayVar(&commandEnv, "env", nil, "the name of a variable to give --command, whose value is asked for (repeat for more)")
	return cmd
}

// variableValue asks for a variable's value, or reads it from stdin's next line.
func variableValue(stdin *bufio.Reader, name string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return readSecret(fmt.Sprintf("%s's value (not shown): ", name))
	}
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("%s's value: a line on stdin for each --env: %w", name, err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// nextForCommand is what is left to do for a command just added or changed.
func nextForCommand(name string) string {
	return fmt.Sprintf("Approve it on your computer with: agentbox connector approve %s\n"+
		"Then turn it on for a project with: agentbox connector override <project> %s on\n", name, name)
}

// newConnectorApproveCmd is the user letting their computer run a connector's
// command. It runs on the computer itself (cmd/agentbox), and always asks: no
// flag answers for the user.
func newConnectorApproveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "approve NAME",
		Short: "Let your computer run a connector's command",
		Long: `Shows the exact command a connector runs on your computer, and asks whether it
may. Agents of the projects it is on in then control that program, with your
account's access to your files. A changed command, argument or variable needs
approving again.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				return errors.New("approving asks you, in a terminal on your computer")
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			conn, err := c.Connector(cmd.Context(), "", args[0])
			if err != nil {
				return err
			}
			if conn.Command == nil {
				return fmt.Errorf("%s is a remote server: there is no command to approve", conn.Name)
			}
			host := c
			if _, err := os.Stat(a.paths.VMSocket()); err == nil && !hostos.InVM() {
				host = api.NewClient(a.paths.VMSocket())
			}
			shown, err := host.HostConnector(cmd.Context(), conn.Command.ID)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "%s runs this on your computer, as you:\n\n  %s\n\n", shown.Name, shown.Line)
			if shown.Path != shown.Command {
				_, _ = fmt.Fprintf(out, "The program is %s\n", shown.Path)
			}
			if len(shown.Env) > 0 {
				_, _ = fmt.Fprintf(out, "It is given the variables %s\n", strings.Join(shown.Env, ", "))
			}
			if shown.Approved {
				_, _ = fmt.Fprintln(out, "You approved it already.")
				return nil
			}
			_, _ = fmt.Fprint(out, "Agents of the projects it is on in will control this program. Let it run? [y/N] ")
			var said string
			_, _ = fmt.Fscanln(cmd.InOrStdin(), &said)
			if said = strings.ToLower(said); said != "y" && said != "yes" {
				return errors.New("not approved")
			}
			if _, err := host.ApproveHostConnector(cmd.Context(), conn.Command.ID, api.ApproveHostConnectorRequest{Fingerprint: shown.Fingerprint, Path: shown.Path}); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(out, "Approved. Try it with: agentbox connector check %s\n", shown.Name)
			return nil
		},
	}
}

// newConnectorCheckCmd starts a connector's command and says whether it works.
func newConnectorCheckCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "check NAME",
		Short: "Start a connector's command on your computer, and say whether it works",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			conn, err := c.CheckConnector(cmd.Context(), args[0])
			switch {
			case err != nil:
				return err
			case conn.Status == api.ConnectorApproval:
				return fmt.Errorf("%s waits for your approval: agentbox connector approve %s", conn.Name, conn.Name)
			case conn.Status != api.ConnectorConnected:
				return errors.New(conn.Error)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s works, with %d tools\n", conn.Name, conn.Command.Tools)
			return nil
		},
	}
}

func newConnectorListCmd(a *app) *cobra.Command {
	var global bool
	cmd := &cobra.Command{
		Use:     "list [project | project/agent | --global]",
		Aliases: []string{"ls"},
		Short:   "List a project's connectors, or an agent's, or the AgentBox-wide ones",
		Long: `A project lists its own connectors and the AgentBox-wide ones it gets; an agent
lists everything it is given; --global lists the AgentBox-wide ones. Inside an
agent, with no argument, it lists that agent's.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if global {
				if len(args) > 0 {
					return errors.New("--global lists the AgentBox-wide connectors, in place of a project")
				}
				args = []string{""}
			}
			if len(args) == 0 {
				socket := inAgentSocket()
				if _, err := os.Stat(socket); err != nil {
					return errors.New("which project? agentbox connector list <project | project/agent>")
				}
				mine, err := api.NewClient(socket).SelfConnectors(cmd.Context())
				if err != nil {
					return err
				}
				w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
				_, _ = fmt.Fprintln(w, "NAME\tSTATUS\tURL")
				for _, c := range mine {
					_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", c.Name, tableLine(statusText(c.Status, c.Error)), selfWhere(c))
				}
				return w.Flush()
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			found, err := c.Connectors(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if len(found) == 0 {
				_, _ = fmt.Fprintf(out, "No connectors for %s yet. Add one with: agentbox connector add %s NAME --url URL\n", scopeText(args[0]), scopeArg(args[0]))
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			_, _ = fmt.Fprintln(w, "NAME\tSCOPE\tAUTH\tSTATUS\tURL")
			for _, conn := range found {
				status := tableLine(statusText(conn.Status, conn.Error))
				switch {
				case conn.Override != "":
					status += " (" + conn.Override + " here)"
				case !conn.Enabled:
					status += " (off)"
				}
				if len(conn.Overrides) > 0 {
					status += fmt.Sprintf(" (overridden in %d)", len(conn.Overrides))
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", conn.Name, conn.Scope, describeConnector(conn), status, connectorWhere(conn))
			}
			return w.Flush()
		},
	}
	globalFlag(cmd, &global)
	return cmd
}

func statusText(status, why string) string {
	if why != "" {
		return status + ": " + why
	}
	return status
}

// tableLine keeps a table's rows to a line each: a command's error quotes
// what it printed.
func tableLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// connectorWhere is where a connector's server is: its URL, or its command.
func connectorWhere(c api.Connector) string {
	if c.Command != nil {
		return hostcmd.Spec{Command: c.Command.Command, Args: c.Command.Args}.Line()
	}
	return c.URL
}

func selfWhere(c api.SelfConnector) string {
	if c.Local {
		return "a program on the user's computer"
	}
	return c.URL
}

func describeConnector(c api.Connector) string {
	if c.Command != nil {
		return "a command on your computer"
	}
	switch c.Auth {
	case api.ConnectorSecret:
		scheme := ""
		if c.Scheme != "" {
			scheme = c.Scheme + " "
		}
		return fmt.Sprintf("sending $%s as %s: %s…", c.Secret, c.Header, scheme)
	case api.ConnectorNone:
		return "public"
	}
	return "oauth"
}

func newConnectorConnectCmd(a *app) *cobra.Command {
	var noWait, global bool
	cmd := &cobra.Command{
		Use:   "connect <project | project/agent | --global> NAME",
		Short: "Sign in to a connector's server, in your browser",
		Long: `Opens the server's sign-in page and waits until you have signed in. The server
sends your browser back to AgentBox on 127.0.0.1, which finishes the sign-in:
nothing needs pasting back here.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, name, err := connectorArgs(global, args)
			if err != nil {
				return err
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			project, agent, _ := strings.Cut(target, "/")
			// Listening before connecting: a sign-in takes a person seconds
			// at the least, and the stream is up well before it ends.
			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()
			done := make(chan api.Connector, 1)
			if !noWait {
				go func() {
					_ = c.Events(ctx, func(ev api.Event) error {
						var conn api.Connector
						if ev.Type == api.EventConnector && json.Unmarshal(ev.Data, &conn) == nil && conn.Project == project &&
							conn.Agent == agent && conn.Name == name && conn.Status != api.ConnectorConnecting {
							select {
							case done <- conn:
							default:
							}
						}
						return nil
					})
				}()
			}
			res, err := c.ConnectConnector(ctx, target, name)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Sign in to %s at:\n\n  %s\n\n", name, res.AuthorizationURL)
			openBrowser(cmd, res.AuthorizationURL)
			if noWait {
				return nil
			}
			_, _ = fmt.Fprintln(out, "Waiting for the sign-in to finish…")
			select {
			case conn := <-done:
				if conn.Removed {
					return fmt.Errorf("%s was removed while you signed in", name)
				}
				if conn.Status != api.ConnectorConnected {
					return fmt.Errorf("%s isn't connected: %s", name, statusText(conn.Status, conn.Error))
				}
				_, _ = fmt.Fprintf(out, "Connected %s. Agents that get it have it in their next session.\n", name)
				return nil
			case <-time.After(time.Until(res.ExpiresAt) + 5*time.Second):
				return errors.New("nobody finished signing in in time: connect again")
			case <-cmd.Context().Done():
				return cmd.Context().Err()
			}
		},
	}
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "print the sign-in page and return, rather than wait for the sign-in")
	globalFlag(cmd, &global)
	return cmd
}

func newConnectorDisconnectCmd(a *app) *cobra.Command {
	var global bool
	cmd := &cobra.Command{
		Use:   "disconnect <project | project/agent | --global> NAME",
		Short: "Forget a connector's sign-in, and keep the connector",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, name, err := connectorArgs(global, args)
			if err != nil {
				return err
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if _, err := c.DisconnectConnector(cmd.Context(), target, name); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Disconnected %s of %s\n", name, scopeText(target))
			return nil
		},
	}
	globalFlag(cmd, &global)
	return cmd
}

func newConnectorRemoveCmd(a *app) *cobra.Command {
	var global bool
	cmd := &cobra.Command{
		Use:     "rm <project | project/agent | --global> NAME",
		Aliases: []string{"remove"},
		Short:   "Remove a connector, sign-in and all",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, name, err := connectorArgs(global, args)
			if err != nil {
				return err
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if err := c.RemoveConnector(cmd.Context(), target, name); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed %s from %s\n", name, scopeText(target))
			return nil
		},
	}
	globalFlag(cmd, &global)
	return cmd
}

// newConnectorOverrideCmd sets a project's say on an AgentBox-wide connector.
func newConnectorOverrideCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "override PROJECT NAME on|off|inherit",
		Short: "Turn an AgentBox-wide connector on or off in one project",
		Long: `on and off hold whatever the AgentBox-wide switch says; inherit drops the
override, so the project follows it again. A project's own connector of the
same name replaces the AgentBox-wide one whatever this says.`,
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, name, override := args[0], args[1], args[2]
			switch override {
			case "on", "off":
			case "inherit":
				override = ""
			default:
				return fmt.Errorf("%q: use on, off or inherit", override)
			}
			if strings.Contains(project, "/") {
				return errors.New("an AgentBox-wide connector is overridden for a whole project, not one agent")
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			conn, err := c.SetConnectorOverride(cmd.Context(), project, name, override)
			if err != nil {
				return err
			}
			given := "off"
			if conn.Enabled {
				given = "on"
			}
			how := "as AgentBox-wide"
			if conn.Override != "" {
				how = "overridden"
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s is %s in %s (%s)\n", name, given, project, how)
			return nil
		},
	}
}

// selfRelay is a connector's relay on the in-agent socket, for a command run
// inside an agent.
func selfRelay(cmd *cobra.Command, name, what string) (*connectors.Relay, error) {
	socket := inAgentSocket()
	if _, err := os.Stat(socket); err != nil {
		return nil, fmt.Errorf("agentbox connector %s runs inside an agent, for the connectors it is given", what)
	}
	c := api.NewClient(socket)
	return &connectors.Relay{HTTP: c.HTTPClient(), URL: c.SelfConnectorURL(name), Log: cmd.ErrOrStderr()}, nil
}

// newConnectorToolsCmd lists a connector's tools from an agent's shell, for a
// connector its AI tool's session started without: one connected while it
// worked.
func newConnectorToolsCmd(_ *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "tools NAME",
		Short: "Inside an agent: list a connector's tools and what each takes",
		Long: `Lists a connector's tools, each with the JSON its arguments take, for
agentbox connector call. Your AI tool has a connector's tools natively from the
session after it is connected (mcp__NAME__* in Claude Code); until then, these
two reach it from the shell.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			relay, err := selfRelay(cmd, args[0], "tools")
			if err != nil {
				return err
			}
			tools, err := relay.Tools(cmd.Context())
			if err != nil {
				return fmt.Errorf("%s: %w", args[0], err)
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(tools)
			}
			for i, t := range tools {
				if i > 0 {
					_, _ = fmt.Fprintln(out)
				}
				_, _ = fmt.Fprintln(out, t.Name)
				if d := strings.TrimSpace(t.Description); d != "" {
					_, _ = fmt.Fprintln(out, "  "+strings.ReplaceAll(d, "\n", "\n  "))
				}
				if len(t.InputSchema) > 0 {
					_, _ = fmt.Fprintf(out, "  arguments: %s\n", t.InputSchema)
				}
			}
			if len(tools) == 0 {
				_, _ = fmt.Fprintf(out, "%s has no tools.\n", args[0])
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the tools as JSON")
	return cmd
}

// newConnectorCallCmd calls one of a connector's tools from an agent's shell.
func newConnectorCallCmd(_ *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "call NAME TOOL [ARGUMENTS | -]",
		Short: "Inside an agent: call one of a connector's tools",
		Long: `Calls one of a connector's tools with its arguments as a JSON object, or
read from stdin with -, and prints what it answered: its text, or with --json
the whole result. agentbox connector tools NAME says what each tool takes.

  agentbox connector call notion notion-search '{"query": "onboarding spec"}'`,
		Args: cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			var arguments json.RawMessage
			if len(args) == 3 {
				raw := []byte(args[2])
				if args[2] == "-" {
					var err error
					if raw, err = io.ReadAll(cmd.InOrStdin()); err != nil {
						return err
					}
				}
				var object map[string]json.RawMessage
				if err := json.Unmarshal(raw, &object); err != nil {
					return fmt.Errorf("the arguments aren't a JSON object: %w", err)
				}
				arguments = raw
			}
			relay, err := selfRelay(cmd, args[0], "call")
			if err != nil {
				return err
			}
			res, err := relay.CallTool(cmd.Context(), args[1], arguments)
			if err != nil {
				return fmt.Errorf("%s %s: %w", args[0], args[1], err)
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				if err := enc.Encode(res); err != nil {
					return err
				}
			} else if text := res.Text(); text != "" {
				_, _ = fmt.Fprintln(out, text)
			}
			if res.IsError {
				return fmt.Errorf("%s %s answered with an error", args[0], args[1])
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the whole result as JSON")
	return cmd
}

// newConnectorMCPCmd is the relay inside an agent: the MCP server its AI tools
// start for a connector, which sends everything on to the daemon.
func newConnectorMCPCmd(_ *app) *cobra.Command {
	return &cobra.Command{
		Use:    "mcp NAME",
		Short:  "Relay a connector's MCP server over stdio",
		Hidden: true, // started by the agent's AI tool, not by people
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			socket := inAgentSocket()
			if _, err := os.Stat(socket); err != nil {
				return errors.New("agentbox connector mcp runs inside an agent, for the connectors it is given")
			}
			c := api.NewClient(socket)
			relay := &connectors.Relay{HTTP: c.HTTPClient(), URL: c.SelfConnectorURL(args[0]), Log: cmd.ErrOrStderr()}
			return relay.Serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}
