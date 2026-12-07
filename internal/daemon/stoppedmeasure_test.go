package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// countGitAdds puts a git in front of the real one that notes every
// `git add --all` and the directory it ran in, and returns how many ran in
// dir so far. Not parallel: it changes PATH.
func countGitAdds(t *testing.T) func(dir string) int {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "adds.log")
	script := `#!/bin/sh
dir=
prev=
for a in "$@"; do
  [ "$prev" = -C ] && dir=$a
  if [ "$a" = add ]; then echo "$dir" >> ` + log + `; break; fi
  prev=$a
done
exec ` + real + ` "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func(dir string) int {
		b, _ := os.ReadFile(log)
		n := 0
		for _, line := range strings.Split(string(b), "\n") {
			if line == dir {
				n++
			}
		}
		return n
	}
}

// TestStoppedWorktreeIsMeasuredOnce: on 2026-12-03 the user's daemon ran
// `git add --all` and `write-tree` in every stopped agent's worktree every
// few seconds, ~9,200 times in half an hour over 43 worktrees. A stopped,
// unchanged worktree is measured once, whoever asks and however often: the
// fleet, a group's comparison, the review list and the Work page (liveWork),
// the stopped-machines list and the cleanup pass. Not parallel: it changes
// PATH.
func TestStoppedWorktreeIsMeasuredOnce(t *testing.T) {
	d, _, repo := stoppedProject(t)
	ctx := context.Background()
	adds := countGitAdds(t)
	a := stoppedAgent(t, d, repo, "agent-70", "modified", 10*day)
	started := time.Now().Add(-20 * day).Truncate(time.Second)
	d.setInstances(t, stoppedInstances(started, nil, a))
	d.srv.record(ctx, finishedEvent(a, api.AgentChanges{Files: 1}, nil, "Done.", time.Now().Add(-9*day)))
	p, err := d.srv.store.Project(ctx, a.Project)
	if err != nil {
		t.Fatal(err)
	}
	group := state.Group{Project: a.Project, Members: []state.GroupMember{{Agent: a.Name}}}

	callers := []struct {
		name string
		call func() error
	}{
		{"the fleet", func() error {
			f, err := d.client.Fleet(ctx, a.Project)
			if err == nil && (len(f.Agents) != 1 || !f.Agents[0].Changes.Dirty) {
				t.Errorf("fleet = %+v, want agent-70 dirty", f.Agents)
			}
			return err
		}},
		{"a group's comparison", func() error { _, err := d.srv.compareGroup(ctx, group); return err }},
		{"the review list", func() error { _, err := d.client.ReadyToReview(ctx, a.Project); return err }},
		{"the Work page", func() error {
			if e := d.srv.liveWork(ctx, p, []state.Agent{a}, true, false); len(e) != 1 || e[0].item.Changes == nil || e[0].item.Changes.Files != 1 {
				t.Errorf("liveWork = %+v, want agent-70 with one file", e)
			}
			return nil
		}},
		{"the stopped machines' list", func() error { _, err := d.client.StoppedMachines(ctx, a.Project, true); return err }},
		{"the cleanup pass", func() error { d.srv.removeFinishedIn(ctx, p, time.Now(), time.Hour); return nil }},
	}
	for round := range 2 {
		for _, c := range callers {
			if err := c.call(); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if n := adds(a.Worktree); n != 1 {
				t.Fatalf("after %s (round %d), git add ran %d times in the stopped worktree, want once", c.name, round+1, n)
			}
		}
	}

	// Measured onto another branch, as with a pull request, it is measured
	// once more, and then neither is measured again.
	st := agent.Status{Agent: a, State: "stopped", StartedAt: started}
	stopped := polledChangesOf([]agent.Status{st})
	for range 2 {
		stopped(a, "release")
		stopped(a)
		if _, err := changesFor(st); err != nil {
			t.Fatal(err)
		}
	}
	if n := adds(a.Worktree); n != 2 {
		t.Errorf("onto two bases, git add ran %d times, want twice", n)
	}
}
