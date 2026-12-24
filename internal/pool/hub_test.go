package pool_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/agentrt"
	"agentbox/internal/incus"
	"agentbox/internal/pool"
)

// netHub is a hub on a network a test takes away: with it down, a request
// fails, or with hang set waits for its caller to give up, as a DNS lookup
// with no internet does for ten seconds.
type netHub struct {
	mu        sync.Mutex
	down      bool
	hang      bool
	placement hubapi.PoolPlacement
	requests  atomic.Int32 // for the placement, not probes
	ended     atomic.Int32
}

func (h *netHub) set(change func(*netHub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(h)
}

func (h *netHub) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path != hubapi.PathHealth {
		h.requests.Add(1)
	}
	h.mu.Lock()
	down, hang, p := h.down, h.hang, h.placement
	h.mu.Unlock()
	if down {
		if hang {
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		return nil, &net.DNSError{Err: "server misbehaving", Name: req.URL.Hostname(), IsTemporary: true}
	}
	if req.Method == http.MethodDelete {
		h.ended.Add(1)
		p.Status = hubapi.PoolReleased
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	rec := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}
	rec.Body = readCloser{strings.NewReader(string(b))}
	return rec, nil
}

type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

// netRuntime is a runtime with the machine "pod" on h, whose name is the
// test's: a hub's gate is the process's.
func netRuntime(t *testing.T, h *netHub) *pool.Runtime {
	t.Helper()
	pools := pool.File(t.TempDir())
	host := strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-")) + strconv.FormatInt(time.Now().UnixNano(), 36) + ".invalid"
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: "https://" + host, Token: hubapi.PoolTokenPrefix + "t"}); err != nil {
		t.Fatal(err)
	}
	rt := &pool.Runtime{PoolsFile: pools, StatusFor: -1, ListWait: 10 * time.Second, Clients: func(c pool.Config) *pool.Client {
		return &pool.Client{Pool: c, HTTP: &http.Client{Transport: h}, NoMux: true, ProbeEvery: 2 * time.Millisecond}
	}}
	rt.Add("pod", pool.Machine{Pool: "team", Placement: "plc_1"})
	return rt
}

func only(t *testing.T, rt *pool.Runtime) incus.Instance {
	t.Helper()
	insts, err := rt.Instances(context.Background())
	if err != nil || len(insts) != 1 {
		t.Fatalf("Instances = %+v, %v; want the one machine, whatever its hub does", insts, err)
	}
	return insts[0]
}

func connected() hubapi.PoolPlacement {
	return hubapi.PoolPlacement{ID: "plc_1", Status: hubapi.PoolConnected, ConnectedAt: time.Now()}
}

// A machine whose hub can't be reached is listed as it last was, marked, and
// the hub isn't asked about it again until a probe gets through.
func TestUnreachableHubListsLastKnown(t *testing.T) {
	t.Parallel()
	for _, hang := range []bool{false, true} {
		t.Run(map[bool]string{false: "fails", true: "hangs"}[hang], func(t *testing.T) {
			t.Parallel()
			h := &netHub{placement: connected()}
			rt := netRuntime(t, h)
			if in := only(t, rt); in.Status != "Running" || in.Unreachable {
				t.Fatalf("with its hub up it is %+v", in)
			}
			h.set(func(h *netHub) { h.down, h.hang = true, hang })
			if hang {
				rt.ListWait = 20 * time.Millisecond
			}
			if in := only(t, rt); in.Status != "Running" || !in.Unreachable {
				t.Fatalf("with its hub down it is %+v, want it Running and Unreachable", in)
			}
			asked := h.requests.Load()
			start := time.Now()
			for range 50 {
				only(t, rt)
			}
			if n := h.requests.Load(); n != asked {
				t.Errorf("50 more lists asked the hub %d more times, want none", n-asked)
			}
			if took := time.Since(start); took > time.Second {
				t.Errorf("50 more lists took %s: each waited for the hub", took)
			}
		})
	}
}

// A daemon that started offline has never heard of the machine's state.
func TestUnreachableHubNeverHeardFrom(t *testing.T) {
	t.Parallel()
	h := &netHub{down: true}
	if in := only(t, netRuntime(t, h)); in.Status != "Unknown" || !in.Unreachable {
		t.Fatalf("the machine is %+v, want Unknown and Unreachable", in)
	}
}

// Every client of a hub shares what one found: another runtime's request
// fails at once, as agentrt.ErrUnreachable, without going to the network.
func TestUnreachableHubIsSharedAndRecovers(t *testing.T) {
	t.Parallel()
	h := &netHub{down: true, placement: connected()}
	rt := netRuntime(t, h)
	ctx := context.Background()
	if _, err := rt.Instance(ctx, "pod"); !errors.Is(err, agentrt.ErrUnreachable) {
		t.Fatalf("Instance = %v, want agentrt.ErrUnreachable", err)
	}
	other, err := rt.Client("team")
	if err != nil {
		t.Fatal(err)
	}
	asked := h.requests.Load()
	if _, err := other.Placement(ctx, "plc_1"); !errors.Is(err, agentrt.ErrUnreachable) || !strings.Contains(err.Error(), "server misbehaving") {
		t.Fatalf("another client = %v, want ErrUnreachable and why", err)
	}
	if n := h.requests.Load(); n != asked {
		t.Errorf("it asked the hub %d times, want none", n-asked)
	}

	h.set(func(h *netHub) { h.down = false })
	for deadline := time.Now().Add(10 * time.Second); ; {
		if in := only(t, rt); !in.Unreachable {
			if in.Status != "Running" {
				t.Fatalf("back, it is %+v", in)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the hub is back, and nothing noticed")
		}
		time.Sleep(time.Millisecond)
	}
}

// The time a hub couldn't be reached doesn't count as time its machine's
// runner was gone: seen without its runner before and after an outage longer
// than RunnerGone, the placement isn't ended for it.
func TestOutageIsNotARunnerGone(t *testing.T) {
	t.Parallel()
	gone := connected()
	gone.Status = hubapi.PoolClaimed
	h := &netHub{placement: gone}
	rt := netRuntime(t, h)
	rt.RunnerGone = time.Nanosecond // any outage is longer
	rt.OnLost = func(string, pool.Lost) { t.Error("the machine was taken for lost") }
	if in := only(t, rt); in.Status != "Starting" {
		t.Fatalf("its runner away, it is %+v", in)
	}
	h.set(func(h *netHub) { h.down = true })
	if in := only(t, rt); !in.Unreachable {
		t.Fatalf("with its hub down it is %+v", in)
	}
	h.set(func(h *netHub) { h.down = false })
	for deadline := time.Now().Add(10 * time.Second); only(t, rt).Unreachable; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the hub is back, and nothing noticed")
		}
	}
	if n := h.ended.Load(); n != 0 {
		t.Fatalf("its placement was ended %d times over an outage", n)
	}
}

// A usage report isn't waited for longer than a list is.
func TestUsageOfAnUnreachableHub(t *testing.T) {
	t.Parallel()
	h := &netHub{down: true, hang: true}
	rt := netRuntime(t, h)
	rt.ListWait = 20 * time.Millisecond
	start := time.Now()
	for range 20 {
		if _, err := rt.Usage(context.Background(), "pod", 0); !errors.Is(err, agentrt.ErrUnreachable) {
			t.Fatalf("Usage = %v, want agentrt.ErrUnreachable", err)
		}
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("20 reads took %s", took)
	}
	if n := h.requests.Load(); n != 1 {
		t.Errorf("the hub was asked %d times, want once", n)
	}
}
