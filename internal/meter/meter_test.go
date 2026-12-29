package meter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/redact"
	"agentbox/internal/state"
)

var t0 = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

// bench is a Meter over a machine whose totals the test moves by hand.
type bench struct {
	m      *Meter
	stalls agent.AgentStalls
	up     bool
	boot   time.Duration
	jumped time.Duration // how far the wall clock is off
	rows   []state.ResourceTime
	calls  []state.ResourceCall
}

var target = Target{ID: "id1", Project: "acme", Name: "agent-1", Instance: "acme_agent-1"}

func newBench() *bench {
	b := &bench{up: true, stalls: agent.AgentStalls{Cgroup: 1, CPU: &agent.Stall{}, IO: &agent.Stall{}, Memory: &agent.Stall{}}}
	b.m = New(func(rows []state.ResourceTime, calls []state.ResourceCall) {
		b.rows, b.calls = append(b.rows, rows...), append(b.calls, calls...)
	})
	b.m.VM = func() (VMReading, bool) { return VMReading{}, false }
	b.m.Boot = func() time.Duration { return b.boot }
	b.m.Read = func(string) (agent.AgentStalls, bool) {
		// A copy: the meter keeps what it read.
		out := b.stalls
		for _, p := range []**agent.Stall{&out.CPU, &out.IO, &out.Memory} {
			if *p != nil {
				c := **p
				*p = &c
			}
		}
		return out, b.up
	}
	return b
}

func sec(n int) time.Duration { return time.Duration(n) * time.Second }

func (b *bench) at(n int, e Event) {
	b.boot = sec(n)
	e.At = t0.Add(b.boot + b.jumped)
	b.m.Event(target, e)
	b.m.work()
}

func (b *bench) tick(n int, running ...Target) {
	b.boot = sec(n)
	b.m.Tick(t0.Add(b.boot+b.jumped), running)
	b.m.work()
}

// stall moves the full totals (and some with them) on.
func (b *bench) stall(cpu, io, mem int) {
	for p, n := range map[*agent.Stall]int{b.stalls.CPU: cpu, b.stalls.IO: io, b.stalls.Memory: mem} {
		if p != nil {
			p.Full, p.Some = p.Full+sec(n), p.Some+sec(n)
		}
	}
}

func (b *bench) total() (out state.ResourceTime) {
	b.m.Flush()
	for _, r := range b.rows {
		out.Model += r.Model
		out.Compute += r.Compute
		out.ResourceWait += r.ResourceWait
		out.Waiting += r.Waiting
		out.Idle += r.Idle
		out.Unmeasured += r.Unmeasured
		out.CPU.Full += r.CPU.Full
		out.CPU.Some += r.CPU.Some
		out.CPU.Measured += r.CPU.Measured
		out.Memory.Measured += r.Memory.Measured
	}
	return out
}

func split(r state.ResourceTime) [6]time.Duration {
	return [6]time.Duration{r.Model, r.Compute, r.ResourceWait, r.Waiting, r.Idle, r.Unmeasured}
}

// want checks the split: model, compute, resource wait, waiting, idle,
// unmeasured, in seconds.
func (b *bench) want(t *testing.T, seconds ...int) state.ResourceTime {
	t.Helper()
	var w [6]time.Duration
	for i, n := range seconds {
		w[i] = sec(n)
	}
	got := b.total()
	if split(got) != w {
		t.Errorf("model, compute, wait, waiting, idle, unmeasured = %v, want %v", split(got), w)
	}
	return got
}

func TestTheSplitAddsUp(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.tick(0, target)
	b.at(10, Event{Kind: TurnBegin, ID: "turn"}) // 10 idle
	b.at(15, Event{Kind: ToolBegin, ID: "a"})    // 5 model
	b.stall(3, 8, 1)
	b.at(35, Event{Kind: ToolEnd, ID: "a", Tool: "Bash", Command: "go test"}) // 20: 8 waited, the largest
	b.at(37, Event{Kind: WaitBegin, ID: "permission"})                        // 2 model
	b.at(47, Event{Kind: WaitEnd, ID: "permission"})                          // 10 waiting
	b.at(50, Event{Kind: TurnEnd, ID: "turn"})                                // 3 model
	b.tick(60, target)                                                        // 10 idle
	got := b.want(t, 10, 12, 8, 10, 20, 0)
	if got.CPU.Full != sec(3) || got.CPU.Measured != sec(60) {
		t.Errorf("cpu = %+v", got.CPU)
	}
	if len(b.calls) != 1 || b.calls[0].Waited != sec(8) || b.calls[0].Wall != sec(20) || b.calls[0].Command != "go test" {
		t.Errorf("calls = %+v", b.calls)
	}
}

