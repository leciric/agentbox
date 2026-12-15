package daemon

import (
	"context"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// A project chat's session is compacted while idle unless it is snoozed,
// closed or settled, or one of its agents' questions waits on the user: those
// keep it as it is (chat.Manager.KeepIdle). Agents and the Home chat have no
// session to keep.
func TestChatKeepIdle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	ls, err := d.client.OpenLeadSession(ctx, "hello-stack", api.NewLeadSessionRequest{Topic: "Fix login"})
	if err != nil {
		t.Fatal(err)
	}
	lead := state.Agent{Project: "hello-stack", Name: state.LeadSessionName(ls.ID), AI: "claude", Role: state.RoleLead}
	keep := func(what string, want bool) {
		t.Helper()
		if got := d.srv.chatKeepIdle(lead); (got != "") != want {
			t.Errorf("%s: kept = %q, want kept %v", what, got, want)
		}
	}
	keep("an open session", false)
	if got := d.srv.chatKeepIdle(state.Agent{Project: "hello-stack", Name: "agent-01", AI: "claude"}); got != "" {
		t.Errorf("an agent: kept = %q", got)
	}

	if _, err := d.client.SnoozeLeadSession(ctx, "hello-stack", ls.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	keep("snoozed", true)
	if _, err := d.client.SnoozeLeadSession(ctx, "hello-stack", ls.ID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	keep("back from its snooze", false)

	a1 := addAgent(t, d, repo, "hello-stack", "agent-01", "Fix the cookie")
	if err := d.srv.store.SetAgentSession(ctx, "hello-stack", a1.Name, ls.ID); err != nil {
		t.Fatal(err)
	}
	q := state.Question{ID: "q1", Project: "hello-stack", Agent: a1.Name, Kind: state.QuestionDecision,
		Text: "which way?", Status: state.QuestionEscalated, CreatedAt: time.Now()}
	if err := d.srv.store.AddQuestion(ctx, q); err != nil {
		t.Fatal(err)
	}
	keep("an agent's question waiting on the user", true)
	if _, err := d.srv.store.AnswerQuestion(ctx, "q1", "left", "user"); err != nil {
		t.Fatal(err)
	}
	keep("the question answered", false)

	if err := d.srv.store.CloseLeadSession(ctx, "hello-stack", ls.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	keep("closed", true)
	if err := d.srv.store.ReopenLeadSession(ctx, "hello-stack", ls.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.SettleLeadSession(ctx, "hello-stack", ls.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	keep("settled", true)
}

// A lead big enough to compact itself before its cache expires gets no card
// asking whether to: it would only race the compaction. Under that, or with
// idle compaction off, the card as before; a keepalive while agents work
// comes first either way.
func TestALeadThatCompactsItselfGetsNoCard(t *testing.T) {
	for _, tc := range []struct {
		name    string
		used    int64
		off     bool
		working bool
		card    bool
		sent    int
	}{
		{"compacts itself", chat.IdleCompactFloor, false, false, false, 0},
		{"under the floor", chat.IdleCompactFloor - 1, false, false, true, 0},
		{"idle compaction off", chat.IdleCompactFloor, true, false, true, 0},
		{"agents working", chat.IdleCompactFloor, false, true, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newKeepaliveWorld(t, true)
			w.used, w.working = tc.used, tc.working
			if tc.off {
				if err := w.d.srv.store.SetFlag(context.Background(), state.SettingCompactIdleChats, false); err != nil {
					t.Fatal(err)
				}
			}
			w.d.srv.leadCacheIdle(w.lead)
			w.fire()
			if w.card() != tc.card || w.sent != tc.sent {
				t.Errorf("card %v, %d keepalives; want %v, %d", w.card(), w.sent, tc.card, tc.sent)
			}
		})
	}
}
