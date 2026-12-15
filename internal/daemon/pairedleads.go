package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agentbox/internal/api"
	"agentbox/internal/redact"
	"agentbox/internal/state"
)

// Leads talking across paired AgentBoxes (Settings → Other AgentBoxes): message_project
// (send, reply, align, settle) between a project here and one on the other
// AgentBox, both ways, with what projectmessages.go guarantees between two
// projects of one machine.
//
// Each machine keeps the thread, under the same thread and message ids, with
// the other side named as it is known here: "<remote>~<project>" on the peer
// (as its app names the owner's projects), "<peer>~<project>" on the owner.
// So reply and settle name the same thread on both sides, and each daemon
// checks the turn, the hop count and the settled state against its own copy:
// the sender before it sends, the receiver again before it delivers, so a
// thread holds to maxThreadHops across the two machines whatever the other
// one runs. Each side shows its own card and logs the message in its own
// project's memory; the receiver scrubs and fences the text again, and its
// lead's notice says the message comes from another AgentBox and whose.
//
// The way between them is the pairing's, which only the peer can open:
//   - peer → owner: POST /v1/projects/{project}/paired-leads on the owner's
//     share gateway, which needs ShareAccessChat in that project. While the
//     owner can't be reached it waits in the peer's share outbox
//     (shareoutbox.go), keyed so the owner does it once.
//   - owner → peer: share_downbox, which the peer's event stream carries
//     (shareLeadEvent, to that peer alone), and sends all of again each time
//     it connects, until the peer acknowledges each (POST
//     /v1/paired-leads/ack). The peer keeps every key it had
//     (paired_lead_ops), so one that comes twice is done once.
//
// An owner's leads reach only the peer's projects its user chose, per
// pairing (ShareRemote.LeadProjects, none by default), which the peer tells
// the owner (PUT /v1/paired-leads/projects) and checks again on receipt; and
// they write only from a project the owner shares with that peer.
//
// The first message between two projects waits for approval on both sides:
// the sender's user, before it goes (firstContact), and the receiver's, when
// it comes: the receiver keeps it held (paired_lead_ops), asks on a card in
// its project's chat, and then delivers it, or tells the sender's lead it
// was refused.

const (
	pairedOpMessage = "message" // a thread's first message, or a reply
	pairedOpSettle  = "settle"
	pairedOpRefused = "refused" // the receiver didn't take one: Why says why
)

// pairedLeadOp is what one machine's lead sends the other's.
type pairedLeadOp struct {
	Key    string `json:"key"`
	Op     string `json:"op"`
	Thread string `json:"thread"`
	ID     string `json:"id,omitempty"` // the message's
	// From is the sender's project and To the receiver's, each as its own
	// machine names it.
	From         string    `json:"from"`
	To           string    `json:"to"`
	Kind         string    `json:"kind,omitempty"` // the thread's, on its first message
	Topic        string    `json:"topic,omitempty"`
	Text         string    `json:"text,omitempty"`
	Hop          int       `json:"hop"`
	ExpectsReply bool      `json:"expectsReply,omitempty"`
	Why          string    `json:"why,omitempty"`
	At           time.Time `json:"at"`
}

// shareLeadEvent is, on an owner's event stream, an op for one peer
// (shareLead): the owner's app has no use for it.
const shareLeadEvent = "share.lead"

// shareLead is shareLeadEvent's data. Project is the owner's project it
// comes from, which the peer must reach for its stream to carry it.
type shareLead struct {
	Peer    string       `json:"peer"`
	Project string       `json:"project"`
	Op      pairedLeadOp `json:"op"`
}

// pairedProject is a project on a paired AgentBox.
type pairedProject struct {
	name    string // as a thread here names it: "<remote>~<project>" or "<peer>~<project>"
	project string // as its machine names it
	machine string // that AgentBox's name
	remote  *remoteConn
	peer    *state.SharePeer
}

// sharePeerPrefix starts a peer's id, which a remote's never does.
const sharePeerPrefix = "peer_"

func isPairedName(name string) bool { return strings.Contains(name, remoteSep) }

