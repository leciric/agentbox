package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

const nothingCall = `{"sessionUpdate":"tool_call","toolCallId":"n1","title":"mcp__agentbox__schedules","kind":"other","status":"completed","rawInput":{"action":"nothing_to_report"}}`

// runManager is a manager whose ended runs come on ends, with the quiet lead
// setting on or off.
func runManager(t *testing.T, store *state.Store, f *fakeTool, quiet bool) (*Manager, *recorded, chan RunEnd) {
	t.Helper()
	m, rec := newManager(t, store, f)
	m.QuietLead = func(state.Agent) bool { return quiet }
	ends := make(chan RunEnd, 8)
	m.RunEnded = func(_ state.Agent, end RunEnd) { ends <- end }
	return m, rec, ends
}

func startRun(t *testing.T, m *Manager, id string) {
	t.Helper()
	run := api.ChatScheduledRun{Schedule: "s1", Run: id, Title: "Watch CI", Trigger: "schedule", Target: "lead"}
	err := m.Notice(quietTestLead, "Scheduled task: watch CI.", NoticeOptions{Act: true, Hidden: true, Run: &RunNotice{Task: "Watch CI.", Run: run}})
	if err != nil {
		t.Fatal(err)
	}
}

func waitEnd(t *testing.T, ends chan RunEnd) RunEnd {
	t.Helper()
	select {
	case end := <-ends:
		return end
	case <-time.After(5 * time.Second):
		t.Fatal("the run's end was never told")
		return RunEnd{}
	}
}

// waitHeld waits for the conversation to have a held text no client is told of.
func waitHeld(t *testing.T, m *Manager, text string) {
	t.Helper()
	c := m.existing(quietTestLead.Ref())
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		c.mu.Lock()
		has := slices.ContainsFunc(c.items, func(it *api.ChatItem) bool { return it.Held && it.Text == text })
		c.mu.Unlock()
		if has {
			return
		}
	}
	t.Errorf("%q never came held", text)
}

func turnOver(t *testing.T, m *Manager) api.ChatThread {
	t.Helper()
	return waitThread(t, m, quietTestLead, "the turn to end", func(th api.ChatThread) bool { return th.Session.TurnStartedAt == nil })
}

// shows is what of a thread a client draws, a line each.
func shows(items []api.ChatItem) []string {
	out := []string{}
	for _, it := range items {
		if it.Hidden {
			continue
		}
		switch {
		case it.ScheduledRun != nil:
			out = append(out, "chip")
		case it.Text != "":
			out = append(out, it.Kind+": "+it.Text)
		default:
			out = append(out, it.Kind)
		}
	}
	return out
}

// client replays what the chat published as an app does, reading the thread
// again where a number is missing, and fails on anything held.
func client(t *testing.T, m *Manager, rec *recorded) []api.ChatItem {
	t.Helper()
	var items []api.ChatItem
	var seq int64
	for _, ev := range rec.all() {
		if ev.Seq <= seq {
			continue
		}
		if ev.Item != nil && ev.Item.Held {
			t.Errorf("a held %s was sent: %q", ev.Item.Kind, ev.Item.Text)
		}
		if seq != 0 && ev.Seq != seq+1 {
			th, err := m.Thread(quietTestLead)
			if err != nil {
				t.Fatal(err)
			}
			items, seq = th.Items, th.Seq
			continue
		}
		seq = ev.Seq
		if ev.Item != nil {
			if i := slices.IndexFunc(items, func(it api.ChatItem) bool { return it.ID == ev.Item.ID }); i >= 0 {
				items[i] = *ev.Item
			} else {
				items = append(items, *ev.Item)
			}
		}
		if ev.Append != nil && !slices.ContainsFunc(items, func(it api.ChatItem) bool { return it.ID == ev.Append.ID }) {
			t.Errorf("text was sent for an item that wasn't: %q", ev.Append.Text)
		}
	}
	return items
}

