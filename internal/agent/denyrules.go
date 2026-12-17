package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"agentbox/internal/state"
)

// DenyRules are the permission rules every Claude Code agent's settings.json
// denies, unless its project turns them off (Project.DenyRulesOff). An agent
// runs on its own, in auto mode (agentMode), and these are what no mode may
// do: throw away work that isn't committed, merge a pull request, which is the
// user's call, or read a file of secrets. A deny rule holds in every mode,
// bypass included, and whichever settings file has it, so a project's own
// .claude/settings.json can add to them but can't allow them back.
//
// They go into the user's ~/.claude/settings.json in the agent's machine, the
// file AgentBox already merges its model, hooks and environment into, and
// never into the worktree's .claude/settings.json, which is the project's.
//
// A Bash rule is the command alone and the command with arguments: with
// " *" a rule needs something after the space. Each git rule comes again
// after `git -C *`, which models write as often as not, and which Claude Code
// 2.1.337 let past the plain rule in auto mode: the `*` there can take more
// than the directory, so `git -C dir commit -m "clean up"` is refused too,
// and the agent commits from the directory instead. Claude Code checks each
// part of a compound command (`cd x && git clean -fd`) on its own. It can't
// see through an alias or a script, so these catch what an agent reaches for,
// not every way there is.
//
// A Read rule also stops `cat`, `head` and the like on the file in Bash
// (checked against Claude Code 2.1.349). So the .env rules name the files
// that hold secrets and leave .env.example, .env.sample and .env.template
// readable: a new project is set up from those. A project's own oddly named
// env files (secrets.env, .env.backup) aren't covered.
var DenyRules = []string{
	"Bash(git reset --hard)",
	"Bash(git reset --hard *)",
	"Bash(git clean)",
	"Bash(git clean *)",
	"Bash(git checkout -- *)",
	"Bash(git restore)",
	"Bash(git restore *)",
	"Bash(git stash drop)",
	"Bash(git stash drop *)",
	"Bash(git stash clear)",
	"Bash(git -C * reset --hard)",
	"Bash(git -C * reset --hard *)",
	"Bash(git -C * clean)",
	"Bash(git -C * clean *)",
	"Bash(git -C * checkout -- *)",
	"Bash(git -C * restore)",
	"Bash(git -C * restore *)",
	"Bash(git -C * stash drop)",
	"Bash(git -C * stash drop *)",
	"Bash(git -C * stash clear)",
	"Bash(gh pr merge)",
	"Bash(gh pr merge *)",
	"Read(**/.env)",
	"Read(**/.envrc)",
	"Read(**/.env.local)",
	"Read(**/.env.*.local)",
	"Read(**/.env.development)",
	"Read(**/.env.dev)",
	"Read(**/.env.production)",
	"Read(**/.env.prod)",
	"Read(**/.env.staging)",
	"Read(**/.env.stage)",
	"Read(**/.env.test)",
	"Read(**/.env.ci)",
	"Read(**/.env.preview)",
}

// withDenyRules merges DenyRules into settings.json's permissions.deny, or
// takes them out again when on is false, leaving every other rule (the user's,
// a hook's) and every other setting as it was. It returns nil when the file
// already says that, like withClaudeKey. A rule dropped from DenyRules in a
// later release stays in agents made before; it is only ever added to.
func withDenyRules(on bool) func([]byte) ([]byte, error) {
	return func(existing []byte) ([]byte, error) {
		settings := map[string]json.RawMessage{}
		if trimmed := bytes.TrimSpace(existing); len(trimmed) > 0 {
			if err := json.Unmarshal(trimmed, &settings); err != nil {
				return nil, fmt.Errorf("its settings.json isn't a JSON object, so adding deny rules to it would lose what's there: %w", err)
			}
		}
		permissions := map[string]json.RawMessage{}
		if raw, ok := settings["permissions"]; ok {
			if err := json.Unmarshal(raw, &permissions); err != nil {
				return nil, fmt.Errorf("its settings.json has permissions that aren't an object, so adding to them would lose what's there: %w", err)
			}
		}
		var deny []json.RawMessage
		if raw, ok := permissions["deny"]; ok {
			if err := json.Unmarshal(raw, &deny); err != nil {
				return nil, fmt.Errorf("its settings.json has a permissions.deny that isn't a list, so adding to it would lose what's there: %w", err)
			}
		}
		rule := func(r json.RawMessage) string {
			var s string
			_ = json.Unmarshal(r, &s) // not a string: no rule of ours
			return s
		}
		var out []json.RawMessage
		changed := false
		for _, r := range deny {
			if !on && slices.Contains(DenyRules, rule(r)) {
				changed = true
				continue
			}
			out = append(out, r)
		}
		if on {
			for _, want := range DenyRules {
				if !slices.ContainsFunc(out, func(r json.RawMessage) bool { return rule(r) == want }) {
					raw, err := json.Marshal(want)
					if err != nil {
						return nil, err
					}
					out = append(out, raw)
					changed = true
				}
			}
		}
		if !changed {
			return nil, nil
		}
		if len(out) == 0 {
			delete(permissions, "deny")
		} else {
			raw, err := json.Marshal(out)
			if err != nil {
				return nil, err
			}
			permissions["deny"] = raw
		}
		if len(permissions) == 0 {
			return withClaudeKey(existing, "permissions", nil, false)
		}
		return withClaudeKey(existing, "permissions", permissions, true)
	}
}

// denyRulesOn reads whether a's project wants DenyRules. A project that
// can't be read gets them: it is the safe side, and the default.
func (m *Manager) denyRulesOn(ctx context.Context, a state.Agent) bool {
	p, err := m.Store.Project(ctx, a.Project)
	if err != nil {
		m.logf("%s: reading whether its project wants the deny rules: %v", a.Ref(), err)
		return true
	}
	return !p.DenyRulesOff
}
