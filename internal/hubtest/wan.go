package hubtest

import (
	"net"
	"testing"
	"time"
)

// WAN is a TCP proxy to target that delays every chunk by oneWay in each
// direction, keeping their order: a daemon a WAN away from its hub, for
// measuring what round trips cost. It answers the proxy's http:// address.
func WAN(t *testing.T, target string, oneWay time.Duration) string {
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
			for {
				b := make([]byte, 64<<10)
				n, err := src.Read(b)
				if n > 0 {
					q <- chunk{time.Now().Add(oneWay), b[:n]}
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
