package state

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"

	"agentbox/internal/api"
	"agentbox/internal/redact"
	"agentbox/internal/trace"
)

// Past agents' tool calls and thoughts, compressed.
//
// They are most of state.db, and nobody searches them: what tools printed,
// both sides of every edit, what the model thought. One by one they are too
// small to compress well, so an agent's are packed many together, packSize of
// them at a time, into a row of chat_packs. Nothing is lost: a pack holds each
// item's JSON byte for byte.
//
// The item's own row stays, with its place in the conversation. Its data
// becomes a stub, the same item without its output, diffs, command or
// thought, and its pack says where the rest is. A stub is an ordinary item to
// SQL: search_text, author, chat_items_created and the kind and tool name that
// queries ask for all read as they did, so no index changes when a row is
// packed. To read an item whole, in Go, go through Unpacked, as ChatItems
// does; data read in any other way may be a stub.
//
// Whatever writes to a row unpacks it, and a pack goes with the last row in it.
// Triggers see to both, so an older AgentBox on the same database does it too.
// It shows a packed call with PackedNote for its output, and this one, back on
// the database, reads it whole.
//
// A stub whose pack doesn't have the item is given as it is. That is a row an
// older AgentBox exported from another database, pack number and all: items
// are found in a pack by id, so it never reads as somebody else's.

// toPackSQL reads which of a chat's items PackChat looks at.
const toPackSQL = `SELECT id FROM chat_items
	WHERE project = ? AND agent = ? AND pack IS NULL AND length(data) > ? AND json_valid(data)
		AND json_extract(data, '$.kind') IN ('tool', 'thought')
	ORDER BY position`

// PackedNote stands in a stub for what is in the pack.
const PackedNote = "[compressed by a newer AgentBox]"

const (
	// packSize is how much JSON goes in a pack. Four times as much would save
	// a tenth more, and make every read of one item decompress four times as
	// much and every batch hold the write lock longer.
	packSize = 256 << 10
	// packAtLeast is how much shorter its stub has to make an item for it to be
	// packed.
	packAtLeast = 400
	// packedTitle is how much of a long title a stub keeps, and
	// packedTitleEnd how much of that is its end, which ToolCallsNamed asks
	// about. A command's title is the whole command.
	packedTitle    = 200
	packedTitleEnd = 60
)

// packStub is an item's stub, and whether the item is one to pack: a tool call
// that has ended or a finished thought, with enough to it.
func packStub(id string, data []byte) (string, bool) {
	var it api.ChatItem
	if json.Unmarshal(data, &it) != nil || it.ID != id || it.Streaming {
		return "", false
	}
	switch {
	case it.Kind == "tool" && it.Tool != nil:
		t := it.Tool
		if t.Status == "pending" || t.Status == "in_progress" {
			return "", false // a chat that loads it settles it, by writing it
		}
		t.Output, t.Diffs, t.Command = PackedNote, nil, ""
		if r := []rune(t.Title); len(r) > packedTitle {
			t.Title = string(r[:packedTitle-packedTitleEnd]) + "…" + string(r[len(r)-packedTitleEnd:])
		}
	case it.Kind == "thought":
		it.Text = PackedNote
	default:
		return "", false
	}
	stub, err := json.Marshal(it)
	if err != nil || len(stub)+packAtLeast > len(data) {
		return "", false
	}
	return string(stub), true
}

// packFormat is a pack's first byte: what follows is, compressed with zstd,
// each item's id and data, each after its length.
const packFormat = 1

type packEntry struct {
	id   string
	data []byte
}

var (
	packEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
		return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBetterCompression),
			zstd.WithEncoderConcurrency(1), zstd.WithLowerEncoderMem(true), zstd.WithWindowSize(packSize*2))
	})
	packDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
		return zstd.NewReader(nil, zstd.WithDecoderConcurrency(2), zstd.WithDecoderLowmem(true))
	})
)