func TestOverlappingCallsCountOnce(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.at(0, Event{Kind: TurnBegin, ID: "turn"})
	b.at(0, Event{Kind: ToolBegin, ID: "a"})
	b.at(10, Event{Kind: ToolBegin, ID: "b"}) // a subagent's, say
	b.stall(30, 0, 0)                         // more than the time: capped
	b.at(20, Event{Kind: ToolEnd, ID: "a"})
	b.at(30, Event{Kind: ToolEnd, ID: "b"})
	b.at(35, Event{Kind: TurnEnd})
	b.want(t, 5, 20, 10, 0, 0, 0)
	if len(b.calls) != 2 {
		t.Errorf("each call that waited has its row: %+v", b.calls)
	}
}

func TestWritingACallIsTheModels(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.at(0, Event{Kind: TurnBegin, ID: "turn"})
	b.at(1, Event{Kind: ToolWrite, ID: "w"})
	b.at(41, Event{Kind: ToolWrite, ID: "w"}) // 41 model: the input, written
	b.at(42, Event{Kind: ToolBegin, ID: "w"}) // 1 model
	b.stall(3, 0, 0)
	b.at(52, Event{Kind: ToolEnd, ID: "w"}) // 7 compute, 3 wait
	// One that never says it runs did from when it was last written, even
	// with what was measured since already recorded.
	b.at(53, Event{Kind: ToolWrite, ID: "q"}) // 1 model
	b.at(63, Event{Kind: ToolWrite, ID: "q"}) // 10 model
	b.stall(20, 0, 0)
	b.tick(93, target)
	b.stall(0, 2, 0)
	b.at(103, Event{Kind: ToolEnd, ID: "q"}) // 18 compute, 22 wait
	b.at(104, Event{Kind: TurnEnd})          // 1 model
	b.want(t, 54, 25, 25, 0, 0, 0)
	if len(b.calls) != 1 || b.calls[0].Wall != sec(40) || b.calls[0].Waited != sec(20) {
		t.Errorf("calls = %+v", b.calls)
	}
}

func TestACounterGoingBackStartsAgain(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.stall(100, 100, 100)
	b.tick(0, target)
	b.at(10, Event{Kind: TurnBegin, ID: "turn"})
	b.at(10, Event{Kind: ToolBegin, ID: "a"})
	*b.stalls.CPU, *b.stalls.IO, *b.stalls.Memory = agent.Stall{}, agent.Stall{}, agent.Stall{}
	b.at(30, Event{Kind: ToolEnd, ID: "a"}) // 20 unmeasured, no row
	b.at(31, Event{Kind: ToolBegin, ID: "b"})
	b.stall(6, 0, 0)
	b.at(41, Event{Kind: ToolEnd, ID: "b"})
	b.at(41, Event{Kind: TurnEnd})
	got := b.want(t, 1, 4, 6, 0, 10, 20)
	if got.CPU.Full != sec(6) || len(b.calls) != 1 {
		t.Errorf("cpu %+v, calls %+v", got.CPU, b.calls)
	}

	// A new cgroup, its totals higher than the old one's.
	b = newBench()
	b.tick(0, target)
	b.stalls.Cgroup = 2
	b.stall(50, 50, 50)
	b.tick(60, target)
	if got := b.want(t, 0, 0, 0, 0, 0, 60); got.CPU.Full != 0 {
		t.Errorf("a recreated cgroup's totals counted: %+v", got.CPU)
	}
}

func TestAMissingPSIFileIsUnknown(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.stalls.Memory = nil
	b.at(0, Event{Kind: TurnBegin, ID: "turn"})
	b.at(5, Event{Kind: ToolBegin, ID: "a"})
	b.stall(10, 0, 0)
	b.at(25, Event{Kind: ToolEnd, ID: "a"})
	b.at(30, Event{Kind: TurnEnd})
	got := b.want(t, 10, 0, 0, 0, 0, 20)
	if got.CPU.Measured != sec(30) || got.Memory.Measured != 0 || len(b.calls) != 0 {
		t.Errorf("cpu %+v, memory %+v, calls %+v", got.CPU, got.Memory, b.calls)
	}
}

