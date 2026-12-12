// Windows' own DNS servers, for containers on a mirrored WSL machine.
//
// With mirrored networking containers on the bridge can't reach WSL's DNS
// tunnel (10.255.255.254, on the VM's loopback): a query to it times out from
// the bridge, checked on a real machine. What WSL resolves through is Windows'
// own DNS, the servers its adapters that are up were given (a company's or a
// VPN's included), which mirrored mode puts on the same networks as this VM,
// so containers can ask them through the bridge's NAT. They're read through
// interop, with PowerShell, as public servers fail on networks that block
// them.

package bridgecheck

import (
	"bufio"
	"context"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// WSLTunnel is the address of WSL's DNS tunnel, which /etc/resolv.conf names
// when DNS tunnelling is on and containers on the bridge can't reach.
const WSLTunnel = "10.255.255.254"

// windowsDNSScript lists the IPv4 DNS servers of Windows' adapters that are
// up, one a line.
const windowsDNSScript = `$up = Get-NetAdapter | Where-Object Status -eq 'Up' | ForEach-Object ifIndex
Get-DnsClientServerAddress -AddressFamily IPv4 | Where-Object { $up -contains $_.InterfaceIndex } | ForEach-Object { $_.ServerAddresses }`

// powershells are where interop finds PowerShell: AgentBox's WSL distro keeps
// Windows' PATH out of Linux's (appendWindowsPath=false), so by its path first.
var powershells = []string{"/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe", "powershell.exe"}

// WindowsDNS asks Windows, through interop, for its adapters' DNS servers.
// Off WSL, or with interop off, there's no PowerShell to run, and none.
func WindowsDNS(ctx context.Context) []string {
	for _, ps := range powershells {
		path := ps
		if !strings.HasPrefix(ps, "/") {
			p, err := exec.LookPath(ps)
			if err != nil {
				continue
			}
			path = p
		} else if _, err := os.Stat(ps); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, err := exec.CommandContext(ctx, path, "-NoProfile", "-NonInteractive", "-Command", windowsDNSScript).Output()
		cancel()
		if err != nil {
			continue
		}
		return ParseWindowsDNS(string(out))
	}
	return nil
}

// ParseWindowsDNS reads PowerShell's list of servers: one IPv4 address a line,
// with Windows' line ends, short of what containers can't use (loopback,
// link-local, WSL's tunnel), each once.
func ParseWindowsDNS(out string) []string {
	var servers []string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		a, err := netip.ParseAddr(strings.TrimSpace(sc.Text()))
		if err != nil || !a.Is4() || !usable(a) {
			continue
		}
		if s := a.String(); !slices.Contains(servers, s) {
			servers = append(servers, s)
		}
	}
	return servers
}

// usable reports whether containers on the bridge could ask a server at a.
func usable(a netip.Addr) bool {
	return !a.IsLoopback() && !a.IsUnspecified() && !a.IsLinkLocalUnicast() && a.Zone() == "" && a.String() != WSLTunnel
}
