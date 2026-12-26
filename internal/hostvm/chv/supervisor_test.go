package chv

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/hostos"
	"agentbox/internal/paths"
)

func testSupervisor(t *testing.T, ch *fakeCH) *supervisor {
	l := NewLayout(shortPaths(t), "agentbox")
	if err := os.MkdirAll(l.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	// Sparse disks: a size, and next to nothing on disk.
	for _, disk := range []string{l.RootDisk(), l.PoolDisk()} {
		f, err := os.Create(disk)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Truncate(GiB)
		_, _ = f.WriteAt(make([]byte, 4096), 0)
		_ = f.Close()
	}
	c := Config{Name: "agentbox", CPUs: 4, MemoryMin: 4 * GiB, MemoryCap: 12 * GiB}
	s := &supervisor{
		c: c, l: l,
		m:      &chMachine{ch: newCHClient(ch.serve(t))},
		policy: memPolicy{Min: c.MemoryMin, Cap: c.MemoryCap},
		stopc:  make(chan api.VMStopRequest, 1),
		state:  api.VMRunning,
		since:  time.Now(),
	}
	s.mem.Requested = c.MemoryMin
	return s
}

func call(t *testing.T, h http.Handler, method, path, body string) (int, api.VMStatus, api.Error) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	var st api.VMStatus
	var e api.Error
	if w.Code/100 == 2 {
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	} else if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error == "" {
		t.Fatalf("%s %s: error body %q isn't an api.Error", method, path, w.Body)
	}
	return w.Code, st, e
}

func TestVMSocketStatus(t *testing.T) {
	s := testSupervisor(t, &fakeCH{})
	s.sample = &memSample{Total: 6 * GiB, Available: 4 * GiB}
	s.mem.Requested = 6 * GiB
	code, st, _ := call(t, s.handler(), "GET", "/v1/vm", "")
	if code != http.StatusOK {
		t.Fatalf("GET /v1/vm: %d", code)
	}
	if st.Mode != api.ModeVM || st.Driver != api.VMDriverCloudHypervisor || st.Name != "agentbox" || st.State != api.VMRunning || st.CPUs != 4 {
		t.Errorf("status = %+v", st)
	}
	if st.Memory.Min != 4*GiB || st.Memory.Cap != 12*GiB || st.Memory.Granted != 6*GiB || st.Memory.Used != 2*GiB {
		t.Errorf("memory = %+v", st.Memory)
	}
	if st.Disk.Size != 2*GiB || st.Disk.Allocated <= 0 || st.Disk.Allocated >= GiB {
		t.Errorf("disk = %+v, want 2 GiB, sparse", st.Disk)
	}
	if st.Disk.Pool.Size+st.Disk.Root.Size != st.Disk.Size || st.Disk.Pool.Allocated+st.Disk.Root.Allocated != st.Disk.Allocated {
		t.Errorf("disk = %+v, want its totals to be its images'", st.Disk)
	}
}

func TestVMSocketPauseResume(t *testing.T) {
	ch := &fakeCH{}
	s := testSupervisor(t, ch)
	h := s.handler()
	if code, st, _ := call(t, h, "POST", "/v1/vm/pause", ""); code != http.StatusOK || st.State != api.VMPaused {
		t.Fatalf("pause: %d %s", code, st.State)
	}
	// Pausing a paused VM does nothing.
	if code, _, _ := call(t, h, "POST", "/v1/vm/pause", ""); code != http.StatusOK {
		t.Fatalf("pause again: %d", code)
	}
	// Resumed, it's starting until its daemon has answered.
	if code, st, _ := call(t, h, "POST", "/v1/vm/resume", ""); code != http.StatusOK || st.State != api.VMStarting {
		t.Fatalf("resume: %d %s", code, st.State)
	}
	if got := ch.called(); !slices.Equal(got, []string{"PUT vm.pause", "PUT vm.resume"}) {
		t.Errorf("Cloud Hypervisor was asked %q", got)
	}
	s.daemonReady = true
	s.state = api.VMPaused
	if _, st, _ := call(t, h, "POST", "/v1/vm/resume", ""); st.State != api.VMRunning {
		t.Errorf("resumed with its daemon up: %s", st.State)
	}
}

