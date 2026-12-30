package chat

import (
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// clocked drives a turn's clock by hand, in minutes from its start.
type clocked struct {
	c     *conversation
	start time.Time
}

func newClocked() *clocked {
	start := time.Now()
	t := &turn{id: "t1", startedAt: start, promptAt: start}
	t.asked(start)
	return &clocked{c: &conversation{m: &Manager{}, agent: testAgent, turn: t, tools: map[string]*api.ChatItem{},
		byID: map[string]*api.ChatItem{}, pending: map[string]func(any, error){},
		// What it touches is marked, and never flushed: there is no store.
		dirty: map[string]bool{}, unsaved: map[string]bool{}, timer: time.NewTimer(time.Hour)}, start: start}
}

func (k *clocked) at(m float64) time.Time {
	return k.start.Add(time.Duration(m * float64(time.Minute)))
}

// says streams text at m, tool sends an update of call id's.
func (k *clocked) says(m float64) { k.c.turn.streamed(k.at(m)) }
func (k *clocked) tool(m float64, id, name, status string) {
	u := acp.SessionUpdate{SessionUpdate: "tool_call_update", ToolCallID: id, Status: status}
	it := k.c.tools[id]
	if it == nil {
		u.SessionUpdate = "tool_call"
		it = &api.ChatItem{Tool: &api.ChatTool{CallID: id, Name: name, Status: "pending"}}
		k.c.tools[id] = it
	}
	k.c.turn.toolUpdate(u, k.at(m))
	open := toolOpen(it.Tool)
	it.Tool.Status = status
	if k.c.turn.clocks == nil {
		k.c.turn.clocks = map[string]*toolClock{}
	}
	if ran, ok := k.c.clockTool(k.c.turn.clocks, it.Tool, open, u, "", "t1", k.at(m)); ok {
		k.c.turn.toolSpans = append(k.c.turn.toolSpans, ran)
	}
}
func (k *clocked) span(from, to float64) span { return span{from: k.at(from), to: k.at(to)} }

// minutes is a turn's time by part, whole minutes, as it ends at end.
func (k *clocked) minutes(end float64) map[string]int {
	row, _ := turnTiming(k.c.turn, k.at(end))
	out := map[string]int{}
	add := func(part string, d time.Duration) {
		if n := int(d.Round(time.Minute) / time.Minute); n > 0 {
			out[part] = n
		}
	}
	add(partStart, row.Start)
	add(partModel, row.Model)
	add(partTools, row.Tools)
	total := row.Start + row.Model + row.Tools
	for part, d := range row.Parts {
		add(part, d)
		total += d
	}
	if total != row.Wall {
		out["doesn't add up"] = int((row.Wall - total) / time.Second)
	}
	return out
}

// What a turn waited for has its own name, and its parts add up to it.
func TestATurnsWaitsAreNamed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		run  func(k *clocked)
		end  float64
		want map[string]int
	}{
		{"a permission nobody answered for eight hours", func(k *clocked) {
			// The turn of 23 Dec: the call is written, its permission asked,
			// and it runs only once that is answered.
			k.tool(1, "c", "Bash", "pending")
			k.c.turn.waits()
			k.c.turn.perms = append(k.c.turn.perms, k.span(1, 481))
			k.tool(481, "c", "Bash", "in_progress")
			k.tool(482, "c", "Bash", "completed")
			k.says(483)
		}, 483, map[string]int{"model": 2, "permission": 480, "tools": 1}},
		{"a secret nobody gave", func(k *clocked) {
			k.tool(1, "c", "exec_command", "in_progress")
			k.c.turn.others = []*wait{{k.span(1, 121), api.PartCredential}}
			k.tool(121, "c", "exec_command", "completed")
			k.says(122)
		}, 122, map[string]int{"model": 2, "credential": 120}},
		{"a question asked beside the work", func(k *clocked) {
			// agentbox ask in the background: the agent goes on meanwhile.
			k.tool(1, "ask", "Bash", "in_progress")
			k.c.turn.others = []*wait{{k.span(1, 21), api.PartQuestion}}
			k.tool(2, "ask", "Bash", "completed")
			k.tool(3, "c", "Bash", "in_progress")
			k.tool(13, "c", "Bash", "completed")
			k.says(14)
		}, 14, map[string]int{"model": 3, "question": 1, "tools": 10}},
		{"a request that hung, then was answered", func(k *clocked) {
			k.tool(1, "c", "Bash", "in_progress")
			k.tool(2, "c", "Bash", "completed")
			k.says(27)
		}, 27, map[string]int{"model": 1, "tools": 1, "silent": 25}},
		{"a request never answered", func(k *clocked) {
			k.tool(1, "c", "Bash", "in_progress")
			k.tool(2, "c", "Bash", "completed")
		}, 32, map[string]int{"model": 1, "tools": 1, "silent": 30}},
		{"a monitor left running", func(k *clocked) {
			// claude-agent-acp keeps a Monitor's call in_progress for as
			// long as it runs; the model has long gone on.
			k.tool(1, "mon", "Monitor", "pending")
			k.tool(1, "mon", "Monitor", "in_progress")
			k.leave(1, "mon")
			k.says(3)
			k.tool(3, "mon", "Monitor", "in_progress")
			k.tool(4, "c", "Bash", "in_progress")
			k.tool(9, "c", "Bash", "completed")
			k.says(10)
		}, 10, map[string]int{"model": 5, "tools": 5}},
		{"subagents the turn was held open for", func(k *clocked) {
			k.says(1)
			k.c.turn.on = &adapter{subagents: map[string]*subagent{"s": {endedAt: k.at(41),
				card: &api.ChatItem{CreatedAt: k.at(0), Subagent: &api.ChatSubagent{Name: "Explore", State: "completed"}}}}}
		}, 42, map[string]int{"model": 1, "subagents": 40, "ending": 1}},
		{"a compaction", func(k *clocked) {
			k.tool(1, "x", "", "in_progress")
			k.c.tools["x"].Tool.Title, k.c.tools["x"].Tool.Kind = compactionTitle, "think"
			k.tool(4, "x", "", "completed")
			k.says(5)
		}, 5, map[string]int{"model": 2, "compaction": 3}},
		{"a night asleep, and a paused machine", func(k *clocked) {
			k.c.turn.others = []*wait{{k.span(1, 401), api.PartAsleep}, {k.span(402, 412), api.PartPaused}}
			k.says(413)
		}, 413, map[string]int{"asleep": 400, "paused": 10, "silent": 3}},
		{"calls in parallel", func(k *clocked) {
			k.tool(1, "a", "Bash", "in_progress")
			k.tool(1, "b", "Read", "in_progress")
			k.tool(3, "b", "Read", "completed")
			k.tool(5, "a", "Bash", "completed")
			k.says(6)
		}, 6, map[string]int{"model": 2, "tools": 4}},
	} {
		k := newClocked()
		tc.run(k)
		if got := k.minutes(tc.end); !mapsEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func (k *clocked) leave(m float64, id string) {
	k.c.leaveCall(id)
	// leaveCall reads the real clock: put its marks where the test's is.
	k.c.turn.genFrom, k.c.turn.askedAt = k.at(m), k.at(m)
	if n := len(k.c.turn.toolSpans); n > 0 {
		k.c.turn.toolSpans[n-1].to = k.at(m)
	}
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// Whatever overlaps whatever, no moment counts twice and none is lost.
func TestPartsAlwaysAddUp(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	for range 500 {
		k := newClocked()
		tr := k.c.turn
		some := func() span { a, b := r.Float64()*100-5, r.Float64()*30; return k.span(a, a+b) }
		for range r.IntN(6) {
			tr.toolSpans = append(tr.toolSpans, some())
			tr.model = append(tr.model, some())
			tr.perms = append(tr.perms, some())
			tr.lulls = append(tr.lulls, lull{some(), r.IntN(2) == 0})
			tr.others = append(tr.others, &wait{some(), []string{api.PartQuestion, api.PartAsleep, api.PartPaused}[r.IntN(3)]})
		}
		end := k.at(90)
		var total time.Duration
		last := tr.startedAt
		for _, s := range tr.stretches(end) {
			if s.from.Before(last) {
				t.Fatalf("%s at %v overlaps what came before, up to %v", s.part, s.from, last)
			}
			total, last = total+s.to.Sub(s.from), s.to
		}
		if total != end.Sub(tr.startedAt) {
			t.Fatalf("the parts add up to %v of %v", total, end.Sub(tr.startedAt))
		}
	}
}

// A message that waited behind a running turn is timed from when its own
// turn began: the wait is the other turn's time, already counted (the 3,782 s
// of "Starting" of 22 Dec).
func TestAQueuedMessageIsTimedFromItsOwnTurn(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	release := make(chan struct{})
	f := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
		if text == "first" {
			<-release
		}
		f.update(s, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, store, f)
	if _, err := m.Send(testAgent, "first"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the prompt", func() bool { return len(f.called(acp.MethodSessionPrompt)) == 1 })
	if _, err := m.Send(testAgent, "second"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	close(release)
	th := waitThread(t, m, testAgent, "both turns", turnsEnded(2))
	second := find(th, "user", 1)
	if r := second.Result; r.StartedAt == nil || r.StartedAt.Sub(second.CreatedAt) < time.Second {
		t.Errorf("the second turn started at %v, its message written at %v", r.StartedAt, second.CreatedAt)
	}
	for _, r := range timings(t, store, state.TimingTurn, 2) {
		if r.Turn == second.ID && (r.Wall > time.Second || r.Start > time.Second) {
			t.Errorf("the second turn took %v, %v of it starting: it counts the first's time", r.Wall, r.Start)
		}
	}
}

// A call waiting for the user is a permission's time, in the row and on the
// turn, and not the tool's.
func TestAPermissionIsTimed(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"rm","kind":"execute","status":"pending"}`)
		f.ask(s, `{"toolCallId":"t1"}`)
		f.update(s, `{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed"}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := newManager(t, store, f)
	if _, err := m.Send(testAgent, "go"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, testAgent, "the request", func(th api.ChatThread) bool { return find(th, "permission", 0).ID != "" })
	p, _ := m.Progress(testAgent.Ref())
	if doing, _ := m.Doing(testAgent.Ref()); !p.Waiting || p.WaitingSince.IsZero() || !strings.Contains(doing, "permission") {
		t.Errorf("progress = %+v, %q", p, doing)
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := m.Answer(testAgent, find(th, "permission", 0).ID, "allow-once"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))
	r := timings(t, store, state.TimingTurn, 1)[0]
	if r.Parts[api.PartPermission] < 200*time.Millisecond || r.Tools > 100*time.Millisecond {
		t.Errorf("permission %v, tools %v of %v", r.Parts[api.PartPermission], r.Tools, r.Wall)
	}
	if call := timings(t, store, state.TimingTool, 1)[0]; call.Wall > 100*time.Millisecond {
		t.Errorf("the call took %v: it counts the wait for its permission", call.Wall)
	}
}

// quietly has the chat's clock run ahead, so its turn has been silent for d.
func quietly(m *Manager, d time.Duration) {
	m.Now = func() time.Time { return time.Now().Add(d) }
}

// A turn whose model never answers is stopped and carried on, told not to run
// its commands again; a message the model never answered at all is sent again,
// twice at most.
func TestASilentTurnIsCarriedOn(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	prompts := make(chan string, 8)
	f := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
		prompts <- text
		if text == "test it" {
			f.update(s, `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"go test","kind":"execute","status":"in_progress"}`)
			f.update(s, `{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed"}`)
		}
		<-f.cancels
		return acp.PromptResponse{StopReason: "cancelled"}
	})
	m, _ := newManager(t, store, f)
	fin := finishes{}
	m.Finished = fin.add
	if _, err := m.Send(testAgent, "test it"); err != nil {
		t.Fatal(err)
	}
	<-prompts
	th := waitThread(t, m, testAgent, "the call", func(th api.ChatThread) bool {
		it := find(th, "tool", 0)
		return it.Tool != nil && it.Tool.Status == "completed"
	})
	turn := find(th, "user", 0).ID
	if done, why := m.CarryOnSilent(testAgent, turn, 15*time.Minute); done || why != "it got on meanwhile" {
		t.Fatalf("a turn that just spoke: %t, %q", done, why)
	}
	quietly(m, 16*time.Minute)
	if done, why := m.CarryOnSilent(testAgent, turn, 15*time.Minute); !done {
		t.Fatalf("not carried on: %s", why)
	}
	if p := <-prompts; !strings.Contains(p, "Every command you ran before that has returned") {
		t.Errorf("carried on with %q", p)
	}
	waitFor(t, "the end reported", func() bool { all := fin.all(); return len(all) == 1 && all[0].State == "cancelled" })
	waitThread(t, m, testAgent, "the notice", func(th api.ChatThread) bool {
		return slices.ContainsFunc(th.Items, func(it api.ChatItem) bool {
			return it.Kind == "notice" && strings.Contains(it.Text, "said nothing for 16 minutes")
		})
	})
	last := func() string { th, _ := m.Thread(testAgent); return th.Items[len(th.Items)-1].Turn }
	// That one was never answered at all: asked once more, then left.
	if done, why := m.CarryOnSilent(testAgent, last(), 15*time.Minute); !done {
		t.Fatalf("the second time: %s", why)
	}
	<-prompts
	waitFor(t, "the next turn", func() bool { p, ok := m.Progress(testAgent.Ref()); return ok && !p.Starting })
	if done, why := m.CarryOnSilent(testAgent, last(), 15*time.Minute); done || !strings.Contains(why, "2 times already") {
		t.Errorf("a third time: %t, %q", done, why)
	}
	f.cancels <- struct{}{}
}

// Nothing that runs, or that waits for somebody, is stopped.
func TestASilentTurnWithWorkRunningIsLeftAlone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, update, session, why string }{
		{"a tool call", `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"sleep","kind":"execute","status":"in_progress"}`, "", "a tool call is running"},
		{"a subagent", `{"sessionUpdate":"subagent_spawned","subagentSessionId":"s2","name":"Explore","task":"look"}`, "", "a subagent is running"},
		{"a command in the background", `{"sessionUpdate":"async_task_spawned","asyncTaskId":"b1","taskType":"shell","description":"npm test"}`, "", "in the background"},
	} {
		f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
			f.update(s, tc.update)
			<-f.cancels
			return acp.PromptResponse{StopReason: "cancelled"}
		})
		m, _ := newManager(t, openStore(t), f)
		if _, err := m.Send(testAgent, "go"); err != nil {
			t.Fatal(err)
		}
		th := waitThread(t, m, testAgent, "the turn", func(api.ChatThread) bool {
			c := m.existing(testAgent.Ref())
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.adapter != nil && (len(c.tools) > 0 || len(c.adapter.subagents) > 0 || len(c.adapter.tasks) > 0)
		})
		quietly(m, time.Hour)
		if done, why := m.CarryOnSilent(testAgent, find(th, "user", 0).ID, 15*time.Minute); done || !strings.Contains(why, tc.why) {
			t.Errorf("%s: %t, %q", tc.name, done, why)
		}
		over := m.Waits(testAgent, api.PartQuestion)
		if done, why := m.CarryOnSilent(testAgent, find(th, "user", 0).ID, 15*time.Minute); done || !strings.Contains(why, "question") {
			t.Errorf("%s, with a question: %t, %q", tc.name, done, why)
		}
		over()
		f.cancels <- struct{}{}
	}
}

