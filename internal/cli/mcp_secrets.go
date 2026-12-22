package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"agentbox/internal/api"
	"agentbox/internal/mcp"
)

// secretsTool shares the project's secrets with other projects, asks for
// theirs, and changes how the project's own are delivered. No value goes in
// or comes out, and what would send one anywhere new waits for the user on a
// card in the chat (internal/daemon/secretshares.go).
func secretsTool(ctx context.Context, c *api.Client) mcp.Tool {
	type share struct{ Name, Project string }
	return actionTool("secrets",
		"Share this project's secrets with another, ask for another's, or change how its own are delivered (list_resources "+
			"lists them). What sends a value anywhere new waits for the user's approval.",
		"share, ask, unshare: name, project (you can't see what it has). change: name, and what changes",
		map[string]any{
			"name":         str("like STRIPE_KEY"),
			"project":      str("the other project"),
			"host":         str("change: HTTPS host it goes to; \"\" for none"),
			"header":       str("change: like Authorization"),
			"prefix":       str("change: like \"Bearer \""),
			"env":          map[string]any{"type": "boolean", "description": "change: the value in agents' environment"},
			"lead_managed": map[string]any{"type": "boolean", "description": "change: you refresh and fulfil it"},
		},
		action{"share", func(raw json.RawMessage) (string, error) {
			var in share
			if err := decodeArgs(raw, &in); err != nil {
				return "", err
			}
			if _, err := c.LeadShareSecret(ctx, in.Name, in.Project); err != nil {
				return "", err
			}
			return fmt.Sprintf("Shared: %s's agents get $%s too, until you unshare it.", in.Project, in.Name), nil
		}},
		action{"ask", func(raw json.RawMessage) (string, error) {
			var in share
			if err := decodeArgs(raw, &in); err != nil {
				return "", err
			}
			s, err := c.LeadAskSecret(ctx, in.Name, in.Project)
			if err != nil {
				return "", err
			}
			text := fmt.Sprintf("%s shares $%s with this project now, delivered %s. An agent already running runs "+
				"`. ~/.config/agentbox/env` to see it.", in.Project, s.Name, deliveryText(s.Delivery))
			if s.Overridden {
				text += " This project has its own $" + s.Name + ", though, which is what its agents get."
			}
			return text, nil
		}},
		action{"unshare", func(raw json.RawMessage) (string, error) {
			var in share
			if err := decodeArgs(raw, &in); err != nil {
				return "", err
			}
			if err := c.LeadUnshareSecret(ctx, in.Name, in.Project); err != nil {
				return "", err
			}
			return fmt.Sprintf("$%s isn't shared between this project and %s anymore.", in.Name, in.Project), nil
		}},
		action{"change", func(raw json.RawMessage) (string, error) {
			var in struct {
				Name                 string
				Host, Header, Prefix *string
				Env                  *bool
				LeadManaged          *bool `json:"lead_managed"`
			}
			if err := decodeArgs(raw, &in); err != nil {
				return "", err
			}
			s, err := c.LeadChangeSecret(ctx, in.Name, api.LeadSecretSettingsRequest{
				Host: in.Host, Header: in.Header, Prefix: in.Prefix, Env: in.Env, LeadManaged: in.LeadManaged,
			})
			if err != nil {
				return "", err
			}
			return "Now:\n" + describeSecret(s), nil
		}},
	)
}