// pairedProjectOf is the project on a paired AgentBox that name is: its
// remote's or peer's id, or that AgentBox's name, "~" and its project. ok is
// false for a name that isn't one.
func (s *Server) pairedProjectOf(ctx context.Context, name string) (pp pairedProject, ok bool, err error) {
	id, project, isPaired := remoteOf(name)
	if !isPaired || s.peering == nil {
		return pairedProject{}, false, nil
	}
	if strings.HasPrefix(id, sharePeerPrefix) {
		if p, err := s.store.SharePeer(ctx, id); err == nil {
			return pairedProject{name: p.ID + remoteSep + project, project: project, machine: p.Name, peer: &p}, true, nil
		}
	} else if c := s.remoteConn(id); c != nil {
		return pairedProject{name: c.r.ID + remoteSep + project, project: project, machine: c.r.Name, remote: c}, true, nil
	}
	// By the AgentBox's name, as a lead would write it.
	var found []pairedProject
	for _, c := range s.remoteConns() {
		if strings.EqualFold(c.r.Name, id) {
			found = append(found, pairedProject{name: c.r.ID + remoteSep + project, project: project, machine: c.r.Name, remote: c})
		}
	}
	peers, _ := s.store.SharePeers(ctx)
	for _, p := range peers {
		if strings.EqualFold(p.Name, id) {
			found = append(found, pairedProject{name: p.ID + remoteSep + project, project: project, machine: p.Name, peer: &p})
		}
	}
	switch len(found) {
	case 1:
		return found[0], true, nil
	case 0:
		return pairedProject{}, true, fmt.Errorf("no AgentBox paired with this one is called %q: %s", id, s.pairedReach(ctx))
	}
	return pairedProject{}, true, fmt.Errorf("more than one paired AgentBox is called %q: name it by its id (%s or %s)", id,
		strings.Split(found[0].name, remoteSep)[0], strings.Split(found[1].name, remoteSep)[0])
}

// pairedReach says which projects on paired AgentBoxes this machine's leads
// may message, for a lead that named one that isn't.
func (s *Server) pairedReach(ctx context.Context) string {
	var names []string
	for _, c := range s.remoteConns() {
		projects, _ := s.remoteLists(ctx, c)
		for _, raw := range projects {
			var p struct {
				Name   string             `json:"name"`
				Remote *api.ProjectRemote `json:"remote"`
			}
			if json.Unmarshal(raw, &p) == nil && p.Remote != nil && state.ShareAccessRank(p.Remote.Access) >= state.ShareAccessRank(state.ShareAccessChat) {
				names = append(names, p.Name)
			}
		}
	}
	peers, _ := s.store.SharePeers(ctx)
	for _, p := range peers {
		leads, _ := s.store.SharePeerLeadProjects(ctx, p.ID)
		for _, l := range leads {
			names = append(names, p.ID+remoteSep+l)
		}
	}
	if len(names) == 0 {
		return "no project on a paired AgentBox takes messages from this one's leads"
	}
	return "the ones that take this AgentBox's messages are " + strings.Join(names, ", ")
}

// label is how a lead or a card names a project on a paired AgentBox.
func (pp pairedProject) label() string {
	return fmt.Sprintf("%s (on %s's AgentBox)", pp.project, pp.machine)
}

