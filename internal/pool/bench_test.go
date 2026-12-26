//go:build linux

package pool_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/hubtest"
	"agentbox/internal/pool"
)

// TestPoolBench is the pool's latency harness: a daemon's side a WAN away
// (each $AGENTBOX_POOL_BENCH_RTTS, 100ms and 200ms by default, on a link of
// 25 Mbit/s each way) from a stand-in hub behind a TLS gateway, a real
// runner beside the hub, and in its "pod" a git repository, a web server and,
// when Xvnc and Chromium are installed, a desktop showing a page. It times
// what a user waits for (pool.Bench), the old way (a WebSocket through the
// hub for each connection and command, the hub asked on every status) and
// the new (the runner's mux, statuses kept), and prints a table, also
// written to $AGENTBOX_POOL_BENCH_OUT when set. With
// $AGENTBOX_POOL_BENCH_ENCRYPTED it compares the new way in the clear with the
// same encrypted end to end instead. It measures, it checks nothing; only with
// $AGENTBOX_POOL_BENCH.
func TestPoolBench(t *testing.T) {
	if os.Getenv("AGENTBOX_POOL_BENCH") == "" {
		t.Skip("set AGENTBOX_POOL_BENCH=1 to measure")
	}
	rtts := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}
	if v := os.Getenv("AGENTBOX_POOL_BENCH_RTTS"); v != "" {
		rtts = nil
		for f := range strings.SplitSeq(v, ",") {
			d, err := time.ParseDuration(f)
			if err != nil {
				t.Fatal(err)
			}
			rtts = append(rtts, d)
		}
	}
	samples := 5
	if v, err := strconv.Atoi(os.Getenv("AGENTBOX_POOL_BENCH_SAMPLES")); err == nil {
		samples = v
	}
	vncPort := benchDesktop(t)
	page := benchPageServer(t)
	type row struct {
		op        string
		old, next map[time.Duration]time.Duration
		note      string
	}
	var rows []*row
	find := func(op string) *row {
		for _, r := range rows {
			if r.op == op {
				return r
			}
		}
		r := &row{op: op, old: map[time.Duration]time.Duration{}, next: map[time.Duration]time.Duration{}}
		rows = append(rows, r)
		return r
	}
	encrypted := os.Getenv("AGENTBOX_POOL_BENCH_ENCRYPTED") != ""
	for _, rtt := range rtts {
		for _, old := range []bool{true, false} {
			b := benchSetup(t, rtt, old && !encrypted, encrypted && !old)
			opts := pool.BenchOptions{Samples: samples, Workspace: b.ws, VNCPort: vncPort, PreviewPort: page, Assets: 40}
			if vncPort <= 0 {
				opts.VNCPort = -1
			}
			if !old {
				opts.AlsoVNC = benchVNC()
			}
			results := b.client.Bench(context.Background(), b.placement, opts)
			results = append(results, b.extra(t, samples)...)
			mode := map[bool]string{true: "old", false: "new"}[old]
			t.Logf("RTT %s, %s:\n%s", rtt, mode, pool.BenchTable(results))
			for _, r := range results {
				if len(r.Samples) == 0 {
					continue
				}
				// A one-off is its first time; anything done over and
				// over, its median.
				d := r.Median()
				if strings.Contains(r.Op, "first") || strings.Contains(r.Op, "open") || strings.Contains(r.Op, "start") {
					d = r.Samples[0]
				}
				if strings.Contains(r.Op, "first frame") {
					d = r.Median()
				}
				w := find(r.Op)
				if old {
					w.old[rtt] = d
				} else {
					w.next[rtt] = d
				}
				if r.Bytes > 0 {
					w.note = strings.TrimSpace(w.note + fmt.Sprintf(" %s: %d KiB", mode, r.Bytes>>10))
				}
			}
		}
	}
	var md strings.Builder
	md.WriteString("| What the user does |")
	for _, rtt := range rtts {
		fmt.Fprintf(&md, " %s before | %s after |", rtt, rtt)
	}
	md.WriteString(" |\n|---|")
	for range rtts {
		md.WriteString("---:|---:|")
	}
	md.WriteString("---|\n")
	cell := func(m map[time.Duration]time.Duration, rtt time.Duration) string {
		d, ok := m[rtt]
		if !ok {
			return "–"
		}
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	for _, r := range rows {
		fmt.Fprintf(&md, "| %s |", r.op)
		for _, rtt := range rtts {
			fmt.Fprintf(&md, " %s | %s |", cell(r.old, rtt), cell(r.next, rtt))
		}
		fmt.Fprintf(&md, " %s |\n", r.note)
	}
	t.Logf("\n%s", md.String())
	if out := os.Getenv("AGENTBOX_POOL_BENCH_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(md.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// benchRun is one placement, its runner, and the daemon's side of it.
type benchRun struct {
	rt        *pool.Runtime
	client    *pool.Client
	name      string
	placement string
	ws        string
	old       bool
}

func benchSetup(t *testing.T, rtt time.Duration, old, encrypted bool) *benchRun {
	t.Helper()
	var runnerKey, connectKey string
	if encrypted {
		runnerKey, connectKey = poolKeys(t)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	h := hubtest.New(t)
	front, tlsClient := hubtest.TLSFront(t, h.URL)
	far := hubtest.WANLink(t, front, rtt/2, 25e6/8)
	hub := "https://" + strings.TrimPrefix(far, "http://")
	tr := tlsClient.Transport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = 32
	if old {
		tr.MaxIdleConnsPerHost = 2 // http.DefaultClient's
	}
	hc := &http.Client{Transport: tr}
	pools := pool.File(t.TempDir())
	if err := pool.Save(pools, pool.Config{Name: "team", Hub: hub, Token: h.PoolToken(), Key: connectKey}); err != nil {
		t.Fatal(err)
	}
	clients := func(cfg pool.Config) *pool.Client { return &pool.Client{Pool: cfg, HTTP: hc, NoMux: old} }
	c := clients(pool.Config{Name: "team", Hub: hub, Token: h.PoolToken(), Key: connectKey})
	p, err := c.Place(ctx, hubapi.PoolPlacementRequest{IdempotencyKey: "bench", Label: "agentbox/bench", Repo: "file:///nowhere", Branch: "agentbox/bench"})
	if err != nil {
		t.Fatal(err)
	}
	ws, _, _ := startRunner(t, testHub{URL: h.URL, Token: h.PoolToken(), Secret: h.RunnerSecret(), Key: runnerKey}, "runner-bench")
	if _, err := c.WaitConnected(ctx, p.ID, 20*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	benchRepo(t, ws)
	rt := &pool.Runtime{PoolsFile: pools, Poll: 20 * time.Millisecond, Clients: clients}
	if old {
		rt.StatusFor = -1
	}
	rt.Add("ab-bench", pool.Machine{Pool: "team", Placement: p.ID})
	return &benchRun{rt: rt, client: c, name: "ab-bench", placement: p.ID, ws: ws, old: old}
}

// benchVNC is the encodings tried besides noVNC's own: $AGENTBOX_POOL_BENCH_VNC
// as quality/compression pairs ("4/6,2/9"), or the pool's.
func benchVNC() []pool.VNCEncodings {
	v := os.Getenv("AGENTBOX_POOL_BENCH_VNC")
	if v == "" {
		return []pool.VNCEncodings{pool.PoolVNC}
	}
	var out []pool.VNCEncodings
	for f := range strings.SplitSeq(v, ",") {
		q, c, _ := strings.Cut(f, "/")
		qi, _ := strconv.Atoi(q)
		ci, _ := strconv.Atoi(c)
		out = append(out, pool.VNCEncodings{Quality: qi, Compress: ci})
	}
	return out
}

// extra is what the daemon does around the runner: an agent's status as
// opening it asks, and stopping it.
func (b *benchRun) extra(t *testing.T, samples int) []pool.BenchResult {
	ctx := context.Background()
	st := pool.BenchResult{Op: "agent status, as the daemon has it"}
	for range samples {
		start := time.Now()
		if _, err := b.rt.Instance(ctx, b.name); err != nil {
			st.Err = err
			break
		}
		st.Samples = append(st.Samples, time.Since(start))
		time.Sleep(50 * time.Millisecond)
	}
	stop := pool.BenchResult{Op: "stop the agent (push, end the placement)"}
	start := time.Now()
	if err := b.rt.StopWithin(ctx, b.name, time.Minute); err != nil {
		stop.Err = err
	} else {
		stop.Samples = []time.Duration{time.Since(start)}
	}
	return []pool.BenchResult{st, stop}
}

// benchRepo makes the runner's workspace a repository with work in progress.
func benchRepo(t *testing.T, ws string) {
	t.Helper()
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", ws, "-c", "user.name=b", "-c", "user.email=b@b"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	_ = os.MkdirAll(ws, 0o755)
	git("init", "-q")
	for i := range 30 {
		_ = os.WriteFile(filepath.Join(ws, fmt.Sprintf("file%02d.go", i)), []byte(strings.Repeat("package x // line\n", 200)), 0o644)
	}
	git("add", ".")
	git("commit", "-qm", "base")
	for i := range 5 {
		_ = os.WriteFile(filepath.Join(ws, fmt.Sprintf("file%02d.go", i)), []byte(strings.Repeat("package y // changed\n", 150)), 0o644)
	}
}

// benchPageServer is a dev server's page in the "pod": 20 KiB a request.
func benchPageServer(t *testing.T) int {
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
	return l.Addr().(*net.TCPAddr).Port
}

// benchDesktop starts an Xvnc showing a page in Chromium, as an agent's
// desktop does, and answers its VNC port; -1 when they aren't installed.
func benchDesktop(t *testing.T) int {
	xvnc, err1 := exec.LookPath("Xvnc")
	chromium, err2 := exec.LookPath("chromium")
	if err1 != nil || err2 != nil {
		t.Log("no Xvnc or Chromium: no desktop")
		return -1
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	display := ":" + strconv.Itoa(40+port%50)
	dir := t.TempDir()
	x := exec.Command(xvnc, display, "-geometry", "1600x900", "-depth", "24", "-SecurityTypes", "None",
		"-rfbport", strconv.Itoa(port), "-localhost", "-UseBlacklist=0", "-AlwaysShared")
	if err := x.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.Process.Kill(); _ = x.Wait() })
	pagePath := filepath.Join(dir, "page.html")
	if err := os.WriteFile(pagePath, []byte(benchHTML()), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	c := exec.Command(chromium, "--no-sandbox", "--kiosk", "--no-first-run", "--disable-gpu",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--window-size=1600,900", "--window-position=0,0",
		"file://"+pagePath)
	c.Env = append(os.Environ(), "DISPLAY="+display)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	time.Sleep(5 * time.Second) // until the page is drawn
	return port
}

// benchHTML is a page like those an agent tests: text, code, an image, and
// a box that follows the pointer.
func benchHTML() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><style>body{font:15px sans-serif;margin:24px;background:#fafafa;color:#222}
pre{background:#1e1e2e;color:#cdd6f4;padding:12px;font:13px monospace}
.hero{height:220px;background:linear-gradient(120deg,#ff7a59,#7b5cff,#21c3a8);border-radius:12px}
#dot{position:fixed;width:40px;height:40px;border-radius:20px;background:#e33;left:0;top:0}
.grid{display:grid;grid-template-columns:repeat(4,1fr);gap:12px}.card{background:#fff;border:1px solid #ddd;padding:10px;border-radius:8px}</style>
<div id=dot></div><div class=hero></div><h1>Agent dashboard</h1><div class=grid>`)
	for i := range 12 {
		fmt.Fprintf(&b, "<div class=card><b>Card %d</b><p>Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore.</p></div>", i)
	}
	b.WriteString("</div><pre>")
	for i := range 14 {
		fmt.Fprintf(&b, "func handler%d(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(map[string]int{\"n\": %d}) }\n", i, i*i)
	}
	b.WriteString(`</pre><script>addEventListener('mousemove',e=>{dot.style.left=e.clientX+'px';dot.style.top=e.clientY+'px'})</script>`)
	return b.String()
}
