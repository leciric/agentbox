package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/portable"
	"agentbox/internal/state"
)

func addProject(t *testing.T, in Instance, name string) {
	t.Helper()
	if err := in.Store.AddProject(context.Background(), state.Project{Name: name, DisplayName: name, Root: t.TempDir(), CreatedAt: time.Unix(1700000000, 0), Autonomy: "auto"}); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, in Instance, q string, args ...any) int {
	t.Helper()
	var n int
	if err := in.Store.DB().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSyncRowsRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src, dst := newInstance(t), newInstance(t)
	addProject(t, src, "web")
	addProject(t, dst, "mine")
	db := src.Store.DB()
	for _, q := range []string{
		`INSERT INTO memories (id, project, kind, title, content, importance, created_at, updated_at) VALUES ('m1', 'web', 'decision', 'Use zip', 'because', 3, 1, 1)`,
		`INSERT INTO memories (id, project, kind, title, content, importance, created_at, updated_at) VALUES ('m2', 'web', 'note', 'Other', 'x', 1, 1, 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := src.SyncRows(ctx, "web", "memories")
	if err != nil || len(rows) != 2 {
		t.Fatalf("SyncRows = %d rows, %v", len(rows), err)
	}
	pi := indexOf(rows[0].Columns, "project")
	if string(rows[0].Values[pi]) != `""` {
		t.Errorf("the project column was carried as %s, want blank", rows[0].Values[pi])
	}
	if rows[0].Key == "" || strings.Contains(rows[0].Key, "web") {
		t.Errorf("key = %q", rows[0].Key)
	}
	for _, r := range rows {
		if err := dst.ApplySyncRow(ctx, "mine", r); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, dst, `SELECT COUNT(*) FROM memories WHERE project = 'mine'`); n != 2 {
		t.Fatalf("memories applied = %d", n)
	}
	// Applying again, with a change, replaces rather than duplicates.
	if _, err := db.Exec(`UPDATE memories SET title = 'Use tar' WHERE id = 'm1'`); err != nil {
		t.Fatal(err)
	}
	rows, _ = src.SyncRows(ctx, "web", "memories")
	for _, r := range rows {
		if err := dst.ApplySyncRow(ctx, "mine", r); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, dst, `SELECT COUNT(*) FROM memories WHERE project = 'mine' AND title = 'Use tar'`); n != 1 {
		t.Errorf("the changed memory wasn't replaced")
	}
	if n := count(t, dst, `SELECT COUNT(*) FROM memories`); n != 2 {
		t.Errorf("memories = %d after a second apply", n)
	}
	// Its owner deleted one.
	if err := dst.DeleteSyncRow(ctx, "mine", "memories", rows[0].Key); err != nil {
		t.Fatal(err)
	}
	if n := count(t, dst, `SELECT COUNT(*) FROM memories`); n != 1 {
		t.Errorf("memories = %d after a delete", n)
	}
}

func TestSyncProjectRowKeepsLocalColumns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src, dst := newInstance(t), newInstance(t)
	addProject(t, src, "web")
	addProject(t, dst, "mine")
	if _, err := src.Store.DB().Exec(`UPDATE projects SET display_name = 'Renamed' WHERE name = 'web'`); err != nil {
		t.Fatal(err)
	}
	rows, err := src.SyncRows(ctx, "web", "projects")
	if err != nil || len(rows) != 1 {
		t.Fatalf("SyncRows = %v, %v", rows, err)
	}
	if slicesContains(rows[0].Columns, "root") {
		t.Error("root travelled with a project's row")
	}
	var root0 string
	_ = dst.Store.DB().QueryRow(`SELECT root FROM projects WHERE name = 'mine'`).Scan(&root0)
	if err := dst.ApplySyncRow(ctx, "mine", rows[0]); err != nil {
		t.Fatal(err)
	}
	var name, root string
	if err := dst.Store.DB().QueryRow(`SELECT display_name, root FROM projects WHERE name = 'mine'`).Scan(&name, &root); err != nil {
		t.Fatal(err)
	}
	if name != "Renamed" || root != root0 {
		t.Errorf("display_name = %q, root = %q (was %q)", name, root, root0)
	}
	// A project's row is never deleted by sync.
	if err := dst.DeleteSyncRow(ctx, "mine", "projects", rows[0].Key); err != nil {
		t.Fatal(err)
	}
	if n := count(t, dst, `SELECT COUNT(*) FROM projects`); n != 1 {
		t.Errorf("projects = %d", n)
	}
}

func slicesContains(s []string, v string) bool { return indexOf(s, v) >= 0 }

func TestSyncRowsErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	in := newInstance(t)
	addProject(t, in, "web")
	if _, err := in.SyncRows(ctx, "web", "secrets"); err == nil {
		t.Error("a table sync doesn't carry was read")
	}
	if err := in.ApplySyncRow(ctx, "web", SyncRow{Table: "secrets"}); err == nil {
		t.Error("a table sync doesn't carry was applied")
	}
	if err := in.DeleteSyncRow(ctx, "web", "secrets", "[]"); err == nil {
		t.Error("a table sync doesn't carry was deleted from")
	}
	bad := SyncRow{Table: "memories", Columns: []string{"id", "title"}, Values: nil}
	if err := in.ApplySyncRow(ctx, "web", bad); err == nil || !strings.Contains(err.Error(), "columns") {
		t.Errorf("mismatched columns and values: %v", err)
	}
	bad = SyncRow{Table: "memories", Columns: []string{"title"}, Values: rawJSON(`"x"`)}
	if err := in.ApplySyncRow(ctx, "web", bad); err == nil || !strings.Contains(err.Error(), "key") {
		t.Errorf("a row without its key: %v", err)
	}
	bad = SyncRow{Table: "memories", Columns: []string{"id"}, Values: rawJSON(`{"nonsense":`)}
	if err := in.ApplySyncRow(ctx, "web", bad); err == nil {
		t.Error("an undecodable value was applied")
	}
	if err := in.DeleteSyncRow(ctx, "web", "memories", "not json"); err == nil {
		t.Error("a key that isn't JSON was deleted")
	}
	if err := in.DeleteSyncRow(ctx, "web", "memories", `["a","b"]`); err == nil || !strings.Contains(err.Error(), "key of") {
		t.Errorf("a key of the wrong length: %v", err)
	}
	// Unknown columns are skipped, not errors.
	ok := SyncRow{Table: "projects", Columns: []string{"from_the_future"}, Values: rawJSON(`1`)}
	if err := in.ApplySyncRow(ctx, "web", ok); err != nil {
		t.Errorf("a column this version lacks: %v", err)
	}
}

func rawJSON(s string) []json.RawMessage { return []json.RawMessage{json.RawMessage(s)} }

func TestAgentArchiveRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src, dst := newInstance(t), newInstance(t)
	addProject(t, src, "web")
	addProject(t, dst, "web2")
	for _, q := range []string{
		`INSERT INTO events (id, project, agent, session, at, type, payload) VALUES ('e1', 'web', 'agent-01', '', 1, 'note', '{}')`,
		`INSERT INTO events (id, project, agent, session, at, type, payload) VALUES ('e2', 'web', 'agent-02', '', 1, 'note', '{}')`,
		`INSERT INTO agent_reports (id, project, agent, created_at, summary) VALUES ('r1', 'web', 'agent-01', 1, 'done')`,
	} {
		if _, err := src.Store.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	bundle := filepath.Join(t.TempDir(), "b.bundle")
	if err := os.WriteFile(bundle, []byte("BUNDLE"), 0o600); err != nil {
		t.Fatal(err)
	}
	session := t.TempDir()
	if err := os.WriteFile(filepath.Join(session, "s.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	meta := AgentMeta{Project: "web", Name: "agent-01", ID: "id-1"}
	rows, err := src.WriteAgent(ctx, &buf, meta, bundle, session, pass)
	if err != nil {
		t.Fatal(err)
	}
	if rows["events"] != 1 || rows["agent_reports"] != 1 {
		t.Errorf("rows = %v", rows)
	}
	arch := filepath.Join(t.TempDir(), "a.agentbox")
	if err := os.WriteFile(arch, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.ReadAgent(arch, "wrong passphrase", t.TempDir()); err == nil {
		t.Error("read with the wrong passphrase")
	}
	dir := t.TempDir()
	a, err := dst.ReadAgent(arch, pass, dir)
	if err != nil {
		t.Fatal(err)
	}
	if a.Meta.Name != "agent-01" || a.Meta.ID != "id-1" {
		t.Errorf("meta = %+v", a.Meta)
	}
	if b, _ := os.ReadFile(a.Bundle); string(b) != "BUNDLE" {
		t.Errorf("bundle = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(a.Session, "s.jsonl")); string(b) != "{}\n" {
		t.Errorf("session file = %q", b)
	}
	got, err := dst.ImportAgentRecords(ctx, a, "web2", "agent-09", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got["events"] != 1 {
		t.Errorf("imported = %v", got)
	}
	if n := count(t, dst, `SELECT COUNT(*) FROM events WHERE project = 'web2' AND agent = 'agent-09'`); n != 1 {
		t.Errorf("events under the new name = %d", n)
	}
	if n := count(t, dst, `SELECT COUNT(*) FROM events WHERE agent = 'agent-02'`); n != 0 {
		t.Errorf("another agent's event came along")
	}
	// Importing twice only adds what's missing.
	again, err := dst.ImportAgentRecords(ctx, a, "web2", "agent-09", nil)
	if err != nil || again["events"] != 0 {
		t.Errorf("second import = %v, %v", again, err)
	}
}

func TestAgentArchiveErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	in := newInstance(t)
	addProject(t, in, "web")
	var buf bytes.Buffer
	if _, err := in.WriteAgent(ctx, &buf, AgentMeta{Project: "web", Name: "a"}, filepath.Join(t.TempDir(), "missing"), "", pass); err == nil {
		t.Error("an archive was written from a bundle that isn't there")
	}
	// A project's archive isn't an agent's.
	w, err := portable.NewWriter(in.Tmp)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddJSON(portable.Entry{ID: "other", Kind: "x", Path: "x.json", Items: 1}, map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	var pb bytes.Buffer
	if _, err := w.Finish(&pb, "test", pass); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(t.TempDir(), "p.agentbox")
	_ = os.WriteFile(proj, pb.Bytes(), 0o600)
	if _, err := in.ReadAgent(proj, pass, t.TempDir()); err == nil || !strings.Contains(err.Error(), "agent's archive") {
		t.Errorf("a project archive read as an agent's: %v", err)
	}
	if _, err := in.ReadAgent(filepath.Join(t.TempDir(), "none"), pass, t.TempDir()); err == nil {
		t.Error("a missing archive was read")
	}
	// A truncated archive.
	data, _ := os.ReadFile(proj)
	cut := filepath.Join(t.TempDir(), "cut")
	_ = os.WriteFile(cut, data[:len(data)/2], 0o600)
	if _, err := in.ReadAgent(cut, pass, t.TempDir()); err == nil {
		t.Error("a truncated archive was read")
	}
}
