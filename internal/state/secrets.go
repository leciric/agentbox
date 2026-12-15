package state

import (
	"context"
	"fmt"
	"time"
)

// Secret is one secret you handed to every agent (global), to a project or to a
// single agent: a name that becomes an environment variable inside the agent,
// and a value. A global secret is the row of project GlobalProject and no
// agent. The row of no project and no agent is not one: it is an
// AgentBox-wide connector's token (internal/connectors), which no agent gets.
//
// Value is the *ciphertext*. This layer never sees a plaintext value: package
// secrets seals it before it gets here and opens it on its way into an agent,
// so a copied state.db is a file of sealed blobs (see
// D52).
type Secret struct {
	Project string // GlobalProject for a global secret, which every agent of every project gets
	Agent   string // empty for a project secret, which every agent of it gets
	Name    string
	Value   []byte
	// UpdatedAt is when the value was last written. A secret has no created_at
	// of its own: what matters is how old the value in the agents is.
	UpdatedAt time.Time
	// LeadManaged, for a project secret, is the user letting the project's lead
	// answer agents' requests for it with the stored value: the lead keeps it
	// fresh itself. Setting the value leaves it as it was.
	LeadManaged bool
}

// GlobalProject is the project of a global secret. It can't be a project's
// name, and it isn't "": that is where AgentBox-wide connectors keep their
// tokens, which must never reach an agent's environment.
const GlobalProject = "*"

// Scopes a secret can have. When two scopes have a secret of the same name,
// the narrower one is what the agent gets: agent > project > global.
const (
	// ScopeGlobal is a secret every agent of every project gets.
	ScopeGlobal = "global"
	// ScopeProject is a secret every agent of the project gets.
	ScopeProject = "project"
	// ScopeAgent is a secret one agent gets.
	ScopeAgent = "agent"
)

// Scope is ScopeGlobal, ScopeProject or ScopeAgent.
func (s Secret) Scope() string {
	if s.Project == GlobalProject {
		return ScopeGlobal
	}
	if s.Agent == "" {
		return ScopeProject
	}
	return ScopeAgent
}

const secretColumns = `project, agent, name, value, updated_at, lead_managed`

// SetSecret stores a secret's ciphertext, replacing whatever was there. The
// primary key is (project, agent, name), so a project secret and an agent's own
// secret of the same name are two rows: the agent's wins when both are
// delivered.
func (s *Store) SetSecret(ctx context.Context, sec Secret) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO secrets (`+secretColumns+`) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(project, agent, name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		sec.Project, sec.Agent, sec.Name, sec.Value, sec.UpdatedAt.Unix(), sec.Project != "" && sec.Project != GlobalProject && sec.Agent == "" && sec.LeadManaged)
	return err
}

// SetSecretLeadManaged marks a project secret as kept by the project's lead,
// or not. Only a project's own secrets can be: an agent's are the user's.
func (s *Store) SetSecretLeadManaged(ctx context.Context, project, name string, managed bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE secrets SET lead_managed = ? WHERE project = ? AND project NOT IN ('', '*') AND agent = '' AND name = ?`,
		managed, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("secret %s: %w", name, ErrNotFound)
	}
	return nil
}

// Secret reads one secret, ciphertext and all. An agent is "" for a project
// secret.
func (s *Store) Secret(ctx context.Context, project, agent, name string) (Secret, error) {
	secrets, err := s.querySecrets(ctx, `WHERE project = ? AND agent = ? AND name = ?`, project, agent, name)
	if err != nil {
		return Secret{}, err
	}
	if len(secrets) == 0 {
		return Secret{}, fmt.Errorf("secret %s: %w", name, ErrNotFound)
	}
	return secrets[0], nil
}

// Secrets lists one scope's secrets by name: a project's own when agent is "",
// otherwise that agent's own. It never mixes the two, because which scope a
// secret is in is the thing the caller is deciding about.
func (s *Store) Secrets(ctx context.Context, project, agent string) ([]Secret, error) {
	return s.querySecrets(ctx, `WHERE project = ? AND agent = ? ORDER BY name`, project, agent)
}

// ProjectSecrets lists every secret of a project, both scopes, project ones
// first. It is what a view of the whole project reads.
func (s *Store) ProjectSecrets(ctx context.Context, project string) ([]Secret, error) {
	return s.querySecrets(ctx, `WHERE project = ? ORDER BY agent, name`, project)
}

// SecretsNamed is every row of one name, in every scope: global first, then
// by project and agent. It is how a global secret learns who overrides it.
func (s *Store) SecretsNamed(ctx context.Context, name string) ([]Secret, error) {
	return s.querySecrets(ctx, `WHERE name = ? ORDER BY project, agent`, name)
}

// AllSecrets is every stored secret, of every scope and project: what the
// daemon masks in transcripts (redact.Learn).
func (s *Store) AllSecrets(ctx context.Context) ([]Secret, error) {
	return s.querySecrets(ctx, `ORDER BY project, agent, name`)
}

// SecretsVersion changes whenever a secret is added, changed or removed: the
// number of them and the newest change, to the second. It says nothing about
// any value.
func (s *Store) SecretsVersion(ctx context.Context) (string, error) {
	var n, newest int64
	err := s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(max(updated_at), 0) FROM secrets`).Scan(&n, &newest)
	return fmt.Sprintf("%d/%d", n, newest), err
}

func (s *Store) RemoveSecret(ctx context.Context, project, agent, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM secrets WHERE project = ? AND agent = ? AND name = ?`, project, agent, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("secret %s: %w", name, ErrNotFound)
	}
	return nil
}

// RemoveAgentSecrets forgets the secrets that belonged to one agent. Destroying
// an agent calls it: nothing else will ever read them, and they are the one
// thing an agent held that isn't on its branch.
func (s *Store) RemoveAgentSecrets(ctx context.Context, project, agent string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM secrets WHERE project = ? AND agent = ?`, project, agent)
	return err
}

// RemoveProjectSecrets forgets every secret of a project, in both scopes.
func (s *Store) RemoveProjectSecrets(ctx context.Context, project string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM secrets WHERE project = ?`, project)
	return err
}

func (s *Store) querySecrets(ctx context.Context, clause string, args ...any) ([]Secret, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+secretColumns+` FROM secrets `+clause, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var secrets []Secret
	for rows.Next() {
		var sec Secret
		var updated int64
		if err := rows.Scan(&sec.Project, &sec.Agent, &sec.Name, &sec.Value, &updated, &sec.LeadManaged); err != nil {
			return nil, err
		}
		sec.UpdatedAt = time.Unix(updated, 0)
		secrets = append(secrets, sec)
	}
	return secrets, rows.Err()
}
