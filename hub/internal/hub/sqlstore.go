package hub

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers "pgx"
	_ "modernc.org/sqlite"             // registers "sqlite"
)

// SQLStore keeps the hub's data in Postgres or SQLite. The SQL is the same for
// both: text IDs, times as Unix milliseconds, and ? placeholders, rewritten to
// $1, $2… for Postgres.
type SQLStore struct {
	db       *sql.DB
	postgres bool
}

// OpenStore opens the database in dsn and brings its schema up to date:
// postgres://… (or postgresql://…) for Postgres, or sqlite:<path> for SQLite.
func OpenStore(ctx context.Context, dsn string) (*SQLStore, error) {
	s := &SQLStore{}
	var err error
	switch {
	case strings.HasPrefix(dsn, "postgres://"), strings.HasPrefix(dsn, "postgresql://"):
		s.postgres = true
		s.db, err = sql.Open("pgx", dsn)
	case strings.HasPrefix(dsn, "sqlite:"):
		path := strings.TrimPrefix(dsn, "sqlite:")
		s.db, err = sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=secure_delete(1)")
		s.db.SetMaxOpenConns(1)
	default:
		return nil, fmt.Errorf("unsupported database %q: use postgres://… or sqlite:<path>", redact(dsn))
	}
	if err != nil {
		return nil, err
	}
	if err := s.db.PingContext(ctx); err != nil {
		_ = s.db.Close()
		return nil, fmt.Errorf("connecting to %s: %w", redact(dsn), err)
	}
	if err := s.migrate(ctx); err != nil {
		_ = s.db.Close()
		return nil, err
	}
	return s, nil
}

// redact hides a password in a database URL.
func redact(dsn string) string {
	scheme, rest, ok := strings.Cut(dsn, "://")
	if !ok {
		return dsn
	}
	userinfo, host, ok := strings.Cut(rest, "@")
	if !ok {
		return dsn
	}
	user, _, _ := strings.Cut(userinfo, ":")
	return scheme + "://" + user + ":***@" + host
}

