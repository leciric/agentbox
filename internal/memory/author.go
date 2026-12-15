package memory

import (
	"context"
	"encoding/json"
)

// Authors: who wrote a memory, and so how far it is trusted (modelled on
// ai-memory's trust_class). A person's word outranks a model's guess about
// what a conversation meant, so search and the context builder weigh it, and
// a less trusted writer can't quietly replace what a more trusted one said.
//
// The author is always the writer's own class, decided by where the write
// came from (the socket, or the daemon's own pass), never by what the request
// says and never inherited from the memory it replaces: a rewrite is the
// rewriter's words, so it can't promote a memory to a higher class than the
// one who wrote it.
const (
	// AuthorUser is the user, from the app or the CLI on their own socket.
	AuthorUser = "user"
	// AuthorLead is a project's chat (remember), the Home chat, or two leads
	// settling an alignment: the user's own conversation, one step removed.
	AuthorLead = "lead"
	// AuthorAgent is an agent, or a memory shared through the repository,
	// which anybody with push access may have written.
	AuthorAgent = "agent"
	// AuthorDistilled is a cheap model's reading of a conversation:
	// distillation (D76) and the chat's compaction (D73).
	AuthorDistilled = "distilled"
)

// Authors are the authors a memory may have, most trusted first.
var Authors = []string{AuthorUser, AuthorLead, AuthorAgent, AuthorDistilled}

// EventSupersedeHeld is the event recorded when a less trusted writer said
// its memory replaces a user's or a lead's: the new memory is kept beside
// the old one rather than over it, and this is the flag that says the two
// disagree, for the lead or the user to settle.
const EventSupersedeHeld = "memory_supersede_held"

// Trust ranks an author: higher is more trusted. An author this store doesn't
// know ranks with distilled, the least.
func Trust(author string) int {
	switch author {
	case AuthorUser:
		return 3
	case AuthorLead:
		return 2
	case AuthorAgent:
		return 1
	}
	return 0
}

// Protected is whether an author's memories are a person's word, which an
// agent or a distillation can't replace on its own: the user's and a lead's.
func Protected(author string) bool { return Trust(author) >= Trust(AuthorLead) }

// mayReplace is whether a memory written by writer may supersede, or absorb,
// one written by old. Only an agent or a distillation over a person's word is
// refused; anyone may replace what is no more trusted than they are, and a
// person may replace anything.
func mayReplace(writer, old string) bool { return !Protected(old) || Protected(writer) }

// authorScore stretches an author's trust to 0..1 for reranking: a person's
// word, the user's or a lead's, scores 1, an agent's a little less and a
// distillation's less again. Small steps: who wrote it only reorders rows the
// other signals left close together.
func authorScore(author string) float64 {
	switch author {
	case AuthorUser, AuthorLead:
		return 1
	case AuthorAgent:
		return 0.5
	}
	return 0.25
}

// authorTrustSQL is Trust in SQL, for the listings that order by it.
const authorTrustSQL = `(CASE m.author WHEN 'user' THEN 3 WHEN 'lead' THEN 2 WHEN 'agent' THEN 1 ELSE 0 END)`

// holdSupersede records that memory m said it replaces old, which
// writer may not replace: m is kept, live, beside it, and the event says so.
func (s *Store) holdSupersede(ctx context.Context, m, old Memory) error {
	payload, err := json.Marshal(map[string]any{
		"memory": m.ID, "kept": old.ID, "author": m.Author, "keptAuthor": old.Author,
		"title": m.Title, "keptTitle": old.Title,
	})
	if err != nil {
		return err
	}
	_, err = s.AppendEvent(ctx, Event{Project: m.Project, Type: EventSupersedeHeld, Payload: payload})
	return err
}
