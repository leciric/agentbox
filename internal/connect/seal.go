package connect

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"slices"

	"agentbox/hubapi/connectproto"
)

// Sealing to a computer's client key: what one of the account's computers
// sends another that only that computer may read, such as a synced project's
// secrets (internal/daemon/projectsync.go). The path between them runs
// through Cloudflare's tunnel, which ends TLS, so TLS alone isn't end to end.
//
// The receiver names its P-256 client key (ClientPublic) and the sender
// checks it against the thumbprint the service bound the receiver's session
// to, so nobody on the way can put a key of their own there. The sender then
// makes a fresh key, agrees a secret with the receiver's (ECDH), derives an
// AES-256-GCM key from it with HKDF-SHA256 over both public keys, and sends
// its public key, the nonce and the ciphertext. Nothing is reused between
// two seals.

const sealInfo = "agentbox connect seal v1"

// ClientPublic is k's public key as a JWK's x and y, which Thumbprint takes.
func ClientPublic(k *ecdsa.PrivateKey) (x, y string) { return connectproto.ClientJWK(k) }

func sealKey(shared, eph, to []byte) ([]byte, error) {
	return hkdf.Key(sha256.New, shared, slices.Concat(eph, to), sealInfo, 32)
}

// SealTo encrypts plaintext for the holder of the P-256 key x, y.
func SealTo(x, y string, plaintext []byte) (string, error) {
	bx, err := b64.DecodeString(x)
	if err != nil {
		return "", err
	}
	by, err := b64.DecodeString(y)
	if err != nil {
		return "", err
	}
	if len(bx) != 32 || len(by) != 32 {
		return "", errors.New("not a P-256 key")
	}
	to := slices.Concat([]byte{4}, bx, by)
	pub, err := ecdh.P256().NewPublicKey(to)
	if err != nil {
		return "", err
	}
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	shared, err := eph.ECDH(pub)
	if err != nil {
		return "", err
	}
	ephPub := eph.PublicKey().Bytes()
	key, err := sealKey(shared, ephPub, to)
	if err != nil {
		return "", err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return b64.EncodeToString(gcm.Seal(slices.Concat(ephPub, nonce), nonce, plaintext, ephPub)), nil
}

// Open reads what SealTo sealed to k.
func Open(k *ecdsa.PrivateKey, sealed string) ([]byte, error) {
	b, err := b64.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	const pubLen = 65
	if len(b) < pubLen+12+16 {
		return nil, errors.New("sealed data too short")
	}
	ephPub, nonce, ct := b[:pubLen], b[pubLen:pubLen+12], b[pubLen+12:]
	priv, err := k.ECDH()
	if err != nil {
		return nil, err
	}
	pub, err := ecdh.P256().NewPublicKey(ephPub)
	if err != nil {
		return nil, err
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, err
	}
	key, err := sealKey(shared, ephPub, priv.PublicKey().Bytes())
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ct, ephPub)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	c, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(c)
}
