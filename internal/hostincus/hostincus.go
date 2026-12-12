// Package hostincus makes sure of what host setup makes in Incus once
// (internal/hostsetup/host-setup.sh): a storage pool, the incusbr0 bridge,
// and the default profile's root disk and eth0 on them. Without them
// `incus init` fails ("Failed getting root disk: No root device could be
// found"), whether the base image is downloaded or built, and so does every
// agent. The image build (image.Build), `agentbox host setup` after its script
// and the doctor's fixes all call Ensure, which makes again whatever is
// missing the way host setup would; Inspect is what the doctor reports.
//
// WSL with mirrored networking is the one place it differs: there dnsmasq
// can't listen on the bridge's address, so Incus can't make a bridge that
// serves DNS, and incusbr0 is made with a dnsmasq serving DHCP only, handing
// containers DNS servers to ask directly (bridgecheck.DHCPOnlyRaw): Windows'
// own, read through interop, before public ones.
package hostincus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"

	"agentbox/internal/bridgecheck"
	"agentbox/internal/hostsetup"
	"agentbox/internal/incus"
)

const (
	// DefaultProfile is the Incus profile every instance has, which host
	// setup gives its root disk and its network.
	DefaultProfile = "default"
	// DefaultPool is the storage pool host setup makes, and the one made
	// again when there is none.
	DefaultPool = "default"
	// Bridge is AgentBox's network.
	Bridge = bridgecheck.Bridge
)

// bridgeSubnets are the IPv4 addresses a missing incusbr0 is made with, in
// order: "auto" first, as host setup does, and then fixed subnets for when
// Incus can't find one by itself.
var bridgeSubnets = []string{"auto", "10.47.83.1/24", "10.161.27.1/24", "192.168.213.1/24"}

// HostError is Incus missing what agents need, which Ensure couldn't make.
type HostError struct {
	// Missing are what's missing, for a person to read: "a storage pool".
	Missing []string
	// Err is why it couldn't be made.
	Err error
}

func (e *HostError) Error() string {
	return fmt.Sprintf("Incus isn't set up for agents: %s, and AgentBox couldn't make %s (%v). Run host setup again: %s",
		strings.Join(e.Missing, " and "), them(len(e.Missing)), e.Err, hostsetup.Command)
}

func (e *HostError) Unwrap() error { return e.Err }

