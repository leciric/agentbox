// Package execfiles knows which files in a repository make an AI tool, an
// editor or CI run code, so the review can point at a branch that adds or
// changes one.
//
// The AI Hulud worm (https://www.air.security/blog-posts/ai-hulud) spreads by
// committing exactly these files: a Claude Code hook, an MCP server, a VS Code
// task or a workflow that runs a credential stealer the next time somebody
// opens the project. An agent's honest work rarely needs them, so the review
// asks the agent to say why. It is a warning, never a block.
//
// Rules is the one place the list lives: add a line to cover another file.
package execfiles

import (
	"path"
	"strings"
)

// Kind says what runs the code, for the label the review shows.
type Kind string

const (
	AITool  Kind = "ai-tool" // an AI coding tool's settings, hooks, rules or MCP servers
	Editor  Kind = "editor"  // an editor's tasks and settings
	CI      Kind = "ci"      // a CI workflow
	GitHook Kind = "git-hook"
)

// Rule is one file or directory of files. Pattern is relative to the
// repository root and matched with path.Match; a trailing "/" means
// everything under that directory, at any depth.
type Rule struct {
	Pattern string
	Kind    Kind
}

// Rules are the files that make tools run code.
var Rules = []Rule{
	{".claude/settings*.json", AITool},
	{".claude/hooks/", AITool},
	{".gemini/settings.json", AITool},
	{".cursor/rules/", AITool},
	{".cursor/mcp.json", AITool},
	{".codex/config.toml", AITool},
	{".mcp.json", AITool},
	{".vscode/tasks.json", Editor},
	{".vscode/settings.json", Editor},
	{".github/workflows/", CI},
	// Git hooks a repository ships, for the hook managers that install them.
	{".husky/", GitHook},
	{".githooks/", GitHook},
	{".pre-commit-config.yaml", GitHook},
	{"lefthook.yml", GitHook},
	{"lefthook.yaml", GitHook},
	{".lefthook/", GitHook},
}

// Match reports the rule file (a path relative to the repository root, with
// "/" separators) falls under.
func Match(file string) (Rule, bool) {
	file = strings.TrimPrefix(path.Clean(file), "./")
	for _, r := range Rules {
		if dir, ok := strings.CutSuffix(r.Pattern, "/"); ok {
			if strings.HasPrefix(file, dir+"/") {
				return r, true
			}
			continue
		}
		if ok, _ := path.Match(r.Pattern, file); ok {
			return r, true
		}
	}
	return Rule{}, false
}
