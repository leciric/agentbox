package daemon

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

func TestContextOf(t *testing.T) {
	at := time.Now()
	if got := contextOf(chat.ContextFill{}); got != nil {
		t.Errorf("contextOf(none) = %+v", got)
	}
	if got := contextOf(chat.ContextFill{Used: 415_000, Size: 500_000, At: at}); got.Percent != 83 || got.At == nil || !got.At.Equal(at) {
		t.Errorf("contextOf() = %+v", got)
	}
	if got := contextOf(chat.ContextFill{Used: 600_000, Size: 500_000}); got.Percent != 100 || got.At != nil {
		t.Errorf("contextOf(over) = %+v", got)
	}
}

func TestStuckOfSaysOnlyWhileIdle(t *testing.T) {
	testutil.GitEnv(t)
	dir := t.TempDir()
	wt := filepath.Join(t.TempDir(), "wt")
	testutil.Git(t, dir, "init", "-q", "-b", "main")
	testutil.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	testutil.Git(t, dir, "worktree", "add", "-q", "-b", "a", wt)
	testutil.Git(t, wt, "commit", "-q", "--allow-empty", "-m", "a")
	testutil.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "b")
	if out, err := exec.Command("git", "-C", wt, "merge", "--no-ff", "--no-commit", "main").CombinedOutput(); err != nil {
		t.Fatalf("git merge: %v: %s", err, out)
	}

	chatting := agent.Status{Agent: state.Agent{Worktree: wt, Interface: state.InterfaceChat}, State: "running"}
	terminal := chatting
	terminal.Interface = state.InterfaceCLI
	stopped := terminal
	stopped.State = "stopped"
	for name, tc := range map[string]struct {
		st    agent.Status
		info  api.Agent
		stuck bool
	}{
		"ready":                   {chatting, api.Agent{Chat: api.ChatReady}, true},
		"no session":              {chatting, api.Agent{}, true},
		"its tool stopped":        {chatting, api.Agent{Chat: api.ChatError}, true},
		"working":                 {chatting, api.Agent{Chat: api.ChatRunning}, false},
		"asking":                  {chatting, api.Agent{Chat: api.ChatWaiting}, false},
		"starting":                {chatting, api.Agent{Chat: api.ChatStarting}, false},
		"background work":         {chatting, api.Agent{Chat: api.ChatReady, Background: []string{"tests"}}, false},
		"in its terminal":         {terminal, api.Agent{}, false},
		"terminal, stopped":       {stopped, api.Agent{}, true},
		"worktree not in any git": {agent.Status{Agent: state.Agent{Worktree: t.TempDir()}}, api.Agent{}, false},
	} {
		got := stuckOf(tc.st, tc.info)
		if (got != nil) != tc.stuck || got != nil && (got.Git != api.GitMerge || got.Since.IsZero()) {
			t.Errorf("%s: stuckOf() = %+v, want stuck %v", name, got, tc.stuck)
		}
	}
}
