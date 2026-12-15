// Package connect is the machine's side of AgentBox Connect, the hosted
// sign-in service in connect/ at the top of this repository: the proofs the
// service, machines and devices exchange, and a client for the service.
//
// Every message is a compact JWS whose protected header names its kind
// (typ), so one kind can never be passed off as another. connect/src/crypto.ts
// implements the service's side of the same formats; keep the two in step.
package connect

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"sync"
	"time"

	"crypto/elliptic"
)

// DefaultService is the hosted service.
const DefaultService = "https://connect.useagentbox.dev"

// The kinds of JWS.
const (
	TypRelay       = "agentbox-relay+jwt"         // the service to a machine
	TypReply       = "agentbox-machine-reply+jwt" // a machine's answer to that
	TypMachineAuth = "agentbox-machine-auth+jwt"  // a machine's own request to the service
	TypDPoP        = "dpop+jwt"                   // a device proving its key (RFC 9449)
)

// ClockSkew is how far a proof's iat may be from this machine's clock, and
// RelayTTL the longest a relay request may live.
const (
	ClockSkew = 60 * time.Second
	RelayTTL  = 120 * time.Second
)

var b64 = base64.RawURLEncoding

// NewKey makes a machine's Ed25519 key.
func NewKey() (ed25519.PrivateKey, error) {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	return k, err
}

// EncodeKey is a machine key as it is stored: its seed, base64url.
func EncodeKey(k ed25519.PrivateKey) string { return b64.EncodeToString(k.Seed()) }

// DecodeKey reverses EncodeKey.
func DecodeKey(s string) (ed25519.PrivateKey, error) {
	seed, err := b64.DecodeString(s)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the stored AgentBox Connect key is damaged: sign out of Connect and sign in again")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// PublicKey is k's public half as the service keeps it: raw, base64url.
func PublicKey(k ed25519.PrivateKey) string {
	return b64.EncodeToString(k.Public().(ed25519.PublicKey))
}

// Sign makes a compact JWS of kind typ over payload, signed with k.
func Sign(k ed25519.PrivateKey, typ string, payload any) (string, error) {
	h, err := json.Marshal(map[string]string{"alg": "EdDSA", "typ": typ})
	if err != nil {
		return "", err
	}
	p, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	input := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	return input + "." + b64.EncodeToString(ed25519.Sign(k, []byte(input))), nil
}

type jws struct {
	header    map[string]json.RawMessage
	payload   []byte
	input     []byte
	signature []byte
}

func parse(compact string) (jws, error) {
	parts := strings.Split(strings.TrimSpace(compact), ".")
	if len(parts) != 3 {
		return jws{}, errors.New("not a compact JWS")
	}
	var j jws
	h, err := b64.DecodeString(parts[0])
	if err != nil {
		return jws{}, errors.New("not a compact JWS")
	}
	if err := json.Unmarshal(h, &j.header); err != nil {
		return jws{}, errors.New("not a compact JWS")
	}
	if j.payload, err = b64.DecodeString(parts[1]); err != nil {
		return jws{}, errors.New("not a compact JWS")
	}
	if j.signature, err = b64.DecodeString(parts[2]); err != nil {
		return jws{}, errors.New("not a compact JWS")
	}
	j.input = []byte(parts[0] + "." + parts[1])
	return j, nil
}

func (j jws) str(k string) string {
	var s string
	_ = json.Unmarshal(j.header[k], &s)
	return s
}

// Verify checks compact is a JWS of kind typ signed by pub (raw Ed25519,
// base64url), and decodes its payload into out.
func Verify(compact, typ, pub string, out any) error {
	j, err := parse(compact)
	if err != nil {
		return err
	}
	if j.str("alg") != "EdDSA" || j.str("typ") != typ {
		return fmt.Errorf("expected a %s", typ)
	}
	key, err := b64.DecodeString(pub)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("that isn't an Ed25519 public key")
	}
	if !ed25519.Verify(ed25519.PublicKey(key), j.input, j.signature) {
		return errors.New("bad signature")
	}
	d := json.NewDecoder(bytes.NewReader(j.payload))
	return d.Decode(out)
}