// The wait for a usage limit is between turns, and has a row of its own.
func TestALimitsWaitIsTimed(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	m := &Manager{Store: store}
	c := &conversation{m: m, agent: testAgent, loaded: true, byID: map[string]*api.ChatItem{}, dirty: map[string]bool{}, unsaved: map[string]bool{}}
	c.limitedAt = time.Now().Add(-2 * time.Hour)
	c.endLimit()
	c.endLimit()
	rows := timings(t, store, state.TimingWait, 1)
	if len(rows) != 1 || rows[0].Name != api.PartLimit || rows[0].Wall.Round(time.Minute) != 2*time.Hour {
		t.Errorf("rows = %+v", rows)
	}
}

func TestStartTook(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ad := &adapter{steps: []startStep{{"getting ready", now.Add(-70 * time.Second)}, {"Installing", now.Add(-70 * time.Second)}, {"opening the session", now.Add(-9 * time.Second)}}}
	if got := ad.startTook(now); got != "1m10s: Installing 1m1s, opening the session 9s" {
		t.Errorf("startTook = %q", got)
	}
	ad.steps = ad.steps[2:]
	if got := ad.startTook(now); got != "" {
		t.Errorf("a quick start = %q", got)
	}
}

func TestTimingPartsJSON(t *testing.T) {
	t.Parallel()
	got, _ := json.Marshal(timingParts(map[string]time.Duration{api.PartOther: 9 * time.Minute, api.PartSilent: time.Minute, api.PartPermission: time.Hour, api.PartEnding: time.Second}, time.Minute))
	if want := `[{"part":"permission","ms":3600000},{"part":"silent","ms":60000},{"part":"other","ms":540000}]`; string(got) != want {
		t.Errorf("parts = %s", got)
	}
}

