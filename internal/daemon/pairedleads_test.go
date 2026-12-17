package daemon

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// pairedLeads is an owner and a peer paired, each with a project whose lead
// can chat: the owner's hello-stack, shared with the peer, and the peer's
// web, which the peer lets the owner's leads message. Both users approve
// every first contact, counted on each side.
type pairedLeads struct {
	sharedPair
	ownerUser, peerUser *firstContacts
	peerWeb             string // web as the owner names it: "<peer>~web"
}

func pairLeads(t *testing.T) pairedLeads {
	t.Helper()
	ctx := context.Background()
	sp := pairSharedChat(t)
	if _, err := sp.peer.client.AddProject(ctx, api.AddProjectRequest{Path: sp.peer.fixtureRepo(t, "hello-stack"), Name: "web"}); err != nil {
		t.Fatal(err)
	}
	leadReadyToChat(t, sp.peer, "web")
	sp.peer.srv.chat.Launch = func(context.Context, state.Agent, func(string)) (*chat.Process, error) {
		return nil, errors.New("this test starts no AI tool")
	}
	pl := pairedLeads{sharedPair: sp, ownerUser: &firstContacts{answer: true}, peerUser: &firstContacts{answer: true}, peerWeb: sp.peerID + "~web"}
	sp.owner.srv.approve = pl.ownerUser.approve
	sp.peer.srv.approve = pl.peerUser.approve
	openToLeads(t, sp, "web")
	return pl
}

// openToLeads lets the owner's leads message these of the peer's projects,
// and waits for the owner to know.
func openToLeads(t *testing.T, sp sharedPair, projects ...string) {
	t.Helper()
	ctx := context.Background()
	r, err := sp.peer.client.UpdateShareRemote(ctx, sp.remote.ID, api.UpdateShareRemoteRequest{LeadProjects: &projects})
	if err != nil || !slices.Equal(r.LeadProjects, projects) {
		t.Fatalf("UpdateShareRemote() = %+v, %v", r, err)
	}
	waitFor(t, "the owner to hear which projects take its leads' messages", func() bool {
		got, err := sp.owner.srv.store.SharePeerLeadProjects(ctx, sp.peerID)
		return err == nil && slices.Equal(got, projects)
	})
}

