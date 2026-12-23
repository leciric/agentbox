package agent

import (
	"context"
	"errors"
	"slices"
	"strings"

	"agentbox/internal/agentrt"
	"agentbox/internal/brief"
	"agentbox/internal/secretproxy"
	"agentbox/internal/secrets"
	"agentbox/internal/state"
)

// The secret proxy's side inside an agent's machine (internal/secretproxy):
// a proxy device listening on secretproxy.Addr:443 that reaches the daemon's
// socket for this agent, the hosts its secrets are mapped to pointed there in
// /etc/hosts, and the proxy's CA in the system's trust store. The secrets
// themselves never enter the machine.
//
// Only an agent with a secret mapped to a host has the device: Incus runs a
// process of 12 to 14 MiB for each one of a running machine, used or not.

const secretProxyDevice = "agentbox-secrets"

// secretProxyCAPath is where the CA goes: update-ca-certificates adds every
// .crt here to /etc/ssl/certs.
const secretProxyCAPath = "/usr/local/share/ca-certificates/agentbox-secret-proxy.crt"

// The /etc/hosts block AgentBox owns.
const (
	hostsBegin = "# BEGIN AgentBox secret proxy: hosts whose requests AgentBox adds a secret to"
	hostsEnd   = "# END AgentBox secret proxy"
)

func (m *Manager) secretProxyCAFile() string {
	if m.SecretProxyCA == nil {
		return ""
	}
	return secretProxyCAPath
}

// setSecretProxyDevice gives a machine its proxy device, or takes it away. One
// that reaches another agent's socket, from a machine copied before copies left
// theirs behind, is replaced: with it, this agent would use that one's secrets.
func (m *Manager) setSecretProxyDevice(ctx context.Context, a state.Agent, want bool) error {
	if m.SecretProxySocket == nil {
		return nil
	}
	devices, err := m.devices().Devices(ctx, a.Instance)
	if err != nil {
		return err
	}
	connect := "unix:" + m.SecretProxySocket(a.Instance)
	device, has := devices[secretProxyDevice]
	if has && (!want || device["connect"] != connect) {
		if err := m.devices().RemoveDevice(ctx, a.Instance, secretProxyDevice); err != nil {
			return err
		}
		has = false
	}
	if has || !want {
		return nil
	}
	return m.devices().AddDevice(ctx, a.Instance, secretProxyDevice,
		"proxy",
		"connect="+connect,
		"listen=tcp:"+secretproxy.Addr+":443",
		"bind=instance")
}

// proxiedHosts is the hosts an agent's secrets are mapped to, sorted.
func proxiedHosts(values []secrets.Value) []string {
	var hosts []string
	for _, v := range values {
		if h := v.Delivery.Host; h != "" && !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	slices.Sort(hosts)
	return hosts
}

// hostsBlock is AgentBox's part of /etc/hosts for these hosts.
func hostsBlock(hosts []string) string {
	if len(hosts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(hostsBegin + "\n")
	for _, h := range hosts {
		b.WriteString(secretproxy.Addr + " " + h + "\n")
	}
	b.WriteString(hostsEnd + "\n")
	return b.String()
}

// secretProxyScript replaces AgentBox's block of /etc/hosts with block, in
// place (Docker and Incus may have the file bind-mounted), and installs the
// CA pushed beside its place when it differs from the one there.
func secretProxyScript(block string) string {
	return `set -e
h=/etc/hosts
t=$(mktemp)
awk -v b=` + shellQuote(hostsBegin) + ` -v e=` + shellQuote(hostsEnd) + ` '$0==b{skip=1} !skip{print} $0==e{skip=0}' "$h" >"$t"
printf %s ` + shellQuote(block) + ` >>"$t"
cmp -s "$t" "$h" || cat "$t" >"$h"
rm -f "$t"
n=` + shellQuote(secretProxyCAPath+".new") + `
c=` + shellQuote(secretProxyCAPath) + `
if [ -f "$n" ]; then
  if cmp -s "$n" "$c"; then rm -f "$n"; else mv -f "$n" "$c"; update-ca-certificates >/dev/null 2>&1; fi
fi
`
}

// wireSecretProxy points the hosts an agent's secrets are mapped to at the
// proxy, and makes sure its machine reaches the proxy and trusts it. An agent
// with no such host has no way to the proxy. What fails is logged:
// the agent works without it, and its requests to those hosts fail to sign in
// rather than carry the key.
func (m *Manager) wireSecretProxy(ctx context.Context, a state.Agent, values []secrets.Value) {
	if m.SecretProxyCA == nil || a.IsLead() {
		return
	}
	hosts := proxiedHosts(values)
	setDevice := func() {
		if err := m.setSecretProxyDevice(ctx, a, len(hosts) > 0); err != nil && !errors.Is(err, agentrt.ErrUnsupported) {
			m.logf("%s's way to the secret proxy: %v", a.Ref(), err)
		}
	}
	// There before a host is pointed at it, and gone after the last one isn't.
	if len(hosts) > 0 {
		setDevice()
	} else {
		defer setDevice()
	}
	if err := m.Runtime.WriteFile(ctx, a.Instance, secretProxyCAPath+".new", m.SecretProxyCA, 0, 0, 0o644); err != nil {
		m.logf("the secret proxy's CA for %s: %v", a.Ref(), err)
		return
	}
	if out, err := m.Runtime.Exec(ctx, a.Instance, "sh", "-c", secretProxyScript(hostsBlock(hosts))); err != nil {
		m.logf("pointing %s's mapped hosts at the secret proxy: %v: %s", a.Ref(), err, strings.TrimSpace(out))
	}
}

// BriefSecrets is what an agent's brief says of the secrets it can use.
func BriefSecrets(list []secrets.Secret) []brief.Secret {
	out := make([]brief.Secret, 0, len(list))
	for _, s := range list {
		out = append(out, brief.Secret{Name: s.Name, Host: s.Delivery.Host, Env: s.Delivery.Env})
	}
	return out
}
