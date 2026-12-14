package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

// switchAgent is a running Claude Code agent with one settled turn, in a
// daemon whose fake machine has Codex only once the test creates hasCodex,
// and keeps what is written into it in $INCUS_LOG.stdin.
func switchAgent(t *testing.T) (d testDaemon, a state.Agent, hasCodex string) {
	t.Helper()
	root := t.TempDir()
	hasCodex = filepath.Join(root, "has-codex")
	d = startTestDaemon(t, root, `case "$1" in
  list) echo '[{"name":"ab-hello-stack-agent-01","status":"Running"}]' ;;
  exec)
    echo "$*" >> "$INCUS_LOG"
    case "$*" in
      *"command -v"*) if [ -e '`+hasCodex+`' ]; then echo codex; fi ;;
      *" sh -c "*) cat >> "$INCUS_LOG.stdin" ;;
    esac ;;
esac
exit 0`)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	creds := credentials.Store{Dir: d.paths.Credentials()}
	if err := creds.SaveClaudeToken("default", "sk-ant-oat01-default"); err != nil {
		t.Fatal(err)
	}
	worktree := d.paths.Worktree("hello-stack", "agent-01")
	commit := testutil.Git(t, repo, "rev-parse", "HEAD")
	testutil.Git(t, repo, "worktree", "add", "--quiet", "-b", "agentbox/agent-01", worktree, commit)
	a = state.Agent{
		Project: "hello-stack", Name: "agent-01", Title: "Reminders page", Instance: "ab-hello-stack-agent-01",
		AI: "claude", ClaudeAccount: "default", Branch: "agentbox/agent-01", BaseRef: "main", BaseCommit: commit,
		Worktree: worktree, Status: state.AgentReady, CreatedAt: time.Now(), Interface: state.InterfaceChat,
	}
	if err := d.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var rows []state.ChatItem
	for i, it := range []api.ChatItem{
		{ID: "u1", Turn: "u1", Kind: "user", Text: "remember the word pelican", Result: &api.ChatTurnResult{State: "completed"}},
		{ID: "a1", Turn: "u1", Kind: "assistant", Text: "Remembered."},
	} {
		it.CreatedAt, it.UpdatedAt = now, now
		data, _ := json.Marshal(it)
		rows = append(rows, state.ChatItem{ID: it.ID, Position: int64(i), Data: data})
	}
	if err := d.srv.store.SaveChatItems(ctx, a.Project, a.Name, rows); err != nil {
		t.Fatal(err)
	}
	return d, a, hasCodex
}

