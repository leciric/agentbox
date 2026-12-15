package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Leads talking across paired AgentBoxes (internal/daemon/pairedleads.go):
// which projects take messages from the other AgentBox's leads, what was
// received from it, and, on an owner, what waits for a peer to read it.

// ShareRemoteLeadProjects is, on a peer, the projects of its own whose leads
// the leads of remote's projects may message: none by default.
func (s *Store) ShareRemoteLeadProjects(ctx context.Context, remote string) ([]string, error) {
	return s.leadProjects(ctx, `SELECT lead_projects FROM share_remotes WHERE id = ?`, remote)
}

// SetShareRemoteLeadProjects sets them.
func (s *Store) SetShareRemoteLeadProjects(ctx context.Context, remote string, projects []string) error {
	return s.setLeadProjects(ctx, `UPDATE share_remotes SET lead_projects = ? WHERE id = ?`, remote, projects)
}

// SharePeerLeadProjects is, on an owner, the projects of peer's own whose
// leads this machine's leads may message, as the peer last said.
func (s *Store) SharePeerLeadProjects(ctx context.Context, peer string) ([]string, error) {
	return s.leadProjects(ctx, `SELECT lead_projects FROM share_peers WHERE id = ?`, peer)
}

// SetSharePeerLeadProjects keeps what the peer said.
func (s *Store) SetSharePeerLeadProjects(ctx context.Context, peer string, projects []string) error {
	return s.setLeadProjects(ctx, `UPDATE share_peers SET lead_projects = ? WHERE id = ?`, peer, projects)
}

func (s *Store) leadProjects(ctx context.Context, query, id string) ([]string, error) {
	var raw string
	if err := s.db.QueryRowContext(ctx, query, id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("pairing %s: %w", id, ErrNotFound)
		}
		return nil, err
	}
	out := []string{}
	_ = json.Unmarshal([]byte(raw), &out)
	return out, nil
}

func (s *Store) setLeadProjects(ctx context.Context, query, id string, projects []string) error {
	if projects == nil {
		projects = []string{}
	}
	raw, _ := json.Marshal(projects)
	res, err := s.db.ExecContext(ctx, query, string(raw), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("pairing %s: %w", id, ErrNotFound)
	}
	return nil
}

// Statuses of a PairedLeadOp.
const (
	PairedOpHeld = "held" // waits for this machine's user to let the two projects talk
	PairedOpDone = "done" // delivered, or refused and said so
)

// PairedLeadOp is something the other AgentBox's lead sent: Body is it as it
// came, Project this machine's project it is for, and Peer the other
// project as it is named here ("<remote>~<project>").
type PairedLeadOp struct {
	Key, Origin, Project, Peer, Status string
	Body                               []byte
	Created                            time.Time
}

// AddPairedLeadOp keeps op, and says false when one with its key is kept
// already: it came again.
func (s *Store) AddPairedLeadOp(ctx context.Context, op PairedLeadOp) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO paired_lead_ops (op_key, origin, project, peer, status, body, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, op.Key, op.Origin, op.Project, op.Peer, op.Status, op.Body, op.Created.UnixMilli())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// PairedLeadOpSeen says whether an op with key was kept.
func (s *Store) PairedLeadOpSeen(ctx context.Context, key string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM paired_lead_ops WHERE op_key = ?`, key).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// HeldPairedLeadOps lists the ops held for the user's approval, oldest first;
// for one pair of projects when project is set.
func (s *Store) HeldPairedLeadOps(ctx context.Context, project, peer string) ([]PairedLeadOp, error) {
	where, args := `WHERE status = ?`, []any{PairedOpHeld}
	if project != "" {
		where += ` AND project = ? AND peer = ?`
		args = append(args, project, peer)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT op_key, origin, project, peer, status, body, created_at FROM paired_lead_ops `+where+` ORDER BY created_at, rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []PairedLeadOp
	for rows.Next() {
		var op PairedLeadOp
		var created int64
		if err := rows.Scan(&op.Key, &op.Origin, &op.Project, &op.Peer, &op.Status, &op.Body, &created); err != nil {
			return nil, err
		}
		op.Created = time.UnixMilli(created)
		out = append(out, op)
	}
	return out, rows.Err()
}

// DonePairedLeadOp marks a held op done.
func (s *Store) DonePairedLeadOp(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE paired_lead_ops SET status = ? WHERE op_key = ?`, PairedOpDone, key)
	return err
}

// ForgetPairedLeadOps forgets the ops from origin, a pairing removed, and the
// done ones older than before.
func (s *Store) ForgetPairedLeadOps(ctx context.Context, origin string, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM paired_lead_ops WHERE origin = ? OR (status = ? AND created_at < ?)`,
		origin, PairedOpDone, before.UnixMilli())
	return err
}

// ShareDown is, on an owner, an op its leads sent a peer's, kept until the
// peer acknowledges it.
type ShareDown struct {
	ID      int64
	Peer    string
	Key     string
	Body    []byte
	Created time.Time
}

// AddShareDown keeps an op for peer.
func (s *Store) AddShareDown(ctx context.Context, d ShareDown) (ShareDown, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO share_downbox (peer_id, op_key, body, created_at) VALUES (?, ?, ?, ?)`,
		d.Peer, d.Key, d.Body, d.Created.UnixMilli())
	if err != nil {
		return ShareDown{}, err
	}
	d.ID, err = res.LastInsertId()
	return d, err
}

// ShareDownbox lists what waits for peer, oldest first.
func (s *Store) ShareDownbox(ctx context.Context, peer string) ([]ShareDown, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, peer_id, op_key, body, created_at FROM share_downbox WHERE peer_id = ? ORDER BY id`, peer)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ShareDown
	for rows.Next() {
		var d ShareDown
		var created int64
		if err := rows.Scan(&d.ID, &d.Peer, &d.Key, &d.Body, &created); err != nil {
			return nil, err
		}
		d.Created = time.UnixMilli(created)
		out = append(out, d)
	}
	return out, rows.Err()
}

// AckShareDown forgets what peer said it has.
func (s *Store) AckShareDown(ctx context.Context, peer string, keys []string) error {
	for _, k := range keys {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM share_downbox WHERE peer_id = ? AND op_key = ?`, peer, k); err != nil {
			return err
		}
	}
	return nil
}
