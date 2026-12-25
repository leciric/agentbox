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

// Loaded names what AI tools, editors and the programs AgentBox starts in a
// project's folder read there by themselves, before anybody decides to run
// anything: settings, hooks, plugins, MCP servers and instructions, and
// environment and version files that change what a command means. An agent on a
// stranger's pull request has none of them in its folder, its own project's
// included, at any depth (gitrepo.HideFiles).
//
// It is wider than Rules, which is a warning and says nothing about
// instructions, and it has no CI: workflows don't run here.
var Loaded = []string{
	// Claude Code, and the instructions most tools read.
	".claude", ".mcp.json", "CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", "AGENTS.override.md", ".agents",
	// Codex, Gemini CLI, Cursor, OpenCode and GitHub Copilot CLI.
	".codex", ".gemini", "GEMINI.md", ".cursor", ".cursorrules",
	".opencode", "opencode.json", "opencode.jsonc",
	".copilot", ".github/copilot", ".github/copilot-instructions.md", ".github/instructions", ".github/hooks",
	".github/agents", ".github/skills", ".github/prompts", ".github/mcp.json",
	// Editors.
	".vscode",
	// Git hooks a repository ships.
	".husky", ".githooks", ".lefthook", "lefthook.y*ml", "lefthook.toml", "lefthook.json", ".lefthook.y*ml", ".lefthook.toml", ".lefthook.json",
	".pre-commit-config.yaml",
	// The environment: Gemini CLI, and tools built with Bun, read .env from
	// the folder they start in, and Bun runs what bunfig.toml preloads. mise,
	// whose shims start every tool here, takes a path to run from its own.
	".envrc", ".env", ".env.local", ".env.development", ".env.production", ".env.test", ".env.*.local", "bunfig.toml",
	"mise.toml", "mise.*.toml", ".mise.toml", ".mise.*.toml", "mise/config*.toml", "mise/conf.d", ".mise", ".config/mise", ".config/mise.toml", ".config/mise.*.toml", ".tool-versions",
}
