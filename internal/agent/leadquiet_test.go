package agent_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/agent"
	"agentbox/internal/state"
)

// A lead's brief and its tools say the same whoever writes them: the brief
// tells it of message_user exactly when its MCP server, in every AI tool's
// configuration, serves it.
func TestQuietLeadsBriefAndToolsAgree(t *testing.T) {
	ctx := context.Background()
	f := leadFixture(t)
	f.m.LeadSocketPath = func(string, string) string { return "/run/lead.sock" }
	f.m.Binary = "/usr/local/bin/agentbox"
	quiet := false
	f.m.LeadQuiet = func(state.Agent) bool { return quiet }
	a, err := f.m.EnsureLead(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	home := f.m.Paths.LeadHome("hello-stack")
	briefs := []string{".claude/CLAUDE.md", ".codex/AGENTS.md", ".config/opencode/AGENTS.md", ".gemini/GEMINI.md", "AGENTBOX.md"}
	servers := []string{".claude.json", ".codex/config.toml", ".config/opencode/opencode.json", ".cursor/mcp.json", ".gemini/settings.json", ".copilot/mcp-config.json"}
	read := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, rel := range append(append([]string{}, briefs...), servers...) {
			b, err := os.ReadFile(filepath.Join(home, rel))
			if err != nil {
				t.Fatal(err)
			}
			out[rel] = string(b)
		}
		return out
	}
	check := func(when string, want bool) {
		t.Helper()
		got := read()
		for _, rel := range briefs {
			if strings.Contains(got[rel], "message_user") != want {
				t.Errorf("%s: %s tells of message_user: %v, want %v", when, rel, !want, want)
			}
		}
		for _, rel := range servers {
			if strings.Contains(got[rel], agent.QuietEnv) != want {
				t.Errorf("%s: %s serves message_user: %v, want %v", when, rel, !want, want)
			}
		}
	}
	check("made", false)
	before := read()
	if err := f.m.ReadyLead(ctx, a); err != nil {
		t.Fatal(err)
	}

	// The connector sync alone, for a stopped lead: what it leaves is cleared
	// when the setting is turned off before the lead next starts.
	quiet = true
	if _, err := f.m.SyncConnectors(ctx, "hello-stack", ""); err != nil {
		t.Fatal(err)
	}
	quiet = false
	if err := f.m.ReadyLead(ctx, a); err != nil {
		t.Fatal(err)
	}
	check("synced quiet, then turned off", false)

	quiet = true
	if err := f.m.ReadyLead(ctx, a); err != nil {
		t.Fatal(err)
	}
	check("readied as a quiet lead", true)
	// A connector turned on rewrites the servers alone.
	if err := f.st.SetConnector(ctx, state.Connector{Project: "hello-stack", Name: "linear", URL: "https://mcp.linear.app/mcp", Auth: "oauth", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.SyncConnectors(ctx, "hello-stack", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read()[".claude.json"], "linear") {
		t.Error("the connector didn't reach it")
	}
	check("given a connector", true)
	if err := f.m.ReconfigureLead(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	check("its brief rewritten", true)
	if err := f.st.RemoveConnector(ctx, "hello-stack", "", "linear"); err != nil {
		t.Fatal(err)
	}

	quiet = false
	if err := f.m.ReadyLead(ctx, a); err != nil {
		t.Fatal(err)
	}
	check("turned off", false)
	for rel, was := range before {
		if got := read()[rel]; got != was {
			t.Errorf("%s isn't what it was before it was turned on:\n%s\n--- was ---\n%s", rel, got, was)
		}
	}

	// Without the binary that serves the tool, it is never told of it.
	quiet, f.m.Binary = true, ""
	if err := f.m.ReconfigureLead(ctx, "hello-stack"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range briefs {
		if strings.Contains(read()[rel], "message_user") {
			t.Errorf("%s tells of a tool nothing serves", rel)
		}
	}
}
