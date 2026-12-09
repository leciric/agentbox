package hub

import (
	"context"
	"time"
)

// Replica is a hub process sharing the database with others (cluster.go).
type Replica struct {
	ID string
	// Address is where the other replicas reach it: host:port of its
	// internal listener.
	Address   string
	Version   string
	StartedAt time.Time
	SeenAt    time.Time // its last heartbeat
	Draining  bool
}

// TunnelOwner is the replica a runner's or environment's tunnel is up on.
// Conn tells one connection from the next of the same tunnel, so that a
// replica dropping an old one doesn't take the record of a new one.
type TunnelOwner struct {
	Kind        string // tunnelRunner or tunnelEnvironment
	ID          string // the placement or environment
	Replica     string
	Conn        string
	ConnectedAt time.Time
	ActiveAt    time.Time
	// Address is the replica's (Replica.Address), when read back.
	Address string
}

// ClusterStore is what several replicas share (clusterstore.go): who they
// are, which holds which tunnel, and short-lived records that used to be one
// process's memory.
type ClusterStore interface {
	// SaveReplica adds a replica or records its heartbeat.
	SaveReplica(ctx context.Context, r Replica) error
	// DeleteReplica removes a replica and the tunnels it held.
	DeleteReplica(ctx context.Context, id string) error
	// PruneReplicas removes the replicas not seen since before, and the
	// tunnels they held: they died without a word.
	PruneReplicas(ctx context.Context, before time.Time) (int, error)

	// TakeTunnel records that a replica holds a tunnel, replacing whichever
	// held it before.
	TakeTunnel(ctx context.Context, t TunnelOwner) error
	// RestoreTunnel records a tunnel only when it has no record.
	RestoreTunnel(ctx context.Context, t TunnelOwner) error
	// ReleaseTunnel forgets a tunnel, if it is still that connection's;
	// false when another connection took it since.
	ReleaseTunnel(ctx context.Context, kind, id, conn string) (bool, error)
	// TouchTunnel records that a tunnel was used.
	TouchTunnel(ctx context.Context, kind, id, conn string, at time.Time) error
	// TunnelOwner is the replica holding a tunnel, if it was seen since
	// alive; ErrNotFound otherwise.
	TunnelOwner(ctx context.Context, kind, id string, alive time.Time) (TunnelOwner, error)
	// TunnelOwners is every tunnel of a kind held by a replica seen since
	// alive, by ID.
	TunnelOwners(ctx context.Context, kind string, alive time.Time) (map[string]TunnelOwner, error)

	// Short-lived records, by kind and ID, each with a tag to count or
	// delete them by, and a value. One that expired is no such record.
	// PutEphemeral answers ErrExists for an ID taken.
	PutEphemeral(ctx context.Context, kind, id, tag, value string, expires time.Time) error
	Ephemeral(ctx context.Context, kind, id string, now time.Time) (string, error)
	// TakeEphemeral deletes a record and answers it, so only one caller
	// ever gets it.
	TakeEphemeral(ctx context.Context, kind, id string, now time.Time) (string, error)
	// SwapEphemeral replaces a record's value, only while it is still old;
	// ErrNotFound otherwise.
	SwapEphemeral(ctx context.Context, kind, id, old, value string, now time.Time) error
	// CountEphemeral counts a kind's records with tag, or all of them for "".
	CountEphemeral(ctx context.Context, kind, tag string, now time.Time) (int, error)
	DeleteEphemeralTag(ctx context.Context, kind, tag string) error
	PruneEphemeral(ctx context.Context, now time.Time) error
}

func (s *SQLStore) SaveReplica(ctx context.Context, r Replica) error {
	_, err := s.exec(ctx, `INSERT INTO hub_replicas (id, address, version, started_at, seen_at, draining) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET address = excluded.address, version = excluded.version, seen_at = excluded.seen_at, draining = excluded.draining`,
		r.ID, r.Address, r.Version, millis(r.StartedAt), millis(r.SeenAt), boolInt(r.Draining))
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *SQLStore) DeleteReplica(ctx context.Context, id string) error {
	if _, err := s.exec(ctx, `DELETE FROM hub_tunnels WHERE replica = ?`, id); err != nil {
		return err
	}
	_, err := s.exec(ctx, `DELETE FROM hub_replicas WHERE id = ?`, id)
	return err
}

