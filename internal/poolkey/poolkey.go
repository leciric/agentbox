// Package poolkey is the keys that encrypt what goes between a daemon and the
// runners of a hub's pool, end to end: the hub, and any proxy on the way that
// ends TLS, passes on bytes it can neither read nor change.
//
// Whoever sets up a pool's machines makes one runner key (New). It is the
// private key of a small certificate authority of the pool's own, and from it
// come, offline:
//
//   - each runner's identity (RunnerKey.Identity): a certificate good for
//     being a runner of the pool, and nothing else;
//   - each computer's connect key (RunnerKey.ConnectKey): a certificate good
//     for being a computer that uses the pool, and nothing else, with the
//     authority's own, which is what the computer pins.
//
// A daemon and a runner then speak TLS 1.3 with each other, both showing a
// certificate, and each takes only one the pool's authority signed: the
// standard library's TLS and X.509 checks, with the pool's authority as the
// only root. Neither key ever goes to the hub, which is told of neither. A hub
// that puts itself in the middle has no certificate to show either end.
//
// Every connection also names the placement it is for (ServerName), which is
// signed over with the rest of the handshake: a hub that connects a daemon to
// another of the pool's runners than the one it asked for is refused too.
package poolkey

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	// RunnerPrefix marks a pool's runner key: secret, for its machines only.
	RunnerPrefix = "abx_rk_"
	// IdentityPrefix marks one runner's identity, made from the runner key,
	// which is all a runner needs: the key itself needn't be where agents
	// run.
	IdentityPrefix = "abx_ri_"
	// ConnectPrefix marks a connect key, for one computer that uses the pool.
	ConnectPrefix = "abx_ck_"
)

// IdentityFor is how long a runner's identity is good for unless asked
// otherwise: longer than any runner lives.
const IdentityFor = 90 * 24 * time.Hour

// skew is how far behind the clock of whoever checks an identity may be.
const skew = 24 * time.Hour

// The authority's certificate and the connect keys don't expire: a pool is
// rekeyed by making a new runner key.
var (
	caFrom  = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	caUntil = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
)

// RunnerKey is a pool's runner key.
type RunnerKey struct {
	key ed25519.PrivateKey
	ca  *x509.Certificate
}

// New makes a pool's runner key.
func New() (*RunnerKey, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	return fromSeed(seed)
}

func fromSeed(seed []byte) (*RunnerKey, error) {
	key := ed25519.NewKeyFromSeed(seed)
	t := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "AgentBox pool"},
		NotBefore: caFrom, NotAfter: caUntil,
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, key.Public(), key)
	if err != nil {
		return nil, err
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &RunnerKey{key: key, ca: ca}, nil
}

// String is the key as its Secret holds it. It ends with a checksum, so one
// cut short is refused rather than taken for another pool's.
func (k *RunnerKey) String() string {
	seed := k.key.Seed()
	sum := sha256.Sum256(seed)
	return RunnerPrefix + base64.RawURLEncoding.EncodeToString(append(seed, sum[:4]...))
}

// Fingerprint names the pool's authority: the same for its runner key, every
// identity and every connect key made from it, and no secret.
func (k *RunnerKey) Fingerprint() string { return fingerprint(k.ca) }

func fingerprint(ca *x509.Certificate) string {
	sum := sha256.Sum256(ca.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:8])
}

// ParseRunnerKey reads a runner key (String).
func ParseRunnerKey(s string) (*RunnerKey, error) {
	b, err := decode(s, RunnerPrefix)
	if err != nil {
		return nil, fmt.Errorf("that isn't a pool's runner key (%s…): %w", RunnerPrefix, err)
	}
	if len(b) != ed25519.SeedSize+4 {
		return nil, fmt.Errorf("that isn't a whole runner key (%s…)", RunnerPrefix)
	}
	seed := b[:ed25519.SeedSize]
	if sum := sha256.Sum256(seed); string(sum[:4]) != string(b[ed25519.SeedSize:]) {
		return nil, fmt.Errorf("that runner key (%s…) has a mistake in it: copy it again", RunnerPrefix)
	}
	return fromSeed(seed)
}

func decode(s, prefix string) ([]byte, error) {
	s = strings.TrimSpace(s)
	rest, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return nil, errors.New("it starts with something else")
	}
	return base64.RawURLEncoding.DecodeString(rest)
}

// issued is a certificate the authority signed, its key, and the authority's
// own certificate: what an identity and a connect key both are.
type issued struct {
	cert *x509.Certificate
	key  ed25519.PrivateKey
	ca   *x509.Certificate
}

func (k *RunnerKey) issue(t *x509.Certificate) (issued, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return issued{}, err
	}
	// CreateCertificate picks a random serial number.
	t.KeyUsage, t.BasicConstraintsValid = x509.KeyUsageDigitalSignature, true
	der, err := x509.CreateCertificate(rand.Reader, t, k.ca, pub, k.key)
	if err != nil {
		return issued{}, err
	}
	cert, err := x509.ParseCertificate(der)
	return issued{cert: cert, key: key, ca: k.ca}, err
}

func (i issued) encode(prefix string) string {
	b := append([]byte{}, i.key.Seed()...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(i.cert.Raw)))
	b = append(append(b, i.cert.Raw...), i.ca.Raw...)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

var errCut = errors.New("it is cut short, or has a mistake in it: copy it again, whole")