// migrations are applied in order, once each. Append; never edit one that has shipped.
var migrations = []string{
	`CREATE TABLE users (
		id TEXT PRIMARY KEY,
		email TEXT NOT NULL UNIQUE,
		name TEXT NOT NULL,
		password_hash TEXT NOT NULL,
		created_at BIGINT NOT NULL
	);
	CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		label TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		expires_at BIGINT NOT NULL
	);
	CREATE INDEX sessions_user ON sessions(user_id);
	CREATE TABLE environments (
		id TEXT PRIMARY KEY,
		owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		token_hash TEXT NOT NULL UNIQUE,
		created_at BIGINT NOT NULL,
		last_seen_at BIGINT NOT NULL,
		version TEXT NOT NULL,
		hostname TEXT NOT NULL,
		UNIQUE (owner_id, name)
	);`,
	// No foreign key: a deleted environment's tunnel stays until it's removed
	// from Cloudflare.
	`CREATE TABLE environment_tunnels (
		environment_id TEXT PRIMARY KEY,
		hostname TEXT NOT NULL UNIQUE,
		tunnel_id TEXT NOT NULL,
		dns_record_id TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		requested_at BIGINT NOT NULL
	);`,
	// Pairing: sessions become devices, with an ID to revoke them by and when
	// they were last used; setup links claim the hub, or sign its owner in.
	`ALTER TABLE sessions ADD COLUMN id TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN last_seen_at BIGINT NOT NULL DEFAULT 0;
	UPDATE sessions SET id = 'dev_' || substr(token_hash, 1, 24);
	CREATE UNIQUE INDEX sessions_id ON sessions(id);
	CREATE TABLE setup_links (
		token_hash TEXT PRIMARY KEY,
		user_id TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		expires_at BIGINT NOT NULL
	);`,
	// Tailscale, the second transport: '' is Cloudflare.
	`ALTER TABLE environment_tunnels ADD COLUMN transport TEXT NOT NULL DEFAULT '';
	ALTER TABLE environment_tunnels ADD COLUMN address TEXT NOT NULL DEFAULT '';`,
	// Remote MCP (mcp.go): an environment's pairings with other apps, the
	// tokens those apps call with, and the OAuth clients that registered.
	`CREATE TABLE mcp_pairings (
		id TEXT PRIMARY KEY,
		environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
		label TEXT NOT NULL,
		access TEXT NOT NULL,
		projects TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		last_used_at BIGINT NOT NULL
	);
	CREATE INDEX mcp_pairings_environment ON mcp_pairings(environment_id);
	CREATE TABLE mcp_tokens (
		token_hash TEXT PRIMARY KEY,
		pairing_id TEXT NOT NULL REFERENCES mcp_pairings(id) ON DELETE CASCADE,
		kind TEXT NOT NULL,
		client_id TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		expires_at BIGINT NOT NULL
	);
	CREATE INDEX mcp_tokens_pairing ON mcp_tokens(pairing_id);
	CREATE TABLE oauth_clients (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		redirect_uris TEXT NOT NULL,
		created_at BIGINT NOT NULL
	);`,
	// The agent pool (pool.go, poolstore.go): the tokens users place agents
	// with and runners claim with, and the placements. seq orders the queue;
	// a placement that is connected is stored as claimed, its tunnel being
	// in the hub's memory.
	`CREATE TABLE pool_tokens (
		id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		label TEXT NOT NULL,
		token_hash TEXT NOT NULL UNIQUE,
		created_by TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		last_used_at BIGINT NOT NULL
	);
	CREATE TABLE pool_placements (
		seq ` + serialKey + `,
		id TEXT NOT NULL UNIQUE,
		token_id TEXT NOT NULL,
		idempotency_key TEXT NOT NULL,
		label TEXT NOT NULL,
		repo TEXT NOT NULL,
		branch TEXT NOT NULL,
		from_ref TEXT NOT NULL,
		from_commit TEXT NOT NULL,
		status TEXT NOT NULL,
		runner TEXT NOT NULL,
		runner_version TEXT NOT NULL,
		runner_arch TEXT NOT NULL,
		runner_token_hash TEXT NOT NULL,
		attempts INTEGER NOT NULL,
		error TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		claimed_at BIGINT NOT NULL,
		connected_at BIGINT NOT NULL,
		ended_at BIGINT NOT NULL,
		UNIQUE (token_id, idempotency_key)
	);
	CREATE INDEX pool_placements_status ON pool_placements(status, seq);
	CREATE INDEX pool_placements_runner ON pool_placements(runner_token_hash);`,
	// Sign in with Microsoft (entra.go): the Entra ID account a user linked,
	// by tenant and object ID, never by email.
	`CREATE TABLE entra_links (
		user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		tenant_id TEXT NOT NULL,
		object_id TEXT NOT NULL,
		username TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		UNIQUE (tenant_id, object_id)
	);`,
	// Why a placement's runner left it (hubapi.PoolPlacement.Left): said by
	// the runner as it stops, or "vanished" when its tunnel dropped without a
	// word.
	`ALTER TABLE pool_placements ADD COLUMN left_reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE pool_placements ADD COLUMN left_pushed INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE pool_placements ADD COLUMN left_at BIGINT NOT NULL DEFAULT 0;`,
	// The admin's history of placements, newest first.
	`CREATE INDEX pool_placements_ended ON pool_placements(ended_at);`,
	// The Kubernetes node a placement's runner said it is on, "" when it
	// said none (an older runner).
	`ALTER TABLE pool_placements ADD COLUMN runner_node TEXT NOT NULL DEFAULT '';`,
	// The admin's report of the pool's runs, over a range of time.
	`CREATE INDEX pool_placements_created ON pool_placements(created_at);`,
	// Several hub replicas on one database (cluster.go): each replica, and
	// which of them holds each runner's and environment's tunnel, so that any
	// replica passes a request on to the one that does; and what used to be
	// kept in one process's memory for minutes (pairings, sign-ins with
	// Microsoft, MCP pairing and authorization codes), so that a request
	// landing on another replica, or on the next one, still finds it.
	//
	// Every migration from here on is additive (new tables, columns with a
	// default, indexes): during a rolling upgrade the previous version runs
	// beside this one on the same database, and must not trip on it.
	`CREATE TABLE hub_replicas (
		id TEXT PRIMARY KEY,
		address TEXT NOT NULL,
		version TEXT NOT NULL,
		started_at BIGINT NOT NULL,
		seen_at BIGINT NOT NULL,
		draining INTEGER NOT NULL
	);
	CREATE TABLE hub_tunnels (
		kind TEXT NOT NULL,
		id TEXT NOT NULL,
		replica TEXT NOT NULL,
		conn TEXT NOT NULL,
		connected_at BIGINT NOT NULL,
		active_at BIGINT NOT NULL,
		PRIMARY KEY (kind, id)
	);
	CREATE INDEX hub_tunnels_replica ON hub_tunnels(replica);
	CREATE TABLE hub_ephemeral (
		kind TEXT NOT NULL,
		id TEXT NOT NULL,
		tag TEXT NOT NULL,
		value TEXT NOT NULL,
		expires_at BIGINT NOT NULL,
		PRIMARY KEY (kind, id)
	);
	CREATE INDEX hub_ephemeral_tag ON hub_ephemeral(kind, tag);
	CREATE INDEX hub_ephemeral_expires ON hub_ephemeral(expires_at);`,
	// How busy each Kubernetes node was, a sample a minute, as its runners
	// report it (hubapi.PathPoolRunnerLoad, nodeload.go): the first runner
	// on a node to report in a minute gives the node's figures, and every
	// one adds its own pod's to runners, pod_cpu and pod_memory, once a
	// minute: pool_node_load_runners is which placements' runners did.
	`CREATE TABLE pool_node_load (
		node TEXT NOT NULL,
		at BIGINT NOT NULL,
		cpu DOUBLE PRECISION NOT NULL,
		memory DOUBLE PRECISION NOT NULL,
		cores INTEGER NOT NULL,
		memory_bytes BIGINT NOT NULL,
		runners INTEGER NOT NULL,
		pod_cpu DOUBLE PRECISION NOT NULL,
		pod_memory BIGINT NOT NULL,
		PRIMARY KEY (node, at)
	);
	CREATE INDEX pool_node_load_at ON pool_node_load(at);
	CREATE TABLE pool_node_load_runners (
		node TEXT NOT NULL,
		at BIGINT NOT NULL,
		placement TEXT NOT NULL,
		PRIMARY KEY (node, at, placement)
	);
	CREATE INDEX pool_node_load_runners_at ON pool_node_load_runners(at);`,
	// Once the phone app's hub sign-in: sessions.phone and users.phone_only.
	// That sign-in is gone (AgentBox Connect replaced it) and nothing reads
	// the columns any more; migrations are append-only, so they stay.
	`ALTER TABLE sessions ADD COLUMN phone INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE users ADD COLUMN phone_only INTEGER NOT NULL DEFAULT 0;`,
	// A pool agent's AI tool sessions, kept for its next runner to resume
	// (poolsession.go): by the pool token, repository and branch of the
	// placement whose runner saved it.
	`CREATE TABLE pool_sessions (
		token_id TEXT NOT NULL,
		repo TEXT NOT NULL,
		branch TEXT NOT NULL,
		id TEXT NOT NULL,
		data ` + blobType + ` NOT NULL,
		size BIGINT NOT NULL,
		saved_at BIGINT NOT NULL,
		PRIMARY KEY (token_id, repo, branch, id)
	);
	CREATE INDEX pool_sessions_saved_at ON pool_sessions(saved_at);`,
	// The hub as an AgentBox Connect service (connectapi.go): a device
	// signed in through it is a session bound to its DPoP key (jkt), a
	// computer linked through it an environment with its Ed25519 key, and
	// the key it signs its requests to them with is a setting.
	`ALTER TABLE sessions ADD COLUMN jkt TEXT NOT NULL DEFAULT '';
	ALTER TABLE environments ADD COLUMN connect_key TEXT NOT NULL DEFAULT '';
	ALTER TABLE environments ADD COLUMN connect_client_jkt TEXT NOT NULL DEFAULT '';
	CREATE TABLE hub_settings (
		name TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,
	// Named pools (pools.go): each placement is in one, whose runners alone
	// claim it. Every placement before them was in the one pool, which
	// keeps the name a placement or claim that names none gets.
	`ALTER TABLE pool_placements ADD COLUMN pool TEXT NOT NULL DEFAULT 'default';
	CREATE INDEX pool_placements_pool_status ON pool_placements(pool, status, seq);`,
	// Sessions the hub can't read (poolsession.go), in a table of their own.
	// Those in pool_sessions were in the clear: they go, and so does what a
	// replica of the version before still writes there during an upgrade
	// (PrunePoolSessions), or after a rollback, once this one is back.
	`CREATE TABLE pool_sealed_sessions (
		token_id TEXT NOT NULL,
		repo TEXT NOT NULL,
		branch TEXT NOT NULL,
		id TEXT NOT NULL,
		data ` + blobType + ` NOT NULL,
		size BIGINT NOT NULL,
		saved_at BIGINT NOT NULL,
		PRIMARY KEY (token_id, repo, branch, id)
	);
	CREATE INDEX pool_sealed_sessions_saved_at ON pool_sealed_sessions(saved_at);
	DELETE FROM pool_sessions;`,
	// The AgentBox Connect accounts the hub is on (accounts.go), and which
	// pool token is which of their computers'. A row whose token is gone is a
	// computer the hub's admin shut out.
	`CREATE TABLE connect_accounts (
		id TEXT PRIMARY KEY,
		service TEXT NOT NULL,
		service_key TEXT NOT NULL,
		account_id TEXT NOT NULL,
		email TEXT NOT NULL,
		name TEXT NOT NULL,
		url TEXT NOT NULL,
		added_by TEXT NOT NULL,
		created_at BIGINT NOT NULL
	);
	CREATE TABLE connect_account_tokens (
		link_id TEXT NOT NULL,
		device_id TEXT NOT NULL,
		token_id TEXT NOT NULL,
		issued_at BIGINT NOT NULL,
		PRIMARY KEY (link_id, device_id)
	);
	CREATE INDEX connect_account_tokens_token ON connect_account_tokens(token_id);`,
}

// serialKey stands, in a migration, for an integer primary key the database
// numbers itself, which the two spell differently (dialect).
const serialKey = "{serial key}"

// blobType stands, in a migration, for a column of bytes.
const blobType = "{blob}"

// dialect is a migration's statement as this store's database spells it.
func (s *SQLStore) dialect(stmt string) string {
	if s.postgres {
		return strings.NewReplacer(serialKey, "BIGSERIAL PRIMARY KEY", blobType, "BYTEA").Replace(stmt)
	}
	return strings.NewReplacer(serialKey, "INTEGER PRIMARY KEY AUTOINCREMENT", blobType, "BLOB").Replace(stmt)
}

// migrateLock is the Postgres advisory lock replicas starting together take
// while they migrate, so that one migrates and the others find it done.
const migrateLock = 0x61627868 // "abxh"

func (s *SQLStore) migrate(ctx context.Context) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if s.postgres {
		if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrateLock); err != nil {
			return fmt.Errorf("waiting for another replica's migration: %w", err)
		}
		defer func() {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrateLock)
		}()
	}
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		return fmt.Errorf("creating schema_migrations: %w", err)
	}
	var applied int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&applied); err != nil {
		return err
	}
	// A newer version migrated further (a rolling upgrade, or a rollback):
	// its migrations only added, so this one runs on it as it is.
	for i := applied; i < len(migrations); i++ {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		for _, stmt := range strings.Split(migrations[i], ";") {
			if strings.TrimSpace(stmt) == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, s.dialect(stmt)); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO schema_migrations (version) VALUES (?)`), i+1); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// rebind turns ? placeholders into Postgres's $1, $2…
