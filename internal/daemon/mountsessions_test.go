package daemon

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// syncedSession gives riftbound, synced with offComputer, one session of its
// lead's chat, as it last synced.
func syncedSession(t *testing.T, d testDaemon, name, topic string) {
	t.Helper()
	ctx := context.Background()
	body, err := json.Marshal(syncLead{Name: name, Topic: topic, Chat: []syncItem{{ID: "u1", Position: 1, Data: []byte(`{"id":"u1","kind":"user","text":"Cut 1.4 on Friday."}`)}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		d.srv.store.SaveSyncProject(ctx, state.SyncProject{Project: "riftbound", SyncID: "sync1", Owner: offComputer, Enabled: true}),
		d.srv.store.SaveSyncPeer(ctx, state.SyncPeer{SyncID: "sync1", MachineID: offComputer, Name: "ab-desktop-3lkg3ki"}),
		d.srv.store.PutSyncRecords(ctx, []state.SyncRecord{{SyncID: "sync1", Owner: offComputer, Kind: syncKindLead, Key: name, Seq: 1, Body: body}}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func sessionIDs(list []api.LeadSession) []string {
	var out []string
	for _, ls := range list {
		out = append(out, ls.ID)
	}
	return out
}

// Another computer's sessions leave the chat's tabs for its history while it
// is off, after the grace period, and one closed here stays in the history
// until it is reopened here.
func TestSessionsOfAnotherComputer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, answers := reachDaemon(t, 1500*time.Millisecond)
	syncedSession(t, d, "lead", "Plan the release")
	const id = "main@" + offComputer
	open := func() []api.LeadSession {
		t.Helper()
		list, err := d.client.LeadSessions(ctx, "riftbound")
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	history := func() []api.LeadSession {
		t.Helper()
		list, err := d.client.ClosedLeadSessions(ctx, "riftbound")
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	listed := func(list []api.LeadSession) bool { return slices.Contains(sessionIDs(list), id) }
	answer := func(on bool) {
		answers.Store(on)
		d.srv.mountReached(offComputer, on)
	}

	// Not heard from yet: in neither list, and not called off.
	if listed(open()) || listed(history()) {
		t.Fatalf("before it was heard from: tabs %v, history %v", sessionIDs(open()), sessionIDs(history()))
	}
	answer(true)
	if !listed(open()) || listed(history()) {
		t.Fatalf("with it on: tabs %v, history %v", sessionIDs(open()), sessionIDs(history()))
	}

	// A short drop takes nothing away.
	answer(false)
	if !listed(open()) || listed(history()) {
		t.Fatalf("just after it stopped answering: tabs %v, history %v", sessionIDs(open()), sessionIDs(history()))
	}

	// Off: out of the tabs, into the history, read from the synced copy.
	waitFor(t, "its session to leave the tabs", func() bool { return !listed(open()) })
	h := history()
	if len(h) != 1 || h[0].ID != id || h[0].Computer.Online || h[0].ClosedAt != nil || h[0].Topic != "Plan the release" {
		t.Fatalf("the history with it off = %+v", h)
	}
	if thread, err := d.client.Chat(ctx, h[0].Ref); err != nil || !chatSays(thread, "Cut 1.4 on Friday.") {
		t.Fatalf("its session read with it off = %+v, %v", thread, err)
	}

	// Back by itself.
	answer(true)
	if !listed(open()) || listed(history()) {
		t.Fatalf("with it back: tabs %v, history %v", sessionIDs(open()), sessionIDs(history()))
	}

	// Closed here, it is in the history, through the computer going and
	// coming too.
	ls, err := d.client.CloseLeadSession(ctx, "riftbound", id)
	if err != nil || ls.ID != id || ls.ClosedAt == nil {
		t.Fatalf("closing it here = %+v, %v", ls, err)
	}
	if h := history(); listed(open()) || len(h) != 1 || h[0].ClosedAt == nil || !h[0].Computer.Online {
		t.Fatalf("closed here: tabs %v, history %+v", sessionIDs(open()), h)
	}
	answer(false)
	waitFor(t, "it to be off", func() bool { h := history(); return len(h) == 1 && !h[0].Computer.Online })
	if h := history(); h[0].ClosedAt == nil {
		t.Fatalf("closed here and off = %+v", h)
	}
	answer(true)
	if listed(open()) {
		t.Fatalf("it came back to the tabs though closed here: %v", sessionIDs(open()))
	}
	closed, err := d.srv.store.ClosedRemoteSessions(ctx, "riftbound")
	if err != nil || closed[id].IsZero() {
		t.Fatalf("what is kept of it = %v, %v", closed, err)
	}

	// It is that computer's to delete.
	if err := d.client.DeleteLeadSession(ctx, "riftbound", id); err == nil {
		t.Error("deleting another computer's session from here worked")
	}

	// Reopened, it is a tab again.
	ls, err = d.client.ReopenLeadSession(ctx, "riftbound", id)
	if err != nil || ls.ClosedAt != nil {
		t.Fatalf("reopening it = %+v, %v", ls, err)
	}
	if !listed(open()) || listed(history()) {
		t.Fatalf("reopened: tabs %v, history %v", sessionIDs(open()), sessionIDs(history()))
	}
	if _, err := d.client.CloseLeadSession(ctx, "riftbound", "gone@"+offComputer); err == nil {
		t.Error("closing a session it hasn't worked")
	}
}
