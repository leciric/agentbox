// Command driver plays a daemon against the local pool (up.sh): it places an
// agent's machine the way agent.Manager.placeOnPool does, sets its runner up,
// optionally leaves work in progress, and replaces the machine when its runner
// is lost, as the daemon's poolMachineLost and ReplaceLost do, through the
// same pool.Client and pool.Runtime (OnLost). Every line it prints carries the
// time since it started, which is what the scenarios measure.
//
//	. ~/.cache/pool-local/env.sh
//	go run ./scripts/pool-local/driver agent -name a1 -work -replace 1
//	go run ./scripts/pool-local/driver exec -placement plc_… -- ps -eo pid,oom_score_adj,comm
//	go run ./scripts/pool-local/driver end -placement plc_…
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
)

var start = time.Now()

func logf(format string, a ...any) {
	fmt.Printf("[%7.1fs %s] %s\n", time.Since(start).Seconds(), time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, a...))
}

func env(k string) string {
	v := os.Getenv(k)
	if v == "" {
		fmt.Fprintf(os.Stderr, "$%s is not set: . ~/.cache/pool-local/env.sh\n", k)
		os.Exit(2)
	}
	return v
}

// agentUser is the agent's user in the pod, as the daemon passes its own.
var agentUser = runnerapi.User{Name: "agent", UID: 1000, GID: 1000}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: driver agent|exec|end …")
		os.Exit(2)
	}
	pools := filepath.Join(os.TempDir(), fmt.Sprintf("pool-local-%d.json", os.Getpid()))
	defer func() { _ = os.Remove(pools) }()
	if err := pool.Save(pools, pool.Config{Name: "local", Hub: env("AGENTBOX_TEST_POOL_HUB"), Token: env("AGENTBOX_TEST_POOL_TOKEN")}); err != nil {
		fail(err)
	}
	c, err := pool.ClientFor(pools, "local")
	if err != nil {
		fail(err)
	}
	ctx := context.Background()
	switch os.Args[1] {
	case "agent":
		err = agent(ctx, c, pools, os.Args[2:])
	case "exec":
		fs := flag.NewFlagSet("exec", flag.ExitOnError)
		id := fs.String("placement", "", "placement ID")
		user := fs.Bool("user", false, "run as the agent's user, in a login shell")
		_ = fs.Parse(os.Args[2:])
		req := runnerapi.ExecRequest{Command: fs.Args()}
		if *user {
			req = runnerapi.ExecRequest{Command: []string{strings.Join(fs.Args(), " ")}, User: agentUser.Name}
		}
		var code int
		code, err = c.Run(ctx, *id, req, nil, os.Stdout, os.Stderr, nil)
		if err == nil && code != 0 {
			os.Exit(code)
		}
	case "end":
		fs := flag.NewFlagSet("end", flag.ExitOnError)
		id := fs.String("placement", "", "placement ID")
		_ = fs.Parse(os.Args[2:])
		var p hubapi.PoolPlacement
		p, err = c.End(ctx, *id)
		logf("ended %s: %s", p.ID, p.Status)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	logf("FAIL: %v", err)
	os.Exit(1)
}

type agentRun struct {
	c                      *pool.Client
	name, branch, ref, sha string
	repo                   string
}

func agent(ctx context.Context, c *pool.Client, pools string, args []string) error {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	name := fs.String("name", "a1", "the agent's name: its branch is agentbox/<name>")
	work := fs.Bool("work", false, "write WORK.md (uncommitted) and push the work in progress after setup")
	replace := fs.Int("replace", 0, "exit after this many replacements (0: after -for)")
	dur := fs.Duration("for", 15*time.Minute, "how long to keep the agent")
	wait := fs.Duration("wait", 15*time.Minute, "how long to wait for a runner (poolWait)")
	cmd := fs.String("cmd", "", "a command to start as the agent's user once set up (its output is logged)")
	keep := fs.Bool("keep", false, "leave the placement when done, rather than ending it")
	_ = fs.Parse(args)

	a := &agentRun{c: c, name: *name, branch: "agentbox/" + *name, ref: runnerapi.TempRefPrefix + *name, repo: env("POOL_LOCAL_GIT_REPO")}
	if err := a.pushStart(ctx); err != nil {
		return fmt.Errorf("pushing the starting point: %w", err)
	}
	id, info, err := a.place(ctx, *wait)
	if err != nil {
		return err
	}
	if *work {
		content := fmt.Sprintf("work in progress written at %s\n", time.Now().UTC().Format(time.RFC3339))
		if err := c.WriteFile(ctx, id, info.Workspace+"/WORK.md", []byte(content), agentUser.UID, agentUser.GID, 0o644); err != nil {
			return fmt.Errorf("writing WORK.md: %w", err)
		}
		p, err := c.Push(ctx, id)
		if err != nil {
			return fmt.Errorf("pushing the work in progress: %w", err)
		}
		logf("WIP pushed: %v %s at %s", p.Pushed, p.Ref, short(p.Commit))
	}
	if *cmd != "" {
		go a.run(ctx, id, *cmd)
	}

	// The daemon's side: its runtime knows the machine, and its OnLost
	// places it again (poolMachineLost → ReplaceLost → startOnPool).
	var mu sync.Mutex
	replaced := 0
	done := make(chan struct{})
	rt := &pool.Runtime{PoolsFile: pools, Poll: time.Second}
	const inst = "ab-local"
	rt.OnLost = func(_ string, lost pool.Lost) {
		logf("LOST %s: why=%s pushed=%v (%s)", lost.Placement, lost.Why, lost.Pushed, lost.Reason())
		if !lost.Involuntary() {
			logf("not replacing: the runner left on its own")
			return
		}
		nid, ninfo, err := a.place(ctx, *wait)
		if err != nil {
			logf("replacing: %v", err)
			return
		}
		if *work {
			a.checkWork(ctx, nid, ninfo)
		}
		rt.Add(inst, pool.Machine{Pool: "local", Placement: nid})
		if *cmd != "" {
			go a.run(ctx, nid, *cmd)
		}
		mu.Lock()
		replaced++
		if *replace > 0 && replaced >= *replace {
			close(done)
		}
		mu.Unlock()
		mu.Lock()
		id = nid
		mu.Unlock()
	}
	rt.Add(inst, pool.Machine{Pool: "local", Placement: id})
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	deadline := time.After(*dur)
	last := ""
	for {
		select {
		case <-done:
			logf("done: %d replacement(s)", replaced)
			return a.finish(ctx, rt, inst, *keep)
		case <-deadline:
			logf("time is up after %s: %d replacement(s)", *dur, replaced)
			return a.finish(ctx, rt, inst, *keep)
		case <-tick.C:
			in, err := rt.Instance(ctx, inst)
			st := in.Status
			if err != nil {
				st = "error: " + err.Error()
			}
			if st != last {
				m, _ := rt.Machine(inst)
				logf("machine %s (%s)", st, m.Placement)
				last = st
			}
		}
	}
}