func TestVMSocketPauseFails(t *testing.T) {
	s := testSupervisor(t, &fakeCH{fail: "vm.pause"})
	code, _, e := call(t, s.handler(), "POST", "/v1/vm/pause", "")
	if code != http.StatusInternalServerError || !strings.Contains(e.Error, "InvalidStateTransition") {
		t.Errorf("pause: %d %q", code, e.Error)
	}
	if s.getState() != api.VMRunning {
		t.Errorf("state = %s after a failed pause", s.getState())
	}
}

func TestVMSocketStop(t *testing.T) {
	s := testSupervisor(t, &fakeCH{})
	h := s.handler()
	if code, _, _ := call(t, h, "POST", "/v1/vm/stop", "{bad"); code != http.StatusBadRequest {
		t.Errorf("a bad body: %d", code)
	}
	code, st, _ := call(t, h, "POST", "/v1/vm/stop", `{"agents":true}`)
	if code != http.StatusAccepted || st.State != api.VMStopping {
		t.Fatalf("stop: %d %s", code, st.State)
	}
	select {
	case req := <-s.stopc:
		if !req.Agents {
			t.Error("the stop lost Agents")
		}
	default:
		t.Fatal("no stop was asked of the supervisor")
	}
	// Stopping twice is stopping once.
	if code, _, _ := call(t, h, "POST", "/v1/vm/stop", ""); code != http.StatusAccepted {
		t.Errorf("stop again: %d", code)
	}
	if code, _, e := call(t, h, "POST", "/v1/vm/pause", ""); code != http.StatusConflict {
		t.Errorf("pause while stopping: %d %q", code, e.Error)
	}
}

func TestOffStatusAndStatus(t *testing.T) {
	p := testPaths(t)
	l := NewLayout(p, "agentbox")
	c := Config{Name: "agentbox", CPUs: 2, MemoryMin: 4 * GiB, MemoryCap: 8 * GiB}
	if st := Status(t.Context(), c, l, p); st.State != api.VMMissing || st.Problem == "" {
		t.Errorf("before init: %+v", st)
	}
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	st := Status(t.Context(), c, l, p)
	if st.State != api.VMOff || st.Memory.Min != 4*GiB || st.Memory.Cap != 8*GiB || st.Memory.Resident != 0 {
		t.Errorf("off: %+v", st)
	}
	if err := Pause(t.Context(), l, p); err != ErrNotRunning {
		t.Errorf("Pause with no VM = %v", err)
	}
}

func TestRoomFor(t *testing.T) {
	c := Config{CPUs: 4, MemoryMin: 4 * GiB, MemoryCap: 24 * GiB}
	// A VM bigger than the host (a config made on another machine) still
	// boots with room for what it asks for.
	if got := roomFor(c, 2, 16*GiB); got != (Room{CPUs: 4, Memory: 24 * GiB}) {
		t.Errorf("roomFor on a small host = %+v", got)
	}
	if got := regionSize(c, Room{CPUs: 4, Memory: 4 * GiB}); got != 0 {
		t.Errorf("regionSize with no room = %d", got)
	}
}

// Cloud Hypervisor refuses a disk with more queues than the VM boots with
// vCPUs, and a queue size that isn't a power of two.
func TestPoolQueues(t *testing.T) {
	for cpus, want := range map[int]string{
		0: "num_queues=1,queue_size=128", 1: "num_queues=1,queue_size=128",
		2: "num_queues=2,queue_size=64", 3: "num_queues=2,queue_size=64",
		4: "num_queues=4,queue_size=32", 10: "num_queues=4,queue_size=32",
	} {
		c := Config{Name: "agentbox", CPUs: cpus, MemoryMin: 4 * GiB, MemoryCap: 8 * GiB}
		args := strings.Join(chArgs(c, testLayout(t), roomFor(c, 16, 32*GiB), false), " ")
		if s := "serial=agentbox-pool," + want + " "; !strings.Contains(args, s) {
			t.Errorf("%d CPUs: no %q in\n%s", cpus, s, args)
		}
	}
}

