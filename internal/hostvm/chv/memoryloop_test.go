package chv

import (
	"context"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"agentbox/internal/api"
)

// countingMachine is a machine that says how often its memory was asked for,
// and does nothing else: any other call is a nil machine's, and panics.
type countingMachine struct {
	machine
	residents, footprints atomic.Int64
}

func (m *countingMachine) balloon() int64                         { return 0 }
func (m *countingMachine) setMemory(context.Context, int64) error { return nil }
func (m *countingMachine) resident() int64                        { m.residents.Add(1); return 4 * GiB }
func (m *countingMachine) footprint() int64                       { m.footprints.Add(1); return 5 * GiB }

// The loop that sizes the VM's memory runs twice a second, so it may only ask
// for what is cheap to read. It once measured the footprint of the VM's
// processes at each tick too, which held up every disk of the VM for some
// 300 ms each time (docs/vm-disk.md).
func TestMemoryLoopDoesNotMeasureTheFootprint(t *testing.T) {
	t.Parallel()
	m := &countingMachine{}
	s := &supervisor{
		m: m, log: log.New(io.Discard, "", 0), state: api.VMRunning,
		policy: memPolicy{Min: 4 * GiB, Cap: 8 * GiB},
		runScript: func(context.Context, string) (string, error) {
			return "MemTotal: 4194304 kB\nMemAvailable: 3145728 kB\nauto_online online_movable\nagents 0\n", nil
		},
	}
	s.mem.Requested = 4 * GiB
	ctx, cancel := context.WithTimeout(context.Background(), 3*memTick+memTick/2)
	defer cancel()
	s.memoryLoop(ctx)
	if n := m.residents.Load(); n < 2 {
		t.Fatalf("the loop asked for the VM's resident memory %d times in %s", n, 3*memTick+memTick/2)
	}
	if n := m.footprints.Load(); n != 0 {
		t.Errorf("the loop measured the footprint %d times", n)
	}
}

// Nothing on the host may read what walks the VM's page tables, at any rate:
// those reads hold Cloud Hypervisor's mmap_lock, which its disk threads need
// for each request that maps a buffer (docs/vm-disk.md).
func TestNothingWalksTheVMsPageTables(t *testing.T) {
	t.Parallel()
	walks := regexp.MustCompile(`"[^"]*(smaps|smaps_rollup|numa_maps|pagemap|clear_refs)[^"]*"`)
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if walks.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
				t.Errorf("%s:%d reads page tables: %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
