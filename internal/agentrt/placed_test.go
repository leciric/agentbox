package agentrt_test

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
	"agentbox/internal/runnerapi"
)

// site is a runtime that records which calls reached it. Only the methods
// below are implemented; any other call panics on the nil Runtime.
type site struct {
	agentrt.Runtime
	id      string
	own     map[string]bool
	calls   []string
	failing error
}

func (s *site) note(c string) { s.calls = append(s.calls, c) }

func (s *site) Has(name string) bool { return s.own[name] }
func (s *site) Instance(_ context.Context, name string) (incus.Instance, error) {
	s.note("Instance " + name)
	return incus.Instance{Name: name}, nil
}
func (s *site) Instances(context.Context) ([]incus.Instance, error) {
	return []incus.Instance{{Name: s.id}}, s.failing
}
func (s *site) Statuses(context.Context) (map[string]string, error) {
	if s.failing != nil {
		return nil, s.failing
	}
	return map[string]string{s.id: "Running"}, nil
}
func (s *site) Start(_ context.Context, name string) error { s.note("Start " + name); return nil }
func (s *site) Exec(_ context.Context, name string, c ...string) (string, error) {
	s.note("Exec " + name)
	return s.id, nil
}
func (s *site) Devices(_ context.Context, name string) (map[string]map[string]string, error) {
	s.note("Devices " + name)
	return nil, nil
}
func (s *site) HasSnapshot(_ context.Context, name, snap string) (bool, error) {
	s.note("HasSnapshot " + name)
	return true, nil
}
func (s *site) Copy(_ context.Context, source, name string) error {
	s.note("Copy " + source + ">" + name)
	return nil
}
func (s *site) VolumeUsage(_ context.Context, pool, name string) (int64, error) {
	s.note("VolumeUsage " + name)
	return 42, nil
}
func (s *site) AddDevice(context.Context, string, string, string, ...string) error { return nil }
func (s *site) RemoveDevice(context.Context, string, string) error                 { return nil }
func (s *site) Edit(context.Context, string, ...incus.Edit) error                  { return nil }
func (s *site) Details(context.Context, string) (incus.Details, error)             { return incus.Details{}, nil }
func (s *site) Config(context.Context, string) (map[string]string, error)          { return nil, nil }
func (s *site) SetConfig(context.Context, string, ...string) error                 { return nil }
func (s *site) UnsetConfig(context.Context, string, string) error                  { return nil }
func (s *site) Snapshots(context.Context, string) ([]incus.Snapshot, error)        { return nil, nil }
func (s *site) CreateSnapshot(context.Context, string, string) error               { return nil }
func (s *site) RestoreSnapshot(context.Context, string, string) error              { return nil }
func (s *site) DeleteSnapshot(context.Context, string, string) error               { return nil }
func (s *site) PoolSpace(context.Context, string) (int64, int64, error)            { return 0, 0, nil }
func (s *site) DialPort(context.Context, string, int) (net.Conn, error)            { return nil, nil }
func (s *site) ServeSocket(context.Context, string, string, func() (net.Conn, error)) error {
	return nil
}
func (s *site) Usage(context.Context, string, time.Duration) (runnerapi.Usage, error) {
	return runnerapi.Usage{Processes: 3}, nil
}

// bareSite has Runtime's methods only (no Devices, Snapshots or Storage).
type bareSite struct {
	agentrt.Runtime
	own map[string]bool
}

func (b bareSite) Has(name string) bool { return b.own[name] }
func (b bareSite) Instances(context.Context) ([]incus.Instance, error) {
	return []incus.Instance{{Name: "pod"}}, nil
}
func (b bareSite) Statuses(context.Context) (map[string]string, error) {
	return map[string]string{"pod": "Running"}, nil
}

func newPlaced() (agentrt.Placed, *site, *site) {
	local := &site{id: "local"}
	remote := &site{id: "remote", own: map[string]bool{"pod": true}}
	return agentrt.Placed{Local: local, Remote: remote}, local, remote
}

func TestPlacedRoutesAMachineToItsOwnRuntime(t *testing.T) {
	t.Parallel()
	p, local, remote := newPlaced()
	ctx := context.Background()
	if out, _ := p.Exec(ctx, "pod", "ls"); out != "remote" {
		t.Errorf("a pool machine ran on %q", out)
	}
	if out, _ := p.Exec(ctx, "box", "ls"); out != "local" {
		t.Errorf("a local machine ran on %q", out)
	}
	_ = p.Start(ctx, "pod")
	_ = p.Start(ctx, "box")
	if _, err := p.Instance(ctx, "pod"); err != nil {
		t.Fatal(err)
	}
	if got := remote.calls; len(got) != 3 || got[1] != "Start pod" || got[2] != "Instance pod" {
		t.Errorf("remote calls = %v", got)
	}
	if got := local.calls; len(got) != 2 || got[1] != "Start box" {
		t.Errorf("local calls = %v", got)
	}
}

func TestPlacedWithoutRemoteIsLocal(t *testing.T) {
	t.Parallel()
	local := &site{id: "local"}
	p := agentrt.Placed{Local: local}
	if out, _ := p.Exec(context.Background(), "pod", "ls"); out != "local" {
		t.Errorf("ran on %q", out)
	}
	if agentrt.IsRemote(p, "pod") {
		t.Error("IsRemote with no Remote")
	}
	if got, _ := p.Instances(context.Background()); len(got) != 1 {
		t.Errorf("Instances = %v", got)
	}
	if got, err := p.Statuses(context.Background()); err != nil || got["local"] != "Running" {
		t.Errorf("Statuses = %v %v", got, err)
	}
}

