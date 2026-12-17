package agent

import (
	"context"
	"strings"

	"agentbox/internal/state"
)

// StartingModel is the model a new agent of p on tool starts on: model when
// one was chosen for it, else what the create stores as its chat's model (the
// project's, then the installation's, then AgentBox's own default, as each
// tool has them). "" is a tool that starts on its own default, which AgentBox
// doesn't know. It is what before_create hooks read as {{model}}, before the
// chat's options are stored.
func (m *Manager) StartingModel(ctx context.Context, p state.Project, tool string, model *string) (string, error) {
	var options map[string]string
	var err error
	switch tool {
	case "claude":
		options, err = m.claudeChatDefaults(ctx, p, model, nil, nil)
	case "cursor":
		options, err = m.cursorChatDefaults(ctx, p, model, nil)
	case "gemini", "copilot":
		options, err = m.toolChatDefaults(ctx, tool, p, model, nil)
	default:
		// OpenCode keeps the project's model; Codex starts on its own.
		if model != nil {
			return strings.TrimSpace(*model), nil
		}
		if tool == "opencode" {
			projectModel, _, _, _ := p.AgentDefaults(tool)
			return projectModel, nil
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return options["model"], nil
}
