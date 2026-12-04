package memory_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"agentbox/internal/memory"
)

// A memory is its writer's: an unnamed writer is trusted as an agent, never
// as a person, and an author the store doesn't know is refused.
func TestMemoryAuthorDefaultsToAgent(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	m, err := s.AddMemory(ctx, memory.Memory{Project: "pawly", Title: "The API listens on 7777"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Author != memory.AuthorAgent {
		t.Errorf("an unnamed writer's memory is the %q's, want the agent's", m.Author)
	}
	if got, _ := s.Memory(ctx, "pawly", m.ID); got.Author != memory.AuthorAgent {
		t.Errorf("read back as the %q's", got.Author)
	}
	if _, err := s.AddMemory(ctx, memory.Memory{Project: "pawly", Title: "x", Author: "admin"}); err == nil {
		t.Error("an unknown author was accepted")
	}
}

// An agent or a distillation saying it replaces the user's or a lead's memory
// isn't applied: both stay live, the answer says which it was held beside,
// and an event records the disagreement. A person replaces anything, and
// anyone replaces what is no more trusted than they are.
func TestLessTrustedWritersCantReplaceAPersonsMemory(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	add := func(author, title, supersedes string) memory.Memory {
		t.Helper()
		m, err := s.AddMemory(ctx, memory.Memory{Project: "pawly", Kind: memory.KindDecision, Title: title,
			Author: author, SupersedesID: supersedes})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, protected := range []string{memory.AuthorUser, memory.AuthorLead} {
		for _, writer := range []string{memory.AuthorAgent, memory.AuthorDistilled} {
			old := add(protected, "Postgres, not SQLite ("+protected+")", "")
			m := add(writer, "SQLite after all ("+writer+")", old.ID)
			if m.HeldSupersede != old.ID || m.SupersedesID != "" {
				t.Errorf("%s over %s: held %q, supersedes %q; want held %s and nothing superseded", writer, protected, m.HeldSupersede, m.SupersedesID, old.ID)
			}
			if got, _ := s.Memory(ctx, "pawly", old.ID); !got.Live() {
				t.Errorf("%s over %s: the %s's memory stopped being live", writer, protected, protected)
			}
			if got, _ := s.Memory(ctx, "pawly", m.ID); !got.Live() || got.Author != writer || got.HeldSupersede != "" {
				t.Errorf("%s over %s: the new memory reads back as %+v", writer, protected, got)
			}
		}
	}
	events, err := s.Events(ctx, "pawly", memory.EventFilter{Types: []string{memory.EventSupersedeHeld}})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 4 {
		t.Fatalf("%d held events, want 4", len(events))
	}
	var payload map[string]string
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil || payload["kept"] == "" || payload["memory"] == "" || payload["keptAuthor"] == "" {
		t.Errorf("the held event says %s (%v)", events[0].Payload, err)
	}

	for _, c := range []struct{ old, writer string }{
		{memory.AuthorUser, memory.AuthorLead},
		{memory.AuthorLead, memory.AuthorUser},
		{memory.AuthorDistilled, memory.AuthorLead},
		{memory.AuthorAgent, memory.AuthorAgent},
		{memory.AuthorAgent, memory.AuthorDistilled},
		{memory.AuthorDistilled, memory.AuthorDistilled},
	} {
		old := add(c.old, "Old ("+c.old+")", "")
		m := add(c.writer, "New ("+c.writer+")", old.ID)
		if m.HeldSupersede != "" || m.SupersedesID != old.ID {
			t.Errorf("%s over %s was held", c.writer, c.old)
		}
		if got, _ := s.Memory(ctx, "pawly", old.ID); !got.Superseded {
			t.Errorf("%s over %s: the old memory is still live", c.writer, c.old)
		}
		// A rewrite is the rewriter's: it never takes the class of what it
		// replaced, so it can't promote anything.
		if m.Author != c.writer {
			t.Errorf("%s over %s: the rewrite is the %s's", c.writer, c.old, m.Author)
		}
	}

	// SupersedeMemory, consolidation's door, keeps the same rule.
	user := add(memory.AuthorUser, "Deploys go through staging", "")
	agent := add(memory.AuthorAgent, "Deploys go through staging, then prod", "")
	if err := s.SupersedeMemory(ctx, "pawly", user.ID, agent.ID); err == nil || !strings.Contains(err.Error(), "less trusted") {
		t.Errorf("an agent's memory superseded the user's through SupersedeMemory: %v", err)
	}
}

// Consolidation's exact merge doesn't fold a person's memory into an agent's
// restatement of it: the pair is left as a duplicate candidate.
func TestConsolidationKeepsAPersonsMemory(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	user, err := s.AddMemory(ctx, memory.Memory{Project: "pawly", Kind: memory.KindProject, Title: "Releases",
		Content: "Releases ship on Fridays.", Author: memory.AuthorUser})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMemory(ctx, memory.Memory{Project: "pawly", Kind: memory.KindProject, Title: "Releases",
		Content: "Releases ship on Fridays. Not before noon.", Author: memory.AuthorDistilled}); err != nil {
		t.Fatal(err)
	}
	pass, err := s.Consolidate(ctx, "pawly", memory.ConsolidateOptions{DecayAfter: -1})
	if err != nil {
		t.Fatal(err)
	}
	if pass.MemoriesSuperseded != 0 || pass.DuplicatesFound == 0 {
		t.Errorf("the pass superseded %d and found %d duplicates; want 0 and the pair as a candidate", pass.MemoriesSuperseded, pass.DuplicatesFound)
	}
	if got, _ := s.Memory(ctx, "pawly", user.ID); !got.Live() {
		t.Error("the user's memory was merged into a distilled one")
	}
}

// Who wrote it orders memories of the same standing, and nudges a search: a
// person's word comes before an agent's and a distillation's.
func TestAuthorRanksMemories(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	var ids []string
	for _, author := range []string{memory.AuthorDistilled, memory.AuthorAgent, memory.AuthorLead, memory.AuthorUser} {
		m, err := s.AddMemory(ctx, memory.Memory{Project: "pawly", Kind: memory.KindDecision, Importance: 4,
			Title: "Bundler choice is esbuild", Content: "esbuild bundles the renderer", Author: author})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	listed, err := s.Memories(ctx, "pawly", nil)
	if err != nil {
		t.Fatal(err)
	}
	var authors []string
	for _, m := range listed {
		authors = append(authors, m.Author)
	}
	if strings.Join(authors, ",") != "user,lead,agent,distilled" {
		t.Errorf("listed by %v, want the user's first and the distilled last", authors)
	}
}

// In a search, who wrote a memory settles rows bm25 left next to each other:
// a person's word overtakes a distillation's a place or two ahead of it, and
// no further.
func TestAuthorNudgesSearch(t *testing.T) {
	at := time.Now()
	var pool []memory.Memory
	for i := range 40 {
		pool = append(pool, memory.Memory{ID: fmt.Sprintf("m%02d", i), Kind: memory.KindDecision, Importance: 3,
			CreatedAt: at, Author: memory.AuthorAgent})
	}
	pool[10].Author, pool[11].Author = memory.AuthorDistilled, memory.AuthorUser
	pool[30].Author = memory.AuthorUser
	got := memory.Rerank(memory.Results{Memories: pool}, 40).Memories
	pos := map[string]int{}
	for i, m := range got {
		pos[m.ID] = i
	}
	if pos["m11"] > pos["m10"] {
		t.Errorf("the user's m11 ranks %d, behind the distilled m10 at %d", pos["m11"], pos["m10"])
	}
	if pos["m30"] < 25 {
		t.Errorf("the user's m30 jumped to %d: authorship is a nudge, not a trump", pos["m30"])
	}
}