// sameForEveryReader checks that each way there is to read the chat (the
// phone's, a page around an item, a copy for another session) gives what want
// says a client draws, and nothing held.
func sameForEveryReader(t *testing.T, m *Manager, want []string) {
	t.Helper()
	a := quietTestLead
	th, err := m.Thread(a)
	if err != nil || len(th.Items) == 0 {
		t.Fatalf("Thread() = %d items, %v", len(th.Items), err)
	}
	first, last := th.Items[0].ID, th.Items[len(th.Items)-1].ID
	pages := map[string]func() (api.ChatThread, error){
		"Thread":     func() (api.ChatThread, error) { return m.Thread(a) },
		"Page":       func() (api.ChatThread, error) { return m.Page(a, "", 50) },
		"Reread":     func() (api.ChatThread, error) { return m.Reread(a, first, 1) },
		"Around":     func() (api.ChatThread, error) { return m.Around(a, last, 50) },
		"LeanPage":   func() (api.ChatThread, error) { return m.LeanPage(a, "", 50) },
		"LeanReread": func() (api.ChatThread, error) { return m.LeanReread(a, first, 1) },
		"UpTo": func() (api.ChatThread, error) {
			items, err := m.UpTo(a, "")
			return api.ChatThread{Items: items}, err
		},
		"Through": func() (api.ChatThread, error) {
			items, err := m.Through(a, last)
			return api.ChatThread{Items: items}, err
		},
	}
	for name, read := range pages {
		page, err := read()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if i := slices.IndexFunc(page.Items, func(it api.ChatItem) bool { return it.Held }); i >= 0 {
			t.Errorf("%s has a held %s: %q", name, page.Items[i].Kind, page.Items[i].Text)
		}
		if got := shows(page.Items); !slices.Equal(got, want) {
			t.Errorf("%s shows %q, want %q", name, got, want)
		}
	}
	// After the first item, which it is read from.
	if page, err := m.PageAfter(a, first, 50); err != nil || !slices.Equal(shows(page.Items), want[1:]) {
		t.Errorf("PageAfter shows %q, %v, want %q", shows(page.Items), err, want[1:])
	}
	c := m.existing(a.Ref())
	c.mu.Lock()
	var held []string
	for _, it := range c.items {
		if it.Held {
			held = append(held, it.ID)
		}
	}
	c.mu.Unlock()
	for _, id := range held {
		if it, err := m.Item(a, id); err == nil {
			t.Errorf("Item gives a held %s", it.Kind)
		}
	}
}

// However many quiet runs came after, the phone's newest page is the
// conversation: they take no place in it.
func TestQuietRunsTakeNoPlaceInALeanPage(t *testing.T) {
	t.Parallel()
	items := []*api.ChatItem{{ID: "u1", Turn: "u1", Kind: "user", Text: "hi"}, {ID: "a1", Turn: "u1", Kind: "assistant", Text: "Hello"}}
	for i := range 3 * leanItems {
		items = append(items, &api.ChatItem{ID: fmt.Sprint("h", i), Turn: "h0", Kind: "tool", Held: true, Hidden: true})
	}
	if start, end := leanPageOf(items, "", 20); start != 0 || end != len(items) {
		t.Errorf("the newest page is items[%d:%d] of %d, want the conversation in it", start, end, len(items))
	}
	// What does show still counts, whatever is between.
	for i := range leanItems {
		items = append(items, &api.ChatItem{ID: fmt.Sprint("t", i), Turn: "u1", Kind: "tool"}, &api.ChatItem{ID: fmt.Sprint("i", i), Turn: "h0", Kind: "tool", Held: true, Hidden: true})
	}
	start, end := leanPageOf(items, "", 20)
	shown := 0
	for _, it := range items[start:end] {
		if !it.Held {
			shown++
		}
	}
	if shown != leanItems {
		t.Errorf("a page holds %d items that show, want %d", shown, leanItems)
	}
}

