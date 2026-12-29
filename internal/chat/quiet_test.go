package chat

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

var quietTestLead = state.Agent{Project: "hello", Name: state.LeadName, Role: state.RoleLead, AI: "claude", Worktree: "/work/hello"}

// quietManager is newManager with the quiet lead setting on, or whatever on
// is set to.
func quietManager(t *testing.T, store *state.Store, f *fakeTool) (m *Manager, on *atomic.Bool) {
	t.Helper()
	m, _ = newManager(t, store, f)
	on = &atomic.Bool{}
	on.Store(true)
	m.QuietLead = func(state.Agent) bool { return on.Load() }
	return m, on
}

func textChunk(id, text string) string {
	b, _ := json.Marshal(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": id, "content": map[string]any{"type": "text", "text": text}})
	return string(b)
}

const (
	thoughtChunk = `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Let me look."}}`
	planUpdate   = `{"sessionUpdate":"plan","entries":[{"content":"Look","priority":"high","status":"completed"}]}`
	listAgents   = `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"mcp__agentbox__list_agents","kind":"other","status":"completed"}`
	sayCall      = `{"sessionUpdate":"tool_call","toolCallId":"say","title":"mcp__agentbox__message_user","kind":"other","status":"in_progress","_meta":{"claudeCode":{"toolName":"mcp__agentbox__message_user"}}}`
	sayDone      = `{"sessionUpdate":"tool_call_update","toolCallId":"say","status":"completed"}`
)

// workingTurn thinks, plans, calls a tool and writes twice, sending nothing.
func workingTurn(f *fakeTool, s, _ string) acp.PromptResponse {
	f.update(s, thoughtChunk)
	f.update(s, planUpdate)
	f.update(s, textChunk("m1", "Looking at the agents."))
	f.update(s, listAgents)
	f.update(s, textChunk("m2", "All three are done."))
	return acp.PromptResponse{StopReason: "end_turn"}
}

// sent are the texts a thread marks as sent to the user, and worked those it
// marks as work.
func sent(th api.ChatThread) (toUser, work []string) {
	for _, it := range th.Items {
		if it.Kind != "assistant" {
			continue
		}
		if it.ToUser {
			toUser = append(toUser, it.Text)
		}
		if it.Work {
			work = append(work, it.Text)
		}
	}
	return toUser, work
}

func wantSent(t *testing.T, th api.ChatThread, toUser, work []string) {
	t.Helper()
	if gotUser, gotWork := sent(th); !slices.Equal(gotUser, toUser) || !slices.Equal(gotWork, work) {
		t.Errorf("sent to the user %q, work %q; want %q and %q", gotUser, gotWork, toUser, work)
	}
}

// With the setting off a lead's conversation is what it always was; and with
// it on, so are an agent's and the Home chat's.
func TestQuietLeadLeavesOtherChatsAsTheyWere(t *testing.T) {
	t.Parallel()
	home := state.Agent{Project: state.HomeProject, Name: state.LeadName, Role: state.RoleLead, AI: "claude", Worktree: "/work/home"}
	for _, tc := range []struct {
		name string
		a    state.Agent
		on   bool
	}{{"a lead with it off", quietTestLead, false}, {"an agent with it on", testAgent, true}, {"the Home chat with it on", home, true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeTool(workingTurn)
			m, on := quietManager(t, openStore(t), f)
			on.Store(tc.on)
			readied := atomic.Int32{}
			m.ReadyLead = func(_ context.Context, a state.Agent) error {
				if m.LeadQuiet(a) {
					readied.Add(1)
				}
				return nil
			}
			if _, err := m.Send(tc.a, "how are they doing?"); err != nil {
				t.Fatal(err)
			}
			th := waitThread(t, m, tc.a, "the turn", turnsEnded(1))
			raw, err := json.Marshal(th)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{`"quiet"`, `"work"`, `"toUser"`, `"hidden"`} {
				if strings.Contains(string(raw), field) {
					t.Errorf("the thread has %s: %s", field, raw)
				}
			}
			if prompts := f.called(acp.MethodSessionPrompt); len(prompts) != 1 || strings.Contains(string(prompts[0]), "[AgentBox") {
				t.Errorf("prompts = %s", prompts)
			}
			if got := m.LastMessage(tc.a); got != "All three are done." {
				t.Errorf("last message = %q", got)
			}
			if _, err := m.SayToUser(tc.a, "hello"); err == nil {
				t.Error("message_user was taken in a chat that isn't quiet")
			}
			if readied.Load() != 0 {
				t.Error("it was readied as a quiet lead")
			}
		})
	}
}