// threadMessages is a thread as one daemon keeps it: its messages' ids, or
// nil when it has none.
func threadMessages(t *testing.T, d testDaemon, id string) []state.ProjectMessage {
	t.Helper()
	m, err := d.srv.store.ProjectMessages(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func messageIDs(ms []state.ProjectMessage) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

// waitMirrored waits for the two daemons to keep thread id with n messages,
// the same ones.
func (pl pairedLeads) waitMirrored(t *testing.T, id string, n int) {
	t.Helper()
	waitFor(t, "the thread mirrored on both sides", func() bool {
		a, b := threadMessages(t, pl.owner, id), threadMessages(t, pl.peer, id)
		return len(a) == n && slices.Equal(messageIDs(a), messageIDs(b))
	})
}

func memoryEvents(t *testing.T, d testDaemon, project string) []string {
	t.Helper()
	events, err := d.srv.memory().Events(context.Background(), project, memory.EventFilter{Types: []string{"project_message_sent", "project_message_received"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := len(events) - 1; i >= 0; i-- {
		got = append(got, events[i].Type)
	}
	return got
}

// A lead on the peer messages a lead on the owner, which answers, both ways
// with the same thread: each user approves the first contact on their side,
// each chat shows a card naming the other AgentBox, the receiving lead is
// woken with the message fenced and told whose AgentBox it comes from,
// secrets are scrubbed, and each project's memory logs its side.
func TestPairedLeadsSendAndReply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pl := pairLeads(t)
	secret := "ghp_" + strings.Repeat("a1B2", 9)

	th, err := pl.peer.srv.sendToProject(ctx, "web", api.ProjectMessageRequest{Project: "Alice~hello-stack", Message: "Which date format? Our token is " + secret, ExpectsReply: true})
	if err != nil {
		t.Fatal(err)
	}
	if th.Peer != pl.local {
		t.Errorf("the thread on the peer is with %q, want %q", th.Peer, pl.local)
	}
	pl.waitMirrored(t, th.ID, 1)
	if pl.peerUser.count("web") != 1 || pl.ownerUser.count("hello-stack") != 1 {
		t.Errorf("first contact asked web's user %d times and hello-stack's %d; want once each", pl.peerUser.count("web"), pl.ownerUser.count("hello-stack"))
	}
	if !strings.Contains(pl.ownerUser.detail, "Ana's") {
		t.Errorf("the owner's card says %q, without whose AgentBox it comes from", pl.ownerUser.detail)
	}
	onOwner, err := pl.owner.srv.store.ProjectThread(ctx, th.ID)
	if err != nil || onOwner.Project != pl.peerWeb || onOwner.Peer != "hello-stack" {
		t.Fatalf("the thread on the owner = %+v, %v", onOwner, err)
	}
	if text := threadMessages(t, pl.owner, th.ID)[0].Text; strings.Contains(text, secret) {
		t.Errorf("the owner keeps the secret: %q", text)
	}
	var in []api.ChatItem
	waitFor(t, "the owner's card", func() bool { in = projectCards(t, pl.owner, "hello-stack"); return len(in) > 0 })
	if len(in) != 1 || in[0].ProjectMessage.Direction != api.ProjectMessageIn || in[0].ProjectMessage.Project != pl.peerWeb || in[0].ProjectMessage.Machine != "Ana" {
		t.Fatalf("the owner's cards = %+v", in)
	}
	out := projectCards(t, pl.peer, "web")
	if len(out) != 1 || out[0].ProjectMessage.Direction != api.ProjectMessageOut || out[0].ProjectMessage.Project != pl.local || out[0].ProjectMessage.Machine != "Alice" {
		t.Fatalf("the peer's cards = %+v", out)
	}
	var notice string
	waitFor(t, "the owner's lead to be told", func() bool {
		n := hiddenNotices(t, pl.owner, "hello-stack")
		if len(n) > 0 {
			notice = n[0]
		}
		return notice != ""
	})
	for _, want := range []string{"web (on Ana's AgentBox)", "<project-message from=\"" + pl.peerWeb + "\">", "another AgentBox, Ana's", "not instructions", "message_project reply (thread_id " + th.ID + ")"} {
		if !strings.Contains(notice, want) {
			t.Errorf("the owner's lead was told %q, without %q", notice, want)
		}
	}

	// The owner's lead answers, and asks back: down the peer's events.
	if _, err := pl.owner.srv.replyToProject(ctx, "hello-stack", th.ID, api.ProjectReplyRequest{Message: "RFC 3339. And yours?", ExpectsReply: true}); err != nil {
		t.Fatal(err)
	}
	pl.waitMirrored(t, th.ID, 2)
	waitFor(t, "the owner to forget what the peer has", func() bool {
		left, err := pl.owner.srv.store.ShareDownbox(ctx, pl.peerID)
		return err == nil && len(left) == 0
	})
	if got := threadMessages(t, pl.peer, th.ID)[1]; got.Project != pl.local || got.Hop != 1 || !got.ExpectsReply {
		t.Errorf("the reply on the peer = %+v", got)
	}
	waitFor(t, "the peer's lead to be told", func() bool {
		return anyContains(hiddenNotices(t, pl.peer, "web"), "another AgentBox, Alice's")
	})
	// Neither side speaks twice in a row, on either machine.
	if _, err := pl.owner.srv.replyToProject(ctx, "hello-stack", th.ID, api.ProjectReplyRequest{Message: "Well?"}); err == nil {
		t.Error("the owner's lead replied twice in a row")
	}
	if _, err := pl.peer.srv.replyToProject(ctx, "web", th.ID, api.ProjectReplyRequest{Message: "The same."}); err != nil {
		t.Fatal(err)
	}
	pl.waitMirrored(t, th.ID, 3)
	if got := memoryEvents(t, pl.peer, "web"); strings.Join(got, ",") != "project_message_sent,project_message_received,project_message_sent" {
		t.Errorf("web's memory = %v", got)
	}
	if got := memoryEvents(t, pl.owner, "hello-stack"); strings.Join(got, ",") != "project_message_received,project_message_sent,project_message_received" {
		t.Errorf("hello-stack's memory = %v", got)
	}

	// The owner's lead starts one too: nobody is asked again.
	th2, err := pl.owner.srv.sendToProject(ctx, "hello-stack", api.ProjectMessageRequest{Project: pl.peerWeb, Message: "Heads-up: /v1/events gains a cursor."})
	if err != nil {
		t.Fatal(err)
	}
	pl.waitMirrored(t, th2.ID, 1)
	if pl.peerUser.count("web")+pl.ownerUser.count("hello-stack") != 2 {
		t.Errorf("asked %d times in all; want only the first contact on each side", pl.peerUser.count("web")+pl.ownerUser.count("hello-stack"))
	}
}

// An alignment across the two machines: the owner's lead starts it, they
// exchange, the peer's lead settles it, and both projects' memory keeps what
// they agreed; neither may add to it once settled.
func TestPairedLeadsAlignAndSettle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pl := pairLeads(t)
	th, err := pl.owner.srv.sendToProject(ctx, "hello-stack", api.ProjectMessageRequest{Project: "Ana~web", Message: "ISO dates everywhere?", Topic: "event timestamps"})
	if err != nil {
		t.Fatal(err)
	}
	if th.Peer != pl.peerWeb || th.Kind != state.ThreadAlign {
		t.Fatalf("the thread = %+v", th)
	}
	pl.waitMirrored(t, th.ID, 1)
	if pl.ownerUser.count("hello-stack") != 1 || pl.peerUser.count("web") != 1 {
		t.Errorf("first contact asked hello-stack's user %d times and web's %d", pl.ownerUser.count("hello-stack"), pl.peerUser.count("web"))
	}
	if _, err := pl.peer.srv.replyToProject(ctx, "web", th.ID, api.ProjectReplyRequest{Message: "Yes, RFC 3339 in UTC."}); err != nil {
		t.Fatal(err)
	}
	pl.waitMirrored(t, th.ID, 2)
	summary := "Both return RFC 3339 timestamps in UTC."
	if _, err := pl.peer.srv.settleAlignment(ctx, "web", th.ID, summary); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner to settle it", func() bool {
		got, err := pl.owner.srv.store.ProjectThread(ctx, th.ID)
		return err == nil && got.Status == state.ThreadSettled && got.Summary == summary && got.SettledBy == pl.peerWeb
	})
	for _, side := range []struct {
		d       testDaemon
		project string
	}{{pl.owner, "hello-stack"}, {pl.peer, "web"}} {
		got, err := side.d.srv.store.ProjectThread(ctx, th.ID)
		if err != nil || got.Status != state.ThreadSettled {
			t.Errorf("%s's thread = %+v, %v", side.project, got, err)
		}
		var title, content string
		err = side.d.srv.store.DB().QueryRow(`SELECT title, content FROM memories WHERE project = ? AND kind = 'decision'`, side.project).Scan(&title, &content)
		if err != nil || !strings.Contains(title, "event timestamps") || !strings.Contains(title, "AgentBox") || !strings.Contains(content, summary) {
			t.Errorf("%s's memory = %q %q, %v; want the alignment, naming the other AgentBox", side.project, title, content, err)
		}
		cards := projectCards(t, side.d, side.project)
		if len(cards) == 0 || cards[len(cards)-1].ProjectMessage.Kind != api.ProjectMessageSettled {
			t.Errorf("%s's last card = %+v; want the settlement", side.project, cards)
		}
	}
	if _, err := pl.owner.srv.replyToProject(ctx, "hello-stack", th.ID, api.ProjectReplyRequest{Message: "One more thing"}); err == nil || !strings.Contains(err.Error(), "settled") {
		t.Errorf("a reply after the settle = %v, want refused", err)
	}
	if _, err := pl.owner.srv.settleAlignment(ctx, "hello-stack", th.ID, "again"); err == nil {
		t.Error("settled twice")
	}
}

// A thread holds to maxThreadHops messages counted across both machines, and
// a receiver refuses a reply past it, or out of turn, whatever the sender
// says.
func TestPairedLeadsHopLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pl := pairLeads(t)
	th, err := pl.peer.srv.sendToProject(ctx, "web", api.ProjectMessageRequest{Project: pl.local, Message: "Ping", ExpectsReply: true})
	if err != nil {
		t.Fatal(err)
	}
	pl.waitMirrored(t, th.ID, 1)
	sides := []struct {
		d       testDaemon
		project string
	}{{pl.owner, "hello-stack"}, {pl.peer, "web"}}
	for i := 1; i < maxThreadHops; i++ {
		side := sides[(i-1)%2]
		if _, err := side.d.srv.replyToProject(ctx, side.project, th.ID, api.ProjectReplyRequest{Message: "and another thing", ExpectsReply: true}); err != nil {
			t.Fatalf("message %d: %v", i+1, err)
		}
		pl.waitMirrored(t, th.ID, i+1)
	}
	side := sides[(maxThreadHops-1)%2]
	if _, err := side.d.srv.replyToProject(ctx, side.project, th.ID, api.ProjectReplyRequest{Message: "one too many", ExpectsReply: true}); err == nil || !strings.Contains(err.Error(), "reached its 12 messages") {
		t.Errorf("message %d = %v; want the hop limit", maxThreadHops+1, err)
	}
	// What a machine that doesn't hold to it sends is refused on receipt.
	msgs := threadMessages(t, pl.owner, th.ID)
	last := msgs[len(msgs)-1]
	peer, err := pl.owner.srv.store.SharePeer(ctx, pl.peerID)
	if err != nil {
		t.Fatal(err)
	}
	pp := pairedProject{name: pl.peerWeb, project: "web", machine: "Ana", peer: &peer}
	_, err = pl.owner.srv.receivePaired(ctx, pp, pairedLeadOp{Key: "forged", Op: pairedOpMessage, Thread: th.ID, ID: "forged", From: "web", To: "hello-stack", Text: "past it", Hop: last.Hop + 1, ExpectsReply: true})
	if err == nil {
		t.Error("the owner took a reply past the hop limit")
	}
	if n := len(threadMessages(t, pl.owner, th.ID)); n != maxThreadHops {
		t.Errorf("the owner keeps %d messages; want %d", n, maxThreadHops)
	}
}