func encodePack(entries []packEntry) ([]byte, error) {
	enc, err := packEncoder()
	if err != nil {
		return nil, err
	}
	var raw []byte
	for _, e := range entries {
		raw = binary.AppendUvarint(raw, uint64(len(e.id)))
		raw = append(raw, e.id...)
		raw = binary.AppendUvarint(raw, uint64(len(e.data)))
		raw = append(raw, e.data...)
	}
	return enc.EncodeAll(raw, []byte{packFormat}), nil
}

func decodePack(pack []byte) ([]packEntry, error) {
	if len(pack) == 0 || pack[0] != packFormat {
		return nil, errors.New("not a pack this AgentBox can read")
	}
	dec, err := packDecoder()
	if err != nil {
		return nil, err
	}
	raw, err := dec.DecodeAll(pack[1:], nil)
	if err != nil {
		return nil, err
	}
	field := func() ([]byte, error) {
		n, w := binary.Uvarint(raw)
		if w <= 0 || n > uint64(len(raw)-w) {
			return nil, errors.New("a pack cut short")
		}
		b := raw[w : w+int(n) : w+int(n)]
		raw = raw[w+int(n):]
		return b, nil
	}
	var out []packEntry
	for len(raw) > 0 {
		id, err := field()
		if err != nil {
			return nil, err
		}
		data, err := field()
		if err != nil {
			return nil, err
		}
		out = append(out, packEntry{string(id), data})
	}
	return out, nil
}

// PackedItem is a chat_items row read with a pack: where to put its data.
type PackedItem struct {
	Pack int64
	ID   string
	Data *[]byte // the stub, replaced with the whole
}

// Unpacked runs read, which reads chat_items rows and returns those that have
// a pack, and makes their data whole.
//
// The rows and the packs are read one after the other, and a chat can write in
// between, which takes a row out of its pack and may delete the pack. read is
// then run again: the row it finds is whole by itself. A pack's number is never
// used again and what is in it never changes, so one that is there is right.
//
// A pack that can't be read leaves its items as stubs, and the others whole:
// the error is then an ErrPack.
func Unpacked(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, read func() ([]*PackedItem, error)) error {
	for try := 1; ; try++ {
		items, err := read()
		if err != nil {
			return err
		}
		gone, err := unpack(ctx, q, items)
		if (err != nil && !errors.Is(err, ErrPack)) || !gone || try == 3 {
			return err
		}
	}
}

// ErrPack is compressed chat items that can't be read: damaged, or a newer
// AgentBox's.
var ErrPack = errors.New("compressed chat items that can't be read")

// unpack makes items whole. gone says that a pack wasn't there.
func unpack(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, items []*PackedItem) (gone bool, err error) {
	byPack := map[int64][]*PackedItem{}
	for _, it := range items {
		byPack[it.Pack] = append(byPack[it.Pack], it)
	}
	var unreadable error
	for id, items := range byPack {
		var pack []byte
		err := q.QueryRowContext(ctx, `SELECT data FROM chat_packs WHERE id = ?`, id).Scan(&pack)
		if errors.Is(err, sql.ErrNoRows) {
			gone = true
			continue
		}
		if err != nil {
			return false, err
		}
		entries, err := decodePack(pack)
		if err != nil {
			unreadable = fmt.Errorf("%w: pack %d: %v", ErrPack, id, err)
			continue
		}
		whole := make(map[string][]byte, len(entries))
		for _, e := range entries {
			whole[e.id] = e.data
		}
		for _, it := range items {
			if data, ok := whole[it.ID]; ok {
				*it.Data = data
			}
		}
	}
	return gone, unreadable
}

// PackedColumn is chat_items' column that names a row's pack: a number of this
// database's, which means nothing in another.
const PackedColumn = "pack"

// PastChat is a past agent whose chat isn't packed yet.
type PastChat struct {
	Project, Agent string
	archivedAt     int64
}

