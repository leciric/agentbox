package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/mcp"
)

// quietTools are a quiet lead's (internal/chat/quiet.go): a project chat's
// own, and the one it writes to its user with.
func quietTools(ctx context.Context, c *api.Client) []mcp.Tool {
	return append([]mcp.Tool{messageUserTool(ctx, c)}, projectTools(ctx, c)...)
}

func messageUserTool(ctx context.Context, c *api.Client) mcp.Tool {
	return mcp.Tool{
		Name: chat.MessageUserTool,
		Description: "Write to the user in this chat. It is the only way they read you: whatever else you write is folded away " +
			"with your work. Use it for your answer, a decision they must make, and news worth interrupting them for.",
		Schema: object([]string{"message"}, map[string]any{
			"message": str("what you say to them, in Markdown, whole: they don't see what you wrote before it"),
		}),
		// It changes nothing and reaches nothing outside AgentBox, for a
		// client that asks the user before a tool that might.
		Annotations: map[string]any{"destructiveHint": false, "openWorldHint": false},
		// Claude Code keeps most tools behind a search; one the lead ends
		// nearly every turn with is loaded from the start.
		Meta: map[string]any{"anthropic/alwaysLoad": true},
		Run: func(args json.RawMessage) (string, error) {
			var in struct{ Message string }
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}
			if strings.TrimSpace(in.Message) == "" {
				return "", errors.New("message is empty: write what the user should read")
			}
			if err := c.SayToUser(ctx, in.Message); err != nil {
				return "", err
			}
			return "The user has it.", nil
		},
	}
}
