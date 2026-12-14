package memory_test

import (
	"slices"
	"testing"

	"agentbox/internal/memory"
)

func TestReplacementLoss(t *testing.T) {
	for _, c := range []struct {
		name, old, new string
		lost           []string
		held           bool
	}{
		{"nothing concrete", "The build is slow.", "The build is fast now.", nil, false},
		{"path kept", "See internal/agent/recap.go.", "Now in internal/agent/recap.go too.", nil, false},
		{"path lost", "See internal/agent/recap.go for it.", "It is done.", []string{"internal/agent/recap.go"}, true},
		{"url lost", "Docs at https://example.com/a/b.", "Docs moved.", []string{"https://example.com/a/b"}, true},
		{"error lost", "Fails with ECONNREFUSED on start.", "Fails on start.", []string{"ECONNREFUSED"}, true},
		{"one pr is not enough", "Fixed in #12.", "Fixed.", []string{"#12"}, false},
		{"three soft are", "Fixed in #12, #13 and v1.2.3.", "Fixed.", []string{"#12", "#13", "v1.2.3"}, true},
	} {
		lost, held := memory.ReplacementLoss(c.old, c.new)
		if !slices.Equal(lost, c.lost) || held != c.held {
			t.Errorf("%s: got %v held=%v, want %v held=%v", c.name, lost, held, c.lost, c.held)
		}
	}
}

func TestSupersedeHeldWhenTokensLost(t *testing.T) {
	s := open(t)
	ctx := t.Context()
	old, err := s.AddMemory(ctx, memory.Memory{Project: "p", Kind: memory.KindProject, Title: "Config", Content: "Lives in internal/cfg/load.go."})
	if err != nil {
		t.Fatal(err)
	}
	// Loses the path: written, but the old one stays live.
	held, err := s.AddMemory(ctx, memory.Memory{Project: "p", Kind: memory.KindProject, Title: "Config", Content: "Lives in a file.", SupersedesID: old.ID})
	if err != nil {
		t.Fatal(err)
	}
	if held.Loss == nil || !held.Loss.Held || held.SupersedesID != "" {
		t.Fatalf("want a held replacement, got %+v", held)
	}
	if got, _ := s.Memory(ctx, "p", old.ID); got.Superseded {
		t.Error("the old memory was superseded")
	}
	evs, _ := s.Events(ctx, "p", memory.EventFilter{Types: []string{memory.EventSupersedeLoss}})
	if len(evs) != 1 {
		t.Fatalf("%d loss events, want 1", len(evs))
	}
	// Keeping the path supersedes as before.
	ok, err := s.AddMemory(ctx, memory.Memory{Project: "p", Kind: memory.KindProject, Title: "Config", Content: "Now in internal/cfg/load.go and more.", SupersedesID: old.ID})
	if err != nil || ok.Loss != nil || ok.SupersedesID != old.ID {
		t.Fatalf("clean replacement: %+v, %v", ok, err)
	}
}
