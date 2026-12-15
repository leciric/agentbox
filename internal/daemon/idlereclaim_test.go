package daemon

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// fakeIdleCgroups records what idle reclaim did to each machine.
type fakeIdleCgroups struct {
	mu                       sync.Mutex
	froze, thawed, reclaimed []string
	left                     int
}

func (f *fakeIdleCgroups) Freeze(instance string) (*agent.IdleFreeze, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.froze = append(f.froze, instance)
	return &agent.IdleFreeze{Frozen: []agent.IdleProcess{{PID: 7, Name: "node", RSS: 1 << 30}}, Left: f.left}, nil
}

func (f *fakeIdleCgroups) Thaw(instance string, fr *agent.IdleFreeze) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	what := instance
	if fr == nil {
		what += " (unknown)"
	}
	f.thawed = append(f.thawed, what)
	return nil
}

func (f *fakeIdleCgroups) Reclaim(_ context.Context, instance string) (int64, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reclaimed = append(f.reclaimed, instance)
	return 2 << 30, 1 << 30, nil
}

func (f *fakeIdleCgroups) counts() (froze, thawed int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.froze), len(f.thawed)
}

func newIdleReclaimTest(t *testing.T, on bool) (testDaemon, state.Agent, *fakeIdleCgroups) {
	t.Helper()
	d, a := newAutoStopIdleTest(t, "Running", time.Now().Add(-time.Hour))
	cg := &fakeIdleCgroups{}
	d.srv.idleCgroups = cg
	if err := d.srv.store.SetFlag(context.Background(), state.SettingIdleReclaim, on); err != nil {
		t.Fatal(err)
	}
	return d, a, cg
}

// TestIdleReclaimOffDoesNothing: off, as it is until somebody turns it on,
// nothing is frozen or stopped however long an agent idles, and the one pass
// that wakes what an earlier daemon froze finds nothing it knows of.
func TestIdleReclaimOffDoesNothing(t *testing.T) {
	t.Parallel()
	d, a, cg := newIdleReclaimTest(t, false)
	d.srv.setOutcome(a, api.AgentOutcomeDone, "")
	for range 3 {
		d.srv.stepIdleReclaim(context.Background(), time.Now().Add(24*time.Hour))
	}
	if froze, _ := cg.counts(); froze != 0 {
		t.Errorf("froze %v with the setting off", cg.froze)
	}
	if got := instanceStatus(t, d); got != "Running" {
		t.Errorf("instance = %q, want still Running", got)
	}
	if len(cg.thawed) != 1 || cg.thawed[0] != a.Instance+" (unknown)" {
		t.Errorf("thawed %v, want one look for what an earlier daemon froze", cg.thawed)
	}
}

// TestIdleReclaimFreezesAnIdleAgentAndAMessageWakesIt is the freeze half:
// not before the wait, once after it, shown on the agent, and woken by the
// first touch.
func TestIdleReclaimFreezesAnIdleAgentAndAMessageWakesIt(t *testing.T) {
	t.Parallel()
	d, a, cg := newIdleReclaimTest(t, true)
	ctx := context.Background()
	created := time.Now().Add(-time.Hour)

	d.srv.stepIdleReclaim(ctx, created.Add(29*time.Minute))
	if froze, _ := cg.counts(); froze != 0 {
		t.Fatalf("froze after 29 minutes idle: %v", cg.froze)
	}
	d.srv.stepIdleReclaim(ctx, created.Add(31*time.Minute))
	d.srv.stepIdleReclaim(ctx, created.Add(32*time.Minute))
	if froze, _ := cg.counts(); froze != 1 {
		t.Fatalf("froze %v, want once after 30 minutes idle", cg.froze)
	}
	if got := d.srv.reclaimedOf(a.Ref(), "running"); got != api.ReclaimedFrozen {
		t.Errorf("reclaimed = %q, want frozen", got)
	}
	// Not finished (no outcome): its machine keeps running however long.
	d.srv.stepIdleReclaim(ctx, created.Add(5*time.Hour))
	if got := instanceStatus(t, d); got != "Running" {
		t.Errorf("an unfinished agent's machine is %q", got)
	}

	d.srv.touchIdle(a.Ref())
	if _, thawed := cg.counts(); thawed != 2 { // the first step's look, then this
		t.Errorf("thawed %v after a touch", cg.thawed)
	}
	if got := d.srv.reclaimedOf(a.Ref(), "running"); got != "" {
		t.Errorf("reclaimed = %q after waking", got)
	}
	// Touched now: its idle time starts again.
	d.srv.stepIdleReclaim(ctx, time.Now().Add(time.Minute))
	if froze, _ := cg.counts(); froze != 1 {
		t.Errorf("froze again a minute after a touch: %v", cg.froze)
	}
}

