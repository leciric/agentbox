//go:build integration

package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// liveIncus is the tests' fake Incus with `exec` run here, in a shell: the
// daemon's goal checks run their command in the agent's machine, which on a
// machine without Incus is this one, in the agent's worktree.
const liveIncus = `case "$1" in
  exec) for last; do :; done; exec sh -c "$last" ;;
esac
` + statefulIncus

// TestGoalsWithClaudeCode drives both kinds of goal through real Claude Code
// sessions (claude-agent-acp), with the daemon's own goal code in between:
//
//   - agent-01 has a goal AgentBox drives, checked by a command, whose task
//     allows one line of a file per turn: it takes the daemon sending it back
//     twice to meet it;
//   - agent-02 is given Claude Code's own /goal, which keeps it going inside
//     one prompt: AgentBox only shows it, set and then met.
//
// It runs the model: it needs AGENTBOX_CLAUDE_LIVE, and a Claude Code login
// (CLAUDE_CODE_OAUTH_TOKEN, or DEMO_CLAUDE_TOKEN in its place).
// AGENTBOX_GOAL_HOLD=<file> keeps the daemon up once it is done, writing its
// socket's path to the file, until the file is removed: the desktop app run
// with AGENTBOX_SOCKET pointing there shows the two agents' goals.
func TestGoalsWithClaudeCode(t *testing.T) {
	if os.Getenv("AGENTBOX_CLAUDE_LIVE") == "" {
		t.Skip("set AGENTBOX_CLAUDE_LIVE to run Claude Code for real")
	}
	adapter, err := exec.LookPath(cmpEnv("AGENTBOX_CLAUDE_ACP", "claude-agent-acp"))
	if err != nil {
		t.Skip("claude-agent-acp isn't installed on this machine")
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	token := cmpEnv("CLAUDE_CODE_OAUTH_TOKEN", os.Getenv("DEMO_CLAUDE_TOKEN"))
	ctx := context.Background()
	launch := func(ctx context.Context, a state.Agent, _ func(string)) (*chat.Process, error) {
		cmd := exec.CommandContext(ctx, adapter)
		cmd.Dir = a.Worktree
		// The tests' environment points Anthropic at nothing (TestMain) and
		// git at an empty home: Claude Code gets the real ones.
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "ANTHROPIC_BASE_URL=") && !strings.HasPrefix(kv, "HOME=") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, "HOME="+me.HomeDir, "ANTHROPIC_MODEL=sonnet")
		if token != "" {
			cmd.Env = append(cmd.Env, "CLAUDE_CODE_OAUTH_TOKEN="+token)
		}
		return chat.StartCommand(cmd)
	}
	instances := `[` + liveInstance("agent-01") + `,` + liveInstance("agent-02") + `]`
	root := t.TempDir()
	d := startTestDaemon(t, root, liveIncus, testConfig{instances: instances, setup: func(s *Server) {
		s.chat.Launch = launch
		s.chat.Prepare = func(context.Context, state.Agent, string, int64) error { return nil }
	}})
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}

	// The goal AgentBox drives, through the code create_agent runs.
	native := addAgent(t, d, repo, "hello-stack", "agent-01", "Three lines, checked by AgentBox")
	spec, err := checkGoal(&api.GoalSpec{
		Objective: "lines.txt holds exactly three lines: one, two, three",
		Checks:    []api.GoalCheck{{Kind: api.GoalCheckCommand, Command: `printf 'one\ntwo\nthree\n' | cmp -s - lines.txt`}},
		Budget:    4,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := "Append the next missing line to lines.txt (creating it if needed): the lines are one, two, three, in that order. " +
		"Write exactly ONE line in this turn, check the file, then end your turn. Never write two lines in one turn."
	if _, err := d.srv.chat.Send(native, d.srv.startGoal(ctx, native, spec, task)); err != nil {
		t.Fatal(err)
	}

	// Claude Code's own /goal.
	tool := addAgent(t, d, repo, "hello-stack", "agent-02", "Claude Code's own /goal")
	if _, err := d.client.SendChat(ctx, tool.Ref(), "/goal The file pair.txt in the current directory has exactly 2 lines: alpha, beta. Write only ONE line per turn, then end your turn."); err != nil {
		t.Fatal(err)
	}

	goal := func(a state.Agent) *api.AgentGoal {
		info, err := d.client.Agent(ctx, a.Ref())
		if err != nil {
			t.Fatal(err)
		}
		return info.Goal
	}
	done := func(a state.Agent) bool { g := goal(a); return g != nil && g.Status != api.GoalActive }
	// Somebody at each chat says yes to whatever it asks: these agents
	// aren't autonomous.
	approve := func(a state.Agent) {
		th, err := d.srv.chat.Thread(a)
		if err != nil {
			return
		}
		for _, it := range th.Items {
			if it.Kind != "permission" || it.Permission == nil || it.Permission.Outcome != "" {
				continue
			}
			for _, o := range it.Permission.Options {
				if strings.HasPrefix(o.Kind, "allow") {
					if _, err := d.srv.chat.Answer(a, it.ID, o.ID); err != nil {
						t.Logf("answering %q: %v", it.Permission.Title, err)
					}
					break
				}
			}
		}
	}
	deadline := time.Now().Add(15 * time.Minute)
	for !(done(native) && done(tool)) {
		approve(native)
		approve(tool)
		if time.Now().After(deadline) {
			t.Fatalf("timed out: agent-01's goal %+v, agent-02's %+v", goal(native), goal(tool))
		}
		time.Sleep(2 * time.Second)
	}

	g := goal(native)
	t.Logf("agent-01's goal: %+v", *g)
	if g.Status != api.GoalMet || g.Continuations < 1 {
		t.Errorf("agent-01's goal = %+v, want met after being sent back", g)
	}
	if b, _ := os.ReadFile(filepath.Join(native.Worktree, "lines.txt")); string(b) != "one\ntwo\nthree\n" {
		t.Errorf("lines.txt = %q", b)
	}
	g = goal(tool)
	t.Logf("agent-02's goal: %+v", *g)
	if g.Status != api.GoalMet || g.Source != api.GoalSourceTool {
		t.Errorf("agent-02's goal = %+v, want Claude Code's, met", g)
	}
	for _, a := range []state.Agent{native, tool} {
		th, err := d.srv.chat.Thread(a)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, it := range th.Items {
			switch it.Kind {
			case "goal", "user", "notice":
				lines = append(lines, fmt.Sprintf("%s: %s", it.Kind, firstLineOf(it.Text)))
			case "assistant":
				if strings.HasPrefix(it.Text, "Goal set") {
					t.Errorf("%s: the tool's Goal set line is a message: %q", a.Name, it.Text)
				}
				lines = append(lines, "assistant: "+firstLineOf(it.Text))
			}
		}
		t.Logf("%s's chat:\n  %s", a.Name, strings.Join(lines, "\n  "))
	}

	if hold := os.Getenv("AGENTBOX_GOAL_HOLD"); hold != "" {
		if err := os.WriteFile(hold, []byte(d.paths.Socket()), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("holding the daemon at %s until %s is removed", d.paths.Socket(), hold)
		for {
			if _, err := os.Stat(hold); err != nil {
				break
			}
			time.Sleep(time.Second)
		}
	}
}

func liveInstance(name string) string {
	return fmt.Sprintf(`{"name":"ab-hello-stack-%s","status":"Running","config":{},"expanded_config":{},`+
		`"state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.8.8.2"}]}}}}`, name)
}

func cmpEnv(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func liveInstanceOf(project, name string) string {
	return fmt.Sprintf(`{"name":"ab-%s-%s","status":"Running","config":{},"expanded_config":{},`+
		`"state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.8.8.2"}]}}}}`, project, name)
}