// Device is the Connect device a relay request is for.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	JKT  string `json:"jkt"`
}

// RelayRequest is the service asking this machine for something: "mint" a
// credential for Device, "revoke" Device's sessions, or "unlink".
type RelayRequest struct {
	Iss    string  `json:"iss"`
	Aud    string  `json:"aud"`
	Sub    string  `json:"sub"`
	Op     string  `json:"op"`
	JTI    string  `json:"jti"`
	Iat    int64   `json:"iat"`
	Exp    int64   `json:"exp"`
	Device *Device `json:"device,omitempty"`
}

// Link is what a machine knows of its link, to check relay requests by.
type Link struct {
	Service    string // the service's URL, its iss
	ServiceKey string // its Ed25519 public key
	Machine    string // this machine's id, the aud
	Account    string // the linked account, the sub
}

// VerifyRelay checks a relay request is from the service, for this machine
// and its account, fresh, and seen for the first time.
func VerifyRelay(compact string, l Link, now time.Time, seen *Nonces) (RelayRequest, error) {
	var r RelayRequest
	if err := Verify(compact, TypRelay, l.ServiceKey, &r); err != nil {
		return RelayRequest{}, fmt.Errorf("not a request from AgentBox Connect: %w", err)
	}
	switch {
	case r.Iss != l.Service:
		return RelayRequest{}, errors.New("the request is from another service")
	case r.Aud != l.Machine:
		return RelayRequest{}, errors.New("the request is for another machine")
	case r.Sub != l.Account:
		return RelayRequest{}, errors.New("the request is for another account")
	case r.Exp <= r.Iat || r.Exp-r.Iat > int64(RelayTTL/time.Second):
		return RelayRequest{}, errors.New("the request's lifetime is wrong")
	case now.Unix() < r.Iat-int64(ClockSkew/time.Second) || now.Unix() > r.Exp:
		return RelayRequest{}, errors.New("the request has expired, or this machine's clock is wrong")
	case len(r.JTI) < 8 || len(r.JTI) > 128:
		return RelayRequest{}, errors.New("the request has no jti")
	}
	if !seen.Use("relay:"+r.JTI, time.Unix(r.Exp, 0).Add(ClockSkew)) {
		return RelayRequest{}, errors.New("the request was seen before")
	}
	return r, nil
}

// Approval says a credential can't be spent until someone at this machine
// approves the device by Code.
type Approval struct {
	Required bool   `json:"required"`
	Code     string `json:"code"`
}

// Reply is this machine's signed answer to a relay request.
type Reply struct {
	Iss        string    `json:"iss"` // this machine's id
	Aud        string    `json:"aud"` // the service
	InReplyTo  string    `json:"in_reply_to"`
	Op         string    `json:"op"`
	Iat        int64     `json:"iat"`
	Credential string    `json:"credential,omitempty"`
	ExpiresAt  int64     `json:"expires_at,omitempty"`
	JKT        string    `json:"jkt,omitempty"`
	Approval   *Approval `json:"approval,omitempty"`
}

// SignReply answers r, signed with this machine's key.
func SignReply(k ed25519.PrivateKey, l Link, r RelayRequest, reply Reply, now time.Time) (string, error) {
	reply.Iss, reply.Aud, reply.InReplyTo, reply.Op, reply.Iat = l.Machine, l.Service, r.JTI, r.Op, now.Unix()
	return Sign(k, TypReply, reply)
}

// Proof is a device's checked DPoP proof.
type Proof struct {
	JKT string // its key's thumbprint
	JTI string
	Iat int64
}

// Thumbprint is RFC 7638's thumbprint of a P-256 key.
func Thumbprint(x, y string) string {
	sum := sha256.Sum256([]byte(`{"crv":"P-256","kty":"EC","x":"` + x + `","y":"` + y + `"}`))
	return b64.EncodeToString(sum[:])
}

