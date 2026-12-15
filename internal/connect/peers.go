package connect

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// A linked machine reaching the account's other machines, as the desktop
// app's "other computers" do: the machine is their client, like a signed-in
// phone, but signs its calls to the service with its own key instead of a
// device token (GET /v1/machine/machines, POST /v1/machine/machines/{id}/
// bootstrap). A credential must be bound to a P-256 key (DPoP, which the
// other machine checks when it is redeemed), so the machine keeps one for
// that, beside its Ed25519 machine key.

// NewClientKey makes the P-256 key a machine reaches the others with.
func NewClientKey() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// EncodeClientKey and DecodeClientKey keep it as its private scalar, base64url.
func EncodeClientKey(k *ecdsa.PrivateKey) string {
	b, _ := k.Bytes()
	return b64.EncodeToString(b)
}

func DecodeClientKey(s string) (*ecdsa.PrivateKey, error) {
	b, err := b64.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return ecdsa.ParseRawPrivateKey(elliptic.P256(), b)
}

func clientJWK(k *ecdsa.PrivateKey) (x, y string) {
	pub, _ := k.PublicKey.Bytes() // 0x04 || X || Y
	return b64.EncodeToString(pub[1:33]), b64.EncodeToString(pub[33:65])
}

// ClientThumbprint is the key's RFC 7638 thumbprint, the jkt machines know
// this client by.
func ClientThumbprint(k *ecdsa.PrivateKey) string { return Thumbprint(clientJWK(k)) }

// DPoPProof is a proof of k for one request (RFC 9449, ES256), with ath when
// token isn't "".
func DPoPProof(k *ecdsa.PrivateKey, method, rawURL, token string, now time.Time) (string, error) {
	x, y := clientJWK(k)
	h, err := json.Marshal(map[string]any{"typ": TypDPoP, "alg": "ES256", "jwk": map[string]string{"kty": "EC", "crv": "P-256", "x": x, "y": y}})
	if err != nil {
		return "", err
	}
	claims := map[string]any{"htm": method, "htu": stripQuery(rawURL), "iat": now.Unix(), "jti": Random(16)}
	if token != "" {
		sum := sha256.Sum256([]byte(token))
		claims["ath"] = b64.EncodeToString(sum[:])
	}
	p, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	input := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, k, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + b64.EncodeToString(sig), nil
}

// Peer is another machine of the account, as GET /v1/machine/machines lists it.
type Peer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Hostname   string `json:"hostname"`
	URL        string `json:"url"`
	Version    string `json:"version"`
	LastSeenAt int64  `json:"lastSeenAt"`
}

// Peers lists the account's other machines.
func (c *Client) Peers(ctx context.Context) ([]Peer, error) {
	var out struct {
		Machines []Peer `json:"machines"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/machine/machines", true, nil, &out)
	return out.Machines, err
}

// Bootstrap is a one-time credential for one machine, bound to a client key.
type Bootstrap struct {
	Credential       string `json:"credential"`
	ExpiresAt        int64  `json:"expiresAt"`
	RedeemURL        string `json:"redeemUrl"`
	ApprovalRequired bool   `json:"approvalRequired"`
	ApprovalCode     string `json:"approvalCode"`
}

// BootstrapPeer asks the service, which asks machine id, for a credential
// bound to k.
func (c *Client) BootstrapPeer(ctx context.Context, id string, k *ecdsa.PrivateKey) (Bootstrap, error) {
	path := "/v1/machine/machines/" + url.PathEscape(id) + "/bootstrap"
	proof, err := DPoPProof(k, http.MethodPost, c.service()+path, "", time.Now())
	if err != nil {
		return Bootstrap{}, err
	}
	var out Bootstrap
	err = c.doWith(ctx, http.MethodPost, path, true, map[string]string{"DPoP": proof}, nil, &out)
	return out, err
}

// ErrApproval is a machine waiting for someone there to approve Code before
// the credential can be spent.
type ErrApproval struct{ Code string }

func (e *ErrApproval) Error() string {
	return "that computer asks for new devices to be approved: approve " + e.Code + " on it, in Settings → Connect"
}

// Session is what redeeming gives: the machine's phone API session.
type Session struct {
	Token string          `json:"token"`
	Phone json.RawMessage `json:"phone"`
}

// Redeem spends a credential with the machine itself, at redeemURL.
func Redeem(ctx context.Context, hc *http.Client, k *ecdsa.PrivateKey, redeemURL, credential string) (Session, error) {
	proof, err := DPoPProof(k, http.MethodPost, redeemURL, "", time.Now())
	if err != nil {
		return Session{}, err
	}
	body, _ := json.Marshal(map[string]any{"credential": credential, "bearer": true})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, redeemURL, bytes.NewReader(body))
	if err != nil {
		return Session{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("DPoP", proof)
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return Session{}, fmt.Errorf("that computer can't be reached: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		var refusal struct {
			Error            string `json:"error"`
			ApprovalRequired bool   `json:"approvalRequired"`
			ApprovalCode     string `json:"approvalCode"`
		}
		_ = json.Unmarshal(data, &refusal)
		if refusal.ApprovalRequired && refusal.ApprovalCode != "" {
			return Session{}, &ErrApproval{Code: refusal.ApprovalCode}
		}
		if refusal.Error == "" {
			refusal.Error = fmt.Sprintf("that computer answered %d", res.StatusCode)
		}
		return Session{}, &Error{Status: res.StatusCode, Code: "machine_refused", Message: refusal.Error}
	}
	var out Session
	if err := json.Unmarshal(data, &out); err != nil {
		return Session{}, err
	}
	if out.Token == "" {
		return Session{}, errors.New("that computer gave no session: update AgentBox on it")
	}
	return out, nil
}
