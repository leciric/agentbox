package daemon

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/state"
)

// The cap on what one agent keeps writing to the disk (agent/diskcap.go):
// each agent's machine has a budget, a large burst that comes back at a
// steady rate, and one that has spent it has its writers paused in turns to
// keep to that rate. Its chat goes on, and it is told. While the daemon itself
// waits for the disk, the agent that has written the most is held to the rate
// long before its burst is spent: that wait is the app's, and every chat's.
//
// Nothing here asks the database or Incus, which are what waits then.

const (
	// diskCapEvery is how often what agents wrote is looked at, and
	// diskCapHeldEvery while one is held to the rate.
	diskCapEvery     = 2 * time.Second
	diskCapHeldEvery = 250 * time.Millisecond
	// diskFindEvery is how often an agent held to the rate is searched for
	// writers started since.
	diskFindEvery = 5 * time.Second
	// diskStall is the share of the last 10 s, in percent, the daemon waited
	// for the disk past which it is stalled, and diskStallHoldEvery the least
	// time between two agents being held for it, so the first shows.
	diskStall          = 40
	diskStallHoldEvery = 15 * time.Second
	// diskResume is what an agent's budget has to come back to for its
	// writers to go on, and diskRelease for it to be let go: it has stopped
	// writing at the rate for half a minute.
	diskResume  = agent.DiskRate / 4
	diskRelease = int64(1) << 30
	// diskToldEvery is the least time between two notices to an agent.
	diskToldEvery = 30 * time.Minute
)

// writerHold is agent.WriterHold, or a test's.
type writerHold interface {
	Find() (int, error)
	Pause(on bool) error
	Release() error
}

// diskCaps is the budgets, and what the cap does to the machines: agent's
// functions, or a test's.
type diskCaps struct {
	on      func() bool
	written func() map[string]int64
	stall   func() float64
	hold    func(instance string) writerHold
	left    func(instance string) error
	tell    func(instance, text string)

	// off is Settings.SlowHeavyWriters turned off, kept here so that no look
	// waits for the database.
	off atomic.Bool
	// held has each instance held to the rate, for diskHeld: mu is kept
	// through a look, which may wait for sudo.
	held     sync.Map
	mu       sync.Mutex
	agents   map[string]*diskCap
	lastHeld time.Time // for the daemon's stall
}

type diskCap struct {
	budget agent.DiskBudget
	rate   int64
	hold   writerHold // nil while it writes as it likes
	paused bool
	found  time.Time
	told   time.Time
}

func (s *Server) newDiskCaps() *diskCaps {
	return &diskCaps{
		on:      agent.SharedCgroups,
		written: agent.DiskWritten,
		stall:   agent.OwnDiskStall,
		hold:    func(instance string) writerHold { return agent.HoldWriters(instance) },
		left:    agent.ReleaseLeftWriters,
		tell:    s.tellDiskCapped,
		agents:  map[string]*diskCap{},
	}
}

