package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// scheduleTool is a lead's AI tool whose turns are do's: what it calls with
// the lead's own client, and the text it ends with.
type scheduleTool struct {
	mu   sync.Mutex
	conn *acp.Conn
	do   func(prompt string) (say string, err *acp.Error)
}

func (f *scheduleTool) launch(context.Context, state.Agent, func(string)) (*chat.Process, error) {
	toTool, fromChat := io.Pipe()
	toChat, fromTool := io.Pipe()
	exited := make(chan struct{})
	var once sync.Once
	conn := acp.NewConn(toTool, fromTool, f)
	f.mu.Lock()
	f.conn = conn
	f.mu.Unlock()
	return &chat.Process{
		Stdin: fromChat, Stdout: toChat,
		Stop:   func() { once.Do(func() { _ = fromTool.Close(); _ = toTool.Close(); close(exited) }) },
		Wait:   func() error { <-exited; return nil },
		Stderr: func() string { return "" },
	}, nil
}

func (f *scheduleTool) Notify(string, json.RawMessage) {}

func (f *scheduleTool) Request(method string, params json.RawMessage, reply func(any, error)) {
	switch method {
	case acp.MethodInitialize:
		reply(map[string]any{"protocolVersion": 1}, nil)
	case acp.MethodSessionNew:
		reply(map[string]any{"sessionId": "s1"}, nil)
	case acp.MethodSessionPrompt:
		go func() {
			say, fail := f.do(string(params))
			if fail != nil {
				reply(nil, fail)
				return
			}
			if say != "" {
				f.mu.Lock()
				conn := f.conn
				f.mu.Unlock()
				text, _ := json.Marshal(say)
				_ = conn.Notify(acp.MethodSessionUpdate, map[string]any{"sessionId": "s1", "update": json.RawMessage(
					`{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":` + string(text) + `}}`)})
			}
			reply(map[string]any{"stopReason": "end_turn"}, nil)
		}()
	default:
		reply(map[string]any{}, nil)
	}
}

