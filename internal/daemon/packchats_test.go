package daemon

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// packedPast is restoreFixture's agent destroyed, its chat with a tool call and
// a thought big enough to compress, and compressed by the daemon's own pass.
func packedPast(t *testing.T) (d testDaemon, a state.Agent, output string) {
	t.Helper()
	ctx := context.Background()
	d = startTestDaemon(t, t.TempDir(), recordingIncus, testConfig{instances: runningAgent01})
	_, a, _ = restoreFixture(t, d)
	// Made with no AI tool, which has no chat to open.
	if _, err := d.srv.store.DB().Exec(`UPDATE agents SET ai = 'claude', interface = 'chat' WHERE name = ?`, a.Name); err != nil {
		t.Fatal(err)
	}
	output = strings.Repeat("ok  the walrus test passed\n", 100)
	now := time.Now()
	var rows []state.ChatItem
	for i, it := range []api.ChatItem{
		{ID: "u1", Turn: "u1", Kind: "user", Text: "build the thing", Result: &api.ChatTurnResult{State: "completed", EndedAt: now}},
		{ID: "th", Turn: "u1", Kind: "thought", Text: strings.Repeat("hmm, what about this? ", 60)},
		{ID: "t1", Turn: "u1", Kind: "tool", Tool: &api.ChatTool{CallID: "c1", Name: "Bash", Title: "go test ./...", Kind: "execute", Status: "completed", Command: "go test ./...", Output: output}},
		{ID: "a1", Turn: "u1", Kind: "assistant", Text: "The narwhal page is built."},
	} {
		it.CreatedAt, it.UpdatedAt = now, now
		data, _ := json.Marshal(it)
		rows = append(rows, state.ChatItem{ID: it.ID, Position: int64(i), Data: data})
	}
	if err := d.srv.store.SaveChatItems(ctx, a.Project, a.Name, rows); err != nil {
		t.Fatal(err)
	}
	d.srv.chat.Forget(a.Ref())
	if err := d.client.DestroyAgent(ctx, a.Ref(), true, false, false); err != nil {
		t.Fatal(err)
	}
	d.srv.packChats(ctx, time.Now(), func(time.Duration) error { return nil })
	if n := packs(t, d); n != 0 {
		t.Fatalf("%d packs of an agent archived just now", n)
	}
	d.srv.packChats(ctx, time.Now().Add(packAfter+time.Minute), func(time.Duration) error { return nil })
	if n := packs(t, d); n != 1 {
		t.Fatalf("%d packs, want 1", n)
	}
	return d, a, output
}

