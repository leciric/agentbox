package incus

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	incusclient "github.com/lxc/incus/v7/client"
	"github.com/lxc/incus/v7/shared/api"
)

// Each operation below is one incus command, made through the API the way
// that command makes it, down to its error messages where AgentBox reads them
// ("not found", "already exists"). The comment on each names the command.

// Copy makes a new instance from another, or from one of its snapshots when
// source is "instance/snapshot": `incus copy source name`. Like the command,
// it keeps the source's configuration and devices but not its volatile keys,
// and a copied instance brings its snapshots along.
func (c Client) Copy(ctx context.Context, source, name string) error {
	return c.do(ctx, []string{"copy", source, name}, func(s incusclient.InstanceServer) error {
		var op incusclient.RemoteOperation
		if instance, snapshot, ok := strings.Cut(source, "/"); ok {
			entry, _, err := s.GetInstanceSnapshot(instance, snapshot)
			if err != nil {
				return err
			}
			entry.Config = copiedConfig(entry.Config)
			entry.Ephemeral = false
			op, err = s.CopyInstanceSnapshot(s, instance, *entry, &incusclient.InstanceSnapshotCopyArgs{
				Name: name, Mode: "pull", Live: true,
			})
			if err != nil {
				return err
			}
		} else {
			entry, _, err := s.GetInstance(source)
			if err != nil {
				return err
			}
			entry.Config = copiedConfig(entry.Config)
			entry.Ephemeral = false
			op, err = s.CopyInstance(s, *entry, &incusclient.InstanceCopyArgs{
				Name: name, Mode: "pull", Live: true,
			})
			if err != nil {
				return err
			}
		}
		return waitRemote(ctx, op)
	})
}

// copiedConfig is what `incus copy` keeps of a source's configuration: all of
// it but the volatile keys, except the two it carries across on purpose.
func copiedConfig(config map[string]string) map[string]string {
	kept := make(map[string]string, len(config))
	for k, v := range config {
		if !strings.HasPrefix(k, "volatile.") || k == "volatile.apply_nvram" || k == "volatile.base_image" {
			kept[k] = v
		}
	}
	return kept
}

