package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Round two of a review (L3 of the Case Review). When the user sends work
// back (requestChanges), the daemon keeps the round (state.ReviewRound):
// the finish and branch tip the verdict was on (its reviewMark), the media
// the user had before them and the notes it sent. When the agent finishes
// again, the review opens on what changed since: the commits since that tip
// and the interdiff, each note with the agent's answer (agentbox review
// answer), the proof whose latest take changed, round one's after against
// round two's, and the user's marks carried over where nothing touched
// their claim (caseOf).
//
// Round one's after outlives the agent's `agentbox media rm`, which the
// Send back message asks for: media a round saw is superseded, not deleted
// (selfDeleteMedia, state.SupersedeMedia).

const maxRoundCommits = 50

// keepRound records a Send back of a's work, the one fingerprint names.
func (s *Server) keepRound(ctx context.Context, a state.Agent, fingerprint, asked string, notes []state.ReviewNote, at time.Time) error {
	var mark reviewMark
	if json.Unmarshal([]byte(fingerprint), &mark) != nil || mark.Finish == "" {
		return nil // no work to compare with: nothing finished
	}
	items, err := s.store.Media(ctx, a.Project, a.Name)
	if err != nil {
		return err
	}
	r := state.ReviewRound{Project: a.Project, Agent: a.Name, Finish: mark.Finish, Tip: mark.Tip, Asked: asked, At: at}
	for _, it := range items {
		// Both halves of a pair: a claim's proof is either.
		if it.Kind == "screenshot" || it.Kind == "recording" {
			r.Media = append(r.Media, it.ID)
		}
	}
	for _, n := range notes {
		r.Notes = append(r.Notes, n.ID)
	}
	if err := s.store.AddReviewRound(ctx, r); err != nil {
		return err
	}
	s.cases.moved(a.Ref())
	return nil
}

// roundOf is the Send back a's work at finish came back from, with its
// number counted from round one, or ok false when finish is still the work
// sent back, or there was none.
func (s *Server) roundOf(ctx context.Context, a state.Agent, finish string) (r state.ReviewRound, n int, ok bool) {
	if finish == "" {
		return r, 0, false
	}
	rounds, err := s.store.ReviewRounds(ctx, a.Project, a.Name)
	if err != nil || len(rounds) == 0 {
		return r, 0, false
	}
	last := rounds[len(rounds)-1]
	if last.Finish == finish {
		return r, 0, false
	}
	return last, len(rounds), true
}

// heldByRound says whether a round of a's review saw item, so its agent's
// deleting it supersedes it instead.
func (s *Server) heldByRound(ctx context.Context, a state.Agent, id string) bool {
	rounds, err := s.store.ReviewRounds(ctx, a.Project, a.Name)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(rounds, func(r state.ReviewRound) bool { return slices.Contains(r.Media, id) })
}

// roundKey is what an item is proof of across rounds: a pair's after by the
// pair's name, a screenshot or recording in no pair by its own. A pair's
// before is where the work started, not what it shows.
func roundKey(it state.Media) (key, name string, ok bool) {
	if it.Kind != "screenshot" && it.Kind != "recording" {
		return "", "", false
	}
	if pair, side, paired := mediaSide(it); paired {
		if side != "after" {
			return "", "", false
		}
		return "pair:" + strings.ToLower(pair), pair, true
	}
	name = trimMediaExt(it.Name)
	return it.Kind + ":" + strings.ToLower(name), name, true
}

