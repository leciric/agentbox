//go:build benchdisk

// BENCH ONLY: a simulated slow disk under SQLite's own file calls (overlay.sh).

package chat

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"modernc.org/libc"
)

type slowDisk struct {
	mu     sync.Mutex
	start  time.Time
	stalls [][2]time.Duration // when the disk takes no write
	syncs  []time.Duration    // how long a sync begun in each second takes
	tail   float64            // share of a WAL sync that a write to the WAL waits for
	block  time.Time          // until when it does
	on     bool
	log    map[string]time.Duration // delay, by cause
	n      map[string]int
}

func newSlowDisk(seed int64, rate, median, sigma, tail float64) *slowDisk {
	d := &slowDisk{tail: tail, on: true, log: map[string]time.Duration{}, n: map[string]int{}}
	sec := func(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
	r := rand.New(rand.NewSource(seed))
	for t := r.ExpFloat64() / rate; t < 200; {
		l := min(12, median*math.Exp(sigma*r.NormFloat64()))
		d.stalls = append(d.stalls, [2]time.Duration{sec(t), sec(t + l)})
		t += l + r.ExpFloat64()/rate
	}
	r = rand.New(rand.NewSource(seed + 1<<32))
	for range 200 {
		d.syncs = append(d.syncs, sec(min(20, math.Exp(0.83+0.95*r.NormFloat64()))))
	}
	return d
}

func (d *slowDisk) wait(cause string, t time.Duration) {
	if t <= 0 {
		return
	}
	d.mu.Lock()
	d.log[cause] += t
	d.n[cause]++
	d.mu.Unlock()
	time.Sleep(t)
}

func (d *slowDisk) call(op int, fd int32) {
	if !d.on {
		return
	}
	name, _ := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
	wal := strings.HasSuffix(name, "state.db-wal")
	if !wal && !strings.HasSuffix(name, "state.db") {
		return
	}
	who := "save"
	if !wal || op == 1 {
		var pcs [40]uintptr
		frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs[:])])
		for f, more := frames.Next(); more; f, more = frames.Next() {
			if strings.Contains(strings.ToLower(f.Function), "walcheckpoint") {
				who = "checkpoint"
				break
			}
		}
	}
	now := time.Since(d.start)
	if op == 1 {
		l := d.syncs[min(len(d.syncs)-1, int(now.Seconds()))]
		if wal {
			d.mu.Lock()
			d.block = time.Now().Add(time.Duration(d.tail * float64(l)))
			d.mu.Unlock()
		}
		d.wait(who+"_sync", l)
		return
	}
	if wal {
		d.mu.Lock()
		b := time.Until(d.block)
		d.mu.Unlock()
		d.wait("save_tail", b)
		now = time.Since(d.start)
	}
	for _, s := range d.stalls {
		if now >= s[0] && now < s[1] {
			d.wait(who+"_stall", s[1]-now)
			break
		}
	}
}

func (d *slowDisk) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var b strings.Builder
	for _, k := range []string{"save_stall", "save_tail", "save_sync", "checkpoint_stall", "checkpoint_sync"} {
		fmt.Fprintf(&b, " %s_ms=%d %s_n=%d", k, d.log[k].Milliseconds(), k, d.n[k])
	}
	return b.String()
}

func init() {
	slowDiskFrom = func() (stop func(), report func() string) {
		var seed int64
		var rate, median, sigma, tail float64
		if n, _ := fmt.Sscan(os.Getenv("AB_SLOW"), &seed, &rate, &median, &sigma, &tail); n != 5 {
			return nil, nil
		}
		d := newSlowDisk(seed, rate, median, sigma, tail)
		d.start = time.Now()
		libc.BenchDisk = d.call
		return func() { d.on = false }, d.String
	}
}
