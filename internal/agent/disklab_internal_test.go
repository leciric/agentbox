//go:build pressurelab

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"agentbox/internal/pressure"
)

// TestWriterHoldLab holds a real writer to 10 MiB/s with a WriterHold, in a
// cgroup standing in for an agent's machine, and times an fsync outside it: a
// shell loop of dd with fsync, the shape of 24 Dec 2026's benchmark, beside a
// process that writes nothing and must not be paused. LAB_DIR is a directory
// on the agents' disk. As root, in an agent's machine, never AgentBox's VM; it
// neither starts nor goes on while the VM is busy (labCalm):
//
//	sudo env PATH=$PATH LAB_DIR=$HOME/lab go test -tags pressurelab -run TestWriterHoldLab -v ./internal/agent
func TestWriterHoldLab(t *testing.T) {
	dir := os.Getenv("LAB_DIR")
	if dir == "" || os.Geteuid() != 0 {
		t.Skip("needs LAB_DIR and root")
	}
	labCalm(t)
	const cg, rate, span = "/sys/fs/cgroup/agentbox-disk-lab", int64(10) << 20, 35 * time.Second
	put := func(path, v string) { labErr(t, os.WriteFile(path, []byte(v), 0o644)) }
	labErr(t, os.MkdirAll(filepath.Join(cg, "shared"), 0o755))
	put(filepath.Join(cg, "cgroup.subtree_control"), "+memory +io")
	put(filepath.Join(cg, "memory.max"), strconv.Itoa(400<<20))
	defer func() {
		_ = os.WriteFile(filepath.Join(cg, "cgroup.kill"), []byte("1"), 0o644)
		time.Sleep(300 * time.Millisecond)
		for _, d := range []string{writersCgroup, "shared", ""} {
			_ = os.Remove(filepath.Join(cg, d))
		}
	}()
	start := func(script string) *exec.Cmd {
		c := exec.Command("sh", "-c", "echo $$ > "+filepath.Join(cg, "shared", "cgroup.procs")+"; "+script)
		c.Dir = dir
		labErr(t, c.Start())
		go func() { _ = c.Wait() }()
		return c
	}
	bystander := start("while :; do sleep 0.1; done")
	// Slow until it is held, as the lab may write 20 MB/s at most.
	writer := start("i=0; while :; do dd if=/dev/zero of=lab.dat bs=1M count=4 conv=notrunc,fsync status=none; [ $i -lt 20 ] && sleep 0.3; i=$((i+1)); done")
	defer func() { _ = os.Remove(filepath.Join(dir, "lab.dat")); _ = os.Remove(filepath.Join(dir, "probe.dat")) }()

	h := HoldWriters("")
	h.machine, h.write, h.own = cg, writeKernfs, func(string) {}
	// Everything here is "sh": told apart by what it wrote, as in a machine.
	probe, err := os.Create(filepath.Join(dir, "probe.dat"))
	labErr(t, err)
	defer func() { _ = probe.Close() }()
	written := func() int64 {
		io, _ := cgroupIO(cg, "/nowhere")
		return int64(io.write)
	}
	var took []time.Duration
	var from time.Time
	var base int64
	pauses, paused, began := 0, false, time.Now()
	for time.Since(began) < span {
		labCalm(t)
		if from.IsZero() {
			n, err := h.Find()
			labErr(t, err)
			if n > 0 {
				from, base = time.Now(), written()
			}
			time.Sleep(500 * time.Millisecond)
			continue
		}
		over := float64(written()-base) > time.Since(from).Seconds()*float64(rate)
		if over != paused {
			labErr(t, h.Pause(over))
			if paused = over; over {
				pauses++
			}
		}
		at := time.Now()
		_, err := probe.WriteAt([]byte(at.String()), 0)
		labErr(t, err)
		labErr(t, probe.Sync())
		took = append(took, time.Since(at))
		time.Sleep(50 * time.Millisecond)
	}
	if from.IsZero() {
		t.Fatal("the writer was never found")
	}
	got := float64(written()-base) / time.Since(from).Seconds()
	slices.Sort(took)
	t.Logf("held to %s/s: wrote %s/s in %d pauses; fsync outside: median %s, 95%% %s, most %s",
		HumanBytes(rate), HumanBytes(int64(got)), pauses, took[len(took)/2].Round(time.Millisecond), took[len(took)*95/100].Round(time.Millisecond), took[len(took)-1].Round(time.Millisecond))
	if got > 1.5*float64(rate) {
		t.Errorf("wrote %s/s, held to %s/s", HumanBytes(int64(got)), HumanBytes(rate))
	}
	if _, moved := h.moved[bystander.Process.Pid]; moved {
		t.Error("the process that writes nothing was held")
	}
	if _, moved := h.moved[writer.Process.Pid]; !moved {
		t.Errorf("the writer's shell %d isn't among what was held: %v", writer.Process.Pid, h.moved)
	}
	labErr(t, h.Release())
	if cgroupPopulated(filepath.Join(cg, writersCgroup)) {
		t.Error("released, writers are still in their cgroup")
	}
}

// labCalm ends the lab when some task in the VM waited for the disk or for
// memory for 20% of the last minute: other agents are at work in it.
func labCalm(t *testing.T) {
	t.Helper()
	for _, what := range []string{"io", "memory"} {
		psi, err := pressure.Read("/proc/pressure/" + what)
		labErr(t, err)
		if psi.Some.Avg60 >= 20 {
			t.Fatalf("the VM is busy (%s some avg60=%.1f): stopping", what, psi.Some.Avg60)
		}
	}
}

func labErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("lab: %v", err)
	}
}
