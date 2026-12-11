package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/hooks"
	"agentbox/internal/mcp"
)

// hooksTool is the lead's agent lifecycle hooks (internal/daemon/hooks.go):
// a connector's tool the daemon calls before each agent is created or after
// it is retired.
func hooksTool(ctx context.Context, c *api.Client, decode func(json.RawMessage, any) error) mcp.Tool {
	var vars strings.Builder
	for _, v := range hooks.Variables {
		fmt.Fprintf(&vars, "{{%s}} %s; ", v.Name, v.About)
	}
	return mcp.Tool{
		Name: "hooks",
		Description: "This project's agent lifecycle hooks: a call to one of its connectors' tools (list_connectors) that AgentBox " +
			"makes itself before every agent is created (before_create: open a ticket for its task) or after one is retired, " +
			"stopped or destroyed (after_retire: close that ticket, post the pull request). Every way of creating an agent runs " +
			"them, yours and the user's. A failed hook doesn't stop anything: you are told in a line and it shows on the agent; " +
			"only a before_create hook marked required refuses the create. Make one when the user asks for something to happen " +
			"for every agent; test it before you rely on it. create_agent and fan_out take hook_vars, strings by name kept on " +
			"the agent, which templates read as {{vars.<name>}}; when makes a hook conditional on one, as vars.card (runs only " +
			"when it isn't empty) or !vars.card (only when it is): a before_create hook that opens a board card can take when " +
			"!vars.card, so an agent created with hook_vars {card: ...} keeps the card it has; a skipped hook records no run, and " +
			"its before.<hook>.ok is false. A placeholder may list fallbacks, {{before.board-card.json.card.id | vars.card}}: " +
			"the first neither empty nor null. Actions: list, create, edit (fields left out stay), delete, test " +
			"(renders the arguments for a sample agent, or a real agent named by agent; call true makes the real call).",
		Schema: object([]string{"action"}, map[string]any{
			"action":    choiceOf("what to do", "list", "create", "edit", "delete", "test"),
			"hook":      str("edit, delete and test: the hook's name or id"),
			"name":      str("create, or edit to rename: lowercase-with-dashes, like linear-ticket; after_retire hooks read its result as before.<name>"),
			"event":     choiceOf("create: when it runs", hooks.BeforeCreate, hooks.AfterRetire),
			"connector": str("the connector's name, from list_connectors"),
			"tool":      str("the connector's tool to call, as the connector names it (without mcp__<name>__)"),
			"arguments": map[string]any{"type": "object", "description": "the tool's arguments as a JSON object, whose strings may " +
				"hold placeholders: a string that is only one placeholder becomes its value (a number, an object), otherwise it is " +
				"written in as text. " + vars.String()},
			"required":        map[string]any{"type": "boolean", "description": "before_create only: refuse the create when it fails"},
			"when":            str("create or edit: run only when vars.<name> isn't empty, or with !vars.<name> only when it is; \"\" (edit) runs it always"),
			"timeout_seconds": map[string]any{"type": "integer", "description": "how long one call may take, up to 300; leave it out for 30"},
			"agent":           str("test: a real agent of this project, now or past, whose facts (and before_create results) to use"),
			"call":            map[string]any{"type": "boolean", "description": "test: make the real call, which does whatever the tool does"},
			"before": map[string]any{"type": "object", "description": "test of an after_retire hook: stand-in before_create results, " +
				"by hook name, as the text each returned", "additionalProperties": map[string]any{"type": "string"}},
			"pr_url": str("test of an after_retire hook: a stand-in pull request URL"),
			"vars": map[string]any{"type": "object", "description": "test: stand-in hook_vars, by name, over the agent's own",
				"additionalProperties": map[string]any{"type": "string"}},
		}),
		Run: func(args json.RawMessage) (string, error) {
			var in struct {
				Action, Hook, Agent          string
				Name, Event, Connector, Tool *string
				When                         *string
				Arguments                    json.RawMessage
				Required                     *bool
				Timeout                      *int `json:"timeout_seconds"`
				Call                         bool
				Before, Vars                 map[string]string
				PR                           string `json:"pr_url"`
			}
			if err := decode(args, &in); err != nil {
				return "", err
			}
			req := api.HookRequest{Name: in.Name, Event: in.Event, Connector: in.Connector, Tool: in.Tool, Required: in.Required, When: in.When, TimeoutSeconds: in.Timeout}
			if len(in.Arguments) > 0 && string(in.Arguments) != "null" {
				text := string(in.Arguments)
				var s string
				if json.Unmarshal(in.Arguments, &s) == nil {
					text = s // given as a string of JSON
				}
				req.Arguments = &text
			}
			needHook := func() error {
				if in.Hook == "" {
					return errors.New("name the hook, by its name or id: list shows them")
				}
				return nil
			}
			switch in.Action {
			case "list":
				list, err := c.LeadHooks(ctx)
				if err != nil {
					return "", err
				}
				if len(list) == 0 {
					return "This project has no hooks. create makes one.", nil
				}
				var b strings.Builder
				for _, h := range list {
					b.WriteString("- " + describeHook(h) + "\n")
				}
				return b.String(), nil
			case "create":
				h, err := c.LeadAddHook(ctx, req)
				if err != nil {
					return "", err
				}
				return "Created. " + describeHook(h) + "\nTest it before you rely on it.", nil
			case "edit":
				if err := needHook(); err != nil {
					return "", err
				}
				h, err := c.LeadUpdateHook(ctx, in.Hook, req)
				if err != nil {
					return "", err
				}
				return "Changed. " + describeHook(h), nil
			case "delete":
				if err := needHook(); err != nil {
					return "", err
				}
				if err := c.LeadRemoveHook(ctx, in.Hook); err != nil {
					return "", err
				}
				return "Deleted " + in.Hook + ".", nil
			case "test":
				if err := needHook(); err != nil {
					return "", err
				}
				run, err := c.LeadTestHook(ctx, in.Hook, api.HookTestRequest{Agent: in.Agent, Before: in.Before, Vars: in.Vars, PRURL: in.PR, Call: in.Call})
				if err != nil {
					return "", err
				}
				return describeHookTest(run), nil
			}
			return "", fmt.Errorf("unknown action %q: use list, create, edit, delete or test", in.Action)
		},
	}
}

