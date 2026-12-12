package incus

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	incusclient "github.com/lxc/incus/v7/client"
	"github.com/lxc/incus/v7/shared/api"
)

// What host setup makes in Incus once (internal/hostsetup/host-setup.sh): a
// storage pool, the incusbr0 bridge and the default profile's root disk and
// eth0. The image build checks them before it makes anything, and makes what
// is missing again (image.EnsureHost).

// HasStoragePool reports whether a storage pool exists: `incus storage show
// name` succeeding.
func (c Client) HasStoragePool(ctx context.Context, name string) (bool, error) {
	return c.exists(ctx, []string{"storage", "show", name}, func(s incusclient.InstanceServer) error {
		_, _, err := s.GetStoragePool(name)
		return err
	})
}

// StoragePools are the names of the storage pools: `incus query
// /1.0/storage-pools`.
func (c Client) StoragePools(ctx context.Context) ([]string, error) {
	if c.cli() {
		var urls []string
		if err := c.query(ctx, "/1.0/storage-pools", &urls, "storage pools"); err != nil {
			return nil, err
		}
		names := make([]string, 0, len(urls))
		for _, u := range urls {
			names = append(names, path.Base(u))
		}
		return names, nil
	}
	var names []string
	err := c.do(ctx, []string{"storage", "list"}, func(s incusclient.InstanceServer) error {
		var err error
		names, err = s.GetStoragePoolNames()
		return err
	})
	return names, err
}

// CreateStoragePool makes a storage pool: `incus storage create name driver
// key=value...`.
func (c Client) CreateStoragePool(ctx context.Context, name, driver string, config ...string) error {
	args := append([]string{"storage", "create", name, driver}, config...)
	return c.do(ctx, args, func(s incusclient.InstanceServer) error {
		cfg, err := pairs(config)
		if err != nil {
			return err
		}
		return s.CreateStoragePool(api.StoragePoolsPost{Name: name, Driver: driver, StoragePoolPut: api.StoragePoolPut{Config: cfg}})
	})
}

// HasNetwork reports whether a network exists: `incus network show name`
// succeeding.
func (c Client) HasNetwork(ctx context.Context, name string) (bool, error) {
	return c.exists(ctx, []string{"network", "show", name}, func(s incusclient.InstanceServer) error {
		_, _, err := s.GetNetwork(name)
		return err
	})
}

// CreateNetwork makes a bridge network: `incus network create name
// key=value...`.
func (c Client) CreateNetwork(ctx context.Context, name string, config ...string) error {
	args := append([]string{"network", "create", name}, config...)
	return c.do(ctx, args, func(s incusclient.InstanceServer) error {
		cfg, err := pairs(config)
		if err != nil {
			return err
		}
		return s.CreateNetwork(api.NetworksPost{Name: name, Type: "bridge", NetworkPut: api.NetworkPut{Config: cfg}})
	})
}

// ProfileDevices are a profile's devices, by name, each with its options and
// "type": `incus query /1.0/profiles/name`.
func (c Client) ProfileDevices(ctx context.Context, name string) (map[string]map[string]string, error) {
	if c.cli() {
		var p struct {
			Devices map[string]map[string]string `json:"devices"`
		}
		if err := c.query(ctx, "/1.0/profiles/"+name, &p, "profile "+name); err != nil {
			return nil, err
		}
		return p.Devices, nil
	}
	var devices map[string]map[string]string
	err := c.do(ctx, []string{"profile", "show", name}, func(s incusclient.InstanceServer) error {
		p, _, err := s.GetProfile(name)
		if err == nil {
			devices = p.Devices
		}
		return err
	})
	return devices, err
}

// AddProfileDevice adds a device to a profile: `incus profile device add
// name device kind key=value...`.
func (c Client) AddProfileDevice(ctx context.Context, name, device, kind string, options ...string) error {
	args := append([]string{"profile", "device", "add", name, device, kind}, options...)
	return c.do(ctx, args, func(s incusclient.InstanceServer) error {
		dev, err := pairs(options)
		if err != nil {
			return err
		}
		dev["type"] = kind
		p, etag, err := s.GetProfile(name)
		if err != nil {
			return err
		}
		put := p.Writable()
		if _, ok := put.Devices[device]; ok {
			return errors.New("The device already exists")
		}
		if put.Devices == nil {
			put.Devices = map[string]map[string]string{}
		}
		put.Devices[device] = dev
		return s.UpdateProfile(name, put, etag)
	})
}

// exists runs a lookup, false when Incus has no such thing. The incus command
// can't tell "not found" from another failure, so any failure there is false.
func (c Client) exists(ctx context.Context, args []string, call func(incusclient.InstanceServer) error) (bool, error) {
	err := c.do(ctx, args, call)
	switch {
	case err == nil:
		return true, nil
	case c.cli() || isNotFound(errors.Unwrap(err)):
		return false, nil
	}
	return false, err
}

// pairs reads "key=value" options into a map.
func pairs(options []string) (map[string]string, error) {
	out := map[string]string{}
	for _, o := range options {
		k, v, ok := strings.Cut(o, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("Invalid key=value configuration: %s", o)
		}
		out[k] = v
	}
	return out, nil
}
