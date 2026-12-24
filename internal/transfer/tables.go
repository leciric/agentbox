package transfer

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Most of what is exported is rows of state.db, carried as they are: a table's
// name, its columns and its rows, with the primary key that identifies a row
// on any instance. Carrying rows rather than Go structs keeps the format
// independent of the state package's types, and lets an archive from an older
// AgentBox (fewer columns) or a newer one (more) still merge: only the
// columns both sides have are written, and the rest take their defaults.
//
// Merging is by primary key, so importing the same rows twice adds nothing:
// a row whose key is new is added, one whose key is there with the same
// values is skipped, and one whose key is there with other values is a
// conflict, which keeps this instance's row and says so in the report.

// tableRows is one table's rows in an archive.
type tableRows struct {
	Table   string   `json:"table"`
	Columns []string `json:"columns"`
	// Key is the columns a row is matched by; empty when the table's own key
	// is an id local to one instance (token_usage's integer id), so rows are
	// matched by their whole content.
	Key  []string `json:"key,omitempty"`
	Rows [][]any  `json:"rows"`
}

// importedRows is tableRows as read back: values stay JSON until a column is
// known to be written.
type importedRows struct {
	Table   string              `json:"table"`
	Columns []string            `json:"columns"`
	Key     []string            `json:"key,omitempty"`
	Rows    [][]json.RawMessage `json:"rows"`
}

// tableSpec says which of a table's rows belong to a project's section.
type tableSpec struct {
	table string
	// where selects them, with every ? being the project's name.
	where string
	// omit are columns that stay behind: sign-ins, ids local to this
	// instance, what is chosen again on import.
	omit []string
}

type column struct {
	name string
	pk   int // position in the primary key, from 1; 0 when not in it
}

