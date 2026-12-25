package agent_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
)

// How long Incus and a new machine took on a user's PC, from the trace of one
// create of 19.2 s, as timedIncus's delays. A proxy device's second is Incus's
// own (incus.Client.Edit).
const (
	tookCopy     = 100 * time.Millisecond
	tookEdit     = 40 * time.Millisecond
	tookProxy    = 1030 * time.Millisecond
	tookStart    = 250 * time.Millisecond
	tookBoot     = 950 * time.Millisecond
	tookPush     = 250 * time.Millisecond // the agentbox command, into the machine
	tookExec     = 15 * time.Millisecond
	tookDocker   = 1500 * time.Millisecond
	tookBrowser  = 2600 * time.Millisecond
	tookSnapshot = 100 * time.Millisecond
	tookMemory   = 1600 * time.Millisecond // searching the project's memory
	tookRemote   = 3900 * time.Millisecond // the remote's answer to git
)

// timedIncus stands in for Incus with its rules about time: each call takes as
// long as it did on a real PC, times scale; an instance's changes go one after
// another; adding a proxy device to a running one takes a second, and starting
// one that has proxies a second for each, in which nothing can run in it; and
// deleting an instance something still works on is a mistake, which it notes.
type timedIncus struct {
	agentrt.Runtime // what a create doesn't call
	scale           float64
	fail            func(call string) error // asked at each call, by what it says in calls

	mu       sync.Mutex
	began    time.Time
	machines map[string]*timedMachine
	calls    []timedCall
	mistakes []string
}

type timedMachine struct {
	changing sync.Mutex
	config   map[string]string
	devices  map[string]map[string]string
	status   string
	bootedAt time.Time
	busy     int // calls working on it now
	snaps    []string
}

type timedCall struct {
	what       string
	start, end time.Duration
}

func newTimedIncus(scale float64) *timedIncus {
	return &timedIncus{scale: scale, began: time.Now(), machines: map[string]*timedMachine{
		"ab-hello-stack-base": {status: "Stopped", config: map[string]string{}, devices: map[string]map[string]string{}, snaps: []string{"ready"}},
	}}
}

func (i *timedIncus) machine(name string) (*timedMachine, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if m := i.machines[strings.Split(name, "/")[0]]; m != nil {
		return m, nil
	}
	return nil, fmt.Errorf("%s: %w", name, agentrt.ErrNotFound)
}

// call is one call on the machine name, called what, that takes took.
func (i *timedIncus) call(ctx context.Context, name, what string, took time.Duration, do func(*timedMachine) error) error {
	m, err := i.machine(name)
	if err != nil {
		return err
	}
	i.mu.Lock()
	m.busy++
	start := time.Since(i.began)
	i.mu.Unlock()
	defer func() {
		i.mu.Lock()
		defer i.mu.Unlock()
		m.busy--
		i.calls = append(i.calls, timedCall{what, start, time.Since(i.began)})
	}()
	select {
	case <-time.After(time.Duration(float64(took) * i.scale)):
	case <-ctx.Done():
		return ctx.Err()
	}
	if i.fail != nil {
		if err := i.fail(what); err != nil {
			return err
		}
	}
	if do == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return do(m)
}

// inside is call for what runs in the machine, which Incus refuses until its
// start has ended.
func (i *timedIncus) inside(ctx context.Context, name, what string, took time.Duration) error {
	m, err := i.machine(name)
	if err != nil {
		return err
	}
	i.mu.Lock()
	status := m.status
	i.mu.Unlock()
	if status != "Running" {
		return fmt.Errorf("incus exec %s: Error: Instance is not running", name)
	}
	return i.call(ctx, name, what, took, nil)
}

func (i *timedIncus) Copy(ctx context.Context, source, name string) error {
	return i.call(ctx, source, "copy", tookCopy, func(from *timedMachine) error {
		i.machines[name] = &timedMachine{status: "Stopped", config: maps.Clone(from.config), devices: maps.Clone(from.devices)}
		return nil
	})
}

func (i *timedIncus) Start(ctx context.Context, name string) error {
	m, err := i.machine(name)
	if err != nil {
		return err
	}
	m.changing.Lock()
	defer m.changing.Unlock()
	took := tookStart
	for _, d := range m.devices {
		if d["type"] == "proxy" {
			took += tookProxy
		}
	}
	return i.call(ctx, name, "start", took, func(m *timedMachine) error {
		m.status, m.bootedAt = "Running", time.Now().Add(time.Duration(float64(tookBoot)*i.scale))
		return nil
	})
}

func (i *timedIncus) WaitReady(ctx context.Context, name string, _ time.Duration) (incus.Instance, error) {
	m, err := i.machine(name)
	if err != nil {
		return incus.Instance{}, err
	}
	i.mu.Lock()
	left := time.Until(m.bootedAt)
	i.mu.Unlock()
	if err := i.inside(ctx, name, "boot", time.Duration(float64(max(left, 0))/i.scale)); err != nil {
		return incus.Instance{}, err
	}
	return i.Instance(ctx, name)
}

