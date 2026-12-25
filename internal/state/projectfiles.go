package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ProjectFiles is what a project keeps of the gitignored files its agents are
// given.
type ProjectFiles struct {
	// Send gives them to agents that leave this computer too: on a hub's
	// pool, or moved to another computer.
	Send bool
	// Seen is what the last agent made was given; nil before the first.
	Seen []string
}

// ProjectFiles is project's.
func (s *Store) ProjectFiles(ctx context.Context, project string) (ProjectFiles, error) {
	var f ProjectFiles
	var seen string
	err := s.db.QueryRowContext(ctx, `SELECT send, seen FROM project_files WHERE project = ?`, project).Scan(&f.Send, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectFiles{}, nil
	}
	if err != nil || seen == "" {
		return f, err
	}
	return f, json.Unmarshal([]byte(seen), &f.Seen)
}

// SetProjectSendFiles turns sending project's files with its agents on or off.
func (s *Store) SetProjectSendFiles(ctx context.Context, project string, send bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO project_files (project, send) VALUES (?, ?)
		ON CONFLICT(project) DO UPDATE SET send = excluded.send`, project, send)
	return err
}

// SetProjectSeenFiles records what an agent of project was just given.
func (s *Store) SetProjectSeenFiles(ctx context.Context, project string, seen []string) error {
	if seen == nil {
		seen = []string{}
	}
	b, err := json.Marshal(seen)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO project_files (project, seen) VALUES (?, ?)
		ON CONFLICT(project) DO UPDATE SET seen = excluded.seen`, project, string(b))
	return err
}

// SetAgentGivenFiles records the gitignored files an agent's machine was
// just given, for what is written about it later.
func (s *Store) SetAgentGivenFiles(ctx context.Context, project, agent string, files []string) error {
	if files == nil {
		files = []string{}
	}
	b, err := json.Marshal(files)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE agents SET given_files = ? WHERE project = ? AND name = ?`, string(b), project, agent)
	return err
}

// AgentGivenFiles is what SetAgentGivenFiles last recorded; known is false for
// an agent made before it was.
func (s *Store) AgentGivenFiles(ctx context.Context, project, agent string) (files []string, known bool, err error) {
	var given string
	err = s.db.QueryRowContext(ctx, `SELECT given_files FROM agents WHERE project = ? AND name = ?`, project, agent).Scan(&given)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && given == "") {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return files, true, json.Unmarshal([]byte(given), &files)
}
