package cli

import (
	"strings"
	"testing"

	"agentbox/internal/api"
)

func TestDescribeRememberedHintsSimilar(t *testing.T) {
	m := api.Memory{ID: "mem_new", Similar: []api.SimilarMemory{{ID: "mem_a", Title: "A"}, {ID: "mem_b", Title: "B"}}}
	got := describeRemembered(m, "")
	want := "Similar memories already exist: mem_a (A); mem_b (B) — pass supersedes if this replaces one."
	if !strings.Contains(got, want) || !strings.HasPrefix(got, "Remembered as mem_new.") {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(describeRemembered(api.Memory{ID: "x"}, ""), "Similar") {
		t.Fatal("hint without matches")
	}
}