func them(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

// Detect is how this machine is told apart, which tests replace (Pretend).
type Detect struct {
	// WSL reports whether this is a WSL 2 distro.
	WSL func() bool
	// Mirrored reports whether WSL's networking is mirrored.
	Mirrored func(ctx context.Context) bool
	// ReadFile reads the resolver files the DHCP-only bridge's first DNS
	// servers come from.
	ReadFile func(name string) ([]byte, error)
	// WindowsDNS lists Windows' own DNS servers, through interop.
	WindowsDNS func(ctx context.Context) []string
}

var detect = Detect{WSL: isWSL, Mirrored: isMirrored, ReadFile: os.ReadFile, WindowsDNS: bridgecheck.WindowsDNS}

// Pretend makes this process see d instead of this machine, for tests in
// other packages, until restore is called. Nil fields keep what's there.
func Pretend(d Detect) (restore func()) {
	old := detect
	if d.WSL != nil {
		detect.WSL = d.WSL
	}
	if d.Mirrored != nil {
		detect.Mirrored = d.Mirrored
	}
	if d.ReadFile != nil {
		detect.ReadFile = d.ReadFile
	}
	if d.WindowsDNS != nil {
		detect.WindowsDNS = d.WindowsDNS
	}
	return func() { detect = old }
}

// isWSL reads the kernel's release, which WSL's kernels name themselves in.
func isWSL() bool {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}

// isMirrored asks wslinfo, where WSL has it, and otherwise looks for the
// loopback0 interface mirrored mode adds next to the mirrored NICs.
func isMirrored(ctx context.Context) bool {
	if out, err := exec.CommandContext(ctx, "wslinfo", "--networking-mode").Output(); err == nil {
		return strings.TrimSpace(string(out)) == "mirrored"
	}
	_, err := net.InterfaceByName("loopback0")
	return err == nil
}

// Status is what Inspect found.
type Status struct {
	// RootDisk is whether the default profile has a root disk, and Pool the
	// pool it is on, PoolExists whether that pool is there.
	RootDisk   bool
	Pool       string
	PoolExists bool
	// NIC is whether the default profile has a network device, and Network
	// the Incus network it is on ("" for one on a parent interface of the
	// user's own), NetworkExists whether that network is there.
	NIC           bool
	Network       string
	NetworkExists bool
	// BridgeExists is whether incusbr0 is there, whatever the profile says.
	BridgeExists bool
}

// RootOK reports whether instances get a root disk.
func (s Status) RootOK() bool { return s.RootDisk && s.PoolExists }

// NICOK reports whether instances get a network.
func (s Status) NICOK() bool { return s.NIC && (s.Network == "" || s.NetworkExists) }

// Inspect reads what Ensure would make, changing nothing.
func Inspect(ctx context.Context, inc incus.Client) (Status, error) {
	devices, err := inc.ProfileDevices(ctx, DefaultProfile)
	if err != nil {
		return Status{}, err
	}
	var s Status
	if _, d, ok := rootDisk(devices); ok {
		s.RootDisk, s.Pool = true, d["pool"]
		if s.PoolExists, err = inc.HasStoragePool(ctx, s.Pool); err != nil {
			return Status{}, err
		}
	}
	if s.BridgeExists, err = inc.HasNetwork(ctx, Bridge); err != nil {
		return Status{}, err
	}
	if _, d, ok := nic(devices); ok {
		s.NIC, s.Network = true, d["network"]
		switch s.Network {
		case "":
		case Bridge:
			s.NetworkExists = s.BridgeExists
		default:
			if s.NetworkExists, err = inc.HasNetwork(ctx, s.Network); err != nil {
				return Status{}, err
			}
		}
	}
	return s, nil
}

// rootDisk is the profile's disk mounted at /.
func rootDisk(devices map[string]map[string]string) (string, map[string]string, bool) {
	for _, name := range sorted(devices) {
		if d := devices[name]; d["type"] == "disk" && d["path"] == "/" {
			return name, d, true
		}
	}
	return "", nil, false
}

// nic is the profile's first network device.
func nic(devices map[string]map[string]string) (string, map[string]string, bool) {
	for _, name := range sorted(devices) {
		if d := devices[name]; d["type"] == "nic" {
			return name, d, true
		}
	}
	return "", nil, false
}

func sorted(devices map[string]map[string]string) []string {
	names := make([]string, 0, len(devices))
	for name := range devices {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Ensure makes sure Incus has the storage pool, the bridge and the default
// profile's root disk and eth0 that instances are created with, making each
// that is missing the way host setup does, and says in log what it made. It
// returns a *HostError when one is missing and can't be made.
func Ensure(ctx context.Context, inc incus.Client, log io.Writer) error {
	step := func(format string, args ...any) { _, _ = fmt.Fprintf(log, "==> "+format+"\n", args...) }
	devices, err := inc.ProfileDevices(ctx, DefaultProfile)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &HostError{Missing: []string{"the " + DefaultProfile + " profile can't be read"}, Err: err}
	}
	if err := ensureRoot(ctx, inc, devices, step); err != nil {
		return err
	}
	return ensureNIC(ctx, inc, devices, step)
}

// ensureRoot makes sure the default profile has a root disk, on a pool that
// exists.
func ensureRoot(ctx context.Context, inc incus.Client, devices map[string]map[string]string, step func(string, ...any)) error {
	if name, d, ok := rootDisk(devices); ok {
		pool := d["pool"]
		if ok, err := inc.HasStoragePool(ctx, pool); err != nil || ok {
			return err
		}
		step("The %s profile's %s disk is on the storage pool %q, which doesn't exist: making it", DefaultProfile, name, pool)
		if err := createPool(ctx, inc, pool); err != nil {
			return &HostError{Missing: []string{fmt.Sprintf("the storage pool %q the %s profile's root disk is on", pool, DefaultProfile)}, Err: err}
		}
		return nil
	}

	pool, err := choosePool(ctx, inc)
	if err != nil {
		return err
	}
	if pool == "" {
		step("Incus has no storage pool: making %q, as host setup does", DefaultPool)
		if err := createPool(ctx, inc, DefaultPool); err != nil {
			return &HostError{Missing: []string{"a storage pool", "the " + DefaultProfile + " profile's root disk"}, Err: err}
		}
		pool = DefaultPool
	}
	step("The %s profile has no root disk: adding one on the storage pool %q, as host setup does", DefaultProfile, pool)
	if err := inc.AddProfileDevice(ctx, DefaultProfile, "root", "disk", "path=/", "pool="+pool); err != nil {
		return &HostError{Missing: []string{"the " + DefaultProfile + " profile's root disk"}, Err: err}
	}
	return nil
}

// choosePool is the pool for a new root disk: DefaultPool when it exists,
// another when it is the only kind there is, "" when there is none.
func choosePool(ctx context.Context, inc incus.Client) (string, error) {
	if ok, err := inc.HasStoragePool(ctx, DefaultPool); err != nil || ok {
		return DefaultPool, err
	}
	pools, err := inc.StoragePools(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &HostError{Missing: []string{"the " + DefaultProfile + " profile's root disk"}, Err: fmt.Errorf("listing the storage pools: %w", err)}
	}
	slices.Sort(pools)
	if len(pools) > 0 {
		return pools[0], nil
	}
	return "", nil
}

// createPool makes a storage pool with the dir driver: host setup makes a
// btrfs one when it can, which needs a loop file or a partition of its own;
// dir needs neither and works on every filesystem, WSL's included.
func createPool(ctx context.Context, inc incus.Client, name string) error {
	return inc.CreateStoragePool(ctx, name, "dir")
}

// ensureNIC makes sure the default profile has a network device, on a network
// that exists.
func ensureNIC(ctx context.Context, inc incus.Client, devices map[string]map[string]string, step func(string, ...any)) error {
	if name, d, ok := nic(devices); ok {
		network := d["network"]
		if network == "" {
			// A NIC on a parent interface (macvlan, a host bridge) of the
			// user's own: nothing of AgentBox's to check.
			return nil
		}
		ok, err := inc.HasNetwork(ctx, network)
		if err != nil || ok {
			return err
		}
		if network != Bridge {
			return &HostError{Missing: []string{fmt.Sprintf("the network %q the %s profile's %s is on", network, DefaultProfile, name)},
				Err: errors.New("it isn't AgentBox's to make")}
		}
		step("The %s profile's %s is on %s, which doesn't exist: making it, as host setup does", DefaultProfile, name, network)
		if err := createBridge(ctx, inc, step); err != nil {
			return &HostError{Missing: []string{"the network " + Bridge}, Err: err}
		}
		return nil
	}

	ok, err := inc.HasNetwork(ctx, Bridge)
	if err != nil {
		return err
	}
	if !ok {
		step("Incus has no %s: making it, as host setup does", Bridge)
		if err := createBridge(ctx, inc, step); err != nil {
			return &HostError{Missing: []string{"the network " + Bridge, "the " + DefaultProfile + " profile's eth0"}, Err: err}
		}
	}
	step("The %s profile has no network device: adding eth0 on %s, as host setup does", DefaultProfile, Bridge)
	if err := inc.AddProfileDevice(ctx, DefaultProfile, "eth0", "nic", "network="+Bridge, "name=eth0"); err != nil {
		return &HostError{Missing: []string{"the " + DefaultProfile + " profile's eth0"}, Err: err}
	}
	return nil
}

// createBridge makes incusbr0 as host setup does. On WSL with mirrored
// networking, or where Incus's dnsmasq fails to listen on the bridge (WSL
// answers that bind with EINVAL), it is made with a dnsmasq serving DHCP only.
func createBridge(ctx context.Context, inc incus.Client, step func(string, ...any)) error {
	wsl := detect.WSL()
	if wsl && detect.Mirrored(ctx) {
		step("WSL's networking is mirrored, so dnsmasq can't listen on %s: making it with DHCP only, giving containers DNS servers to ask directly", Bridge)
		return createDHCPOnly(ctx, inc, step)
	}
	err := createWith(ctx, inc, step)
	if err == nil || !wsl || !ListenFailure(err) {
		return err
	}
	step("dnsmasq couldn't listen on %s, as under WSL's mirrored networking: making it with DHCP only, giving containers DNS servers to ask directly", Bridge)
	return createDHCPOnly(ctx, inc, step)
}

// ListenFailure reports whether err is Incus's dnsmasq failing to listen on
// the bridge's address: "dnsmasq: failed to create listening socket for
// 10.60.147.1: Invalid argument".
func ListenFailure(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "failed to create listening socket") ||
		strings.Contains(msg, "dnsmasq") && strings.Contains(msg, "Invalid argument")
}

// createDHCPOnly makes incusbr0 with its dnsmasq off port 53: dns.mode=none
// alone leaves it there, port=0 takes it off. Its first DNS servers are every
// candidate — Windows' own first, never WSL's tunnel, which containers on a
// mirrored machine can't reach — which bridgecheck.Check narrows to those that answer from the
// bridge as the image build or host setup goes on.
func createDHCPOnly(ctx context.Context, inc incus.Client, step func(string, ...any)) error {
	servers := bridgecheck.ProvisionalServers(ctx, detect.ReadFile, detect.WindowsDNS)
	return createWith(ctx, inc, step, "dns.mode=none", bridgecheck.Key+"="+bridgecheck.DHCPOnlyRaw(servers))
}

// createWith makes incusbr0 with extra configuration, trying bridgeSubnets in
// turn until Incus takes one. A dnsmasq that can't listen fails every subnet
// alike, so it stops at the first.
func createWith(ctx context.Context, inc incus.Client, step func(string, ...any), extra ...string) error {
	var errs []error
	for _, subnet := range bridgeSubnets {
		config := append([]string{"ipv4.address=" + subnet, "ipv4.nat=true", "ipv6.address=none"}, extra...)
		err := inc.CreateNetwork(ctx, Bridge, config...)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		step("Could not make %s with ipv4.address=%s: %v", Bridge, subnet, err)
		errs = append(errs, err)
		if ListenFailure(err) {
			break
		}
	}
	return errors.Join(errs...)
}