func (a *agentRun) finish(ctx context.Context, rt *pool.Runtime, inst string, keep bool) error {
	m, _ := rt.Machine(inst)
	if m.Placement == "" {
		return nil
	}
	if keep {
		logf("keeping %s", m.Placement)
		return nil
	}
	p, err := a.c.End(ctx, m.Placement)
	logf("ended %s: %s", m.Placement, p.Status)
	return err
}

// pushStart pushes the repository's main to the agent's temporary ref, as the
// daemon pushes the agent's starting commit.
func (a *agentRun) pushStart(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "pool-local-git-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	push := env("POOL_LOCAL_GIT_PUSH")
	if out, err := exec.CommandContext(ctx, "git", "clone", "-q", "--bare", push, dir).CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "main").Output()
	if err != nil {
		return err
	}
	a.sha = strings.TrimSpace(string(out))
	if out, err := exec.CommandContext(ctx, "git", "-C", dir, "push", "-qf", push, a.sha+":"+a.ref).CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	logf("starting point %s pushed to %s", short(a.sha), a.ref)
	return nil
}

// place asks for a placement and waits for a runner and its setup, as
// placeOnPool does.
func (a *agentRun) place(ctx context.Context, wait time.Duration) (string, runnerapi.Info, error) {
	req := hubapi.PoolPlacementRequest{
		IdempotencyKey: fmt.Sprintf("%s-%d", a.name, time.Now().UnixNano()),
		Label:          "agentbox/local/" + a.name, Repo: a.repo, Branch: a.branch, Ref: a.ref, Commit: a.sha,
	}
	p, err := a.c.Place(ctx, req)
	if err != nil {
		return "", runnerapi.Info{}, fmt.Errorf("placing: %w", err)
	}
	asked := time.Now()
	logf("placed %s (%s, queue %d)", p.ID, p.Status, p.QueuePosition)
	wctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if _, err := a.c.WaitConnected(wctx, p.ID, time.Second, func(p hubapi.PoolPlacement) {
		logf("placement %s: %s runner=%q queue=%d waiting=%v (+%.0fs)", p.ID, p.Status, p.Runner, p.QueuePosition, p.Waiting, time.Since(asked).Seconds())
	}); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("no runner took %s within %s", p.ID, wait)
		}
		// As the daemon's failed create undoes its placement.
		if _, eerr := a.c.End(context.Background(), p.ID); eerr == nil {
			logf("ended %s", p.ID)
		}
		return p.ID, runnerapi.Info{}, err
	}
	info, err := a.c.Setup(ctx, p.ID, runnerapi.Setup{
		Repo: a.repo, Branch: a.branch, Ref: a.ref, Commit: a.sha, User: agentUser,
		GitToken: "local", GitName: "AgentBox", GitEmail: "agentbox@users.noreply.github.com",
	})
	if err != nil {
		return p.ID, info, fmt.Errorf("setting the runner up: %w", err)
	}
	logf("SET UP %s on %s (node %s) after %.1fs: head %s restored=%v", p.ID, info.Hostname, info.Node, time.Since(asked).Seconds(), short(info.Head), info.Restored)
	return p.ID, info, nil
}

func (a *agentRun) checkWork(ctx context.Context, id string, info runnerapi.Info) {
	r, err := a.c.ReadFile(ctx, id, info.Workspace+"/WORK.md", false)
	if err != nil {
		logf("WIP CHECK: WORK.md is not back on the new runner: %v", err)
		return
	}
	defer func() { _ = r.Close() }()
	b, _ := io.ReadAll(r)
	logf("WIP CHECK: WORK.md is back (restored=%v): %q", info.Restored, strings.TrimSpace(string(b)))
}

func (a *agentRun) run(ctx context.Context, id, cmd string) {
	logf("starting %q as %s on %s", cmd, agentUser.Name, id)
	w := lineLogger{prefix: "cmd: "}
	code, err := a.c.Run(ctx, id, runnerapi.ExecRequest{Command: []string{cmd}, User: agentUser.Name}, nil, &w, &w, nil)
	logf("command on %s ended: exit %d, %v", id, code, err)
}

type lineLogger struct {
	prefix string
	buf    []byte
}

func (l *lineLogger) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := strings.IndexByte(string(l.buf), '\n')
		if i < 0 {
			break
		}
		logf("%s%s", l.prefix, l.buf[:i])
		l.buf = l.buf[i+1:]
	}
	return len(p), nil
}

func short(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}
