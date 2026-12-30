package state

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"time"

	"agentbox/internal/trace"
)

// The last successful read of what AgentBox reads elsewhere: a repository's
// pull requests and issues, the account's other computers, what a paired
// AgentBox shares, an organization's skills. It is what a daemon started
// offline has to show (internal/daemon/lastreads.go). Only what is shown is
// kept, never the credential it was read with, and it goes with its owner:
// the project, the paired AgentBox, the sign-in.

// LastReadKey names one read: its kind, whose it is (LastReadProject and the
// rest) and which of the owner's it is.
type LastReadKey struct{ Kind, Owner, Key string }

// The owners a read can have. RemoveProject and RemoveShareRemote take
// theirs along; the daemon forgets the others' when they sign out.
const (
	LastReadConnect = "connect"
	// Every project's and every Claude account's, for ForgetLastReads.
	LastReadProjects = "project/"
	LastReadClaudes  = "claude/"
	lastReadRemotes  = "remote/"
)

func LastReadProject(name string) string   { return LastReadProjects + name }
func LastReadRemote(id string) string      { return lastReadRemotes + id }
func LastReadClaude(account string) string { return LastReadClaudes + account }

const (
	// lastReadMax is the largest one read may be, compressed: a pull request
	// whose diffs are larger isn't kept.
	lastReadMax = 2 << 20
	// lastReadsMax is what they may all take, compressed; past it the oldest
	// go first.
	lastReadsMax = 64 << 20
)

// SaveLastRead keeps a read, in place of the one it had, and only the newest
// keep of its owner's of that kind. One too large isn't kept, and neither is
// the older one it would have replaced. Nor is one of a project or a paired
// AgentBox that was removed while it was being read.
func (s *Store) SaveLastRead(ctx context.Context, k LastReadKey, at time.Time, data []byte, keep int) error {
	return s.saveLastRead(ctx, k, at, data, keep, lastReadMax, lastReadsMax)
}

func (s *Store) saveLastRead(ctx context.Context, k LastReadKey, at time.Time, data []byte, keep, maxOne, maxAll int) error {
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err := zw.Write(data); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if zipped.Len() > maxOne {
		return s.ForgetLastRead(ctx, k.Kind, k.Key, k.Owner)
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO last_reads (kind, owner, key, at, size, data) SELECT ?, ?, ?, ?, ?, ?
		WHERE (substr(?2, 1, length(?7)) <> ?7 OR EXISTS (SELECT 1 FROM projects WHERE name = substr(?2, length(?7) + 1)))
		AND (substr(?2, 1, length(?8)) <> ?8 OR EXISTS (SELECT 1 FROM share_remotes WHERE id = substr(?2, length(?8) + 1)))`,
		k.Kind, k.Owner, k.Key, at.UnixMilli(), zipped.Len(), zipped.Bytes(), LastReadProjects, lastReadRemotes); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM last_reads WHERE kind = ? AND owner = ? AND key NOT IN
		(SELECT key FROM last_reads WHERE kind = ? AND owner = ? ORDER BY at DESC, key LIMIT ?)`,
		k.Kind, k.Owner, k.Kind, k.Owner, keep); err != nil {
		return err
	}
	// Everything older than the newest that fit.
	if _, err := tx.ExecContext(ctx, `DELETE FROM last_reads WHERE rowid IN (SELECT id FROM
		(SELECT rowid AS id, SUM(size) OVER (ORDER BY at DESC, rowid DESC) AS upto FROM last_reads) WHERE upto > ?)`, maxAll); err != nil {
		return err
	}
	return tx.Commit()
}

// TouchLastRead says a kept read was found the same again at at, and reports
// whether it is still kept.
func (s *Store) TouchLastRead(ctx context.Context, k LastReadKey, at time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE last_reads SET at = ? WHERE kind = ? AND owner = ? AND key = ?`, at.UnixMilli(), k.Kind, k.Owner, k.Key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// LastRead is a kept read and when it was made, or ErrNotFound.
func (s *Store) LastRead(ctx context.Context, k LastReadKey) ([]byte, time.Time, error) {
	var at int64
	var zipped []byte
	err := s.db.QueryRowContext(ctx, `SELECT at, data FROM last_reads WHERE kind = ? AND owner = ? AND key = ?`, k.Kind, k.Owner, k.Key).Scan(&at, &zipped)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := io.ReadAll(zr)
	return data, time.UnixMilli(at), err
}

// ForgetLastRead drops one read, owner's or, with owner "", whoever's.
func (s *Store) ForgetLastRead(ctx context.Context, kind, key, owner string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM last_reads WHERE kind = ? AND key = ? AND (owner = ? OR ? = '')`, kind, key, owner, owner)
	return err
}

// ForgetLastReads drops everything of an owner's, or with LastReadProjects or
// LastReadClaudes, of every project's or account's.
func (s *Store) ForgetLastReads(ctx context.Context, owner string) error {
	if owner == LastReadProjects || owner == LastReadClaudes {
		_, err := s.db.ExecContext(ctx, `DELETE FROM last_reads WHERE substr(owner, 1, ?) = ?`, len(owner), owner)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM last_reads WHERE owner = ?`, owner)
	return err
}
