package timeline

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

func bash(command, output, status string) api.ChatTool {
	return api.ChatTool{Name: "Bash", Kind: "execute", Command: command, Title: command, Output: output, Status: status}
}

func edit(path, before, after string) api.ChatTool {
	return api.ChatTool{Name: "Edit", Kind: "edit", Status: "completed", Paths: []string{path}, Diffs: []api.ChatDiff{{Path: path, OldText: before, NewText: after}}}
}

func markLine(m api.ReplayMark) string {
	return strings.TrimSpace(fmt.Sprintf("%s@%d %s %s", m.Kind, m.At/60_000, m.Title, m.Ref))
}

func TestIndexMarksWhatThereIsToJumpTo(t *testing.T) {
	t.Parallel()
	s := &session{}
	s.user("Fix the footer", 0)
	s.item(api.ChatItem{Kind: "thought", Text: "hm"}, 1, 1)
	s.item(api.ChatItem{Kind: "assistant", Text: "Looking."}, 1, 1)
	s.tool(bash("go test ./...", "FAIL", "failed"), 2, 3)
	s.tool(api.ChatTool{Name: "Read", Kind: "read", Status: "failed", Paths: []string{"gone.go"}}, 3, 3)
	s.tool(edit("/workspace/footer.go", "a\n", "b\nc\n"), 4, 4)
	s.tool(bash("git add -A && git commit -m 'fix: footer'", "[work 1a2b3c4] fix: footer\n 1 file changed", "completed"), 5, 5)
	s.item(api.ChatItem{Kind: "permission", Permission: &api.ChatPermission{Title: "Run rm?", Outcome: "ok", Options: []api.ChatPermissionOption{{ID: "ok", Name: "Allow"}}}}, 6, 7)
	s.item(api.ChatItem{Kind: "permission", Permission: &api.ChatPermission{Title: "Never seen", Outcome: "ok", AutoApproved: true}}, 7, 7)
	s.tool(bash("agentbox pr create --title x", "https://github.com/acme/site/pull/12", "completed"), 8, 9)
	s.item(api.ChatItem{Kind: "user", Text: "woke by itself", Woken: true}, 10, 10)

	r := Index(Run{
		Items:     s.items,
		Roots:     []string{"/workspace", ""},
		PR:        &api.PullRequest{Number: 12, Title: "Footer"},
		Questions: []Question{{Text: "Blue or green?", Answer: "Green", Asked: at(5.5), Answered: at(5.9)}, {Text: "Anyone?", Asked: at(9.5)}},
		Commits: []Commit{
			{SHA: "0000000aaaa", Subject: "before it started", At: at(-60)},
			{SHA: "1a2b3c4d5e6f", Subject: "fix: footer", At: at(5), Files: []Change{{Path: "footer.go", Added: 2, Removed: 1}, {Path: "gen.go", Added: 9}}},
			{SHA: "feedbee", Subject: "made by a script", At: at(9.2)},
		},
		Media: []api.MediaItem{
			{ID: "note", Kind: "note", CreatedAt: at(1)},
			{ID: "late", Kind: "recording", CreatedAt: at(9), Meta: api.MediaMeta{Duration: 120}},
			{ID: "early", Kind: "screenshot", CreatedAt: at(2)},
		},
	})
	var got []string
	for _, m := range r.Marks {
		got = append(got, markLine(m))
	}
	want := []string{
		"turn@0 Fix the footer", "failed@3 go test ./...", "commit@5 fix: footer 1a2b3c4", "question@5 Blue or green?", "answer@5 Green",
		"question@6 Run rm?", "answer@7 Allow", "pr@9 Footer 12", "commit@9 made by a script feedbee", "question@9 Anyone?",
	}
	if !slices.Equal(got, want) {
		t.Errorf("marks:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if want := []string{"task", "message", "test", "read", "edit", "run", "question", "pr"}; !slices.Equal(r.Kinds, want) {
		t.Errorf("kinds %v, want %v", r.Kinds, want)
	}
	if len(r.Media) != 2 || r.Media[0].ID != "early" {
		t.Errorf("media %v", r.Media)
	}
	if !r.Start.Equal(at(0)) || !r.End.Equal(at(11)) {
		t.Errorf("from %v to %v", r.Start, r.End)
	}
	if !slices.Equal(r.Files, []string{"footer.go", "gen.go"}) {
		t.Errorf("files %v", r.Files)
	}
	if last := r.Changes[len(r.Changes)-1]; last.File != 1 || last.Added != 9 {
		t.Errorf("last change %+v", last)
	}
}

// A commit rebased or amended since is on the branch under another hash.
func TestARewrittenCommitIsMarkedOnce(t *testing.T) {
	t.Parallel()
	s := (&session{}).user("go", 0)
	s.tool(bash("git commit -m wip", "[b 1111111] wip", "completed"), 1, 1)
	s.tool(bash("git commit --amend --no-edit", "[b 2222222] wip", "completed"), 2, 2)
	got := markCommits(Moments(s.items), []Commit{{SHA: "9999999", Subject: "wip", At: at(1), Files: []Change{{Path: "a"}}}})
	if len(got) != 2 || got[0].SHA != "1111111" || len(got[1].Files) != 1 {
		t.Errorf("commits %+v", got)
	}
}

// What a command changed shows only in git: each turn's checkpoint adds it,
// and takes back what isn't there any more.
func TestChangesFollowTheChatAndGit(t *testing.T) {
	t.Parallel()
	s := (&session{}).user("go", 0)
	s.tool(edit("/workspace/a.go", "", "1\n2\n"), 1, 1)
	s.tool(edit("/workspace/b.go", "", "1\n"), 2, 2)
	s.tool(edit("/tmp/notes.md", "", "1\n"), 2, 2)
	failed := edit("/workspace/c.go", "", "1\n")
	failed.Status = "failed"
	s.tool(failed, 3, 3)
	files, changes := changes(Moments(s.items), nil, []Checkpoint{{At: at(5), Files: []Change{{Path: "a.go", Added: 2}, {Path: "gen.go", Added: 7}}}}, []string{"/workspace"},
		func(t time.Time) int64 { return t.Sub(t0).Milliseconds() })
	if !slices.Equal(files, []string{"a.go", "b.go", "gen.go"}) {
		t.Fatalf("files %v", files)
	}
	want := []api.ReplayChange{
		{At: 60_000, File: 0, Added: 2},
		{At: 120_000, File: 1, Added: 1},
		{At: 300_000, File: 2, Added: 7},
		{At: 300_000, File: 1, Gone: true},
	}
	if !slices.Equal(changes, want) {
		t.Errorf("changes %+v, want %+v", changes, want)
	}
}

func TestPages(t *testing.T) {
	t.Parallel()
	items := longRun(250, 200)
	r := Index(Run{Items: items})
	if len(r.Pages) != 3 || r.PageSize != PageSize {
		t.Fatalf("%d pages of %d", len(r.Pages), r.PageSize)
	}
	n := 0
	for p := range 4 {
		page := Page(items, p)
		for i, m := range page.Moments {
			if m.Kind != r.Kinds[p*PageSize+i] {
				t.Fatalf("page %d moment %d is %s, the index says %s", p, i, m.Kind, r.Kinds[p*PageSize+i])
			}
		}
		n += len(page.Moments)
	}
	if n != len(r.Times) || n != 250 {
		t.Errorf("%d moments in the pages, %d in the index", n, len(r.Times))
	}
	if got := Page(items, 1<<40); len(got.Moments) != 0 {
		t.Errorf("a page past the end has %d moments", len(got.Moments))
	}
	// A call that ends changes its own page and no other.
	items[120].UpdatedAt = items[120].UpdatedAt.Add(time.Second)
	after := Index(Run{Items: items}).Pages
	if after[0] != r.Pages[0] || after[1] == r.Pages[1] || after[2] != r.Pages[2] {
		t.Errorf("pages %v, then %v", r.Pages, after)
	}
}

func TestAnEmptyRun(t *testing.T) {
	t.Parallel()
	r := Index(Run{})
	if r.Times == nil || r.Marks == nil || r.Files == nil || r.Changes == nil || r.Pages == nil || r.Media == nil {
		t.Errorf("an empty run has a list that is null: %+v", r)
	}
	if got := Page(nil, 0); got.Moments == nil {
		t.Error("an empty page's moments are null")
	}
}

// longRun is n items as a busy agent leaves them: mostly commands with size
// bytes of output, an edit in five, a message in ten.
func longRun(n, size int) []api.ChatItem {
	s := &session{}
	out := strings.Repeat("ok   agentbox/internal/state 1.2s\n", size/34+1)
	before := strings.Repeat("a line that stays as it is\n", size/50)
	for i := range n {
		at := float64(i) / 10
		switch {
		case i%500 == 0:
			s.user(fmt.Sprintf("message %d", i), at)
		case i%10 == 0:
			s.item(api.ChatItem{Kind: "assistant", Text: "Now the **next** part."}, at, at)
		case i%5 == 0:
			s.tool(edit(fmt.Sprintf("/workspace/f%d.go", i%300), before, before+"one more\n"), at, at)
		default:
			s.tool(bash("go vet ./...", out, "completed"), at, at+0.05)
		}
	}
	return s.items
}

func BenchmarkIndex(b *testing.B) {
	items := longRun(7000, 4000)
	for b.Loop() {
		Index(Run{Items: items, Roots: []string{"/workspace"}})
	}
}