// VerifyDPoP checks a DPoP proof (RFC 9449) for a request to method and
// rawURL, and that it is new to seen.
func VerifyDPoP(proof, method, rawURL string, now time.Time, seen *Nonces) (Proof, error) {
	if proof == "" {
		return Proof{}, errors.New("this request needs a DPoP proof")
	}
	j, err := parse(proof)
	if err != nil {
		return Proof{}, err
	}
	if j.str("typ") != TypDPoP || j.str("alg") != "ES256" {
		return Proof{}, errors.New("a DPoP proof is a dpop+jwt signed with ES256")
	}
	var jwk struct {
		Kty string `json:"kty"`
		Crv string `json:"crv"`
		X   string `json:"x"`
		Y   string `json:"y"`
		D   string `json:"d"`
	}
	if err := json.Unmarshal(j.header["jwk"], &jwk); err != nil || jwk.Kty != "EC" || jwk.Crv != "P-256" || jwk.D != "" {
		return Proof{}, errors.New("a DPoP proof carries its EC P-256 public key, and only that")
	}
	xb, errX := b64.DecodeString(jwk.X)
	yb, errY := b64.DecodeString(jwk.Y)
	if errX != nil || errY != nil || len(xb) != 32 || len(yb) != 32 {
		return Proof{}, errors.New("the DPoP key is malformed")
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, xb...), yb...))
	if err != nil {
		return Proof{}, errors.New("the DPoP key isn't on P-256")
	}
	if len(j.signature) != 64 {
		return Proof{}, errors.New("the DPoP proof's signature is malformed")
	}
	h := sha256.Sum256(j.input)
	r, s := new(big.Int).SetBytes(j.signature[:32]), new(big.Int).SetBytes(j.signature[32:])
	if !ecdsa.Verify(pub, h[:], r, s) {
		return Proof{}, errors.New("the DPoP proof's signature is wrong")
	}
	var p struct {
		Htm string `json:"htm"`
		Htu string `json:"htu"`
		Iat int64  `json:"iat"`
		JTI string `json:"jti"`
	}
	if err := json.Unmarshal(j.payload, &p); err != nil {
		return Proof{}, errors.New("the DPoP proof is malformed")
	}
	if p.Htm != method {
		return Proof{}, errors.New("the DPoP proof is for another method")
	}
	if stripQuery(p.Htu) == "" || stripQuery(p.Htu) != stripQuery(rawURL) {
		return Proof{}, errors.New("the DPoP proof is for another address")
	}
	if d := now.Unix() - p.Iat; d > int64(ClockSkew/time.Second) || d < -int64(ClockSkew/time.Second) {
		return Proof{}, errors.New("the DPoP proof is too old, or a clock is wrong")
	}
	if len(p.JTI) < 8 || len(p.JTI) > 128 {
		return Proof{}, errors.New("the DPoP proof needs a jti")
	}
	jkt := Thumbprint(jwk.X, jwk.Y)
	if !seen.Use("dpop:"+jkt+":"+p.JTI, time.Unix(p.Iat, 0).Add(2*ClockSkew)) {
		return Proof{}, errors.New("that DPoP proof was used already")
	}
	return Proof{JKT: jkt, JTI: p.JTI, Iat: p.Iat}, nil
}

func stripQuery(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.Path
}

// Nonces remembers proof ids until they expire, to refuse a replay.
type Nonces struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// Use records key until until, and says whether it is new.
func (n *Nonces) Use(key string, until time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	if n.seen == nil {
		n.seen = map[string]time.Time{}
	}
	if len(n.seen) > 1024 {
		for k, t := range n.seen {
			if now.After(t) {
				delete(n.seen, k)
			}
		}
	}
	if t, ok := n.seen[key]; ok && now.Before(t) {
		return false
	}
	n.seen[key] = until
	return true
}

// Random is a random base64url string of n bytes.
func Random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b64.EncodeToString(b)
}

// Challenge is PKCE's S256 code_challenge of verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return b64.EncodeToString(sum[:])
}
