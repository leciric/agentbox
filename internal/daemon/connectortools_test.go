package daemon

import (
	"context"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/connectors/connectorstest"
)

// A project's connector's tools are listed through the connector, with the
// project's credentials: what the app's hook editor picks a hook's tool
// from. One the project turned off is refused.
func TestConnectorTools(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{})
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	fake := connectorstest.New()
	t.Cleanup(fake.Close)
	fake.Accept("pat-1")
	if _, err := d.client.SetConnector(ctx, "", "notion", api.SetConnectorRequest{URL: fake.MCP(), Secret: "NOTION_TOKEN", SecretValue: "pat-1"}); err != nil {
		t.Fatal(err)
	}

	tools, err := d.client.ConnectorTools(ctx, "hello-stack", "notion")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if !strings.Contains(strings.Join(names, " "), "notion-search") {
		t.Errorf("tools = %v, want notion-search among them", names)
	}

	if _, err := d.client.ConnectorTools(ctx, "hello-stack", "linear"); err == nil {
		t.Error("a connector the project doesn't have listed tools")
	}
	if _, err := d.client.SetConnectorOverride(ctx, "hello-stack", "notion", "off"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.ConnectorTools(ctx, "hello-stack", "notion"); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("a connector turned off in the project: err = %v", err)
	}
}