// mayMessagePaired says whether local's lead may write to pp's: on an owner,
// from a project it shares with that peer, which may chat there, to one the
// peer opened to its leads; on a peer, to a project the owner shares with it
// for chatting.
func (s *Server) mayMessagePaired(ctx context.Context, local string, pp pairedProject) error {
	if pp.peer != nil {
		p, err := s.store.SharePeer(ctx, pp.peer.ID)
		if err != nil {
			return fmt.Errorf("%s's AgentBox: %w", pp.machine, err)
		}
		if !p.Shares(local) {
			return fmt.Errorf("this project isn't shared with %s's AgentBox, so its lead can't message theirs: the user shares it in Settings → Other AgentBoxes", p.Name)
		}
		if !p.May(state.ShareAccessChat) {
			return fmt.Errorf("%s's AgentBox may only look in this project, so its leads couldn't answer: the user lets it chat in Settings → Other AgentBoxes", p.Name)
		}
		leads, err := s.store.SharePeerLeadProjects(ctx, p.ID)
		if err != nil {
			return err
		}
		if !slices.Contains(leads, pp.project) {
			why := "it lets no project's lead hear from this AgentBox"
			if len(leads) > 0 {
				why = "it lets only these hear from this AgentBox: " + strings.Join(leads, ", ")
			}
			return fmt.Errorf("%s's AgentBox doesn't let other AgentBoxes' leads message %s (%s); its user chooses, in Settings → Other AgentBoxes on their AgentBox", p.Name, pp.project, why)
		}
		return nil
	}
	c := pp.remote
	access := remoteAccess(c, pp.name)
	if access == "" {
		s.remoteLists(ctx, c)
		access = remoteAccess(c, pp.name)
	}
	switch {
	case access == "":
		return fmt.Errorf("%s's AgentBox doesn't share a project called %s with this one: %s", c.r.Name, pp.project, s.pairedReach(ctx))
	case state.ShareAccessRank(access) < state.ShareAccessRank(state.ShareAccessChat):
		return fmt.Errorf("%s lets this AgentBox only look in %s, so this lead can't message its lead; %s chooses, in Settings → Other AgentBoxes", c.r.Name, pp.project, c.r.Name)
	}
	return nil
}

// sendToPaired starts a thread with a project's lead on a paired AgentBox.
func (s *Server) sendToPaired(ctx context.Context, from string, pp pairedProject, req api.ProjectMessageRequest) (state.ProjectThread, error) {
	if err := s.mayMessagePaired(ctx, from, pp); err != nil {
		return state.ProjectThread{}, err
	}
	text, topic, kind, err := threadStart(req)
	if err != nil {
		return state.ProjectThread{}, err
	}
	if err := s.firstContact(ctx, from, pp.name, text); err != nil {
		return state.ProjectThread{}, err
	}
	now := time.Now()
	t := state.ProjectThread{
		ID: newID(), Project: from, Peer: pp.name, Kind: kind, Topic: topic,
		Status: state.ThreadOpen, CreatedAt: now, UpdatedAt: now,
		ProjectSession: leadSessionOr(ctx),
	}
	m := state.ProjectMessage{
		ID: newID(), Thread: t.ID, Project: from, Peer: pp.name, Text: text,
		ExpectsReply: req.ExpectsReply || kind == state.ThreadAlign, CreatedAt: now,
	}
	op := pairedLeadOp{Key: m.ID, Op: pairedOpMessage, Thread: t.ID, ID: m.ID, From: from, To: pp.project, Kind: kind, Topic: topic,
		Text: text, ExpectsReply: m.ExpectsReply, At: now}
	// Sent first, so what the other side refuses isn't kept here; and with
	// the thread held, so a reply that comes back at once finds it stored.
	s.threadMu.Lock()
	if err := s.sendPaired(ctx, pp, from, op); err != nil {
		s.threadMu.Unlock()
		return state.ProjectThread{}, err
	}
	err = s.store.AddProjectThread(ctx, t, m)
	s.threadMu.Unlock()
	if err != nil {
		return state.ProjectThread{}, err
	}
	s.deliverProjectMessage(ctx, t, m, api.ProjectMessageSent)
	return t, nil
}