// suspended is at as a clock reads it that far on, after the machine was
// suspended for d: the wall clock moved, and the monotonic one a time.Now
// carries didn't. Nothing in package time makes such a time.
func suspended(at time.Time, d time.Duration) time.Time {
	// time.Time's first word is the wall clock: 33 bits of seconds over 30 of
	// nanoseconds, below the bit that says it has a monotonic reading.
	*(*uint64)(unsafe.Pointer(&at)) += uint64(d/time.Second) << 30
	return at
}

// A night the machine is suspended in is the turn's, as time asleep, though
// the monotonic clock never saw it: whether the watch looks as it wakes, or
// the turn ends before it does.
func TestASuspendedMachineIsAsleep(t *testing.T) {
	t.Parallel()
	const night = 8 * time.Hour
	for _, looks := range []bool{true, false} {
		store := openStore(t)
		m := &Manager{Store: store}
		k := newClocked()
		k.c.m, k.c.loaded = m, true
		m.convs = map[string]*conversation{testAgent.Ref(): k.c}
		before := k.at(1)
		if m.Looked(before) != 0 {
			t.Fatal("asleep at the first look")
		}
		woke := suspended(k.at(1.5), night)
		if got := woke.Sub(before); got != 30*time.Second {
			t.Fatalf("the monotonic clock saw %v: this test tests nothing", got)
		}
		if looks {
			if got := m.Looked(woke); got != night+30*time.Second {
				t.Errorf("asleep for %v", got)
			}
			if silent := woke.Sub(k.c.turn.progressAt); silent != 0 {
				t.Errorf("silent for %v as it woke", silent)
			}
		}
		k.c.turn.streamed(woke)
		k.c.timeTurn(k.c.turn, "completed", woke)
		row := timings(t, store, state.TimingTurn, 1)[0]
		if row.Wall != night+90*time.Second || row.Parts[api.PartAsleep] != night+30*time.Second || row.Model != time.Minute {
			t.Errorf("the watch looks %t: wall %v, asleep %v, model %v", looks, row.Wall, row.Parts[api.PartAsleep], row.Model)
		}
	}
	if now := time.Now(); slept(now, now.Add(2*time.Minute)) || !slept(now, suspended(now, 3*time.Minute)) {
		t.Error("slept takes a slow look for a sleep, or misses one")
	}
}