func packs(t *testing.T, d testDaemon) (n int) {
	t.Helper()
	if err := d.srv.store.DB().QueryRow(`SELECT count(*) FROM chat_packs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// leadOf is the project's chat, which reads its agents through its own socket.
func leadOf(d testDaemon) *api.Client { return api.NewClient(d.srv.leadSocketPath("hello-stack")) }

func toolOutput(items []api.ChatItem) string {
	for _, it := range items {
		if it.ID == "t1" && it.Tool != nil {
			return it.Tool.Command + "|" + it.Tool.Output
		}
	}
	return "no such call"
}

// Everything that reads a past agent reads a compressed one the same: its chat
// opened in the app and by read_agent, one item of it, and search.
func TestReadingACompressedPastAgent(t *testing.T) {
	t.Parallel()
	d, a, output := packedPast(t)
	ctx := context.Background()
	want := "go test ./...|" + output
	thread, err := leadOf(d).AgentChat(ctx, a.Name) // read_agent's too
	if err != nil || toolOutput(thread.Items) != want {
		t.Fatalf("its chat has %.200s, %v", toolOutput(thread.Items), err)
	}
	past, err := d.srv.store.ArchivedAgentByName(ctx, a.Project, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	item, err := d.srv.chat.Item(state.Agent{Project: past.Project, Name: past.Name, AI: past.AI}, "t1")
	if err != nil || toolOutput([]api.ChatItem{item}) != want {
		t.Errorf("the item = %.200s, %v", toolOutput([]api.ChatItem{item}), err)
	}
	hits, _, err := d.srv.store.SearchChats(ctx, state.ChatSearch{Query: "narwhal", Archived: true})
	if err != nil || len(hits) != 1 || hits[0].ID != "a1" {
		t.Errorf("search = %+v, %v", hits, err)
	}
	if packs(t, d) != 1 {
		t.Error("reading it took it out of its pack")
	}
}

// A compressed past agent comes back with its whole chat, tells its new
// session the conversation, and can be forked from there.
func TestRestoreAndForkACompressedPastAgent(t *testing.T) {
	t.Parallel()
	d, a, output := packedPast(t)
	ctx := context.Background()
	as := func(table, ai, iface string) {
		t.Helper()
		if _, err := d.srv.store.DB().Exec(`UPDATE `+table+` SET ai = ?, interface = ? WHERE name = ?`, ai, iface, a.Name); err != nil {
			t.Fatal(err)
		}
	}
	as("archived_agents", "none", "cli") // no login to restore Claude Code with here
	if j := restore(t, d, a.Ref()); j.Status != api.JobSucceeded {
		t.Fatalf("restore = %s: %s", j.Status, j.Error)
	}
	as("agents", "claude", "chat")
	d.srv.chat.Forget(a.Ref())
	want := "go test ./...|" + output
	thread, err := leadOf(d).AgentChat(ctx, a.Name)
	if err != nil || toolOutput(thread.Items) != want || len(thread.Items) != 5 {
		t.Fatalf("restored with %d items, %.200s, %v", len(thread.Items), toolOutput(thread.Items), err)
	}
	c, err := d.srv.store.Chat(ctx, a.Project, a.Name)
	if err != nil || !strings.Contains(c.Handoff, "narwhal") || strings.Contains(c.Handoff, state.PackedNote) {
		t.Errorf("handoff = %q, %v", c.Handoff, err)
	}
	back, err := d.srv.store.Agent(ctx, a.Project, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	items, err := d.srv.chat.UpTo(back, "u1") // what a fork from its turn takes
	if err != nil || toolOutput(items) != want {
		t.Errorf("a fork takes %.200s, %v", toolOutput(items), err)
	}
}

// Continuing a compressed past agent as a new one tells it where the old one
// had got to.
func TestContinueACompressedPastAgent(t *testing.T) {
	t.Parallel()
	d, a, _ := packedPast(t)
	past, err := d.srv.store.ArchivedAgentByName(context.Background(), a.Project, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	last, err := d.srv.store.LastMessage(context.Background(), a.Project, a.Name, "assistant")
	if err != nil {
		t.Fatal(err)
	}
	brief := continueBrief(past, "refs/heads/"+a.Branch, last, "Go on.")
	if !strings.Contains(brief, "build the thing") || !strings.Contains(brief, "The narwhal page is built.") {
		t.Errorf("brief = %s", brief)
	}
}

// The check before and after a move counts a compressed chat as it did before
// it was compressed, on either side.
func TestCheckMigrationOfCompressedChats(t *testing.T) {
	t.Parallel()
	d, _, _ := packedPast(t)
	ctx := context.Background()
	from := filepath.Join(d.root, "packed.db")
	if _, err := d.srv.store.DB().ExecContext(ctx, "VACUUM INTO ?", from); err != nil {
		t.Fatal(err)
	}
	db, err := state.OpenReadOnly(from)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	check := func(when string) {
		t.Helper()
		if lost, total, err := d.srv.compareChats(ctx, db); err != nil || len(lost) != 0 || total < 4 {
			t.Errorf("%s: %d items, lost %v, %v", when, total, lost, err)
		}
		carried, err := state.Compare(ctx, db, d.srv.store.DB())
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range carried {
			if c.Table == "chat_items" && c.From != c.To {
				t.Errorf("%s: %+v", when, c)
			}
		}
	}
	check("both compressed")
	items, err := d.srv.store.ChatItems(ctx, "hello-stack", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.SaveChatItems(ctx, "hello-stack", "agent-01", items); err != nil {
		t.Fatal(err)
	}
	if packs(t, d) != 0 {
		t.Fatal("still compressed")
	}
	check("one compressed")
}

// Settings' Reclaim space, over the API: what there is, then the database
// rebuilt, with everything still in it.
func TestReclaimDatabaseAPI(t *testing.T) {
	t.Parallel()
	d, a, output := packedPast(t)
	ctx := context.Background()
	space, err := d.client.DatabaseSpace(ctx)
	if err != nil || space.Bytes == 0 || space.Available == 0 || space.Compressed != 1 || space.ToCompress != 0 || space.Reclaiming {
		t.Fatalf("DatabaseSpace = %+v, %v", space, err)
	}
	if space.Available < space.Needed {
		t.Skipf("%d bytes free here, and it needs %d", space.Available, space.Needed)
	}
	got, err := d.client.ReclaimDatabase(ctx)
	if err != nil || got.Before != space.Bytes || got.After > got.Before {
		t.Fatalf("ReclaimDatabase = %+v, %v", got, err)
	}
	thread, err := leadOf(d).AgentChat(ctx, a.Name)
	if err != nil || toolOutput(thread.Items) != "go test ./...|"+output {
		t.Errorf("its chat has %.200s, %v", toolOutput(thread.Items), err)
	}
}

// While an agent works, or the disk is busy, the steps are further apart.
func TestPackYields(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		took    time.Duration
		working bool
		want    time.Duration
	}{
		{time.Millisecond, false, packPause},
		{100 * time.Millisecond, false, 400 * time.Millisecond},
		{time.Millisecond, true, packPauseBusy},
		{packSlow, false, packPauseSlow},
		{30 * time.Second, true, 2 * time.Minute},
	} {
		if got := packWait(c.took, c.working); got != c.want {
			t.Errorf("after a step of %s, working %v: %s, want %s", c.took, c.working, got, c.want)
		}
	}
	d, _ := secretsDaemon(t)
	ctx, cancel := context.WithCancel(context.Background())
	start := time.Now()
	if err := d.srv.packYield(ctx, 30*time.Millisecond); err != nil || time.Since(start) < 120*time.Millisecond {
		t.Errorf("waited %s, %v; want four times the step", time.Since(start), err)
	}
	cancel()
	if err := d.srv.packYield(ctx, time.Hour); err == nil {
		t.Error("a daemon that stops goes on compressing")
	}
}