// columns is a table's ordinary columns, generated ones left out (SQLite
// computes those), and chat_items' pack, which names a row of this database:
// what leaves it is whole (dumpChats), and what an older AgentBox let out with
// one doesn't bring it in.
func columns(ctx context.Context, q querier, table string) ([]column, error) {
	rows, err := q.QueryContext(ctx, `SELECT name, pk, hidden FROM pragma_table_xinfo(?)`, table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var cols []column
	for rows.Next() {
		var c column
		var hidden int
		if err := rows.Scan(&c.name, &c.pk, &hidden); err != nil {
			return nil, err
		}
		if hidden == 0 && (table != chatItems || c.name != state.PackedColumn) {
			cols = append(cols, c)
		}
	}
	if len(cols) == 0 && rows.Err() == nil {
		return nil, fmt.Errorf("this AgentBox has no table %s: %w", table, errNoTable)
	}
	return cols, rows.Err()
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type execer interface {
	querier
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// errNoTable is a table this AgentBox doesn't have.
var errNoTable = errors.New("no such table")

// dump reads a spec's rows for a project.
func dump(ctx context.Context, q querier, spec tableSpec, project string) (tableRows, error) {
	args := make([]any, strings.Count(spec.where, "?"))
	for i := range args {
		args[i] = project
	}
	return dumpWhere(ctx, q, spec, args...)
}

// dumpWhere reads a spec's rows with args for its where clause's ?s.
func dumpWhere(ctx context.Context, q querier, spec tableSpec, args ...any) (tableRows, error) {
	cols, err := columns(ctx, q, spec.table)
	if err != nil {
		return tableRows{}, err
	}
	t := tableRows{Table: spec.table, Rows: [][]any{}}
	var key []column
	keyOmitted := false
	for _, c := range cols {
		if slices.Contains(spec.omit, c.name) {
			keyOmitted = keyOmitted || c.pk > 0
			continue
		}
		t.Columns = append(t.Columns, c.name)
		if c.pk > 0 {
			key = append(key, c)
		}
	}
	if !keyOmitted {
		slices.SortFunc(key, func(a, b column) int { return a.pk - b.pk })
		for _, c := range key {
			t.Key = append(t.Key, c.name)
		}
	}
	query := func(extra string) string {
		return `SELECT ` + quoteAll(t.Columns) + extra + ` FROM ` + spec.table + ` WHERE ` + spec.where + orderBy(t.Key)
	}
	if spec.table == chatItems {
		return t, dumpChats(ctx, q, &t, query(`, coalesce(`+state.PackedColumn+`, 0)`), args...)
	}
	rows, err := q.QueryContext(ctx, query(""), args...)
	if err != nil {
		return t, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		vals, ptrs := scanned(len(t.Columns))
		if err := rows.Scan(ptrs...); err != nil {
			return t, err
		}
		t.add(vals)
	}
	return t, rows.Err()
}

func scanned(n int) (vals, ptrs []any) {
	vals, ptrs = make([]any, n), make([]any, n)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	return vals, ptrs
}

// add adds a row as read, masked and encoded.
func (t *tableRows) add(vals []any) {
	for i, v := range vals {
		vals[i] = encodeValue(maskText(t.Table, t.Columns[i], t.Key, v))
	}
	t.Rows = append(t.Rows, vals)
}

const chatItems = "chat_items"

// dumpChats reads chat_items' rows with query, whose last column is the row's
// pack, making whole those that are packed.
func dumpChats(ctx context.Context, q querier, t *tableRows, query string, args ...any) error {
	id, data := slices.Index(t.Columns, "id"), slices.Index(t.Columns, "data")
	var read [][]any
	whole := map[int]*[]byte{}
	if err := state.Unpacked(ctx, q, func() ([]*state.PackedItem, error) {
		read = nil
		clear(whole)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var packed []*state.PackedItem
		for rows.Next() {
			vals, ptrs := scanned(len(t.Columns))
			var pack int64
			if err := rows.Scan(append(ptrs, &pack)...); err != nil {
				return nil, err
			}
			if pack != 0 {
				stub := []byte(vals[data].(string))
				whole[len(read)] = &stub
				packed = append(packed, &state.PackedItem{Pack: pack, ID: vals[id].(string), Data: &stub})
			}
			read = append(read, vals)
		}
		return packed, rows.Err()
	}); err != nil {
		return err
	}
	for i, vals := range read {
		if b := whole[i]; b != nil {
			vals[data] = string(*b)
		}
		t.add(vals)
	}
	return nil
}

// orderBy keeps an export of unchanged data byte for byte the same, which a
// sync comparing hashes relies on.
func orderBy(key []string) string {
	if len(key) == 0 {
		return " ORDER BY rowid"
	}
	return " ORDER BY " + quoteAll(key)
}

func quoteAll(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = `"` + c + `"`
	}
	return strings.Join(q, ", ")
}

// encodeValue is a column's value as the archive holds it: JSON's own types,
// and bytes (an icon, a skill's file) as {"b64": "…"}.
func encodeValue(v any) any {
	if b, ok := v.([]byte); ok {
		return map[string]string{"b64": base64.StdEncoding.EncodeToString(b)}
	}
	return v
}

// decodeValue is encodeValue's other half: what to write into a column.
func decodeValue(raw json.RawMessage) (any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	switch raw[0] {
	case '"':
		var s string
		err := json.Unmarshal(raw, &s)
		return s, err
	case '{':
		var b struct {
			B64 string `json:"b64"`
		}
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, err
		}
		return base64.StdEncoding.DecodeString(b.B64)
	case 't', 'f':
		var v bool
		err := json.Unmarshal(raw, &v)
		return v, err
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, err
	}
	if i, err := n.Int64(); err == nil {
		return i, nil
	}
	return n.Float64()
}

// same compares a value read from this instance with one from the archive.
func same(local, imported any) bool {
	a, _ := json.Marshal(encodeValue(local))
	b, _ := json.Marshal(encodeValue(imported))
	return string(a) == string(b)
}

// rowRewrite changes an imported row before it is matched and written, by
// column; it may drop the row by returning false.
type rowRewrite func(row map[string]any) bool

// commandRow says whether a row of an archive is of a connector that runs a
// command on the user's computer, or would touch the one of that name here:
// only the user adds, changes or turns on one of those, on that computer.
func commandRow(ctx context.Context, tx execer, table string, row map[string]any) (bool, error) {
	var name any
	switch table {
	case "connectors":
		if row["command"] != nil || row["command_env"] != nil {
			return true, nil
		}
		if row["project"] != "" {
			return false, nil
		}
		name = row["name"]
	case "connector_projects":
		name = row["connector"]
	default:
		return false, nil
	}
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM connectors WHERE project = '' AND name = ? AND command IS NOT NULL`, name).Scan(&n)
	return n > 0, err
}

// wholeChats reads this instance's packed chat items for merge, a chat at a
// time: an archive's rows come chat by chat, and each pack holds many.
type wholeChats struct {
	chat  string
	items map[string]string
}

// whole is the data of the chat item with key, a whole one, which is data
// unless the item is packed.
func (w *wholeChats) whole(ctx context.Context, q querier, vals []any, key []string, data any) (any, error) {
	at := func(col string) string {
		s, _ := vals[slices.Index(key, col)].(string)
		return s
	}
	for _, col := range []string{"project", "agent", "id"} {
		if !slices.Contains(key, col) {
			return data, nil
		}
	}
	if chat := at("project") + "/" + at("agent"); w.chat != chat || w.items == nil {
		t := tableRows{Table: chatItems, Columns: []string{"id", "data"}}
		if err := dumpChats(ctx, q, &t, `SELECT id, data, pack FROM chat_items WHERE project = ? AND agent = ? AND pack IS NOT NULL`, at("project"), at("agent")); err != nil {
			return nil, err
		}
		w.chat, w.items = chat, make(map[string]string, len(t.Rows))
		for _, row := range t.Rows {
			w.items[row[0].(string)] = row[1].(string)
		}
	}
	if s, ok := w.items[at("id")]; ok {
		return s, nil
	}
	return data, nil
}

// merge writes a table's imported rows that this instance doesn't have.
func merge(ctx context.Context, tx execer, t importedRows, rewrite rowRewrite, c *Counts) error {
	cols, err := columns(ctx, tx, t.Table)
	if err != nil {
		return err
	}
	local := map[string]bool{}
	for _, col := range cols {
		local[col.name] = true
	}
	var use []int // the archive's columns this instance has
	for i, name := range t.Columns {
		if local[name] {
			use = append(use, i)
		}
	}
	for _, k := range t.Key {
		if !local[k] {
			return fmt.Errorf("%s: this AgentBox has no column %s", t.Table, k)
		}
	}
	names := make([]string, len(use))
	for i, u := range use {
		names[i] = t.Columns[u]
	}
	insert := `INSERT INTO ` + t.Table + ` (` + quoteAll(names) + `) VALUES (` + strings.TrimSuffix(strings.Repeat("?, ", len(names)), ", ") + `)`
	var match string
	if len(t.Key) > 0 {
		match = `SELECT ` + quoteAll(names) + ` FROM ` + t.Table + ` WHERE ` + conditions(t.Key, " = ?", " AND ")
	} else {
		match = `SELECT 1 FROM ` + t.Table + ` WHERE ` + conditions(names, " IS ?", " AND ")
	}
	var mine wholeChats
	for _, raw := range t.Rows {
		if len(raw) != len(t.Columns) {
			return fmt.Errorf("%s: a row has %d values for %d columns", t.Table, len(raw), len(t.Columns))
		}
		row := make(map[string]any, len(t.Columns))
		for i, name := range t.Columns {
			v, err := decodeValue(raw[i])
			if err != nil {
				return fmt.Errorf("%s.%s: %w", t.Table, name, err)
			}
			row[name] = maskText(t.Table, name, t.Key, v)
		}
		if rewrite != nil && !rewrite(row) {
			continue
		}
		if command, err := commandRow(ctx, tx, t.Table, row); err != nil {
			return err
		} else if command {
			c.Skipped++
			continue
		}
		vals := make([]any, len(names))
		for i, name := range names {
			vals[i] = row[name]
		}
		if len(t.Key) > 0 {
			keyVals := make([]any, len(t.Key))
			for i, k := range t.Key {
				keyVals[i] = row[k]
			}
			have := make([]any, len(names))
			ptrs := make([]any, len(names))
			for i := range have {
				ptrs[i] = &have[i]
			}
			err := tx.QueryRowContext(ctx, match, keyVals...).Scan(ptrs...)
			if err == nil {
				if i := slices.Index(names, "data"); t.Table == chatItems && i >= 0 && !same(have[i], vals[i]) {
					if have[i], err = mine.whole(ctx, tx, keyVals, t.Key, have[i]); err != nil {
						return err
					}
				}
				var differ []int
				for i, name := range names {
					if !c.how.isLocal(t.Table, name) && !same(have[i], vals[i]) {
						differ = append(differ, i)
					}
				}
				if len(differ) == 0 {
					c.Skipped++
					continue
				}
				id := c.conflictID(t.Table, keyVals)
				cols := make([]string, len(differ))
				fields := make([]api.TransferConflictField, len(differ))
				for i, d := range differ {
					cols[i] = names[d]
					fields[i] = api.TransferConflictField{Name: names[d], Mine: shown(have[d]), Theirs: shown(vals[d])}
				}
				if c.how.Take[id] {
					args := make([]any, 0, len(differ)+len(keyVals))
					for _, d := range differ {
						args = append(args, vals[d])
					}
					if _, err := tx.ExecContext(ctx, `UPDATE `+t.Table+` SET `+conditions(cols, " = ?", ", ")+` WHERE `+conditions(t.Key, " = ?", " AND "), append(args, keyVals...)...); err != nil {
						return fmt.Errorf("updating %s: %w", t.Table, err)
					}
					c.Updated++
					continue
				}
				c.conflict(fmt.Sprintf("%s %s: this instance's differs in %s, kept", t.Table, describeKey(keyVals), strings.Join(cols, ", ")))
				c.choice(id, labelOf(row, keyVals), fields...)
				continue
			}

			if err != sql.ErrNoRows {
				return err
			}
		} else {
			var one int
			err := tx.QueryRowContext(ctx, match, vals...).Scan(&one)
			if err == nil {
				c.Skipped++
				continue
			}
			if err != sql.ErrNoRows {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, insert, vals...); err != nil {
			return fmt.Errorf("adding to %s: %w", t.Table, err)
		}
		c.Added++
	}
	return nil
}

func conditions(cols []string, op, sep string) string {
	c := make([]string, len(cols))
	for i, name := range cols {
		c[i] = `"` + name + `"` + op
	}
	return strings.Join(c, sep)
}

func describeKey(vals []any) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = fmt.Sprint(v)
	}
	return strings.Join(parts, "/")
}