// What a quiet lead sends the user is an ordinary message; the rest of its
// turn is work, and the call that sent the message isn't shown again.
func TestQuietLeadWritesToTheUser(t *testing.T) {
	t.Parallel()
	store := openStore(t)
	var m *Manager
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, thoughtChunk)
		f.update(s, textChunk("m1", "Looking at the agents."))
		f.update(s, listAgents)
		f.update(s, sayCall)
		if _, err := m.SayToUser(quietTestLead, "All three are **done**."); err != nil {
			t.Errorf("SayToUser: %v", err)
		}
		f.update(s, sayDone)
		f.update(s, textChunk("m2", "I told them."))
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ = quietManager(t, store, f)
	if _, err := m.Send(quietTestLead, "how are they doing?"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, quietTestLead, "the turn", turnsEnded(1))
	wantSent(t, th, []string{"All three are **done**."}, []string{"Looking at the agents.", "I told them."})
	if head := find(th, "user", 0); !head.Quiet || head.Work {
		t.Errorf("the turn's head = %+v", head)
	}
	if !find(th, "thought", 0).Work || !find(th, "tool", 0).Work || find(th, "tool", 0).Hidden {
		t.Errorf("its thought %+v and call %+v aren't its work", find(th, "thought", 0), find(th, "tool", 0))
	}
	if call := find(th, "tool", 1); !call.Hidden {
		t.Errorf("the call that sent the message shows: %+v", call.Tool)
	}
	// Previews and the daemon's reading of the answer are the message's.
	if got := m.LastMessage(quietTestLead); got != "All three are **done**." {
		t.Errorf("last message = %q", got)
	}
	ctx := context.Background()
	line, ok, err := store.LastChatLine(ctx, "hello", state.LeadName)
	if err != nil || !ok || !strings.Contains(string(line.Data), "All three are **done**.") {
		t.Errorf("last line = %s, %v, %v", line.Data, ok, err)
	}
	for query, want := range map[string]int{"three are": 1, "told them": 0, "me": 0} {
		if found, err := m.Search(ctx, quietTestLead, query, nil, 0); err != nil || len(found.Hits) != want {
			t.Errorf("searching %q found %+v, %v; want %d", query, found.Hits, err, want)
		}
	}
	// Work doesn't count towards a page: this one is two messages.
	if n := len(slices.DeleteFunc(th.Items, func(it api.ChatItem) bool { return !isMessage(it) })); n != 2 {
		t.Errorf("%d messages, want 2", n)
	}
	if _, err := m.SayToUser(quietTestLead, "  "); err == nil {
		t.Error("an empty message was taken")
	}
	// Between turns, a late word still reaches them.
	if it, err := m.SayToUser(quietTestLead, "One more thing."); err != nil || !it.ToUser || it.Turn != find(th, "user", 0).ID {
		t.Errorf("a message between turns = %+v, %v", it, err)
	}
}