// The ways a run that may end without a word goes, with quiet lead on and
// off: only the lead saying there was nothing to report, and nothing speaking
// against it, leaves the chat as it was.
func TestQuietRun(t *testing.T) {
	t.Parallel()
	work := func(f *fakeTool, s string) {
		f.update(s, thoughtChunk)
		f.update(s, textChunk("m1", "Looking at CI."))
		f.update(s, listAgents)
	}
	nothing := func(t *testing.T, m *Manager, f *fakeTool, s string) {
		f.update(s, nothingCall)
		if err := m.NothingToReport(quietTestLead); err != nil {
			t.Error(err)
		}
	}
	done := acp.PromptResponse{StopReason: "end_turn"}
	const last = "assistant: Nothing to report."
	for _, tc := range []struct {
		name string
		turn func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse
		err  *acp.Error
		// quiet says it leaves nothing; else want is a line that shows, beside
		// the chip, and failed that the run is told as failed.
		quiet, failed bool
		want          string
	}{
		{name: "nothing to report", quiet: true, turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			work(f, s)
			nothing(t, m, f, s)
			// What it writes all the same is no report.
			f.update(s, textChunk("m2", "Nothing to report."))
			return done
		}},
		// The words alone are never read for it.
		{name: "the words, not the call", want: last, turn: func(_ *testing.T, _ *Manager, f *fakeTool, s string) acp.PromptResponse {
			work(f, s)
			f.update(s, textChunk("m2", "Nothing to report."))
			return done
		}},
		{name: "neither", failed: true, want: "notice: " + noReport, turn: func(_ *testing.T, _ *Manager, f *fakeTool, s string) acp.PromptResponse {
			f.update(s, listAgents)
			return done
		}},
		{name: "an error after the call", failed: true, err: &acp.Error{Code: acp.CodeInternalError, Message: "the API said no"}, turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			nothing(t, m, f, s)
			return done
		}},
		{name: "a usage limit", failed: true, err: &acp.Error{Code: acp.CodeInternalError, Message: "Internal error: You've hit your session limit · resets 3pm"}, turn: func(_ *testing.T, _ *Manager, f *fakeTool, s string) acp.PromptResponse {
			work(f, s)
			return done
		}},
		{name: "the output limit after the call", failed: true, want: "notice: " + stopNotes["max_tokens"], turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			nothing(t, m, f, s)
			return acp.PromptResponse{StopReason: "max_tokens"}
		}},
		{name: "stopped after the call", failed: true, turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			nothing(t, m, f, s)
			if _, err := m.Cancel(quietTestLead); err != nil {
				t.Error(err)
			}
			return acp.PromptResponse{StopReason: "cancelled"}
		}},
		{name: "an agent started before the call", turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			m.ShowRun(quietTestLead.Ref())
			if err := m.NothingToReport(quietTestLead); err == nil {
				t.Error("a run already in the chat was taken as quiet")
			}
			f.update(s, textChunk("m2", "Nothing to report."))
			return done
		}, want: last},
		{name: "an agent started after the call", turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			nothing(t, m, f, s)
			m.ShowRun(quietTestLead.Ref())
			f.update(s, textChunk("m2", "Nothing to report."))
			return done
		}, want: last},
		{name: "a permission", want: "permission", turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			nothing(t, m, f, s)
			answered := make(chan string)
			go func() { answered <- f.ask(s, `{"toolCallId":"t2","title":"rm -rf build","kind":"execute"}`) }()
			th := waitThread(t, m, quietTestLead, "the request", func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })
			if got := shows(th.Items); !slices.Contains(got, "chip") {
				t.Errorf("while it asks, the chat shows %q", got)
			}
			if _, err := m.Answer(quietTestLead, find(th, "permission", 0).ID, "allow-once"); err != nil {
				t.Error(err)
			}
			<-answered
			return done
		}},
		// The user is told of a stall, so the run is there to be found.
		{name: "a stall", want: last, turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			p, _ := m.Progress(quietTestLead.Ref())
			if !m.SetStalled(quietTestLead, p.Turn, &p.LastProgress) {
				t.Error("the turn wasn't marked stalled")
			}
			if att := m.Attention(quietTestLead.Ref()); att.Held || !att.Stalled {
				t.Errorf("stalled, its attention is %+v", att)
			}
			f.update(s, textChunk("m2", "Nothing to report."))
			return done
		}},
		{name: "the call asks first", quiet: true, turn: func(t *testing.T, m *Manager, f *fakeTool, s string) acp.PromptResponse {
			if got := f.ask(s, `{"toolCallId":"n1","title":"mcp__agentbox__schedules","rawInput":{"action":"nothing_to_report"}}`); got != "allow-once" {
				t.Errorf("nothing_to_report asked, and got %q", got)
			}
			nothing(t, m, f, s)
			return done
		}},
	} {
		for _, quiet := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, quiet lead %v", tc.name, quiet), func(t *testing.T) {
				t.Parallel()
				f := newFakeTool(answerHello)
				m, rec, ends := runManager(t, openStore(t), f, quiet)
				if _, err := m.Send(quietTestLead, "hello"); err != nil {
					t.Fatal(err)
				}
				before := shows(waitThread(t, m, quietTestLead, "the first turn", turnsEnded(1)).Items)
				f.mu.Lock()
				f.turnErr = tc.err
				f.mu.Unlock()
				held := make(chan struct{})
				f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
					<-held
					return tc.turn(t, m, f, s)
				})
				startRun(t, m, "r1")
				th, _ := m.Thread(quietTestLead)
				if att := m.Attention(quietTestLead.Ref()); !att.Held || att.RunsShown != 0 {
					t.Errorf("while it goes on, its attention is %+v", att)
				}
				if got := shows(th.Items); !slices.Equal(got, before) || th.Session.TurnStartedAt == nil {
					t.Errorf("while it goes on, the chat shows %q, at work since %v", got, th.Session.TurnStartedAt)
				}
				sameForEveryReader(t, m, before)
				close(held)
				end := waitEnd(t, ends)
				th = turnOver(t, m)
				got := shows(th.Items)
				if att := m.Attention(quietTestLead.Ref()); att.Held || (att.RunsShown == 0) != tc.quiet {
					t.Errorf("once over, its attention is %+v", att)
				}
				if end.Run != "r1" || end.Quiet != tc.quiet || (end.Error != "") != tc.failed || (end.ChatItem == "") != tc.quiet {
					t.Errorf("end = %+v", end)
				}
				if replayed := shows(client(t, m, rec)); !slices.Equal(replayed, got) {
					t.Errorf("a client following shows %q, one that opens the chat %q", replayed, got)
				}
				sameForEveryReader(t, m, got)
				if tc.quiet {
					if !slices.Equal(got, before) || m.LastMessage(quietTestLead) != "Hello" {
						t.Errorf("a quiet run shows: %q, last message %q", got, m.LastMessage(quietTestLead))
					}
					line, _, err := m.Store.LastChatLine(context.Background(), "hello", state.LeadName)
					if err != nil || !strings.Contains(string(line.Data), "Hello") {
						t.Errorf("the chat's last line = %s, %v", line.Data, err)
					}
					hits, _, err := m.Store.SearchChats(context.Background(), state.ChatSearch{Project: "hello", Query: "Watch CI"})
					if err != nil || len(hits) != 0 {
						t.Errorf("a search finds the quiet run: %+v, %v", hits, err)
					}
					return
				}
				if !slices.Contains(got, "chip") || got[len(before)] != "chip" || (tc.want != "" && !slices.Contains(got, tc.want)) {
					t.Errorf("the chat shows %q, want the chip and %q", got, tc.want)
				}
				if end.ChatItem != th.Items[slices.IndexFunc(th.Items, func(it api.ChatItem) bool { return it.ScheduledRun != nil })].ID {
					t.Errorf("the run's chip is %q", end.ChatItem)
				}
			})
		}
	}
}

