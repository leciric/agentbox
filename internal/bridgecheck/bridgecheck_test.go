package bridgecheck

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// good is what a namespace on a bridge that works finds.
var good = Report{DNS: true, Connect4: true, Download4: true, Payload: fullPayload}

func TestDecide(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     Config
		report  func(r *Report)
		changes []Change
		says    string // part of what is said; "" for nothing
	}{
		{name: "everything works"},
		{name: "IPv6 works too", report: func(r *Report) { r.V6, r.Download6 = true, true }},
		{
			name:    "IPv6 doesn't, IPv4 does: IPv6 off",
			cfg:     Config{"ipv6.address": "fd42:1::1/64"},
			report:  func(r *Report) { r.V6 = true },
			changes: []Change{{"ipv6.address", "none"}},
			says:    "turning the bridge's IPv6 off",
		},
		{
			name:   "neither IPv6 nor IPv4 downloads: IPv6 isn't to blame",
			report: func(r *Report) { r.V6, r.Download4, r.Payload = true, false, 0 },
			says:   "can't download over IPv6 either",
		},
		{
			name:    "full-size packets don't get out: bridge.mtu",
			report:  func(r *Report) { r.Download4, r.Payload = false, 1372 },
			changes: []Change{{"bridge.mtu", "1400"}},
			says:    "1400-byte packets at most",
		},
		{
			name:    "an MTU below IPv6's minimum is raised to it",
			report:  func(r *Report) { r.Download4, r.Payload = false, 1000 },
			changes: []Change{{"bridge.mtu", "1280"}},
		},
		{
			name:    "bridge.mtu AgentBox set before is set again",
			cfg:     Config{"bridge.mtu": "1450", Owned: "bridge.mtu"},
			report:  func(r *Report) { r.Download4, r.Payload = false, 1372 },
			changes: []Change{{"bridge.mtu", "1400"}},
		},
		{
			name:   "still stalling at the MTU AgentBox set",
			cfg:    Config{"bridge.mtu": "1400", Owned: "bridge.mtu"},
			report: func(r *Report) { r.Download4, r.Payload = false, 1372 },
			says:   "with bridge.mtu at 1400 already",
		},
		{
			name:   "the user's own bridge.mtu is left alone",
			cfg:    Config{"bridge.mtu": "1450"},
			report: func(r *Report) { r.Download4, r.Payload = false, 1372 },
			says:   "bridge.mtu is your own (1450), so AgentBox left it alone",
		},
		{
			name:   "downloads stall, but full-size pings get out",
			report: func(r *Report) { r.Download4 = false },
			says:   "not the MTU",
		},
		{
			name:   "downloads stall, and pings don't get out at all",
			report: func(r *Report) { r.Download4, r.Payload = false, 0 },
			says:   "not the MTU",
		},
		{
			name:   "no TCP out",
			report: func(r *Report) { r.Connect4, r.Download4 = false, false },
			says:   "can't open IPv4 connections out",
		},
		{
			name:   "no DNS: nothing about the MTU",
			report: func(r *Report) { r.DNS, r.Download4, r.Payload = false, false, 1372 },
			says:   "can't resolve names",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := good
			if tc.report != nil {
				tc.report(&r)
			}
			cfg := tc.cfg
			if cfg == nil {
				cfg = Config{}
			}
			changes, said := Decide(cfg, r)
			if !slices.Equal(changes, tc.changes) {
				t.Errorf("changes = %v, want %v", changes, tc.changes)
			}
			all := strings.Join(said, " ")
			if tc.says == "" && len(tc.changes) == 0 && all != "" {
				t.Errorf("said %q, want nothing", all)
			}
			if !strings.Contains(all, tc.says) {
				t.Errorf("said %q, want it to say %q", all, tc.says)
			}
		})
	}
}

// probes is a fake Env.Probe answering each call with the next report, and
// keeping the specs it was given.
type probes struct {
	reports []Report
	specs   []Spec
	err     error
}