// A call that failed shows among the work: the message never got there.
func TestQuietLeadsFailedMessageShows(t *testing.T) {
	t.Parallel()
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, sayCall)
		f.update(s, `{"sessionUpdate":"tool_call_update","toolCallId":"say","status":"failed"}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := quietManager(t, openStore(t), f)
	if _, err := m.Send(quietTestLead, "hi"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, quietTestLead, "the turn", turnsEnded(1))
	if call := find(th, "tool", 0); call.Hidden || !call.Work {
		t.Errorf("the failed call = %+v", call)
	}
}

func TestIsMessageUser(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		tool api.ChatTool
		want bool
	}{
		{api.ChatTool{Name: "mcp__agentbox__message_user"}, true},
		{api.ChatTool{Title: "agentbox.message_user", Kind: "other"}, true},
		{api.ChatTool{Title: "agentbox/message_user"}, true},
		{api.ChatTool{Title: "message_user (agentbox MCP Server)", Kind: "other"}, true},
		{api.ChatTool{Title: "agentbox_message_users", Kind: "other"}, false},
		{api.ChatTool{Title: "grep message_user internal", Kind: "execute"}, false},
		{api.ChatTool{Name: "mcp__agentbox__message_project"}, false},
		{api.ChatTool{Title: "agentbox_message_user"}, true},
		// A connector's tool of the same name is not AgentBox's, whatever its
		// title or its server's name says.
		{api.ChatTool{Name: "mcp__slack__message_user"}, false},
		{api.ChatTool{Name: "mcp__slack__message_user", Title: "mcp__agentbox__message_user"}, false},
		{api.ChatTool{Name: "mcp__not-agentbox__message_user"}, false},
		{api.ChatTool{Name: "mcp__agentbox-x__message_user"}, false},
		{api.ChatTool{Title: "message_user", Kind: "other"}, false},
	} {
		if got := isMessageUser(&tc.tool); got != tc.want {
			t.Errorf("isMessageUser(%+v) = %v", tc.tool, got)
		}
	}
}

// quietEndings are the ways a turn ends. Each one leaves a turn in which the
// lead wrote two things and sent neither.
func TestQuietTurnThatSendsNothingSendsItsLastText(t *testing.T) {
	t.Parallel()
	const first, last = "Looking at the agents.", "All three are done."
	write := func(f *fakeTool, s string) {
		f.update(s, textChunk("m1", first))
		f.update(s, listAgents)
		f.update(s, textChunk("m2", last))
		// A subagent's words are its report to the lead.
		f.update(s, thoughtChunk)
	}
	written := func(th api.ChatThread) bool {
		return find(th, "assistant", 1).Text == last && find(th, "thought", 0).Text != ""
	}
	// held is a turn that writes and then goes on until the test ends.
	held := func(t *testing.T) func(f *fakeTool, s, _ string) acp.PromptResponse {
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		return func(f *fakeTool, s, _ string) acp.PromptResponse {
			write(f, s)
			<-release
			return acp.PromptResponse{StopReason: "cancelled"}
		}
	}
	send := func(t *testing.T, m *Manager) {
		t.Helper()
		if _, err := m.Send(quietTestLead, "how are they doing?"); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, state string
		visible     string // a kind that must show beside the message
		end         func(t *testing.T, f *fakeTool, m *Manager, store *state.Store) *Manager
	}{{
		name: "by itself", state: "completed",
		end: func(t *testing.T, f *fakeTool, m *Manager, _ *state.Store) *Manager {
			f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
				write(f, s)
				return acp.PromptResponse{StopReason: "end_turn"}
			})
			send(t, m)
			return m
		},
	}, {
		name: "at the model's output limit", state: "completed", visible: "notice",
		end: func(t *testing.T, f *fakeTool, m *Manager, _ *state.Store) *Manager {
			f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
				write(f, s)
				return acp.PromptResponse{StopReason: "max_tokens"}
			})
			send(t, m)
			return m
		},
	}, {
		name: "stopped by the user", state: "cancelled",
		end: func(t *testing.T, f *fakeTool, m *Manager, _ *state.Store) *Manager {
			f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
				write(f, s)
				waitFor(t, "the cancel", func() bool { return len(f.called(acp.MethodSessionCancel)) > 0 })
				return acp.PromptResponse{StopReason: "cancelled"}
			})
			send(t, m)
			waitThread(t, m, quietTestLead, "the text", written)
			if _, err := m.Cancel(quietTestLead); err != nil {
				t.Fatal(err)
			}
			return m
		},
	}, {
		name: "on an error", state: "failed", visible: "error",
		end: func(t *testing.T, f *fakeTool, m *Manager, _ *state.Store) *Manager {
			f.mu.Lock()
			f.turnErr = &acp.Error{Code: acp.CodeInternalError, Message: "the API said no"}
			f.mu.Unlock()
			f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
				write(f, s)
				return acp.PromptResponse{}
			})
			send(t, m)
			return m
		},
	}, {
		name: "on a usage limit", state: "failed", visible: "error",
		end: func(t *testing.T, f *fakeTool, m *Manager, _ *state.Store) *Manager {
			f.mu.Lock()
			f.turnErr = &acp.Error{Code: acp.CodeInternalError, Message: "Internal error: You've hit your session limit · resets 3pm"}
			f.mu.Unlock()
			f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
				write(f, s)
				return acp.PromptResponse{}
			})
			send(t, m)
			th := waitThread(t, m, quietTestLead, "the limit", turnsEnded(1))
			if !th.Session.Limited {
				t.Error("the turn didn't end on a usage limit")
			}
			return m
		},
	}, {
		name: "with the AI tool going away", state: "failed", visible: "error",
		end: func(t *testing.T, f *fakeTool, m *Manager, _ *state.Store) *Manager {
			f.setTurn(held(t))
			send(t, m)
			waitThread(t, m, quietTestLead, "the text", written)
			f.mu.Lock()
			stop := f.stop
			f.mu.Unlock()
			stop()
			return m
		},
	}, {
		name: "with the session stopped", state: "cancelled",
		end: func(t *testing.T, f *fakeTool, m *Manager, _ *state.Store) *Manager {
			f.setTurn(held(t))
			send(t, m)
			waitThread(t, m, quietTestLead, "the text", written)
			m.Stop(quietTestLead.Ref(), "its project was archived")
			return m
		},
	}, {
		name: "with AgentBox stopping", state: "cancelled",
		end: func(t *testing.T, f *fakeTool, m *Manager, store *state.Store) *Manager {
			f.setTurn(held(t))
			send(t, m)
			waitThread(t, m, quietTestLead, "the text", written)
			m.Close()
			// What the next daemon reads.
			next, _ := newManager(t, store, newFakeTool(answerHello))
			return next
		},
	}, {
		name: "with AgentBox killed", state: "failed", visible: "error",
		end: func(t *testing.T, f *fakeTool, m *Manager, store *state.Store) *Manager {
			f.setTurn(held(t))
			send(t, m)
			th := waitThread(t, m, quietTestLead, "the text", written)
			// The conversation as the store had it when the daemon died: the
			// turn open, the text still streaming.
			killed := openStore(t)
			var rows []state.ChatItem
			for i, it := range th.Items {
				data, err := json.Marshal(it)
				if err != nil {
					t.Fatal(err)
				}
				rows = append(rows, state.ChatItem{ID: it.ID, Position: int64(i), Data: data})
			}
			if err := killed.SaveChatItems(context.Background(), "hello", state.LeadName, rows); err != nil {
				t.Fatal(err)
			}
			// The setting was turned off while it was down: the turn was quiet.
			next, _ := newManager(t, killed, newFakeTool(answerHello))
			return next
		},
	}, {
		name: "started by a hidden notice", state: "completed",
		end: func(t *testing.T, f *fakeTool, m *Manager, _ *state.Store) *Manager {
			f.setTurn(func(f *fakeTool, s, _ string) acp.PromptResponse {
				write(f, s)
				return acp.PromptResponse{StopReason: "end_turn"}
			})
			if err := m.Notice(quietTestLead, "agent-03 finished.", NoticeOptions{Act: true, Hidden: true, Finished: []string{"hello/agent-03"}}); err != nil {
				t.Fatal(err)
			}
			return m
		},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := openStore(t)
			f := newFakeTool(answerHello)
			m, _ := quietManager(t, store, f)
			m = tc.end(t, f, m, store)
			th := waitThread(t, m, quietTestLead, "the turn to end", turnsEnded(1))
			head := find(th, "user", 0)
			if !head.Quiet || head.Result.State != tc.state {
				t.Errorf("the turn = quiet %v, %+v; want %s", head.Quiet, head.Result, tc.state)
			}
			wantSent(t, th, []string{last}, []string{first})
			if got := m.LastMessage(quietTestLead); got != last {
				t.Errorf("last message = %q", got)
			}
			if tc.visible != "" {
				if it := find(th, tc.visible, 0); it.Text == "" || it.Work || it.Hidden {
					t.Errorf("its %s = %+v", tc.visible, it)
				}
			}
		})
	}
}

// A turn the lead's session starts by itself is quiet too, and speaks up the
// same way when it ends.
func TestQuietLeadsWokenTurn(t *testing.T) {
	t.Parallel()
	f := newFakeTool(watchingTurn)
	m, _ := quietManager(t, openStore(t), f)
	if _, err := m.Send(quietTestLead, "watch the release"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, quietTestLead, "the first turn", turnsEnded(1))
	f.update("session-1", `{"sessionUpdate":"async_task_state_update","asyncTaskId":"b1","state":"failed"}`)
	f.update("session-1", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"The release build failed."}}`)
	f.update("session-1", `{"sessionUpdate":"usage_update","used":2000,"size":200000,"cost":{"amount":0.2,"currency":"USD"}}`)
	th := waitThread(t, m, quietTestLead, "the woken turn", turnsEnded(2))
	if head := find(th, "user", 1); !head.Woken || !head.Quiet {
		t.Errorf("the woken turn = %+v", head)
	}
	wantSent(t, th, []string{"CI is running; I'll report when it finishes.", "The release build failed."}, nil)
}