func TestARestartInMidTurnCountsNothingTwice(t *testing.T) {
	t.Parallel()
	first := newBench()
	first.at(0, Event{Kind: TurnBegin, ID: "turn"})
	first.at(10, Event{Kind: ToolBegin, ID: "a"})
	first.tick(60, target)
	first.want(t, 10, 50, 0, 0, 0, 0)

	// The next daemon knows nothing of the call, whose end it is told, and
	// the turn it carries on starts at 200.
	next := newBench()
	next.at(100, Event{Kind: ToolEnd, ID: "a"})
	next.tick(120, target)
	next.at(130, Event{Kind: TurnBegin, ID: "turn-2"})
	next.at(150, Event{Kind: TurnEnd})
	next.want(t, 20, 0, 0, 0, 30, 0)
}

func TestWhatElseIsNotAgentTime(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.tick(0, target)
	b.up = false
	b.tick(60) // stopped: nothing
	b.up = true
	b.tick(600, target) // a new baseline
	b.tick(660, target) // 60 idle
	b.at(660, Event{Kind: TurnBegin, ID: "turn"})
	b.at(670, Event{Kind: PauseBegin})
	b.at(690, Event{Kind: PauseEnd})            // 20 unmeasured
	b.at(1000, Event{Kind: WaitBegin, ID: "q"}) // 310 with no move: asleep
	b.at(1000, Event{Kind: TurnEnd})
	b.want(t, 10, 0, 0, 0, 60, 330)
}

func TestAQuestionLeftOpenStopsBeingWaitedFor(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.at(0, Event{Kind: TurnBegin, ID: "turn"})
	b.at(0, Event{Kind: ToolBegin, ID: "ask"})
	b.at(1, Event{Kind: WaitBegin, ID: "q", Question: true})
	b.at(21, Event{Kind: ToolEnd, ID: "ask"})
	b.at(30, Event{Kind: ToolBegin, ID: "go"})
	b.at(40, Event{Kind: ToolEnd, ID: "go"})
	b.at(40, Event{Kind: TurnEnd})
	// 1 compute, 29 waiting (the question, until another call began), 10 compute.
	b.want(t, 0, 11, 0, 29, 0, 0)
}

func TestCommandsAreShortAndMasked(t *testing.T) {
	t.Parallel()
	token := "ghp_" + strings.Repeat("a1B2", 9)
	got := shortCommand("GITHUB_TOKEN=" + token + " gh api\nsecond line")
	if strings.Contains(got, token) || strings.Contains(got, "second") || !strings.Contains(got, redact.Placeholder) {
		t.Errorf("shortCommand = %q", got)
	}
	if got := shortCommand(strings.Repeat("é", 300)); len(got) > maxCommand+len("…") || !strings.HasSuffix(got, "é…") {
		t.Errorf("a long command: %q", got)
	}
}