// waitRun waits for a schedule's newest run to be over.
func waitRun(t *testing.T, c *api.Client, id string) api.ScheduleRun {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		runs, err := c.ScheduleRuns(context.Background(), "web", id)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) > 0 && runs[0].Outcome != "" && runs[0].Outcome != "running" {
			return runs[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never ended: %+v", runs)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A run that may end without a word, from the schedule to its history: only a
// lead that says there was nothing to report leaves the chat alone.
func TestScheduleQuietIfNothing(t *testing.T) {
	t.Parallel()
	d, lead := oneProject(t)
	ctx := context.Background()
	tool := &scheduleTool{}
	d.srv.chat.Launch = tool.launch
	on := true
	sc, err := lead.LeadAddSchedule(ctx, api.ScheduleRequest{Task: str("Watch CI."), Every: str("1h"), QuietIfNothing: &on})
	if err != nil || !sc.QuietIfNothing {
		t.Fatalf("schedule = %+v, %v", sc, err)
	}
	run := func(do func(prompt string) (string, *acp.Error)) (api.ScheduleRun, []api.ChatItem) {
		t.Helper()
		tool.do = do
		first, err := d.client.RunSchedule(ctx, "web", sc.ID)
		if err != nil || first.Outcome != "running" || first.ChatItem != "" {
			t.Fatalf("Run now = %+v, %v", first, err)
		}
		ran := waitRun(t, d.client, sc.ID)
		if ran.ID != first.ID {
			t.Fatalf("the newest run is %+v, not %s", ran, first.ID)
		}
		return ran, scheduleChips(t, d, "web")
	}

	ran, chips := run(func(prompt string) (string, *acp.Error) {
		if !strings.Contains(prompt, chat.NothingToReportAction) {
			t.Errorf("the lead isn't told how to end it quietly: %s", prompt)
		}
		if err := lead.LeadNothingToReport(ctx); err != nil {
			t.Error(err)
		}
		return "Nothing to report.", nil
	})
	if ran.Outcome != "nothing" || ran.Error != "" || ran.ChatItem != "" || len(chips) != 0 {
		t.Errorf("a quiet run = %+v, chips %+v", ran, chips)
	}
	if line, ok, _ := d.srv.store.LastChatLine(ctx, "web", state.LeadName); ok {
		t.Errorf("the chat's last line is a quiet run's: %s", line.Data)
	}
	if err := lead.LeadNothingToReport(ctx); err == nil {
		t.Error("nothing to report was taken with no run going")
	}

	ran, chips = run(func(string) (string, *acp.Error) { return "CI is red on main.", nil })
	if ran.Outcome != "sent" || len(chips) != 1 || ran.ChatItem != chips[0].ID {
		t.Errorf("a run that reports = %+v, chips %+v", ran, chips)
	}

	ran, chips = run(func(string) (string, *acp.Error) {
		return "", &acp.Error{Code: acp.CodeInternalError, Message: "the API said no"}
	})
	if ran.Outcome != "failed" || !strings.Contains(ran.Error, "the API said no") || len(chips) != 2 || ran.ChatItem != chips[1].ID {
		t.Errorf("a run that fails = %+v, chips %+v", ran, chips)
	}

	// It can't be created here (no such agent to tell), but the lead reached
	// for one: the run shows, and can't be taken back.
	ran, chips = run(func(string) (string, *acp.Error) {
		_, _ = lead.TellAgent(ctx, "agent-99", "look at this")
		if err := lead.LeadNothingToReport(ctx); err == nil {
			t.Error("a run that told an agent was taken as quiet")
		}
		return "I asked agent-99.", nil
	})
	if ran.Outcome != "sent" || len(chips) != 3 {
		t.Errorf("a run that tells an agent = %+v, %d chips", ran, len(chips))
	}

	// Off again, a run is what it always was.
	off := false
	if _, err := d.client.UpdateSchedule(ctx, "web", sc.ID, api.ScheduleRequest{QuietIfNothing: &off}); err != nil {
		t.Fatal(err)
	}
	tool.do = func(prompt string) (string, *acp.Error) {
		if strings.Contains(prompt[strings.LastIndex(prompt, "Do it now"):], chat.NothingToReportAction) {
			t.Error("the lead is told of ending quietly with the option off")
		}
		return "Nothing to report.", nil
	}
	if ran, err := d.client.RunSchedule(ctx, "web", sc.ID); err != nil || ran.Outcome != "sent" || ran.ChatItem == "" {
		t.Errorf("with it off, Run now = %+v, %v", ran, err)
	}
}

// Only a run that goes to the lead can end without a word.
func TestQuietIfNothingIsTheLeads(t *testing.T) {
	t.Parallel()
	d, _ := oneProject(t)
	ctx := context.Background()
	on := true
	if _, err := d.client.AddSchedule(ctx, "web", api.ScheduleRequest{Task: str("x"), Every: str("1h"), Target: str("agent"), QuietIfNothing: &on}); err == nil {
		t.Error("a schedule that creates an agent was made quiet")
	}
	sc, err := d.client.AddSchedule(ctx, "web", api.ScheduleRequest{Task: str("x"), Every: str("1h"), QuietIfNothing: &on})
	if err != nil {
		t.Fatal(err)
	}
	if sc, err = d.client.UpdateSchedule(ctx, "web", sc.ID, api.ScheduleRequest{Target: str("agent")}); err != nil || sc.QuietIfNothing {
		t.Errorf("moved to an agent: %+v, %v", sc, err)
	}
}

// A run that still waited for its turn when the daemon stopped was only in
// its memory: the next one shows it as lost, once.
func TestQuietRunLostToARestart(t *testing.T) {
	t.Parallel()
	d, _ := oneProject(t)
	ctx := context.Background()
	on := true
	sc, err := d.client.AddSchedule(ctx, "web", api.ScheduleRequest{Task: str("Watch CI."), Every: str("1h"), QuietIfNothing: &on})
	if err != nil {
		t.Fatal(err)
	}
	run := state.ScheduleRun{ID: "lost", Schedule: sc.ID, Project: "web", Trigger: state.ScheduleTriggerTime, RanAt: time.Now(), Outcome: state.ScheduleRunRunning}
	if err := d.srv.store.ClaimScheduleRun(ctx, run, time.Time{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	d.srv.settleScheduleRuns(ctx)
	d.srv.settleScheduleRuns(ctx)
	ran := waitRun(t, d.client, sc.ID)
	chips := scheduleChips(t, d, "web")
	if ran.Outcome != "failed" || ran.Error == "" || len(chips) != 1 || ran.ChatItem != chips[0].ID {
		t.Errorf("run = %+v, chips %+v", ran, chips)
	}
}

// The apps say that a session finished when it goes from working to idle, in
// what the daemon publishes. A quiet run never does; one that turns out to
// have something to show does, once, however quick it was.
func TestQuietRunsNotifyNobody(t *testing.T) {
	t.Parallel()
	d, lead := oneProject(t)
	ctx := context.Background()
	tool := &scheduleTool{}
	d.srv.chat.Launch = tool.launch
	on := true
	sc, err := d.client.AddSchedule(ctx, "web", api.ScheduleRequest{Task: str("Watch CI."), Every: str("1h"), QuietIfNothing: &on})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := d.srv.events.subscribe()
	defer stop()
	last := ""
	// finished reads what is published until it has been silent for longer
	// than the daemon gathers a change for, and counts what an app would say.
	finished := func() (n int, seen []string) {
		quiet := time.NewTimer(4 * sessionStatusDelay)
		defer quiet.Stop()
		for {
			select {
			case ev := <-events:
				if ev.Type != api.EventLeadSessionStatus {
					continue
				}
				var change api.LeadSessionStatusChange
				if err := json.Unmarshal(ev.Data, &change); err != nil {
					t.Fatal(err)
				}
				now := change.Sessions[0].Status
				if last == api.SessionWorking && now == api.SessionIdle {
					n++
				}
				last = now
				seen = append(seen, now)
				quiet.Reset(4 * sessionStatusDelay)
			case <-quiet.C:
				return n, seen
			}
		}
	}
	finished()
	for _, tc := range []struct {
		name string
		want int
		do   func(string) (string, *acp.Error)
	}{
		{"quiet", 0, func(string) (string, *acp.Error) {
			time.Sleep(2 * sessionStatusDelay) // long enough to be seen at work
			return "Nothing to report.", nothingFrom(t, lead)
		}},
		{"a report", 1, func(string) (string, *acp.Error) {
			time.Sleep(2 * sessionStatusDelay)
			return "CI is red.", nil
		}},
		{"a quick report", 1, func(string) (string, *acp.Error) { return "CI is red.", nil }},
		{"a failure", 1, func(string) (string, *acp.Error) {
			return "", &acp.Error{Code: acp.CodeInternalError, Message: "the API said no"}
		}},
		{"an agent told, and at work a while", 1, func(string) (string, *acp.Error) {
			_, _ = lead.TellAgent(ctx, "agent-99", "look")
			time.Sleep(2 * sessionStatusDelay)
			return "Told it.", nil
		}},
		{"quiet again", 0, func(string) (string, *acp.Error) { return "", nothingFrom(t, lead) }},
	} {
		tool.do = tc.do
		if _, err := d.client.RunSchedule(ctx, "web", sc.ID); err != nil {
			t.Fatal(err)
		}
		waitRun(t, d.client, sc.ID)
		if n, seen := finished(); n != tc.want {
			t.Errorf("%s: an app says %d times that it finished, want %d, from %q", tc.name, n, tc.want, seen)
		}
	}
}

func nothingFrom(t *testing.T, lead *api.Client) *acp.Error {
	if err := lead.LeadNothingToReport(context.Background()); err != nil {
		t.Error(err)
	}
	return nil
}

// A quiet run is no activity either: the project keeps its place among the
// most recent, the session goes on towards settling, and nothing is synced to
// another computer. A run that reports is.
func TestAQuietRunIsNoActivity(t *testing.T) {
	t.Parallel()
	h := newHeldRuns(t)
	ctx := context.Background()
	if _, err := h.d.srv.chat.ShowProjectMessage(state.Agent{Project: "web", Name: state.LeadName, Role: state.RoleLead, AI: "claude"}, "We moved the API.", api.ChatProjectMessage{Project: "docs"}); err != nil {
		t.Fatal(err)
	}
	activity := func() string {
		t.Helper()
		projects, err := h.d.client.ProjectActivity(ctx)
		if err != nil || len(projects) != 1 {
			t.Fatalf("ProjectsActivity() = %+v, %v", projects, err)
		}
		sessions, err := h.d.client.LeadSessions(ctx, "web")
		if err != nil || len(sessions) != 1 {
			t.Fatalf("LeadSessions() = %+v, %v", sessions, err)
		}
		synced, err := h.d.srv.syncItems(ctx, "web", state.LeadName)
		if err != nil {
			t.Fatal(err)
		}
		fp, err := h.d.srv.store.ChatFingerprint(ctx, "web", state.LeadName)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(projects[0].LastActivity, sessions[0].ActiveAt, len(synced), fp)
	}
	before := activity()
	if ran := h.during(t, func() {
		if got := activity(); got != before {
			t.Errorf("during a quiet run, activity went from %s to %s", before, got)
		}
	}); ran.Outcome != state.ScheduleRunNothing {
		t.Fatalf("the run went %+v", ran)
	}
	if got := activity(); got != before {
		t.Errorf("after a quiet run, activity went from %s to %s", before, got)
	}
	if ran := h.during(t, func() { h.d.srv.chat.ShowRun(h.ref) }); ran.Outcome != state.ScheduleRunSent {
		t.Fatalf("the run went %+v", ran)
	}
	if got := activity(); got == before {
		t.Errorf("after a run that shows, activity is still %s", got)
	}
}