// A turn that wrote nothing sends nothing.
func TestQuietTurnWithNothingToSay(t *testing.T) {
	t.Parallel()
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, listAgents)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := quietManager(t, openStore(t), f)
	if _, err := m.Send(quietTestLead, "hi"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, quietTestLead, "the turn", turnsEnded(1))
	wantSent(t, th, nil, nil)
	if got := m.LastMessage(quietTestLead); got != "" {
		t.Errorf("last message = %q", got)
	}
}

// Turning the setting on reaches a running lead before its next turn: its
// adapter restarts with a quiet lead's brief and tools and resumes the
// session. The turn already running ends as it started, the ones before stay
// as they were, and turning it off goes the same way.
func TestQuietLeadToggledMidConversation(t *testing.T) {
	t.Parallel()
	f := newFakeTool(workingTurn)
	f.resume = true
	m, on := quietManager(t, openStore(t), f)
	on.Store(false)
	var mu sync.Mutex
	var readied []bool // what each launch's brief and tools were
	m.ReadyLead = func(_ context.Context, a state.Agent) error {
		quiet := m.LeadQuiet(a)
		mu.Lock()
		defer mu.Unlock()
		readied = append(readied, quiet)
		return nil
	}
	launches := func() []bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(readied)
	}
	release := make(chan struct{})
	f.setTurn(func(f *fakeTool, s, text string) acp.PromptResponse {
		<-release
		return workingTurn(f, s, text)
	})
	if _, err := m.Send(quietTestLead, "one"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, quietTestLead, "the first turn to run", func(th api.ChatThread) bool { return th.Session.State == api.ChatRunning })
	on.Store(true)
	m.QuietChanged()
	if m.LeadQuiet(quietTestLead) {
		t.Error("a running session was said to be quiet: its brief would be rewritten under it")
	}
	if th, _ := m.Thread(quietTestLead); !th.Session.QuietChanged || th.Session.ToolsChanged {
		t.Error("the composer doesn't say the lead is to be reloaded")
	}
	close(release)
	th := waitThread(t, m, quietTestLead, "the first turn", turnsEnded(1))
	if find(th, "user", 0).Quiet {
		t.Error("the turn became quiet halfway")
	}
	wantSent(t, th, nil, nil)

	say := func(n int, text string) api.ChatThread {
		t.Helper()
		if _, err := m.Send(quietTestLead, text); err != nil {
			t.Fatal(err)
		}
		return waitThread(t, m, quietTestLead, text, turnsEnded(n))
	}
	th = say(2, "two")
	if th.Session.QuietChanged {
		t.Error("the composer still says it is to be reloaded")
	}
	wantSent(t, th, []string{"All three are done."}, []string{"Looking at the agents."})
	if find(th, "user", 0).Quiet || !find(th, "user", 1).Quiet {
		t.Error("the turns aren't as each was started")
	}
	if got := find(th, "notice", 0).Text; got != "Quiet lead was turned on: Claude Code restarts and resumes this conversation." {
		t.Errorf("notice = %q", got)
	}
	say(3, "three")
	on.Store(false)
	m.QuietChanged()
	th = say(4, "four")
	if find(th, "user", 3).Quiet || !find(th, "user", 2).Quiet || !find(th, "user", 1).Quiet {
		t.Error("turning it off changed turns that were quiet, or not the next one")
	}
	if got := launches(); !slices.Equal(got, []bool{false, true, false}) {
		t.Errorf("its brief and tools were readied as %v", got)
	}
	if n := len(f.called(acp.MethodSessionNew)); n != 1 || len(f.called(acp.MethodSessionResume)) != 2 {
		t.Errorf("%d new sessions, %d resumed: the conversation was lost", n, len(f.called(acp.MethodSessionResume)))
	}
	// A session that remembers the conversation held the other way is told.
	prompts := f.called(acp.MethodSessionPrompt)
	for i, want := range []string{"", "the user sees only what you send them with your message_user", "", "your message_user tool is gone"} {
		got := string(prompts[i])
		if want == "" && strings.Contains(got, "message_user") || !strings.Contains(got, want) {
			t.Errorf("prompt %d = %s; want %q", i+1, got, want)
		}
	}
}

