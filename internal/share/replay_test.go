package share

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/timeline"
)

func sampleReplay(secret string) (Run, timeline.Run) {
	t0 := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	n := 0
	item := func(it api.ChatItem, min int) api.ChatItem {
		n++
		it.ID, it.CreatedAt, it.UpdatedAt = string(rune('a'+n)), t0.Add(time.Duration(min)*time.Minute), t0.Add(time.Duration(min)*time.Minute+20*time.Second)
		return it
	}
	// Commands and lines long enough that cutting them to length goes
	// through the middle of the secret in each.
	long := strings.Repeat("x", maxReplayCommand-10) + " " + secret + " tail"
	line := strings.Repeat("y", 190) + " " + secret
	return Run{Project: "site", Agent: "agent-7", AI: "claude", Exported: t0.Add(24 * time.Hour)}, timeline.Run{
		Roots: []string{"/workspace"},
		Items: []api.ChatItem{
			item(api.ChatItem{Kind: "user", Text: "Fix the footer </script><script>alert(1)</script>"}, 0),
			item(api.ChatItem{Kind: "assistant", Text: "I'll read `/home/lint/notes` with **" + secret + "**."}, 1),
			item(api.ChatItem{Kind: "tool", Tool: &api.ChatTool{Kind: "execute", Command: long, Output: "TOKEN=" + secret + "\n" + strings.Repeat("z", maxReplayOutput-8), Status: "failed"}}, 2),
			item(api.ChatItem{Kind: "tool", Tool: &api.ChatTool{Kind: "edit", Status: "completed", Paths: []string{"/workspace/footer.go"}, Diffs: []api.ChatDiff{{Path: "/workspace/footer.go", OldText: "a\n", NewText: line + "\n"}}}}, 3),
			item(api.ChatItem{Kind: "permission", Permission: &api.ChatPermission{
				Title: "Run deploy", Detail: "deploy --key " + secret, Outcome: "always:" + secret,
				Options: []api.ChatPermissionOption{{ID: "once", Name: "Allow"}, {ID: "always:" + secret, Name: "Always allow deploy --key " + secret}},
			}}, 4),
			item(api.ChatItem{Kind: "permission", Permission: &api.ChatPermission{Title: "Run it again", Outcome: "gone:" + secret}}, 5),
		},
		Questions: []timeline.Question{{Text: "Use " + secret + "?", Answer: "No, not " + secret, Asked: t0.Add(4 * time.Minute), Answered: t0.Add(5 * time.Minute)}},
		Commits:   []timeline.Commit{{SHA: "abcdef1234", Subject: "add " + secret, At: t0.Add(6 * time.Minute), Files: []timeline.Change{{Path: "gen/" + secret, Added: 3}}}},
		Media:     []api.MediaItem{{ID: "m", Kind: "screenshot", Name: "after " + secret, Path: "/home/lint/m.png", CreatedAt: t0.Add(7 * time.Minute)}},
	}
}

func TestReplayIsSelfContainedAndRedacted(t *testing.T) {
	const secret = "hunter2-but-longer"
	run, what := sampleReplay(secret)
	var b bytes.Buffer
	if err := WriteReplay(&b, run, what, Options{Redactor: NewRedactor([]string{secret}, nil, "/home/lint"), Picture: generatedPicture}); err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("REPLAY_PAGE"); out != "" {
		_ = os.WriteFile(out, b.Bytes(), 0o644)
	}
	page := b.String()
	if loads := regexp.MustCompile(`(?i)\b(src|srcset|poster|data|href)\s*=\s*"(https?:)?//`).FindAllString(page, -1); len(loads) != 1 { // the footer's link
		t.Errorf("the page loads %v", loads)
	}
	// Not even its first half, where something was cut to length.
	if strings.Contains(page, "hunter2") || strings.Contains(page, "but-longer") || strings.Contains(page, "/home/lint") {
		t.Error("the page has what should have been redacted")
	}
	if strings.Contains(page, "<script>alert") {
		t.Error("the chat's words are markup in the page")
	}
	for _, want := range []string{"data:image/png;base64,", "footer.go", `"kind":"failed"`, `"kind":"answer"`, `"kind":"commit"`, "Made with", Repo} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if !strings.Contains(page, "Always allow deploy --key [redacted]") {
		t.Error("the page lacks the option the permission was answered with")
	}
	if what.Items[4].Permission.Options[1].Name != "Always allow deploy --key "+secret || what.Items[1].Text == "" || !strings.Contains(what.Items[2].Tool.Command, secret) {
		t.Error("redacting the page changed the chat's own items")
	}
}
