package memory_test

import (
	"context"
	"testing"

	"agentbox/internal/memory"
)

func TestSimilarMemoriesFindsRestatementsAndSkipsOtherTopics(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	add := func(title, content string) memory.Memory {
		m, err := s.AddMemory(ctx, memory.Memory{Project: "p", Kind: memory.KindIssue, Title: title, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	names := add("Agent names restart at agent-01 once every agent is gone",
		"After the last agent is retired the next one is named agent-01 again, so branches and worktrees collide.")
	add("Chat previews overflow the sidebar", "A wide pre block widens the narrow sidebar column.")
	add("Agent names are reused as soon as an agent is retired", "Names come back at once, colliding with old branches.")

	probe := memory.Memory{Project: "p", Title: "Agent-name reuse bug unfixed",
		Content: "Once every agent is gone the names restart at agent-01 and collide with old branches and worktrees."}
	got, err := s.SimilarMemories(ctx, probe)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, m := range got {
		ids[m.ID] = true
	}
	if !ids[names.ID] {
		t.Fatalf("similar = %v, want the restated issue", got)
	}
	for _, m := range got {
		if m.Title == "Chat previews overflow the sidebar" {
			t.Fatalf("unrelated memory offered: %v", got)
		}
	}

	// The memory being replaced is not offered as a duplicate of its replacement.
	probe.SupersedesID = names.ID
	got, _ = s.SimilarMemories(ctx, probe)
	for _, m := range got {
		if m.ID == names.ID {
			t.Fatalf("superseded memory offered: %v", got)
		}
	}
	// Other projects' memories aren't offered.
	got, _ = s.SimilarMemories(ctx, memory.Memory{Project: "q", Title: probe.Title, Content: probe.Content})
	if len(got) != 0 {
		t.Fatalf("other project's memories offered: %v", got)
	}
}

func TestSimilarMemoriesCapsAtThree(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	for i := 0; i < 5; i++ {
		if _, err := s.AddMemory(ctx, memory.Memory{Project: "p", Title: "Deploys to staging fail on expired registry token",
			Content: "The registry token expires and the staging deploy fails."}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.SimilarMemories(ctx, memory.Memory{Project: "p", Title: "Staging deploys fail on expired registry token",
		Content: "Token expiry breaks the staging deploy."})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != memory.MaxSimilar {
		t.Fatalf("got %d, want %d", len(got), memory.MaxSimilar)
	}
}