func TestPlacedListsBothRuntimes(t *testing.T) {
	t.Parallel()
	p, _, _ := newPlaced()
	ctx := context.Background()
	ins, err := p.Instances(ctx)
	if err != nil || len(ins) != 2 || ins[0].Name != "local" || ins[1].Name != "remote" {
		t.Errorf("Instances = %v %v", ins, err)
	}
	st, err := p.Statuses(ctx)
	if err != nil || len(st) != 2 {
		t.Errorf("Statuses = %v %v", st, err)
	}
}

// Local's machines are listed whatever becomes of Remote; Local failing fails
// the listing, since a partial one would make its machines look gone, which
// for Remote's whoever knows them to be Remote's tells apart.
func TestPlacedListsLocalWithoutRemote(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	ctx := context.Background()
	p, local, remote := newPlaced()
	remote.failing = boom
	if insts, err := p.Instances(ctx); err != nil || len(insts) != 1 || insts[0].Name != "local" {
		t.Errorf("remote down: Instances = %v, %v; want local's", insts, err)
	}
	if st, err := p.Statuses(ctx); err != nil || len(st) != 1 || st["local"] != "Running" {
		t.Errorf("remote down: Statuses = %v, %v; want local's", st, err)
	}
	remote.failing, local.failing = nil, boom
	if _, err := p.Instances(ctx); !errors.Is(err, boom) {
		t.Errorf("local down: Instances err = %v", err)
	}
	if st, err := p.Statuses(ctx); !errors.Is(err, boom) || len(st) != 0 {
		t.Errorf("local down: Statuses = %v %v", st, err)
	}
}

func TestPlacedCapabilitiesFollowTheMachine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// The remote has devices and snapshots here, so routing, not support, is tested.
	p, local, remote := newPlaced()
	_, _ = p.Devices(ctx, "pod")
	_, _ = p.Devices(ctx, "box")
	_, _ = p.HasSnapshot(ctx, "pod", "s")
	if len(remote.calls) != 2 || len(local.calls) != 1 {
		t.Errorf("remote %v, local %v", remote.calls, local.calls)
	}
	// Copy is always Local's.
	if err := p.Copy(ctx, "a", "pod"); err != nil || local.calls[len(local.calls)-1] != "Copy a>pod" {
		t.Errorf("Copy: %v %v", err, local.calls)
	}
	// Storage: Local's volume answers, a pool machine has no disk here.
	if n, err := p.VolumeUsage(ctx, "default", "box"); err != nil || n != 42 {
		t.Errorf("VolumeUsage local = %d %v", n, err)
	}
	if _, err := p.VolumeUsage(ctx, "default", "pod"); !errors.Is(err, agentrt.ErrUnsupported) {
		t.Errorf("VolumeUsage remote = %v", err)
	}
}

func TestPlacedRemoteWithoutCapabilitiesAnswersUnsupported(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := agentrt.Placed{Local: &site{id: "local"}, Remote: bareSite{own: map[string]bool{"pod": true}}}
	if _, err := p.Devices(ctx, "pod"); !errors.Is(err, agentrt.ErrUnsupported) {
		t.Errorf("Devices = %v", err)
	}
	if _, err := p.HasSnapshot(ctx, "pod", "s"); !errors.Is(err, agentrt.ErrUnsupported) {
		t.Errorf("HasSnapshot = %v", err)
	}
	if err := p.SetConfig(ctx, "pod", "k", "v"); !errors.Is(err, agentrt.ErrUnsupported) {
		t.Errorf("SetConfig = %v", err)
	}
	// The local machine on the same Placed still works.
	if _, err := p.Devices(ctx, "box"); err != nil {
		t.Errorf("local Devices = %v", err)
	}
}

func TestPortsOfAndIsRemote(t *testing.T) {
	t.Parallel()
	p, _, _ := newPlaced()
	if !agentrt.IsRemote(p, "pod") || agentrt.IsRemote(p, "box") {
		t.Error("IsRemote wrong")
	}
	if agentrt.IsRemote(&site{}, "pod") {
		t.Error("a bare runtime has no remote machines")
	}
	if _, ok := agentrt.PortsOf(p, "pod"); !ok {
		t.Error("a pool machine has Ports")
	}
	// bare has no ports; Local's machines are reached by devices.
	q := agentrt.Placed{Local: bare{}, Remote: &site{own: map[string]bool{"pod": true}}}
	if _, ok := agentrt.PortsOf(q, "box"); ok {
		t.Error("a local machine of a runtime without Ports has Ports")
	}
	if _, ok := agentrt.PortsOf(bare{}, "x"); ok {
		t.Error("bare has Ports")
	}
}

func TestReportedOf(t *testing.T) {
	t.Parallel()
	remote := &site{own: map[string]bool{"pod": true}}
	if r := agentrt.ReportedOf(agentrt.Placed{Local: bare{}, Remote: remote}); r == nil || !r.Has("pod") {
		t.Errorf("Placed reports through its Remote: %v", r)
	} else if u, err := r.Usage(context.Background(), "pod", time.Second); err != nil || u.Processes != 3 {
		t.Errorf("Usage = %+v %v", u, err)
	}
	if r := agentrt.ReportedOf(remote); r == nil {
		t.Error("a Reported runtime is its own")
	}
	if r := agentrt.ReportedOf(agentrt.Placed{Local: remote, Remote: bareSite{}}); r != nil {
		t.Error("only the Remote's machines report")
	}
	if r := agentrt.ReportedOf(bare{}); r != nil {
		t.Error("bare reports")
	}
}