// runDiskCaps looks at what the agents write until ctx ends, and then has
// every writer it paused go on.
func (s *Server) runDiskCaps(ctx context.Context) {
	d := s.diskCaps
	if !d.on() {
		return
	}
	for instance := range d.written() {
		if err := d.left(instance); err != nil {
			s.logf("disk: waking what was left paused in %s: %v", instance, err)
		}
	}
	if on, err := s.store.FlagOn(ctx, state.SettingSlowHeavyWriters); err == nil {
		d.off.Store(!on)
	}
	defer s.releaseDiskCaps()
	for {
		wait := diskCapEvery
		if d.off.Load() {
			s.releaseDiskCaps()
		} else if s.stepDiskCaps(time.Now()) {
			wait = diskCapHeldEvery
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// stepDiskCaps is one look, as of now; it says whether any agent is held to
// the rate.
func (s *Server) stepDiskCaps(now time.Time) (holding bool) {
	d := s.diskCaps
	d.mu.Lock()
	defer d.mu.Unlock()
	written := d.written()
	for instance, c := range d.agents {
		if _, ok := written[instance]; !ok { // stopped
			if c.hold != nil {
				_ = c.hold.Release()
				d.held.Delete(instance)
			}
			delete(d.agents, instance)
		}
	}
	var heaviest *diskCap
	for instance, n := range written {
		c := d.agents[instance]
		if c == nil {
			c = &diskCap{}
			d.agents[instance] = c
		}
		c.rate = c.budget.Look(n, now)
		if c.hold == nil && c.rate > agent.DiskRate && c.budget.Left < agent.DiskBurst-agent.DiskStalledBurst &&
			(heaviest == nil || c.budget.Left < heaviest.budget.Left) {
			heaviest = c
		}
	}
	if heaviest != nil && now.Sub(d.lastHeld) >= diskStallHoldEvery && d.stall() >= diskStall {
		heaviest.budget.Left = min(heaviest.budget.Left, -1)
		d.lastHeld = now
	}
	for instance, c := range d.agents {
		s.stepDiskCap(instance, c, now)
		holding = holding || c.hold != nil
	}
	return holding
}

func (s *Server) stepDiskCap(instance string, c *diskCap, now time.Time) {
	d := s.diskCaps
	over := c.budget.Left < 0
	if c.hold == nil {
		if !over {
			return
		}
		c.hold = d.hold(instance)
		d.held.Store(instance, true)
		c.paused, c.found = false, time.Time{}
		s.logf("disk: %s wrote %s faster than %s/s: held to that until it writes less", instance,
			agent.HumanBytes(agent.DiskBurst-c.budget.Left), agent.HumanBytes(agent.DiskRate))
	}
	if c.budget.Left >= diskRelease {
		if err := c.hold.Release(); err != nil {
			s.logOnce("disk "+instance, fmt.Sprintf("disk: letting %s write again: %v", instance, err))
		}
		c.hold, c.paused = nil, false
		d.held.Delete(instance)
		s.logf("disk: %s writes less: no longer held", instance)
		return
	}
	// Writers started since are looked for while something writes: with all
	// of them paused, nothing does.
	if c.rate > 0 && now.Sub(c.found) >= diskFindEvery {
		c.found = now
		n, err := c.hold.Find()
		if err != nil {
			s.logOnce("disk "+instance, fmt.Sprintf("disk: finding what writes in %s: %v", instance, err))
		}
		if n > 0 && (c.told.IsZero() || now.Sub(c.told) >= diskToldEvery) {
			c.told = now
			go d.tell(instance, diskCappedText)
		}
	}
	pause := over || c.paused && c.budget.Left < diskResume
	if pause == c.paused {
		return
	}
	if err := c.hold.Pause(pause); err != nil {
		s.logOnce("disk "+instance, fmt.Sprintf("disk: pausing what writes in %s: %v", instance, err))
	}
	c.paused = pause
}

// releaseDiskCaps lets every agent held to the rate go on.
func (s *Server) releaseDiskCaps() {
	d := s.diskCaps
	d.mu.Lock()
	defer d.mu.Unlock()
	for instance, c := range d.agents {
		if c.hold == nil {
			continue
		}
		if err := c.hold.Release(); err != nil {
			s.logf("disk: letting %s write again: %v", instance, err)
		}
		c.hold, c.paused = nil, false
		d.held.Delete(instance)
	}
}

// diskHeld says whether an agent's machine is held to the rate: idle reclaim
// leaves it alone, as both pause its processes.
func (s *Server) diskHeld(instance string) bool {
	_, held := s.diskCaps.held.Load(instance)
	return held
}

var diskCappedText = fmt.Sprintf("Your machine has kept writing to the disk that every agent and AgentBox share, so its commands that write are now slowed to %s a second: "+
	"they are paused for up to 10 seconds at a time and go on by themselves, so one that seems to hang is only waiting. Your chat isn't slowed. "+
	"It ends once they write less. If this is a benchmark or generates files, make it smaller or stop it; "+
	"files you only need for a moment can go in /t, which is memory.", agent.HumanBytes(agent.DiskRate))

// tellDiskCapped tells the agent whose machine is instance.
func (s *Server) tellDiskCapped(instance, text string) {
	ctx := s.background()
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		return
	}
	for _, a := range agents {
		if a.Instance != instance || a.IsLead() {
			continue
		}
		s.logf("disk: %s: %s", a.Ref(), text)
		if _, err := s.tellUnlessRetired(ctx, a, text); err != nil {
			s.logf("disk: telling %s its writes are slowed: %v", a.Ref(), err)
		}
	}
}