// ChatsToPack lists the past agents archived before a time whose chats aren't
// packed yet, oldest first. One held aside to be restored isn't among them.
func (s *Store) ChatsToPack(ctx context.Context, before time.Time) ([]PastChat, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project, name, archived_at FROM archived_agents a
		WHERE archived_at < ? AND name NOT LIKE ? AND NOT EXISTS (
			SELECT 1 FROM chat_packed p WHERE p.project = a.project AND p.agent = a.name AND p.archived_at = a.archived_at)
		ORDER BY archived_at, project, name`, before.Unix(), "%"+restoringSuffix)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []PastChat
	for rows.Next() {
		var c PastChat
		if err := rows.Scan(&c.Project, &c.Agent, &c.archivedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PackResult is what packing a chat did.
type PackResult struct {
	Items         int
	Before, After int64 // bytes of JSON, and of the stubs and packs in its place
}

// errPackChanged is a row, or the agent, that changed under PackChat.
var errPackChanged = errors.New("the chat changed while it was being compressed")

// PackChat packs a past agent's chat, a pack at a time. Each is made with
// nothing locked, then written in a transaction of its own, so stopping
// between two loses nothing and running it again goes on from there. pause is
// called between them with how long the last one took, to let others write; it
// stops the packing by returning an error.
//
// A row is only replaced if it is still what was packed. If one isn't, or the
// agent was restored meanwhile, that pack isn't written and the chat is left
// for next time.
func (s *Store) PackChat(ctx context.Context, c PastChat, pause func(took time.Duration) error) (PackResult, error) {
	var res PackResult
	rows, err := s.db.QueryContext(ctx, toPackSQL, c.Project, c.Agent, packAtLeast)
	if err != nil {
		return res, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return res, err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}
	for len(ids) > 0 {
		start := time.Now()
		n, err := s.packSome(ctx, c, ids, &res)
		if err != nil {
			return res, err
		}
		ids = ids[n:]
		if err := pause(time.Since(start)); err != nil {
			return res, err
		}
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO chat_packed (project, agent, archived_at) VALUES (?, ?, ?)
		ON CONFLICT (project, agent) DO UPDATE SET archived_at = excluded.archived_at`, c.Project, c.Agent, c.archivedAt)
	return res, err
}

