package daemon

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
// about, and acting starts with claimFinish: under s.mu, it answers whether
// that generation is still the agent's latest, and makes the state change
// that goes with acting (a round for the send-back) in the same hold. A
// round that loses hands what the chat was waiting on to the current one,
// whose next claim picks it up, so a lead's request isn't forgotten because
// its answer was overtaken.

// finishOwner is an agent's latest finish generation, and the chat's
// waiting that rounds of older finishes handed to it.
type finishOwner struct {
	gen     uint64
	waiting bool
}

// acceptFinish starts a new generation for a's finishes and answers it.
func (s *Server) acceptFinish(ref string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.finishOwners[ref]
	if o == nil {
		o = &finishOwner{}
		s.finishOwners[ref] = o
	}
	o.gen++
	return o.gen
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
// rounds, runs set (if any) with the waiting to act on, all under s.mu, and
// answers true with that waiting. When it isn't, it hands waiting to the
// latest and answers false: the caller must not act.
func (s *Server) claimFinish(ref string, gen uint64, waiting bool, set func(waiting bool)) (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.finishOwners[ref]
	if o == nil || o.gen != gen {
		if o != nil && waiting {
			o.waiting = true
		}
		return false, waiting
	}
	waiting = waiting || o.waiting
	o.waiting = false
	if set != nil {
		set(waiting)
	}
	return true, waiting
}

// beforeAct is a test's hook between a review's checks and its claim; nil
// in a real daemon.
func (s *Server) beforeAct(kind string) {
	if s.beforeReviewAct != nil {
		s.beforeReviewAct(kind)
	}
}
