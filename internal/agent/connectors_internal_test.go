package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/connectors"
	"agentbox/internal/opencode"
)

// A connector named like one of the servers AgentBox gives every agent would
// replace it: every one of them is reserved.
func TestConnectorsCantTakeABuiltInServersName(t *testing.T) {
	t.Parallel()
	for _, s := range agentMCPServers("/home/dev", nil) {
		if !slices.Contains(connectors.Reserved, s.name) {
			t.Errorf("the MCP server %q isn't in connectors.Reserved", s.name)
		}
	}
}

func TestAgentMCPServersIncludeConnectors(t *testing.T) {
	t.Parallel()
	servers := agentMCPServers("/home/dev", []string{"notion", "linear"})
	claude := claudeMCPServers(servers)
	for _, name := range []string{"desktop", "playwright"} {
		if _, ok := claude[name]; ok {
			t.Errorf("Claude Code's own servers include %s, which is its desktop subagent's", name)
		}
	}
	notion, _ := json.Marshal(claude["notion"])
	if string(notion) != `{"args":["connector","mcp","notion"],"command":"/usr/local/bin/agentbox","type":"stdio"}` {
		t.Errorf("Claude Code's notion = %s", notion)
	}
	if codex := codexConfigFor("/w", servers, 0); !strings.Contains(codex, "[mcp_servers.linear]\ncommand = \"/usr/local/bin/agentbox\"\nargs = [\"connector\", \"mcp\", \"linear\"]\n") {
		t.Errorf("Codex's config:\n%s", codex)
	}
	opencode, err := openCodeConfig(opencode.V1, servers, false)
	if err != nil || !strings.Contains(string(opencode), `"notion"`) {
		t.Errorf("OpenCode's config = %s, %v", opencode, err)
	}
}

