package hub

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// eachStore runs fn against SQLite, and against Postgres when
// AGENTBOX_TEST_POSTGRES names a database that the test may empty.
func eachStore(t *testing.T, fn func(t *testing.T, s Store)) {
	eachDatabase(t, func(t *testing.T, dsn string) {
		s, err := OpenStore(context.Background(), dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		fn(t, s)
	})
}

// eachDatabase runs fn with the DSN of an empty SQLite database, and of an
// emptied Postgres one when AGENTBOX_TEST_POSTGRES names one, for a test
// that opens it more than once.
func eachDatabase(t *testing.T, fn func(t *testing.T, dsn string)) {
	ctx := context.Background()
	t.Run("sqlite", func(t *testing.T) {
		fn(t, "sqlite:"+filepath.Join(t.TempDir(), "hub.db"))
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("AGENTBOX_TEST_POSTGRES")
		if dsn == "" {
			t.Skip("set AGENTBOX_TEST_POSTGRES to a Postgres database the test may empty")
		}
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			t.Fatal(err)
		}
		// Every table, whichever migrations made it: the next test starts
		// from an empty database too.
		rows, err := db.QueryContext(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = current_schema()`)
		if err != nil {
			t.Fatal(err)
		}
		var tables []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			tables = append(tables, `"`+name+`"`)
		}
		_ = rows.Close()
		if len(tables) > 0 {
			if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS `+strings.Join(tables, ", ")+` CASCADE`); err != nil {
				t.Fatal(err)
			}
		}
		_ = db.Close()
		fn(t, dsn)
	})
}

func TestStoreUsersAndSessions(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Millisecond)
		if n, err := s.CountUsers(ctx); err != nil || n != 0 {
			t.Fatalf("CountUsers = %d, %v", n, err)
		}
		u := User{ID: newID("usr_"), Email: "Owner@Example.com", Name: "Owner", PasswordHash: "x", CreatedAt: now}
		if err := s.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateUser(ctx, User{ID: newID("usr_"), Email: "owner@example.com", PasswordHash: "y", CreatedAt: now}); !errors.Is(err, ErrExists) {
			t.Errorf("the same email in another case: err = %v, want ErrExists", err)
		}
		got, err := s.UserByEmail(ctx, "OWNER@example.com")
		if err != nil || got.ID != u.ID || got.Email != "owner@example.com" || !got.CreatedAt.Equal(now) {
			t.Errorf("UserByEmail = %+v, %v", got, err)
		}
		if _, err := s.UserByID(ctx, "usr_missing"); !errors.Is(err, ErrNotFound) {
			t.Errorf("UserByID(missing): err = %v", err)
		}

		sess := Session{TokenHash: hashToken(newToken(sessionPrefix)), UserID: u.ID, Label: "cli", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := s.CreateSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Session(ctx, sess.TokenHash, now); err != nil || got.UserID != u.ID || got.Label != "cli" {
			t.Errorf("Session = %+v, %v", got, err)
		}
		if _, err := s.Session(ctx, sess.TokenHash, now.Add(2*time.Hour)); !errors.Is(err, ErrNotFound) {
			t.Errorf("an expired session: err = %v, want ErrNotFound", err)
		}
		if err := s.DeleteSession(ctx, sess.TokenHash); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Session(ctx, sess.TokenHash, now); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted session: err = %v", err)
		}
	})
}

func TestStoreEnvironments(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Millisecond)
		owner := User{ID: newID("usr_"), Email: "owner@example.com", PasswordHash: "x", CreatedAt: now}
		other := User{ID: newID("usr_"), Email: "other@example.com", PasswordHash: "x", CreatedAt: now}
		for _, u := range []User{owner, other} {
			if err := s.CreateUser(ctx, u); err != nil {
				t.Fatal(err)
			}
		}
		vps := Environment{ID: newID("env_"), OwnerID: owner.ID, Name: "vps", TokenHash: hashToken(newToken(environmentPrefix)), CreatedAt: now}
		pc := Environment{ID: newID("env_"), OwnerID: owner.ID, Name: "pc", TokenHash: hashToken(newToken(environmentPrefix)), CreatedAt: now}
		for _, e := range []Environment{vps, pc} {
			if err := s.CreateEnvironment(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.CreateEnvironment(ctx, Environment{ID: newID("env_"), OwnerID: owner.ID, Name: "vps", TokenHash: "other", CreatedAt: now}); !errors.Is(err, ErrExists) {
			t.Errorf("a second environment named vps: err = %v, want ErrExists", err)
		}
		if err := s.CreateEnvironment(ctx, Environment{ID: newID("env_"), OwnerID: other.ID, Name: "vps", TokenHash: "theirs", CreatedAt: now}); err != nil {
			t.Errorf("another account's vps: %v", err)
		}

		envs, err := s.Environments(ctx, owner.ID)
		if err != nil || len(envs) != 2 || envs[0].Name != "pc" || envs[1].Name != "vps" || !envs[1].LastSeenAt.IsZero() {
			t.Fatalf("Environments = %+v, %v", envs, err)
		}
		if got, err := s.EnvironmentByToken(ctx, vps.TokenHash); err != nil || got.ID != vps.ID {
			t.Errorf("EnvironmentByToken = %+v, %v", got, err)
		}
		seen := now.Add(time.Minute)
		if err := s.SeenEnvironment(ctx, vps.ID, seen, "0.2.0", "vps-1"); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Environment(ctx, vps.ID); err != nil || !got.LastSeenAt.Equal(seen) || got.Version != "0.2.0" || got.Hostname != "vps-1" {
			t.Errorf("after SeenEnvironment: %+v, %v", got, err)
		}
		if err := s.DeleteEnvironment(ctx, pc.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteEnvironment(ctx, pc.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("deleting it again: err = %v, want ErrNotFound", err)
		}
		if _, err := s.EnvironmentByToken(ctx, pc.TokenHash); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted environment's token: err = %v", err)
		}
	})
}