// A turn an earlier daemon began is never stopped nor sent again: what it did
// and left running then isn't known.
func TestAnAdoptedTurnIsNeverCarriedOn(t *testing.T) {
	t.Parallel()
	m := &Manager{}
	k := newClocked()
	k.c.m = m
	m.convs = map[string]*conversation{testAgent.Ref(): k.c}
	k.c.adapter = &adapter{ready: true}
	k.c.turn.adopted, k.c.turn.text, k.c.turn.askedAt = true, "deploy it", time.Time{}
	quietly(m, time.Hour)
	if done, why := m.CarryOnSilent(testAgent, "t1", 15*time.Minute); done || !strings.Contains(why, "before AgentBox restarted") || k.c.turn.cancelled {
		t.Errorf("carried on %t, %q", done, why)
	}
	if p, _ := m.Progress(testAgent.Ref()); p.Beside == "" {
		t.Error("its silence is put down to the model")
	}
}

// Only waits are listed as waits: a long build, a long answer and a slow start
// are the turn's work, and would crowd out what it stood still for.
func TestLongWorkIsNoWait(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	k := newClocked()
	k.c.m = &Manager{Store: store}
	tr := k.c.turn
	tr.promptAt = k.at(2) // two minutes starting
	tr.asked(k.at(2))
	k.says(5) // three of the model
	k.tool(5, "build", "Bash", "in_progress")
	k.tool(65, "build", "Bash", "completed") // an hour's build
	k.says(66)
	k.tool(66, "c", "Bash", "pending")
	tr.waits()
	tr.perms = append(tr.perms, k.span(66, 70))
	k.tool(70, "c", "Bash", "completed")
	k.c.timeTurn(tr, "completed", k.at(90)) // and never answered again
	row := timings(t, store, state.TimingTurn, 1)[0]
	if row.Start != 2*time.Minute || row.Model != 4*time.Minute || row.Tools != time.Hour {
		t.Fatalf("starting %v, model %v, tools %v: this test tests nothing", row.Start, row.Model, row.Tools)
	}
	got := map[string]time.Duration{}
	for _, r := range timings(t, store, state.TimingWait, 2) {
		got[r.Name] = r.Wall
	}
	if len(got) != 2 || got[api.PartPermission] != 4*time.Minute || got[api.PartSilent] != 20*time.Minute {
		t.Errorf("waits = %v, want the permission's 4m and the silent model's 20m alone", got)
	}
}