func (s *SQLStore) rebind(query string) string {
	if !s.postgres {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (s *SQLStore) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	res, err := s.db.ExecContext(ctx, s.rebind(query), args...)
	if err != nil && isUniqueViolation(err) {
		return nil, ErrExists
	}
	return res, err
}

func (s *SQLStore) queryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return s.db.QueryRowContext(ctx, s.rebind(query), args...)
}

func isUniqueViolation(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "SQLSTATE 23505")
}

func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *SQLStore) Close() error { return s.db.Close() }

func (s *SQLStore) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *SQLStore) CountPasswords(ctx context.Context) (int, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM users WHERE password_hash <> ''`).Scan(&n)
	return n, err
}

func (s *SQLStore) Owner(ctx context.Context) (User, error) {
	return s.scanUser(s.queryRow(ctx, `SELECT id, email, name, password_hash, created_at FROM users ORDER BY created_at, id LIMIT 1`))
}

// An account without an email keeps its ID in the column, which is unique and
// can't be mistaken for an email: there's no @ in it.
func (s *SQLStore) CreateUser(ctx context.Context, u User) error {
	email := strings.ToLower(u.Email)
	if email == "" {
		email = u.ID
	}
	_, err := s.exec(ctx, `INSERT INTO users (id, email, name, password_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
		u.ID, email, u.Name, u.PasswordHash, millis(u.CreatedAt))
	return err
}