// What a quiet lead sends the user is a report, as soon as it is sent.
func TestQuietRunThatWritesToTheUser(t *testing.T) {
	t.Parallel()
	f := newFakeTool(answerHello)
	m, _, ends := runManager(t, openStore(t), f, true)
	f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, textChunk("m1", "Looking."))
		if _, err := m.SayToUser(quietTestLead, "CI is red."); err != nil {
			t.Error(err)
		}
		th, _ := m.Thread(quietTestLead)
		if got := shows(th.Items); len(got) == 0 || got[0] != "chip" || got[len(got)-1] != "assistant: CI is red." {
			t.Errorf("once it is sent, the chat shows %q", got)
		}
		if m.NothingToReport(quietTestLead) == nil {
			t.Error("a run that reported was taken as quiet")
		}
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	startRun(t, m, "r1")
	if end := waitEnd(t, ends); end.Quiet || end.Error != "" || end.ChatItem == "" {
		t.Errorf("end = %+v", end)
	}
	wantSent(t, turnOver(t, m), []string{"CI is red."}, []string{"Looking."})
}

// A message the user sends during a run shows with its answer, and leaves the
// run itself out when it had nothing to report; an answer that never came
// doesn't.
func TestQuietRunTheUserWritesInto(t *testing.T) {
	t.Parallel()
	for _, quiet := range []bool{false, true} {
		for _, answers := range []bool{true, false} {
			t.Run(fmt.Sprintf("quiet lead %v, answered %v", quiet, answers), func(t *testing.T) {
				t.Parallel()
				begun := make(chan struct{})
				var m *Manager
				f := newSteeringTool(nil)
				f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
					f.update(s, textChunk("m1", "Looking at CI."))
					close(begun)
					f.waitSteer(t)
					waitThread(t, m, quietTestLead, "its delivery", func(th api.ChatThread) bool {
						return find(th, "aside", 0).Delivery == api.ChatAsideSent
					})
					if m.Attention(quietTestLead.Ref()).Held {
						t.Error("a lead with the user's message to answer isn't seen at work")
					}
					if answers {
						f.update(s, textChunk("m2", "It is noon."))
					}
					if err := m.NothingToReport(quietTestLead); err != nil {
						t.Error(err)
					}
					return acp.PromptResponse{StopReason: "end_turn"}
				})
				var rec *recorded
				var ends chan RunEnd
				m, rec, ends = runManager(t, openStore(t), f, quiet)
				startRun(t, m, "r1")
				<-begun
				waitHeld(t, m, "Looking at CI.")
				if _, err := m.Send(quietTestLead, "what time is it?"); err != nil {
					t.Fatal(err)
				}
				end := waitEnd(t, ends)
				got := shows(turnOver(t, m).Items)
				want := []string{"aside: what time is it?", "assistant: It is noon."}
				if !answers {
					want = []string{"chip", "assistant: Looking at CI.", "aside: what time is it?"}
				}
				if !slices.Equal(got, want) || end.Quiet != answers {
					t.Errorf("the chat shows %q, end %+v; want %q", got, end, want)
				}
				if replayed := shows(client(t, m, rec)); !slices.Equal(replayed, got) {
					t.Errorf("a client following shows %q", replayed)
				}
			})
		}
	}
}