func (p *probes) probe(_ context.Context, spec Spec) (Report, error) {
	p.specs = append(p.specs, spec)
	if p.err != nil {
		return Report{}, p.err
	}
	r := p.reports[0]
	if len(p.reports) > 1 {
		p.reports = p.reports[1:]
	}
	return r, nil
}

// working is a machine whose bridge's DNS answers.
func working(p *probes) (*world, Env) {
	w := wsl()
	w.bridge = func(string) bool { return true }
	w.net.leases = []string{"10.80.39.254", "10.80.39.10"}
	env := w.env()
	env.Probe = p.probe
	return w, env
}

func TestCheckEverythingWorks(t *testing.T) {
	p := &probes{reports: []Report{good}}
	w, env := working(p)
	res, err := Check(context.Background(), env)
	if err != nil || res.Changed || res.Message != "" {
		t.Fatalf("Check = %+v, %v; want nothing done or said", res, err)
	}
	if len(p.specs) != 1 {
		t.Fatalf("probed %d times, want once", len(p.specs))
	}
	want := Spec{Addr4: "10.80.39.253/24", Gateway: "10.80.39.1", MTU: 1500}
	if !reflect.DeepEqual(p.specs[0], want) {
		t.Errorf("spec = %+v, want %+v", p.specs[0], want)
	}
	if len(w.net.config) != 1 {
		t.Errorf("the bridge's configuration changed: %v", w.net.config)
	}
}

func TestCheckFixesTheMTU(t *testing.T) {
	stalls := good
	stalls.Download4, stalls.Payload = false, 1372
	p := &probes{reports: []Report{stalls, good}}
	w, env := working(p)
	res, err := Check(context.Background(), env)
	if err != nil || !res.Changed {
		t.Fatalf("Check = %+v, %v", res, err)
	}
	if w.net.config["bridge.mtu"] != "1400" || w.net.config[Owned] != "bridge.mtu" {
		t.Errorf("the bridge has %v", w.net.config)
	}
	for _, s := range []string{"1400-byte packets", "Set incusbr0's bridge.mtu to 1400 (it was unset); `incus network unset incusbr0 bridge.mtu` puts it back.", "Checked again: containers on incusbr0 now resolve, connect and download."} {
		if !strings.Contains(res.Message, s) {
			t.Errorf("message %q doesn't say %q", res.Message, s)
		}
	}
	if len(p.specs) != 2 || p.specs[1].MTU != 1400 {
		t.Errorf("checked again with %+v, want the new MTU", p.specs)
	}
}

func TestCheckTurnsOffIPv6(t *testing.T) {
	broken := good
	broken.V6 = true
	p := &probes{reports: []Report{broken}}
	w, env := working(p)
	w.net.config["ipv6.address"] = "fd42:1:2:3::1/64"
	res, err := Check(context.Background(), env)
	if err != nil || !res.Changed {
		t.Fatalf("Check = %+v, %v", res, err)
	}
	spec := p.specs[0]
	a6, err := netip.ParsePrefix(spec.Addr6)
	if err != nil || !netip.MustParsePrefix("fd42:1:2:3::/64").Contains(a6.Addr()) || a6.Bits() != 64 || spec.Gateway6 != "fd42:1:2:3::1" {
		t.Errorf("the namespace's IPv6 = %q via %q", spec.Addr6, spec.Gateway6)
	}
	if w.net.config["ipv6.address"] != "none" {
		t.Errorf("ipv6.address = %q", w.net.config["ipv6.address"])
	}
	if !strings.Contains(res.Message, "`incus network set incusbr0 ipv6.address=fd42:1:2:3::1/64` puts it back") {
		t.Errorf("message %q doesn't say how to undo it", res.Message)
	}
	// The same report again, as nothing changed for the fake: said so.
	if !strings.Contains(res.Message, "Checked again, and it still isn't right") {
		t.Errorf("message %q doesn't say the second check failed", res.Message)
	}
}