func (s *SQLStore) scanUser(row *sql.Row) (User, error) {
	var u User
	var created int64
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &created); err != nil {
		return User{}, notFound(err)
	}
	if u.Email == u.ID {
		u.Email = ""
	}
	u.CreatedAt = fromMillis(created)
	return u, nil
}

func (s *SQLStore) UserByEmail(ctx context.Context, email string) (User, error) {
	if !strings.Contains(email, "@") {
		return User{}, ErrNotFound
	}
	return s.scanUser(s.queryRow(ctx, `SELECT id, email, name, password_hash, created_at FROM users WHERE email = ?`, strings.ToLower(email)))
}

func (s *SQLStore) UserByID(ctx context.Context, id string) (User, error) {
	return s.scanUser(s.queryRow(ctx, `SELECT id, email, name, password_hash, created_at FROM users WHERE id = ?`, id))
}

func (s *SQLStore) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT id, email, name, password_hash, created_at FROM users ORDER BY created_at, id`))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []User
	for rows.Next() {
		var u User
		var created int64
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &created); err != nil {
			return nil, err
		}
		if u.Email == u.ID {
			u.Email = ""
		}
		u.CreatedAt = fromMillis(created)
		out = append(out, u)
	}
	return out, rows.Err()
}

// DeleteUser deletes what refers to the user before the user, in one
// transaction, rather than counting on cascades: SQLite only cascades when
// foreign keys are on, and setup links have no foreign key. Its environments'
// tunnels stay, for CleanTunnels to remove from Cloudflare or the tailnet.
func (s *SQLStore) DeleteUser(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range []string{
		`DELETE FROM mcp_tokens WHERE pairing_id IN (SELECT p.id FROM mcp_pairings p JOIN environments e ON e.id = p.environment_id WHERE e.owner_id = ?)`,
		`DELETE FROM mcp_pairings WHERE environment_id IN (SELECT id FROM environments WHERE owner_id = ?)`,
		`DELETE FROM environments WHERE owner_id = ?`,
		`DELETE FROM sessions WHERE user_id = ?`,
		`DELETE FROM entra_links WHERE user_id = ?`,
		`DELETE FROM setup_links WHERE user_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, s.rebind(stmt), id); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM users WHERE id = ?`), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *SQLStore) CreateSession(ctx context.Context, x Session) error {
	_, err := s.exec(ctx, `INSERT INTO sessions (id, token_hash, user_id, label, created_at, expires_at, last_seen_at, jkt) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		x.ID, x.TokenHash, x.UserID, x.Label, millis(x.CreatedAt), millis(x.ExpiresAt), millis(x.LastSeenAt), x.JKT)
	return err
}