func (i *timedIncus) Instance(_ context.Context, name string) (incus.Instance, error) {
	m, err := i.machine(name)
	if err != nil {
		return incus.Instance{}, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return incus.Instance{Name: name, Status: m.status, Config: maps.Clone(m.config), Devices: maps.Clone(m.devices)}, nil
}

func (i *timedIncus) Delete(ctx context.Context, name string) error {
	m, err := i.machine(name)
	if err != nil {
		return err
	}
	i.mu.Lock()
	if m.busy > 0 {
		i.mistakes = append(i.mistakes, fmt.Sprintf("%s was deleted while %d calls worked on it", name, m.busy))
	}
	i.mu.Unlock()
	return i.call(ctx, name, "delete", tookEdit, func(*timedMachine) error { delete(i.machines, name); return nil })
}

func (i *timedIncus) Edit(ctx context.Context, name string, edits ...incus.Edit) error {
	var changes [][]string
	for _, e := range edits {
		changes = append(changes, e.Command(name))
	}
	return i.change(ctx, name, changes...)
}

// change makes changes, each the arguments of an incus config command, in one
// call.
func (i *timedIncus) change(ctx context.Context, name string, changes ...[]string) error {
	m, err := i.machine(name)
	if err != nil {
		return err
	}
	m.changing.Lock()
	defer m.changing.Unlock()
	took, what := tookEdit, "edit"
	i.mu.Lock()
	for _, c := range changes {
		if c[1] == "device" && c[2] == "add" {
			what += " +" + c[4]
			if c[5] == "proxy" && m.status == "Running" {
				took += tookProxy
			}
		}
	}
	i.mu.Unlock()
	return i.call(ctx, name, what, took, func(m *timedMachine) error {
		for _, c := range changes {
			switch strings.Join(c[1:3], " ") {
			case "device add":
				if m.devices[c[4]] != nil {
					return errors.New("The device already exists")
				}
				d := map[string]string{"type": c[5]}
				for _, o := range c[6:] {
					k, v, _ := strings.Cut(o, "=")
					d[k] = v
				}
				m.devices[c[4]] = d
			case "device remove":
				delete(m.devices, c[4])
			}
			if c[1] == "set" {
				for _, pair := range c[3:] {
					k, v, _ := strings.Cut(pair, "=")
					m.config[k] = v
				}
			}
		}
		return nil
	})
}

func (i *timedIncus) AddDevice(ctx context.Context, name, device, kind string, options ...string) error {
	return i.change(ctx, name, append([]string{"config", "device", "add", name, device, kind}, options...))
}
func (i *timedIncus) RemoveDevice(ctx context.Context, name, device string) error {
	return i.change(ctx, name, []string{"config", "device", "remove", name, device})
}
func (i *timedIncus) SetConfig(ctx context.Context, name string, pairs ...string) error {
	return i.change(ctx, name, append([]string{"config", "set", name}, pairs...))
}
func (i *timedIncus) UnsetConfig(ctx context.Context, name, key string) error {
	return i.change(ctx, name, []string{"config", "unset", name, key})
}
func (i *timedIncus) Devices(ctx context.Context, name string) (map[string]map[string]string, error) {
	inst, err := i.Instance(ctx, name)
	return inst.Devices, err
}
func (i *timedIncus) Config(ctx context.Context, name string) (map[string]string, error) {
	inst, err := i.Instance(ctx, name)
	return inst.Config, err
}
func (i *timedIncus) Details(ctx context.Context, name string) (incus.Details, error) {
	inst, err := i.Instance(ctx, name)
	return incus.Details{Config: inst.Config, Devices: inst.Devices}, err
}

func (i *timedIncus) Exec(ctx context.Context, name string, command ...string) (string, error) {
	all, took := strings.Join(command, " "), tookExec
	what := "exec " + strings.Join(command[:min(len(command), 2)], " ")
	if strings.Contains(all, "docker-idle") {
		what, took = "exec docker on demand", tookDocker
	}
	return "", i.inside(ctx, name, what, took)
}
func (i *timedIncus) ExecInput(ctx context.Context, _ io.Reader, name string, command ...string) (string, error) {
	return i.Exec(ctx, name, command...)
}
func (i *timedIncus) UserExec(ctx context.Context, name, _, command string, _ io.Reader, _, _ io.Writer) error {
	what, took := "run "+strings.SplitN(command, "\n", 2)[0], tookExec
	if strings.HasSuffix(command, " start") {
		what, took = "browser start", tookBrowser
	}
	return i.inside(ctx, name, what, took)
}
func (i *timedIncus) WriteFile(ctx context.Context, name, path string, _ []byte, _, _ int, _ os.FileMode) error {
	return i.inside(ctx, name, "write "+path, tookExec)
}
func (i *timedIncus) PushFile(ctx context.Context, _, name, file string, _ os.FileMode) error {
	return i.inside(ctx, name, "push "+file, tookPush)
}

func (i *timedIncus) Snapshots(context.Context, string) ([]incus.Snapshot, error) { return nil, nil }
func (i *timedIncus) HasSnapshot(_ context.Context, name, snapshot string) (bool, error) {
	return name == "ab-hello-stack-base" && snapshot == "ready", nil
}
func (i *timedIncus) CreateSnapshot(ctx context.Context, name, snapshot string) error {
	return i.call(ctx, name, "snapshot", tookSnapshot, func(m *timedMachine) error { m.snaps = append(m.snaps, snapshot); return nil })
}
func (i *timedIncus) RestoreSnapshot(context.Context, string, string) error { return nil }
func (i *timedIncus) DeleteSnapshot(context.Context, string, string) error  { return nil }

// did is the calls whose what starts with prefix, in the order they ended.
func (i *timedIncus) did(prefix string) []timedCall {
	i.mu.Lock()
	defer i.mu.Unlock()
	var out []timedCall
	for _, c := range i.calls {
		if strings.HasPrefix(c.what, prefix) {
			out = append(out, c)
		}
	}
	return out
}

// one is the only such call.
func (i *timedIncus) one(t *testing.T, prefix string) timedCall {
	t.Helper()
	got := i.did(prefix)
	if len(got) != 1 {
		t.Fatalf("%d calls %q, want 1; all of them:\n%+v", len(got), prefix, i.did(""))
	}
	return got[0]
}

func (c timedCall) during(o timedCall) bool { return c.start < o.end && o.start < c.end }