// Each run has a turn of its own: what else waited is told first, together,
// and a quiet run doesn't take an agent's finish with it.
func TestQuietRunsAreNotMerged(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	f := newFakeTool(answerHello)
	m, _, ends := runManager(t, openStore(t), f, false)
	f.setTurn(func(f *fakeTool, s, text string) acp.PromptResponse {
		switch {
		case strings.Contains(text, "Scheduled task"):
			if strings.Contains(text, "finished") {
				t.Errorf("a run was merged: %q", text)
			}
			if err := m.NothingToReport(quietTestLead); err != nil {
				t.Error(err)
			}
		case strings.Contains(text, "finished"):
			f.update(s, textChunk("m2", "Both are done."))
		default:
			<-release
			f.update(s, textChunk("m1", "Hello"))
		}
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	if _, err := m.Send(quietTestLead, "hi"); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"agent-01 finished.", "", "agent-02 finished.", ""} {
		if text == "" {
			startRun(t, m, fmt.Sprintf("r%d", i))
		} else if err := m.Notice(quietTestLead, text, NoticeOptions{Act: true, Hidden: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, known, going, err := m.ScheduledRun(quietTestLead, "r3"); err != nil || !known || !going {
		t.Errorf("a run waiting its turn: known %v, going %v, %v", known, going, err)
	}
	close(release)
	for _, id := range []string{"r1", "r3"} {
		if end := waitEnd(t, ends); end.Run != id || !end.Quiet {
			t.Errorf("end = %+v, want %s quiet", end, id)
		}
	}
	want := []string{"user: hi", "assistant: Hello", "assistant: Both are done."}
	if got := shows(turnOver(t, m).Items); !slices.Equal(got, want) {
		t.Errorf("the chat shows %q, want %q", got, want)
	}
	// What comes between turns is seen, and doesn't bring the last run back.
	if _, err := m.ShowProjectMessage(quietTestLead, "We moved the API.", api.ChatProjectMessage{Project: "web"}); err != nil {
		t.Fatal(err)
	}
	th, _ := m.Thread(quietTestLead)
	if got := shows(th.Items); !slices.Equal(got, append(want, "notice: We moved the API.")) {
		t.Errorf("after it, the chat shows %q", got)
	}
	if n := len(f.called(acp.MethodSessionPrompt)); n != 4 {
		t.Errorf("%d prompts, want 4", n)
	}
	if err := m.NothingToReport(quietTestLead); err == nil {
		t.Error("nothing to report was taken with no run going")
	}
}

// A daemon killed during a run shows it when it is back, as failed; a run it
// ended quietly stays out of the chat.
func TestQuietRunAcrossARestart(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	first := true
	f := newFakeTool(answerHello)
	m, _, ends := runManager(t, store, f, false)
	begun := make(chan struct{})
	f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
		if first {
			first = false
			_ = m.NothingToReport(quietTestLead)
			return acp.PromptResponse{StopReason: "end_turn"}
		}
		_ = m.NothingToReport(quietTestLead)
		close(begun)
		<-release
		return acp.PromptResponse{StopReason: "cancelled"}
	})
	startRun(t, m, "r1")
	waitEnd(t, ends)
	turnOver(t, m)
	startRun(t, m, "r2")
	<-begun
	// The conversation as the store had it when the daemon died.
	rows, err := store.ChatItems(context.Background(), "hello", state.LeadName)
	if err != nil {
		t.Fatal(err)
	}
	killed := openStore(t)
	if err := killed.SaveChatItems(context.Background(), "hello", state.LeadName, rows); err != nil {
		t.Fatal(err)
	}
	next, _, nextEnds := runManager(t, killed, newFakeTool(answerHello), false)
	th, err := next.Thread(quietTestLead)
	if err != nil {
		t.Fatal(err)
	}
	if got := shows(th.Items); !slices.Equal(got, []string{"chip", "error: AgentBox stopped while this turn was running."}) {
		raw, _ := json.Marshal(th.Items)
		t.Errorf("the chat shows %q: %s", got, raw)
	}
	if end := waitEnd(t, nextEnds); end.Run != "r2" || end.Quiet || end.Error == "" {
		t.Errorf("end = %+v", end)
	}
	if end, known, going, err := next.ScheduledRun(quietTestLead, "r1"); err != nil || !known || going || !end.Quiet {
		t.Errorf("the quiet run = %+v, known %v, going %v, %v", end, known, going, err)
	}
	if _, known, _, _ := next.ScheduledRun(quietTestLead, "r9"); known {
		t.Error("a run the chat never had is known")
	}
}

// Something else that shows in a run's turn (a message still queued, an
// agent's request, a notice, a status question) doesn't let out what the lead
// does after it; and a run that then has something to show is still whole.
func TestQuietRunStaysHeldWhenOthersJoinItsTurn(t *testing.T) {
	t.Parallel()
	joins := map[string]func(m *Manager) error{
		"a queued message": func(m *Manager) error {
			_, err := m.Send(quietTestLead, "what time is it?")
			return err
		},
		"an agent's request": func(m *Manager) error {
			return m.ShowAgentPermission(quietTestLead, api.ChatAgentPermission{Agent: "agent-03", Ref: "hello/agent-03", Item: "p1", Permission: api.ChatPermission{Title: "git push"}})
		},
		"a notice": func(m *Manager) error {
			_, err := m.ShowProjectMessage(quietTestLead, "We moved the API.", api.ChatProjectMessage{Project: "web"})
			return err
		},
		"a page the user published": func(m *Manager) error {
			_, err := m.Record(quietTestLead, api.ChatTool{Name: "publish_page", Status: "completed"})
			return err
		},
	}
	for name, join := range joins {
		for _, quiet := range []bool{false, true} {
			for _, end := range []string{"nothing", "error", "permission"} {
				t.Run(fmt.Sprintf("%s, then %s, quiet lead %v", name, end, quiet), func(t *testing.T) {
					t.Parallel()
					var m *Manager
					var joined []string
					first := true
					// It takes no message into a running turn: one sent waits.
					f := newFakeTool(nil)
					if end == "error" {
						f.turnErr = &acp.Error{Code: acp.CodeInternalError, Message: "the API said no"}
					}
					f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
						if !first {
							return acp.PromptResponse{StopReason: "end_turn"}
						}
						first = false
						f.update(s, textChunk("m1", "Looking at CI."))
						waitHeld(t, m, "Looking at CI.")
						if err := join(m); err != nil {
							t.Error(err)
						}
						th, _ := m.Thread(quietTestLead)
						joined = shows(th.Items)
						f.update(s, thoughtChunk)
						f.update(s, listAgents)
						f.update(s, textChunk("m2", "Nothing to report."))
						waitHeld(t, m, "Nothing to report.")
						if th, _ := m.Thread(quietTestLead); !slices.Equal(shows(th.Items), joined) {
							t.Errorf("what the lead did next shows: %q, was %q", shows(th.Items), joined)
						}
						if err := m.NothingToReport(quietTestLead); err != nil {
							t.Error(err)
						}
						if end == "permission" {
							go f.ask(s, `{"toolCallId":"t2","title":"rm -rf build","kind":"execute"}`)
							waitThread(t, m, quietTestLead, "the request", func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })
						}
						return acp.PromptResponse{StopReason: "end_turn"}
					})
					var rec *recorded
					var ends chan RunEnd
					m, rec, ends = runManager(t, openStore(t), f, quiet)
					startRun(t, m, "r1")
					over := waitEnd(t, ends)
					// A message that waited heads a turn of its own once this one ends.
					got := shows(waitThread(t, m, quietTestLead, "every turn to end", func(th api.ChatThread) bool {
						return th.Session.TurnStartedAt == nil && !slices.Contains(kinds(th), "aside") && turnsEnded(1)(th)
					}).Items)
					if replayed := shows(client(t, m, rec)); !slices.Equal(replayed, got) {
						t.Errorf("a client following shows %q, one that opens the chat %q", replayed, got)
					}
					if len(joined) != 1 {
						t.Errorf("when it joined, the chat showed %q", joined)
					}
					if end == "nothing" {
						if !over.Quiet || len(got) != 1 {
							t.Errorf("the chat shows %q, end %+v", got, over)
						}
						return
					}
					if over.Quiet || len(got) == 0 || got[0] != "chip" || !slices.Contains(got, "assistant: Looking at CI.") || !slices.Contains(got, "assistant: Nothing to report.") {
						t.Errorf("the chat shows %q, end %+v; want the whole run", got, over)
					}
				})
			}
		}
	}
}