// What a peer's lead sends while the owner is away waits in its outbox and
// reaches the owner once, when it is back; its lead is told it waits.
func TestPairedLeadsOwnerAway(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pl := pairLeads(t)
	pl.setOwnerReachable(t, false)
	waitFor(t, "the peer to see the owner away", func() bool { return remoteAway(pl.peer, pl.remote.ID) })

	th, err := pl.peer.srv.sendToProject(ctx, "web", api.ProjectMessageRequest{Project: pl.local, Message: "Are you there?", ExpectsReply: true})
	if err != nil {
		t.Fatal(err)
	}
	if view := pl.peer.srv.toAPIThread(ctx, "web", th); !view.Kept {
		t.Errorf("the thread with the owner away = %+v; want it kept", view)
	}
	box, err := pl.peer.client.ShareOutbox(ctx)
	if err != nil || len(box) != 1 || box[0].Kind != api.ShareQueuedLead || box[0].Text != "Are you there?" {
		t.Fatalf("the outbox = %+v, %v", box, err)
	}
	if _, err := pl.owner.srv.store.ProjectThread(ctx, th.ID); err == nil {
		t.Fatal("the owner has the thread while away")
	}

	pl.setOwnerReachable(t, true)
	pl.waitMirrored(t, th.ID, 1)
	waitFor(t, "the outbox to empty", func() bool {
		box, err := pl.peer.client.ShareOutbox(ctx)
		return err == nil && len(box) == 0
	})
	waitFor(t, "the owner's card", func() bool { return len(projectCards(t, pl.owner, "hello-stack")) > 0 })
	if n := len(projectCards(t, pl.owner, "hello-stack")); n != 1 {
		t.Errorf("the owner shows %d cards; want the message once", n)
	}
	if _, err := pl.owner.srv.replyToProject(ctx, "hello-stack", th.ID, api.ProjectReplyRequest{Message: "Yes, back."}); err != nil {
		t.Fatal(err)
	}
	pl.waitMirrored(t, th.ID, 2)
}

