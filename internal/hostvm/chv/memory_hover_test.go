package chv

import (
	"cmp"
	"math"
	"slices"
	"testing"
	"time"
)

// hover is a host whose available memory moves around the line where it
// keeps its reserve (HostKeep) with the VM at the size it starts at: its own
// programs' use swinging by amp either way, every period.
type hover struct {
	name string
	// The VM as the replay starts: plugged, in use, cached, and how much of
	// the cache is active; idle says its agents are.
	total, used, cache, active int64
	idle                       bool
	// offset is how far above the line the host sits at the middle of its
	// swing, amp the swing, and period how long one takes.
	offset, amp int64
	period      time.Duration
	// square swings at once from one end to the other, as a program starting
	// and exiting does; else a sine.
	square bool
}

// TestHostHoveringAroundItsReserveDoesNotResizeBackAndForth replays, for ten
// minutes each, hosts that cross the line where they keep their reserve
// again and again, as the user's did on 1 Dec 2026: vm.log had the VM go
// 15.8 → 12.5 → 13.5 → 14.5 GiB within 3 s, and sit at 16 GiB with 4.4 GiB in
// use, every shrink trimming the guest's file cache. Then the target lost
// its cache floor, its headroom and its lookahead the moment the host had a
// byte less than HostKeep, the VM shrank 5 s later, and grew straight back
// to the line. Now the VM settles: at most one turn (a shrink followed by a
// grow, or the reverse) in the whole replay, never within memTurnAfter, and
// no more than a few resizes in all.
func TestHostHoveringAroundItsReserveDoesNotResizeBackAndForth(t *testing.T) {
	for _, h := range []hover{
		{name: "the recorded VM: 15.8 GiB for 4.4 in use, the host a few hundred MiB either side of the line every few seconds",
			total: 16 * GiB, used: 4*GiB + 400<<20, cache: 11 * GiB, active: 8 * GiB, amp: 300 << 20, period: 7 * time.Second},
		{name: "the same, its agents idle", total: 16 * GiB, used: 4*GiB + 400<<20, cache: 11 * GiB, active: 8 * GiB, idle: true,
			amp: 300 << 20, period: 7 * time.Second},
		{name: "a program on the host starting and exiting every 20 s, 700 MiB of it",
			total: 12 * GiB, used: 7 * GiB, cache: 4 * GiB, amp: 700 << 20, period: 20 * time.Second, square: true},
		{name: "sitting just above the line, dipping under it",
			total: 12 * GiB, used: 7 * GiB, cache: 4 * GiB, offset: 200 << 20, amp: 400 << 20, period: 11 * time.Second},
		{name: "sitting just under the line, rising over it",
			total: 12 * GiB, used: 7 * GiB, cache: 4 * GiB, offset: -(200 << 20), amp: 400 << 20, period: 13 * time.Second},
		{name: "slow swings, a minute each way", total: 14 * GiB, used: 6 * GiB, cache: 7 * GiB, active: 5 * GiB,
			amp: 500 << 20, period: 2 * time.Minute},
		{name: "a small VM that wants more than the host can spare",
			total: 6 * GiB, used: 5 * GiB, cache: GiB / 2, amp: 300 << 20, period: 5 * time.Second},
	} {
		t.Run(h.name, func(t *testing.T) {
			v := newSimVM(memPolicy{Min: 4 * GiB, Cap: 16 * GiB}, h.total, h.used, h.cache)
			v.active = h.active
			v.cacheRate = 50 << 20
			if h.idle {
				v.idle = v.agents
			}
			base := v.resident() + HostKeep(nov18Host) + h.offset
			v.free = base
			v.run(t, 0, 10*time.Minute, func(at time.Duration, v *simVM) {
				swing := math.Sin(2 * math.Pi * at.Seconds() / h.period.Seconds())
				if h.square {
					swing = cmp.Or(math.Copysign(1, swing), 1)
				}
				v.free = base + int64(float64(h.amp)*swing)
				if v.hostAvailable() < hostCriticalAt(nov18Host) {
					t.Fatalf("at %s the host is critical, which this replay isn't about: %v", at, v)
				}
			})
			type resize struct {
				simStep
				grow bool
			}
			var all []resize
			for _, g := range v.grows {
				all = append(all, resize{g, true})
			}
			for _, s := range v.shrinks {
				all = append(all, resize{s, false})
			}
			slices.SortFunc(all, func(a, b resize) int { return cmp.Compare(a.at, b.at) })
			turns := 0
			for i := 1; i < len(all); i++ {
				if all[i].grow == all[i-1].grow {
					continue
				}
				turns++
				if gap := all[i].at - all[i-1].at; gap < memTurnAfter {
					t.Errorf("resized %s → %s at %s and back %s → %s %s later, want at least %s between",
						gib(all[i-1].from), gib(all[i-1].to), all[i-1].at, gib(all[i].from), gib(all[i].to), gap, memTurnAfter)
				}
			}
			if turns > 1 || len(all) > 4 {
				t.Errorf("%d resizes with %d turns in ten minutes, want it to settle: grows %v, shrinks %v, ended %v", len(all), turns, v.grows, v.shrinks, v)
			}
			// Settled means the last minutes are still.
			if n := len(all); n > 0 && all[n-1].at > 5*time.Minute {
				t.Errorf("still resizing at %s: grows %v, shrinks %v", all[n-1].at, v.grows, v.shrinks)
			}
		})
	}
}

// TestVMIsNotSizedForItsActiveCache: 16 GiB with 4.4 GiB in use, as in that
// log, on a host with plenty: the target was use, headroom and every active
// file page up to half the cap, which a VM that has run a day has many of.
// Now it keeps room for the cache allowance, and gives the rest back.
func TestVMIsNotSizedForItsActiveCache(t *testing.T) {
	v := newSimVM(memPolicy{Min: 4 * GiB, Cap: 16 * GiB}, 16*GiB, 4*GiB+400<<20, 11*GiB)
	v.active = 8 * GiB
	v.cacheRate = 0
	v.free = 40 * GiB
	v.idle = v.agents - 1 // one working
	v.run(t, 0, 3*time.Minute, nil)
	// 4.4 in use, 1.1 of cache allowance, 2.25 of headroom (a busy agent's
	// GiB and five idle ones' 256 MiB), in whole granules.
	if v.total != 8*GiB || len(v.shrinks) != 1 {
		t.Errorf("ended %v after shrinks %v, want one shrink to 8 GiB", v, v.shrinks)
	}
}