// describeHook is one hook in a line or two, for the lead.
func describeHook(h api.Hook) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (id %s): %s calls %s's %s with %s", h.Name, h.ID, h.Event, h.Connector, h.Tool, h.Arguments)
	if h.Required {
		b.WriteString("; required")
	}
	if h.When != "" {
		b.WriteString("; when " + h.When)
	}
	fmt.Fprintf(&b, "; timeout %ds", h.TimeoutSeconds)
	if h.Runs > 0 {
		fmt.Fprintf(&b, "; ran %d times, %d failed", h.Runs, h.Failed)
	}
	if r := h.LastRun; r != nil {
		fmt.Fprintf(&b, "; last ran %s", r.At.Format("2 Jan 15:04"))
		if r.Agent != "" {
			b.WriteString(" for " + r.Agent)
		}
		if r.Test {
			b.WriteString(" (a test)")
		}
		if r.OK {
			b.WriteString(": ok")
		} else {
			b.WriteString(": failed, " + r.Error)
		}
	}
	return b.String()
}

func describeHookTest(r api.HookRun) string {
	var b strings.Builder
	switch {
	case r.Skipped:
		return fmt.Sprintf("Skipped for %s: its when is false for the agent's vars, so it would make no call and record no run.", r.Agent)
	case !r.OK && r.Arguments == "":
		return "The arguments don't render: " + r.Error
	case r.DryRun:
		fmt.Fprintf(&b, "Dry run for %s: it would be called with\n%s\nNothing was called; call true makes the real call.", r.Agent, r.Arguments)
	case r.OK:
		fmt.Fprintf(&b, "Called for %s with\n%s\nin %dms. It returned:\n%s", r.Agent, r.Arguments, r.DurationMs, r.Result)
	default:
		fmt.Fprintf(&b, "Called for %s with\n%s\nIt failed: %s", r.Agent, r.Arguments, r.Error)
	}
	return b.String()
}
