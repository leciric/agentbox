// Package incus drives Incus for the daemon.
//
// It talks to Incus' REST API over the local unix socket, through Incus' own
// Go client: what the incus command does, without starting one per call. Each
// operation still knows the command it stands for, which is what its errors
// name, so they read as they did when AgentBox shelled out, and what runs
// instead when Bin is set — how tests stand a shell script in for Incus.
//
// A few things stay on the command line, where a process is what the caller
// wants: an interactive shell (ShellCommand in internal/agent, with its
// terminal handling), a long-lived pipe to an agent's ACP adapter, the image
// build's scripts, whose output streams into its log, and Init, which reads
// the user's image remotes. Command and Path are for those.
package incus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"time"

	incusclient "github.com/lxc/incus/v7/client"
	"github.com/lxc/incus/v7/shared/api"
	"golang.org/x/sync/errgroup"

	"agentbox/internal/trace"
)

var ErrNotFound = errors.New("instance not found")

type Client struct {
	// Bin is the incus binary. When it's set, every operation runs it with the
	// arguments the operation stands for, instead of calling the API: tests set
	// it to a fake. Command and Path use "incus" when it's empty.
	Bin string
	// Health, when set, is what the daemon's watch found of Incus: while it
	// says Incus isn't answering, every call fails at once (health.go).
	// Copies of the Client share it.
	Health *Health
	// Absent, when set, says why this machine has no Incus at all (an
	// AgentBox server, whose every agent runs on a pool): every call fails
	// at once with ErrAbsent and this, rather than looking for an incus
	// command or socket. Unlike Health, nothing clears it.
	Absent string
}

func (c Client) Path() string {
	if c.Bin == "" {
		return "incus"
	}
	return c.Bin
}

// cli reports whether operations run the incus binary instead of the API.
func (c Client) cli() bool { return c.Bin != "" }

// Command prepares an incus command without running it.
func (c Client) Command(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, c.Path(), args...)
}

// run runs incus and returns its stdout. Errors carry incus' own message.
func (c Client) run(ctx context.Context, args ...string) (string, error) {
	return c.runInput(ctx, nil, args...)
}

func (c Client) runInput(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	if err := c.notAnsweringErr(); err != nil {
		return "", c.fail(args, err)
	}
	if mutates(args) {
		// Before and after: a listing started meanwhile must not be kept.
		invalidateListings()
		defer invalidateListings()
	}
	return c.runUnchecked(ctx, stdin, args...)
}

