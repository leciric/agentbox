package daemon

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
)

// fakeHold is a machine's writers: what was done to them, in order.
type fakeHold struct {
	did    []string
	paused bool
}

func (h *fakeHold) Find() (int, error) { h.did = append(h.did, "find"); return 1, nil }
func (h *fakeHold) Pause(on bool) error {
	h.paused = on
	h.did = append(h.did, map[bool]string{true: "pause", false: "resume"}[on])
	return nil
}
func (h *fakeHold) Release() error { h.paused = false; h.did = append(h.did, "release"); return nil }

type diskCapTest struct {
	*pressureTest
	now     time.Time
	written map[string]int64
	stall   float64
	holds   map[string]*fakeHold
	mu      sync.Mutex
	told    []string
}

func newDiskCapTest(t *testing.T) *diskCapTest {
	d := &diskCapTest{now: time.Unix(1_800_000_000, 0), written: map[string]int64{}, holds: map[string]*fakeHold{}}
	d.pressureTest = newPressureTest(t, func(s *Server) {
		c := s.diskCaps
		c.written = func() map[string]int64 { return d.written }
		c.stall = func() float64 { return d.stall }
		c.hold = func(instance string) writerHold { d.holds[instance] = &fakeHold{}; return d.holds[instance] }
		c.tell = func(instance, text string) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.told = append(d.told, instance+": "+text)
		}
	})
	return d
}

// run has each instance write at its rate, in MiB/s, unless it is paused.
func (d *diskCapTest) run(span time.Duration, rates map[string]int64) {
	const step = 500 * time.Millisecond
	for end := d.now.Add(span); d.now.Before(end); d.now = d.now.Add(step) {
		d.srv.stepDiskCaps(d.now)
		for instance, rate := range rates {
			if h := d.holds[instance]; h == nil || !h.paused {
				d.written[instance] += rate << 19
			}
		}
	}
	d.srv.stepDiskCaps(d.now)
}

// An agent that keeps writing is held to the rate once its burst is spent,
// told once, and let go when it writes less; a build beside it never is.
func TestDiskCapHoldsAnAgentThatKeepsWriting(t *testing.T) {
	t.Parallel()
	d := newDiskCapTest(t)
	d.written["bench"], d.written["build"] = 7<<30, 0
	d.run(time.Minute, map[string]int64{"bench": 300, "build": 60})
	if len(d.holds) != 0 {
		t.Fatalf("held within the burst: %v", d.holds)
	}
	d.run(5*time.Minute, map[string]int64{"bench": 300, "build": 60})
	h := d.holds["bench"]
	if h == nil || !d.srv.diskHeld("bench") {
		t.Fatal("90 GiB later, it isn't held")
	}
	if d.holds["build"] != nil {
		t.Error("the build was held")
	}
	before := d.written["bench"]
	d.run(10*time.Minute, map[string]int64{"bench": 300})
	if rate := (d.written["bench"] - before) / 600; rate > agent.DiskRate*11/10 {
		t.Errorf("held, it wrote %s a second", agent.HumanBytes(rate))
	}
	if !slices.Contains(h.did, "pause") || !slices.Contains(h.did, "resume") || h.did[0] != "find" {
		t.Errorf("what was done to its writers starts %v", h.did[:min(len(h.did), 6)])
	}
	waitFor(t, "it to be told", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return len(d.told) > 0 })
	d.run(time.Minute, nil)
	if d.srv.diskHeld("bench") || h.paused || h.did[len(h.did)-1] != "release" {
		t.Errorf("a minute after it stopped writing, it is still held: paused %v, last %s", h.paused, h.did[len(h.did)-1])
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.told) != 1 || !strings.Contains(d.told[0], "32.0 MiB a second") {
		t.Errorf("told %q", d.told)
	}
}

// While the daemon itself waits for the disk, the agent that has written the
// most is held after 4 GiB, and one that has written less than that isn't.
func TestDiskCapComesSoonerWhileTheDaemonStalls(t *testing.T) {
	t.Parallel()
	d := newDiskCapTest(t)
	d.written["bench"], d.written["install"] = 0, 0
	d.stall = 90
	d.run(20*time.Second, map[string]int64{"bench": 150, "install": 100})
	if len(d.holds) != 0 {
		t.Fatal("held before 4 GiB")
	}
	d.run(20*time.Second, map[string]int64{"bench": 150, "install": 100})
	if d.holds["bench"] == nil || d.holds["install"] != nil {
		t.Errorf("held %v, want the one writing the most alone", d.holds)
	}
}

// Off, nothing is held; a machine that stops is forgotten; and what is held
// goes on as the daemon stops.
func TestDiskCapLetsGo(t *testing.T) {
	t.Parallel()
	d := newDiskCapTest(t)
	d.written["a"], d.written["b"] = 0, 0
	d.run(5*time.Minute, map[string]int64{"a": 300, "b": 300})
	if d.holds["a"] == nil || d.holds["b"] == nil {
		t.Fatal("not held")
	}
	delete(d.written, "a")
	d.srv.stepDiskCaps(d.now)
	if d.srv.diskHeld("a") {
		t.Error("a machine that stopped is still held")
	}
	d.srv.releaseDiskCaps()
	if h := d.holds["b"]; h.paused || h.did[len(h.did)-1] != "release" || d.srv.diskHeld("b") {
		t.Error("released, it is still held")
	}
	off := false
	got, err := d.client.UpdateSettings(context.Background(), api.UpdateSettingsRequest{SlowHeavyWriters: &off})
	if err != nil || got.SlowHeavyWriters || !d.srv.diskCaps.off.Load() {
		t.Errorf("turned off: %v, %v", got.SlowHeavyWriters, err)
	}
}
