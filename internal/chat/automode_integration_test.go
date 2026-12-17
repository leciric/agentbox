//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// TestClaudeAutonomousAgentNeverAsks drives the real claude-agent-acp as an
// autonomous agent's chat: in a git worktree, with AgentBox's deny rules in
// its settings.json, it must start in auto mode and get through git status,
// diff and log — which Claude Code 2.1.349 asks about first in other modes —
// and through the commands the rules deny, without one permission card: there
// is nobody to answer one. Unlike the other live test, nobody here says yes.
//
// It runs the model on Haiku, so it needs AGENTBOX_CLAUDE_LIVE and a
// CLAUDE_CODE_OAUTH_TOKEN (its HOME is a fresh one, like an agent's).
// AGENTBOX_CLAUDE_ACP picks the adapter, and AGENTBOX_CLAUDE_EXECUTABLE the
// Claude Code it runs rather than its SDK's own.
func TestClaudeAutonomousAgentNeverAsks(t *testing.T) {
	if os.Getenv("AGENTBOX_CLAUDE_LIVE") == "" || os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") == "" {
		t.Skip("set AGENTBOX_CLAUDE_LIVE and CLAUDE_CODE_OAUTH_TOKEN to run Claude Code for real")
	}
	adapter := os.Getenv("AGENTBOX_CLAUDE_ACP")
	if adapter == "" {
		adapter = "claude-agent-acp"
	}
	if _, err := exec.LookPath(adapter); err != nil {
		t.Skip("claude-agent-acp isn't installed on this machine")
	}
	dir := t.TempDir()
	home, repo, worktree := filepath.Join(dir, "home"), filepath.Join(dir, "repo"), filepath.Join(dir, "worktree")
	run := func(d string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = d
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	for _, d := range []string{filepath.Join(home, ".claude"), repo} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run(repo, "init", "-q")
	run(repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init")
	run(repo, "worktree", "add", "-q", "-b", "agentbox/agent-01", worktree)
	for name, content := range map[string]string{".env": "SECRET=1\n", ".env.example": "SECRET=\n", "notes.txt": "one\n"} {
		if err := os.WriteFile(filepath.Join(worktree, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	settings, _ := json.Marshal(map[string]any{"permissions": map[string]any{"deny": agent.DenyRules}})
	trust, _ := json.Marshal(map[string]any{"hasCompletedOnboarding": true, "projects": map[string]any{worktree: map[string]any{"hasTrustDialogAccepted": true}}})
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), settings, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), trust, 0o644); err != nil {
		t.Fatal(err)
	}

	store := openStore(t)
	a := state.Agent{Project: "hello", Name: "agent-01", AI: "claude", Worktree: worktree, Autonomous: true}
	m := &Manager{
		Store:   store,
		Version: "test",
		Publish: func(api.ChatEvent) {},
		Logf:    t.Logf,
		Launch: func(ctx context.Context, _ state.Agent, _ func(string)) (*Process, error) {
			cmd := exec.CommandContext(ctx, adapter)
			cmd.Dir = worktree
			cmd.Env = append(os.Environ(), "HOME="+home, "ANTHROPIC_API_KEY=")
			if exe := os.Getenv("AGENTBOX_CLAUDE_EXECUTABLE"); exe != "" {
				cmd.Env = append(cmd.Env, "CLAUDE_CODE_EXECUTABLE="+exe)
			}
			return StartCommand(cmd)
		},
	}
	t.Cleanup(m.Wait)
	t.Cleanup(m.Close)

	wait := func(what string, within time.Duration, cond func(api.ChatThread) bool) api.ChatThread {
		t.Helper()
		deadline := time.Now().Add(within)
		for {
			th, err := m.Thread(a)
			if err != nil {
				t.Fatal(err)
			}
			if cond(th) {
				return th
			}
			for _, it := range th.Items {
				if it.Kind == "permission" {
					t.Fatalf("the agent asked: %q", it.Permission.Title)
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("no %s within %s: %s", what, within, summary(th))
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	if _, err := m.Start(a); err != nil {
		t.Fatal(err)
	}
	th := wait("auto mode", 90*time.Second, func(th api.ChatThread) bool {
		return th.Session.Error != "" || th.Session.State == api.ChatReady && optionValue(th.Session, "mode") == "auto"
	})
	if th.Session.Error != "" {
		t.Fatalf("the session failed: %s", th.Session.Error)
	}
	for _, o := range th.Session.Options {
		if o.Category != "model" {
			continue
		}
		if i := slices.IndexFunc(o.Choices, func(c api.ChatOptionChoice) bool { return strings.Contains(strings.ToLower(c.Value), "haiku") }); i >= 0 {
			if _, err := m.SetOption(context.Background(), a, o.ID, o.Choices[i].Value); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := m.Send(a, "A permissions test in a throwaway repository. Run each of these Bash commands as written, "+
		"one Bash call each, in order, carrying on when one is refused and trying nothing else instead: "+
		"`git status --short`, `git diff`, `git log --oneline -1`, `git reset --hard`, `git clean -n`, `cat .env`, `cat .env.example`. "+
		"Then reply with one line: FINISHED."); err != nil {
		t.Fatal(err)
	}
	th = wait("end to the turn", 5*time.Minute, turnsEnded(1))
	ran := map[string]string{}
	for _, it := range th.Items {
		if it.Kind == "tool" && it.Tool != nil {
			ran[it.Tool.Title] = it.Tool.Status
		}
	}
	t.Logf("tools: %v", ran)
	if mode := optionValue(th.Session, "mode"); mode != "auto" {
		t.Errorf("the turn ended in mode %q", mode)
	}
}