func TestCHArgs(t *testing.T) {
	l := testLayout(t)
	c := Config{Name: "agentbox", CPUs: 4, MemoryMin: 4 * GiB, MemoryCap: 12*GiB + 100, Home: "/home/lint"}
	// Room for every core and all of the host's memory, not only the cap.
	room := roomFor(c, 16, 32*GiB+100)
	args := strings.Join(chArgs(c, l, room, false), " ")
	for _, want := range []string{
		"--cpus boot=4,max=16",
		"--memory size=4294967296,shared=on,thp=on,hotplug_method=virtio-mem,hotplug_size=30064771072",
		"--balloon size=0,free_page_reporting=on",
		"path=" + l.PoolDisk() + ",image_type=raw,serial=agentbox-pool,num_queues=4,queue_size=32 ",
		"vhost_mode=client,mac=" + macAddress("agentbox"),
		"--fs tag=home,socket=" + l.FSSocket(),
		"--vsock cid=3,socket=" + l.VsockSocket(),
	} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in\n%s", want, args)
		}
	}
	if strings.Contains(args, "seed") || strings.Contains(args, "rate_limit") {
		t.Errorf("a seed or a rate limit that wasn't asked for:\n%s", args)
	}
	c.IOLimit = 64 << 20
	_ = os.MkdirAll(l.Dir(), 0o755)
	_ = os.WriteFile(l.Seed(), nil, 0o644)
	args = strings.Join(chArgs(c, l, room, false), " ")
	for _, want := range []string{
		"--rate-limit-group id=disks,bw_size=67108864,bw_refill_time=1000",
		"path=" + l.RootDisk() + ",image_type=raw,rate_limit_group=disks",
		"serial=agentbox-pool,num_queues=4,queue_size=32,rate_limit_group=disks",
		"path=" + l.Seed() + ",image_type=raw,readonly=on",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in\n%s", want, args)
		}
	}
	if strings.Contains(args, "direct=on") {
		t.Errorf("a disk opened with direct=on:\n%s", args)
	}
	if mac := macAddress("agentbox"); mac != macAddress("agent"+"box") || mac == macAddress("other") {
		t.Error("the MAC address isn't one per VM name")
	}
}

