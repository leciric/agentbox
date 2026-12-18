// Package secretproxy adds an agent's secrets to its HTTPS requests from
// outside its machine, so that an API key it uses never sits in it.
//
// The daemon gives each agent's machine an Incus proxy device that listens on
// Addr:443 inside the machine and connects to a unix socket of the daemon's
// own, one per agent (as the in-agent API does: the socket a connection
// arrives on is who is calling, and no address inside the machine can be
// forged into another agent's). The machine's /etc/hosts sends every host a
// secret is mapped to there, and its trust store has the CA here. The proxy
// ends TLS with a certificate for that host, sets the mapped header on each
// request, and sends it on to the real host, which the daemon looks up and
// verifies as any client would.
//
// A host no secret of the agent is mapped to never gets a certificate: the
// handshake fails, rather than the proxy relaying traffic nobody asked it to.
package secretproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"
)

// Addr is where, inside an agent's machine, the proxy is listened for: a
// loopback address of its own, so nothing the agent runs on 127.0.0.1:443
// is in the way, and nothing leaves the machine to reach it.
const Addr = "127.10.0.1"

// Rule is one secret mapped to a host: requests to Host get Header set to
// Value, which is the secret with its prefix.
type Rule struct {
	Host   string
	Header string
	Value  string
}

// Rules is what one agent's secrets map, read again for every handshake and
// request, so a secret changed or removed takes effect at once.
type Rules func(ctx context.Context) ([]Rule, error)

// Proxy serves agents' connections.
type Proxy struct {
	CA *CA
	// Transport sends requests on to the real hosts; nil is a clone of
	// http.DefaultTransport.
	Transport http.RoundTripper
	// Logf reports what failed, never a value.
	Logf func(format string, args ...any)
}

func (p *Proxy) logf(format string, args ...any) {
	if p.Logf != nil {
		p.Logf(format, args...)
	}
}

func find(rules []Rule, host string) (Rule, bool) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, r := range rules {
		if r.Host == host {
			return r, true
		}
	}
	return Rule{}, false
}

// Serve answers one agent's connections on ln until it is closed. who names
// the agent in log lines.
func (p *Proxy) Serve(ln net.Listener, who string, rules Rules) error {
	transport := p.Transport
	if transport == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.ForceAttemptHTTP2 = true
		transport = t
	}
	tlsConf := &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"h2", "http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			list, err := rules(hello.Context())
			if err != nil {
				return nil, err
			}
			if _, ok := find(list, hello.ServerName); !ok {
				return nil, fmt.Errorf("no secret of %s is mapped to %q", who, hello.ServerName)
			}
			return p.CA.Leaf(strings.ToLower(strings.TrimSuffix(hello.ServerName, ".")))
		},
	}
	rp := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1, // server-sent events and streamed completions as they come
		Rewrite: func(pr *httputil.ProxyRequest) {
			rule := pr.In.Context().Value(ruleKey{}).(Rule)
			pr.Out.URL.Scheme = "https"
			pr.Out.URL.Host = rule.Host
			// The host the agent shook hands for, whatever its Host header
			// says: the secret goes to the host it is mapped to and no other.
			pr.Out.Host = rule.Host
			pr.Out.Header.Set(rule.Header, rule.Value)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			p.logf("secret proxy for %s: %s: %v", who, r.Host, err)
			http.Error(w, "AgentBox secret proxy: "+err.Error(), http.StatusBadGateway)
		},
	}
	srv := &http.Server{
		TLSConfig:         tlsConf,
		ReadHeaderTimeout: 30 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0), // failed handshakes are the agent's to see
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			list, err := rules(r.Context())
			if err != nil {
				http.Error(w, "AgentBox secret proxy: "+err.Error(), http.StatusBadGateway)
				return
			}
			rule, ok := find(list, r.TLS.ServerName)
			if !ok {
				// Mapped at the handshake, removed since.
				http.Error(w, fmt.Sprintf("AgentBox secret proxy: no secret is mapped to %s any more", r.TLS.ServerName), http.StatusBadGateway)
				return
			}
			rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ruleKey{}, rule)))
		}),
	}
	err := srv.ServeTLS(ln, "", "")
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

type ruleKey struct{}
