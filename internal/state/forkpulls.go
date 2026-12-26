package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agentbox/internal/api"
)

// ForkPull is a pull request whose head is in another repository, as AgentBox
// last read it, and what the user allowed.
type ForkPull struct {
	Project string
	Number  int
	Title   string
	URL     string
	// Author is who opened it, by login, which is only what to call them:
	// AuthorID and OwnerID (whose account the fork is under) are what is
	// matched. 0 is an account the forge didn't name.
	Author   string
	AuthorID int64
	// Repo is the fork's owner/name, "" when the forge didn't say.
	Repo       string
	OwnerID    int64
	HeadBranch string
	HeadSHA    string
	SeenAt     time.Time
	// AllowedSHA is the commit the user allowed it at: a later push is code
	// they haven't seen, and isn't allowed by it.
	AllowedSHA string
	AllowedAt  time.Time
}

// AllowedNow is whether the user allowed the pull request as it is.
func (f ForkPull) AllowedNow() bool { return f.AllowedSHA != "" && f.AllowedSHA == f.HeadSHA }

// ForkPulls are a project's pull requests from forks, by number.
func (s *Store) ForkPulls(ctx context.Context, project string) (map[int]ForkPull, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT number, title, url, author, author_id, repo, owner_id, head_branch, head_sha, seen_at, allowed_sha, allowed_at
		FROM fork_pulls WHERE project = ?`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]ForkPull{}
	for rows.Next() {
		f := ForkPull{Project: project}
		var seen, allowed int64
		if err := rows.Scan(&f.Number, &f.Title, &f.URL, &f.Author, &f.AuthorID, &f.Repo, &f.OwnerID, &f.HeadBranch, &f.HeadSHA, &seen, &f.AllowedSHA, &allowed); err != nil {
			return nil, err
		}
		f.SeenAt = time.Unix(seen, 0)
		if allowed != 0 {
			f.AllowedAt = time.Unix(allowed, 0)
		}
		out[f.Number] = f
	}
	return out, rows.Err()
}

// SeeForkPull records a pull request from a fork as it was just read. What the
// user allowed is left alone, and so is whether it still holds: AllowedNow
// compares it with the head.
func (s *Store) SeeForkPull(ctx context.Context, f ForkPull) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO fork_pulls (project, number, title, url, author, author_id, repo, owner_id, head_branch, head_sha, seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, number) DO UPDATE SET title = excluded.title, url = excluded.url, author = excluded.author, author_id = excluded.author_id,
			repo = excluded.repo, owner_id = excluded.owner_id, head_branch = excluded.head_branch, head_sha = excluded.head_sha, seen_at = excluded.seen_at`,
		f.Project, f.Number, f.Title, f.URL, f.Author, f.AuthorID, f.Repo, f.OwnerID, f.HeadBranch, f.HeadSHA, f.SeenAt.Unix())
	return err
}

// AllowForkPull allows a recorded pull request at sha, or with "" takes that
// back.
func (s *Store) AllowForkPull(ctx context.Context, project string, number int, sha string, now time.Time) error {
	at := now.Unix()
	if sha == "" {
		at = 0
	}
	res, err := s.db.ExecContext(ctx, `UPDATE fork_pulls SET allowed_sha = ?, allowed_at = ? WHERE project = ? AND number = ?`, sha, at, project, number)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("pull request #%d of %s isn't one from a fork that AgentBox has read: %w", number, project, ErrNotFound)
	}
	return nil
}

// ForkAuthors are the people whose pull requests from their own forks are
// always allowed. They are kept as the people who may steer are
// (PRSteerUser), on a list of their own: being on one says nothing about the
// other.
func (s *Store) ForkAuthors(ctx context.Context, project string) ([]PRSteerUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, login, added_at FROM fork_authors WHERE project = ? ORDER BY added_at, user_id`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []PRSteerUser
	for rows.Next() {
		var u PRSteerUser
		var added int64
		if err := rows.Scan(&u.ID, &u.Login, &added); err != nil {
			return nil, err
		}
		u.AddedAt = time.Unix(added, 0)
		out = append(out, u)
	}
	return out, rows.Err()
}

// AddForkAuthor lists somebody, as AddPRSteerUser does.
func (s *Store) AddForkAuthor(ctx context.Context, project string, u PRSteerUser) error {
	if u.ID <= 0 {
		return errors.New("a GitHub user is listed by the account's numeric id")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO fork_authors (project, user_id, login, added_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (project, user_id) DO UPDATE SET login = excluded.login`, project, u.ID, u.Login, u.AddedAt.Unix())
	return err
}

// RemoveForkAuthor takes somebody off the list.
func (s *Store) RemoveForkAuthor(ctx context.Context, project string, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM fork_authors WHERE project = ? AND user_id = ?`, project, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("GitHub user %d isn't listed in %s: %w", id, project, ErrNotFound)
	}
	return nil
}

func untrustedColumn(u *api.UntrustedPull) (string, error) {
	if u == nil {
		return "", nil
	}
	b, err := json.Marshal(u)
	return string(b), err
}

// parseUntrusted reads the column back. One that can't be read is an error
// rather than nil, which would make the agent a trusted one.
func parseUntrusted(column string) (*api.UntrustedPull, error) {
	if column == "" {
		return nil, nil
	}
	var u api.UntrustedPull
	if err := json.Unmarshal([]byte(column), &u); err != nil {
		return nil, fmt.Errorf("the fork's pull request it was made for: %w", err)
	}
	return &u, nil
}
