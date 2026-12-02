package state_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/state"
)

// Global instructions are saved trimmed, refused over the limit with a
// message that says by how much, and cleared by empty text.
func TestGlobalInstructions(t *testing.T) {
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()

	if text, at, err := st.GlobalInstructions(ctx); err != nil || text != "" || !at.IsZero() {
		t.Fatalf("GlobalInstructions() before any = %q, %v, %v; want none", text, at, err)
	}
	if err := st.SetGlobalInstructions(ctx, "\r\nAsk before adding a dependency.\r\n\n"); err != nil {
		t.Fatal(err)
	}
	text, at, err := st.GlobalInstructions(ctx)
	if err != nil || text != "Ask before adding a dependency." || at.IsZero() {
		t.Fatalf("GlobalInstructions() = %q, %v, %v", text, at, err)
	}

	// Characters, not bytes: "é" is two bytes and one character.
	if err := st.SetGlobalInstructions(ctx, strings.Repeat("é", state.MaxGlobalInstructions)); err != nil {
		t.Errorf("SetGlobalInstructions() at the limit: %v", err)
	}
	err = st.SetGlobalInstructions(ctx, strings.Repeat("a", state.MaxGlobalInstructions+5))
	if err == nil || !strings.Contains(err.Error(), "the limit is 4000") || !strings.Contains(err.Error(), "cut 5") {
		t.Errorf("SetGlobalInstructions() over the limit = %v, want it refused saying by how much", err)
	}
	if text, _, _ := st.GlobalInstructions(ctx); text != strings.Repeat("é", state.MaxGlobalInstructions) {
		t.Error("a refused save changed the instructions")
	}

	if err := st.SetGlobalInstructions(ctx, "  \n"); err != nil {
		t.Fatal(err)
	}
	if text, at, err := st.GlobalInstructions(ctx); err != nil || text != "" || !at.IsZero() {
		t.Errorf("GlobalInstructions() after clearing = %q, %v, %v; want none", text, at, err)
	}
}