func parseIssued(s, prefix string, usage x509.ExtKeyUsage) (issued, error) {
	b, err := decode(s, prefix)
	if err != nil {
		return issued{}, err
	}
	const head = ed25519.SeedSize + 2
	if len(b) < head {
		return issued{}, errCut
	}
	n := int(binary.BigEndian.Uint16(b[ed25519.SeedSize:head]))
	if len(b) < head+n {
		return issued{}, errCut
	}
	out := issued{key: ed25519.NewKeyFromSeed(b[:ed25519.SeedSize])}
	if out.cert, err = x509.ParseCertificate(b[head : head+n]); err != nil {
		return issued{}, errCut
	}
	if out.ca, err = x509.ParseCertificate(b[head+n:]); err != nil {
		return issued{}, errCut
	}
	pub, ok := out.cert.PublicKey.(ed25519.PublicKey)
	if !ok || !pub.Equal(out.key.Public()) || out.ca.CheckSignatureFrom(out.ca) != nil {
		return issued{}, errCut
	}
	// The time isn't checked here: an identity past its own says so when
	// it is used.
	if _, err := out.cert.Verify(x509.VerifyOptions{Roots: roots(out.ca), KeyUsages: []x509.ExtKeyUsage{usage}, CurrentTime: out.cert.NotBefore}); err != nil {
		return issued{}, errCut
	}
	return out, nil
}

func roots(ca *x509.Certificate) *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(ca)
	return p
}

func (i issued) config() *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{i.cert.Raw}, PrivateKey: i.key, Leaf: i.cert}},
		// Every connection is a whole handshake, both certificates checked.
		SessionTicketsDisabled: true,
	}
}

// Identity is one runner's identity.
type Identity struct{ issued }

// Identity makes a runner's identity, good for this long (IdentityFor when
// zero).
func (k *RunnerKey) Identity(goodFor time.Duration) (*Identity, error) {
	if goodFor <= 0 {
		goodFor = IdentityFor
	}
	now := time.Now()
	i, err := k.issue(&x509.Certificate{
		Subject: pkix.Name{CommonName: "runner"}, DNSNames: []string{"*" + domain},
		NotBefore: now.Add(-skew), NotAfter: now.Add(goodFor + skew),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	if err != nil {
		return nil, err
	}
	return &Identity{i}, nil
}

func (i *Identity) String() string { return i.encode(IdentityPrefix) }

// Fingerprint is the pool's (RunnerKey.Fingerprint).
func (i *Identity) Fingerprint() string { return fingerprint(i.ca) }

// ParseIdentity reads what a runner was given: its identity, or the pool's
// runner key, which it makes an identity from.
func ParseIdentity(s string) (*Identity, error) {
	if s = strings.TrimSpace(s); strings.HasPrefix(s, RunnerPrefix) {
		k, err := ParseRunnerKey(s)
		if err != nil {
			return nil, err
		}
		return k.Identity(0)
	}
	i, err := parseIssued(s, IdentityPrefix, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return nil, fmt.Errorf("that is neither a pool's runner key (%s…) nor an identity made from it (%s…): %w", RunnerPrefix, IdentityPrefix, err)
	}
	return &Identity{i}, nil
}

// Server is the TLS configuration of a runner serving placement: a daemon
// must show a connect key of the same pool, and ask for that placement.
func (i *Identity) Server(placement string, protocols ...string) *tls.Config {
	c := i.config()
	c.ClientAuth, c.ClientCAs, c.NextProtos = tls.RequireAndVerifyClientCert, roots(i.ca), protocols
	want := ServerName(placement)
	c.VerifyConnection = func(cs tls.ConnectionState) error {
		if !strings.EqualFold(cs.ServerName, want) {
			return fmt.Errorf("a connection for %q reached the runner of %q", cs.ServerName, want)
		}
		return nil
	}
	return c
}

// ConnectKey is what a computer uses a pool with.
type ConnectKey struct{ issued }

// ConnectKey makes a connect key, for one computer: label says whose.
func (k *RunnerKey) ConnectKey(label string) (*ConnectKey, error) {
	if label = strings.TrimSpace(label); label == "" {
		label = "computer"
	}
	if len(label) > 60 {
		return nil, errors.New("the label is longer than 60 characters")
	}
	i, err := k.issue(&x509.Certificate{
		Subject: pkix.Name{CommonName: label}, NotBefore: caFrom, NotAfter: caUntil,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		return nil, err
	}
	return &ConnectKey{i}, nil
}

func (c *ConnectKey) String() string { return c.encode(ConnectPrefix) }

// Fingerprint is the pool's (RunnerKey.Fingerprint).
func (c *ConnectKey) Fingerprint() string { return fingerprint(c.ca) }

// Label is whose computer the key is for.
func (c *ConnectKey) Label() string { return c.cert.Subject.CommonName }

// ParseConnectKey reads a connect key (String).
func ParseConnectKey(s string) (*ConnectKey, error) {
	i, err := parseIssued(s, ConnectPrefix, x509.ExtKeyUsageClientAuth)
	if err != nil {
		if strings.HasPrefix(strings.TrimSpace(s), RunnerPrefix) {
			return nil, fmt.Errorf("that is the pool's runner key (%s…), which is for its machines only: make a connect key from it with agentbox pool key connect", RunnerPrefix)
		}
		return nil, fmt.Errorf("that isn't a pool's connect key (%s…): %w", ConnectPrefix, err)
	}
	return &ConnectKey{i}, nil
}

// Client is the TLS configuration of a daemon connecting to placement's
// runner: it takes only a runner whose identity the pinned authority signed.
func (c *ConnectKey) Client(placement, protocol string) *tls.Config {
	cfg := c.config()
	cfg.RootCAs, cfg.ServerName, cfg.NextProtos = roots(c.ca), ServerName(placement), []string{protocol}
	return cfg
}

// domain is what every runner's certificate is for: a name of placements, and
// no host anywhere.
const domain = ".runner.agentbox.internal"

// ServerName is the name a connection to placement's runner asks for.
func ServerName(placement string) string { return placement + domain }
