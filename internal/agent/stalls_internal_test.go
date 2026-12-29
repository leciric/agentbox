package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func stallDir(t testing.TB, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range files {
		text := "some avg10=1.00 avg60=0.50 avg300=0.20 total=2500000\nfull avg10=0.50 avg60=0.20 avg300=0.10 total=1500000\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestAgentStalls(t *testing.T) {
	t.Parallel()
	got, ok := readAgentStalls(stallDir(t, "cpu.pressure", "io.pressure"))
	if !ok || got.CPU == nil || got.IO == nil {
		t.Fatalf("read %+v, %v", got, ok)
	}
	if got.Cgroup == 0 && runtime.GOOS != "windows" { // which has none (inode_windows.go)
		t.Error("the cgroup has no identity")
	}
	if *got.CPU != (Stall{Some: 2500 * time.Millisecond, Full: 1500 * time.Millisecond}) {
		t.Errorf("cpu = %+v", *got.CPU)
	}
	if got.Memory != nil {
		t.Errorf("a missing memory.pressure read as %+v, not unknown", *got.Memory)
	}
	if _, ok := readAgentStalls(filepath.Join(t.TempDir(), "gone")); ok {
		t.Error("a machine with no cgroup was read")
	}
}

func BenchmarkReadAgentStalls(b *testing.B) {
	dir := stallDir(b, "cpu.pressure", "io.pressure", "memory.pressure")
	for b.Loop() {
		readAgentStalls(dir)
	}
}