// TestIdleReclaimLeavesWhatIsInUse: an open desktop or terminal, or a heavy
// run the governor holds, keeps an agent from freezing, and one frozen wakes.
func TestIdleReclaimLeavesWhatIsInUse(t *testing.T) {
	t.Parallel()
	d, a, cg := newIdleReclaimTest(t, true)
	ctx := context.Background()
	later := time.Now().Add(time.Hour)

	closeView := d.srv.viewIdle(a.Ref())
	d.srv.stepIdleReclaim(ctx, later)
	if froze, _ := cg.counts(); froze != 0 {
		t.Errorf("froze with its desktop open: %v", cg.froze)
	}
	closeView()

	d.srv.heavy.mu.Lock()
	d.srv.heavy.g.Ask(a.Ref(), "k", "go test ./...", time.Hour, time.Now())
	d.srv.heavy.mu.Unlock()
	d.srv.stepIdleReclaim(ctx, later)
	if froze, _ := cg.counts(); froze != 0 {
		t.Errorf("froze with a heavy run going: %v", cg.froze)
	}
	d.srv.heavy.mu.Lock()
	d.srv.heavy.g.End(a.Ref(), "k")
	d.srv.heavy.mu.Unlock()

	d.srv.stepIdleReclaim(ctx, later)
	if froze, _ := cg.counts(); froze != 1 {
		t.Fatalf("froze %v once nothing held it", cg.froze)
	}
	closeView = d.srv.viewIdle(a.Ref())
	defer closeView()
	if got := d.srv.reclaimedOf(a.Ref(), "running"); got != "" {
		t.Errorf("still %q with its terminal open", got)
	}
}

// TestIdleReclaimStopsAFinishedAgent is the stop half: a finished agent idle
// past the second wait has its machine stopped, shown on it, without the
// retired mark that would keep automatic messages from starting it again.
func TestIdleReclaimStopsAFinishedAgent(t *testing.T) {
	t.Parallel()
	d, a, cg := newIdleReclaimTest(t, true)
	ctx := context.Background()
	created := time.Now().Add(-time.Hour)
	d.srv.setOutcome(a, api.AgentOutcomeDone, "")

	d.srv.stepIdleReclaim(ctx, created.Add(31*time.Minute))
	if got := instanceStatus(t, d); got != "Running" {
		t.Fatalf("stopped after 31 minutes: %q", got)
	}
	if froze, _ := cg.counts(); froze != 1 {
		t.Errorf("froze %v before stopping", cg.froze)
	}
	d.srv.stepIdleReclaim(ctx, created.Add(61*time.Minute))
	if got := instanceStatus(t, d); got != "Stopped" {
		t.Fatalf("instance = %q after 61 minutes finished, want Stopped", got)
	}
	if _, thawed := cg.counts(); thawed < 2 {
		t.Errorf("stopped without waking what it froze first: %v", cg.thawed)
	}
	if got := d.srv.reclaimedOf(a.Ref(), "stopped"); got != api.ReclaimedStopped {
		t.Errorf("reclaimed = %q, want stopped", got)
	}
	d.srv.mu.Lock()
	retired := d.srv.retired[a.Ref()]
	d.srv.mu.Unlock()
	if retired {
		t.Error("marked retired: automatic messages wouldn't start it again")
	}
	// Turned off, nothing it did is shown any more.
	if err := d.srv.store.SetFlag(ctx, state.SettingIdleReclaim, false); err != nil {
		t.Fatal(err)
	}
	d.srv.stepIdleReclaim(ctx, time.Now())
	if got := d.srv.reclaimedOf(a.Ref(), "stopped"); got != "" {
		t.Errorf("reclaimed = %q after turning it off", got)
	}
}