const sessionColumns = `id, token_hash, user_id, label, created_at, expires_at, last_seen_at, jkt`

func scanSession(row scanner) (Session, error) {
	var x Session
	var created, expires, seen int64
	if err := row.Scan(&x.ID, &x.TokenHash, &x.UserID, &x.Label, &created, &expires, &seen, &x.JKT); err != nil {
		return Session{}, notFound(err)
	}
	x.CreatedAt, x.ExpiresAt, x.LastSeenAt = fromMillis(created), fromMillis(expires), fromMillis(seen)
	return x, nil
}

func (s *SQLStore) Session(ctx context.Context, tokenHash string, now time.Time) (Session, error) {
	return scanSession(s.queryRow(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE token_hash = ? AND expires_at > ?`, tokenHash, millis(now)))
}

func (s *SQLStore) Sessions(ctx context.Context, userID string, now time.Time) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT `+sessionColumns+` FROM sessions WHERE user_id = ? AND expires_at > ? ORDER BY last_seen_at DESC, created_at DESC`), userID, millis(now))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Session{}
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *SQLStore) DeleteSessionByID(ctx context.Context, userID, id string) error {
	res, err := s.exec(ctx, `DELETE FROM sessions WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) TouchSession(ctx context.Context, tokenHash string, seen, expires time.Time) error {
	_, err := s.exec(ctx, `UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE token_hash = ?`, millis(seen), millis(expires), tokenHash)
	return err
}

func (s *SQLStore) ReplaceSetupLink(ctx context.Context, l SetupLink) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM setup_links WHERE user_id = ?`), l.UserID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO setup_links (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`),
		l.TokenHash, l.UserID, millis(l.CreatedAt), millis(l.ExpiresAt)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) TakeSetupLink(ctx context.Context, tokenHash string, now time.Time) (SetupLink, error) {
	var l SetupLink
	var created, expires int64
	err := s.queryRow(ctx, `DELETE FROM setup_links WHERE token_hash = ? RETURNING token_hash, user_id, created_at, expires_at`, tokenHash).
		Scan(&l.TokenHash, &l.UserID, &created, &expires)
	if err != nil {
		return SetupLink{}, notFound(err)
	}
	l.CreatedAt, l.ExpiresAt = fromMillis(created), fromMillis(expires)
	if !l.ExpiresAt.IsZero() && !now.Before(l.ExpiresAt) {
		return SetupLink{}, ErrNotFound
	}
	return l, nil
}

func (s *SQLStore) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.exec(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *SQLStore) DeleteSessions(ctx context.Context, userID string) error {
	_, err := s.exec(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

func (s *SQLStore) SetPassword(ctx context.Context, userID, passwordHash string) error {
	res, err := s.exec(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) CreateEnvironment(ctx context.Context, e Environment) error {
	_, err := s.exec(ctx, `INSERT INTO environments (id, owner_id, name, token_hash, created_at, last_seen_at, version, hostname, connect_key, connect_client_jkt) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.OwnerID, e.Name, e.TokenHash, millis(e.CreatedAt), millis(e.LastSeenAt), e.Version, e.Hostname, e.ConnectKey, e.ConnectClientJKT)
	return err
}

