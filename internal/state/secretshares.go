package state

import (
	"context"
	"errors"
	"fmt"
	"time"

	"agentbox/internal/trace"
)

// SecretShare is a project's own secret shared with another project. It is a
// link, not a copy: the agents of Peer get the secret as Project has it now,
// value and delivery, and it goes when the share, the secret or either
// project does.
type SecretShare struct {
	Project   string // the project the secret belongs to
	Name      string
	Peer      string // the project it is shared with
	CreatedAt time.Time
}

// ErrSharedTwice refuses a share of a name the project already gets from
// another: which of the two its agents had would be a guess.
var ErrSharedTwice = errors.New("another project already shares a secret of that name with it")

// ShareSecret shares project's own secret with peer. Sharing it again changes
// nothing; a name peer already gets from another project is ErrSharedTwice.
func (s *Store) ShareSecret(ctx context.Context, project, name, peer string, at time.Time) error {
	if project == peer {
		return errors.New("a project's agents have its own secrets already: share it with another project")
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM secrets WHERE project = ? AND project NOT IN ('', '*') AND agent = '' AND name = ?`,
		project, name).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("secret %s: %w", name, ErrNotFound)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO secret_shares (project, name, peer, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (peer, name) DO NOTHING`, project, name, peer, at.Unix()); err != nil {
		return err
	}
	var from string
	if err := tx.QueryRowContext(ctx, `SELECT project FROM secret_shares WHERE peer = ? AND name = ?`, peer, name).Scan(&from); err != nil {
		return err
	}
	if from != project {
		return fmt.Errorf("secret %s, project %s: %w", name, peer, ErrSharedTwice)
	}
	return tx.Commit()
}

// UnshareSecret stops sharing project's secret with peer.
func (s *Store) UnshareSecret(ctx context.Context, project, name, peer string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM secret_shares WHERE project = ? AND name = ? AND peer = ?`, project, name, peer)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("a share of %s with %s: %w", name, peer, ErrNotFound)
	}
	return nil
}

// SecretShares is every share project gives, by name and then by who gets it.
func (s *Store) SecretShares(ctx context.Context, project string) ([]SecretShare, error) {
	return s.querySecretShares(ctx, `WHERE project = ? ORDER BY name, peer`, project)
}

// SecretSharesNamed is every share of a secret of that name, whoever's.
func (s *Store) SecretSharesNamed(ctx context.Context, name string) ([]SecretShare, error) {
	return s.querySecretShares(ctx, `WHERE name = ? ORDER BY peer`, name)
}

func (s *Store) querySecretShares(ctx context.Context, clause string, args ...any) ([]SecretShare, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project, name, peer, created_at FROM secret_shares `+clause, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SecretShare
	for rows.Next() {
		var sh SecretShare
		var at int64
		if err := rows.Scan(&sh.Project, &sh.Name, &sh.Peer, &at); err != nil {
			return nil, err
		}
		sh.CreatedAt = time.Unix(at, 0)
		out = append(out, sh)
	}
	return out, rows.Err()
}

// SharedSecrets is the secrets other projects share with peer, by name, as
// their own projects have them now. LeadManaged is always false: it is the
// other project's lead that keeps such a secret fresh, never peer's.
func (s *Store) SharedSecrets(ctx context.Context, peer string) ([]Secret, error) {
	list, err := s.querySecrets(ctx, `WHERE agent = '' AND EXISTS (SELECT 1 FROM secret_shares sh
		WHERE sh.project = secrets.project AND sh.name = secrets.name AND sh.peer = ?) ORDER BY name`, peer)
	for i := range list {
		list[i].SharedInto, list[i].LeadManaged = peer, false
	}
	return list, err
}
