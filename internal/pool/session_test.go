//go:build linux

package pool_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/claudesession"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
	"agentbox/internal/runnerapi"
)

// A pool agent's Claude Code session survives its runner being taken away: the
// runner keeps it on the hub as it stops (SIGTERM, a Spot node preempted),
// and the agent's next runner, on another pod with another home and
// workspace, brings it back where Claude Code looks for it, naming the new
// workspace, before the chat resumes it. A runner of another agent doesn't
// get it.
func TestPoolSessionSurvivesPreemption(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users; this runs it as the test's own")
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	hub := hubtest.New(t)
	repo, main := origin(t)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	u := me(t)
	const session = "0b5e-55a1-0n"
	setup := runnerapi.Setup{Repo: repo, Branch: "main", Commit: main, User: u, Session: session, SessionKey: bytes.Repeat([]byte{7}, 32)}

	// start places the agent and has a runner (a pod) of its own take and
	// set it up, answering the runner's workspace, home, SIGTERM and end.
	var placed string // the last placement's ID
	start := func(key, branch string) (ws, home string, info runnerapi.Info, sigterm func(), done <-chan error) {
		t.Helper()
		p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: key, Repo: repo, Branch: branch})
		if err != nil {
			t.Fatal(err)
		}
		placed = p.ID
		dir := t.TempDir()
		ws, home = filepath.Join(dir, "workspace"), filepath.Join(dir, "home")
		rctx, stop := context.WithCancel(context.Background())
		ch := make(chan error, 1)
		go func() {
			ch <- runner.Run(rctx, runner.Config{
				Hub: hub.URL, Secret: hub.RunnerSecret(), Hostname: key, Version: "test",
				Workspace: ws, SecretsDir: filepath.Join(dir, "secrets"), Home: home,
				ClaimFor: 20 * time.Second, PushEvery: time.Hour, Log: logWriter{t},
			})
		}()
		t.Cleanup(stop)
		if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil); err != nil {
			t.Fatal(err)
		}
		s := setup
		s.Branch = branch
		if info, err = c.Setup(ctx, p.ID, s); err != nil {
			t.Fatal(err)
		}
		return ws, home, info, stop, ch
	}
	wait := func(done <-chan error) {
		t.Helper()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("the runner ended with %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the runner didn't exit")
		}
	}

	ws1, home1, info, sigterm, done := start("first", "main")
	if info.SessionRestored {
		t.Fatal("a session came back before any was kept")
	}
	// The chat's session, as Claude Code writes it in the pod.
	dir1 := filepath.Join(home1, ".claude", "projects", claudesession.ProjectDir(ws1))
	if err := os.MkdirAll(filepath.Join(dir1, session, "subagents"), 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := `{"sessionId":"` + session + `","cwd":"` + ws1 + `","message":"read ` + ws1 + `/README"}` + "\n"
	for name, content := range map[string]string{
		session + ".jsonl":                 transcript,
		session + "/subagents/agent.jsonl": `{"cwd":"` + ws1 + `"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir1, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A turn ends: the adapter (a script here) writes to the transcript
	// and answers the prompt, and the runner keeps the session.
	script := `read p; printf '%s\n' '{"turn":1}' >> ` + filepath.Join(dir1, session+".jsonl") + `
echo '{"jsonrpc":"2.0","id":7,"result":{"stopReason":"end_turn"}}'; sleep 600`
	d, err := c.StartDetached(ctx, placed, runnerapi.ExecRequest{Command: []string{"bash", "-c", script}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(d.Stdin, `{"jsonrpc":"2.0","id":7,"method":"session/prompt","params":{"sessionId":"`+session+`"}}`+"\n")
	for deadline := time.Now().Add(10 * time.Second); len(hub.Sessions()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session wasn't kept when the turn ended")
		}
	}
	transcript += `{"turn":1}` + "\n"
	// Written after that save, mid-turn, when the pod is preempted:
	// SIGTERM keeps it too.
	f, err := os.OpenFile(filepath.Join(dir1, session+".jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"turn":2}` + "\n")
	_ = f.Close()
	transcript += `{"turn":2}` + "\n"
	sigterm()
	wait(done)
	if got := hub.Sessions(); len(got) != 1 || got[0] != session {
		t.Fatalf("the hub kept %q, want the session", got)
	}

	// The agent is placed again, on a new pod.
	ws2, home2, info, _, _ := start("second", "main")
	if !info.SessionRestored {
		t.Fatalf("set up = %+v, want its session back", info)
	}
	dir2 := filepath.Join(home2, ".claude", "projects", claudesession.ProjectDir(ws2))
	got, err := os.ReadFile(filepath.Join(dir2, session+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.ReplaceAll(transcript, ws1, ws2); string(got) != want {
		t.Fatalf("transcript =\n%s\nwant\n%s", got, want)
	}
	if b, err := os.ReadFile(filepath.Join(dir2, session, "subagents", "agent.jsonl")); err != nil || string(b) != `{"cwd":"`+ws2+`"}` {
		t.Fatalf("subagent transcript = %q, %v", b, err)
	}

	// Another agent's runner, asking for the same session ID, gets nothing.
	git(t, strings.TrimPrefix(repo, "file://"), "branch", "other", main)
	_, home3, info, _, _ := start("third", "other")
	if info.SessionRestored {
		t.Fatal("another agent's runner got the session")
	}
	if found, _ := filepath.Glob(filepath.Join(home3, ".claude", "projects", "*", "*.jsonl")); len(found) != 0 {
		t.Fatalf("another agent's runner has %q", found)
	}

	// The hub holds nothing it can read, and one it changed, or made up,
	// doesn't come back as the agent's.
	kept := hub.Session(session)
	if !strings.HasPrefix(string(kept), hubapi.PoolSessionSealed) || strings.Contains(string(kept), "turn") {
		t.Fatalf("the hub holds %.60q", kept)
	}
	changed := bytes.Clone(kept)
	changed[len(changed)-1] ^= 1
	packed, err := claudesession.Pack(dir2, session, ws2)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"changed": changed, "made-up": packed} {
		hub.SetSession(session, data)
		if _, _, info, _, _ := start(name, "main"); info.SessionRestored {
			t.Errorf("a session the hub %s came back", name)
		}
	}
}