func TestStoreReopens(t *testing.T) {
	ctx := context.Background()
	path := "sqlite:" + filepath.Join(t.TempDir(), "hub.db")
	s, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser(ctx, User{ID: "usr_1", Email: "a@example.com", PasswordHash: "x", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = OpenStore(ctx, path)
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	defer func() { _ = s.Close() }()
	if n, _ := s.CountUsers(ctx); n != 1 {
		t.Errorf("after reopening, CountUsers = %d", n)
	}
	if _, err := OpenStore(ctx, "mysql://nope"); err == nil {
		t.Error("an unsupported database opened")
	}
	if got := redact("postgres://agentbox:s3cret@db:5432/agentbox"); got != "postgres://agentbox:***@db:5432/agentbox" {
		t.Errorf("redact = %q", got)
	}
}

func TestPasswords(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Error("a 5-character password was accepted")
	}
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(hash, "correct horse battery") || CheckPassword(hash, "correct horse battery!") || CheckPassword("not a hash", "x") {
		t.Error("CheckPassword gave the wrong answer")
	}
}

func TestStoreUsersListAndDelete(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Millisecond)
		owner := User{ID: "usr_owner", Name: "Owner", CreatedAt: now}
		ana := User{ID: "usr_ana", Email: "Ana@Contoso.example", Name: "Ana", CreatedAt: now.Add(time.Second)}
		for _, u := range []User{ana, owner} {
			if err := s.CreateUser(ctx, u); err != nil {
				t.Fatal(err)
			}
		}
		users, err := s.Users(ctx)
		if err != nil || len(users) != 2 || users[0].ID != owner.ID || users[0].Email != "" || users[1].Email != "ana@contoso.example" || users[1].PasswordHash != "" {
			t.Fatalf("Users = %+v, %v", users, err)
		}

		// A user added by email gets a Microsoft account once, never a second.
		link := EntraLink{UserID: ana.ID, TenantID: "t", ObjectID: "oid-1", Username: "ana", CreatedAt: now}
		if err := s.AddEntraLink(ctx, link); err != nil {
			t.Fatal(err)
		}
		if err := s.AddEntraLink(ctx, EntraLink{UserID: ana.ID, TenantID: "t", ObjectID: "oid-2", CreatedAt: now}); !errors.Is(err, ErrExists) {
			t.Errorf("a second link for the user: err = %v, want ErrExists", err)
		}
		if err := s.AddEntraLink(ctx, EntraLink{UserID: owner.ID, TenantID: "t", ObjectID: "oid-1", CreatedAt: now}); !errors.Is(err, ErrExists) {
			t.Errorf("another user's object ID: err = %v, want ErrExists", err)
		}
		if l, err := s.EntraLinkOf(ctx, ana.ID); err != nil || l.ObjectID != "oid-1" {
			t.Errorf("EntraLinkOf = %+v, %v", l, err)
		}

		// Deleting her takes what she has with her, and nobody else's.
		if err := s.CreateSession(ctx, Session{ID: "dev_ana", TokenHash: "h-ana", UserID: ana.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateSession(ctx, Session{ID: "dev_owner", TokenHash: "h-owner", UserID: owner.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateEnvironment(ctx, Environment{ID: "env_ana", OwnerID: ana.ID, Name: "laptop", TokenHash: "e-ana", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateMCPPairing(ctx, MCPPairing{ID: "mcp_ana", EnvironmentID: "env_ana", Label: "Claude", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateMCPToken(ctx, MCPToken{TokenHash: "m-ana", PairingID: "mcp_ana", Kind: mcpTokenStatic, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteUser(ctx, ana.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UserByEmail(ctx, "ana@contoso.example"); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted user: err = %v", err)
		}
		if _, err := s.Session(ctx, "h-ana", now); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted user's session: err = %v", err)
		}
		if _, err := s.Environment(ctx, "env_ana"); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted user's environment: err = %v", err)
		}
		if _, err := s.MCPToken(ctx, "m-ana", now); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted user's MCP token: err = %v", err)
		}
		if _, err := s.UserByEntra(ctx, "t", "oid-1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted user's Microsoft account: err = %v", err)
		}
		if _, err := s.Session(ctx, "h-owner", now); err != nil {
			t.Errorf("the owner's session went too: %v", err)
		}
		if err := s.DeleteUser(ctx, ana.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("deleting her again: err = %v, want ErrNotFound", err)
		}
		// Her email is free for the owner to add again.
		if err := s.CreateUser(ctx, User{ID: "usr_ana2", Email: "ana@contoso.example", CreatedAt: now}); err != nil {
			t.Errorf("adding her again: %v", err)
		}
	})
}
