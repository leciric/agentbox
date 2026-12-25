package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"

	"agentbox/internal/secretproxy"
)

// The secret proxy (internal/secretproxy): one socket per agent, beside its
// in-agent API socket and served from the same moments, which the agent's
// machine reaches through its agentbox-secrets device. Which agent is calling
// is the socket, never anything the machine says.

// startSecretProxy loads (or makes) the proxy's CA. Without one there is no
// proxy: mapped secrets then reach no agent, and the daemon says why.
func (s *Server) startSecretProxy() {
	ca, err := secretproxy.LoadCA(s.cfg.Paths.SecretProxyCA(), s.cfg.Paths.SecretProxyCAKey())
	if err != nil {
		s.logf("secret proxy: no CA, so secrets mapped to a host reach no agent: %v", err)
		return
	}
	s.secretProxy = &secretproxy.Proxy{CA: ca, Logf: s.logf}
}

// secretProxySocket is the Manager's SecretProxySocket, nil without a proxy.
func (s *Server) secretProxySocket() func(string) string {
	if s.secretProxy == nil {
		return nil
	}
	return s.secretProxySocketPath
}

func (s *Server) secretProxyCA() []byte {
	if s.secretProxy == nil {
		return nil
	}
	return s.secretProxy.CA.PEM()
}

// secretProxySocketPath is short for the same reason agentSocketPath is.
func (s *Server) secretProxySocketPath(instance string) string {
	sum := sha256.Sum256([]byte(instance))
	return filepath.Join(s.cfg.Paths.AgentSockets(), hex.EncodeToString(sum[:6])+".secrets.sock")
}

// serveSecretProxyLocked listens for one agent; s.mu is held.
func (s *Server) serveSecretProxyLocked(instance string) error {
	if s.secretProxy == nil {
		return nil
	}
	if _, ok := s.secretProxies[instance]; ok {
		return nil
	}
	path := s.secretProxySocketPath(instance)
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil { // Incus' proxy runs as root
		_ = ln.Close()
		return err
	}
	s.secretProxies[instance] = ln
	who := instance
	if a, err := s.store.AgentByInstance(context.Background(), instance); err == nil {
		who = a.Ref()
	}
	go func() { _ = s.secretProxy.Serve(ln, who, s.secretProxyRules(instance)) }()
	return nil
}

func (s *Server) stopSecretProxy(instance string) {
	s.mu.Lock()
	ln := s.secretProxies[instance]
	delete(s.secretProxies, instance)
	s.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	_ = os.Remove(s.secretProxySocketPath(instance))
}

// secretProxyRules is what one agent's secrets map, read from the store on
// every handshake and request: a change in Settings applies to the next one.
func (s *Server) secretProxyRules(instance string) secretproxy.Rules {
	return func(ctx context.Context) ([]secretproxy.Rule, error) {
		a, err := s.store.AgentByInstance(ctx, instance)
		if err != nil {
			return nil, err
		}
		if a.Untrusted != nil {
			return nil, nil
		}
		values, err := s.secrets().ForAgent(ctx, a.Project, a.Name)
		if err != nil {
			return nil, err
		}
		var rules []secretproxy.Rule
		for _, v := range values {
			if d := v.Delivery; d.Host != "" {
				rules = append(rules, secretproxy.Rule{Host: d.Host, Header: d.Header, Value: d.Prefix + v.Value})
			}
		}
		return rules, nil
	}
}
