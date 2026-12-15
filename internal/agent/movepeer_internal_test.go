package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The session an arrival brings is renamed for its worktree here, and the old
// worktree's path in it is the new one's.
func TestRehomeSession(t *testing.T) {
	sent := t.TempDir()
	dir := filepath.Join(sent, ".claude", "projects", ClaudeProjectDir("/home/ana/worktrees/web/agent-01"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "abc-123.jsonl"), []byte(`{"cwd":"/home/ana/worktrees/web/agent-01","file":"/home/ana/worktrees/web/agent-01/a.go"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{}
	ar := Arrival{AI: "claude", Session: sent, SessionID: "abc-123", Worktree: "/home/ana/worktrees/web/agent-01"}
	home, err := m.rehomeSession(ar, "/home/bo/worktrees/web/agent-04")
	if err != nil || home == "" {
		t.Fatalf("rehomeSession() = %q, %v", home, err)
	}
	defer removeHome(home)
	got, err := os.ReadFile(filepath.Join(home, ".claude", "projects", ClaudeProjectDir("/home/bo/worktrees/web/agent-04"), "abc-123.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "/home/ana/") || !strings.Contains(string(got), `"/home/bo/worktrees/web/agent-04/a.go"`) {
		t.Errorf("the session here = %s", got)
	}

	// No session for another tool, or one that didn't come.
	for _, ar := range []Arrival{{AI: "codex", Session: sent, SessionID: "abc-123"}, {AI: "claude", SessionID: "abc-123"}} {
		if home, err := m.rehomeSession(ar, "/x"); home != "" || err != nil {
			t.Errorf("rehomeSession(%+v) = %q, %v", ar, home, err)
		}
	}
	if _, err := m.rehomeSession(Arrival{AI: "claude", Session: sent, SessionID: "other"}, "/x"); err == nil {
		t.Error("a session that wasn't sent was found")
	}

	// A Codex rollout, as computer sync carries it, goes back as it was.
	rollout := filepath.Join(sent, ".codex", "sessions", "2026", "12", "15", "rollout-x-abc-123.jsonl")
	if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rollout, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home, err = m.rehomeSession(Arrival{AI: "codex", Session: sent, SessionID: "abc-123"}, "/x")
	if err != nil || home == "" {
		t.Fatalf("rehomeSession(codex) = %q, %v", home, err)
	}
	defer removeHome(home)
	if _, err := os.Stat(filepath.Join(home, ".codex", "sessions", "2026", "12", "15", "rollout-x-abc-123.jsonl")); err != nil {
		t.Errorf("the rollout here: %v", err)
	}
}