func (s *SQLStore) PruneReplicas(ctx context.Context, before time.Time) (int, error) {
	// One transaction: a heartbeat landing between the two would leave a
	// replica with its row and none of its tunnels'.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM hub_replicas WHERE seen_at < ?`), millis(before))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM hub_tunnels WHERE replica NOT IN (SELECT id FROM hub_replicas)`); err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}

func (s *SQLStore) TakeTunnel(ctx context.Context, t TunnelOwner) error {
	_, err := s.exec(ctx, `INSERT INTO hub_tunnels (kind, id, replica, conn, connected_at, active_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, id) DO UPDATE SET replica = excluded.replica, conn = excluded.conn, connected_at = excluded.connected_at, active_at = excluded.active_at`,
		t.Kind, t.ID, t.Replica, t.Conn, millis(t.ConnectedAt), millis(t.ActiveAt))
	return err
}

func (s *SQLStore) RestoreTunnel(ctx context.Context, t TunnelOwner) error {
	_, err := s.exec(ctx, `INSERT INTO hub_tunnels (kind, id, replica, conn, connected_at, active_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, id) DO NOTHING`,
		t.Kind, t.ID, t.Replica, t.Conn, millis(t.ConnectedAt), millis(t.ActiveAt))
	return err
}

func (s *SQLStore) ReleaseTunnel(ctx context.Context, kind, id, conn string) (bool, error) {
	res, err := s.exec(ctx, `DELETE FROM hub_tunnels WHERE kind = ? AND id = ? AND conn = ?`, kind, id, conn)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *SQLStore) TouchTunnel(ctx context.Context, kind, id, conn string, at time.Time) error {
	_, err := s.exec(ctx, `UPDATE hub_tunnels SET active_at = ? WHERE kind = ? AND id = ? AND conn = ?`, millis(at), kind, id, conn)
	return err
}

const tunnelOwnerColumns = `SELECT t.kind, t.id, t.replica, t.conn, t.connected_at, t.active_at, r.address
	FROM hub_tunnels t JOIN hub_replicas r ON r.id = t.replica`

func scanTunnelOwner(row interface{ Scan(...any) error }) (TunnelOwner, error) {
	var t TunnelOwner
	var connected, active int64
	if err := row.Scan(&t.Kind, &t.ID, &t.Replica, &t.Conn, &connected, &active, &t.Address); err != nil {
		return TunnelOwner{}, notFound(err)
	}
	t.ConnectedAt, t.ActiveAt = fromMillis(connected), fromMillis(active)
	return t, nil
}

func (s *SQLStore) TunnelOwner(ctx context.Context, kind, id string, alive time.Time) (TunnelOwner, error) {
	return scanTunnelOwner(s.queryRow(ctx, tunnelOwnerColumns+` WHERE t.kind = ? AND t.id = ? AND r.seen_at >= ?`, kind, id, millis(alive)))
}

func (s *SQLStore) TunnelOwners(ctx context.Context, kind string, alive time.Time) (map[string]TunnelOwner, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(tunnelOwnerColumns+` WHERE t.kind = ? AND r.seen_at >= ?`), kind, millis(alive))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]TunnelOwner{}
	for rows.Next() {
		t, err := scanTunnelOwner(rows)
		if err != nil {
			return nil, err
		}
		out[t.ID] = t
	}
	return out, rows.Err()
}

func (s *SQLStore) PutEphemeral(ctx context.Context, kind, id, tag, value string, expires time.Time) error {
	// One that expired is no such record: it makes way.
	if _, err := s.exec(ctx, `DELETE FROM hub_ephemeral WHERE kind = ? AND id = ? AND expires_at <= ?`, kind, id, millis(time.Now())); err != nil {
		return err
	}
	_, err := s.exec(ctx, `INSERT INTO hub_ephemeral (kind, id, tag, value, expires_at) VALUES (?, ?, ?, ?, ?)`,
		kind, id, tag, value, millis(expires))
	return err
}

func (s *SQLStore) Ephemeral(ctx context.Context, kind, id string, now time.Time) (string, error) {
	var v string
	err := s.queryRow(ctx, `SELECT value FROM hub_ephemeral WHERE kind = ? AND id = ? AND expires_at > ?`, kind, id, millis(now)).Scan(&v)
	return v, notFound(err)
}

func (s *SQLStore) TakeEphemeral(ctx context.Context, kind, id string, now time.Time) (string, error) {
	var v string
	var expires int64
	err := s.queryRow(ctx, `DELETE FROM hub_ephemeral WHERE kind = ? AND id = ? RETURNING value, expires_at`, kind, id).Scan(&v, &expires)
	if err != nil {
		return "", notFound(err)
	}
	if expires <= millis(now) {
		return "", ErrNotFound
	}
	return v, nil
}

func (s *SQLStore) SwapEphemeral(ctx context.Context, kind, id, old, value string, now time.Time) error {
	res, err := s.exec(ctx, `UPDATE hub_ephemeral SET value = ? WHERE kind = ? AND id = ? AND value = ? AND expires_at > ?`,
		value, kind, id, old, millis(now))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) CountEphemeral(ctx context.Context, kind, tag string, now time.Time) (int, error) {
	var n int
	var err error
	if tag == "" {
		err = s.queryRow(ctx, `SELECT COUNT(*) FROM hub_ephemeral WHERE kind = ? AND expires_at > ?`, kind, millis(now)).Scan(&n)
	} else {
		err = s.queryRow(ctx, `SELECT COUNT(*) FROM hub_ephemeral WHERE kind = ? AND tag = ? AND expires_at > ?`, kind, tag, millis(now)).Scan(&n)
	}
	return n, err
}

func (s *SQLStore) DeleteEphemeralTag(ctx context.Context, kind, tag string) error {
	_, err := s.exec(ctx, `DELETE FROM hub_ephemeral WHERE kind = ? AND tag = ?`, kind, tag)
	return err
}

func (s *SQLStore) PruneEphemeral(ctx context.Context, now time.Time) error {
	_, err := s.exec(ctx, `DELETE FROM hub_ephemeral WHERE expires_at <= ?`, millis(now))
	return err
}
