package state

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"agentbox/internal/trace"
)

// Computer sync: a project kept in step across the user's AgentBox Connect
// computers (internal/daemon/projectsync.go). This is its storage; what goes
// in a record and how it is exchanged is the daemon's.

// SyncProject is a project this computer syncs, or holds from another
// computer that does.
type SyncProject struct {
	Project string
	// SyncID names the project on every computer, whatever it is called on
	// each: made by the computer that turned sync on.
	SyncID string
	// Owner is the Connect machine whose settings, notes and secrets of the
	// project count; OwnerName its name as last known.
	Owner, OwnerName string
	Enabled          bool
	CreatedAt        time.Time
}

// SyncRecord is one record of a synced project: the owner's, which only it
// writes, at the owner's sequence number Seq. Deleted is a tombstone. FP is a
// cheap fingerprint of what the record was made from, kept on the owner's own
// records so an unchanged one isn't built again; Hash is its body's.
type SyncRecord struct {
	SyncID, Owner, Kind, Key string
	Seq                      int64
	Deleted                  bool
	FP, Hash                 string
	Body                     []byte
	UpdatedAt                time.Time
}

// SyncPeer is how another computer last answered for a synced project.
type SyncPeer struct {
	SyncID, MachineID, Name string
	LastSynced, LastTry     time.Time
	Error, Approval         string
}

// ErrSyncIDTaken is a sync id another project here already has.
var ErrSyncIDTaken = errors.New("another project here is already synced as that project")

const syncProjectCols = `project, sync_id, owner, owner_name, enabled, created_at`

func scanSyncProject(r interface{ Scan(...any) error }) (SyncProject, error) {
	var p SyncProject
	var enabled int
	var created int64
	if err := r.Scan(&p.Project, &p.SyncID, &p.Owner, &p.OwnerName, &enabled, &created); err != nil {
		return p, err
	}
	p.Enabled, p.CreatedAt = enabled != 0, time.UnixMilli(created)
	return p, nil
}

