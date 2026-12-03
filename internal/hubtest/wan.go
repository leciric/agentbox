package hubtest

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"
)

// WAN is a TCP proxy to target that delays every chunk by oneWay in each
// direction, keeping their order: a daemon a WAN away from its hub, for
// measuring what round trips cost. It answers the proxy's http:// address.
func WAN(t *testing.T, target string, oneWay time.Duration) string {
	t.Helper()
	return WANLink(t, target, oneWay, 0)
}

// WANLink is WAN on a link of bytesPerSec each way (unlimited when zero):
// what a frame of a desktop costs is its size as well as the round trip.
func WANLink(t *testing.T, target string, oneWay time.Duration, bytesPerSec int) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	type chunk struct {
		at time.Time
		b  []byte
	}
	delay := func(dst, src net.Conn) {
		q := make(chan chunk, 4096)
		go func() {
			defer close(q)
			var free time.Time // when the link has sent what it had
			for {
				b := make([]byte, 64<<10)
				n, err := src.Read(b)
				if n > 0 {
					sent := time.Now()
					if bytesPerSec > 0 {
						if free.After(sent) {
							sent = free
						}
						sent = sent.Add(time.Duration(n) * time.Second / time.Duration(bytesPerSec))
						free = sent
					}
					q <- chunk{sent.Add(oneWay), b[:n]}
				}
				if err != nil {
					return
				}
			}
		}()
		for c := range q {
			time.Sleep(time.Until(c.at))
			if _, err := dst.Write(c.b); err != nil {
				break
			}
		}
		_ = dst.Close()
		_ = src.Close()
	}
	go func() {
		for {
			a, err := l.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp", target)
			if err != nil {
				_ = a.Close()
				continue
			}
			go delay(a, b)
			go delay(b, a)
		}
	}()
	return "http://" + l.Addr().String()
}

// TLSFront is an HTTPS reverse proxy in front of the hub at base, as a
// cluster's gateway is: put WAN in front of it for a daemon's every new
// connection to pay a TLS handshake too. It answers the proxy's address, and
// a client that trusts it.
func TLSFront(t *testing.T, base string) (addr string, client *http.Client) {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(u))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String(), srv.Client()
}
