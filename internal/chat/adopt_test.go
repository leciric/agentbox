package chat

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/meter"
	"agentbox/internal/state"
)

// podSim stands in for a pool agent's runner and its detached adapter
// (runner/detach.go): the fake tool's connection stays up while daemons come
// and go, everything it writes is kept, and a daemon attaches from an
// offset, as pool.Detached does.
type podSim struct {
	f      *fakeTool
	toTool *io.PipeWriter

	mu      sync.Mutex
	out     []byte
	changed chan struct{}
}

func newPodSim(f *fakeTool) *podSim {
	toolIn, toTool := io.Pipe()
	fromTool, toolOut := io.Pipe()
	p := &podSim{f: f, toTool: toTool, changed: make(chan struct{})}
	f.mu.Lock()
	f.conn = acp.NewConn(toolIn, toolOut, f)
	f.stop = func() { _ = toolOut.Close() }
	f.mu.Unlock()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := fromTool.Read(buf)
			p.mu.Lock()
			p.out = append(p.out, buf[:n]...)
			close(p.changed)
			p.changed = make(chan struct{})
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return p
}

// attach is a daemon's connection to the adapter from offset from: a Process
// whose Detach leaves the tool running, and the offset it got to.
func (p *podSim) attach(from int, firstID int64, adopted bool) (*Process, func() int) {
	daemonOut, toDaemon := io.Pipe()
	fromDaemon, daemonIn := io.Pipe()
	var mu sync.Mutex
	sent := from
	gone := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(gone); _ = toDaemon.Close(); _ = fromDaemon.Close() }) }
	go func() {
		for {
			p.mu.Lock()
			more, wait := p.out[sent:], p.changed
			p.mu.Unlock()
			if len(more) > 0 {
				n, err := toDaemon.Write(more)
				mu.Lock()
				sent += n
				mu.Unlock()
				if err != nil {
					return
				}
				continue
			}
			select {
			case <-wait:
			case <-gone:
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := fromDaemon.Read(buf)
			if n > 0 {
				_, _ = p.toTool.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	proc := &Process{
		Stdin: daemonIn, Stdout: daemonOut,
		Stop:    stop,
		Wait:    func() error { <-gone; return nil },
		Stderr:  func() string { return "" },
		Detach:  stop,
		Adopted: adopted, FirstID: firstID,
	}
	return proc, func() int { mu.Lock(); defer mu.Unlock(); return sent }
}

// A pool agent's turn goes on while AgentBox is closed: the daemon closing
// lets its adapter go rather than stopping it, and leaves the turn open; the
// next one reattaches to it and takes in what it said meanwhile as it would
// have live — the rest of a tool call, its message, a question, which it
// answers — and the turn ends on the adapter's answer to the earlier
// daemon's prompt.
func TestAPoolChatCarriesOnAcrossARestart(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	away := make(chan struct{})
	answered := make(chan string, 1)
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, `{"sessionUpdate":"tool_call","toolCallId":"t0","title":"watch CI","kind":"execute","status":"in_progress"}`)
		f.update(s, `{"sessionUpdate":"async_task_spawned","asyncTaskId":"b1","name":"Bash","taskType":"local_bash","toolCallId":"t0"}`)
		f.update(s, `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"go test ./...","kind":"execute","status":"in_progress"}`)
		<-away
		f.update(s, `{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed"}`)
		f.update(s, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Tests pass."}}`)
		answered <- f.ask(s, `{"toolCallId":"t2","title":"git push","kind":"execute","status":"pending"}`)
		f.update(s, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" Pushed."}}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	pod := newPodSim(f)
	var offset func() int
	m1 := &Manager{Store: store, Publish: (&recorded{}).publish, Version: "test"}
	m1.Launch = func(context.Context, state.Agent, func(string)) (*Process, error) {
		// The adapter starts as a pool agent's does, detached: its session
		// is set up by this daemon.
		proc, off := pod.attach(0, 1000, false)
		offset = off
		return proc, nil
	}
	t.Cleanup(m1.Wait)
	if _, err := m1.Send(testAgent, "run the tests and push"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m1, testAgent, "the tool call", func(th api.ChatThread) bool {
		for _, it := range th.Items {
			if it.Tool != nil && it.Tool.CallID == "t1" && it.Tool.Status == "in_progress" {
				return true
			}
		}
		return false
	})
	m1.Close()
	m1.Wait()

	// AgentBox is closed: the turn goes on, and asks a question.
	close(away)
	waitUntil(t, "the question while away", func() bool {
		pod.mu.Lock()
		defer pod.mu.Unlock()
		return strings.Contains(string(pod.out), "git push")
	})

	// The next daemon expects it, and anything reading the chat meanwhile
	// sees the turn running still, not failed.
	m2, _ := newManager(t, store, newFakeTool(answerHello))
	m2.ExpectAdoption(testAgent.Ref())
	th, err := m2.Thread(testAgent)
	if err != nil {
		t.Fatal(err)
	}
	if u := find(th, "user", 0); u.Result != nil {
		t.Fatalf("waiting to reattach, the turn reads %+v", u.Result)
	}
	if _, err := m2.Send(testAgent, "hello?"); err == nil {
		t.Fatal("a message went while the chat was being reattached")
	}
	var metered struct {
		sync.Mutex
		events []meter.Event
	}
	m2.Activity = func(_ state.Agent, e meter.Event) {
		metered.Lock()
		defer metered.Unlock()
		metered.events = append(metered.events, e)
	}
	proc, _ := pod.attach(offset(), 2000, true)
	running, err := m2.Adopt(testAgent, proc)
	if err != nil || !running {
		t.Fatalf("Adopt = %t, %v", running, err)
	}
	th = waitThread(t, m2, testAgent, "the question", func(th api.ChatThread) bool {
		for _, it := range th.Items {
			if it.Permission != nil && it.Permission.Outcome == "" {
				return true
			}
		}
		return false
	})
	var question api.ChatItem
	for _, it := range th.Items {
		if it.Permission != nil {
			question = it
		}
	}
	if _, err := m2.Answer(testAgent, question.ID, "allow-once"); err != nil {
		t.Fatal(err)
	}
	if got := <-answered; got != "allow-once" {
		t.Fatalf("the tool heard %q", got)
	}
	th = waitThread(t, m2, testAgent, "the turn's end", turnsEnded(1))
	if u := find(th, "user", 0); u.Result.State != "completed" {
		t.Fatalf("the turn ended %+v", u.Result)
	}
	// The call left running is tool time from the adoption, before anything
	// more is heard of it; the one in the background isn't.
	metered.Lock()
	events := slices.Clone(metered.events)
	metered.Unlock()
	if len(events) < 2 || events[0].Kind != meter.TurnBegin || events[1].Kind != meter.ToolBegin || events[1].ID != "t1" {
		t.Fatalf("on adopting, the meter was told %+v", events)
	}
	begun := 0
	for _, e := range events {
		if e.ID == "t1" && e.Kind == meter.ToolBegin {
			begun++
		}
		if e.ID == "t0" {
			t.Errorf("the meter was told of the call in the background: %+v", e)
		}
		if e.ID == "t1" && e.Kind == meter.ToolEnd && !e.From.IsZero() {
			t.Errorf("the call's row would start at %v, after the adoption", e.From)
		}
	}
	// Once on adopting, and again by the clock of its first update, which the
	// meter ignores.
	if begun != 2 {
		t.Errorf("the meter was told %d times that the running call began: %+v", begun, events)
	}
	// Each daemon times what it saw of it, and the time between is neither's
	// "starting": 4,354 s of one such turn's 4,360 were.
	turns := timings(t, store, state.TimingTurn, 2)
	slices.SortFunc(turns, func(a, b state.TimingRow) int { return a.At.Compare(b.At) })
	if a, b := turns[0], turns[1]; a.Status != state.TimingDetached || b.Status != "completed" || a.Turn != b.Turn || b.Start != 0 ||
		b.Parts[api.PartAway] <= 0 || b.At.Sub(a.At.Add(a.Wall)).Abs() > 5*time.Millisecond {
		t.Errorf("the turn across a restart is timed as %+v", turns)
	}
	text := ""
	tools := 0
	for _, it := range th.Items {
		if it.Kind == "assistant" {
			text += it.Text
		}
		if it.Tool != nil && it.Tool.CallID == "t1" {
			tools++
			if it.Tool.Status != "completed" {
				t.Errorf("the tool call that finished while away is %s", it.Tool.Status)
			}
		}
		if it.Kind == "error" {
			t.Errorf("an error: %s", it.Text)
		}
	}
	if !strings.Contains(text, "Tests pass.") || !strings.Contains(text, "Pushed.") {
		t.Errorf("what it said: %q", text)
	}
	if tools != 1 {
		t.Errorf("%d cards for the tool call", tools)
	}
	if n := find(th, "notice", 0); !strings.Contains(n.Text, "reconnected") {
		t.Errorf("no notice of the reconnection: %q", n.Text)
	}
	// Live again: the next message is a turn of this daemon's own.
	f.setTurn(answerHello)
	if _, err := m2.Send(testAgent, "thanks"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m2, testAgent, "the next turn", turnsEnded(2))
	if n := len(f.called(acp.MethodInitialize)); n != 1 {
		t.Errorf("the adapter was initialized %d times", n)
	}
}

// A reattach that can't be — its runner, or the adapter, gone — settles the
// conversation as any restart does.
func TestAGivenUpAdoptionSettles(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	hold := make(chan struct{})
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		<-hold
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	defer close(hold)
	pod := newPodSim(f)
	m1 := &Manager{Store: store, Publish: (&recorded{}).publish, Version: "test"}
	m1.Launch = func(context.Context, state.Agent, func(string)) (*Process, error) {
		proc, _ := pod.attach(0, 1000, false)
		return proc, nil
	}
	if _, err := m1.Send(testAgent, "work"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m1, testAgent, "the turn", func(th api.ChatThread) bool { return th.Session.State == api.ChatRunning })
	m1.Close()
	m1.Wait()

	m2, _ := newManager(t, store, newFakeTool(answerHello))
	m2.ExpectAdoption(testAgent.Ref())
	m2.GiveUpAdoption(testAgent)
	th := waitThread(t, m2, testAgent, "the settled turn", turnsEnded(1))
	if u := find(th, "user", 0); u.Result.State != "failed" {
		t.Fatalf("the turn ended %+v", u.Result)
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
