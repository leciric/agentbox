package state

import (
	"context"
	"time"
)

// AgentBox Connect (internal/daemon/connect.go): this machine linked to an
// account on the hosted sign-in service, reached at a hostname of its own.

// The link, once made. The machine's private key and its tunnel's token are
// kept with secrets.Store, encrypted; the rest is plain.
const (
	SettingConnectService      = "connect_service"       // the service's URL
	SettingConnectServiceKey   = "connect_service_key"   // its Ed25519 public key, base64url
	SettingConnectMachine      = "connect_machine"       // this machine's id there
	SettingConnectHostname     = "connect_hostname"      // ab-<id>.useagentbox.dev
	SettingConnectAccount      = "connect_account"       // the account's id
	SettingConnectAccountEmail = "connect_account_email" // and who it is, to show
	SettingConnectAccountName  = "connect_account_name"
	SettingConnectKey          = "connect_key"          // secret: the machine's Ed25519 seed, base64url
	SettingConnectTunnelToken  = "connect_tunnel_token" // secret
	// SettingConnectClientKey is the P-256 key this machine reaches the
	// account's other machines with, and SettingConnectPeers its sessions
	// there, by machine id (internal/daemon/connectpeers.go): both secret.
	SettingConnectClientKey = "connect_client_key"
	SettingConnectPeers     = "connect_peers"
	// SettingAccountHubs is what this machine has of the hubs on the account:
	// each one's address and this machine's own pool token there
	// (internal/daemon/accounthubs.go). Secret.
	SettingAccountHubs = "account_hubs"
	// SettingRemoteReach is which of the other computers with agents here
	// could be reached, as last settled (internal/daemon/reach.go).
	SettingRemoteReach = "remote_reach"
	// SettingConnectTransport is "hub" (hubapi.ConnectTransportHub) when the
	// service is a self-hosted hub: the machine dials SettingConnectHub's
	// tunnel endpoint with its tunnel token instead of running cloudflared,
	// and devices reach it at SettingConnectURL, through the hub. Empty for
	// Connect's own Cloudflare Tunnel, at https://SettingConnectHostname.
	SettingConnectTransport = "connect_transport"
	SettingConnectHub       = "connect_hub"
	SettingConnectURL       = "connect_url"
	// SettingConnectServices is the Connect services this machine offers
	// to sign in to, a JSON list of URLs: AgentBox's own and the hubs added
	// (internal/daemon/connect.go, connectServices).
	SettingConnectServices = "connect_services"
	// SettingConnectApproval, a flag, makes a new device wait for someone at
	// this machine to approve its key before its first session.
	SettingConnectApproval = "connect_require_approval"
)

// DefaultConnectTunnelPort is where the Connect tunnel's cloudflared reaches
// the daemon, on the loopback address of AgentBox's own machine. The service
// sets every machine's tunnel to send its hostname here (connect/src).
const DefaultConnectTunnelPort = 7783

// ConnectKey is a Connect device's key approved on this machine.
type ConnectKey struct {
	JKT      string
	Name     string
	Approved time.Time
}

// AddConnectPhone gives a Connect device a session, as pairing a phone does,
// marked with its key and, for another computer of the account, that
// computer's Connect id (Phone.ConnectMachine).
func (s *Store) AddConnectPhone(ctx context.Context, name, jkt, machine string) (Phone, string, error) {
	p, token, err := s.AddPhone(ctx, name)
	if err != nil {
		return Phone{}, "", err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE phones SET connect_key = ?, connect_machine = ? WHERE id = ?`, jkt, machine, p.ID); err != nil {
		return Phone{}, "", err
	}
	p.ConnectKey, p.ConnectMachine = jkt, machine
	return p, token, nil
}

// RemoveConnectPhones ends the sessions of the device with key jkt, or of
// every Connect device when jkt is "", and returns the ids of the phones
// removed.
func (s *Store) RemoveConnectPhones(ctx context.Context, jkt string) ([]string, error) {
	q, args := `DELETE FROM phones WHERE connect_key != '' RETURNING id`, []any{}
	if jkt != "" {
		q, args = `DELETE FROM phones WHERE connect_key = ? RETURNING id`, []any{jkt}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ApproveConnectKey lets the device with key jkt in while new devices need
// approval.
func (s *Store) ApproveConnectKey(ctx context.Context, jkt, name string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO connect_keys (jkt, name, approved_at) VALUES (?, ?, ?)
		ON CONFLICT (jkt) DO UPDATE SET name = excluded.name`, jkt, name, time.Now().Unix())
	return err
}

// ConnectKeyApproved says the device with key jkt was approved.
func (s *Store) ConnectKeyApproved(ctx context.Context, jkt string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM connect_keys WHERE jkt = ?`, jkt).Scan(&n)
	return n > 0, err
}

// ConnectKeys are the approved device keys, the newest first.
func (s *Store) ConnectKeys(ctx context.Context) ([]ConnectKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT jkt, name, approved_at FROM connect_keys ORDER BY approved_at DESC, jkt`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ConnectKey
	for rows.Next() {
		var k ConnectKey
		var at int64
		if err := rows.Scan(&k.JKT, &k.Name, &at); err != nil {
			return nil, err
		}
		k.Approved = time.Unix(at, 0)
		out = append(out, k)
	}
	return out, rows.Err()
}

// RemoveConnectKey forgets an approval, or every one when jkt is "".
func (s *Store) RemoveConnectKey(ctx context.Context, jkt string) error {
	if jkt == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM connect_keys`)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM connect_keys WHERE jkt = ?`, jkt)
	return err
}