// roundEvidence lines up the proof the user saw (then) with what the agent
// has now, by roundKey, the newest take of each: what changed, new or gone,
// and how many are the same item still.
func roundEvidence(then, now []state.Media, conv func(state.Media) api.MediaItem) ([]api.RoundEvidence, int) {
	latest := func(items []state.Media) (map[string]state.Media, map[string]string) {
		by, names := map[string]state.Media{}, map[string]string{}
		for _, it := range items {
			key, name, ok := roundKey(it)
			if !ok {
				continue
			}
			if was, seen := by[key]; !seen || it.CreatedAt.After(was.CreatedAt) {
				by[key], names[key] = it, name
			}
		}
		return by, names
	}
	before, names := latest(then)
	after, afterNames := latest(now)
	keys := make([]string, 0, len(before)+len(after))
	for k := range before {
		keys = append(keys, k)
	}
	for k, name := range afterNames {
		if _, ok := before[k]; !ok {
			keys, names[k] = append(keys, k), name
		}
	}
	slices.Sort(keys)
	out := []api.RoundEvidence{}
	same := 0
	for _, k := range keys {
		b, hasB := before[k]
		n, hasN := after[k]
		if hasB && hasN && b.ID == n.ID {
			same++
			continue
		}
		e := api.RoundEvidence{Name: names[k]}
		if hasB {
			item := conv(b)
			e.Before, e.Kind = &item, b.Kind
		}
		if hasN {
			item := conv(n)
			e.After, e.Kind = &item, n.Kind
		}
		out = append(out, e)
	}
	// What changed first, then what is new, then what is gone.
	rank := func(e api.RoundEvidence) int {
		switch {
		case e.Before != nil && e.After != nil:
			return 0
		case e.After != nil:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(out, func(x, y api.RoundEvidence) int { return cmp.Compare(rank(x), rank(y)) })
	return out, same
}

// roundMedia is the items a round saw, superseded ones included; an item
// the user deleted since is left out.
func (s *Server) roundMedia(ctx context.Context, r state.ReviewRound) []state.Media {
	var out []state.Media
	for _, id := range r.Media {
		if it, err := s.store.MediaItem(ctx, id); err == nil {
			out = append(out, it)
		}
	}
	return out
}

// agentRound is GET /v1/agents/{project}/{agent}/round.
func (s *Server) agentRound(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	round, n, ok := s.roundOf(ctx, a, s.latestFinish(ctx, a))
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	out := api.ReviewRound{Round: n + 1, Since: round.At, Asked: round.Asked, Tip: round.Tip, Commits: []api.RoundCommit{}, Files: []string{}, Notes: []api.ReviewNote{}}
	if round.Tip != "" {
		_, files, commits, ancestor, err := s.manager(nil).Since(a, round.Tip, maxRoundCommits, false)
		if err != nil {
			s.logf("%s: what changed since its round: %v", a.Ref(), err)
		} else {
			out.Rewritten = !ancestor
			for _, c := range commits {
				out.Commits = append(out.Commits, api.RoundCommit{SHA: c.SHA, Subject: c.Subject})
			}
			for _, f := range files {
				out.Files = append(out.Files, f.Path)
				out.Insertions += f.Added
				out.Deletions += f.Removed
			}
		}
	}
	notes, err := s.store.ReviewNotes(ctx, a.Project, a.Name)
	if err != nil {
		return err
	}
	for _, note := range notes {
		if slices.Contains(round.Notes, note.ID) {
			out.Notes = append(out.Notes, toAPIReviewNote(note, a.Worktree))
		}
	}
	now, err := s.store.Media(ctx, a.Project, a.Name)
	if err != nil {
		return err
	}
	m := s.manager(nil)
	out.Evidence, out.Same = roundEvidence(s.roundMedia(ctx, round), now, func(it state.Media) api.MediaItem { return toAPIMedia(it, m.MediaPath(it)) })
	return writeJSON(w, http.StatusOK, out)
}

// seeRound is POST /v1/agents/{project}/{agent}/round/seen: the user opened
// a's work in the review, so what it came back with from a Send back is no
// longer Updated in the list. Work that never came back from one is left as
// it is.
func (s *Server) seeRound(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	finish := s.latestFinish(ctx, a)
	if _, _, ok := s.roundOf(ctx, a, finish); ok {
		changed, err := s.store.SeeReviewRound(ctx, a.Project, a.Name, finish)
		if err != nil {
			return err
		}
		if changed {
			s.events.publish(api.EventReview, a.Project)
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// sinceDiff is GET /v1/agents/{project}/{agent}/diff?since=verdict: the
// interdiff, what a's work changed after the user sent it back.
func (s *Server) sinceDiff(w http.ResponseWriter, r *http.Request, a state.Agent) error {
	ctx := r.Context()
	round, _, ok := s.roundOf(ctx, a, s.latestFinish(ctx, a))
	if !ok {
		return fmt.Errorf("%s hasn't come back from a Send back: %w", a.Ref(), state.ErrNotFound)
	}
	if round.Tip == "" {
		return errors.New("its branch had no commits of its own when it was sent back: its whole diff is new")
	}
	diff, _, _, _, err := s.manager(nil).Since(a, round.Tip, 1, true)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, diff)
	return nil
}

// carryMarks gives c's claims the marks the user made in the round a's
// work came back from (Was), and keeps a y (Carried) where nothing since
// touched the claim: none of its files changed, and its proof is what the
// user saw. Claims the user marked in this round keep their own.
func (s *Server) carryMarks(ctx context.Context, a state.Agent, finish string, c *api.ReviewCase) {
	round, _, ok := s.roundOf(ctx, a, finish)
	if !ok {
		return
	}
	was, err := s.store.ReviewMarks(ctx, a.Project, a.Name, round.Finish)
	if err != nil || len(was) == 0 {
		return
	}
	var changed map[string]bool
	changedFiles := func() map[string]bool {
		if changed != nil {
			return changed
		}
		changed = map[string]bool{}
		if round.Tip == "" {
			return changed
		}
		_, files, _, _, err := s.manager(nil).Since(a, round.Tip, 1, false)
		if err != nil {
			changed["*"] = true // can't tell: treat every claim as touched
			return changed
		}
		for _, f := range files {
			changed[f.Path] = true
		}
		return changed
	}
	for i := range c.Claims {
		cl := &c.Claims[i]
		prev := was[cl.ID]
		if prev == "" || cl.Mark != "" {
			continue
		}
		cl.Was = prev
		if prev == api.CaseMarkYes && !claimTouched(*cl, round.Media, changedFiles()) {
			cl.Mark, cl.Carried = prev, true
		}
	}
}

// claimTouched says whether work since a round touched claim: a file of its
// changed, or its proof isn't what the round saw (seen, by ID).
func claimTouched(cl api.CaseClaim, seen []string, changed map[string]bool) bool {
	if changed["*"] {
		return true
	}
	for _, f := range cl.Files {
		if changed[f] {
			return true
		}
	}
	for _, e := range cl.Evidence {
		if e.Media != "" && !slices.Contains(seen, e.Media) {
			return true
		}
	}
	return false
}

// answerNote is POST /v1/self/review-notes/{id}/answer (and the same under
// an agent on the host): the agent saying what it did about a note the user
// sent it.
func (s *Server) answerNote(agentOf func(*http.Request) (state.Agent, error)) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := agentOf(r)
		if err != nil {
			return err
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(r.PathValue("id"), "#"), 10, 64)
		if err != nil {
			return fmt.Errorf("note %q isn't a note's number", r.PathValue("id"))
		}
		var req api.AnswerNoteRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		answer := strings.TrimSpace(req.Answer)
		switch {
		case answer == "":
			return errors.New("say what you did about the note")
		case len(answer) > 2000:
			return errors.New("keep the answer under 2000 bytes: a sentence or two")
		}
		if err := s.store.SetReviewNoteAnswer(r.Context(), a.Project, a.Name, id, answer, time.Now()); err != nil {
			if errors.Is(err, state.ErrNotFound) {
				return fmt.Errorf("%s was sent no note %d: %w", a.Ref(), id, err)
			}
			return err
		}
		s.events.publish(api.EventReview, a.Project)
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}