// waitRemote waits for a copy. Its operation has no WaitContext: it is waited
// for in the background, and ctx gives up on it without cancelling it, as
// killing `incus copy` never cancelled the copy Incus was making.
func waitRemote(ctx context.Context, op incusclient.RemoteOperation) error {
	done := make(chan error, 1)
	go func() { done <- op.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Delete deletes an instance, stopping it first if it runs:
// `incus delete --force name`.
func (c Client) Delete(ctx context.Context, name string) error {
	return c.do(ctx, []string{"delete", "--force", name}, func(s incusclient.InstanceServer) error {
		inst, _, err := s.GetInstance(name)
		if err != nil {
			return fmt.Errorf("Failed checking instance %s exists: %w", name, err)
		}
		if inst.StatusCode != 0 && inst.StatusCode != api.Stopped {
			op, err := s.UpdateInstanceState(name, api.InstanceStatePut{Action: "stop", Timeout: -1, Force: true}, "")
			if err := wait(ctx, op, err); err != nil {
				return fmt.Errorf("Stopping the instance %s failed: %s", name, err)
			}
			if inst.Ephemeral {
				return nil // stopping it deleted it
			}
		}
		op, err := s.DeleteInstance(name)
		if err := wait(ctx, op, err); err != nil {
			project := ""
			if info, infoErr := s.GetConnectionInfo(); infoErr == nil {
				project = info.Project
			}
			return fmt.Errorf("Failed deleting instance %s in project %q: %w", name, project, err)
		}
		return nil
	})
}

// Start starts an instance: `incus start name`. Like the command, it
// unfreezes a paused one.
func (c Client) Start(ctx context.Context, name string) error {
	return c.action(ctx, []string{"start", name}, name, api.InstanceStatePut{Action: "start", Timeout: -1})
}

// Stop shuts an instance down cleanly, waiting as long as that takes:
// `incus stop name`.
func (c Client) Stop(ctx context.Context, name string) error {
	return c.action(ctx, []string{"stop", name}, name, api.InstanceStatePut{Action: "stop", Timeout: -1})
}

// StopWithin shuts an instance down cleanly, failing after timeout:
// `incus stop name --timeout N`.
func (c Client) StopWithin(ctx context.Context, name string, timeout time.Duration) error {
	secs := int(timeout / time.Second)
	return c.action(ctx, []string{"stop", name, "--timeout", strconv.Itoa(secs)}, name,
		api.InstanceStatePut{Action: "stop", Timeout: secs})
}

// ForceStop kills an instance: `incus stop name --force`.
func (c Client) ForceStop(ctx context.Context, name string) error {
	return c.action(ctx, []string{"stop", name, "--force"}, name, api.InstanceStatePut{Action: "stop", Timeout: -1, Force: true})
}

// Pause freezes an instance's processes: `incus pause name`.
func (c Client) Pause(ctx context.Context, name string) error {
	return c.action(ctx, []string{"pause", name}, name, api.InstanceStatePut{Action: "freeze", Timeout: -1})
}

// Resume thaws a paused instance: `incus resume name`.
func (c Client) Resume(ctx context.Context, name string) error {
	return c.action(ctx, []string{"resume", name}, name, api.InstanceStatePut{Action: "unfreeze", Timeout: -1})
}

// action changes an instance's state as `incus start/stop/pause/resume` do,
// and fails as they do, pointing at the instance's log.
func (c Client) action(ctx context.Context, args []string, name string, req api.InstanceStatePut) error {
	return c.do(ctx, args, func(s incusclient.InstanceServer) error {
		if req.Action == "start" {
			current, _, err := s.GetInstance(name)
			if err != nil {
				return err
			}
			if current.StatusCode == api.Frozen {
				req.Action = "unfreeze"
			} else if current.Stateful {
				req.Stateful = true // restore the state it was stopped with
			}
		}
		op, err := s.UpdateInstanceState(name, req, "")
		if err != nil {
			return err
		}
		// The command looks at the operation once before it waits on it, and
		// one that has already failed by then — "The instance is already
		// running" — is reported as it is, without the pointer to the log.
		if err := op.Refresh(); err == nil && op.Get().StatusCode.IsFinal() {
			if msg := op.Get().Err; msg != "" {
				return errors.New(msg)
			}
			return nil
		}
		if err := wait(ctx, op, nil); err != nil {
			if ctx.Err() != nil {
				return err
			}
			return fmt.Errorf("%w\nTry `incus info --show-log %s` for more info", err, name)
		}
		return nil
	})
}

// Rename renames a stopped instance: `incus rename name to`.
func (c Client) Rename(ctx context.Context, name, to string) error {
	return c.do(ctx, []string{"rename", name, to}, func(s incusclient.InstanceServer) error {
		op, err := s.RenameInstance(name, api.InstancePost{Name: to})
		return wait(ctx, op, err)
	})
}

// CreateSnapshot snapshots an instance: `incus snapshot create name snapshot`.
func (c Client) CreateSnapshot(ctx context.Context, name, snapshot string) error {
	return c.do(ctx, []string{"snapshot", "create", name, snapshot}, func(s incusclient.InstanceServer) error {
		op, err := s.CreateInstanceSnapshot(name, api.InstanceSnapshotsPost{Name: snapshot})
		return wait(ctx, op, err)
	})
}

// RestoreSnapshot puts an instance back to one of its snapshots:
// `incus snapshot restore name snapshot`.
func (c Client) RestoreSnapshot(ctx context.Context, name, snapshot string) error {
	return c.do(ctx, []string{"snapshot", "restore", name, snapshot}, func(s incusclient.InstanceServer) error {
		op, err := s.UpdateInstance(name, api.InstancePut{Restore: snapshot}, "")
		return wait(ctx, op, err)
	})
}

// DeleteSnapshot deletes one of an instance's snapshots:
// `incus snapshot delete name snapshot`.
func (c Client) DeleteSnapshot(ctx context.Context, name, snapshot string) error {
	return c.do(ctx, []string{"snapshot", "delete", name, snapshot}, func(s incusclient.InstanceServer) error {
		op, err := s.DeleteInstanceSnapshot(name, snapshot)
		return wait(ctx, op, err)
	})
}

// An Edit is one change to an instance's own configuration or devices, for
// Client.Edit to make with others in one call.
type Edit struct {
	args  func(name string) []string
	apply func(*api.InstancePut) error
}

// Command is the arguments of the incus command that makes e to the instance
// name.
func (e Edit) Command(name string) []string { return e.args(name) }

// SetConfigEdit sets configuration keys, each pair "key=value".
func SetConfigEdit(pairs ...string) Edit {
	return Edit{
		args: func(name string) []string { return append([]string{"config", "set", name}, pairs...) },
		apply: func(put *api.InstancePut) error {
			values := make(map[string]string, len(pairs))
			for _, pair := range pairs {
				key, value, ok := strings.Cut(pair, "=")
				if !ok {
					return fmt.Errorf("Invalid key=value configuration: %s", pair)
				}
				values[key] = value
			}
			if put.Config == nil {
				put.Config = map[string]string{}
			}
			maps.Copy(put.Config, values)
			return nil
		},
	}
}

// UnsetConfigEdit removes a configuration key.
func UnsetConfigEdit(key string) Edit {
	return Edit{
		args: func(name string) []string { return []string{"config", "unset", name, key} },
		apply: func(put *api.InstancePut) error {
			if _, ok := put.Config[key]; !ok {
				return fmt.Errorf("Can't unset key '%s', it's not currently set", key)
			}
			delete(put.Config, key)
			return nil
		},
	}
}

// AddDeviceEdit adds a device, its options each "key=value".
func AddDeviceEdit(device, kind string, options ...string) Edit {
	return Edit{
		args: func(name string) []string {
			return append([]string{"config", "device", "add", name, device, kind}, options...)
		},
		apply: func(put *api.InstancePut) error {
			dev := map[string]string{"type": kind}
			for _, option := range options {
				key, value, ok := strings.Cut(option, "=")
				if !ok {
					return fmt.Errorf("No value found in %q", option)
				}
				dev[key] = value
			}
			if _, ok := put.Devices[device]; ok {
				return errors.New("The device already exists")
			}
			if put.Devices == nil {
				put.Devices = map[string]map[string]string{}
			}
			put.Devices[device] = dev
			return nil
		},
	}
}

// RemoveDeviceEdit removes a device.
func RemoveDeviceEdit(device string) Edit {
	return Edit{
		args: func(name string) []string { return []string{"config", "device", "remove", name, device} },
		apply: func(put *api.InstancePut) error {
			if _, ok := put.Devices[device]; !ok {
				return fmt.Errorf("Device “%s” doesn't exist", device)
			}
			delete(put.Devices, device)
			return nil
		},
	}
}

// Edit makes edits to an instance, in their order, in one call: all of them or
// none. A change to a running instance's proxy devices takes a second for each
// one added, however many are in the call: Incus starts its process, looks at
// once whether it says it started, and sleeps a second before it looks again
// (internal/server/device/proxy.go). Commands run in the instance and files
// written to it don't wait for that, but its next Edit does.
func (c Client) Edit(ctx context.Context, name string, edits ...Edit) error {
	switch {
	case len(edits) == 0:
		return nil
	case c.cli():
		// No one command makes several.
		for _, e := range edits {
			if err := c.do(ctx, e.args(name), nil); err != nil {
				return err
			}
		}
		return nil
	}
	args := edits[0].args(name)
	if len(edits) > 1 {
		args = []string{"config", "edit", name}
	}
	return c.do(ctx, args, func(s incusclient.InstanceServer) error {
		return c.updateInstance(ctx, s, name, func(put *api.InstancePut) error {
			for _, e := range edits {
				if err := e.apply(put); err != nil {
					if len(edits) > 1 {
						return fmt.Errorf("%s: %w", strings.Join(e.args(name), " "), err)
					}
					return err
				}
			}
			return nil
		})
	})
}

// SetConfig sets configuration keys on an instance, each pair "key=value":
// `incus config set name key=value...`.
func (c Client) SetConfig(ctx context.Context, name string, pairs ...string) error {
	return c.Edit(ctx, name, SetConfigEdit(pairs...))
}

// UnsetConfig removes a configuration key from an instance:
// `incus config unset name key`.
func (c Client) UnsetConfig(ctx context.Context, name, key string) error {
	return c.Edit(ctx, name, UnsetConfigEdit(key))
}

// AddDevice adds a device to an instance, its options each "key=value":
// `incus config device add name device type key=value...`.
func (c Client) AddDevice(ctx context.Context, name, device, kind string, options ...string) error {
	return c.Edit(ctx, name, AddDeviceEdit(device, kind, options...))
}

// RemoveDevice removes a device from an instance:
// `incus config device remove name device`.
func (c Client) RemoveDevice(ctx context.Context, name, device string) error {
	return c.Edit(ctx, name, RemoveDeviceEdit(device))
}

// updateInstance changes an instance's own configuration and devices, guarded
// by its ETag, as `incus config` does. Another writer (the CPU-share
// rebalancer, a start) can change the instance between the read and the write,
// and Incus refuses the loser with "ETag doesn't match": the change is read
// and applied again on the new state, a few times.
func (c Client) updateInstance(ctx context.Context, s incusclient.InstanceServer, name string, change func(*api.InstancePut) error) error {
	for attempt := 1; ; attempt++ {
		err := c.updateInstanceOnce(ctx, s, name, change)
		if err == nil || attempt == etagAttempts || !isETagMismatch(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(attempt) * 50 * time.Millisecond):
		}
	}
}

// etagAttempts is how many times updateInstance tries before giving up on a
// busy instance.
const etagAttempts = 5

func isETagMismatch(err error) bool {
	return api.StatusErrorCheck(err, http.StatusPreconditionFailed) || strings.Contains(err.Error(), "ETag doesn't match")
}

func (c Client) updateInstanceOnce(ctx context.Context, s incusclient.InstanceServer, name string, change func(*api.InstancePut) error) error {
	inst, etag, err := s.GetInstance(name)
	if err != nil {
		return err
	}
	put := inst.Writable()
	if err := change(&put); err != nil {
		return err
	}
	op, err := s.UpdateInstance(name, put, etag)
	return wait(ctx, op, err)
}

// HasProfile reports whether a profile exists: `incus profile show name`
// succeeding.
func (c Client) HasProfile(ctx context.Context, name string) (bool, error) {
	err := c.do(ctx, []string{"profile", "show", name}, func(s incusclient.InstanceServer) error {
		_, _, err := s.GetProfile(name)
		return err
	})
	if err != nil {
		if c.cli() || isNotFound(errors.Unwrap(err)) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// CreateProfile makes an empty profile: `incus profile create name`.
func (c Client) CreateProfile(ctx context.Context, name string) error {
	return c.do(ctx, []string{"profile", "create", name}, func(s incusclient.InstanceServer) error {
		return s.CreateProfile(api.ProfilesPost{Name: name})
	})
}

// SetProfileConfig sets configuration keys on a profile, each pair
// "key=value": `incus profile set name key=value...`.
func (c Client) SetProfileConfig(ctx context.Context, name string, pairs ...string) error {
	args := append([]string{"profile", "set", name}, pairs...)
	return c.do(ctx, args, func(s incusclient.InstanceServer) error {
		profile, etag, err := s.GetProfile(name)
		if err != nil {
			return err
		}
		put := profile.Writable()
		if put.Config == nil {
			put.Config = map[string]string{}
		}
		for _, pair := range pairs {
			key, value, ok := strings.Cut(pair, "=")
			if !ok {
				return fmt.Errorf("Invalid key=value configuration: %s", pair)
			}
			put.Config[key] = value
		}
		return s.UpdateProfile(name, put, etag)
	})
}

// NetworkConfig reads one configuration key of a network, "" when it isn't
// set: `incus network get name key`.
func (c Client) NetworkConfig(ctx context.Context, name, key string) (string, error) {
	args := []string{"network", "get", name, key}
	if c.cli() {
		out, err := c.run(ctx, args...)
		return strings.TrimSpace(out), err
	}
	var value string
	err := c.do(ctx, args, func(s incusclient.InstanceServer) error {
		network, _, err := s.GetNetwork(name)
		if err != nil {
			return err
		}
		value = network.Config[key]
		return nil
	})
	return value, err
}

// NetworkLeases are the addresses a network's DHCP has handed out:
// `incus network list-leases name`.
func (c Client) NetworkLeases(ctx context.Context, name string) ([]string, error) {
	args := []string{"network", "list-leases", name, "--format", "csv", "--columns", "a"}
	if c.cli() {
		out, err := c.run(ctx, args...)
		return strings.Fields(out), err
	}
	var addrs []string
	err := c.do(ctx, args, func(s incusclient.InstanceServer) error {
		leases, err := s.GetNetworkLeases(name)
		for _, l := range leases {
			addrs = append(addrs, l.Address)
		}
		return err
	})
	return addrs, err
}

// SetNetworkConfig sets one configuration key of a network, and unsets it
// when value is "": `incus network set name key=value`. Incus restarts the
// network's dnsmasq when a key it reads changes.
func (c Client) SetNetworkConfig(ctx context.Context, name, key, value string) error {
	args := []string{"network", "set", name, key + "=" + value}
	return c.do(ctx, args, func(s incusclient.InstanceServer) error {
		network, etag, err := s.GetNetwork(name)
		if err != nil {
			return err
		}
		put := network.Writable()
		if put.Config == nil {
			put.Config = map[string]string{}
		}
		if value == "" {
			delete(put.Config, key)
		} else {
			put.Config[key] = value
		}
		return s.UpdateNetwork(name, put, etag)
	})
}

// Init makes an instance from an image, with the given profiles:
// `incus init image name --profile p...`. It always runs the incus command,
// which resolves image remotes ("images:debian/13") from the user's own
// configuration, the way the image build has always found its image.
func (c Client) Init(ctx context.Context, image, name string, profiles ...string) error {
	args := []string{"init", image, name}
	for _, p := range profiles {
		args = append(args, "--profile", p)
	}
	_, err := c.run(ctx, args...)
	return err
}

// ImportImage adds an image file to Incus' image store under alias: `incus
// image import file --alias alias`. Like Init it always runs the incus
// command, which uploads the file and works out its format.
func (c Client) ImportImage(ctx context.Context, file, alias string) error {
	_, err := c.run(ctx, "image", "import", file, "--alias", alias)
	return err
}

// DeleteImage removes an image from Incus' image store: `incus image delete
// alias`. Instances made from it keep working.
func (c Client) DeleteImage(ctx context.Context, alias string) error {
	_, err := c.run(ctx, "image", "delete", alias)
	return err
}

// Publish makes an image of a stopped instance or a snapshot, under alias:
// `incus publish ref --alias alias --compression compression`.
func (c Client) Publish(ctx context.Context, ref, alias, compression string) error {
	_, err := c.run(ctx, "publish", ref, "--alias", alias, "--compression", compression)
	return err
}

// ExportImage writes an image as one file into dir, which must exist: `incus
// image export alias dir`. Incus names the file after the image's fingerprint
// and compression.
func (c Client) ExportImage(ctx context.Context, alias, dir string) error {
	_, err := c.run(ctx, "image", "export", alias, dir)
	return err
}
