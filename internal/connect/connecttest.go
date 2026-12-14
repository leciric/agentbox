package connect

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"time"
)

// TestDevice is a device's DPoP key, for tests on both sides of Connect.
type TestDevice struct {
	Key *ecdsa.PrivateKey
	X   string
	Y   string
}

// NewTestDevice makes a device key.
func NewTestDevice() *TestDevice {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	raw, err := k.PublicKey.Bytes()
	if err != nil {
		panic(err)
	}
	return &TestDevice{Key: k, X: b64.EncodeToString(raw[1:33]), Y: b64.EncodeToString(raw[33:])}
}

// JKT is the key's thumbprint.
func (d *TestDevice) JKT() string { return Thumbprint(d.X, d.Y) }

// Proof is a DPoP proof for a request, made at iat.
func (d *TestDevice) Proof(method, url string, iat time.Time) string {
	h, _ := json.Marshal(map[string]any{"typ": TypDPoP, "alg": "ES256", "jwk": map[string]string{"kty": "EC", "crv": "P-256", "x": d.X, "y": d.Y}})
	p, _ := json.Marshal(map[string]any{"htm": method, "htu": url, "iat": iat.Unix(), "jti": Random(12)})
	input := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, d.Key, sum[:])
	if err != nil {
		panic(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + b64.EncodeToString(sig)
}

// TestRelay is the service's relay request, signed with key, for tests.
func TestRelay(key ed25519.PrivateKey, l Link, op string, d *Device, now time.Time) (string, RelayRequest) {
	r := RelayRequest{Iss: l.Service, Aud: l.Machine, Sub: l.Account, Op: op, JTI: Random(12), Iat: now.Unix(), Exp: now.Add(time.Minute).Unix(), Device: d}
	s, err := Sign(key, TypRelay, r)
	if err != nil {
		panic(err)
	}
	return s, r
}
