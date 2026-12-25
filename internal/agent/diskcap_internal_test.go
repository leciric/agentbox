package agent

import (
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// budgetRun writes at a rate, in bytes a second, for a while, a look every
// step; a writer over its budget is paused. It gives how much was written.
func budgetRun(b *DiskBudget, rate int64, span time.Duration, start time.Time) (wrote int64, paused time.Duration) {
	const step = 250 * time.Millisecond
	for at := time.Duration(0); at <= span; at += step {
		b.Look(wrote, start.Add(at))
		if b.Left < 0 {
			paused += step
			continue
		}
		wrote += rate / 4
	}
	return wrote, paused
}

func TestDiskBudget(t *testing.T) {
	t.Parallel()
	const mib = int64(1) << 20
	start := time.Unix(1_800_000_000, 0)
	// 24 Dec 2026's benchmark: 118 MB/s for three hours and a half.
	var b DiskBudget
	span := 3*time.Hour + 27*time.Minute
	wrote, _ := budgetRun(&b, 118e6, span, start)
	if most := DiskBurst + int64(span.Seconds())*DiskRate + DiskRate; wrote > most {
		t.Errorf("the benchmark wrote %s of the %s it may", HumanBytes(wrote), HumanBytes(most))
	}
	if wrote > 480e9 {
		t.Errorf("the benchmark still wrote %s of its 1.46 TB", HumanBytes(wrote))
	}
	// A big build: 20 GiB in ten minutes. An install: 5 GiB in 20 s.
	for _, c := range []struct {
		rate int64
		span time.Duration
	}{{20 * gib / 600, 10 * time.Minute}, {gib / 4, 20 * time.Second}} {
		var b DiskBudget
		if _, paused := budgetRun(&b, c.rate, c.span, start); paused > 0 {
			t.Errorf("%s/s for %s was paused for %s", HumanBytes(c.rate), c.span, paused)
		}
	}
	// The most it is paused for at once is diskDebt's 10 s, whatever the
	// kernel still wrote for it.
	b = DiskBudget{}
	b.Look(0, start)
	b.Look(500*gib, start.Add(time.Second))
	b.Look(500*gib, start.Add(11*time.Second+time.Millisecond))
	if b.Left < 0 {
		t.Errorf("still over by %d MiB after 10 s without writing", -b.Left/mib)
	}
	// A machine that started again counts from nothing, and keeps its budget.
	left := b.Left
	if b.Look(3, start.Add(12*time.Second)); b.Left != left {
		t.Errorf("a restart moved the budget from %d to %d", left, b.Left)
	}
}

func TestDiskWritten(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeCgroupFile(t, filepath.Join(root, "lxc.payload.a", "io.stat"), "254:16 rbytes=5 wbytes=700 rios=1 wios=2 dbytes=0 dios=0\n")
	writeCgroupFile(t, filepath.Join(root, "other", "io.stat"), "254:16 rbytes=5 wbytes=9\n")
	if got := diskWritten(root, t.TempDir()); !maps.Equal(got, map[string]int64{"a": 700}) {
		t.Errorf("diskWritten = %v", got)
	}
	if v := someAvg10("some avg10=41.50 avg60=3.00 avg300=1.00 total=5\nfull avg10=9.00 avg60=0 avg300=0 total=1\n"); v != 41.5 {
		t.Errorf("someAvg10 = %v", v)
	}
	got := parseWritten("/proc/12/io:write_bytes: 4096\n/proc/13/io:write_bytes: 0\nnonsense\n")
	if !maps.Equal(got, map[int]int64{12: 4096, 13: 0}) {
		t.Errorf("parseWritten = %v", got)
	}
}

// A loop of `sudo dd` is held from its shell, not just the dd it is at; a
// sudo that runs the chat's own tools isn't.
func TestWriterHoldThroughSudo(t *testing.T) {
	t.Parallel()
	_, proc, machine := idleMachine(t)
	session := filepath.Join(machine, "user.slice/user-1000.slice/session-c13.scope")
	add := func(pid, ppid int, name, cmd string) {
		dir := filepath.Join(proc, strconv.Itoa(pid))
		writeCgroupFile(t, filepath.Join(dir, "status"), "Name:\t"+name+"\nPPid:\t"+strconv.Itoa(ppid)+"\nVmRSS:\t1 kB\n")
		writeCgroupFile(t, filepath.Join(dir, "cmdline"), strings.ReplaceAll(cmd, " ", "\x00")+"\x00")
	}
	add(2000, 1214, "bash", "/bin/bash -c loop")
	add(2001, 2000, "sudo", "sudo dd of=big")
	add(2002, 2001, "dd", "dd of=big")
	add(2010, 1214, "sudo", "sudo agentbox x")
	add(2011, 2010, "agentbox", "/usr/local/bin/agentbox x")
	writeCgroupFile(t, filepath.Join(session, "cgroup.procs"), "1188\n1189\n1214\n2000\n2001\n2002\n2010\n2011\n")
	var wrote []string
	h := &WriterHold{
		machine: machine, proc: proc, own: func(string) {}, moved: map[int]string{}, write: idleWrite(t, &wrote, nil),
		written: func([]int) map[int]int64 { return map[int]int64{2002: gib, 2010: gib} },
	}
	if _, err := h.Find(); err != nil {
		t.Fatal(err)
	}
	if want := map[int]string{2000: session, 2001: session, 2002: session}; !maps.Equal(h.moved, want) {
		t.Errorf("moved %v, want the loop's shell, sudo and dd", h.moved)
	}
}

// What writes is held with the shell that started it, where it is when its
// cgroup holds nothing else and moved when the chat shares it; the chat and
// what doesn't write are left alone.
func TestWriterHold(t *testing.T) {
	t.Parallel()
	root, proc, machine := idleMachine(t)
	_ = root
	session := filepath.Join(machine, "user.slice/user-1000.slice/session-c13.scope")
	run := filepath.Join(machine, "agentbox.run.k")
	mine := filepath.Join(machine, writersCgroup)
	var wrote []string
	h := &WriterHold{
		machine: machine, proc: proc, own: func(string) {}, moved: map[int]string{},
		write: idleWrite(t, &wrote, nil),
		written: func(pids []int) map[int]int64 {
			for _, kept := range []int{1, 1188, 1189, 1214, 1260, 1300} {
				if slices.Contains(pids, kept) {
					t.Errorf("asked what %d, which must keep running, wrote", kept)
				}
			}
			// The dev server (1778, under the shell 1777) and the heavy run
			// write; Docker has written a little.
			return map[int]int64{1778: 3 * gib, 5000: gib, 341: 1 << 20}
		},
	}
	n, err := h.Find()
	if err != nil || n != 3 {
		t.Fatalf("Find = %d, %v; want the server, its shell and the run", n, err)
	}
	if !slices.Equal(h.groups, []string{run}) {
		t.Errorf("held where they are: %v, want the run's", h.groups)
	}
	if want := map[int]string{1777: session, 1778: session}; !maps.Equal(h.moved, want) {
		t.Errorf("moved %v, want %v", h.moved, want)
	}
	read := func(dir string) string { return strings.TrimSpace(readString(filepath.Join(dir, "cgroup.freeze"))) }
	for _, on := range []bool{true, false} {
		if err := h.Pause(on); err != nil {
			t.Fatal(err)
		}
		if read(run) != flag(on) || read(mine) != flag(on) {
			t.Errorf("paused %v: the run's reads %s and the writers' %s", on, read(run), read(mine))
		}
		if read(session) != "0" {
			t.Error("the chat's session was paused")
		}
	}
	// Released while paused, everything goes on, and goes back.
	if err := h.Pause(true); err != nil {
		t.Fatal(err)
	}
	writeCgroupFile(t, filepath.Join(mine, "cgroup.procs"), "1777\n1778\n1900\n") // 1900 started since
	wrote = nil
	if err := h.Release(); err != nil {
		t.Fatal(err)
	}
	if read(run) != "0" || read(mine) != "0" {
		t.Error("released, something is still paused")
	}
	back := filepath.Join(session, "cgroup.procs") + "="
	for _, pid := range []int{1777, 1778, 1900} {
		if !slices.Contains(wrote, back+strconv.Itoa(pid)) {
			t.Errorf("%d wasn't put back", pid)
		}
	}
	// What a daemon before this one moved, and left there, is paused too.
	if err := h.Pause(true); err != nil || read(mine) != "1" {
		t.Errorf("writers left in their cgroup weren't paused: %v", err)
	}
	// A daemon that stopped with writers paused: the next one wakes them.
	for _, dir := range []string{run, mine} {
		writeCgroupFile(t, filepath.Join(dir, "cgroup.freeze"), "1\n")
	}
	w := idleWrite(t, &wrote, nil)
	if _, err := thawRuns(root, "m", w); err != nil {
		t.Fatal(err)
	}
	if err := thawIdle(root, "m", nil, w); err != nil {
		t.Fatal(err)
	}
	if read(run) != "0" || read(mine) != "0" {
		t.Error("left paused by a daemon before it, something still is")
	}
}
