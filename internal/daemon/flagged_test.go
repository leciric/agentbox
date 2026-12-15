package daemon

import (
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
)

func TestFlagged(t *testing.T) {
	got := flagged([]gitrepo.ChangedFile{
		{Path: "main.go"},
		{Path: ".claude/settings.json", Added: true},
		{Path: ".github/workflows/ci.yml"},
	})
	if len(got) != 2 || got[0].Path != ".claude/settings.json" || !got[0].Added || got[0].Kind != "ai-tool" || got[1].Kind != "ci" || got[1].Added {
		t.Fatalf("flagged = %+v", got)
	}
	notice := finishNotice(api.AgentEvent{Agent: "a-1", Flagged: got})
	for _, want := range []string{"AI Hulud", ".claude/settings.json (added)", ".github/workflows/ci.yml (changed)", "justifies"} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice lacks %q:\n%s", want, notice)
		}
	}
	if n := finishNotice(api.AgentEvent{Agent: "a-1"}); strings.Contains(n, "AI Hulud") {
		t.Errorf("a finish with nothing flagged warns: %s", n)
	}
}
