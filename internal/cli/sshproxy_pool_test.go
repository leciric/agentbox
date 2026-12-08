//go:build linux

package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/cli"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
	"agentbox/internal/runner"
)

type poolRunnerLog struct{ t *testing.T }

func (w poolRunnerLog) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// startPoolRunner runs a real runner against hub until the test ends.
func startPoolRunner(t *testing.T, hub *hubtest.Hub) {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = runner.Run(ctx, runner.Config{
			Hub: hub.URL, Secret: hub.RunnerSecret(), Hostname: "runner-1", Version: "test",
			Workspace: filepath.Join(dir, "workspace"), SecretsDir: filepath.Join(dir, "secrets"),
			ClaimFor: 20 * time.Second, PushEvery: time.Hour, Log: poolRunnerLog{t},
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
	})
}

// An editor's ssh reaches a pool agent's machine through its runner: the
// bytes ssh-proxy is given go to what runs in the pod, and what that writes
// comes back, as they do through `incus exec` for a machine on Incus, which a
// runner pod isn't.
func TestSSHProxyReachesAPoolAgentThroughItsRunner(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root, the runner makes users; this runs it as the test's own")
	}
	isolate(t)
	// What the daemon answers is run with this binary, as agentbox.
	t.Setenv(actAsAgentbox, "1")
	// An Incus that is there would be the wrong way in: it prints what it was
	// asked, which is not what the pod answers.
	fakeIncusOnPath(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	hub := hubtest.New(t)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub.URL, Token: hub.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	placed, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "k1", Label: "agentbox/agent-01", Repo: "https://github.com/acme/pawly.git", Branch: "agentbox/agent-01"})
	if err != nil {
		t.Fatal(err)
	}
	startPoolRunner(t, hub)
	if _, err := c.WaitConnected(ctx, placed.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}

	// The daemon's side: what its runtime answers for the agent's machine.
	const instance = "ab-pawly-agent-01"
	rt := &pool.Runtime{PoolsFile: pools}
	rt.Add(instance, pool.Machine{Pool: "team", Placement: placed.ID})
	var asked []string
	actions := sshProxyDaemon(t,
		[]api.Agent{{Ref: "pawly/agent-01", Project: "pawly", Name: "agent-01", Instance: instance, State: "running", Placement: "pool:team"}},
		func(mux *http.ServeMux) {
			mux.HandleFunc("GET /v1/agents/{project}/{name}/terminal/command", func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Get("root") != "true" || q.Get("command") == "" {
					http.Error(w, "ssh-proxy wants a command to run as root", http.StatusBadRequest)
					return
				}
				asked = append(asked, r.PathValue("project")+"/"+r.PathValue("name"))
				_ = json.NewEncoder(w).Encode(rt.RootArgs(instance, q.Get("command")))
			})
		})

	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := testKey(t)
	// Not an sshd, which a test has no machine for: it says what it was given,
	// then echoes the stream.
	cli.SetServerScript(t, `printf 'key=%s user=%s\n' "$1" "$2"; cat`)
	out, err := run(t, "ssh bytes", "ssh-proxy", "--key", key, instance+".agentbox")
	if err != nil {
		t.Fatalf("ssh-proxy: %v\n%s", err, out)
	}
	if want := fmt.Sprintf("key=%s user=%s\nssh bytes", key, me.Username); out != want {
		t.Errorf("ssh-proxy answered %q, want %q", out, want)
	}
	if strings.Join(asked, ",") != "pawly/agent-01" || len(*actions) != 0 {
		t.Errorf("the daemon was asked %v for a command and to %v; want one command, and the running agent left alone", asked, *actions)
	}

	// Its exit status is the machine's: ssh sees its connection end.
	cli.SetServerScript(t, `echo "no sshd here" >&2; exit 7`)
	if out, err := run(t, "", "ssh-proxy", "--key", key, instance+".agentbox"); err == nil || err.Error() != "exit status 7" || !strings.Contains(out, "no sshd here") {
		t.Errorf("a machine whose sshd fails: %v, %q; want exit status 7 and its message", err, out)
	}
}