func TestTheVMsTotals(t *testing.T) {
	t.Parallel()
	proc := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(proc, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proc, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	machine := func(us string, steal string) {
		for _, name := range []string{"cpu", "io"} {
			write("pressure/"+name, "some avg10=0.00 avg60=0.00 avg300=0.00 total="+us+"\nfull avg10=0.00 avg60=0.00 avg300=0.00 total="+us+"\n")
		}
		write("stat", "cpu  1 0 1 100 0 0 0 "+steal+" 0 0\ncpu0 1 0 1 100 0 0 0 1 0 0\n")
	}
	b := newBench()
	b.m.VM = func() (VMReading, bool) { return readVM(proc) }
	machine("1000000", "100")
	b.tick(0)
	machine("3000000", "350")
	b.tick(60)
	machine("10", "1") // rebooted
	b.tick(120)
	b.m.Flush()
	if len(b.rows) != 2 {
		t.Fatalf("rows = %+v", b.rows)
	}
	r := b.rows[0]
	if r.AgentID != "" || r.CPU.Full != sec(2) || r.IO.Some != sec(2) || r.Memory.Measured != 0 || r.Steal != 2500*time.Millisecond || r.StealMeasured != sec(60) {
		t.Errorf("row = %+v", r)
	}
	if r := b.rows[1]; r.CPU.Measured != 0 || r.StealMeasured != 0 {
		t.Errorf("a reboot's totals counted: %+v", r)
	}
}

// A clock that jumps ahead for a tick and back moves nothing but the hour the
// time in between is filed in.
func TestAClockJumpLosesNoTime(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.m.VM = func() (VMReading, bool) {
		steal := b.boot / 10
		return VMReading{Steal: &steal}, true
	}
	b.tick(0, target)
	b.at(30, Event{Kind: TurnBegin, ID: "turn"}) // 30 idle
	b.at(40, Event{Kind: ToolBegin, ID: "a"})    // 10 model
	b.jumped = 3 * time.Hour
	b.tick(60, target)
	b.jumped = 0
	b.stall(0, 10, 0)
	b.tick(120, target)
	b.at(130, Event{Kind: ToolEnd, ID: "a"})   // 80 compute, 10 wait
	b.at(135, Event{Kind: TurnEnd})            // 5 model
	b.tick(180, target)                        // 45 idle
	b.jumped = -20 * time.Second               // a small correction
	b.tick(185, target)                        // 5 idle
	b.at(190, Event{Kind: TurnBegin, ID: "2"}) // 5 idle
	b.at(200, Event{Kind: TurnEnd})            // 10 model
	b.m.Flush()
	hours := map[int]time.Duration{}
	var steal, over time.Duration
	var agents []state.ResourceTime
	for _, r := range b.rows {
		if r.AgentID == "" {
			steal, over = steal+r.Steal, over+r.StealMeasured
			continue
		}
		agents = append(agents, r)
		hours[int(r.Hour.Sub(t0)/time.Hour)] += r.Model + r.Compute + r.ResourceWait + r.Idle
	}
	b.rows = agents
	b.want(t, 25, 80, 10, 0, 85, 0)
	if len(hours) != 2 || hours[0] != sec(140) || hours[3] != sec(60) {
		t.Errorf("by hour: %v, want 60s, what follows the jump, in the fourth", hours)
	}
	if over != sec(185) || steal != sec(185)/10 {
		t.Errorf("the VM's steal = %v over %v", steal, over)
	}
	if len(b.calls) != 1 || b.calls[0].Wall != sec(90) || !b.calls[0].At.Equal(t0.Add(sec(40))) {
		t.Errorf("calls = %+v", b.calls)
	}
}

func TestBootTimeGoesForward(t *testing.T) {
	t.Parallel()
	before := bootTime()
	time.Sleep(20 * time.Millisecond)
	if long := bootTime() - before; long < 20*time.Millisecond || long > time.Minute {
		t.Errorf("20ms took %v", long)
	}
}

func TestAPauseBetweenTurnsIsNotIdle(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.tick(0, target)
	b.at(10, Event{Kind: PauseBegin}) // 10 idle
	b.at(50, Event{Kind: PauseEnd})   // nothing
	b.tick(60, target)                // 10 idle
	b.at(65, Event{Kind: PauseBegin}) // 5 idle
	b.at(80, Event{Kind: TurnBegin, ID: "turn"})
	b.at(90, Event{Kind: TurnEnd})
	b.want(t, 10, 0, 0, 0, 25, 0)
}

func TestForgetting(t *testing.T) {
	t.Parallel()
	b := newBench()
	other := Target{ID: "id2", Project: "other", Name: "agent-1", Instance: "other_agent-1"}
	b.tick(0, target, other)
	b.at(10, Event{Kind: TurnBegin, ID: "turn"})
	b.at(20, Event{Kind: TurnEnd})
	b.m.Forget(target.ID)
	b.m.work()
	b.at(50, Event{Kind: TurnBegin, ID: "turn"}) // 30 unseen
	b.at(55, Event{Kind: WaitBegin, ID: "q"})    // 5 model, never recorded:
	b.m.ForgetProject(target.Project)
	b.want(t, 10, 0, 0, 0, 10, 0)
	b.tick(60, other)
	b.want(t, 10, 0, 0, 0, 70, 0)
}

// An interval across the hour is filed in both, and a piece of it moved from
// the model to the tool is moved in each.
func TestAnIntervalAcrossTheHourIsSplit(t *testing.T) {
	t.Parallel()
	b := newBench()
	b.at(3580, Event{Kind: TurnBegin, ID: "turn"})
	b.at(3590, Event{Kind: ToolWrite, ID: "w"})
	b.at(3620, Event{Kind: ToolEnd, ID: "w", From: t0.Add(sec(3605))})
	b.m.Flush()
	for _, r := range b.rows {
		want := [2]time.Duration{}
		if r.Hour.Equal(t0) {
			want = [2]time.Duration{sec(20), 0}
		} else if r.Hour.Equal(t0.Add(time.Hour)) {
			want = [2]time.Duration{sec(5), sec(15)}
		}
		if got := [2]time.Duration{r.Model, r.Compute}; got != want {
			t.Errorf("hour %v: model, compute = %v, want %v", r.Hour, got, want)
		}
	}
}
