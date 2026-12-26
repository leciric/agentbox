package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// packedAgent gives in a past agent whose tool calls are compressed, and
// returns its chat as it was saved.
func packedAgent(t *testing.T, in Instance, project, name string) []state.ChatItem {
	t.Helper()
	ctx := context.Background()
	if err := in.Store.AddAgent(ctx, state.Agent{Project: project, Name: name, ID: "id-" + name, Instance: "ab-" + name, AI: "claude", Status: "ready"}); err != nil {
		t.Fatal(err)
	}
	var items []state.ChatItem
	for i := range 5 {
		it := api.ChatItem{ID: fmt.Sprint("t", i), Turn: "u", Kind: "tool", Tool: &api.ChatTool{
			CallID: "c", Title: "Bash", Status: "completed", Output: strings.Repeat(fmt.Sprintf("printed by <%d>\n", i), 100)}}
		data, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, state.ChatItem{ID: it.ID, Position: int64(i), Data: data})
	}
	if err := in.Store.SaveChatItems(ctx, project, name, items); err != nil {
		t.Fatal(err)
	}
	a, err := in.Store.Agent(ctx, project, name)
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Store.ArchiveAgent(ctx, a, "", state.ArchivedPR{}, time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	pack(t, in)
	return items
}

func pack(t *testing.T, in Instance) {
	t.Helper()
	chats, err := in.Store.ChatsToPack(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		if _, err := in.Store.PackChat(context.Background(), c, func(time.Duration) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if count(t, in, `SELECT count(*) FROM chat_packs`) == 0 {
		t.Fatal("nothing was compressed")
	}
}

func sameChat(t *testing.T, in Instance, project, name string, want []state.ChatItem) {
	t.Helper()
	got, err := in.Store.ChatItems(context.Background(), project, name)
	if err != nil || len(got) != len(want) {
		t.Fatalf("%s/%s has %d items, %v; want %d", project, name, len(got), err, len(want))
	}
	for i := range want {
		if string(got[i].Data) != string(want[i].Data) {
			t.Errorf("item %d = %.200s, want %.200s", i, got[i].Data, want[i].Data)
		}
	}
}

// An export of compressed chats is of whole ones, which any AgentBox reads,
// and is the same file's worth of rows as before they were compressed.
// Imported where the chat already is, compressed there too, it is no
// conflict.
func TestExportOfPackedChats(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src, dst := newInstance(t), newInstance(t)
	addProject(t, src, "web")
	want := packedAgent(t, src, "web", "agent-01")

	ts, err := src.dumpTables(ctx, Chats, "web")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ts)
	if strings.Contains(string(b), state.PackedNote) || strings.Contains(string(b), `"pack"`) || strings.Count(string(b), "printed by") != 500 {
		t.Errorf("exported %.600s", b)
	}

	path := filepath.Join(t.TempDir(), "x.agentbox")
	if _, err := src.Export(ctx, path, ExportOptions{Projects: []ProjectChoice{{Name: "web", Categories: []string{Settings, Chats}}}, NoEncrypt: true}, io.Discard); err != nil {
		t.Fatal(err)
	}
	var rows importedTables
	if err := json.Unmarshal([]byte(`{"tables":`+string(b)+`}`), &rows); err != nil {
		t.Fatal(err)
	}
	addProject(t, dst, "web")
	put := func(sync bool) Counts {
		t.Helper()
		c := Counts{how: Merge{Sync: sync}}
		if err := dst.inTx(ctx, false, func(tx execer) error { return importChats(ctx, tx, "web", rows, &c) }); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := put(false); c.Added != 6 {
		t.Errorf("imported %+v, want an agent and its 5 items", c)
	}
	sameChat(t, dst, "web", "agent-01", want)

	pack(t, dst)
	for _, sync := range []bool{false, true} {
		if c := put(sync); c.Added != 0 || c.Conflicted != 0 || c.Skipped != 6 {
			t.Errorf("importing it again, sync %v: %+v", sync, c)
		}
	}
	sameChat(t, dst, "web", "agent-01", want)

	// Theirs taken where they differ: whole here, and out of the pack.
	want[1].Data = []byte(strings.Replace(string(want[1].Data), "Bash", "Zsh", 1))
	for i, tr := range rows.Tables {
		if tr.Table != chatItems {
			continue
		}
		for r := range tr.Rows {
			for col, name := range tr.Columns {
				if columnString(tr, tr.Rows[r], "id") == "t1" && name == "data" {
					rows.Tables[i].Rows[r][col], _ = json.Marshal(string(want[1].Data))
				}
			}
		}
	}
	c := put(false)
	if c.Conflicted != 1 || len(c.Conflicts) != 1 || strings.Contains(fmt.Sprint(c.Conflicts), state.PackedNote) {
		t.Fatalf("a changed item: %+v", c)
	}
	c = Counts{how: Merge{Take: map[string]bool{c.Conflicts[0].ID: true}}}
	if err := dst.inTx(ctx, false, func(tx execer) error { return importChats(ctx, tx, "web", rows, &c) }); err != nil || c.Updated != 1 {
		t.Fatalf("taking theirs: %+v, %v", c, err)
	}
	sameChat(t, dst, "web", "agent-01", want)
}

// An agent restored with its chat still compressed moves to another computer
// whole, and a pack number that comes with a row means nothing there.
func TestAgentArchiveOfPackedChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src, dst := newInstance(t), newInstance(t)
	addProject(t, src, "web")
	addProject(t, dst, "web")
	want := packedAgent(t, src, "web", "agent-01")
	other := packedAgent(t, dst, "web", "agent-07") // has a pack 1 too

	bundle := filepath.Join(t.TempDir(), "b.bundle")
	if err := os.WriteFile(bundle, []byte("BUNDLE"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := src.WriteAgent(ctx, &buf, AgentMeta{Project: "web", Name: "agent-01", ID: "id-1"}, bundle, "", pass); err != nil {
		t.Fatal(err)
	}
	arch := filepath.Join(t.TempDir(), "a.agentbox")
	if err := os.WriteFile(arch, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := dst.ReadAgent(arch, pass, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := dst.ImportAgentRecords(ctx, a, "web", "agent-09", nil); err != nil || got["chat_items"] != 5 {
		t.Fatalf("imported %v, %v", got, err)
	}
	sameChat(t, dst, "web", "agent-09", want)
	sameChat(t, dst, "web", "agent-07", other)

	// From an older AgentBox, which exports the column and the stub.
	var rows importedRows
	if err := json.Unmarshal([]byte(`{"table":"chat_items","columns":["project","agent","id","position","data","pack"],"key":["project","agent","id"],
		"rows":[["web","agent-10","t0",0,"{\"id\":\"t0\"}",1]]}`), &rows); err != nil {
		t.Fatal(err)
	}
	c := Counts{}
	if err := dst.inTx(ctx, false, func(tx execer) error { return merge(ctx, tx, rows, nil, &c) }); err != nil || c.Added != 1 {
		t.Fatalf("merged %+v, %v", c, err)
	}
	sameChat(t, dst, "web", "agent-10", []state.ChatItem{{ID: "t0", Data: []byte(`{"id":"t0"}`)}})
}
