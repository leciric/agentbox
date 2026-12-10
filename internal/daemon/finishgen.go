package daemon

import (
	"context"
	"fmt"
	"time"

	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// Which of an agent's finishes the reviews may still act for.
//
// A finish goes through the adversarial review (adversarial.go), then the
// finish review (finishreview.go), each in the background, and each ends by
// acting: telling the project's chat of the finish, or sending the agent
// back. By then the agent may have finished again, and the newer finish is
// the one the chat must hear of. Checking whether a review's round is still
// in a map isn't enough: a review that has taken its round out and is about
// to act looks the same as one whose finish is current.
//
// So each accepted finish gets the next generation number for its agent
// (acceptFinish), every round carries the generation of the finish it is
// about, and acting goes through claimFinish: it takes the agent's action
// lock, checks under s.mu that the generation is still the latest, makes the
// state change that goes with acting (a round for the send-back) in the same
// hold, and keeps the action lock until the caller has acted. Accepting a
// finish takes the same lock, so a newer finish can't slip in between a
// claim and its action: it waits for the action, then overtakes.
//
// A round that loses (lose) hands what the chat was waiting on to the
// latest finish, whose next claim picks it up, so a lead's request isn't
// forgotten because its answer was overtaken. When the latest finish has
// already told the chat, the hand-over would come too late to ride its
// notice, so the chat is told on its own that the agent finished the work
// it asked for.

// finishOwner is an agent's latest finish generation, whether the chat has
// been told of it, and the chat's waiting that rounds of older finishes
// handed to it.
type finishOwner struct {
	gen  uint64
	told bool
	// toldWaiting is whether that notice already said the chat was
	// waiting, which needs no second one.
	toldWaiting bool
	// woken is set once the chat was woken late for this finish (lose), so
	// two overtaken rounds don't both wake it.
	woken   bool
	waiting bool
	// retell tells the chat of this finish again, woken (tellFinishFor).
	retell func(ctx context.Context)
}

// acceptFinish starts a new generation for ref's finishes and answers it,
// after any action a review is taking for an older one.
func (s *Server) acceptFinish(ref string) uint64 {
	gen, waiting := s.acceptFinishWaiting(ref)
	if waiting {
		s.mu.Lock()
		s.leadWaits[ref] = true // only taking the generation: the wait stays
		s.mu.Unlock()
	}
	return gen
}

// acceptFinishWaiting is acceptFinish that also takes whether the chat was
// waiting on the agent (leadWasWaiting), in the same hold: a lose between
// the two would see the old generation and leave the wait for a finish
// after this one.
func (s *Server) acceptFinishWaiting(ref string) (uint64, bool) {
	unlock := s.finishActs.lock(ref)
	defer unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.finishOwners[ref]
	if o == nil {
		o = &finishOwner{}
		s.finishOwners[ref] = o
	}
	o.gen++
	// What older rounds handed on stays: it is this one's now.
	o.told, o.toldWaiting, o.woken, o.retell = false, false, false, nil
	waiting := s.leadWaits[ref]
	delete(s.leadWaits, ref)
	return o.gen, waiting
}

// setRetell keeps how to tell the finish of generation gen again.
func (s *Server) setRetell(ref string, gen uint64, retell func(ctx context.Context)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.finishOwners[ref]; o != nil && o.gen == gen {
		o.retell = retell
	}
}

// finishIsCurrent says whether gen is still ref's latest finish, without
// claiming it: for skipping work that would be thrown away.
func (s *Server) finishIsCurrent(ref string, gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.finishOwners[ref]
	return o != nil && o.gen == gen
}

// claimFinish is the check before acting for a finish of generation gen.
// When it is still the latest, it takes the waiting handed over by older
// rounds, runs set (if any) with the waiting to act on under s.mu, marks the
// chat told when tells is set, and answers true with that waiting and done,
// which the caller must call once it has acted: until then no newer finish
// is accepted. When it isn't, it answers false and a nil done: the caller
// must not act, and hands its waiting on with lose.
func (s *Server) claimFinish(ref string, gen uint64, waiting, tells bool, set func(waiting bool)) (ok, acting bool, done func()) {
	unlock := s.finishActs.lock(ref)
	s.mu.Lock()
	o := s.finishOwners[ref]
	if o == nil || o.gen != gen {
		s.mu.Unlock()
		unlock()
		return false, waiting, nil
	}
	waiting = waiting || o.waiting
	o.waiting = false
	if tells {
		o.told, o.toldWaiting = true, waiting
	}
	if set != nil {
		set(waiting)
	}
	s.mu.Unlock()
	return true, waiting, unlock
}

// lose is a round of an overtaken finish (generation gen) giving up: what
// the chat was waiting on goes to the latest finish, or, when that one has
// told the chat already, to the chat on its own.
func (s *Server) lose(a state.Agent, gen uint64, waiting bool) {
	if !waiting {
		return
	}
	// The action lock first, and kept through the late wake: a newer finish
	// marks itself told as it claims and holds the lock until its notice is
	// sent, so the wake comes after the notice it points to; and no finish
	// newer still is accepted until the wake is out, so it is never about a
	// finish that is no longer the latest.
	unlock := s.finishActs.lock(a.Ref())
	defer unlock()
	s.mu.Lock()
	o := s.finishOwners[a.Ref()]
	late := false
	var retell func(ctx context.Context)
	switch {
	case o == nil || o.gen == gen:
		// Not overtaken after all (the caller lost for another reason):
		// the agent's next finish is what the chat waits on.
		s.leadWaits[a.Ref()] = true
	case o.told:
		// Decided and recorded in this one hold: one late wake at most.
		late = !o.toldWaiting && !o.woken
		o.woken = o.woken || late
		retell = o.retell
	default:
		o.waiting = true
	}
	s.mu.Unlock()
	if !late {
		return
	}
	s.afterClaim("retell")
	ctx, cancel := context.WithTimeout(s.background(), time.Minute)
	defer cancel()
	if retell != nil {
		// What the finish left for this (tellFinishFor): reviewed first when
		// it is work a review is due for, its own notice again otherwise, by
		// the route it took. The action lock is held: it mustn't claim.
		retell(ctx)
		return
	}
	notice := fmt.Sprintf("%s (%s) has finished the work you asked for: its latest finish notice is the answer. "+
		"(A review of an earlier finish was still running when that notice came, so it didn't say you were waiting on it.)",
		a.Name, titleOrNone(a.Title))
	s.tellLeadAbout(ctx, a, notice, chat.NoticeOptions{Act: s.finishStartsTurn(ctx, a)}, peerEvent{})
}

// beforeAct is a test's hook between a review's checks and its claim; nil
// in a real daemon.
func (s *Server) beforeAct(kind string) {
	if s.beforeReviewAct != nil {
		s.beforeReviewAct(kind)
	}
}

// afterClaim is a test's hook between a review's claim and its action; nil
// in a real daemon.
func (s *Server) afterClaim(kind string) {
	if s.afterReviewClaim != nil {
		s.afterReviewClaim(kind)
	}
}