// runUnchecked is runInput whatever Health says: the watch's own probe.
func (c Client) runUnchecked(ctx context.Context, stdin io.Reader, args ...string) (out string, err error) {
	_, span := startSpan(ctx, args)
	defer func() { span.End(err) }()
	cmd := c.Command(ctx, args...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimPrefix(strings.TrimSpace(stderr.String()), "Error: ")
		if msg == "" {
			// Keep the error itself, so callers can tell that incus isn't installed.
			return stdout.String(), fmt.Errorf("incus %s: %w", strings.Join(args, " "), err)
		}
		return stdout.String(), fmt.Errorf("incus %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

// startSpan starts the span of an Incus call: named after what it does
// ("incus start"), with what it does it to, never the rest of its arguments,
// which may carry an exec's environment.
func startSpan(ctx context.Context, args []string) (context.Context, *trace.Live) {
	if trace.Default() == nil || len(args) == 0 {
		return ctx, nil
	}
	name, target, device := args[0], "", ""
	switch {
	case args[0] == "config" && len(args) > 4 && args[1] == "device":
		// "incus config device add", and to which machine and device: never
		// the device's options, nor a key's value.
		name, target, device = strings.Join(args[:3], " "), args[3], args[4]
	case args[0] == "config" && len(args) > 2:
		name, target = strings.Join(args[:2], " "), args[2]
	case len(args) > 1 && !strings.HasPrefix(args[1], "-"):
		target = args[1]
	}
	ctx, span := trace.Start(ctx, "incus "+name)
	if target != "" {
		span.Set("target", target)
	}
	if device != "" {
		span.Set("device", device)
	}
	return ctx, span
}

// query runs `incus query path` and decodes its JSON into v; what names what
// was read, when it can't be parsed.
func (c Client) query(ctx context.Context, path string, v any, what string) error {
	out, err := c.run(ctx, "query", path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		return fmt.Errorf("parsing %s: %w", what, err)
	}
	return nil
}

// Ping checks that Incus answers: the incus command is installed, since
// terminals and the image build still run it, and the daemon's API answers
// this process. It is what `incus query /1.0` checked, and fails the same way.
func (c Client) Ping(ctx context.Context) error {
	args := []string{"query", "/1.0"}
	if err := c.notAnsweringErr(); err != nil {
		return c.fail(args, err)
	}
	if c.cli() {
		_, err := c.runUnchecked(ctx, nil, args...)
		return err
	}
	if _, err := exec.LookPath(c.Path()); err != nil {
		return c.fail(args, err)
	}
	return c.do(ctx, args, func(s incusclient.InstanceServer) error {
		_, _, err := s.GetServer()
		return err
	})
}

type Instance struct {
	Name   string `json:"name"`
	Status string `json:"status"` // Running, Stopped, Frozen, ...
	// State is nil for a stopped instance listed by Instances: it has none.
	State *InstanceState `json:"state"`
	// Config is what was set on the instance itself; ExpandedConfig adds what
	// its profiles contribute, and so is what Incus actually applies. Both
	// come back from `incus list --format json` at no extra cost.
	Config         map[string]string `json:"config"`
	ExpandedConfig map[string]string `json:"expanded_config"`
	// Devices are the instance's own devices, without its profiles'.
	Devices map[string]map[string]string `json:"devices"`
	// LastUsedAt is when the instance was last started.
	LastUsedAt time.Time `json:"last_used_at"`
	// Unreachable is never Incus's: it marks a pool's machine whose hub
	// can't be reached, or doesn't say, so Status is what it last was
	// ("Unknown" when nothing said). It says nothing of whether it runs.
	Unreachable bool `json:"-"`
}

type InstanceState struct {
	Network map[string]Network `json:"network"`
	CPU     struct {
		Usage int64 `json:"usage"` // nanoseconds of CPU time
	} `json:"cpu"`
	Memory struct {
		Usage int64 `json:"usage"` // bytes
	} `json:"memory"`
	Processes int64 `json:"processes"`
}

// Network is one of an instance's network interfaces.
type Network struct {
	Addresses []Address `json:"addresses"`
}

type Address struct {
	Family  string `json:"family"`
	Address string `json:"address"`
}

type Snapshot struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// IPv4 returns the instance's address on eth0, or "".
func (i Instance) IPv4() string {
	if i.State == nil {
		return ""
	}
	for _, addr := range i.State.Network["eth0"].Addresses {
		if addr.Family == "inet" {
			return addr.Address
		}
	}
	return ""
}

// Instances lists every instance with its state, in Incus' own order, as
// `incus list --format json` does. With Light's ctx, without their state,
// configuration or devices.
func (c Client) Instances(ctx context.Context) ([]Instance, error) {
	if c.Absent != "" {
		// No Incus has no machines: what lists every runtime's (Placed)
		// lists the others'.
		return nil, nil
	}
	if ctx.Value(lightKey{}) != nil && !c.cli() {
		list, err := c.fastList(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]Instance, len(list))
		for i, inst := range list {
			out[i] = Instance{Name: inst.Name, Status: inst.Status, LastUsedAt: inst.LastUsedAt}
		}
		return out, nil
	}
	v, err := cachedListing(ctx, listKey{bin: c.Bin}, func(ctx context.Context) (any, error) {
		return c.listInstances(ctx)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(v.([]Instance)), nil
}

func (c Client) listInstances(ctx context.Context) ([]Instance, error) {
	args := []string{"list", "--format", "json"}
	if c.cli() {
		out, err := c.run(ctx, args...)
		if err != nil {
			return nil, err
		}
		var instances []Instance
		if err := json.Unmarshal([]byte(out), &instances); err != nil {
			return nil, fmt.Errorf("parsing incus list: %w", err)
		}
		return instances, nil
	}
	// Asked for all of it at once (recursion=2), Incus gathers the state of
	// stopped instances too, which is empty, and runs `btrfs qgroup show` for
	// each: with 3 of 48 running, 270 ms of CPU a listing, and 47 this way.
	var instances []Instance
	err := c.do(ctx, args, func(s incusclient.InstanceServer) error {
		if err := getFrom(s, "/instances?recursion=1", &instances); err != nil {
			return err
		}
		var g errgroup.Group
		g.SetLimit(listStates)
		for i := range instances {
			inst := &instances[i]
			if inst.Status == "Stopped" {
				continue
			}
			g.Go(func() error {
				var st InstanceState
				err := getFrom(s, "/instances/"+url.PathEscape(inst.Name)+"/state", &st)
				if err == nil {
					inst.State = &st
				} else if !api.StatusErrorCheck(err) {
					return err // Incus is gone, not this instance's state
				}
				// One whose state Incus can't tell (deleted since, or broken)
				// is listed without it, rather than hiding all the others.
				return ctx.Err()
			})
		}
		return g.Wait()
	})
	if err != nil {
		return nil, err
	}
	return instances, nil
}

// listStates is how many instances' states a listing asks Incus for at once.
const listStates = 8

// Statuses is every instance's status (Running, Stopped, Frozen...), by
// name: Instances without each one's state, which Incus has to gather from
// the kernel for every instance and which is most of what a listing costs it
// and the daemon. For loops that only ask what runs (DiskWriters).
func (c Client) Statuses(ctx context.Context) (map[string]string, error) {
	if c.Absent != "" {
		return map[string]string{}, nil
	}
	out := map[string]string{}
	list, err := c.fastList(ctx)
	for _, inst := range list {
		out[inst.Name] = inst.Status
	}
	return out, err
}

// Started is when each running instance was last started, by name: what tells
// one start of a machine from the next. As cheap as Statuses.
func (c Client) Started(ctx context.Context) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	if c.Absent != "" {
		return out, nil
	}
	list, err := c.fastList(ctx)
	for _, inst := range list {
		if inst.Status == "Running" {
			out[inst.Name] = inst.LastUsedAt
		}
	}
	return out, err
}

// fastInstance is what a listing without the instances' state is read for.
type fastInstance struct {
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	LastUsedAt time.Time `json:"last_used_at"`
}

// fastList lists the instances without their state. Callers share the
// answer: it is not to be changed.
func (c Client) fastList(ctx context.Context) ([]fastInstance, error) {
	if c.cli() {
		instances, err := c.Instances(ctx)
		out := make([]fastInstance, 0, len(instances))
		for _, inst := range instances {
			out = append(out, fastInstance{inst.Name, inst.Status, inst.LastUsedAt})
		}
		return out, err
	}
	// A full listing says all of it: while an app is connected the daemon
	// takes one every two seconds (watch), and each was followed by one of
	// these from another loop.
	if full, ok := storedListing(ctx, listKey{bin: c.Bin}); ok {
		instances := full.([]Instance)
		out := make([]fastInstance, len(instances))
		for i, inst := range instances {
			out[i] = fastInstance{inst.Name, inst.Status, inst.LastUsedAt}
		}
		return out, nil
	}
	v, err := cachedListing(ctx, listKey{fast: true}, func(ctx context.Context) (any, error) {
		var list []fastInstance
		err := c.get(ctx, []string{"list", "--format", "json", "--fast"}, "/instances?recursion=1", &list)
		return list, err
	})
	if err != nil {
		return nil, err
	}
	return v.([]fastInstance), nil
}

// Instance returns one instance with its state, or ErrNotFound.
func (c Client) Instance(ctx context.Context, name string) (Instance, error) {
	if err := c.notAnsweringErr(); err != nil && c.Absent != "" {
		// Instances answers none, which would read as "not found".
		return Instance{}, c.fail([]string{"list", name}, err)
	}
	if !c.cli() {
		var inst Instance
		err := c.get(ctx, []string{"list", "--format", "json"}, "/instances/"+url.PathEscape(name)+"?recursion=1", &inst)
		if isNotFound(err) {
			return Instance{}, errNotFound(name, err)
		}
		return inst, err
	}
	instances, err := c.Instances(ctx)
	if err != nil {
		return Instance{}, err
	}
	for _, inst := range instances {
		if inst.Name == name {
			return inst, nil
		}
	}
	return Instance{}, fmt.Errorf("%s: %w", name, ErrNotFound)
}

// HasSnapshot reports whether an instance exists and has the named snapshot.
func (c Client) HasSnapshot(ctx context.Context, instance, snapshot string) (bool, error) {
	path := "/1.0/instances/" + instance + "/snapshots"
	var names []string
	var err error
	if c.cli() {
		var urls []string
		err = c.query(ctx, path, &urls, "snapshots of "+instance)
		for _, u := range urls {
			names = append(names, strings.TrimPrefix(u, path+"/"))
		}
	} else {
		err = c.do(ctx, []string{"query", path}, func(s incusclient.InstanceServer) (err error) {
			names, err = s.GetInstanceSnapshotNames(instance)
			return err
		})
	}
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return false, nil
		}
		return false, err
	}
	return slices.Contains(names, snapshot), nil
}

// Snapshots lists an instance's snapshots, oldest first.
func (c Client) Snapshots(ctx context.Context, instance string) ([]Snapshot, error) {
	path := "/1.0/instances/" + instance + "/snapshots?recursion=1"
	var snapshots []Snapshot
	if c.cli() {
		if err := c.query(ctx, path, &snapshots, "snapshots of "+instance); err != nil {
			return nil, err
		}
	} else {
		err := c.do(ctx, []string{"query", path}, func(s incusclient.InstanceServer) error {
			all, err := s.GetInstanceSnapshots(instance)
			for _, snap := range all {
				snapshots = append(snapshots, Snapshot{Name: snap.Name, CreatedAt: snap.CreatedAt})
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(snapshots, func(a, b Snapshot) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return snapshots, nil
}

// Details is what an instance is configured with, on the instance itself
// rather than through its profiles.
type Details struct {
	Config         map[string]string            `json:"config"`
	ExpandedConfig map[string]string            `json:"expanded_config"`
	Devices        map[string]map[string]string `json:"devices"`
}

// Details reads an instance's own configuration and devices in one query, for
// callers that want both: build and SaveBase each look at the devices a copy
// brought along and at the limits baked into it. instance may also be one of
// its snapshots, "instance/snapshot": what a copy made from it would start
// with.
func (c Client) Details(ctx context.Context, instance string) (Details, error) {
	path := "/1.0/instances/" + instance
	name, snapshot, isSnapshot := strings.Cut(instance, "/")
	if isSnapshot {
		path = "/1.0/instances/" + name + "/snapshots/" + snapshot
	}
	args := []string{"query", path}
	if !c.cli() {
		var d Details
		s, err := c.server(ctx)
		switch {
		case err != nil:
		case isSnapshot:
			var snap *api.InstanceSnapshot
			if snap, _, err = s.GetInstanceSnapshot(name, snapshot); err == nil {
				d = Details{Config: snap.Config, ExpandedConfig: snap.ExpandedConfig, Devices: snap.Devices}
			}
		default:
			var inst *api.Instance
			if inst, _, err = s.GetInstance(instance); err == nil {
				d = Details{Config: inst.Config, ExpandedConfig: inst.ExpandedConfig, Devices: inst.Devices}
			}
		}
		if isNotFound(err) {
			return Details{}, errNotFound(instance, err)
		}
		return d, c.fail(args, err)
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return Details{}, fmt.Errorf("%s: %w", instance, ErrNotFound)
		}
		return Details{}, err
	}
	var d Details
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		return Details{}, fmt.Errorf("parsing %s: %w", instance, err)
	}
	return d, nil
}

// Config returns an instance's own configuration keys (not those from profiles).
func (c Client) Config(ctx context.Context, instance string) (map[string]string, error) {
	d, err := c.Details(ctx, instance)
	return d.Config, err
}

// Devices returns the devices configured on the instance itself (not those from profiles).
func (c Client) Devices(ctx context.Context, instance string) (map[string]map[string]string, error) {
	d, err := c.Details(ctx, instance)
	return d.Devices, err
}

// PoolSpace returns the used and total bytes of a storage pool.
func (c Client) PoolSpace(ctx context.Context, pool string) (used, total int64, err error) {
	path := "/1.0/storage-pools/" + pool + "/resources"
	if !c.cli() {
		err = c.do(ctx, []string{"query", path}, func(s incusclient.InstanceServer) error {
			r, err := s.GetStoragePoolResources(pool)
			if err == nil {
				used, total = int64(r.Space.Used), int64(r.Space.Total)
			}
			return err
		})
		return used, total, err
	}
	var r struct {
		Space struct{ Used, Total int64 }
	}
	if err := c.query(ctx, path, &r, "pool "+pool); err != nil {
		return 0, 0, err
	}
	return r.Space.Used, r.Space.Total, nil
}

// PoolDriver returns a storage pool's driver, e.g. "btrfs", "zfs" or "dir".
func (c Client) PoolDriver(ctx context.Context, pool string) (string, error) {
	path := "/1.0/storage-pools/" + pool
	if !c.cli() {
		var driver string
		err := c.do(ctx, []string{"query", path}, func(s incusclient.InstanceServer) error {
			p, _, err := s.GetStoragePool(pool)
			if err == nil {
				driver = p.Driver
			}
			return err
		})
		return driver, err
	}
	var r struct{ Driver string }
	if err := c.query(ctx, path, &r, "pool "+pool); err != nil {
		return "", err
	}
	return r.Driver, nil
}

// VolumeUsage returns the bytes an instance's own storage volume uses on the
// pool. Unlike Instances' State.Memory/CPU, this comes from the volume itself
// rather than the running instance, so it works for a stopped instance too —
// a saved base, most of the time.
func (c Client) VolumeUsage(ctx context.Context, pool, instance string) (int64, error) {
	path := "/1.0/storage-pools/" + pool + "/volumes/container/" + instance + "/state"
	if !c.cli() {
		var used int64
		err := c.do(ctx, []string{"query", path}, func(s incusclient.InstanceServer) error {
			st, err := s.GetStoragePoolVolumeState(pool, "container", instance)
			if err == nil && st.Usage != nil {
				used = int64(st.Usage.Used)
			}
			return err
		})
		return used, err
	}
	var r struct {
		Usage struct {
			Used int64 `json:"used"`
		} `json:"usage"`
	}
	if err := c.query(ctx, path, &r, "volume state of "+instance); err != nil {
		return 0, err
	}
	return r.Usage.Used, nil
}

// WaitReady waits for an instance to finish booting and get an IPv4 address.
func (c Client) WaitReady(ctx context.Context, name string, timeout time.Duration) (Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Fails for a "degraded" system too, which is fine for agents.
	_, _ = c.Exec(ctx, name, "systemctl", "is-system-running", "--wait")
	// The address is usually there by now or a moment later: a whole second
	// between looks would often be most of the wait.
	for pause := 50 * time.Millisecond; ; pause = min(pause*2, time.Second) {
		inst, err := c.Instance(ctx, name)
		if err == nil && inst.IPv4() != "" {
			return inst, nil
		}
		// A container whose init died won't get an address however long it's
		// waited for: say so at once, with what it printed on the way down.
		if err == nil && (inst.Status == "Stopped" || inst.Status == "Error") {
			return inst, c.stoppedError(name, inst.Status)
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return inst, fmt.Errorf("%s did not get an IPv4 address within %s", name, timeout)
			}
			return inst, ctx.Err()
		case <-time.After(pause):
		}
	}
}

// stoppedError is an instance that stopped while it was starting, with the end
// of its console log, which is where its init says why.
func (c Client) stoppedError(name, status string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	msg := fmt.Sprintf("%s stopped while it was starting (%s)", name, strings.ToLower(status))
	log, err := c.ConsoleLog(ctx, name)
	if err != nil {
		return fmt.Errorf("%s, and its console log can't be read: %w", msg, err)
	}
	if tail := lastLines(log, consoleTail); tail != "" {
		return fmt.Errorf("%s; the end of its console log:\n%s", msg, tail)
	}
	return errors.New(msg + ", with nothing in its console log")
}

// consoleTail is how many lines of a console log an error carries.
const consoleTail = 25

// ConsoleLog is what an instance printed on its console: `incus console
// --show-log`, which for a container is its init's output.
func (c Client) ConsoleLog(ctx context.Context, name string) (string, error) {
	if c.cli() {
		return c.run(ctx, "console", name, "--show-log")
	}
	var log []byte
	err := c.do(ctx, []string{"console", name, "--show-log"}, func(s incusclient.InstanceServer) error {
		r, err := s.GetInstanceConsoleLog(name, &incusclient.InstanceConsoleLogArgs{})
		if err != nil {
			return err
		}
		defer func() { _ = r.Close() }()
		log, err = io.ReadAll(io.LimitReader(r, 1<<20))
		return err
	})
	return string(log), err
}

// lastLines is s's last n non-blank lines.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