// An agent's chat switches to Codex at once: the picker says what its machine
// has and what AgentBox can sign in to, a tool the machine lacks or has no
// login for is refused with the agent untouched, and the switch writes the
// chosen Codex account's login into the machine, records the tool and
// account, and hands the conversation to the new session.
func TestAgentChatSwitchesToolBetweenTurns(t *testing.T) {
	t.Parallel()
	d, a, hasCodex := switchAgent(t)
	ctx := context.Background()
	creds := credentials.Store{Dir: d.paths.Credentials()}

	runners, err := d.client.ChatRunnersOf(ctx, a.Ref())
	if err != nil {
		t.Fatal(err)
	}
	byTool := map[string]api.LeadRunner{}
	for _, r := range runners.Runners {
		byTool[r.Tool] = r
	}
	if runners.Tool != "claude" || runners.Account != "default" || !byTool["claude"].Ready {
		t.Errorf("runners = %+v, want Claude Code on default, ready", runners)
	}
	if c := byTool["codex"]; c.Ready || !c.Missing || !strings.Contains(c.Reason, "has no Codex") {
		t.Errorf("codex = %+v, want missing from the machine, saying so", c)
	}
	if o := byTool["opencode"]; o.Ready || !o.Missing {
		t.Errorf("opencode = %+v, want missing from the machine", o)
	}

	// Not in the machine.
	if _, err := d.client.SetChatRunnerOf(ctx, a.Ref(), api.LeadRunnerRequest{Tool: "codex"}); err == nil || !strings.Contains(err.Error(), "has no Codex") {
		t.Fatalf("switching to a Codex the machine lacks: %v", err)
	}
	// In the machine, but no login.
	if err := os.WriteFile(hasCodex, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.SetChatRunnerOf(ctx, a.Ref(), api.LeadRunnerRequest{Tool: "codex"}); err == nil || !strings.Contains(err.Error(), "agentbox auth codex") {
		t.Fatalf("switching to Codex with no login: %v", err)
	}
	if got, _ := d.srv.store.Agent(ctx, a.Project, a.Name); got.AI != "claude" {
		t.Fatalf("a refused switch moved the agent to %q", got.AI)
	}
	for _, name := range []string{"", "work"} {
		if err := creds.SaveToolAccount("codex", "", name, []byte(`{"OPENAI_API_KEY":"sk-`+name+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.client.SetChatRunnerOf(ctx, a.Ref(), api.LeadRunnerRequest{Tool: "codex", Account: "nope"}); err == nil {
		t.Fatal("switched to a Codex account that doesn't exist")
	}

	session, err := d.client.SetChatRunnerOf(ctx, a.Ref(), api.LeadRunnerRequest{Tool: "codex", Account: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if session.Tool != "codex" {
		t.Errorf("session tool %q, want codex", session.Tool)
	}
	got, err := d.srv.store.Agent(ctx, a.Project, a.Name)
	if err != nil || got.AI != "codex" || got.CodexAccount != "work" {
		t.Errorf("agent after the switch: ai %q, codex account %q (%v); want codex on work", got.AI, got.CodexAccount, err)
	}
	log, _ := os.ReadFile(filepath.Join(d.root, "incus.log"))
	written, _ := os.ReadFile(filepath.Join(d.root, "incus.log.stdin"))
	if !strings.Contains(string(log), ".codex/auth.json") || !strings.Contains(string(written), "sk-work") {
		t.Errorf("the work account's Codex login wasn't written into the machine:\n%s", log)
	}
	if strings.Contains(string(written), "CLAUDE_CODE_OAUTH_TOKEN") {
		t.Error("the env file written for Codex still carries Claude Code's token")
	}
	th, err := d.srv.chat.Thread(got)
	if err != nil {
		t.Fatal(err)
	}
	last := th.Items[len(th.Items)-1]
	if last.Kind != "notice" || !strings.Contains(last.Text, "Switched from Claude Code to Codex") || !strings.Contains(last.Handoff, "pelican") {
		t.Errorf("last item = %+v, want the switch's notice carrying the conversation", last)
	}
	stored, err := d.srv.store.Chat(ctx, a.Project, a.Name)
	if err != nil || !strings.Contains(stored.Handoff, "pelican") {
		t.Errorf("stored handoff %q (%v), want the conversation for Codex's first prompt", stored.Handoff, err)
	}

	// And back to Claude Code, on the account it held: its token goes back
	// into the env file.
	if err := os.Remove(filepath.Join(d.root, "incus.log.stdin")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.SetChatRunnerOf(ctx, a.Ref(), api.LeadRunnerRequest{Tool: "claude"}); err != nil {
		t.Fatal(err)
	}
	got, _ = d.srv.store.Agent(ctx, a.Project, a.Name)
	written, _ = os.ReadFile(filepath.Join(d.root, "incus.log.stdin"))
	if got.AI != "claude" || got.ClaudeAccount != "default" || !strings.Contains(string(written), "sk-ant-oat01-default") {
		t.Errorf("back on Claude Code: ai %q, account %q, token written %v", got.AI, got.ClaudeAccount, strings.Contains(string(written), "sk-ant-oat01-default"))
	}

	// A lead keeps its own way of switching.
	if _, err := d.client.SetChatRunnerOf(ctx, "hello-stack/agent-99", api.LeadRunnerRequest{Tool: "codex"}); err == nil {
		t.Error("switched an agent that doesn't exist")
	}
}