// What a run does that never reaches the daemon shows it too: a file edited, an
// MCP server AgentBox knows nothing of, and work left running as it ends, all
// of which the lead said nothing about.
func TestQuietRunThatChangedOrLeftSomethingShows(t *testing.T) {
	t.Parallel()
	const (
		subagent    = `{"sessionUpdate":"subagent_spawned","subagentSessionId":"bg-1","name":"general-purpose","task":"run the suite"}`
		subagentEnd = `{"sessionUpdate":"subagent_state_update","subagentSessionId":"bg-1","state":"completed"}`
		task        = `{"sessionUpdate":"async_task_spawned","asyncTaskId":"b1","taskType":"shell","state":"running","description":"Watch the deploy"}`
		taskEnd     = `{"sessionUpdate":"async_task_state_update","asyncTaskId":"b1","taskType":"shell","state":"completed"}`
	)
	call := func(title, kind, status string) string {
		return fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"c1","title":%q,"kind":%q,"status":%q}`, title, kind, status)
	}
	for _, tc := range []struct {
		name    string
		updates []string
		in      string // the session they are in, the lead's own by default
		// refused says nothing_to_report is refused, rather than overruled as
		// the turn ends.
		shows, refused bool
	}{
		{name: "a file read", updates: []string{call("Read main.go", "read", "completed")}},
		{name: "a command run", updates: []string{call("gh run list", "execute", "completed")}},
		{name: "a file edited", updates: []string{call("Edit main.go", "edit", "completed")}, shows: true, refused: true},
		{name: "a file deleted", updates: []string{call("Delete main.go", "delete", "completed")}, shows: true, refused: true},
		{name: "AgentBox's own tool", updates: []string{call("mcp__agentbox__list_agents", "other", "completed")}},
		{name: "a connector's", updates: []string{call("mcp__tracker__find", "other", "completed")}},
		{name: "a connector's, as Codex says it", updates: []string{call("Tool: tracker/find", "other", "completed")}},
		{name: "a server's of its own", updates: []string{call("mcp__tracker2__create", "other", "completed")}, shows: true, refused: true},
		{name: "one, as Gemini says it", updates: []string{call("create (deploys MCP Server)", "other", "completed")}, shows: true, refused: true},
		{name: "a subagent that ended", updates: []string{subagent, subagentEnd}},
		{name: "a subagent left running", updates: []string{subagent}, shows: true, refused: true},
		{name: "a background command that ended", updates: []string{task, taskEnd}},
		{name: "a background command left running", updates: []string{task}, shows: true, refused: true},
		{name: "a command left running, as Codex does", updates: []string{call("npm run dev", "execute", "in_progress")}, shows: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var m *Manager
			f := newFakeTool(nil)
			f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
				for _, u := range tc.updates {
					f.update(s, u)
				}
				f.update(s, textChunk("m1", "Nothing to report."))
				waitThreadOrHeld(t, m, "Nothing to report.")
				if err := m.NothingToReport(quietTestLead); (err != nil) != tc.refused {
					t.Errorf("nothing to report: %v, want it refused: %v", err, tc.refused)
				}
				return acp.PromptResponse{StopReason: "end_turn"}
			})
			m, rec, ends := runManager(t, openStore(t), f, false)
			m.OwnMCP = func(state.Agent) []string { return []string{"agentbox", "tracker"} }
			startRun(t, m, "r1")
			end := waitEnd(t, ends)
			got := shows(turnOver(t, m).Items)
			if end.Quiet == tc.shows || end.Error != "" {
				t.Errorf("end = %+v, want it shown: %v", end, tc.shows)
			}
			if tc.shows && (len(got) == 0 || got[0] != "chip" || !slices.Contains(got, "assistant: Nothing to report.")) || !tc.shows && len(got) != 0 {
				t.Errorf("the chat shows %q, want the run: %v", got, tc.shows)
			}
			if replayed := shows(client(t, m, rec)); !slices.Equal(replayed, got) {
				t.Errorf("a client following shows %q, one that opens the chat %q", replayed, got)
			}
		})
	}
}

// What a subagent changes is the run's doing as well.
func TestQuietRunsSubagentThatEditsShowsIt(t *testing.T) {
	t.Parallel()
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, `{"sessionUpdate":"subagent_spawned","subagentSessionId":"bg-1","name":"general-purpose","task":"fix it"}`)
		f.update("bg-1", `{"sessionUpdate":"tool_call","toolCallId":"e1","title":"Edit main.go","kind":"edit","status":"completed"}`)
		f.update(s, `{"sessionUpdate":"subagent_state_update","subagentSessionId":"bg-1","state":"completed"}`)
		f.update(s, textChunk("m1", "Nothing to report."))
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _, ends := runManager(t, openStore(t), f, false)
	startRun(t, m, "r1")
	if end := waitEnd(t, ends); end.Quiet || end.ChatItem == "" {
		t.Errorf("end = %+v, want it shown", end)
	}
}

// waitThreadOrHeld waits for the conversation to have a text, held or not.
func waitThreadOrHeld(t *testing.T, m *Manager, text string) {
	t.Helper()
	c := m.existing(quietTestLead.Ref())
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		c.mu.Lock()
		has := slices.ContainsFunc(c.items, func(it *api.ChatItem) bool { return it.Text == text })
		c.mu.Unlock()
		if has {
			return
		}
	}
	t.Errorf("%q never came", text)
}