// Claude Code keeps its own state in ~/.claude.json: rewriting its MCP
// servers leaves the rest alone, and a file that isn't JSON isn't overwritten.
func TestWithMCPServers(t *testing.T) {
	t.Parallel()
	merged, err := withMCPServers([]byte(`{"hasCompletedOnboarding":true,"numStartups":7,"mcpServers":{"old":{}}}`), map[string]any{"notion": map[string]any{"type": "stdio"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(merged) != `{"hasCompletedOnboarding":true,"mcpServers":{"notion":{"type":"stdio"}},"numStartups":7}` {
		t.Errorf("merged = %s", merged)
	}
	if merged, err := withMCPServers(nil, map[string]any{}); err != nil || string(merged) != `{"mcpServers":{}}` {
		t.Errorf("from nothing = %s, %v", merged, err)
	}
	if _, err := withMCPServers([]byte("not json"), nil); err == nil {
		t.Error("a ~/.claude.json that isn't JSON was overwritten")
	}
}

// sameMCPServers looks only at the MCP servers in each tool's file: what else
// the tool keeps there may change without its chat needing a restart.
func TestSameMCPServers(t *testing.T) {
	t.Parallel()
	servers := agentMCPServers("/home/dev", []string{"notion"})
	more := agentMCPServers("/home/dev", []string{"notion", "linear"})
	claude := func(state string, s []mcpServer) []byte {
		b, err := withMCPServers([]byte(state), claudeMCPServers(s))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	opencode1 := func(s []mcpServer, autonomous bool) []byte {
		b, err := openCodeConfig(opencode.V1, s, autonomous)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	opencode2 := func(s []mcpServer) []byte {
		b, err := openCodeConfig(opencode.V2, s, false)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, c := range []struct {
		name, ai string
		was, now []byte
		same     bool
	}{
		{"claude, its own state changed", "claude", claude(`{"numStartups":1}`, servers), claude(`{"numStartups":7,"projects":{}}`, servers), true},
		{"claude, a connector added", "claude", claude(`{}`, servers), claude(`{}`, more), false},
		{"claude, no file before", "claude", nil, claude(`{}`, servers), false},
		{"codex, the compact window changed", "codex", []byte(codexConfigFor("/w", servers, 100)), []byte(codexConfigFor("/w", servers, 200) + "\n[notice]\nhide = true\n"), true},
		{"codex, a connector added", "codex", []byte(codexConfigFor("/w", servers, 100)), []byte(codexConfigFor("/w", more, 100)), false},
		{"opencode, permissions changed", "opencode", opencode1(servers, false), opencode1(servers, true), true},
		{"opencode, a connector added", "opencode", opencode1(servers, false), opencode1(more, false), false},
		{"opencode, the version changed shape", "opencode", opencode1(servers, false), opencode2(servers), true},
		{"opencode 2, a connector added", "opencode", opencode2(servers), opencode2(more), false},
		{"cursor, unchanged", "cursor", cursorMCPConfig(servers), cursorMCPConfig(servers), true},
		{"cursor, a connector added", "cursor", cursorMCPConfig(servers), cursorMCPConfig(more), false},
	} {
		if got := sameMCPServers(c.ai, c.was, c.now); got != c.same {
			t.Errorf("%s: sameMCPServers = %v, want %v", c.name, got, c.same)
		}
	}
}

// The Playwright server runs behind `agentbox desktop guard`, so a call that
// never returns (browser_evaluate on a stuck page) fails back to the agent.
func TestPlaywrightRunsBehindTheGuard(t *testing.T) {
	t.Parallel()
	for _, s := range agentMCPServers("/home/dev", nil) {
		if s.name != "playwright" {
			continue
		}
		got := s.command + " " + strings.Join(s.args, " ")
		want := "/usr/local/bin/agentbox desktop guard --name Playwright --browser --timeout 3m0s -- /home/dev/.local/share/mise/shims/playwright-mcp --cdp-endpoint"
		if !strings.HasPrefix(got, want) {
			t.Errorf("the Playwright server is started as %q, want it to start with %q", got, want)
		}
		return
	}
	t.Fatal("no Playwright server")
}

// A Codex table header may have space around its keys, or quotes: it is
// still one of the mcp_servers tables to replace, never kept beside the new.
func TestCodexMCPTablesKnowEveryHeaderSpelling(t *testing.T) {
	for _, h := range []string{"[mcp_servers.agentbox]", "[ mcp_servers.agentbox ]", "[mcp_servers . agentbox]", `["mcp_servers".agentbox]`, "['mcp_servers'.agentbox]", "[mcp_servers]"} {
		if !isMCPServersHeader(h) {
			t.Errorf("%s isn't taken for an mcp_servers table", h)
		}
	}
	for _, h := range []string{"[projects.\"/w\"]", "[mcp_servers_old.x]", "[notice]", `["mcp_servers.x"]`} {
		if isMCPServersHeader(h) {
			t.Errorf("%s is taken for an mcp_servers table", h)
		}
	}
	got := string(withCodexMCPTables([]byte("model = \"m\"\n\n[ mcp_servers.agentbox ]\ncommand = \"old\"\n\n[notice]\nhide = true\n"),
		[]byte("[mcp_servers.agentbox]\ncommand = \"new\"\n")))
	if strings.Contains(got, "old") || strings.Count(got, "mcp_servers.agentbox") != 1 || !strings.Contains(got, "hide = true") || !strings.Contains(got, `model = "m"`) {
		t.Errorf("merged:\n%s", got)
	}
}

// Gemini CLI and OpenCode read JSON with comments: such a file keeps its
// settings when its MCP servers change, and one that isn't JSON at all is
// refused rather than replaced.
func TestWithJSONKeyKeepsSettingsWithComments(t *testing.T) {
	fresh := []byte(`{"mcpServers":{"agentbox":{}},"security":{}}`)
	got, err := withJSONKey([]byte("{\n  // mine\n  \"model\": \"x\", /* too */\n  \"mcpServers\": {\"old\": {}},\n}"), fresh, "mcpServers")
	if err != nil || string(got) != `{"mcpServers":{"agentbox":{}},"model":"x"}` {
		t.Errorf("withJSONKey(JSONC) = %s, %v", got, err)
	}
	if got, err := withJSONKey(nil, fresh, "mcpServers"); err != nil || string(got) != string(fresh) {
		t.Errorf("withJSONKey(nothing) = %s, %v", got, err)
	}
	if _, err := withJSONKey([]byte("{ not json"), fresh, "mcpServers"); err == nil {
		t.Error("a file that isn't JSON was replaced")
	}
}
