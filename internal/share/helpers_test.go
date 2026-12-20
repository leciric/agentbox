package share

import (
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

func TestFileNameIsSafe(t *testing.T) {
	t.Parallel()
	got := FileName("my web/app", "agent 01:é")
	if got != "my-web-app-agent-01--.html" {
		t.Errorf("FileName = %q", got)
	}
	if strings.ContainsAny(FileName("../x", `a\b`), `/\`) {
		t.Error("a path separator survived")
	}
}

func TestAINames(t *testing.T) {
	t.Parallel()
	for ai, want := range map[string]string{"": "Claude Code", "claude": "Claude Code", "codex": "Codex", "opencode": "OpenCode", "cursor": "Cursor", "gemini": "Gemini CLI", "copilot": "GitHub Copilot CLI", "newtool": "newtool"} {
		if got := aiName(ai); got != want {
			t.Errorf("aiName(%q) = %q, want %q", ai, got, want)
		}
	}
}

func TestDurationAndOffset(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		42 * time.Second:               "42s",
		7*time.Minute + 20*time.Second: "7m",
		time.Hour:                      "1h",
		80 * time.Minute:               "1h 20m",
	} {
		if got := duration(d); got != want {
			t.Errorf("duration(%v) = %q, want %q", d, got, want)
		}
	}
	for d, want := range map[time.Duration]string{
		-time.Second:                   "0:00",
		0:                              "0:00",
		12*time.Minute + 4*time.Second: "12:04",
		time.Hour + 2*time.Minute + 9*time.Second: "1:02:09",
	} {
		if got := offset(d); got != want {
			t.Errorf("offset(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestTextHelpers(t *testing.T) {
	t.Parallel()
	if plural(1, "step", "steps") != "step" || plural(2, "step", "steps") != "steps" {
		t.Error("plural")
	}
	if or("", "x") != "x" || or("y", "x") != "y" {
		t.Error("or")
	}
	if got := firstLine("  one\ntwo"); got != "one" {
		t.Errorf("firstLine = %q", got)
	}
	if got := firstLine(strings.Repeat("é", 200)); len([]rune(got)) != 121 || !strings.HasSuffix(got, "…") {
		t.Errorf("a long line wasn't cut: %d runes", len([]rune(got)))
	}
	long := strings.Repeat("ü", maxMessageRunes+50)
	if got := clip(long); !strings.HasSuffix(got, "…") || len([]rune(got)) != maxMessageRunes+1 {
		t.Errorf("clip = %d runes", len([]rune(got)))
	}
	if clip("short") != "short" {
		t.Error("clip changed a short text")
	}
}

func TestEditedPathsDedupes(t *testing.T) {
	t.Parallel()
	tl := api.Timeline{Steps: []api.TimelineStep{
		{Kind: api.TimelineKindEdit, Paths: []string{"a.go", "b.go"}},
		{Kind: api.TimelineKindRead, Paths: []string{"c.go"}},
		{Kind: api.TimelineKindEdit, Paths: []string{"a.go", "d.go"}},
	}}
	got := EditedPaths(tl)
	if len(got) != 3 || got[0].Path != "a.go" || got[1].Path != "b.go" || got[2].Path != "d.go" {
		t.Errorf("EditedPaths = %+v", got)
	}
	if EditedPaths(api.Timeline{}) != nil {
		t.Error("an empty timeline named paths")
	}
}
