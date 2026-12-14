package state

import (
	"context"
	"slices"
)

// PoolProjects maps each pool to the projects it allows, sorted. A pool with
// no entry allows none.
func (s *Store) PoolProjects(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pool, project FROM pool_projects ORDER BY pool, project`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]string{}
	for rows.Next() {
		var pool, project string
		if err := rows.Scan(&pool, &project); err != nil {
			return nil, err
		}
		out[pool] = append(out[pool], project)
	}
	return out, rows.Err()
}

// PoolAllows reports whether pool allows project's agents.
func (s *Store) PoolAllows(ctx context.Context, pool, project string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM pool_projects WHERE pool = ? AND project = ?`, pool, project).Scan(&n)
	return n > 0, err
}

// AllowPoolProject adds project to the projects pool allows; allowed already
// is no change.
func (s *Store) AllowPoolProject(ctx context.Context, pool, project string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO pool_projects (pool, project) VALUES (?, ?)`, pool, project)
	return err
}

// DisallowPoolProject takes project off the projects pool allows.
func (s *Store) DisallowPoolProject(ctx context.Context, pool, project string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pool_projects WHERE pool = ? AND project = ?`, pool, project)
	return err
}

// SetPoolProjects replaces the projects pool allows.
func (s *Store) SetPoolProjects(ctx context.Context, pool string, projects []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM pool_projects WHERE pool = ?`, pool); err != nil {
		return err
	}
	for _, p := range slices.Compact(slices.Sorted(slices.Values(projects))) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO pool_projects (pool, project) VALUES (?, ?)`, pool, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}