// packSome packs the first of ids, as many as fill a pack, and returns how
// many it went through.
func (s *Store) packSome(ctx context.Context, c PastChat, ids []string, res *PackResult) (int, error) {
	var entries []packEntry
	var stubs []string
	var before, after, taken int
	for _, id := range ids {
		if before >= packSize {
			break
		}
		taken++
		var data string
		err := s.db.QueryRowContext(ctx, `SELECT data FROM chat_items WHERE project = ? AND agent = ? AND id = ? AND pack IS NULL`, c.Project, c.Agent, id).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		stub, ok := packStub(id, []byte(data))
		if !ok {
			continue
		}
		entries, stubs = append(entries, packEntry{id, []byte(data)}), append(stubs, stub)
		before, after = before+len(data), after+len(stub)
	}
	if len(entries) == 0 {
		return taken, nil
	}
	pack, err := encodePack(entries)
	if err != nil {
		return 0, err
	}
	if after += len(pack); after >= before {
		return taken, nil
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var past int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM archived_agents WHERE project = ? AND name = ? AND archived_at = ?`, c.Project, c.Agent, c.archivedAt).Scan(&past); err != nil {
		return 0, err
	}
	if past == 0 {
		return 0, errPackChanged
	}
	id, err := addPack(ctx, tx, pack)
	if err != nil {
		return 0, err
	}
	stmt, err := tx.PrepareContext(ctx, `UPDATE chat_items SET data = ?, pack = ? WHERE project = ? AND agent = ? AND id = ? AND pack IS NULL AND data = ?`)
	if err != nil {
		return 0, err
	}
	defer func() { _ = stmt.Close() }()
	for i, e := range entries {
		r, err := stmt.ExecContext(ctx, stubs[i], id, c.Project, c.Agent, e.id, string(e.data))
		if err != nil {
			return 0, err
		}
		if n, _ := r.RowsAffected(); n != 1 {
			return 0, errPackChanged
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	res.Items += len(entries)
	res.Before += int64(before)
	res.After += int64(after)
	return taken, nil
}

func addPack(ctx context.Context, tx *trace.Tx, pack []byte) (int64, error) {
	r, err := tx.ExecContext(ctx, `INSERT INTO chat_packs (data) VALUES (?)`, pack)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// maskPacks masks the known secrets in what is packed, and returns how many
// rows it rewrote. A pack is never changed: the rows of one that has a secret
// move to a new one, which leaves out anything no row is left for, and the old
// one goes. A stub holds nothing its item doesn't, so it needs no look of its
// own.
func (s *Store) maskPacks(ctx context.Context) (int, error) {
	changed := 0
	for after := int64(0); ; {
		var id int64
		var pack []byte
		err := s.db.QueryRowContext(ctx, `SELECT id, data FROM chat_packs WHERE id > ? ORDER BY id LIMIT 1`, after).Scan(&id, &pack)
		if errors.Is(err, sql.ErrNoRows) {
			return changed, nil
		}
		if err != nil {
			return changed, err
		}
		after = id
		entries, err := decodePack(pack)
		if err != nil {
			s.gate.log("masking secrets: compressed chat items %d: %v", id, err)
			continue
		}
		masked := map[string][]byte{}
		found := false
		for _, e := range entries {
			data, hit := redact.MaskJSON(e.data)
			masked[e.id], found = data, found || hit
		}
		if !found {
			continue
		}
		n, err := s.repack(ctx, id, masked)
		if err != nil {
			return changed, err
		}
		changed += n
	}
}

// repack moves the rows of a pack to a new one, with the data given by id.
func (s *Store) repack(ctx context.Context, old int64, data map[string][]byte) (int, error) {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT rowid, id FROM chat_items WHERE pack = ? ORDER BY agent, position`, old)
	if err != nil {
		return 0, err
	}
	type row struct {
		rowid int64
		id    string
	}
	var in, out []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.rowid, &r.id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if _, ok := data[r.id]; ok {
			in = append(in, r)
		} else {
			out = append(out, r) // another database's, which would keep this pack
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, r := range out {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_items SET pack = NULL WHERE rowid = ?`, r.rowid); err != nil {
			return 0, err
		}
	}
	if len(in) == 0 {
		return 0, tx.Commit() // its chat was deleted since
	}
	entries := make([]packEntry, len(in))
	for i, r := range in {
		entries[i] = packEntry{r.id, data[r.id]}
	}
	pack, err := encodePack(entries)
	if err != nil {
		return 0, err
	}
	id, err := addPack(ctx, tx, pack)
	if err != nil {
		return 0, err
	}
	for i, r := range in {
		stub, ok := packStub(r.id, entries[i].data)
		in := any(id)
		if !ok { // masked, it is too short to be worth it
			stub, in = string(entries[i].data), nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE chat_items SET data = ?, pack = ? WHERE rowid = ?`, stub, in, r.rowid); err != nil {
			return 0, err
		}
	}
	return len(in), tx.Commit()
}

// PackedChats is how many past agents' chats are packed, and how many are
// still to be, for the app.
func (s *Store) PackedChats(ctx context.Context) (packed, left int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(p.agent), count(*) - count(p.agent) FROM archived_agents a
		LEFT JOIN chat_packed p ON p.project = a.project AND p.agent = a.name AND p.archived_at = a.archived_at
		WHERE a.name NOT LIKE ?`, "%"+restoringSuffix).Scan(&packed, &left)
	return packed, left, err
}