func TestCheckCantProbe(t *testing.T) {
	p := &probes{err: errors.New("sudo: a password is required")}
	_, env := working(p)
	res, err := Check(context.Background(), env)
	if err != nil || res.Changed || !strings.Contains(res.Message, "Could not check incusbr0 from a network namespace: sudo: a password is required") {
		t.Fatalf("Check = %+v, %v", res, err)
	}
}

func TestCheckNoIPv4(t *testing.T) {
	p := &probes{reports: []Report{good}}
	w, env := working(p)
	w.net.config["ipv4.address"] = "none"
	if res, err := Check(context.Background(), env); err != nil || res.Message != "" || len(p.specs) != 0 {
		t.Fatalf("Check of a bridge with no IPv4 = %+v, %v, probed %d times", res, err, len(p.specs))
	}
}

func TestFreeAddr(t *testing.T) {
	for _, tc := range []struct {
		prefix string
		leases []string
		want   string
	}{
		{"10.80.39.1/24", nil, "10.80.39.254"},
		{"10.80.39.1/24", []string{"10.80.39.254", "10.80.39.253"}, "10.80.39.252"},
		{"10.80.39.254/24", nil, "10.80.39.253"}, // the gateway at the top
		{"10.0.0.1/30", nil, "10.0.0.2"},
		{"10.0.0.1/30", []string{"10.0.0.2"}, ""},
	} {
		got, ok := freeAddr(netip.MustParsePrefix(tc.prefix), tc.leases)
		if s := got.String(); ok && s != tc.want || !ok && tc.want != "" {
			t.Errorf("freeAddr(%s, %v) = %v, %v; want %q", tc.prefix, tc.leases, got, ok, tc.want)
		}
	}
}

// mirrored is a machine whose bridge address can't be bound, its dnsmasq
// serving DHCP but no DNS, with systemd-resolved forwarding to WSL's tunnel
// and to the office's server.
func mirrored(p *probes) (*world, Env) {
	w, env := working(p)
	w.mirrored = true
	w.bridge = func(string) bool { return false }
	w.resolvd = "nameserver 10.255.255.254\nnameserver 192.168.1.1\n"
	return w, env
}