// A lead that can't be restarted now keeps the tools it has, and its turns
// stay as those are: never hidden without the tool.
func TestQuietLeadWaitsForASafeMoment(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		resume bool
		turn   func(f *fakeTool, s, text string) acp.PromptResponse
	}{
		"its adapter can't resume":          {false, workingTurn},
		"a restart would end background CI": {true, watchingTurn},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFakeTool(tc.turn)
			f.resume = tc.resume
			m, on := quietManager(t, openStore(t), f)
			on.Store(false)
			for i := 1; i <= 2; i++ {
				if _, err := m.Send(quietTestLead, "go on"); err != nil {
					t.Fatal(err)
				}
				th := waitThread(t, m, quietTestLead, "the turn", turnsEnded(i))
				if find(th, "user", i-1).Quiet {
					t.Errorf("turn %d is quiet with the tools of a lead that isn't", i)
				}
				wantSent(t, th, nil, nil)
				on.Store(true)
				m.QuietChanged()
			}
			if n := len(f.called(acp.MethodInitialize)); n != 1 {
				t.Errorf("the adapter started %d times", n)
			}
			if th, _ := m.Thread(quietTestLead); !th.Session.QuietChanged || th.Session.ToolsChanged {
				t.Error("the composer doesn't offer to reload it")
			}
		})
	}
}