const environmentColumns = `id, owner_id, name, token_hash, created_at, last_seen_at, version, hostname, connect_key, connect_client_jkt`

type scanner interface{ Scan(dest ...any) error }

func scanEnvironment(row scanner) (Environment, error) {
	var e Environment
	var created, seen int64
	if err := row.Scan(&e.ID, &e.OwnerID, &e.Name, &e.TokenHash, &created, &seen, &e.Version, &e.Hostname, &e.ConnectKey, &e.ConnectClientJKT); err != nil {
		return Environment{}, notFound(err)
	}
	e.CreatedAt, e.LastSeenAt = fromMillis(created), fromMillis(seen)
	return e, nil
}

func (s *SQLStore) Environments(ctx context.Context, ownerID string) ([]Environment, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT `+environmentColumns+` FROM environments WHERE owner_id = ? ORDER BY name`), ownerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	envs := []Environment{}
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		envs = append(envs, e)
	}
	return envs, rows.Err()
}

func (s *SQLStore) Environment(ctx context.Context, id string) (Environment, error) {
	return scanEnvironment(s.queryRow(ctx, `SELECT `+environmentColumns+` FROM environments WHERE id = ?`, id))
}

func (s *SQLStore) EnvironmentByToken(ctx context.Context, tokenHash string) (Environment, error) {
	return scanEnvironment(s.queryRow(ctx, `SELECT `+environmentColumns+` FROM environments WHERE token_hash = ?`, tokenHash))
}

func (s *SQLStore) SeenEnvironment(ctx context.Context, id string, seen time.Time, version, hostname string) error {
	_, err := s.exec(ctx, `UPDATE environments SET last_seen_at = ?, version = ?, hostname = ? WHERE id = ?`, millis(seen), version, hostname, id)
	return err
}

func (s *SQLStore) SetEnvironmentToken(ctx context.Context, id, tokenHash string) error {
	res, err := s.exec(ctx, `UPDATE environments SET token_hash = ? WHERE id = ?`, tokenHash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) SetEnvironmentClientJKT(ctx context.Context, id, jkt string) error {
	_, err := s.exec(ctx, `UPDATE environments SET connect_client_jkt = ? WHERE id = ?`, jkt, id)
	return err
}

func (s *SQLStore) InitSetting(ctx context.Context, name, value string) (string, error) {
	if _, err := s.exec(ctx, `INSERT INTO hub_settings (name, value) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`, name, value); err != nil {
		return "", err
	}
	var out string
	err := s.queryRow(ctx, `SELECT value FROM hub_settings WHERE name = ?`, name).Scan(&out)
	return out, notFound(err)
}

func (s *SQLStore) DeleteEnvironment(ctx context.Context, id string) error {
	// Its MCP pairings go first, and their tokens: SQLite only cascades when
	// foreign keys are on.
	if _, err := s.exec(ctx, `DELETE FROM mcp_tokens WHERE pairing_id IN (SELECT id FROM mcp_pairings WHERE environment_id = ?)`, id); err != nil {
		return err
	}
	if _, err := s.exec(ctx, `DELETE FROM mcp_pairings WHERE environment_id = ?`, id); err != nil {
		return err
	}
	res, err := s.exec(ctx, `DELETE FROM environments WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) SaveEnvironmentTunnel(ctx context.Context, t EnvironmentTunnel) error {
	_, err := s.exec(ctx, `INSERT INTO environment_tunnels (environment_id, transport, hostname, tunnel_id, dns_record_id, address, created_at, requested_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (environment_id) DO UPDATE SET transport = excluded.transport, hostname = excluded.hostname, tunnel_id = excluded.tunnel_id,
			dns_record_id = excluded.dns_record_id, address = excluded.address, created_at = excluded.created_at, requested_at = excluded.requested_at`,
		t.EnvironmentID, t.Transport, t.Hostname, t.TunnelID, t.DNSRecordID, t.Address, millis(t.CreatedAt), millis(t.RequestedAt))
	return err
}

