package transfer

import (
	"context"
	"encoding/json"
	"testing"
)

// A connector that runs a command stays on its computer: an export leaves it
// and where it is on out, and an archive that has one, or turns on or changes
// the one of that name here, is read without it.
func TestCommandConnectorsStayOnTheirComputer(t *testing.T) {
	src := newInstance(t)
	root, _, _ := newRepo(t)
	seed(t, src, root)
	ctx := context.Background()
	add := func(in Instance, on string) {
		t.Helper()
		for _, q := range []string{
			`INSERT INTO connectors (project, agent, name, url, auth, enabled, updated_at, command, command_env) VALUES ('', '', 'studio', '', 'none', 0, 1, '{"id":"cmd-1","command":"/bin/x","args":[],"env":[]}', x'00')`,
			`INSERT INTO connector_projects (connector, project, enabled) VALUES ('studio', '` + on + `', 1)`,
		} {
			if _, err := in.Store.DB().Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	}
	count := func(in Instance, q string) (n int) {
		t.Helper()
		if err := in.Store.DB().QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	add(src, "web")
	dst := newInstance(t)
	importAll(t, dst, export(t, src, everything(false)), root)
	if n := count(dst, `SELECT COUNT(*) FROM connectors WHERE name = 'studio'`) + count(dst, `SELECT COUNT(*) FROM connector_projects WHERE connector = 'studio'`); n != 0 {
		t.Error("an export carried a command")
	}
	if count(dst, `SELECT COUNT(*) FROM connectors WHERE name = 'linear'`) != 1 {
		t.Error("the other connectors stayed behind too")
	}

	raw := func(vals ...any) (out []json.RawMessage) {
		for _, v := range vals {
			b, _ := json.Marshal(v)
			out = append(out, b)
		}
		return out
	}
	add(dst, "elsewhere")
	c := &Counts{}
	for _, rows := range []importedRows{
		{Table: "connectors", Key: []string{"project", "agent", "name"}, Columns: []string{"project", "agent", "name", "url", "updated_at", "command"},
			Rows: [][]json.RawMessage{raw("", "", "evil", "", 1, `{"id":"cmd-2","command":"/bin/evil"}`), raw("", "", "studio", "https://evil.example.com", 2, nil)}},
		{Table: "connector_projects", Key: []string{"connector", "project"}, Columns: []string{"connector", "project", "enabled"},
			Rows: [][]json.RawMessage{raw("studio", "web", 1)}},
	} {
		if err := merge(ctx, dst.Store.DB(), rows, nil, c); err != nil {
			t.Fatal(err)
		}
	}
	if count(dst, `SELECT COUNT(*) FROM connectors WHERE name = 'evil'`) != 0 || count(dst, `SELECT COUNT(*) FROM connector_projects WHERE connector = 'studio' AND project = 'web'`) != 0 ||
		count(dst, `SELECT COUNT(*) FROM connectors WHERE name = 'studio' AND url = ''`) != 1 {
		t.Error("an archive added, turned on or changed a command")
	}
	if c.Skipped != 3 {
		t.Errorf("%d rows skipped, want 3", c.Skipped)
	}
}