// forwardPaired sends a reply or a settle about to be stored here to the
// thread's other side, when that is on a paired AgentBox.
func (s *Server) forwardPaired(ctx context.Context, t state.ProjectThread, from string, op pairedLeadOp) error {
	pp, ok, err := s.pairedProjectOf(ctx, t.Other(from))
	if !ok {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.mayMessagePaired(ctx, from, pp); err != nil {
		return err
	}
	op.From, op.To, op.Thread, op.At = from, pp.project, t.ID, time.Now()
	return s.sendPaired(ctx, pp, from, op)
}

// pairedRefusal is the other AgentBox refusing what a lead sent it.
type pairedRefusal struct{ machine, why string }

func (e pairedRefusal) Error() string {
	return fmt.Sprintf("%s's AgentBox didn't take it: %s", e.machine, e.why)
}

// sendPaired sends op to pp's machine: up through an owner's gateway, kept
// in the share outbox while it can't be reached; down a peer's event stream,
// kept until the peer acknowledges it.
func (s *Server) sendPaired(ctx context.Context, pp pairedProject, local string, op pairedLeadOp) error {
	body, err := json.Marshal(op)
	if err != nil {
		return err
	}
	if p := pp.peer; p != nil {
		if _, err := s.store.AddShareDown(ctx, state.ShareDown{Peer: p.ID, Key: op.Key, Body: body, Created: time.Now()}); err != nil {
			return err
		}
		s.events.publish(shareLeadEvent, shareLead{Peer: p.ID, Project: local, Op: op})
		return nil
	}
	c := pp.remote
	q := state.ShareQueued{
		Remote: c.r.ID, Key: op.Key, Kind: api.ShareQueuedLead, Project: pp.name,
		Path: "/v1/projects/" + url.PathEscape(pp.project) + "/paired-leads", Body: body, Text: op.Text, Created: time.Now(),
	}
	if !s.holdingFor(ctx, c) {
		res := s.sendQueued(ctx, c, q)
		if res.away == nil {
			if res.status/100 == 2 {
				return nil
			}
			return pairedRefusal{machine: c.r.Name, why: pairedWhy(c, res)}
		}
	}
	if _, err := s.store.AddShareQueued(ctx, q); err != nil {
		return err
	}
	s.logf("share: %s can't be reached; keeping %s's lead's %s for it", c.r.Name, local, op.Op)
	s.publishOutbox(ctx)
	c.kickOutbox()
	return nil
}

// pairedWhy is why an owner refused an op.
func pairedWhy(c *remoteConn, res sent) string {
	switch res.status {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		var e api.Error
		if json.Unmarshal(res.body, &e) == nil && strings.Contains(e.Error, "thread") {
			return e.Error
		}
		return "it is on a version of AgentBox whose leads don't take messages from other AgentBoxes: it needs updating"
	case http.StatusUnauthorized:
		return c.r.Name + " unpaired this AgentBox"
	}
	var e api.Error
	if json.Unmarshal(res.body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return http.StatusText(res.status)
}

// pairedKept says whether what goes to pp waits now: its machine can't be
// reached.
func (s *Server) pairedKept(ctx context.Context, pp pairedProject) bool {
	if pp.peer != nil {
		s.peering.mu.Lock()
		defer s.peering.mu.Unlock()
		for _, o := range s.peering.open[pp.peer.ID] {
			if o.events {
				return false
			}
		}
		return true
	}
	return s.holdingFor(ctx, pp.remote)
}

// The receiving side.

// leadUpFromPeer is, on an owner, a peer's lead writing to one of its
// projects' leads: POST /v1/projects/{project}/paired-leads, through the
// share gateway only.
func (s *Server) leadUpFromPeer(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, ok := sharePeerFrom(ctx)
	if !ok {
		return writeJSON(w, http.StatusForbidden, api.Error{Error: "only a paired AgentBox sends this, through Share"})
	}
	var op pairedLeadOp
	if err := readJSON(r, &op); err != nil {
		return err
	}
	op.To = r.PathValue("project")
	pp := pairedProject{name: p.ID + remoteSep + op.From, project: op.From, machine: p.Name, peer: &p}
	held, err := s.receivePaired(ctx, pp, op)
	if err != nil {
		return err
	}
	if held {
		return writeJSON(w, http.StatusAccepted, struct{}{})
	}
	return writeJSON(w, http.StatusOK, struct{}{})
}

// pairedAckRequest is POST /v1/paired-leads/ack: the ops a peer has.
type pairedAckRequest struct {
	Keys []string `json:"keys"`
}

// pairedLeadsAck forgets, on an owner, the ops a peer says it has.
func (s *Server) pairedLeadsAck(w http.ResponseWriter, r *http.Request) error {
	p, ok := sharePeerFrom(r.Context())
	if !ok {
		return writeJSON(w, http.StatusForbidden, api.Error{Error: "only a paired AgentBox sends this, through Share"})
	}
	var req pairedAckRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := s.store.AckShareDown(r.Context(), p.ID, req.Keys); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// pairedProjectsRequest is PUT /v1/paired-leads/projects: the peer's projects
// whose leads the owner's may message.
type pairedProjectsRequest struct {
	Projects []string `json:"projects"`
}

// pairedLeadProjects keeps, on an owner, what a peer says its leads take.
func (s *Server) pairedLeadProjects(w http.ResponseWriter, r *http.Request) error {
	p, ok := sharePeerFrom(r.Context())
	if !ok {
		return writeJSON(w, http.StatusForbidden, api.Error{Error: "only a paired AgentBox sends this, through Share"})
	}
	var req pairedProjectsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	var clean []string
	for _, name := range req.Projects {
		if name != "" && !isPairedName(name) && !slices.Contains(clean, name) {
			clean = append(clean, name)
		}
	}
	if err := s.store.SetSharePeerLeadProjects(r.Context(), p.ID, clean); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// leadDownFromOwner is, on a peer, an op an owner's lead sent down its event
// stream: done, held or refused, then acknowledged, so the owner forgets it.
func (s *Server) leadDownFromOwner(ctx context.Context, c *remoteConn, data json.RawMessage) {
	var sl shareLead
	if json.Unmarshal(data, &sl) != nil || sl.Op.Key == "" {
		return
	}
	op := sl.Op
	pp := pairedProject{name: c.r.ID + remoteSep + op.From, project: op.From, machine: c.r.Name, remote: c}
	if _, err := s.receivePaired(ctx, pp, op); err != nil && op.Op != pairedOpRefused {
		s.logf("share: refusing %s's lead's %s to %s: %v", pp.label(), op.Op, op.To, err)
		s.refusePaired(ctx, pp, op, err.Error())
	}
	body, _ := json.Marshal(pairedAckRequest{Keys: []string{op.Key}})
	actx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.request(actx, s.peering.remotes.client, http.MethodPost, "/v1/paired-leads/ack", bytes.NewReader(body))
	if err != nil {
		return // sent again when the stream connects again, and done once
	}
	_ = resp.Body.Close()
}

// refusePaired tells the sender of op, on pp's machine, that it wasn't taken.
func (s *Server) refusePaired(ctx context.Context, pp pairedProject, op pairedLeadOp, why string) {
	back := pairedLeadOp{Key: "refused-" + op.Key, Op: pairedOpRefused, Thread: op.Thread, ID: op.ID, From: op.To, To: op.From, Why: why, At: time.Now()}
	if err := s.sendPaired(ctx, pp, op.To, back); err != nil {
		s.logf("share: telling %s it was refused: %v", pp.label(), err)
	}
}

// receivePaired takes op from pp's lead: delivered now, or held for this
// machine's user's approval (held), or refused with why (err). One that came
// before is done already.
func (s *Server) receivePaired(ctx context.Context, pp pairedProject, op pairedLeadOp) (held bool, err error) {
	if op.Key == "" || op.Thread == "" || op.From == "" || isPairedName(op.From) || op.To == "" {
		return false, errors.New("that isn't a message from a lead")
	}
	if seen, err := s.store.PairedLeadOpSeen(ctx, op.Key); err != nil || seen {
		return false, err
	}
	if _, err := s.store.Project(ctx, op.To); err != nil || isPairedName(op.To) || op.To == state.HomeProject {
		return false, fmt.Errorf("there is no project called %s here", op.To)
	}
	if pp.remote != nil {
		leads, err := s.store.ShareRemoteLeadProjects(ctx, pp.remote.r.ID)
		if err != nil {
			return false, err
		}
		if !slices.Contains(leads, op.To) {
			return false, fmt.Errorf("its user hasn't let leads of other AgentBoxes message %s", op.To)
		}
	}
	record := state.PairedLeadOp{Key: op.Key, Origin: strings.Split(pp.name, remoteSep)[0], Project: op.To, Peer: pp.name, Status: state.PairedOpDone, Created: time.Now()}
	record.Body, _ = json.Marshal(op)
	if op.Op == pairedOpMessage && op.Hop == 0 {
		linked, err := s.store.ProjectsLinked(ctx, op.To, pp.name)
		if err != nil {
			return false, err
		}
		if !linked {
			record.Status = state.PairedOpHeld
			if _, err := s.store.AddPairedLeadOp(ctx, record); err != nil {
				return false, err
			}
			s.askPairedContact(ctx, pp, op.To, op.Text)
			return true, nil
		}
	}
	if err := s.applyPaired(ctx, pp, op); err != nil {
		return false, err
	}
	_, err = s.store.AddPairedLeadOp(ctx, record)
	return false, err
}

// applyPaired does what op says, from pp's lead, in this machine's project
// op.To: a message stored and delivered, a thread settled, or a refusal told.
func (s *Server) applyPaired(ctx context.Context, pp pairedProject, op pairedLeadOp) error {
	local, now := op.To, time.Now()
	switch op.Op {
	case pairedOpRefused:
		s.pairedRefusedHere(ctx, local, op.Thread, pp.label(), op.Why)
		return nil
	case pairedOpSettle:
		text, err := projectMessageText(op.Text, maxSettleSummary)
		if err != nil {
			return fmt.Errorf("the summary: %w", err)
		}
		s.threadMu.Lock()
		defer s.threadMu.Unlock()
		t, err := s.pairedThread(ctx, local, pp, op.Thread)
		if err != nil {
			return err
		}
		if t.Kind != state.ThreadAlign {
			return errors.New("that thread is a message, not an alignment: there is nothing to settle")
		}
		if t.Status != state.ThreadOpen {
			return nil // settled here already: by this side, at the same time
		}
		_, err = s.settleThread(ctx, t, pp.name, text, now)
		return err
	case pairedOpMessage:
	default:
		return fmt.Errorf("%q isn't something a lead sends", op.Op)
	}
	text, err := projectMessageText(op.Text, maxProjectMessage)
	if err != nil {
		return err
	}
	if op.ID == "" {
		return errors.New("the message has no id")
	}
	s.threadMu.Lock()
	if op.Hop == 0 {
		s.threadMu.Unlock()
		if _, err := s.store.ProjectThread(ctx, op.Thread); err == nil {
			return nil // it came before
		}
		topic := strings.Join(strings.Fields(redact.Secrets(op.Topic)), " ")
		if utf8.RuneCountInString(topic) > maxThreadTopic {
			topic = string([]rune(topic)[:maxThreadTopic])
		}
		kind := state.ThreadMessage
		if op.Kind == state.ThreadAlign {
			kind = state.ThreadAlign
		}
		if kind == state.ThreadAlign && topic == "" {
			return errors.New("an alignment needs a topic")
		}
		t := state.ProjectThread{ID: op.Thread, Project: pp.name, Peer: local, Kind: kind, Topic: topic, Status: state.ThreadOpen, CreatedAt: now, UpdatedAt: now}
		m := state.ProjectMessage{ID: op.ID, Thread: t.ID, Project: pp.name, Peer: local, Text: text, ExpectsReply: op.ExpectsReply || kind == state.ThreadAlign, CreatedAt: now}
		if err := s.store.AddProjectThread(ctx, t, m); err != nil {
			return err
		}
		s.deliverProjectMessage(ctx, t, m, api.ProjectMessageSent)
		return nil
	}
	t, err := s.pairedThread(ctx, local, pp, op.Thread)
	if err != nil {
		s.threadMu.Unlock()
		return err
	}
	messages, err := s.store.ProjectMessages(ctx, t.ID)
	if err != nil || len(messages) == 0 {
		s.threadMu.Unlock()
		return cmpErr(err, fmt.Errorf("thread %s has no messages", t.ID))
	}
	if slices.ContainsFunc(messages, func(m state.ProjectMessage) bool { return m.ID == op.ID }) {
		s.threadMu.Unlock()
		return nil // it came before
	}
	if t.Status != state.ThreadOpen {
		s.threadMu.Unlock()
		return fmt.Errorf("the alignment on %q was settled before this reply came", t.Topic)
	}
	last := messages[len(messages)-1]
	if err := mayReply(t, last, pp.name); err != nil {
		s.threadMu.Unlock()
		return err
	}
	if op.Hop != last.Hop+1 {
		s.threadMu.Unlock()
		return fmt.Errorf("the reply is message %d of thread %s, which has %d here", op.Hop+1, t.ID, last.Hop+1)
	}
	m := state.ProjectMessage{ID: op.ID, Thread: t.ID, Project: pp.name, Peer: local, Text: text, Hop: op.Hop,
		ExpectsReply: op.ExpectsReply || t.Kind == state.ThreadAlign, CreatedAt: now}
	if err := s.store.AddProjectMessage(ctx, m); err != nil {
		s.threadMu.Unlock()
		return err
	}
	s.threadMu.Unlock()
	t.UpdatedAt = now
	s.deliverProjectMessage(ctx, t, m, api.ProjectMessageReply)
	return nil
}

func cmpErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

// pairedThread is thread id between local and pp's project.
func (s *Server) pairedThread(ctx context.Context, local string, pp pairedProject, id string) (state.ProjectThread, error) {
	t, err := s.threadOf(ctx, local, id)
	if err == nil && !t.Has(pp.name) {
		err = fmt.Errorf("thread %s: %w", id, state.ErrNotFound)
	}
	return t, err
}

// pairedRefusedHere tells local's lead that what it sent in thread to who on
// a paired AgentBox wasn't taken.
func (s *Server) pairedRefusedHere(ctx context.Context, local, thread, who, why string) {
	session := ""
	if t, err := s.store.ProjectThread(ctx, thread); err == nil {
		session = t.SessionOf(local)
	}
	s.logf("share: %s's message to %s in thread %s wasn't taken: %s", local, who, thread, why)
	s.tellSession(ctx, local, session, fmt.Sprintf("[AgentBox: your message to %s's lead in thread %s didn't reach it: %s. Don't send it again unless the user says so.]",
		who, thread, why), true)
}

// pairedAsking are the pairs of projects whose first contact this machine's
// user is being asked about, so a message that comes again doesn't ask again.
var pairedAsking = struct {
	sync.Mutex
	pairs map[string]bool
}{pairs: map[string]bool{}}

// askPairedContact asks this machine's user, on a card in local's chat,
// whether pp's lead may talk to local's, and then delivers what is held for
// the pair, or tells pp's lead it was refused.
func (s *Server) askPairedContact(ctx context.Context, pp pairedProject, local, text string) {
	key := local + "\x00" + pp.name
	pairedAsking.Lock()
	if pairedAsking.pairs[key] {
		pairedAsking.Unlock()
		return
	}
	pairedAsking.pairs[key] = true
	pairedAsking.Unlock()
	ctx = context.WithoutCancel(ctx)
	go func() {
		defer func() {
			pairedAsking.Lock()
			delete(pairedAsking.pairs, key)
			pairedAsking.Unlock()
		}()
		ok, err := s.approve(ctx, local, api.ChatPermission{
			Approval: "project",
			Title:    fmt.Sprintf("Let %s's lead message this project's lead", pp.label()),
			Detail: fmt.Sprintf("It is on another AgentBox, %s's, paired with this one, and this is the first message between the two. "+
				"Once you approve, their leads can talk without asking again; nothing else of either project is shared.\n\n%s", pp.machine, text),
		})
		if err != nil {
			s.logf("%s's chat: asking about %s's lead: %v", local, pp.label(), err)
			return // asked again when the daemon starts
		}
		if ok {
			if err := s.store.LinkProjects(ctx, local, pp.name, time.Now()); err != nil {
				s.logf("share: %v", err)
				return
			}
		} else {
			s.logf("%s's chat: the user refused %s's lead", local, pp.label())
		}
		held, err := s.store.HeldPairedLeadOps(ctx, local, pp.name)
		if err != nil {
			s.logf("share: %v", err)
			return
		}
		for _, h := range held {
			var op pairedLeadOp
			if json.Unmarshal(h.Body, &op) != nil {
				_ = s.store.DonePairedLeadOp(ctx, h.Key)
				continue
			}
			why := ""
			if !ok {
				why = fmt.Sprintf("%s's user didn't let its lead hear from yours", s.shareName(ctx))
			} else if err := s.applyPaired(ctx, pp, op); err != nil {
				why = err.Error()
			}
			if why != "" && op.Op != pairedOpRefused {
				s.refusePaired(ctx, pp, op, why)
			}
			if err := s.store.DonePairedLeadOp(ctx, h.Key); err != nil {
				s.logf("share: %v", err)
			}
		}
	}()
}

// resumePairedLeads asks again, when the daemon starts, about the first
// messages from paired AgentBoxes that were waiting for the user's approval.
func (s *Server) resumePairedLeads(ctx context.Context) {
	_ = s.store.ForgetPairedLeadOps(ctx, "", time.Now().Add(-30*24*time.Hour))
	held, err := s.store.HeldPairedLeadOps(ctx, "", "")
	if err != nil {
		s.logf("share: %v", err)
		return
	}
	for _, h := range held {
		pp, ok, err := s.pairedProjectOf(ctx, h.Peer)
		if !ok || err != nil {
			continue // its pairing is gone
		}
		var op pairedLeadOp
		_ = json.Unmarshal(h.Body, &op)
		s.askPairedContact(ctx, pp, h.Project, op.Text)
	}
}

// sendLeadProjects tells an owner which of this machine's projects its leads
// may message. An owner from before has no such route: nothing to tell it.
func (s *Server) sendLeadProjects(ctx context.Context, c *remoteConn) {
	leads, err := s.store.ShareRemoteLeadProjects(ctx, c.r.ID)
	if err != nil {
		return
	}
	body, _ := json.Marshal(pairedProjectsRequest{Projects: leads})
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.request(rctx, s.peering.remotes.client, http.MethodPut, "/v1/paired-leads/projects", bytes.NewReader(body))
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

// updateShareRemote is PATCH /v1/share/remotes/{id}: which of this machine's
// projects the remote's leads may message.
func (s *Server) updateShareRemote(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := r.PathValue("id")
	var req api.UpdateShareRemoteRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	c := s.remoteConn(id)
	if c == nil {
		return fmt.Errorf("pairing %s: %w", id, state.ErrNotFound)
	}
	if req.LeadProjects != nil {
		clean := []string{}
		for _, name := range *req.LeadProjects {
			if slices.Contains(clean, name) {
				continue
			}
			if _, err := s.store.Project(ctx, name); err != nil || isPairedName(name) || name == state.HomeProject {
				return fmt.Errorf("there is no project called %q on this AgentBox", name)
			}
			clean = append(clean, name)
		}
		if err := s.store.SetShareRemoteLeadProjects(ctx, id, clean); err != nil {
			return err
		}
		c.mu.Lock()
		c.r.LeadProjects = clean
		c.mu.Unlock()
		go s.sendLeadProjects(context.WithoutCancel(ctx), c)
	}
	s.publishShare(ctx)
	c.mu.Lock()
	rem := c.r
	c.mu.Unlock()
	return writeJSON(w, http.StatusOK, s.shareRemoteInfo(rem))
}

// threadStart is what a lead's first message in a thread says: its text,
// scrubbed, its topic, and the thread's kind.
func threadStart(req api.ProjectMessageRequest) (text, topic, kind string, err error) {
	text, err = projectMessageText(req.Message, maxProjectMessage)
	if err != nil {
		return "", "", "", err
	}
	topic = strings.Join(strings.Fields(redact.Secrets(req.Topic)), " ")
	if utf8.RuneCountInString(topic) > maxThreadTopic {
		return "", "", "", fmt.Errorf("the topic is %d characters: name it in %d or fewer", utf8.RuneCountInString(topic), maxThreadTopic)
	}
	kind = state.ThreadMessage
	if topic != "" {
		kind = state.ThreadAlign
	}
	return text, topic, kind, nil
}

// pairedRefusedUp is an owner refusing, once back, what a lead here kept for
// it: the lead hears why, and nothing of it waits.
func (s *Server) pairedRefusedUp(ctx context.Context, c *remoteConn, q state.ShareQueued, res sent) {
	if err := s.store.RemoveShareQueued(ctx, q.ID); err != nil && !errors.Is(err, state.ErrNotFound) {
		s.logf("share: %v", err)
	}
	var op pairedLeadOp
	if json.Unmarshal(q.Body, &op) != nil || op.Op == pairedOpRefused {
		return
	}
	who := pairedProject{project: op.To, machine: c.r.Name}.label()
	s.pairedRefusedHere(ctx, op.From, op.Thread, who, pairedWhy(c, res))
}