const environmentTunnelColumns = `environment_id, transport, hostname, tunnel_id, dns_record_id, address, created_at, requested_at`

func scanEnvironmentTunnel(row scanner) (EnvironmentTunnel, error) {
	var t EnvironmentTunnel
	var created, requested int64
	if err := row.Scan(&t.EnvironmentID, &t.Transport, &t.Hostname, &t.TunnelID, &t.DNSRecordID, &t.Address, &created, &requested); err != nil {
		return EnvironmentTunnel{}, notFound(err)
	}
	t.CreatedAt, t.RequestedAt = fromMillis(created), fromMillis(requested)
	return t, nil
}

func (s *SQLStore) EnvironmentTunnel(ctx context.Context, environmentID string) (EnvironmentTunnel, error) {
	return scanEnvironmentTunnel(s.queryRow(ctx, `SELECT `+environmentTunnelColumns+` FROM environment_tunnels WHERE environment_id = ?`, environmentID))
}

func (s *SQLStore) EnvironmentTunnels(ctx context.Context) ([]EnvironmentTunnel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+environmentTunnelColumns+` FROM environment_tunnels ORDER BY environment_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []EnvironmentTunnel{}
	for rows.Next() {
		t, err := scanEnvironmentTunnel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *SQLStore) TunnelRequested(ctx context.Context, environmentID string, at time.Time) error {
	_, err := s.exec(ctx, `UPDATE environment_tunnels SET requested_at = ? WHERE environment_id = ?`, millis(at), environmentID)
	return err
}

func (s *SQLStore) DeleteEnvironmentTunnel(ctx context.Context, environmentID string) error {
	_, err := s.exec(ctx, `DELETE FROM environment_tunnels WHERE environment_id = ?`, environmentID)
	return err
}

// LinkEntra links a Microsoft account to a user, in place of the one it had.
func (s *SQLStore) LinkEntra(ctx context.Context, l EntraLink) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM entra_links WHERE user_id = ?`), l.UserID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO entra_links (user_id, tenant_id, object_id, username, created_at) VALUES (?, ?, ?, ?, ?)`),
		l.UserID, l.TenantID, l.ObjectID, l.Username, millis(l.CreatedAt)); err != nil {
		if isUniqueViolation(err) {
			return ErrExists
		}
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) AddEntraLink(ctx context.Context, l EntraLink) error {
	_, err := s.exec(ctx, `INSERT INTO entra_links (user_id, tenant_id, object_id, username, created_at) VALUES (?, ?, ?, ?, ?)`,
		l.UserID, l.TenantID, l.ObjectID, l.Username, millis(l.CreatedAt))
	return err
}

func (s *SQLStore) EntraLinkOf(ctx context.Context, userID string) (EntraLink, error) {
	var l EntraLink
	var created int64
	err := s.queryRow(ctx, `SELECT user_id, tenant_id, object_id, username, created_at FROM entra_links WHERE user_id = ?`, userID).
		Scan(&l.UserID, &l.TenantID, &l.ObjectID, &l.Username, &created)
	if err != nil {
		return EntraLink{}, notFound(err)
	}
	l.CreatedAt = fromMillis(created)
	return l, nil
}

func (s *SQLStore) UserByEntra(ctx context.Context, tenantID, objectID string) (User, error) {
	return s.scanUser(s.queryRow(ctx, `SELECT u.id, u.email, u.name, u.password_hash, u.created_at FROM users u
		JOIN entra_links l ON l.user_id = u.id WHERE l.tenant_id = ? AND l.object_id = ?`, strings.ToLower(tenantID), strings.ToLower(objectID)))
}

func (s *SQLStore) UnlinkEntra(ctx context.Context, userID string) error {
	res, err := s.exec(ctx, `DELETE FROM entra_links WHERE user_id = ?`, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
