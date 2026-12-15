package transfer

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Rows for computer sync (internal/daemon/projectsync.go): a project's rows of
// a few tables, one record each, carried as an export carries them (by column,
// values as encodeValue writes them) so the two sides needn't share a schema
// version. Unlike an import, a sync row is written over what is here: the
// computer that owns it is the only one that writes it, and this one holds a
// copy.
//
// The column naming the project is carried blank and written as the project
// is called here, since each computer names it its own way.

// SyncTables are the tables a computer sync carries rows of.
var SyncTables = []string{"projects", "memories"}

// syncProjectCol is, by table, the column that names the project.
var syncProjectCol = map[string]string{"projects": "name", "memories": "project"}

// syncOmit are, by table, the columns that are each computer's own: where
// the checkout is and its place in the sidebar, the accounts it signs in
// with (transfer's local columns), what runs on this computer, and how
// often a memory is used here.
var syncOmit = map[string][]string{
	"projects": append([]string{"root", "section", "position", "slots", "placement"}, local["projects"]...),
	"memories": {"referenced_at", "mentioned_at", "decayed_at", "confirmations", "promotion", "promotion_at"},
}

// SyncRow is one row of a synced table.
type SyncRow struct {
	Table string `json:"table"`
	// Key is the row's primary key as JSON, the project column blank: the
	// same on every computer.
	Key     string            `json:"key"`
	Columns []string          `json:"columns"`
	Values  []json.RawMessage `json:"values"`
}

func syncSpec(table string) (tableSpec, string, error) {
	col, ok := syncProjectCol[table]
	if !ok {
		return tableSpec{}, "", fmt.Errorf("computer sync carries no table %s", table)
	}
	return tableSpec{table: table, where: col + " = ?", omit: syncOmit[table]}, col, nil
}

// SyncRows reads a project's rows of table, one record each.
func (in Instance) SyncRows(ctx context.Context, project, table string) ([]SyncRow, error) {
	spec, col, err := syncSpec(table)
	if err != nil {
		return nil, err
	}
	t, err := dump(ctx, in.Store.DB(), spec, project)
	if err != nil {
		return nil, err
	}
	pi := slices.Index(t.Columns, col)
	out := make([]SyncRow, 0, len(t.Rows))
	for _, row := range t.Rows {
		if pi >= 0 {
			row[pi] = ""
		}
		r := SyncRow{Table: table, Columns: t.Columns, Values: make([]json.RawMessage, len(row))}
		key := make([]any, 0, len(t.Key))
		for i, v := range row {
			b, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			r.Values[i] = b
			if slices.Contains(t.Key, t.Columns[i]) {
				key = append(key, v)
			}
		}
		k, _ := json.Marshal(key)
		r.Key = string(k)
		out = append(out, r)
	}
	return out, nil
}

// ApplySyncRow writes a row received from the computer that owns it into
// project here: the project's own row is updated (the project is here
// already), any other added or replaced. Columns this AgentBox doesn't have
// are skipped, and its own (syncOmit) are never written.
func (in Instance) ApplySyncRow(ctx context.Context, project string, r SyncRow) error {
	spec, col, err := syncSpec(r.Table)
	if err != nil {
		return err
	}
	if len(r.Columns) != len(r.Values) {
		return fmt.Errorf("a %s row with %d columns and %d values", r.Table, len(r.Columns), len(r.Values))
	}
	db := in.Store.DB()
	have, err := columns(ctx, db, r.Table)
	if err != nil {
		return err
	}
	var names, keys []string
	var vals []any
	for i, c := range r.Columns {
		idx := slices.IndexFunc(have, func(h column) bool { return h.name == c })
		if idx < 0 || slices.Contains(spec.omit, c) {
			continue
		}
		v, err := decodeValue(r.Values[i])
		if err != nil {
			return fmt.Errorf("%s.%s: %w", r.Table, c, err)
		}
		if c == col {
			v = project
		}
		if have[idx].pk == 0 {
			v = maskText(r.Table, c, nil, v) // a peer's memory, which may predate masking
		}
		names, vals = append(names, c), append(vals, v)
		if have[idx].pk > 0 {
			keys = append(keys, c)
		}
	}
	if r.Table == "projects" {
		var sets []string
		var args []any
		for i, c := range names {
			if c != col {
				sets, args = append(sets, quote(c)+" = ?"), append(args, vals[i])
			}
		}
		if len(sets) == 0 {
			return nil
		}
		_, err := db.ExecContext(ctx, `UPDATE projects SET `+strings.Join(sets, ", ")+` WHERE name = ?`, append(args, project)...)
		return err
	}
	if len(keys) == 0 {
		return fmt.Errorf("a %s row without its key", r.Table)
	}
	var updates []string
	for _, c := range names {
		if !slices.Contains(keys, c) {
			updates = append(updates, quote(c)+" = excluded."+quote(c))
		}
	}
	q := `INSERT INTO ` + r.Table + ` (` + quoteAll(names) + `) VALUES (` + strings.TrimSuffix(strings.Repeat("?, ", len(names)), ", ") + `)`
	if len(updates) > 0 {
		q += ` ON CONFLICT (` + quoteAll(keys) + `) DO UPDATE SET ` + strings.Join(updates, ", ")
	} else {
		q += ` ON CONFLICT DO NOTHING`
	}
	_, err = db.ExecContext(ctx, q, vals...)
	return err
}

func quote(c string) string { return `"` + c + `"` }

// DeleteSyncRow removes a row of project its owner removed.
func (in Instance) DeleteSyncRow(ctx context.Context, project, table, key string) error {
	_, col, err := syncSpec(table)
	if err != nil {
		return err
	}
	if table == "projects" {
		return nil // a project goes only when its user removes it
	}
	have, err := columns(ctx, in.Store.DB(), table)
	if err != nil {
		return err
	}
	var vals []json.RawMessage
	if err := json.Unmarshal([]byte(key), &vals); err != nil {
		return err
	}
	var pk []column
	for _, c := range have {
		if c.pk > 0 {
			pk = append(pk, c)
		}
	}
	slices.SortFunc(pk, func(a, b column) int { return a.pk - b.pk })
	if len(pk) != len(vals) {
		return fmt.Errorf("a %s key of %d values for %d columns", table, len(vals), len(pk))
	}
	conds, args := []string{quote(col) + " = ?"}, []any{project}
	for i, c := range pk {
		if c.name == col {
			continue
		}
		v, err := decodeValue(vals[i])
		if err != nil {
			return err
		}
		conds, args = append(conds, quote(c.name)+" = ?"), append(args, v)
	}
	_, err = in.Store.DB().ExecContext(ctx, `DELETE FROM `+table+` WHERE `+strings.Join(conds, " AND "), args...)
	return err
}
