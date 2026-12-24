package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"agentbox/internal/redact"
)

func never(time.Duration) error { return nil }

func packedRows(t *testing.T, s *Store) (packed, packs int) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM chat_items WHERE pack IS NOT NULL), (SELECT count(*) FROM chat_packs)`).Scan(&packed, &packs); err != nil {
		t.Fatal(err)
	}
	return packed, packs
}

// long is text that is some KB, different for each n.
func long(n int) string {
	var b strings.Builder
	for i := range 80 {
		fmt.Fprintf(&b, "%d: line %d of what <tool> number %d printed & more\n", i, i*n, n)
	}
	return b.String()
}

// pastItems is a past agent's chat with one of everything that matters here.
func pastItems(t *testing.T) []ChatItem {
	t.Helper()
	at := func(min int) string { return time.Date(2026, 5, 1, 10, min, 0, 123, time.UTC).Format(time.RFC3339Nano) }
	return chatRows(t,
		map[string]any{"id": "u1", "turn": "u1", "kind": "user", "text": "fix the pelican page", "author": map[string]any{"id": "peer-1", "name": "Ana"}, "createdAt": at(0)},
		map[string]any{"id": "th", "turn": "u1", "kind": "thought", "text": "thinking " + long(3), "createdAt": at(1)},
		map[string]any{"id": "bash", "turn": "u1", "kind": "tool", "createdAt": at(2), "aFieldFromTheFuture": true, "tool": map[string]any{
			"callId": "c1", "name": "Bash", "title": "make " + strings.Repeat("test ", 100) + "publish_page", "kind": "execute", "status": "completed", "command": "make test", "output": long(4)}},
		map[string]any{"id": "edit", "turn": "u1", "kind": "tool", "createdAt": at(3), "tool": map[string]any{
			"callId": "c2", "name": "Edit", "title": "Edit a.go", "kind": "edit", "status": "failed", "diffs": []any{map[string]any{"path": "a.go", "oldText": long(5), "newText": long(6)}}}},
		map[string]any{"id": "small", "turn": "u1", "kind": "tool", "createdAt": at(4), "tool": map[string]any{
			"callId": "c3", "name": "Read", "title": "Read b.go", "kind": "read", "status": "completed", "output": "short"}},
		map[string]any{"id": "open", "turn": "u1", "kind": "tool", "createdAt": at(5), "tool": map[string]any{
			"callId": "c4", "name": "Bash", "title": "sleep", "kind": "execute", "status": "in_progress", "output": long(7)}},
		map[string]any{"id": "a1", "turn": "u1", "kind": "assistant", "text": "The pelican page works. " + long(8), "createdAt": at(6)},
		map[string]any{"id": "last", "turn": "u1", "kind": "tool", "createdAt": at(7), "tool": map[string]any{
			"callId": "c5", "name": "mcp__hatch__publish_page", "title": "Publish page", "kind": "other", "status": "completed", "output": long(9)}},
	)
}

// pastStore is a store with a past agent, shop/agent-01, archived days ago.
func pastStore(t *testing.T) (*Store, []ChatItem) {
	t.Helper()
	ctx := context.Background()
	s := openSearchStore(t)
	if err := s.AddProject(ctx, Project{Name: "shop", Root: "/src/shop"}); err != nil {
		t.Fatal(err)
	}
	items := pastItems(t)
	pastAgent(t, s, "agent-01", items)
	return s, items
}

func pastAgent(t *testing.T, s *Store, name string, items []ChatItem) {
	t.Helper()
	ctx := context.Background()
	if err := s.AddAgent(ctx, Agent{Project: "shop", Name: name, ID: "id-" + name, Instance: "ab-" + name, AI: "claude", Status: "ready"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveChatItems(ctx, "shop", name, items); err != nil {
		t.Fatal(err)
	}
	a, err := s.Agent(ctx, "shop", name)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveAgent(ctx, a, "", ArchivedPR{}, time.Now().Add(-72*time.Hour)); err != nil {
		t.Fatal(err)
	}
}

// packAll packs every past agent's chat.
func packAll(t *testing.T, s *Store) PackResult {
	t.Helper()
	ctx := context.Background()
	chats, err := s.ChatsToPack(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var total PackResult
	for _, c := range chats {
		res, err := s.PackChat(ctx, c, never)
		if err != nil {
			t.Fatal(err)
		}
		total.Items += res.Items
		total.Before += res.Before
		total.After += res.After
	}
	return total
}

// whole checks a chat reads exactly as it was saved.
func whole(t *testing.T, s *Store, agent string, want []ChatItem) {
	t.Helper()
	got, err := s.ChatItems(context.Background(), "shop", agent)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("%s has %d items, want %d", agent, len(got), len(want))
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Position != want[i].Position || string(got[i].Data) != string(want[i].Data) {
			t.Errorf("item %d is\n%.300s\nwant\n%.300s", i, got[i].Data, want[i].Data)
		}
	}
}

func searchable(t *testing.T, s *Store) {
	t.Helper()
	// FTS5's own check against the content counts every row that isn't in the
	// index, a tool call, as damage: only what is searched is.
	if _, err := s.db.Exec(`INSERT INTO chat_items_fts (chat_items_fts) VALUES ('integrity-check')`); err != nil {
		t.Errorf("the search index is damaged: %v", err)
	}
	var wrong int
	if err := s.db.QueryRow(`SELECT count(*) FROM (SELECT rowid AS r FROM chat_items WHERE search_text IS NOT NULL) a
		FULL JOIN chat_items_fts_docsize d ON d.id = a.r WHERE d.id IS NULL OR a.r IS NULL`).Scan(&wrong); err != nil || wrong != 0 {
		t.Errorf("%d rows are searched and shouldn't be, or the other way round: %v", wrong, err)
	}
	for _, hit := range searchIDs(t, s, ChatSearch{Query: "pelican", Archived: true}) {
		if hit != "u1" && hit != "a1" {
			t.Errorf("searching finds %s, which doesn't say it", hit)
		}
	}
}

// Packing changes how a past chat is kept and nothing anybody reads: its items
// are byte for byte what they were, and every query over their columns answers
// as before.
func TestPackChatLosesNothing(t *testing.T) {
	ctx := context.Background()
	s, items := pastStore(t)
	if _, err := s.db.Exec(`INSERT INTO token_usage (project, agent, agent_id, ai, kind, turn, at, model, input_tokens, cost_usd) VALUES ('shop', 'agent-01', 'id-agent-01', 'claude', 'turn', 'u1', 1, 'opus', 70, 1.5)`); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMedia(ctx, Media{ID: "m1", Project: "shop", Agent: "agent-01", Kind: "screenshot", Name: "the page", CreatedAt: time.Unix(1, 0)}); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		var out []string
		note := func(what string, v any, err error) {
			b, _ := json.Marshal(v)
			out = append(out, fmt.Sprintf("%s: %s %v", what, b, err))
		}
		hits, more, err := s.SearchChats(ctx, ChatSearch{Query: "pelican", Archived: true})
		note("search", hits, err)
		note("more", more, nil)
		hits, _, err = s.SearchChats(ctx, ChatSearch{Query: "number 4", Archived: true})
		note("search a tool's output", hits, err)
		hits, _, err = s.SearchChats(ctx, ChatSearch{Query: "he", Project: "shop", Agent: "agent-01"})
		note("short search", hits, err)
		last, ok, err := s.LastChatItem(ctx, "shop", "agent-01")
		note(fmt.Sprint("last ", ok), string(last.Data), err)
		line, ok, err := s.LastChatLine(ctx, "shop", "agent-01")
		note(fmt.Sprint("line ", ok), string(line.Data), err)
		calls, err := s.ToolCallsNamed(ctx, "shop", "publish_page")
		note("calls", calls, err)
		msg, err := s.LastMessage(ctx, "shop", "agent-01", "assistant")
		note("message", msg, err)
		msg, err = s.FirstMessage(ctx, "shop", "agent-01")
		note("first", msg, err)
		act, err := s.ProjectsActivity(ctx)
		note("activity", act, err)
		spent, err := s.SharePeerUsage(ctx, "peer-1")
		note("peer", spent, err)
		tokens, err := s.ArchivedTokens(ctx, []string{"id-agent-01"})
		note("tokens", tokens, err)
		media, err := s.Media(ctx, "shop", "agent-01")
		note("media", media, err)
		return strings.Join(out, "\n")
	}
	before := read()
	if !strings.Contains(before, `"Tokens":70`) || strings.Count(before, `"ID":"last"`) != 1 || !strings.Contains(before, `"ID":"bash"`) ||
		!strings.Contains(before, `"id-agent-01":{"Tokens":70`) || !strings.Contains(before, "the page") {
		t.Fatalf("the test reads nothing:\n%.3000s", before)
	}

	res := packAll(t, s)
	if res.Items != 4 || res.After >= res.Before/2 {
		t.Errorf("packed %+v, want the thought and three tool calls in less than half", res)
	}
	if packed, packs := packedRows(t, s); packed != 4 || packs != 1 {
		t.Errorf("%d rows in %d packs", packed, packs)
	}
	whole(t, s, "agent-01", items)
	if after := read(); after != before {
		t.Errorf("read before:\n%.3000s\nand after:\n%.3000s", before, after)
	}
	searchable(t, s)

	var stub string
	if err := s.db.QueryRow(`SELECT data FROM chat_items WHERE id = 'bash'`).Scan(&stub); err != nil {
		t.Fatal(err)
	}
	if len(stub) > 600 || !strings.Contains(stub, PackedNote) || strings.Contains(stub, "printed") {
		t.Errorf("the stub is %s", stub)
	}
	if chats, err := s.ChatsToPack(ctx, time.Now()); err != nil || len(chats) != 0 {
		t.Errorf("still to pack: %v, %v", chats, err)
	}
	if packed, left, err := s.PackedChats(ctx); err != nil || packed != 1 || left != 0 {
		t.Errorf("PackedChats = %d, %d, %v", packed, left, err)
	}
}

// A chat of many packs, stopped after the first, goes on from there.
func TestPackChatResumes(t *testing.T) {
	ctx := context.Background()
	s, _ := pastStore(t)
	var many []map[string]any
	for i := range 300 {
		many = append(many, map[string]any{"id": fmt.Sprintf("t%03d", i), "kind": "tool", "tool": map[string]any{"title": "x", "status": "completed", "output": long(i)}})
	}
	items := chatRows(t, many...)
	pastAgent(t, s, "agent-02", items)
	chats, err := s.ChatsToPack(ctx, time.Now())
	if err != nil || len(chats) != 2 {
		t.Fatalf("to pack: %v, %v", chats, err)
	}
	stop := errors.New("the daemon stops")
	if _, err := s.PackChat(ctx, chats[1], func(time.Duration) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("PackChat = %v", err)
	}
	some, packs := packedRows(t, s)
	if packs != 1 || some == 0 || some == len(items) {
		t.Fatalf("after one step %d rows are in %d packs", some, packs)
	}
	whole(t, s, "agent-02", items)
	res, err := s.PackChat(ctx, chats[1], never)
	if err != nil || res.Items != len(items)-some {
		t.Fatalf("the rest = %+v, %v; want %d items", res, err, len(items)-some)
	}
	whole(t, s, "agent-02", items)
}

// What was written, or restored, while a pack was being made isn't replaced.
func TestPackChatLeavesWhatChanged(t *testing.T) {
	ctx := context.Background()
	s, items := pastStore(t)
	chats, err := s.ChatsToPack(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.HoldForRestore(ctx, "shop", "agent-01"); err != nil {
		t.Fatal(err)
	}
	if held, _ := s.ChatsToPack(ctx, time.Now()); len(held) != 0 {
		t.Errorf("one being restored is to be packed: %v", held)
	}
	if res, err := s.PackChat(ctx, chats[0], never); err != nil || res.Items != 0 {
		t.Errorf("packed %+v, %v of an agent held to be restored", res, err)
	}
	if err := s.UndoRestore(ctx, "shop", "agent-01"); err != nil {
		t.Fatal(err)
	}
	// Archived again since: chats[0] is of the time before.
	if _, err := s.db.Exec(`UPDATE archived_agents SET archived_at = archived_at + 1`); err != nil {
		t.Fatal(err)
	}
	var res PackResult
	if _, err := s.packSome(ctx, chats[0], []string{"bash", "edit"}, &res); !errors.Is(err, errPackChanged) {
		t.Errorf("packSome = %v", err)
	}
	if packed, packs := packedRows(t, s); packed != 0 || packs != 0 {
		t.Errorf("%d rows in %d packs", packed, packs)
	}
	whole(t, s, "agent-01", items)
	if res := packAll(t, s); res.Items != 4 {
		t.Errorf("the next pass packed %+v", res)
	}
}

// An item written again is whole in its own row, and a pack is deleted with
// the last item in it, whichever way that goes.
func TestPackGoesWithItsItems(t *testing.T) {
	ctx := context.Background()
	for name, rest := range map[string]func(s *Store) error{
		"truncated":       func(s *Store) error { return s.TruncateChatItems(ctx, "shop", "agent-01", 0) },
		"deleted":         func(s *Store) error { return s.DeleteArchivedAgent(ctx, "shop", "agent-01") },
		"cleared":         func(s *Store) error { return s.ClearChat(ctx, "shop", "agent-01") },
		"project removed": func(s *Store) error { return s.RemoveProject(ctx, "shop") },
		"written": func(s *Store) error {
			items, err := s.ChatItems(ctx, "shop", "agent-01")
			if err != nil {
				return err
			}
			return s.SaveChatItems(ctx, "shop", "agent-01", items)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, items := pastStore(t)
			packAll(t, s)
			items[2].Data = []byte(strings.Replace(string(items[2].Data), "make test", "make lint", 1))
			if err := s.SaveChatItems(ctx, "shop", "agent-01", items[2:3]); err != nil {
				t.Fatal(err)
			}
			if packed, packs := packedRows(t, s); packed != 3 || packs != 1 {
				t.Errorf("after writing one: %d rows in %d packs", packed, packs)
			}
			whole(t, s, "agent-01", items)
			if err := rest(s); err != nil {
				t.Fatal(err)
			}
			if packed, packs := packedRows(t, s); packed != 0 || packs != 0 {
				t.Errorf("%d rows in %d packs", packed, packs)
			}
			if name == "written" {
				whole(t, s, "agent-01", items)
			}
			searchable(t, s)
		})
	}
}

// An older AgentBox on this database knows nothing of packs. These are its
// statements: it reads a packed call as one with PackedNote for its output,
// and what it writes or deletes leaves nothing wrong for when this one is back.
func TestPackedChatInAnOlderAgentBox(t *testing.T) {
	ctx := context.Background()
	s, items := pastStore(t)
	packAll(t, s)
	upsert := func(id string, position int, data string) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, `INSERT INTO chat_items (project, agent, id, position, data) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (project, agent, id) DO UPDATE SET position = excluded.position, data = excluded.data
			WHERE chat_items.position IS NOT excluded.position OR chat_items.data IS NOT excluded.data`, "shop", "agent-01", id, position, data); err != nil {
			t.Fatal(err)
		}
	}
	var stub string
	if err := s.db.QueryRow(`SELECT data FROM chat_items WHERE id = 'edit'`).Scan(&stub); err != nil {
		t.Fatal(err)
	}
	var it struct {
		Tool struct{ Output string }
	}
	if json.Unmarshal([]byte(stub), &it) != nil || it.Tool.Output != PackedNote {
		t.Errorf("it reads %s", stub)
	}
	upsert("edit", 3, stub) // as it read it: still packed
	whole(t, s, "agent-01", items)
	changed := `{"id":"bash","kind":"tool","tool":{"title":"changed","status":"completed"}}`
	upsert("bash", 2, changed)
	items[2].Data = []byte(changed)
	whole(t, s, "agent-01", items)
	if _, err := s.db.Exec(`DELETE FROM chat_items WHERE project = 'shop' AND agent = 'agent-01'`); err != nil {
		t.Fatal(err)
	}
	if packed, packs := packedRows(t, s); packed != 0 || packs != 0 {
		t.Errorf("%d rows in %d packs", packed, packs)
	}
}

// A row with another database's pack number, which an older AgentBox's export
// can bring, reads as its stub: never as another item, whether there is a pack
// of that number here or not.
func TestPackOfAnotherDatabase(t *testing.T) {
	ctx := context.Background()
	s, items := pastStore(t)
	packAll(t, s)
	for i, pack := range []int{1, 99} {
		if _, err := s.db.Exec(`INSERT INTO chat_items (project, agent, id, position, data, pack) VALUES ('shop', 'agent-05', ?, ?, '{"id":"x"}', ?)`, fmt.Sprint("x", i), i, pack); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ChatItems(ctx, "shop", "agent-05")
	if err != nil || len(got) != 2 || string(got[0].Data) != `{"id":"x"}` || string(got[1].Data) != `{"id":"x"}` {
		t.Errorf("read %v, %v", got, err)
	}
	whole(t, s, "agent-01", items)
}

// A pack that can't be read costs the items in it, not the chat.
func TestDamagedPack(t *testing.T) {
	s, items := pastStore(t)
	packAll(t, s)
	var logged string
	s.SetLog(func(format string, args ...any) { logged += fmt.Sprintf(format, args...) })
	if _, err := s.db.Exec(`UPDATE chat_packs SET data = substr(data, 1, 100)`); err != nil {
		t.Fatal(err)
	}
	got, err := s.ChatItems(context.Background(), "shop", "agent-01")
	if err != nil || len(got) != len(items) || string(got[6].Data) != string(items[6].Data) || !strings.Contains(string(got[2].Data), PackedNote) {
		t.Errorf("read %d items, %v", len(got), err)
	}
	if !strings.Contains(logged, "can't be read") {
		t.Errorf("logged %q", logged)
	}
}

// A restore files the conversation under other names and back, packed as it is.
func TestPackedChatIsRestored(t *testing.T) {
	ctx := context.Background()
	s, items := pastStore(t)
	packAll(t, s)
	if _, err := s.HoldForRestore(ctx, "shop", "agent-01"); err != nil {
		t.Fatal(err)
	}
	whole(t, s, RestoringName("agent-01"), items)
	if err := s.UndoRestore(ctx, "shop", "agent-01"); err != nil {
		t.Fatal(err)
	}
	whole(t, s, "agent-01", items)
	if _, err := s.HoldForRestore(ctx, "shop", "agent-01"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAgent(ctx, Agent{Project: "shop", Name: "agent-01", ID: "id-agent-01", Instance: "ab-1", AI: "claude", Status: "ready"}); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRestore(ctx, "shop", "agent-01", ""); err != nil {
		t.Fatal(err)
	}
	whole(t, s, "agent-01", items)

	// It works on, and is archived again: what is new is packed too.
	more := ChatItem{ID: "more", Position: 8, Data: []byte(`{"id":"more","kind":"thought","text":"` + strings.Repeat("and so on ", 200) + `"}`)}
	if err := s.SaveChatItems(ctx, "shop", "agent-01", []ChatItem{more}); err != nil {
		t.Fatal(err)
	}
	a, err := s.Agent(ctx, "shop", "agent-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveAgent(ctx, a, "", ArchivedPR{}, time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if res := packAll(t, s); res.Items != 1 {
		t.Errorf("packed %+v, want the new item", res)
	}
	whole(t, s, "agent-01", append(items, more))
}

// A secret learnt after a chat was packed is masked in the pack as well.
func TestMaskStoredSecretsInPacks(t *testing.T) {
	const value = "made-up-db-password-47" // made up for this test
	ctx := context.Background()
	redact.ForgetAll()
	t.Cleanup(redact.ForgetAll)
	s, items := pastStore(t)
	items[2].Data = []byte(strings.Replace(string(items[2].Data), "make test", "PASS="+value+" make test", 1))
	if err := s.SaveChatItems(ctx, "shop", "agent-01", items[2:3]); err != nil {
		t.Fatal(err)
	}
	packAll(t, s)
	redact.Learn([]redact.Known{{Name: "DB_PASSWORD", Value: value}})
	rows, err := s.MaskStoredSecrets(ctx)
	if err != nil || rows["chat_items"] != 4 {
		t.Errorf("rewrote %v, %v; want the pack's four", rows, err)
	}
	items[2].Data = []byte(strings.Replace(string(items[2].Data), value, "‹secret:DB_PASSWORD›", 1))
	whole(t, s, "agent-01", items)
	if packed, packs := packedRows(t, s); packed != 4 || packs != 1 {
		t.Errorf("%d rows in %d packs", packed, packs)
	}
	if rows, err := s.MaskStoredSecrets(ctx); err != nil || len(rows) != 0 {
		t.Errorf("a second run rewrote %v, %v", rows, err)
	}
}

// Deleting a chat looks each pack up by the index, not through every item.
func TestPackLookupsUseTheIndex(t *testing.T) {
	s, _ := pastStore(t)
	var id, parent, unused int
	var plan string
	if err := s.db.QueryRow(`EXPLAIN QUERY PLAN SELECT 1 FROM chat_items WHERE pack = 7`).Scan(&id, &parent, &unused, &plan); err != nil || !strings.Contains(plan, "chat_items_pack") {
		t.Errorf("plan = %q, %v", plan, err)
	}
}
