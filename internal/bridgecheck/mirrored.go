// A machine where nothing can listen on the bridge's address.
//
// WSL's mirrored networking intercepts bind() and, for an address that isn't
// loopback, returns success without binding: getsockname() then says
// 0.0.0.0:0 and nothing arrives. Incus starts dnsmasq with --bind-interfaces
// and --listen-address=<gateway>, so its DNS socket never exists, and nothing
// logs an error; DHCP still works, bound to the device. Windows' port space is
// shared in that mode too, so whatever holds port 53 on Windows (a DNS proxy
// such as Acrylic) would keep dnsmasq off it anyway. No upstream setting
// helps: containers must be given DNS servers to ask themselves, through DHCP
// option 6 (Incus's dns.nameservers). They then lose the gateway's .incus
// names for each other, which AgentBox doesn't use.

package bridgecheck

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
)

// Nameservers is the bridge key whose servers Incus's dnsmasq hands containers
// by DHCP (option 6) instead of the gateway.
const Nameservers = "dns.nameservers"

// bindIgnored reports whether binding a UDP socket to ip succeeds without
// binding to it, as mirrored WSL does. An address this machine doesn't have
// fails to bind, which is not that.
func bindIgnored(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	c, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(a, 0)))
	if err != nil {
		return false
	}
	defer func() { _ = c.Close() }()
	// Go fills LocalAddr from getsockname() once bound.
	got, ok := c.LocalAddr().(*net.UDPAddr)
	return ok && (got.IP.IsUnspecified() || got.Port == 0)
}

// isLocal reports whether addr is one of this machine's own: a resolver here
// (WSL's DNS tunnel on lo, a cache) that containers can't count on reaching.
func isLocal(addr string) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.String() == addr {
			return true
		}
	}
	return false
}

// dnsCandidates are the servers containers on a bridge that can't serve DNS
// could be given, in order of preference: Windows' own (WindowsDNS), which keep
// a company's or a VPN's DNS; systemd-resolved's upstreams and the servers
// /etc/resolv.conf names, short of loopback; the public ones last, which some
// networks block. WSL's tunnel is never one: mirrored mode is what makes a
// bridge like this, and there containers can't reach it.
func dnsCandidates(ctx context.Context, env Env) []string {
	var out []string
	add := func(servers []string) {
		for _, s := range servers {
			if a, err := netip.ParseAddr(s); err == nil && usable(a) && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	if env.WindowsDNS != nil {
		add(env.WindowsDNS(ctx))
	}
	add(nameservers(env))
	add(nameserversIn(env, ResolvConf))
	add(Public)
	return out
}

// chooseServers picks, from the candidates that answered from the bridge,
// systemd-resolved's when any did, else the public ones; what says which.
func chooseServers(env Env, answering []string) (servers []string, what string) {
	var own, public []string
	for _, s := range answering {
		if !slices.Contains(Public, s) {
			own = append(own, s)
		} else {
			public = append(public, s)
		}
	}
	if len(own) > 0 {
		return own, "this machine's own (Windows' or systemd-resolved's)"
	}
	return public, "public ones, as none of this machine's own answers from the bridge"
}

// answeringHere are the candidates that answer from this machine, short of
// its own addresses: what the bridge's namespace would find, when it can't be
// made.
func answeringHere(ctx context.Context, env Env, candidates []string) []string {
	var out []string
	for _, s := range candidates {
		if !env.Local(s) && env.Answers(ctx, s) {
			out = append(out, s)
		}
	}
	return out
}

// A bridge whose dnsmasq serves DHCP only.
//
// On some WSL machines in mirrored mode binding the bridge's address doesn't
// succeed silently but fails with EINVAL, and Incus's dnsmasq then won't start
// at all ("failed to create listening socket for 10.60.147.1: Invalid
// argument"), so `incus network create` fails and there is no bridge to give
// dns.nameservers to. dns.mode=none alone doesn't keep dnsmasq off port 53;
// port=0 in raw.dnsmasq does, and dnsmasq then serves DHCP alone, with the DNS
// servers containers are to ask given as DHCP option 6 beside it. Such a
// bridge is made that way from the start (internal/hostincus), and Check
// keeps its servers to ones that answer from the bridge, in raw.dnsmasq.

// ResolvConf is this machine's resolver configuration.
const ResolvConf = "/etc/resolv.conf"

// dhcpOnlyLine is the line of a raw.dnsmasq that keeps dnsmasq off port 53.
const dhcpOnlyLine = "port=0"

// DHCPOnlyRaw is the raw.dnsmasq of a bridge whose dnsmasq serves DHCP only,
// handing containers servers as their DNS.
func DHCPOnlyRaw(servers []string) string {
	return Marker + " DHCP only, as dnsmasq can't listen on the gateway here (WSL's mirrored networking): containers ask these DNS servers directly\n" +
		dhcpOnlyLine + "\ndhcp-option=6," + strings.Join(servers, ",")
}

// IsDHCPOnly reports whether raw is AgentBox's DHCP-only raw.dnsmasq.
func IsDHCPOnly(raw string) bool {
	return strings.HasPrefix(raw, Marker) && slices.Contains(strings.Split(raw, "\n"), dhcpOnlyLine)
}

// dhcpOnlyServers are the servers a DHCP-only raw.dnsmasq hands out, comma-separated.
func dhcpOnlyServers(raw string) string {
	for line := range strings.SplitSeq(raw, "\n") {
		if s, ok := strings.CutPrefix(line, "dhcp-option=6,"); ok {
			return s
		}
	}
	return ""
}

// ProvisionalServers are the DNS servers a DHCP-only bridge is made with,
// before Check has asked any of them from it: every candidate, in order of
// preference, which a client tries in turn. windowsDNS may be nil.
func ProvisionalServers(ctx context.Context, readFile func(string) ([]byte, error), windowsDNS func(context.Context) []string) []string {
	return dnsCandidates(ctx, Env{ReadFile: readFile, WindowsDNS: windowsDNS})
}
