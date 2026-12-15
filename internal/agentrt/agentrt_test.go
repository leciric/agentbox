package agentrt_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
)

// bare is a runtime with no capability past Runtime's: the shape a machine
// with no Incus behind it has. None of its methods is called here.
type bare struct{ agentrt.Runtime }

func TestIncusHasEveryCapability(t *testing.T) {
	inc := agentrt.Incus{Client: incus.Client{Bin: "/usr/bin/incus"}}
	if got := agentrt.DevicesOf(inc); got != agentrt.Devices(inc) {
		t.Errorf("DevicesOf(Incus) = %#v, want the Incus itself", got)
	}
	if got := agentrt.SnapshotsOf(inc); got != agentrt.Snapshots(inc) {
		t.Errorf("SnapshotsOf(Incus) = %#v, want the Incus itself", got)
	}
	if got := agentrt.StorageOf(inc); got != agentrt.Storage(inc) {
		t.Errorf("StorageOf(Incus) = %#v, want the Incus itself", got)
	}
}

// TestAMissingCapabilityAnswersUnsupported: every call to the stand-in for a
// capability a runtime lacks fails, with an error that says which, rather than
// crashing on a nil.
func TestAMissingCapabilityAnswersUnsupported(t *testing.T) {
	ctx := context.Background()
	rt := bare{}
	devices, snapshots, storage := agentrt.DevicesOf(rt), agentrt.SnapshotsOf(rt), agentrt.StorageOf(rt)
	calls := map[string]struct {
		capability string
		err        error
	}{}
	call := func(name, capability string, err error) {
		calls[name] = struct {
			capability string
			err        error
		}{capability, err}
	}
	_, err := devices.Devices(ctx, "m")
	call("Devices", "devices", err)
	call("AddDevice", "devices", devices.AddDevice(ctx, "m", "d", "disk", "path=/x"))
	call("RemoveDevice", "devices", devices.RemoveDevice(ctx, "m", "d"))
	_, err = devices.Details(ctx, "m")
	call("Details", "devices", err)
	_, err = devices.Config(ctx, "m")
	call("Config", "devices", err)
	call("SetConfig", "devices", devices.SetConfig(ctx, "m", "k=v"))
	call("UnsetConfig", "devices", devices.UnsetConfig(ctx, "m", "k"))
	_, err = snapshots.Snapshots(ctx, "m")
	call("Snapshots", "snapshots", err)
	_, err = snapshots.HasSnapshot(ctx, "m", "s")
	call("HasSnapshot", "snapshots", err)
	call("CreateSnapshot", "snapshots", snapshots.CreateSnapshot(ctx, "m", "s"))
	call("RestoreSnapshot", "snapshots", snapshots.RestoreSnapshot(ctx, "m", "s"))
	call("DeleteSnapshot", "snapshots", snapshots.DeleteSnapshot(ctx, "m", "s"))
	call("Copy", "snapshots", snapshots.Copy(ctx, "m/s", "n"))
	_, err = storage.VolumeUsage(ctx, "default", "m")
	call("VolumeUsage", "storage", err)
	_, _, err = storage.PoolSpace(ctx, "default")
	call("PoolSpace", "storage", err)

	for name, c := range calls {
		if !errors.Is(c.err, agentrt.ErrUnsupported) || !errors.Is(c.err, errors.ErrUnsupported) {
			t.Errorf("%s = %v, want ErrUnsupported", name, c.err)
			continue
		}
		if want := "agents' machines here have no " + c.capability; c.err.Error() != want {
			t.Errorf("%s = %q, want %q", name, c.err, want)
		}
	}
}

// TestUnsupportedIsNotIncusFailing: an error from Incus itself is never taken
// for a missing capability, which callers skip quietly.
func TestUnsupportedIsNotIncusFailing(t *testing.T) {
	for _, err := range []error{incus.ErrNotFound, errors.New("incus: unsupported operation"), errors.ErrUnsupported} {
		if errors.Is(err, agentrt.ErrUnsupported) {
			t.Errorf("errors.Is(%v, ErrUnsupported) = true, want false", err)
		}
	}
}

func TestIncusOf(t *testing.T) {
	inc := incus.Client{Bin: "/usr/bin/incus"}
	for _, tc := range []struct {
		name string
		rt   agentrt.Runtime
		ok   bool
	}{
		{"Incus", agentrt.Incus{Client: inc}, true},
		{"*Incus", &agentrt.Incus{Client: inc}, true},
		{"nil *Incus", (*agentrt.Incus)(nil), false},
		{"another runtime", bare{}, false},
		{"none", nil, false},
	} {
		got, ok := agentrt.IncusOf(tc.rt)
		if ok != tc.ok || (ok && got.Bin != inc.Bin) {
			t.Errorf("IncusOf(%s) = %#v, %v; want ok %v", tc.name, got, ok, tc.ok)
		}
	}
}

func TestIncusUserArgs(t *testing.T) {
	inc := agentrt.Incus{Client: incus.Client{Bin: "/usr/bin/incus"}}
	want := []string{"/usr/bin/incus", "exec", "ab-x", "-t", "--", "runuser", "-l", "dev", "-c", "tmux attach"}
	if got := inc.UserArgs("ab-x", "dev", "tmux attach", true); !reflect.DeepEqual(got, want) {
		t.Errorf("UserArgs(tty) = %q, want %q", got, want)
	}
	want[3] = "-T"
	if got := inc.UserArgs("ab-x", "dev", "tmux attach", false); !reflect.DeepEqual(got, want) {
		t.Errorf("UserArgs(no tty) = %q, want %q", got, want)
	}
	if got := (agentrt.Incus{}).UserArgs("ab-x", "dev", "true", false)[0]; got != "incus" {
		t.Errorf("UserArgs()[0] with no Bin = %q, want incus", got)
	}
}

func TestIncusRootArgs(t *testing.T) {
	inc := agentrt.Incus{Client: incus.Client{Bin: "/usr/bin/incus"}}
	want := []string{"/usr/bin/incus", "exec", "ab-x", "-T", "--", "bash", "-c", "sshd -i"}
	if got := inc.RootArgs("ab-x", "sshd -i"); !reflect.DeepEqual(got, want) {
		t.Errorf("RootArgs = %q, want %q", got, want)
	}
}

// TestIncusUserStartFailsWithNoProc: a start that fails gives a nil *Proc, not
// one wrapping a nil incus.Proc, which a caller checking p != nil would use.
func TestIncusUserStartFailsWithNoProc(t *testing.T) {
	p, err := agentrt.Incus{Client: incus.Client{Bin: "/bin/false"}}.UserStart("ab-x", "dev", "true", nil)
	if err == nil || p != nil {
		t.Errorf("UserStart() = %v, %v; want nil and an error (the incus command can't stream)", p, err)
	}
}