func TestCheckMirrored(t *testing.T) {
	withDNS := func(answering ...string) Report {
		r := good
		r.Answering = answering
		return r
	}
	for _, tc := range []struct {
		name      string
		setup     func(w *world)
		report    Report
		probeErr  error
		want      map[string]string // the bridge's keys after; "" is unset
		says      string
		candidate string // one the namespace must have been asked about
	}{
		{
			name:      "this machine's own server answers from the bridge",
			report:    withDNS("192.168.1.1", "1.1.1.1", "8.8.8.8"),
			want:      map[string]string{Nameservers: "192.168.1.1", Owned: Nameservers, Key: ""},
			says:      "192.168.1.1, this machine's own",
			candidate: "192.168.1.1",
		},
		{
			name:   "only public servers answer",
			report: withDNS("1.1.1.1", "8.8.8.8"),
			want:   map[string]string{Nameservers: "1.1.1.1,8.8.8.8"},
			says:   "They lose the gateway's .incus names",
		},
		{
			name:   "nothing answers",
			report: withDNS(),
			want:   map[string]string{Nameservers: ""},
			says:   "containers have no DNS",
		},
		{
			name:      "the user's own dns.nameservers",
			setup:     func(w *world) { w.net.config[Nameservers] = "10.0.0.53" },
			report:    withDNS("10.0.0.53"),
			want:      map[string]string{Nameservers: "10.0.0.53", Owned: ""},
			candidate: "10.0.0.53",
		},
		{
			name:   "an Incus without dns.nameservers: dnsmasq's own option",
			setup:  func(w *world) { w.net.reject = Nameservers },
			report: withDNS("192.168.1.1"),
			want:   map[string]string{Nameservers: "", Key: Marker + " DNS servers for containers, as dnsmasq can't listen on the gateway\ndhcp-option=6,192.168.1.1"},
			says:   "as this Incus has no dns.nameservers",
		},
		{
			name:     "no namespace: what answers from here, short of this machine's own addresses",
			probeErr: errors.New("sudo: a password is required"),
			setup:    func(w *world) { w.answers["192.168.1.1"] = true },
			want:     map[string]string{Nameservers: "192.168.1.1"},
			says:     "Could not check incusbr0 from a network namespace",
		},
		{
			name: "and the MTU too",
			report: func() Report {
				r := withDNS("192.168.1.1")
				r.Download4, r.Payload = false, 1372
				return r
			}(),
			want: map[string]string{Nameservers: "192.168.1.1", "bridge.mtu": "1400", Owned: Nameservers + ",bridge.mtu"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &probes{reports: []Report{tc.report}, err: tc.probeErr}
			w, env := mirrored(p)
			if tc.setup != nil {
				tc.setup(w)
			}
			res, err := Check(context.Background(), env)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(res.Message, "ignores binds to incusbr0's address, 10.80.39.1") {
				t.Errorf("message %q doesn't say why", res.Message)
			}
			for k, v := range tc.want {
				if got := w.net.config[k]; got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
			if !strings.Contains(res.Message, tc.says) {
				t.Errorf("message %q doesn't say %q", res.Message, tc.says)
			}
			if len(w.net.sets) > 0 && tc.want[Key] == "" {
				t.Errorf("set raw.dnsmasq, which can't help here: %q", w.net.sets)
			}
			if tc.candidate != "" && (len(p.specs) == 0 || !slices.Contains(p.specs[0].Candidates, tc.candidate)) {
				t.Errorf("the namespace wasn't asked about %s: %+v", tc.candidate, p.specs)
			}
		})
	}
}

func TestCheckMirroredUsersRaw(t *testing.T) {
	p := &probes{reports: []Report{{DNS: true, Connect4: true, Download4: true, Payload: fullPayload, Answering: []string{"1.1.1.1"}}}}
	w, env := mirrored(p)
	w.net.reject = Nameservers
	w.net.config[Key] = "log-queries"
	if _, err := Check(context.Background(), env); err == nil || !strings.Contains(err.Error(), "Invalid option") {
		t.Fatalf("Check with neither dns.nameservers nor a raw.dnsmasq of its own = %v", err)
	}
	if w.net.config[Key] != "log-queries" {
		t.Errorf("the user's raw.dnsmasq became %q", w.net.config[Key])
	}
}

func TestBindIgnored(t *testing.T) {
	// Where bind works, as everywhere but mirrored WSL: bound, so not ignored.
	if bindIgnored("127.0.0.1") {
		t.Error("a bind to 127.0.0.1 reads as ignored")
	}
	// An address this machine doesn't have fails to bind: not mirrored either.
	if bindIgnored("192.0.2.77") || bindIgnored("not an address") {
		t.Error("a failed bind reads as ignored")
	}
}

func TestIsLocal(t *testing.T) {
	if !isLocal("127.0.0.1") || isLocal("192.0.2.77") {
		t.Error("isLocal is wrong about 127.0.0.1 or 192.0.2.77")
	}
}

// A bridge made DHCP only (WSL, where dnsmasq can't bind the gateway at all):
// its servers stay in its raw.dnsmasq, narrowed to those that answer from the
// bridge, Windows' own first, and port 53 stays off.
func TestCheckDHCPOnly(t *testing.T) {
	report := good
	report.Answering = []string{"10.0.0.53", "1.1.1.1"}
	p := &probes{reports: []Report{report}}
	w, env := working(p)
	w.bridge = func(string) bool { return false }
	w.windows = []string{"10.0.0.53", "10.0.0.54"}
	w.resolvd = "nameserver 10.255.255.254\nnameserver 192.168.1.1\n"
	w.net.config[Key] = DHCPOnlyRaw([]string{"10.0.0.53", "10.0.0.54", "192.168.1.1", "1.1.1.1", "8.8.8.8"})
	res, err := Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := w.net.config[Key], DHCPOnlyRaw([]string{"10.0.0.53"}); got != want {
		t.Errorf("raw.dnsmasq = %q, want %q", got, want)
	}
	if w.net.config[Nameservers] != "" {
		t.Errorf("dns.nameservers = %q, which a DHCP-only dnsmasq doesn't need", w.net.config[Nameservers])
	}
	if !strings.Contains(res.Message, "serves DHCP only") || strings.Contains(res.Message, "ignores binds") {
		t.Errorf("message %q", res.Message)
	}
	if len(p.specs) == 0 || !slices.Equal(p.specs[0].Candidates, []string{"10.0.0.53", "10.0.0.54", "192.168.1.1", "1.1.1.1", "8.8.8.8"}) {
		t.Errorf("the namespace was asked about %+v: want Windows' first, WSL's tunnel never", p.specs)
	}
}

// The real mirrored machine: WSL's tunnel times out from the bridge, the
// network blocks public DNS, and only Windows' own server answers. Containers
// get that one, and the tunnel is never offered.
func TestCheckMirroredUsesWindowsDNS(t *testing.T) {
	report := good
	report.Answering = []string{"192.168.50.1"}
	p := &probes{reports: []Report{report}}
	w, env := mirrored(p)
	w.resolvd = ""
	w.windows = []string{"192.168.50.1"}
	if _, err := Check(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	if got := w.net.config[Nameservers]; got != "192.168.50.1" {
		t.Errorf("dns.nameservers = %q, want Windows' own server", got)
	}
	if len(p.specs) == 0 || slices.Contains(p.specs[0].Candidates, WSLTunnel) || p.specs[0].Candidates[0] != "192.168.50.1" {
		t.Errorf("candidates = %+v: want Windows' first, WSL's tunnel never", p.specs)
	}
}

func TestDHCPOnlyRaw(t *testing.T) {
	raw := DHCPOnlyRaw([]string{"10.0.0.53", "1.1.1.1"})
	if !IsDHCPOnly(raw) || dhcpOnlyServers(raw) != "10.0.0.53,1.1.1.1" || !strings.Contains(raw, "\nport=0\n") {
		t.Errorf("DHCPOnlyRaw = %q", raw)
	}
	if IsDHCPOnly("port=0") || IsDHCPOnly(Marker+" something\nno-resolv") {
		t.Error("the user's own, or another of AgentBox's, reads as DHCP only")
	}
	files := func(name string) ([]byte, error) {
		switch name {
		case ResolvConf:
			return []byte("nameserver 10.255.255.254\nnameserver 127.0.0.53\n"), nil
		case ResolvedConf:
			return []byte("nameserver 192.168.1.1\nnameserver 10.255.255.254\n"), nil
		}
		return nil, errors.New("no file")
	}
	windows := func(context.Context) []string { return []string{"10.0.0.53", "192.168.1.1"} }
	got := ProvisionalServers(context.Background(), files, windows)
	if want := []string{"10.0.0.53", "192.168.1.1", "1.1.1.1", "8.8.8.8"}; !slices.Equal(got, want) {
		t.Errorf("ProvisionalServers = %v, want %v: Windows' first, the public ones last, WSL's tunnel never", got, want)
	}
	if got := ProvisionalServers(context.Background(), files, nil); !slices.Equal(got, []string{"192.168.1.1", "1.1.1.1", "8.8.8.8"}) {
		t.Errorf("ProvisionalServers with no interop = %v", got)
	}
}

func TestParseWindowsDNS(t *testing.T) {
	out := "192.168.50.1\r\n10.0.0.53\r\n192.168.50.1\r\n127.0.0.1\r\n169.254.1.1\r\n10.255.255.254\r\nfec0:0:0:ffff::1\r\n\r\nnot an address\r\n"
	if got, want := ParseWindowsDNS(out), []string{"192.168.50.1", "10.0.0.53"}; !slices.Equal(got, want) {
		t.Errorf("ParseWindowsDNS = %v, want %v", got, want)
	}
}
