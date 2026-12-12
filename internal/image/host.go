package image

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"agentbox/internal/dockerfw"
	"agentbox/internal/hostsetup"
	"agentbox/internal/incus"
)

// What the image and every agent made from it are created with, which host
// setup makes once (internal/hostsetup/host-setup.sh): a storage pool, the
// incusbr0 bridge, and the default profile's root disk and eth0 on them.
// Without them `incus init` fails ("Failed getting root disk: No root device
// could be found"), whether the image is downloaded or built, so Build makes
// sure of them first and makes again whatever is missing, the way host setup
// would, before it downloads or builds anything. What it can't make fails the
// build at once, with a HostError saying what is missing and how to fix it.

const (
	// DefaultProfile is the Incus profile every instance has, which host
	// setup gives its root disk and its network.
	DefaultProfile = "default"
	// DefaultPool is the storage pool host setup makes, and the one made
	// again when there is none.
	DefaultPool = "default"
)

// bridgeSubnets are the IPv4 addresses a missing incusbr0 is made with, in
// order: "auto" first, as host setup does, and then fixed subnets for when
// Incus can't find one by itself. On WSL with mirrored networking Incus may
// pick none: it checks a subnet is free by pinging into it and reading the
// routes, and Windows' own networks show up there.
var bridgeSubnets = []string{"auto", "10.47.83.1/24", "10.161.27.1/24", "192.168.213.1/24"}

// HostError is Incus missing what agents need, which EnsureHost couldn't make.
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

// EnsureHost makes sure Incus has the storage pool, the bridge and the
// default profile's root disk and eth0 that instances are created with,
// making each that is missing the way host setup does, and says in log what it
// made. It returns a *HostError when one is missing and can't be made.
func EnsureHost(ctx context.Context, inc incus.Client, log io.Writer) error {
	step := stepper(log)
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
	for name, d := range devices {
		if d["type"] != "disk" || d["path"] != "/" {
			continue
		}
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
	names := make([]string, 0, len(devices))
	for name := range devices {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		d := devices[name]
		if d["type"] != "nic" {
			continue
		}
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
		if network != dockerfw.Bridge {
			return &HostError{Missing: []string{fmt.Sprintf("the network %q the %s profile's %s is on", network, DefaultProfile, name)},
				Err: errors.New("it isn't AgentBox's to make")}
		}
		step("The %s profile's %s is on %s, which doesn't exist: making it, as host setup does", DefaultProfile, name, network)
		if err := createBridge(ctx, inc, step); err != nil {
			return &HostError{Missing: []string{"the network " + dockerfw.Bridge}, Err: err}
		}
		return nil
	}

	ok, err := inc.HasNetwork(ctx, dockerfw.Bridge)
	if err != nil {
		return err
	}
	if !ok {
		step("Incus has no %s: making it, as host setup does", dockerfw.Bridge)
		if err := createBridge(ctx, inc, step); err != nil {
			return &HostError{Missing: []string{"the network " + dockerfw.Bridge, "the " + DefaultProfile + " profile's eth0"}, Err: err}
		}
	}
	step("The %s profile has no network device: adding eth0 on %s, as host setup does", DefaultProfile, dockerfw.Bridge)
	if err := inc.AddProfileDevice(ctx, DefaultProfile, "eth0", "nic", "network="+dockerfw.Bridge, "name=eth0"); err != nil {
		return &HostError{Missing: []string{"the " + DefaultProfile + " profile's eth0"}, Err: err}
	}
	return nil
}

// createBridge makes incusbr0 as host setup does, trying bridgeSubnets in
// turn until Incus takes one.
func createBridge(ctx context.Context, inc incus.Client, step func(string, ...any)) error {
	var errs []error
	for _, subnet := range bridgeSubnets {
		err := inc.CreateNetwork(ctx, dockerfw.Bridge, "ipv4.address="+subnet, "ipv4.nat=true", "ipv6.address=none")
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		step("Could not make %s with ipv4.address=%s: %v", dockerfw.Bridge, subnet, err)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
