//go:build linux

package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/internal/cursor"
)

// fakeProc is a /proc and a cgroup of a test's own.
type fakeProc struct {
	t      *testing.T
	proc   string
	cgroup string
}

func newFakeProc(t *testing.T) *fakeProc {
	d := t.TempDir()
	f := &fakeProc{t: t, proc: filepath.Join(d, "proc"), cgroup: filepath.Join(d, "cgroup")}
	for _, dir := range []string{f.proc, f.cgroup} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.file(filepath.Join(f.proc, "meminfo"), "MemTotal:       31457280 kB\n")
	f.kills(0)
	return f
}

func (f *fakeProc) file(path, s string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// add is a process: its name, parent, resident pages, argv and oom_score_adj.
func (f *fakeProc) add(pid, ppid int, name string, rss int64, adj int, argv ...string) {
	dir := filepath.Join(f.proc, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	// state ppid pgrp session tty tpgid flags minflt cminflt majflt cmajflt
	// utime stime cutime cstime priority nice threads itrealvalue starttime
	// vsize rss
	f.file(filepath.Join(dir, "stat"), fmt.Sprintf("%d (%s) S %d 0 0 0 0 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 %d 0", pid, name, ppid, 1000+pid, rss))
	f.file(filepath.Join(dir, "cmdline"), strings.Join(argv, "\x00")+"\x00")
	f.file(filepath.Join(dir, "oom_score_adj"), strconv.Itoa(adj)+"\n")
}

func (f *fakeProc) remove(pid int) {
	if err := os.RemoveAll(filepath.Join(f.proc, strconv.Itoa(pid))); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeProc) kills(n int) {
	f.file(filepath.Join(f.cgroup, "memory.events"), fmt.Sprintf("low 0\nhigh 0\nmax 3\noom 0\noom_kill %d\noom_group_kill 0\n", n))
}

func (f *fakeProc) guard(writes *[]int) *oomGuard {
	return &oomGuard{
		proc: f.proc, cgroup: f.cgroup, self: 7, pageSize: 4096,
		now:   func() time.Time { return time.Unix(1700000000, 0) },
		procs: map[int]guarded{},
		write: func(pid, adj int) error {
			if adj != workOOMScoreAdj {
				return fmt.Errorf("wrote %d", adj)
			}
			*writes = append(*writes, pid)
			f.file(filepath.Join(f.proc, strconv.Itoa(pid), "oom_score_adj"), strconv.Itoa(adj))
			return nil
		},
	}
}

// TestOOMGuardRaisesTheAgentsWork: what the AI tool runs, and what Docker
// runs, is raised to 1000; the runner, the tool, its adapter and what they
// run under (tmux, its pane's shell) are left alone; each once.
func TestOOMGuardRaisesTheAgentsWork(t *testing.T) {
	f := newFakeProc(t)
	f.add(1, 0, "tini", 100, 938, "/usr/bin/tini", "--", "agentbox", "runner")
	f.add(7, 1, "agentbox", 9000, 938, "agentbox", "runner")
	// The terminal: tmux, its pane's shell, Claude Code, a Bash tool call.
	f.add(20, 1, "tmux: server", 900, 938, "tmux", "new-session", "-d")
	f.add(21, 20, "bash", 300, 938, "-bash")
	f.add(22, 21, "claude", 90000, 938, "claude")
	f.add(30, 22, "bash", 300, 938, "/bin/bash", "-c", "go test ./...")
	f.add(31, 30, "go", 50000, 938, "go", "test", "./...")
	f.add(60, 30, "node", 80000, 938, "node", "/w/node_modules/.bin/vitest", "run")
	// The chat: the ACP adapter the runner started, the SDK's Claude Code, a
	// Bash tool call.
	f.add(40, 7, "node", 40000, 938, "node", "--max-old-space-size=4096", "/home/agent/.local/share/mise/installs/npm/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js")
	f.add(41, 40, "node", 90000, 938, "node", "/x/node_modules/@anthropic-ai/claude-agent-sdk/cli.js")
	f.add(42, 41, "bash", 300, 938, "bash", "-c", "make -j8")
	// Docker's: dockerd isn't the agent's, its containers are.
	f.add(50, 1, "dockerd", 20000, 938, "dockerd")
	f.add(51, 50, "containerd-shim", 2000, 938, "/usr/bin/containerd-shim-runc-v2")
	f.add(52, 51, "python3", 70000, 0, "python3", "train.py")

	var writes []int
	g := f.guard(&writes)
	g.sweep()
	slices.Sort(writes)
	if want := []int{30, 31, 42, 52, 60}; !slices.Equal(writes, want) {
		t.Fatalf("raised %v, want %v", writes, want)
	}

	// Again: nothing written twice. A child of a raised process inherited
	// 1000, and isn't written either.
	writes = nil
	f.add(32, 31, "compile", 70000, 1000, "/usr/lib/go/pkg/tool/compile")
	g.sweep()
	if len(writes) != 0 {
		t.Fatalf("the second sweep wrote %v", writes)
	}
	if !g.procs[32].raised {
		t.Error("the inherited child isn't counted as raised")
	}

	// A kill: of what went as oom_kill rose, the largest raised process,
	// though a larger one that wasn't raised went too.
	if kills, v := g.report(); kills != 0 || v != nil {
		t.Fatalf("before any kill: %d, %+v", kills, v)
	}
	f.remove(32)
	f.remove(30)
	f.remove(22)
	f.kills(2)
	g.sweep()
	kills, v := g.report()
	if kills != 2 || v == nil {
		t.Fatalf("after the kill: %d, %+v", kills, v)
	}
	if v.PID != 32 || v.Name != "compile" || v.Memory != 70000*4096 || !v.Raised || v.Kills != 2 {
		t.Errorf("the victim is %+v, want compile (pid 32)", v)
	}
}

// TestOOMGuardFirstLookIsntAKill: kills counted before the guard first looked
// name no victim.
func TestOOMGuardFirstLookIsntAKill(t *testing.T) {
	f := newFakeProc(t)
	f.add(7, 1, "agentbox", 9000, 938, "agentbox", "runner")
	f.kills(3)
	var writes []int
	g := f.guard(&writes)
	g.sweep()
	if kills, v := g.report(); kills != 3 || v != nil {
		t.Fatalf("got %d, %+v", kills, v)
	}
}

func TestIsTool(t *testing.T) {
	if cursorScript != cursor.ScriptName {
		t.Fatalf("cursorScript is %q, cursor.ScriptName %q", cursorScript, cursor.ScriptName)
	}
	for _, c := range []struct {
		comm string
		args []string
		want bool
	}{
		{"claude", []string{"claude"}, true},
		{"2.1.3", []string{"/home/agent/.local/share/claude/versions/2.1.3"}, true},
		{"codex-acp", []string{"codex-acp"}, true},
		{"opencode", []string{"opencode", "acp"}, true},
		{"node", []string{"node", "/m/bin/gemini", "--acp"}, true},
		{"node", []string{"node", "/m/lib/node_modules/@github/copilot/index.js", "--acp"}, true},
		{"node", []string{"node", "/home/agent/.local/share/agentbox/" + cursor.ScriptName}, true},
		{"node", []string{"node", "/w/node_modules/.bin/vitest", "run"}, false},
		{"node", []string{"node", "-e", "1"}, false},
		{"bash", []string{"bash", "-c", "claude-ish"}, false},
		{"go", []string{"go", "test", "./internal/claude-code/..."}, false},
	} {
		if got := isTool(c.comm, c.args); got != c.want {
			t.Errorf("isTool(%q, %q) = %v, want %v", c.comm, c.args, got, c.want)
		}
	}
}
