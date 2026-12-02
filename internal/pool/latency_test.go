//go:build linux

package pool_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
)

// latencySetup is a runner connected to a stand-in hub, which this test's
// daemon side reaches rtt away, and a page server in the "pod".
func latencySetup(t *testing.T, rtt time.Duration) (rt *pool.Runtime, name string, page string, assets int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	h := hubtest.New(t)
	u, _ := url.Parse(h.URL)
	far := hubtest.WAN(t, u.Host, rtt/2)
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: far, Token: h.PoolToken()}); err != nil {
		t.Fatal(err)
	}
	c, err := pool.ClientFor(pools, "team")
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "lat", Label: "agentbox/lat", Repo: "file:///nowhere", Branch: "agentbox/lat"})
	if err != nil {
		t.Fatal(err)
	}
	// The runner is in the cluster, next to the hub.
	startRunner(t, testHub{URL: h.URL, Token: h.PoolToken(), Secret: h.RunnerSecret()}, "runner-lat")
	if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	rt = &pool.Runtime{PoolsFile: pools, Poll: 20 * time.Millisecond}
	name = "ab-lat"
	rt.Add(name, pool.Machine{Pool: "team", Placement: p.ID})

	// A dev server's page: an index and its scripts, styles and images.
	assets = 40
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	asset := strings.Repeat("x", 20<<10)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, asset)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return rt, name, l.Addr().String(), assets
}

// loadPage fetches the index and then its assets six at a time, as a
// browser does, through tr.
func loadPage(t *testing.T, tr *http.Transport, addr string, assets int) time.Duration {
	t.Helper()
	cl := &http.Client{Transport: tr}
	get := func(path string) {
		resp, err := cl.Get("http://" + addr + path)
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	start := time.Now()
	get("/")
	work := make(chan int)
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				get("/asset/" + strconv.Itoa(i))
			}
		}()
	}
	for i := range assets {
		work <- i
	}
	close(work)
	wg.Wait()
	return time.Since(start)
}

// TestPoolLatency measures where a pool machine's preview and desktop
// connections spend their time, with the daemon a WAN round trip from the hub
// ($AGENTBOX_POOL_RTT, 40ms by default). Only with $AGENTBOX_POOL_LATENCY:
// it measures, it checks nothing.
func TestPoolLatency(t *testing.T) {
	if os.Getenv("AGENTBOX_POOL_LATENCY") == "" {
		t.Skip("set AGENTBOX_POOL_LATENCY=1 to measure")
	}
	rtt := 40 * time.Millisecond
	if v := os.Getenv("AGENTBOX_POOL_RTT"); v != "" {
		rtt, _ = time.ParseDuration(v)
	}
	rt, name, addr, assets := latencySetup(t, rtt)
	ctx := context.Background()
	_, p, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(p)

	// One connection: dialled, and its first answer.
	var dials []time.Duration
	for range 10 {
		start := time.Now()
		conn, err := rt.DialPort(ctx, name, port)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
		_, _ = io.Copy(io.Discard, conn)
		dials = append(dials, time.Since(start))
		_ = conn.Close()
	}
	t.Logf("RTT %s: dial + one request, 10 times: %v", rtt, dials)

	// A preview page, through the daemon's transport (previewPool).
	for _, idle := range []int{0, 32} {
		tr := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return rt.DialPort(ctx, name, port)
			},
			MaxIdleConnsPerHost: idle,
			IdleConnTimeout:     30 * time.Second,
		}
		cold := loadPage(t, tr, addr, assets)
		warm := loadPage(t, tr, addr, assets)
		tr.CloseIdleConnections()
		t.Logf("RTT %s: page of 1+%d requests, MaxIdleConnsPerHost %d: cold %s, warm %s", rtt, assets, idle, cold.Round(time.Millisecond), warm.Round(time.Millisecond))
	}

	// Bulk: a VNC full-screen update's worth of bytes, over one connection.
	bulk := 16 << 20
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer func() { _ = l.Close() }()
	go func() {
		c, err := l.Accept()
		if err == nil {
			_, _ = io.CopyN(c, zero{}, int64(bulk))
			_ = c.Close()
		}
	}()
	start := time.Now()
	conn, err := rt.DialPort(ctx, name, l.Addr().(*net.TCPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := io.Copy(io.Discard, conn)
	d := time.Since(start)
	t.Logf("RTT %s: %d MiB over one connection in %s (%.1f MiB/s)", rtt, n>>20, d.Round(time.Millisecond), float64(n)/(1<<20)/d.Seconds())
}

type zero struct{}

func (zero) Read(p []byte) (int, error) { clear(p); return len(p), nil }
