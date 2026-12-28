package hub

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AccountLink is an AgentBox Connect account the hub is on (accounts.go).
type AccountLink struct {
	ID         string // the hub's entry on the account, as the service named it
	Service    string // the service's URL
	ServiceKey string // its Ed25519 public key, which signs its requests
	Account    string // the account's ID there
	Email      string
	Name       string
	URL        string // the hub's address, as the account has it
	AddedBy    string // the admin who allowed it
	CreatedAt  time.Time
}

// AccountToken is the pool token of one of an account's computers. Token is
// not found (PoolToken.ID "") once the hub's admin revoked it.
type AccountToken struct {
	LinkID   string
	DeviceID string
	TokenID  string
	IssuedAt time.Time
}

// ErrShutOut is a computer whose pool token the hub's admin revoked.
var ErrShutOut = errors.New("the hub's admin revoked its pool token")

// AccountStore keeps the accounts the hub is on.
type AccountStore interface {
	// SaveAccountLink adds an account, or replaces the one with its ID, and
	// lets back in the computers the admin shut out of it.
	SaveAccountLink(ctx context.Context, l AccountLink) error
	AccountLinks(ctx context.Context) ([]AccountLink, error)
	AccountLink(ctx context.Context, id string) (AccountLink, error)
	DeleteAccountLink(ctx context.Context, id string) error

	// AccountTokens are the tokens of the link's computers, or of every
	// link's for "".
	AccountTokens(ctx context.Context, linkID string) ([]AccountToken, error)
	// IsAccountToken is whether the pool token is an account's computer's.
	IsAccountToken(ctx context.Context, tokenID string) (bool, error)
	// IssueAccountToken gives a computer the pool token fresh, or, when it has
	// one already, that one with fresh's secret and label. ErrNotFound without
	// the link, ErrShutOut when its token was revoked.
	IssueAccountToken(ctx context.Context, linkID, deviceID string, fresh PoolToken) (PoolToken, error)
	// CheckAccountDevice is ErrShutOut when the computer's token was revoked.
	CheckAccountDevice(ctx context.Context, linkID, deviceID string) error
	ForgetAccountToken(ctx context.Context, linkID, deviceID string) error
}

const accountLinkColumns = `id, service, service_key, account_id, email, name, url, added_by, created_at`

func scanAccountLink(row scanner) (AccountLink, error) {
	var l AccountLink
	var created int64
	if err := row.Scan(&l.ID, &l.Service, &l.ServiceKey, &l.Account, &l.Email, &l.Name, &l.URL, &l.AddedBy, &created); err != nil {
		return AccountLink{}, notFound(err)
	}
	l.CreatedAt = fromMillis(created)
	return l, nil
}

func (s *SQLStore) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		if isUniqueViolation(err) {
			return ErrExists
		}
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) SaveAccountLink(ctx context.Context, l AccountLink) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM connect_accounts WHERE id = ?`), l.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM connect_account_tokens WHERE link_id = ? AND token_id NOT IN (SELECT id FROM pool_tokens)`), l.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO connect_accounts (`+accountLinkColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			l.ID, l.Service, l.ServiceKey, l.Account, l.Email, l.Name, l.URL, l.AddedBy, millis(l.CreatedAt))
		return err
	})
}

func (s *SQLStore) AccountLinks(ctx context.Context) ([]AccountLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+accountLinkColumns+` FROM connect_accounts ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AccountLink
	for rows.Next() {
		l, err := scanAccountLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *SQLStore) AccountLink(ctx context.Context, id string) (AccountLink, error) {
	return scanAccountLink(s.queryRow(ctx, `SELECT `+accountLinkColumns+` FROM connect_accounts WHERE id = ?`, id))
}

func (s *SQLStore) DeleteAccountLink(ctx context.Context, id string) error {
	_, err := s.exec(ctx, `DELETE FROM connect_accounts WHERE id = ?`, id)
	return err
}

func (s *SQLStore) AccountTokens(ctx context.Context, linkID string) ([]AccountToken, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT link_id, device_id, token_id, issued_at FROM connect_account_tokens WHERE ? = '' OR link_id = ? ORDER BY issued_at, device_id`), linkID, linkID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AccountToken
	for rows.Next() {
		var t AccountToken
		var issued int64
		if err := rows.Scan(&t.LinkID, &t.DeviceID, &t.TokenID, &issued); err != nil {
			return nil, err
		}
		t.IssuedAt = fromMillis(issued)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *SQLStore) IsAccountToken(ctx context.Context, tokenID string) (bool, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM connect_account_tokens WHERE token_id = ?`, tokenID).Scan(&n)
	return n > 0, err
}

func (s *SQLStore) CheckAccountDevice(ctx context.Context, linkID, deviceID string) error {
	var n int
	if err := s.queryRow(ctx, `SELECT COUNT(*) FROM connect_account_tokens WHERE link_id = ? AND device_id = ? AND token_id NOT IN (SELECT id FROM pool_tokens)`,
		linkID, deviceID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrShutOut
	}
	return nil
}

func (s *SQLStore) IssueAccountToken(ctx context.Context, linkID, deviceID string, fresh PoolToken) (PoolToken, error) {
	out := fresh
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM connect_accounts WHERE id = ?`), linkID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		var have string
		switch err := tx.QueryRowContext(ctx, s.rebind(`SELECT token_id FROM connect_account_tokens WHERE link_id = ? AND device_id = ?`), linkID, deviceID).Scan(&have); {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO pool_tokens (`+poolTokenColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`),
				fresh.ID, fresh.Kind, fresh.Label, fresh.TokenHash, fresh.CreatedBy, millis(fresh.CreatedAt), millis(fresh.LastUsedAt)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO connect_account_tokens (link_id, device_id, token_id, issued_at) VALUES (?, ?, ?, ?)`),
				linkID, deviceID, fresh.ID, millis(fresh.CreatedAt))
			return err
		case err != nil:
			return err
		}
		res, err := tx.ExecContext(ctx, s.rebind(`UPDATE pool_tokens SET token_hash = ?, label = ? WHERE id = ?`), fresh.TokenHash, fresh.Label, have)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrShutOut
		}
		out.ID = have
		_, err = tx.ExecContext(ctx, s.rebind(`UPDATE connect_account_tokens SET issued_at = ? WHERE link_id = ? AND device_id = ?`), millis(fresh.CreatedAt), linkID, deviceID)
		return err
	})
	return out, err
}

func (s *SQLStore) ForgetAccountToken(ctx context.Context, linkID, deviceID string) error {
	_, err := s.exec(ctx, `DELETE FROM connect_account_tokens WHERE link_id = ? AND device_id = ?`, linkID, deviceID)
	return err
}
