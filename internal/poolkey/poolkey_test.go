package poolkey

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// shake runs a handshake between the two, and answers each side's error. The
// client learns that the runner refused it on its first read.
func shake(t *testing.T, client, server *tls.Config) (cerr, serr error) {
	t.Helper()
	// Real sockets: on a net.Pipe, two ends refusing each other both block
	// writing why.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	a, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close(); _ = b.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		s := tls.Server(b, server)
		err := s.HandshakeContext(ctx)
		if err == nil {
			_, err = s.Write([]byte("ok"))
		}
		done <- err
	}()
	c := tls.Client(a, client)
	if cerr = c.HandshakeContext(ctx); cerr == nil {
		_, cerr = c.Read(make([]byte, 2))
	}
	_ = a.Close()
	return cerr, <-done
}

func TestHandshake(t *testing.T) {
	pool, other := must[*RunnerKey](t)(New()), must[*RunnerKey](t)(New())
	runner := must[*Identity](t)(pool.Identity(0))
	evil := must[*Identity](t)(other.Identity(0))
	ana := must[*ConnectKey](t)(pool.ConnectKey("ana"))
	mallory := must[*ConnectKey](t)(other.ConnectKey("mallory"))
	const p = "plc_Ab-12"

	if cerr, serr := shake(t, ana.Client(p, "x"), runner.Server(p, "x")); cerr != nil || serr != nil {
		t.Fatalf("a daemon and a runner of the pool: %v, %v", cerr, serr)
	}
	// A connect key used as a runner's identity, and the other way round.
	asRunner := &Identity{ana.issued}
	asDaemon := &ConnectKey{runner.issued}
	plain := ana.Client(p, "x")
	plain.Certificates = nil
	old := ana.Client(p, "x")
	old.MinVersion, old.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	later := ana.Client(p, "x")
	later.Time = func() time.Time { return time.Now().Add(IdentityFor + 2*skew) }
	for name, c := range map[string]struct{ client, server *tls.Config }{
		"a runner of another pool":           {ana.Client(p, "x"), evil.Server(p, "x")},
		"a daemon of another pool":           {mallory.Client(p, "x"), runner.Server(p, "x")},
		"a daemon with no key":               {plain, runner.Server(p, "x")},
		"another placement's runner":         {ana.Client(p, "x"), runner.Server("plc_other", "x")},
		"another computer posing as runner":  {ana.Client(p, "x"), asRunner.Server(p, "x")},
		"a runner posing as computer":        {asDaemon.Client(p, "x"), runner.Server(p, "x")},
		"a protocol the runner doesn't know": {ana.Client(p, "y"), runner.Server(p, "x")},
		"TLS 1.2":                            {old, runner.Server(p, "x")},
		"an identity past its time":          {later, runner.Server(p, "x")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if cerr, serr := shake(t, c.client, c.server); cerr == nil || serr == nil {
				t.Errorf("the daemon got %v and the runner %v; want both to refuse", cerr, serr)
			}
		})
	}
}

func TestKeysReadBack(t *testing.T) {
	k := must[*RunnerKey](t)(New())
	k2 := must[*RunnerKey](t)(ParseRunnerKey(k.String() + "\n"))
	id := must[*Identity](t)(ParseIdentity(must[*Identity](t)(k2.Identity(time.Hour)).String()))
	fromKey := must[*Identity](t)(ParseIdentity(k.String()))
	c := must[*ConnectKey](t)(ParseConnectKey(must[*ConnectKey](t)(k.ConnectKey("ana-laptop")).String()))
	for _, f := range []string{k2.Fingerprint(), id.Fingerprint(), fromKey.Fingerprint(), c.Fingerprint()} {
		if f != k.Fingerprint() {
			t.Errorf("fingerprint %s, want %s", f, k.Fingerprint())
		}
	}
	if c.Label() != "ana-laptop" {
		t.Errorf("label = %q", c.Label())
	}
	// Made from the key read back, it still belongs with the pool.
	if cerr, serr := shake(t, c.Client("p", "x"), id.Server("p", "x")); cerr != nil || serr != nil {
		t.Errorf("keys read back: %v, %v", cerr, serr)
	}
	if n := len(c.String()); n > 1000 {
		t.Errorf("a connect key is %d characters: too long to paste", n)
	}

	cs, ks := c.String(), k.String()
	for name, s := range map[string]string{
		"empty": "", "cut short": cs[:len(cs)-20], "cut in half": cs[:len(cs)/2], "one changed": cs[:80] + "AAAA" + cs[84:], "a pool token": "abx_k_abc", "an identity": id.String(),
	} {
		if _, err := ParseConnectKey(s); err == nil {
			t.Errorf("connect key, %s: taken", name)
		}
	}
	if _, err := ParseConnectKey(ks); err == nil || !strings.Contains(err.Error(), "machines only") {
		t.Errorf("the runner key as a connect key = %v; want it to say what it is", err)
	}
	if _, err := ParseRunnerKey(ks[:20] + "AAAA" + ks[24:]); err == nil {
		t.Error("a runner key with a mistake was taken for another pool's")
	}
	if _, err := ParseIdentity(cs); err == nil {
		t.Error("a connect key was taken for an identity")
	}
}

func TestSessionSeal(t *testing.T) {
	secret := must[[]byte](t)(NewSecret())
	key := must[[]byte](t)(SessionKey(secret, "https://github.com/o/r.git", "agentbox/a"))
	again := must[[]byte](t)(SessionKey(secret, "https://github.com/o/r.git", "agentbox/a"))
	other := must[[]byte](t)(SessionKey(secret, "https://github.com/o/r.git", "agentbox/b"))
	if !bytes.Equal(key, again) || bytes.Equal(key, other) {
		t.Fatal("an agent's key must be the same for its next runner, and no other agent's")
	}
	data := []byte("the conversation")
	sealed := must[[]byte](t)(SealSession(key, "s1", data))
	if bytes.Contains(sealed, data) {
		t.Fatal("sealed in the clear")
	}
	if got, err := OpenSession(key, "s1", sealed); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("opened %q, %v", got, err)
	}
	changed := bytes.Clone(sealed)
	changed[len(changed)-1] ^= 1
	for name, f := range map[string]func() ([]byte, error){
		"another agent's": func() ([]byte, error) { return OpenSession(other, "s1", sealed) },
		"another session": func() ([]byte, error) { return OpenSession(key, "s2", sealed) },
		"changed":         func() ([]byte, error) { return OpenSession(key, "s1", changed) },
		"in the clear":    func() ([]byte, error) { return OpenSession(key, "s1", data) },
	} {
		if _, err := f(); !errors.Is(err, ErrSealed) {
			t.Errorf("%s: %v, want ErrSealed", name, err)
		}
	}
}