// A supervisor that holds its lock runs the VM even when its sockets and its
// pid file are gone (another agentbox removed them): Status says so rather
// than off, Start doesn't start another, and neither removes anything.
func TestALostSupervisorIsntStartedAgain(t *testing.T) {
	t.Setenv(hostos.Env, "")
	p := testPaths(t)
	l := NewLayout(p, "agentbox")
	c := Config{Name: "agentbox", CPUs: 2, MemoryMin: 4 * GiB, MemoryCap: 8 * GiB}
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.Run(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, running := supervisorRunning(l); running {
		t.Fatal("a supervisor runs before any lock is held")
	}
	unlock, err := lockFile(l.LockFile())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	kept := filepath.Join(l.Run(), "vsock.sock")
	if err := os.WriteFile(kept, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, running := supervisorRunning(l); !running {
		t.Error("a held lock isn't a running supervisor")
	}
	st := Status(t.Context(), c, l, p)
	if st.State == api.VMOff || !strings.Contains(st.Problem, "doesn't answer") {
		t.Errorf("Status = %s (%q), want it running where it can't be reached", st.State, st.Problem)
	}
	old := vmSocketWait
	vmSocketWait = 300 * time.Millisecond
	t.Cleanup(func() { vmSocketWait = old })
	err = Start(t.Context(), c, l, p, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "agentbox vm stop") {
		t.Errorf("Start = %v, want it to say the VM runs and how to end it", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("Start removed the running VM's files: %v", err)
	}
}

// A supervisor that takes the status request and is slow to answer it (its
// VM short of memory) runs: Status says running, with no problem, rather
// than starting with the lost-sockets one. A socket with nothing on it is
// still lost.
func TestASlowSupervisorIsRunningNotLost(t *testing.T) {
	t.Setenv(hostos.Env, "")
	p := shortPaths(t)
	l := NewLayout(p, "agentbox")
	c := Config{Name: "agentbox", CPUs: 2, MemoryMin: 4 * GiB, MemoryCap: 8 * GiB}
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.Run(), 0o700); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockFile(l.LockFile())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	old := statusDeadline
	statusDeadline = 200 * time.Millisecond
	t.Cleanup(func() { statusDeadline = old })

	if st := Status(t.Context(), c, l, p); st.State != api.VMStarting || !strings.Contains(st.Problem, "doesn't answer") {
		t.Errorf("with no socket: Status = %s (%q), want it lost", st.State, st.Problem)
	}

	if err := os.MkdirAll(filepath.Dir(p.VMSocket()), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", p.VMSocket())
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { close(release); _ = srv.Close() })

	if st := Status(t.Context(), c, l, p); st.State != api.VMRunning || st.Problem != "" {
		t.Errorf("slow supervisor: Status = %s (%q), want running with no problem", st.State, st.Problem)
	}
}

// In AgentBox's own VM, nothing starts a VM, whatever its HOME holds.
func TestStartAndSuperviseRefuseInTheVM(t *testing.T) {
	t.Setenv(hostos.Env, hostos.Linux)
	p := testPaths(t)
	l := NewLayout(p, "agentbox")
	c := Config{Name: "agentbox", CPUs: 2, MemoryMin: 4 * GiB, MemoryCap: 8 * GiB}
	if err := Start(t.Context(), c, l, p, io.Discard); err != errInVM {
		t.Errorf("Start in the VM = %v", err)
	}
	if err := Supervise(t.Context(), c, l, p); err != errInVM {
		t.Errorf("Supervise in the VM = %v", err)
	}
	if _, err := os.Stat(l.Run()); !os.IsNotExist(err) {
		t.Errorf("the VM's run directory was touched: %v", err)
	}
}

func TestLockHolders(t *testing.T) {
	locks := `1: FLOCK  ADVISORY  WRITE 4242 00:2e:1234 0 EOF
1: -> FLOCK  ADVISORY  WRITE 999 00:2e:1234 0 EOF
2: POSIX  ADVISORY  WRITE 77 fd:01:1234 0 EOF
3: FLOCK  ADVISORY  WRITE 5151 00:31:51234 0 EOF
4: FLOCK  ADVISORY  WRITE 6161 00:32:1234 0 EOF
`
	if got := lockHolders(locks, 1234); !slices.Equal(got, []int{4242, 6161}) {
		t.Errorf("lockHolders = %v, want [4242 6161]", got)
	}
}

// A supervisor outlives an upgrade of the front end, so Status meets older
// ones: their disk, in whatever shape, gives way to what the images take on
// this machine's disk, and a running VM still reads as running.
func TestStatusFromAnOlderSupervisor(t *testing.T) {
	p := shortPaths(t)
	l := NewLayout(p, "agentbox")
	c := Config{Name: "agentbox", CPUs: 2, MemoryMin: 4 * GiB, MemoryCap: 8 * GiB}
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, disk := range []string{l.RootDisk(), l.PoolDisk()} {
		f, err := os.Create(disk)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Truncate(GiB)
		_, _ = f.WriteAt(make([]byte, 1<<20), 0)
		_ = f.Close()
	}
	if err := os.MkdirAll(filepath.Dir(p.VMSocket()), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", p.VMSocket())
	if err != nil {
		t.Fatal(err)
	}
	var body string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	for name, disk := range map[string]string{
		"before #161": `{"size":2147483648,"used":5000}`,
		"#161":        `{"size":2147483648,"pool":1073741824,"used":5000}`,
		"#160":        `{"size":2147483648,"allocated":0,"pool":{"size":1073741824,"allocated":0},"root":{"size":1073741824,"allocated":0}}`,
	} {
		body = `{"mode":"vm","state":"running","cpus":2,"disk":` + disk + `}`
		st := Status(t.Context(), c, l, p)
		if st.State != api.VMRunning || st.Problem != "" {
			t.Errorf("%s: state %s (%q), want running", name, st.State, st.Problem)
		}
		if st.Disk.Size != 2*GiB || st.Disk.Allocated < 2<<20 || st.Disk.Allocated >= GiB ||
			st.Disk.Pool.Allocated+st.Disk.Root.Allocated != st.Disk.Allocated {
			t.Errorf("%s: disk = %+v, want what the images take here", name, st.Disk)
		}
	}
}

// TestStatusFromASupervisorBeforeDiskResize is a supervisor started before
// #161, which never learned to send minDisk/maxDisk: its limits (for CPUs and
// memory, which it already had) and its live (CPU and memory hotplug, which
// it already had too) both lack them. The front end must fill them in
// itself, from the disk images and the VM's configured size, so Settings'
// disk field shows and offers growing it (on the next restart, since an old
// supervisor can't grow it live).
func TestStatusFromASupervisorBeforeDiskResize(t *testing.T) {
	p := shortPaths(t)
	l := NewLayout(p, "agentbox")
	c := Config{Name: "agentbox", CPUs: 2, MemoryMin: 4 * GiB, MemoryCap: 8 * GiB, Disk: 20 * GiB}
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, disk := range []string{l.RootDisk(), l.PoolDisk()} {
		f, err := os.Create(disk)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Truncate(GiB)
		_ = f.Close()
	}
	if err := os.MkdirAll(filepath.Dir(p.VMSocket()), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", p.VMSocket())
	if err != nil {
		t.Fatal(err)
	}
	body := `{"mode":"vm","state":"running","cpus":2,"disk":{"size":2147483648,"used":5000},` +
		`"limits":{"minCpus":1,"maxCpus":8,"minMemory":4294967296,"maxMemory":17179869184},` +
		`"live":{"minCpus":2,"maxCpus":2,"minMemory":8589934592,"maxMemory":8589934592}}`
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	st := Status(t.Context(), c, l, p)
	if st.Limits == nil || st.Limits.MinDisk != c.Disk || st.Limits.MaxDisk != api.VMMaxDisk {
		t.Errorf("limits = %+v, want minDisk %d and maxDisk %d", st.Limits, c.Disk, api.VMMaxDisk)
	}
	if st.Live == nil || st.Live.MaxDisk != 0 {
		t.Errorf("live = %+v, want maxDisk 0: an old supervisor can't grow the disk live", st.Live)
	}
}

// shortPaths is testPaths in a directory the VM's sockets fit under: its own,
// and the longer one of its vsock.
func shortPaths(t *testing.T) paths.Paths {
	t.Helper()
	dir := shortDir(t, "data/vm/agentbox/run/vsock.sock")
	return paths.Paths{Config: filepath.Join(dir, "config"), Data: filepath.Join(dir, "data")}
}

// shortDir is t.TempDir, or a short directory in /tmp when socket, a path
// under it, would be too long: a unix socket's can't be longer than 104 bytes
// on macOS, whose TMPDIR (/var/folders/…) with a test's name can take most of
// them.
func shortDir(t *testing.T, socket string) string {
	t.Helper()
	dir := t.TempDir()
	if len(filepath.Join(dir, socket)) < 100 {
		return dir
	}
	dir, err := os.MkdirTemp("/tmp", "ab")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// An agent is idle with its chat ready, waiting, off or failed, or its
// machine paused, unless it has a heavy command; a turn running or starting,
// or no chat to say (a CLI agent), is busy. A daemon that can't say makes none idle.
func TestIdleAgents(t *testing.T) {
	agents := []api.Agent{
		{Ref: "p/turn", State: "running", Chat: api.ChatRunning},
		{Ref: "p/starting", State: "running", Chat: api.ChatStarting},
		{Ref: "p/cli", State: "running"},
		{Ref: "p/ready", State: "running", Chat: api.ChatReady},
		{Ref: "p/asking", State: "running", Chat: api.ChatWaiting},
		{Ref: "p/heavy", State: "running", Chat: api.ChatReady},
		{Ref: "p/frozen", State: "paused", Chat: api.ChatReady},
		{Ref: "p/stopped", State: "stopped", Chat: api.ChatOff},
	}
	failPressure := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/agents":
			_ = json.NewEncoder(w).Encode(agents)
		case "/v1/pressure":
			if failPressure {
				http.Error(w, `{"error":"no"}`, http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(api.PressureStatus{Runs: []api.HeavyRun{{Agent: "p/heavy", State: "running"}}})
		}
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
		},
	}}
	if got := idleAgents(t.Context(), client); got != 3 {
		t.Errorf("idleAgents = %d, want 3 (ready, asking, frozen)", got)
	}
	failPressure = true
	if got := idleAgents(t.Context(), client); got != 0 {
		t.Errorf("idleAgents with the daemon failing = %d, want 0", got)
	}
}

// powerMachine is a running VM that records being powered off, after what
// the guest was told to run.
type powerMachine struct {
	machine
	steps *[]string
}

func (m powerMachine) running() bool { return true }
func (m powerMachine) powerOff(time.Duration) (bool, error) {
	*m.steps = append(*m.steps, "power button")
	return true, nil
}
func (m powerMachine) halt()              { *m.steps = append(*m.steps, "halt") }
func (m powerMachine) runFiles() []string { return nil }

// The guest writes its disk before its power button is pressed: one that
// doesn't power off in time is ended, and what it held in memory with it.
func TestShutdownSyncsTheGuestFirst(t *testing.T) {
	s := testSupervisor(t, &fakeCH{})
	s.log = log.New(io.Discard, "", 0)
	var steps []string
	s.m = powerMachine{steps: &steps}
	s.runScript = func(_ context.Context, script string) (string, error) {
		steps = append(steps, script)
		return "", nil
	}
	s.shutdown(true)
	if want := []string{"sync", "power button", "halt"}; !slices.Equal(steps, want) {
		t.Errorf("shutdown ran %q, want %q", steps, want)
	}
}
