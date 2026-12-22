package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/mcp"
)

// No tool of a project's chat, the Home chat or an agent adds, changes,
// approves or turns on a connector: the only one about them is an agent's
// request, which the user answers.
func TestNoToolTouchesAConnector(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "lead.sock")
	serveFakeLeadAPI(t, socket, make(chan string, 64))
	c := api.NewClient(socket)
	for who, tools := range map[string][]mcp.Tool{
		"the chat": projectTools(context.Background(), c), "the Home chat": homeTools(context.Background(), c), "an agent": agentMemoryTools(context.Background(), c),
	} {
		if len(tools) == 0 {
			t.Fatalf("%s has no tools", who)
		}
		for _, tool := range tools {
			if strings.Contains(tool.Name, "connector") && tool.Name != "request_connector" {
				t.Errorf("%s has the tool %s", who, tool.Name)
			}
			raw, err := json.Marshal(tool.Schema)
			if err != nil {
				t.Fatal(err)
			}
			if tool.Name == "request_connector" && (strings.Contains(string(raw), `"command"`) || strings.Contains(string(raw), `"args"`)) {
				t.Errorf("request_connector takes a command: %s", raw)
			}
		}
	}
}

// Approving asks a person: with no terminal there is nobody to ask, and no
// flag stands in for the answer.
func TestApproveNeedsATerminal(t *testing.T) {
	cmd := newConnectorApproveCmd(&app{})
	if cmd.Flags().HasFlags() {
		t.Error("connector approve has a flag")
	}
	cmd.SetArgs([]string{"studio"})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetIn(strings.NewReader("y\n"))
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "in a terminal") {
		t.Errorf("approving with no terminal answered %v", err)
	}
}
