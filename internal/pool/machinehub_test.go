package pool_test

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
)

// TestMachineHub places agents on a real hub that runs its own runners
// (agentbox-hub --runners), at $AGENTBOX_TEST_MACHINE_HUB with a pool token in
// $AGENTBOX_TEST_MACHINE_TOKEN, two at once, and works in each as an agent
// would, in Docker too. $AGENTBOX_TEST_MACHINE_DISK is how their files should
// be encrypted: fscrypt when unset, dm-crypt or off. A hub with
// --runner-key-file is reached with the connect key in
// $AGENTBOX_TEST_MACHINE_KEY. $AGENTBOX_TEST_MACHINE_HOLD keeps the agents
// that long, to look at the machine's disk meanwhile.
func TestMachineHub(t *testing.T) {
	url := os.Getenv("AGENTBOX_TEST_MACHINE_HUB")
	if url == "" {
		t.Skip("needs a hub that runs its own runners: $AGENTBOX_TEST_MACHINE_HUB")
	}
	want := cmp.Or(os.Getenv("AGENTBOX_TEST_MACHINE_DISK"), "fscrypt")
	hold, _ := time.ParseDuration(os.Getenv("AGENTBOX_TEST_MACHINE_HOLD"))
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "machine", Hub: url, Token: os.Getenv("AGENTBOX_TEST_MACHINE_TOKEN"), Key: os.Getenv("AGENTBOX_TEST_MACHINE_KEY")}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		t.Run(fmt.Sprintf("agent-%d", i+1), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute+hold)
			defer cancel()
			c, err := pool.ClientFor(pools, "machine")
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			const repo = "https://github.com/octocat/Hello-World"
			branch := fmt.Sprintf("agentbox/machine-%d", i+1)
			p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: fmt.Sprint(start.UnixNano(), i), Label: branch, Repo: repo, Branch: branch, Ref: "refs/heads/master", Encrypted: c.Pool.Key != ""})
			if err != nil {
				t.Fatal(err)
			}
			rt := &pool.Runtime{PoolsFile: pools, Poll: 100 * time.Millisecond}
			name := "ab-machine-" + branch[len(branch)-1:]
			rt.Add(name, pool.Machine{Pool: "machine", Placement: p.ID})
			defer func() {
				if err := rt.Delete(context.Background(), name); err != nil {
					t.Errorf("deleting it: %v", err)
				}
			}()
			if _, err := rt.WaitReady(ctx, name, 4*time.Minute); err != nil {
				t.Fatal(err)
			}
			t.Logf("connected in %s", time.Since(start).Round(100*time.Millisecond))
			u := runnerapi.User{Name: "ana", UID: 1000, GID: 1000}
			if _, err := c.Setup(ctx, p.ID, runnerapi.Setup{Repo: repo, Branch: branch, Ref: "refs/heads/master", User: u}); err != nil {
				t.Fatal(err)
			}
			t.Logf("set up in %s", time.Since(start).Round(100*time.Millisecond))
			run := func(script string) string {
				t.Helper()
				var out, errs strings.Builder
				if err := rt.UserExec(ctx, name, u.Name, "set -e; "+script, nil, &out, &errs); err != nil {
					t.Fatalf("%s: %v: %s", script, err, errs.String())
				}
				return strings.TrimSpace(out.String())
			}
			asRoot := func(script string) string {
				t.Helper()
				out, err := rt.Exec(ctx, name, "bash", "-c", "set -e; "+script)
				if err != nil {
					t.Fatalf("as root, %s: %v", script, err)
				}
				return strings.TrimSpace(out)
			}
			if got := asRoot(`cat /proc/$(pgrep -xo agentbox)/environ | tr '\0' '\n' | sed -n s/^AGENTBOX_RUNNER_DISK_METHOD=//p`); got != want {
				t.Errorf("the disk is encrypted with %q, want %q", got, want)
			}
			if got := run("cat /sys/fs/cgroup/memory.swap.max"); got != "0" {
				t.Errorf("swap = %s, want none", got)
			}
			if got := asRoot("ls -A /agentbox/disk /run/agentbox/start"); strings.Contains(got, "files") || strings.Contains(got, "secret") {
				t.Errorf("the agent sees the runner's own files: %s", got)
			}
			run(`for d in /workspace ~ /tmp; do echo TOPSECRET-MARKER-$RANDOM > $d/topsecret-name; done`)
			asRoot("for d in /etc /opt/mise /var/log /root; do echo TOPSECRET-MARKER > $d/topsecret-name; done")
			if got := run("docker run --rm alpine sh -c 'echo TOPSECRET-MARKER > /topsecret-name; rm /etc/motd; mv /etc/hosts.allow /x 2>/dev/null; cat /topsecret-name'"); got != "TOPSECRET-MARKER" {
				t.Errorf("Docker on it says %q", got)
			}
			run("docker volume create vol >/dev/null; docker run --name kept -v vol:/v alpine sh -c 'echo TOPSECRET-MARKER > /v/topsecret-name; echo TOPSECRET-MARKER > /topsecret-name'")
			run("printf 'FROM alpine\\nRUN echo TOPSECRET-MARKER > /topsecret-name && apk --version\\n' | docker build -q -t made - >/dev/null; docker run --rm made cat /topsecret-name")
			t.Logf("worked in for %s", time.Since(start).Round(100*time.Millisecond))
			if hold > 0 {
				run("sync")
				time.Sleep(hold)
			}
		})
	}
}
