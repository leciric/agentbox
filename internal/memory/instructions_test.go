package memory_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"agentbox/internal/memory"
)

func addMemory(t *testing.T, s *memory.Store, m memory.Memory) memory.Memory {
	t.Helper()
	out, err := s.AddMemory(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func instructionTitles(t *testing.T, s *memory.Store, project string) ([]string, int) {
	t.Helper()
	got, more, err := s.Instructions(context.Background(), project)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, m := range got {
		titles = append(titles, m.Title)
	}
	return titles, more
}

// A project's lead follows its own instructions and those for every project,
// never another project's, and nothing of any other kind.
func TestInstructionsAreTheProjectsAndEveryProjects(t *testing.T) {
	s := open(t)
	addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindInstruction, Title: "Always merge my PRs", Importance: 4})
	addGlobal(t, s, memory.Memory{Kind: memory.KindInstruction, Title: "One agent at a time", Importance: 4})
	addMemory(t, s, memory.Memory{Project: "other", Kind: memory.KindInstruction, Title: "Use the work account", Importance: 4})
	addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindDecision, Title: "Postgres over SQLite", Importance: 5})

	titles, more := instructionTitles(t, s, "pawly")
	if strings.Join(titles, "|") != "One agent at a time|Always merge my PRs" || more != 0 {
		t.Fatalf("pawly's instructions are %q (+%d): want its own and the global one, newest first", titles, more)
	}
}

// Superseding an instruction swaps it for its replacement; resolving one, or
// deleting it, takes it out.
func TestInstructionsLeaveWhenSupersededOrResolved(t *testing.T) {
	s, ctx := open(t), context.Background()
	merge := addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindInstruction, Title: "Always merge my PRs"})
	addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindInstruction, Title: "Never merge my PRs", SupersedesID: merge.ID})
	review := addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindInstruction, Title: "Review the API before the UI"})
	account := addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindInstruction, Title: "Use the default account"})
	if _, err := s.ResolveMemory(ctx, "pawly", review.ID, "the user dropped it"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMemory(ctx, "pawly", account.ID); err != nil {
		t.Fatal(err)
	}
	if titles, _ := instructionTitles(t, s, "pawly"); strings.Join(titles, "|") != "Never merge my PRs" {
		t.Fatalf("instructions are %q: want only the replacement", titles)
	}
}

// The brief carries at most MaxInstructions, the most important first and
// then the newest, and says how many it left out.
func TestInstructionsAreCapped(t *testing.T) {
	s := open(t)
	addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindInstruction, Title: "important", Importance: 5})
	for i := range memory.MaxInstructions + 2 {
		addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindInstruction, Title: fmt.Sprintf("ordinary %d", i)})
	}
	titles, more := instructionTitles(t, s, "pawly")
	if len(titles) != memory.MaxInstructions || more != 3 {
		t.Fatalf("got %d (+%d): want %d and 3 more", len(titles), more, memory.MaxInstructions)
	}
	if titles[0] != "important" || titles[1] != fmt.Sprintf("ordinary %d", memory.MaxInstructions+1) {
		t.Fatalf("order is %q: want the important one, then the newest", titles)
	}
}

// An instruction is the lead's: an agent's context never carries one, from
// the project or from every project, even when its query matches it.
func TestContextLeavesInstructionsOut(t *testing.T) {
	s, ctx := open(t), context.Background()
	fill(t, s, "pawly")
	addMemory(t, s, memory.Memory{Project: "pawly", Kind: memory.KindInstruction, Title: "Always merge pagination PRs", Importance: 5})
	addGlobal(t, s, memory.Memory{Kind: memory.KindInstruction, Title: "Pagination agents run on Sonnet", Importance: 5})
	built, err := s.BuildContext(ctx, memory.ContextRequest{Project: "pawly", Query: "pagination", Budget: memory.MaxBudgetTokens})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(built.Text, "Always merge") || strings.Contains(built.Text, "run on Sonnet") {
		t.Fatalf("the context carries an instruction:\n%s", built.Text)
	}
}