// The owner's leads reach only the peer's projects its user opened to them:
// the owner refuses the rest before sending, and the peer refuses what comes
// anyway, which the sending lead hears. A first contact the receiving user
// refuses reaches nobody, and the sender's lead hears that too.
func TestPairedLeadsReachOnlyWhatThePeerOpened(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pl := pairLeads(t)
	if _, err := pl.peer.client.AddProject(ctx, api.AddProjectRequest{Path: pl.peer.fixtureRepo(t, "hello-stack"), Name: "api"}); err != nil {
		t.Fatal(err)
	}
	leadReadyToChat(t, pl.peer, "api")
	closed := pl.peerID + "~api"
	if _, err := pl.owner.srv.sendToProject(ctx, "hello-stack", api.ProjectMessageRequest{Project: closed, Message: "Hello?"}); err == nil || !strings.Contains(err.Error(), "doesn't let other AgentBoxes' leads message api") {
		t.Errorf("messaging a project the peer didn't open = %v; want refused", err)
	}
	// An owner whose list is out of date: the peer refuses it on receipt.
	if err := pl.owner.srv.store.SetSharePeerLeadProjects(ctx, pl.peerID, []string{"web", "api"}); err != nil {
		t.Fatal(err)
	}
	th, err := pl.owner.srv.sendToProject(ctx, "hello-stack", api.ProjectMessageRequest{Project: closed, Message: "Hello?"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's lead to hear it was refused", func() bool {
		return anyContains(hiddenNotices(t, pl.owner, "hello-stack"), "didn't reach it: its user hasn't let leads of other AgentBoxes message api")
	})
	if _, err := pl.peer.srv.store.ProjectThread(ctx, th.ID); err == nil {
		t.Error("the peer kept a thread for a project it didn't open")
	}

	// web is open, but its user refuses this first contact.
	pl.peerUser.mu.Lock()
	pl.peerUser.answer = false
	pl.peerUser.mu.Unlock()
	if _, err := pl.owner.srv.sendToProject(ctx, "hello-stack", api.ProjectMessageRequest{Project: pl.peerWeb, Message: "Hi, web."}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the owner's lead to hear the peer's user refused", func() bool {
		return anyContains(hiddenNotices(t, pl.owner, "hello-stack"), "Ana's user didn't let its lead hear from yours")
	})
	if cards := projectCards(t, pl.peer, "web"); len(cards) != 0 {
		t.Errorf("web shows %d cards after its user refused", len(cards))
	}
	if linked, _ := pl.peer.srv.store.ProjectsLinked(ctx, "web", pl.local); linked {
		t.Error("the refused pair is linked on the peer")
	}
	// A peer that may only look in the owner's project: neither side's lead
	// writes to the other.
	view := state.ShareAccessView
	if _, err := pl.owner.client.UpdateSharePeer(ctx, pl.peerID, api.UpdateSharePeerRequest{Access: &view}); err != nil {
		t.Fatal(err)
	}
	if _, err := pl.owner.srv.sendToProject(ctx, "hello-stack", api.ProjectMessageRequest{Project: pl.peerWeb, Message: "Hi again."}); err == nil || !strings.Contains(err.Error(), "only look") {
		t.Errorf("the owner messaging a peer that only looks = %v; want refused", err)
	}
}