// TestIdleReclaimLeavesAnAgentJustStarted: an agent started again after idle
// reclaim stopped it isn't stopped at once for the time it idled before: its
// clock starts again when it has started, as a message's would.
func TestIdleReclaimLeavesAnAgentJustStarted(t *testing.T) {
	t.Parallel()
	d, a, _ := newIdleReclaimTest(t, true)
	ctx := context.Background()
	d.srv.setOutcome(a, api.AgentOutcomeDone, "")
	d.srv.stepIdleReclaim(ctx, time.Now())
	if got := instanceStatus(t, d); got != "Stopped" {
		t.Fatalf("instance = %q after an hour finished, want Stopped", got)
	}
	if err := d.srv.startMachine(ctx, d.srv.manager(nil), a, "a start request"); err != nil {
		t.Fatal(err)
	}
	d.srv.stepIdleReclaim(ctx, time.Now().Add(time.Minute))
	if got := instanceStatus(t, d); got != "Running" {
		t.Fatalf("instance = %q a minute after it was started, want Running", got)
	}
	d.srv.stepIdleReclaim(ctx, time.Now().Add(61*time.Minute))
	if got := instanceStatus(t, d); got != "Stopped" {
		t.Fatalf("instance = %q 61 minutes after it was started, finished, want Stopped", got)
	}
}

// TestIdleReclaimStopsNothingItCantFreeze: what couldn't be frozen is left
// running and counted, nothing is said in the chat (there is nothing to
// start again), and an idle stop is recorded as that, not as the agent
// having been retired.
func TestIdleReclaimStopsNothingItCantFreeze(t *testing.T) {
	t.Parallel()
	d, a, cg := newIdleReclaimTest(t, true)
	ctx := context.Background()
	cg.left = 2
	if err := d.srv.store.SetAgentAI(ctx, a.Project, a.Name, "claude"); err != nil {
		t.Fatal(err)
	}
	events := func(kind string) []memory.Event {
		events, err := d.srv.memory().Events(ctx, a.Project, memory.EventFilter{Types: []string{kind}})
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
	// Idle an hour, not finished: frozen, not stopped.
	d.srv.stepIdleReclaim(ctx, time.Now().Add(time.Minute))
	waitFor(t, "the freeze to be recorded", func() bool { return len(events("idle_frozen")) == 1 })
	if got := string(events("idle_frozen")[0].Payload); !strings.Contains(got, `"left":2`) || strings.Contains(got, "stopped") {
		t.Errorf("the freeze reads %s", got)
	}
	items, err := d.srv.store.ChatItems(ctx, a.Project, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if strings.Contains(string(it.Data), "AgentBox stopped") {
			t.Errorf("the chat was told something was stopped: %s", it.Data)
		}
	}
	// Finished and idle past the stop wait: On hold, and not "retired".
	d.srv.setOutcome(a, api.AgentOutcomeDone, "done")
	d.srv.stepIdleReclaim(ctx, time.Now().Add(2*time.Hour))
	if got := instanceStatus(t, d); got != "Stopped" {
		t.Fatalf("instance = %q two hours after it finished, want Stopped", got)
	}
	waitFor(t, "the stop to be recorded", func() bool { return len(events("agent_idle_stopped")) == 1 })
	if got := events("agent_retired"); len(got) != 0 {
		t.Errorf("an idle stop was recorded as a retirement: %s", got[0].Payload)
	}
}

// TestIdleReclaimSettings: its waits are the defaults until changed, and
// kept to a minute to a day. A new install has it on (FlagOn): the test's
// daemon turned it off.
func TestIdleReclaimSettings(t *testing.T) {
	t.Parallel()
	d, _, _ := newIdleReclaimTest(t, false)
	ctx := context.Background()
	got, err := d.client.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.IdleReclaim || got.IdleFreezeSeconds != 1800 || got.IdleStopSeconds != 3600 {
		t.Errorf("turned off: on %v, waits %d and %d; want off, 1800 and 3600", got.IdleReclaim, got.IdleFreezeSeconds, got.IdleStopSeconds)
	}
	on, freeze, stop := true, 120, 3600
	if got, err = d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{IdleReclaim: &on, IdleFreezeSeconds: &freeze, IdleStopSeconds: &stop}); err != nil {
		t.Fatal(err)
	}
	if !got.IdleReclaim || got.IdleFreezeSeconds != 120 || got.IdleStopSeconds != 3600 {
		t.Errorf("after setting: %v, %d, %d", got.IdleReclaim, got.IdleFreezeSeconds, got.IdleStopSeconds)
	}
	short := 30
	if _, err := d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{IdleFreezeSeconds: &short}); err == nil {
		t.Error("took a 30-second wait")
	}
}
