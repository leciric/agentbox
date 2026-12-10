package agent

import "testing"

func TestClaudeProjectDir(t *testing.T) {
	for dir, want := range map[string]string{
		"/workspace": "-workspace",
		"/home/dev/.local/share/agentbox/worktrees/hello-stack/agent-01": "-home-dev--local-share-agentbox-worktrees-hello-stack-agent-01",
		"/w/my_project.v2": "-w-my-project-v2",
	} {
		if got := ClaudeProjectDir(dir); got != want {
			t.Errorf("ClaudeProjectDir(%q) = %q, want %q", dir, got, want)
		}
	}
}
