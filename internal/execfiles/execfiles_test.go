package execfiles

import "testing"

func TestMatch(t *testing.T) {
	for file, want := range map[string]Kind{
		".claude/settings.json":           AITool,
		".claude/settings.local.json":     AITool,
		".claude/hooks/pre.sh":            AITool,
		".gemini/settings.json":           AITool,
		".cursor/rules/a/b.mdc":           AITool,
		".cursor/mcp.json":                AITool,
		".codex/config.toml":              AITool,
		".mcp.json":                       AITool,
		".vscode/tasks.json":              Editor,
		".vscode/settings.json":           Editor,
		".github/workflows/ci.yml":        CI,
		".husky/pre-commit":               GitHook,
		"lefthook.yml":                    GitHook,
		"./.mcp.json":                     AITool,
		"":                                "",
		"src/.mcp.json":                   "",
		".claude/commands/x.md":           "",
		".github/CODEOWNERS":              "",
		".vscode/launch.json":             "",
		".github/workflows-notes.md":      "",
		"docs/.github/workflows/ci.yml":   "",
		".claude/hooks":                   "",
		"internal/execfiles/execfiles.go": "",
	} {
		r, ok := Match(file)
		if ok != (want != "") || r.Kind != want {
			t.Errorf("Match(%q) = %v, %v; want kind %q", file, r, ok, want)
		}
	}
}