// SyncProjectOf is a project's sync, or ErrNotFound.
func (s *Store) SyncProjectOf(ctx context.Context, project string) (SyncProject, error) {
	p, err := scanSyncProject(s.db.QueryRowContext(ctx, `SELECT `+syncProjectCols+` FROM sync_projects WHERE project = ?`, project))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// SyncProjectByID is the project synced as id, or ErrNotFound.
func (s *Store) SyncProjectByID(ctx context.Context, id string) (SyncProject, error) {
	p, err := scanSyncProject(s.db.QueryRowContext(ctx, `SELECT `+syncProjectCols+` FROM sync_projects WHERE sync_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// SyncProjects lists every project with a sync, on or off.
func (s *Store) SyncProjects(ctx context.Context) ([]SyncProject, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+syncProjectCols+` FROM sync_projects ORDER BY project`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SyncProject
	for rows.Next() {
		p, err := scanSyncProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveSyncProject adds a project's sync or changes it.
func (s *Store) SaveSyncProject(ctx context.Context, p SyncProject) error {
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	if other, err := s.SyncProjectByID(ctx, p.SyncID); err == nil && other.Project != p.Project {
		return ErrSyncIDTaken
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sync_projects (`+syncProjectCols+`) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (project) DO UPDATE SET sync_id = excluded.sync_id, owner = excluded.owner,
			owner_name = excluded.owner_name, enabled = excluded.enabled`,
		p.Project, p.SyncID, p.Owner, p.OwnerName, boolInt(p.Enabled), p.CreatedAt.UnixMilli())
	return err
}

// RemoveSyncProject forgets a project's sync and every record and peer it
// had.
func (s *Store) RemoveSyncProject(ctx context.Context, project string) error {
	p, err := s.SyncProjectOf(ctx, project)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{`DELETE FROM sync_records WHERE sync_id = ?`, `DELETE FROM sync_peers WHERE sync_id = ?`, `DELETE FROM sync_agents WHERE sync_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, p.SyncID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sync_projects WHERE project = ?`, project); err != nil {
		return err
	}
	return tx.Commit()
}

const syncRecordCols = `sync_id, owner, kind, key, seq, deleted, fp, hash, body, updated_at`

func scanSyncRecord(r interface{ Scan(...any) error }, withBody bool) (SyncRecord, error) {
	var rec SyncRecord
	var deleted int
	var updated int64
	var body []byte
	if err := r.Scan(&rec.SyncID, &rec.Owner, &rec.Kind, &rec.Key, &rec.Seq, &deleted, &rec.FP, &rec.Hash, &body, &updated); err != nil {
		return rec, err
	}
	rec.Deleted, rec.UpdatedAt = deleted != 0, time.UnixMilli(updated)
	if withBody {
		rec.Body = body
	}
	return rec, nil
}

func (s *Store) syncRecords(ctx context.Context, withBody bool, where string, args ...any) ([]SyncRecord, error) {
	cols := syncRecordCols
	if !withBody {
		cols = `sync_id, owner, kind, key, seq, deleted, fp, hash, NULL, updated_at`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM sync_records WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SyncRecord
	for rows.Next() {
		rec, err := scanSyncRecord(rows, withBody)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// SyncRecordsOf are a project's records of one owner, without their bodies,
// by kind and key.
func (s *Store) SyncRecordsOf(ctx context.Context, syncID, owner string) ([]SyncRecord, error) {
	return s.syncRecords(ctx, false, `sync_id = ? AND owner = ? ORDER BY kind, key`, syncID, owner)
}

// SyncRecordsOfKind are a project's records of one kind, every owner's,
// bodies included, tombstones left out.
func (s *Store) SyncRecordsOfKind(ctx context.Context, syncID, kind string) ([]SyncRecord, error) {
	return s.syncRecords(ctx, true, `sync_id = ? AND kind = ? AND deleted = 0 ORDER BY owner, key`, syncID, kind)
}

// SyncRecordsOfOwnerKind are one owner's records of one kind, bodies
// included, tombstones left out.
func (s *Store) SyncRecordsOfOwnerKind(ctx context.Context, syncID, owner, kind string) ([]SyncRecord, error) {
	return s.syncRecords(ctx, true, `sync_id = ? AND owner = ? AND kind = ? AND deleted = 0 ORDER BY key`, syncID, owner, kind)
}

// SyncRecord is one record, body included, or ErrNotFound.
func (s *Store) SyncRecord(ctx context.Context, syncID, owner, kind, key string) (SyncRecord, error) {
	rec, err := scanSyncRecord(s.db.QueryRowContext(ctx, `SELECT `+syncRecordCols+` FROM sync_records
		WHERE sync_id = ? AND owner = ? AND kind = ? AND key = ?`, syncID, owner, kind, key), true)
	if errors.Is(err, sql.ErrNoRows) {
		return rec, ErrNotFound
	}
	return rec, err
}

// SyncVector is the highest sequence number this computer holds of each
// owner's records of a project. As each owner numbers its own writes and a
// pull takes them in order, it says everything up to it is here.
func (s *Store) SyncVector(ctx context.Context, syncID string) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT owner, MAX(seq) FROM sync_records WHERE sync_id = ? GROUP BY owner`, syncID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var owner string
		var seq int64
		if err := rows.Scan(&owner, &seq); err != nil {
			return nil, err
		}
		out[owner] = seq
	}
	return out, rows.Err()
}

// SyncRecordsAfter are the records of a project newer than have says this
// computer's peer holds, in each owner's order: at most limit of them, and at
// most maxBytes of bodies (at least one record). more says there are others.
func (s *Store) SyncRecordsAfter(ctx context.Context, syncID string, have map[string]int64, limit int, maxBytes int64) (out []SyncRecord, more bool, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+syncRecordCols+` FROM sync_records WHERE sync_id = ? ORDER BY owner, seq`, syncID)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	var size int64
	for rows.Next() {
		rec, err := scanSyncRecord(rows, true)
		if err != nil {
			return nil, false, err
		}
		if rec.Seq <= have[rec.Owner] {
			continue
		}
		if len(out) >= limit || (len(out) > 0 && size+int64(len(rec.Body)) > maxBytes) {
			return out, true, nil
		}
		size += int64(len(rec.Body))
		out = append(out, rec)
	}
	return out, false, rows.Err()
}

// NextSyncSeq is the sequence number owner's next write of a project takes.
func (s *Store) NextSyncSeq(ctx context.Context, syncID, owner string) (int64, error) {
	var seq sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM sync_records WHERE sync_id = ? AND owner = ?`, syncID, owner).Scan(&seq)
	return seq.Int64 + 1, err
}

// PutSyncRecords writes records, each replacing the one of its owner, kind
// and key, in one transaction. A record older than the one held is skipped:
// an owner's writes only move forward.
func (s *Store) PutSyncRecords(ctx context.Context, recs []SyncRecord) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range recs {
		if r.UpdatedAt.IsZero() {
			r.UpdatedAt = time.Now()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sync_records (`+syncRecordCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (sync_id, owner, kind, key) DO UPDATE SET seq = excluded.seq, deleted = excluded.deleted,
				fp = excluded.fp, hash = excluded.hash, body = excluded.body, updated_at = excluded.updated_at
			WHERE excluded.seq > sync_records.seq OR (excluded.seq = sync_records.seq AND excluded.fp != sync_records.fp)`,
			r.SyncID, r.Owner, r.Kind, r.Key, r.Seq, boolInt(r.Deleted), r.FP, r.Hash, r.Body, r.UpdatedAt.UnixMilli()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SyncPeers are how the other computers last answered for a project.
func (s *Store) SyncPeers(ctx context.Context, syncID string) ([]SyncPeer, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT sync_id, machine_id, name, last_synced, last_try, error, approval
		FROM sync_peers WHERE sync_id = ? ORDER BY name, machine_id`, syncID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SyncPeer
	for rows.Next() {
		var p SyncPeer
		var synced, tried int64
		if err := rows.Scan(&p.SyncID, &p.MachineID, &p.Name, &synced, &tried, &p.Error, &p.Approval); err != nil {
			return nil, err
		}
		p.LastSynced, p.LastTry = unixMilliOrZero(synced), unixMilliOrZero(tried)
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveSyncPeer records how another computer answered. A zero LastSynced
// keeps the one held: a failed try doesn't forget the last success.
func (s *Store) SaveSyncPeer(ctx context.Context, p SyncPeer) error {
	var synced int64
	if !p.LastSynced.IsZero() {
		synced = p.LastSynced.UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sync_peers (sync_id, machine_id, name, last_synced, last_try, error, approval)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (sync_id, machine_id) DO UPDATE SET name = excluded.name,
			last_synced = CASE WHEN excluded.last_synced = 0 THEN sync_peers.last_synced ELSE excluded.last_synced END,
			last_try = excluded.last_try, error = excluded.error, approval = excluded.approval`,
		p.SyncID, p.MachineID, p.Name, synced, p.LastTry.UnixMilli(), p.Error, p.Approval)
	return err
}

func unixMilliOrZero(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}