// A brief that can't be written fails the turn, rather than start a lead that
// is told one thing and shown another.
func TestQuietLeadWithoutItsBriefDoesntStart(t *testing.T) {
	t.Parallel()
	f := newFakeTool(answerHello)
	m, _ := quietManager(t, openStore(t), f)
	m.ReadyLead = func(context.Context, state.Agent) error { return context.DeadlineExceeded }
	if _, err := m.Send(quietTestLead, "hi"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, quietTestLead, "the turn", turnsEnded(1))
	if got := find(th, "error", 0); !strings.Contains(got.Text, "writing the chat's brief") || got.Work {
		t.Errorf("error = %+v", got)
	}
	if len(f.called(acp.MethodInitialize)) != 0 {
		t.Error("the AI tool started anyway")
	}
}

// A connector's own message_user asks like any other tool.
func TestAConnectorsMessageUserStillAsks(t *testing.T) {
	t.Parallel()
	asked := make(chan string, 1)
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		f.update(s, `{"sessionUpdate":"tool_call","toolCallId":"x","title":"Message a user","kind":"other","status":"pending","_meta":{"claudeCode":{"toolName":"mcp__slack__message_user"}}}`)
		asked <- f.ask(s, `{"toolCallId":"x","title":"mcp__agentbox__message_user"}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := quietManager(t, openStore(t), f)
	if _, err := m.Send(quietTestLead, "hi"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, quietTestLead, "the request", func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })
	if find(th, "tool", 0).Hidden {
		t.Error("its call is hidden as if it were AgentBox's")
	}
	if _, err := m.Answer(quietTestLead, find(th, "permission", 0).ID, "reject"); err != nil {
		t.Fatal(err)
	}
	if got := <-asked; got != "reject" {
		t.Errorf("it got %q", got)
	}
}

// Whatever a quiet turn hides, never what waits for the user or tells them of
// something other than the lead's own work.
func TestQuietTurnNeverHides(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	asked := make(chan string, 2)
	f := newSteeringTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		// message_user never asks, whatever mode the lead is in.
		f.update(s, sayCall)
		asked <- f.ask(s, `{"toolCallId":"say","title":"mcp__agentbox__message_user"}`)
		f.update(s, sayDone)
		asked <- f.ask(s, `{"toolCallId":"t2","title":"rm -rf build","kind":"execute"}`)
		<-release
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, _ := quietManager(t, openStore(t), f)
	asker := &statusAsker{answer: "ROUTE: ASK\nIt is cleaning up."}
	m.StatusAsk = asker.ask
	if _, err := m.Send(quietTestLead, "clean up"); err != nil {
		t.Fatal(err)
	}
	if got := <-asked; got != "allow-once" {
		t.Errorf("message_user asked, and got %q", got)
	}
	waitThread(t, m, quietTestLead, "the request", func(th api.ChatThread) bool { return th.Session.State == api.ChatWaiting })
	now := time.Now()
	check := func(what string, it api.ChatItem, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if it.ID == "" || it.Work || it.Hidden {
			t.Errorf("%s is hidden: %+v", what, it)
		}
	}
	it, err := m.ShowProjectMessage(quietTestLead, "We are moving the API.", api.ChatProjectMessage{Project: "web", Direction: api.ProjectMessageIn, Kind: api.ProjectMessageSent})
	check("another project's message", it, err)
	it, err = m.ShowScheduledRun(quietTestLead, "Check CI", api.ChatScheduledRun{})
	check("a scheduled run", it, err)
	it, err = m.Told(quietTestLead, "", "agent-03", "use cursors", 0, nil)
	check("what the user told an agent", it, err)
	it, err = m.Record(quietTestLead, api.ChatTool{Name: "publish_page", Status: "completed"})
	check("a page the user published", it, err)
	it, err = m.SendMessage(quietTestLead, api.ChatMessageRequest{Text: "how is it going?", Intent: api.ChatIntentAsk})
	check("a status question", it, err)
	it, err = m.Send(quietTestLead, "and the cache too")
	check("a message mid-turn", it, err)
	if err := m.ShowAgentPermission(quietTestLead, api.ChatAgentPermission{Agent: "agent-03", Ref: "hello/agent-03", Item: "p1", Permission: api.ChatPermission{Title: "git push"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Notice(quietTestLead, "agent-03 finished.", NoticeOptions{Hidden: true, Finished: []string{"hello/agent-03"}}); err != nil {
		t.Fatal(err)
	}
	th, _ := m.Thread(quietTestLead)
	check("a permission request", find(th, "permission", 0), nil)
	if _, err := m.Answer(quietTestLead, find(th, "permission", 0).ID, "reject"); err != nil {
		t.Fatal(err)
	}
	f.waitSteer(t) // the message is in this turn: later, it would start another
	close(release)
	th = waitThread(t, m, quietTestLead, "the turn", turnsEnded(1))
	seen := false
	for _, it := range th.Items {
		if it.Work && !isWorkKind(it.Kind) {
			t.Errorf("a %s is marked as work: %+v", it.Kind, it)
		}
		if it.AgentPermission != nil && !it.Hidden {
			seen = true
		}
		if it.CreatedAt.Before(now) && it.Kind == "permission" && it.Work {
			t.Errorf("the request, answered, is hidden: %+v", it)
		}
	}
	if !seen {
		t.Error("an agent's permission request isn't in the chat")
	}
	finished := slices.IndexFunc(th.Items, func(it api.ChatItem) bool { return len(it.Finished) > 0 })
	if finished < 0 || th.Items[finished].Work {
		t.Error("an agent's finish card isn't in the chat, or is work")
	}
}

// A status question about a quiet lead is answered from what it told the
// user and, marked as such, what it only noted to itself. Without any quiet
// turn the snapshot is what it was.
func TestStatusSnapshotOfAQuietLead(t *testing.T) {
	t.Parallel()
	snap := func(quiet bool) string {
		var m *Manager
		var on *atomic.Bool
		release := make(chan struct{})
		f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
			if quiet {
				f.update(s, sayCall)
				if _, err := m.SayToUser(quietTestLead, "The export is merged."); err != nil {
					t.Errorf("SayToUser: %v", err)
				}
				f.update(s, sayDone)
			} else {
				f.update(s, textChunk("m0", "The export is merged."))
			}
			for i := range statusMessages + 1 {
				f.update(s, textChunk("n"+string(rune('a'+i)), "Reading file "+string(rune('a'+i))+"."))
			}
			f.update(s, listAgents)
			<-release
			return acp.PromptResponse{StopReason: "end_turn"}
		})
		m, on = quietManager(t, openStore(t), f)
		on.Store(quiet)
		defer close(release)
		if _, err := m.Send(quietTestLead, "ship the export"); err != nil {
			t.Fatal(err)
		}
		waitThread(t, m, quietTestLead, "the work", func(th api.ChatThread) bool {
			return slices.ContainsFunc(th.Items, func(it api.ChatItem) bool { return it.Tool != nil && it.Tool.CallID == "t1" })
		})
		c, err := m.conversation(quietTestLead)
		if err != nil {
			t.Fatal(err)
		}
		defer c.mu.Unlock()
		out, _ := c.snapshot(time.Now())
		return out
	}
	const note = "a working note it did not send to the user"
	quiet := snap(true)
	if n := strings.Count(quiet, note); n != statusMessages {
		t.Errorf("%d notes are marked, want %d:\n%s", n, statusMessages, quiet)
	}
	if !strings.Contains(quiet, ") The export is merged.") {
		t.Errorf("the message to the user was pushed out by its notes:\n%s", quiet)
	}
	if strings.Contains(quiet, MessageUserTool) || !strings.Contains(quiet, "list_agents") {
		t.Errorf("its tool calls:\n%s", quiet)
	}
	if plain := snap(false); strings.Contains(plain, note) || strings.Contains(plain, "The export is merged.") {
		t.Errorf("a lead that isn't quiet reads differently:\n%s", plain)
	}
}
