package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
	"agentbox/internal/testutil"
)

func replayAgent(t *testing.T, d testDaemon, branch, worktree string) state.Agent {
	t.Helper()
	a := state.Agent{
		Project: "hello-stack", Name: "agent-08", Instance: "ab-hello-stack-agent-08", AI: "claude", Branch: branch,
		Worktree: worktree, Status: state.AgentReady, CreatedAt: time.Now(), Interface: state.InterfaceChat,
	}
	if err := d.srv.store.AddAgent(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	return a
}

func saveItems(t *testing.T, d testDaemon, a state.Agent, items []api.ChatItem) {
	t.Helper()
	rows := make([]state.ChatItem, len(items))
	for i, it := range items {
		data, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		rows[i] = state.ChatItem{ID: it.ID, Position: int64(i), Data: data}
	}
	if err := d.srv.store.SaveChatItems(context.Background(), a.Project, a.Name, rows); err != nil {
		t.Fatal(err)
	}
}

// A run is replayed from its chat, its questions, its branch and its turns'
// checkpoints, and from what is left of them once the agent is a past one.
func TestAgentReplay(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=a", "-c", "user.email=a@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	base := git("rev-parse", "HEAD")
	worktree := filepath.Join(t.TempDir(), "wt")
	git("worktree", "add", "-q", "-b", "agentbox/agent-08", worktree)
	repo, main := worktree, repo
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(worktree, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("footer.txt", "one\ntwo\n")
	git("add", "-A")
	git("commit", "-qm", "fix: footer")
	sha := git("rev-parse", "HEAD")
	// A checkpoint as the agent's turn ending leaves one: what isn't
	// committed yet, as a commit on top of the branch.
	write("generated.txt", "a\nb\nc\n")
	git("add", "-A")
	checkpoint := git("commit-tree", git("write-tree"), "-p", sha, "-m", "turn 1")
	git("reset", "-q")

	a := replayAgent(t, d, "agentbox/agent-08", worktree)
	if err := d.srv.store.SetAgentBaseCommit(ctx, a.Project, a.Name, base); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	saveItems(t, d, a, []api.ChatItem{
		{ID: "u1", Turn: "u1", Kind: "user", Text: "Fix the footer", Result: &api.ChatTurnResult{State: "done"}, CreatedAt: t0, UpdatedAt: t0},
		{ID: "t1", Turn: "u1", Kind: "tool", Tool: &api.ChatTool{Kind: "execute", Command: "make", Status: "failed", Output: "boom"}, CreatedAt: at(1), UpdatedAt: at(2)},
		{ID: "a1", Turn: "u1", Kind: "assistant", Text: "The footer is fixed.", CreatedAt: at(3), UpdatedAt: at(3)},
	})
	if err := d.srv.store.AddQuestion(ctx, state.Question{ID: "q1", Project: a.Project, Agent: a.Name, Text: "Which footer?", Status: state.QuestionAnswered, Answer: "The site's", AnsweredBy: "user", CreatedAt: at(1), AnsweredAt: at(2)}); err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.SaveCheckpoint(ctx, state.Checkpoint{Project: a.Project, Agent: a.Name, ID: "turn-1", Kind: state.CheckpointTurn, Turn: "u1", Number: 1, Ref: "x", Commit: checkpoint, Head: sha, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	check := func(past bool) {
		t.Helper()
		r, err := d.client.AgentReplay(ctx, a.Ref())
		if err != nil {
			t.Fatal(err)
		}
		marks := ""
		for _, m := range r.Marks {
			marks += m.Kind + ":" + m.Title + "\n"
		}
		for _, want := range []string{"turn:Fix the footer\n", "failed:make\n", "question:Which footer?\n", "answer:The site's\n", "commit:fix: footer\n"} {
			if !strings.Contains(marks, want) {
				t.Errorf("past %v: no mark %q in\n%s", past, want, marks)
			}
		}
		want := []string{"footer.txt", "generated.txt"}
		if past {
			want = want[:1] // its checkpoints went with it
		}
		if fmt.Sprint(r.Files) != fmt.Sprint(want) {
			t.Errorf("past %v: files %v, want %v", past, r.Files, want)
		}
		page, err := d.client.AgentReplayPage(ctx, a.Ref(), 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Moments) != 3 || page.Moments[1].Output != "boom" || page.Moments[1].Took != 60_000 {
			t.Errorf("past %v: moments %+v", past, page.Moments)
		}
		html, err := d.client.AgentShareReplay(ctx, a.Ref())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(html, "The footer is fixed.") || !strings.Contains(html, "AgentBox replay") {
			t.Errorf("past %v: the page to share isn't the run", past)
		}
	}
	check(false)
	a, err := d.srv.store.Agent(ctx, a.Project, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	repo = main
	git("worktree", "remove", "--force", worktree)
	if err := d.srv.store.ArchiveAgent(ctx, a, "", state.ArchivedPR{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	check(true)
}

// An open replay reads its index again every few seconds while the agent
// works: it must neither wait for GitHub nor ask it something each time.
func TestReplayDoesNotAskGitHubEachTime(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, repo)
	// A GitHub that takes the question and doesn't answer.
	var asked atomic.Int32
	release := make(chan struct{})
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(gh.Close)
	t.Cleanup(func() { close(release) })
	d.setGitHub(t, gh.URL)

	testutil.Git(t, repo, "branch", "agentbox/agent-08", "HEAD")
	a := replayAgent(t, d, "agentbox/agent-08", "")
	now := time.Now()
	saveItems(t, d, a, []api.ChatItem{{ID: "u1", Turn: "u1", Kind: "user", Text: "Go", CreatedAt: now, UpdatedAt: now}})
	const reads = 12
	for range reads {
		if _, err := d.client.AgentReplay(ctx, a.Ref()); err != nil {
			t.Fatalf("a replay waits for GitHub: %v", err)
		}
	}
	// The project's one read of its pull requests, behind the answer.
	if n := asked.Load(); n >= reads {
		t.Errorf("%d reads of a replay asked GitHub %d times", reads, n)
	}
}

// A past agent's long run: its tool output is compressed, its index stays
// small, and a page of it is as whole as the chat shows it.
func TestReplayOfALongPackedRun(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: d.fixtureRepo(t, "hello-stack")}); err != nil {
		t.Fatal(err)
	}
	a := replayAgent(t, d, "agentbox/agent-08", "")
	const n = 7000
	rnd := rand.New(rand.NewSource(1))
	text := func(size int) string {
		b := make([]byte, 0, size+8)
		for len(b) < size {
			b = append(fmt.Appendf(b, "%x", rnd.Int63()), "\n abcdef"[rnd.Intn(8)])
		}
		return string(b)
	}
	t0 := time.Now().Add(-10 * time.Hour).UTC()
	items := make([]api.ChatItem, n)
	outputs := make([]string, n)
	for i := range items {
		it := api.ChatItem{ID: fmt.Sprintf("i%d", i), Turn: "i0", CreatedAt: t0.Add(time.Duration(i) * 4 * time.Second)}
		it.UpdatedAt = it.CreatedAt.Add(time.Second)
		switch {
		case i == 0:
			it.Kind, it.Text, it.Result = "user", "Do it all", &api.ChatTurnResult{State: "done"}
		case i%10 == 0:
			it.Kind, it.Text = "assistant", text(400)
		case i%5 == 0:
			before := text(6000)
			it.Kind, it.Tool = "tool", &api.ChatTool{Kind: "edit", Status: "completed", Paths: []string{"/workspace/a.go"}, Diffs: []api.ChatDiff{{Path: "/workspace/a.go", OldText: before, NewText: before + "more\n"}}}
		default:
			outputs[i] = strings.TrimSpace(text(3500))
			it.Kind, it.Tool = "tool", &api.ChatTool{Kind: "execute", Command: "go vet ./...", Status: "completed", Output: outputs[i]}
		}
		items[i] = it
	}
	saveItems(t, d, a, items)
	if err := d.srv.store.ArchiveAgent(ctx, a, "", state.ArchivedPR{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	past, err := d.srv.store.ChatsToPack(ctx, time.Now().Add(time.Hour))
	if err != nil || len(past) != 1 {
		t.Fatalf("%d chats to pack: %v", len(past), err)
	}
	packed, err := d.srv.store.PackChat(ctx, past[0], func(time.Duration) error { return nil })
	if err != nil || packed.Items < n/2 {
		t.Fatalf("packed %d items: %v", packed.Items, err)
	}
	start := time.Now()
	r, err := d.client.AgentReplay(ctx, a.Ref())
	if err != nil {
		t.Fatal(err)
	}
	opened := time.Since(start)
	start = time.Now()
	page, err := d.client.AgentReplayPage(ctx, a.Ref(), 42)
	if err != nil {
		t.Fatal(err)
	}
	paged := time.Since(start)
	size, _ := json.Marshal(r)
	pageSize, _ := json.Marshal(page)
	start = time.Now()
	html, err := d.client.AgentShareReplay(ctx, a.Ref())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d items, %d MB: index %d KB in %v, a page %d KB in %v, to share %d KB in %v", n, packed.Before>>20, len(size)>>10, opened, len(pageSize)>>10, paged, len(html)>>10, time.Since(start))
	if len(r.Times) != n || len(size) > 512<<10 {
		t.Errorf("the index has %d moments in %d KB", len(r.Times), len(size)>>10)
	}
	if got, want := page.Moments[1].Output, outputs[4201]; got != want {
		t.Errorf("a compressed command's output came back as %d bytes, want %d", len(got), len(want))
	}
}
