package poolkey

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"

	"agentbox/hubapi"
)

// An agent's AI tool sessions are kept on the hub sealed (hubapi.
// PoolRunnerSession), with a key of that agent's own: the computer derives it
// from a secret it made and never sends anywhere, and gives it to the agent's
// runners inside their setup. The secret isn't made from the connect key,
// which whoever made it has seen.

// SecretSize is the size of a computer's session secret, and of the key of one
// agent's sessions made from it.
const SecretSize = 32

// NewSecret makes a computer's session secret for one pool.
func NewSecret() ([]byte, error) {
	b := make([]byte, SecretSize)
	_, err := rand.Read(b)
	return b, err
}

// SessionKey is the key of the sessions of the agent on branch of repo.
func SessionKey(secret []byte, repo, branch string) ([]byte, error) {
	if len(secret) != SecretSize {
		return nil, errors.New("the pool's session secret is the wrong size")
	}
	return hkdf.Key(sha256.New, secret, nil, "agentbox pool session\x00"+repo+"\x00"+branch, SecretSize)
}

// ErrSealed is a session that doesn't open: sealed with another key, for
// another session, changed since, or never sealed.
var ErrSealed = errors.New("it wasn't sealed with this agent's key")

func sessionCipher(key []byte) (cipher.AEAD, error) {
	if len(key) != SecretSize {
		return nil, errors.New("the agent's session key is the wrong size")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// SealSession encrypts session id (AES-256-GCM), bound to its ID so that the
// hub can't answer one session with another.
func SealSession(key []byte, id string, data []byte) ([]byte, error) {
	c, err := sessionCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(hubapi.PoolSessionSealed)+len(data)+c.Overhead())
	return c.Seal(append(out, hubapi.PoolSessionSealed...), nil, data, []byte(hubapi.PoolSessionSealed+id)), nil
}

// OpenSession is what SealSession encrypted, or ErrSealed.
func OpenSession(key []byte, id string, sealed []byte) ([]byte, error) {
	c, err := sessionCipher(key)
	if err != nil {
		return nil, err
	}
	rest, ok := bytes.CutPrefix(sealed, []byte(hubapi.PoolSessionSealed))
	if !ok {
		return nil, ErrSealed
	}
	data, err := c.Open(nil, nil, rest, []byte(hubapi.PoolSessionSealed+id))
	if err != nil {
		return nil, ErrSealed
	}
	return data, nil
}
