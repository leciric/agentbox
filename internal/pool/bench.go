package pool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/runnerapi"
)

// Bench times, against one placement's runner, what a user waits for when
// working with a pool agent, each a few times: `agentbox pool bench`, and the
// latency tests with a WAN in between. It only reads: it runs nothing in the
// pod that changes it.

// BenchOptions says what Bench measures.
type BenchOptions struct {
	// Samples is how many times each operation runs; 5 when zero.
	Samples int
	// Workspace is the repository in the pod, for the file list and the
	// diff; the runner's own when empty.
	Workspace string
	// VNCPort is the desktop's VNC server; 5900 when zero, none when
	// negative.
	VNCPort int
	// VNC is what the desktop is asked for: NoVNCDefault when zero.
	VNC VNCEncodings
	// AlsoVNC are other encodings whose first frame is timed too.
	AlsoVNC []VNCEncodings
	// PreviewPort, when set, is a web server in the pod whose page is
	// loaded: its / and then Assets more requests, six at a time, as a
	// browser does.
	PreviewPort int
	Assets      int
}

// BenchResult is one operation's times, in the order they ran: the first is
// a cold one.
type BenchResult struct {
	Op      string
	Samples []time.Duration
	// Bytes is what one run read, where that says something (a frame).
	Bytes int64
	Err   error
}

// Median is the middle of r's samples.
func (r BenchResult) Median() time.Duration {
	if len(r.Samples) == 0 {
		return 0
	}
	s := slices.Clone(r.Samples)
	slices.Sort(s)
	return s[len(s)/2]
}

// Bench measures the placement id's runner through c (see BenchOptions).
func (c *Client) Bench(ctx context.Context, id string, o BenchOptions) []BenchResult {
	if o.Samples <= 0 {
		o.Samples = 5
	}
	if o.VNCPort == 0 {
		o.VNCPort = 5900
	}
	if o.VNC == (VNCEncodings{}) {
		o.VNC = NoVNCDefault
	}
	var out []BenchResult
	times := func(op string, f func() error) {
		r := BenchResult{Op: op}
		for range o.Samples {
			start := time.Now()
			if err := f(); err != nil {
				r.Err = err
				break
			}
			r.Samples = append(r.Samples, time.Since(start))
		}
		out = append(out, r)
	}
	run := func(cmd ...string) error {
		var stderr bytes.Buffer
		code, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: cmd}, nil, io.Discard, &stderr, nil)
		if err == nil && code != 0 {
			err = fmt.Errorf("%s: exit %d: %s", strings.Join(cmd, " "), code, strings.TrimSpace(stderr.String()))
		}
		return err
	}

	// The mux first, once: everything after it rides on it.
	if !c.NoMux || c.Pool.Encrypted() {
		start := time.Now()
		_, _, err := c.session(ctx, id)
		r := BenchResult{Op: "open the runner's mux (once)", Samples: []time.Duration{time.Since(start)}}
		if err != nil {
			r.Samples, r.Err = nil, err
			if errors.Is(err, errNoMux) {
				r.Err = errors.New("this runner has no mux: it is reached the old way")
			}
		}
		out = append(out, r)
	}
	times("agent status (hub)", func() error {
		_, err := c.Placement(ctx, id)
		return err
	})
	ws := o.Workspace
	times("runner API request", func() error {
		info, err := c.Info(ctx, id)
		if ws == "" {
			ws = info.Workspace
		}
		return err
	})
	times("run a command (true)", func() error { return run("true") })
	times("start the chat's tool (first output)", func() error {
		first := make(chan struct{})
		var once sync.Once
		w := writerFunc(func(p []byte) (int, error) { once.Do(func() { close(first) }); return len(p), nil })
		errc := make(chan error, 1)
		go func() {
			_, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: []string{"sh", "-c", "echo ready; sleep 0.3"}}, nil, w, io.Discard, nil)
			errc <- err
		}()
		select {
		case <-first:
			return nil
		case err := <-errc:
			if err == nil {
				err = errors.New("no output")
			}
			return err
		}
	})
	out = append(out, c.benchTerminal(ctx, id, o.Samples)...)
	if ws != "" {
		times("files: list a folder", func() error { return run("ls", "-la", ws) })
		times("files: read a file", func() error {
			body, err := c.ReadFile(ctx, id, ws+"/.git/HEAD", false)
			if err != nil {
				return err
			}
			_, err = io.Copy(io.Discard, body)
			_ = body.Close()
			return err
		})
		times("diff (git diff --stat)", func() error { return run("git", "-C", ws, "diff", "--stat", "HEAD") })
	}
	if o.VNCPort > 0 {
		out = append(out, c.benchDesktop(ctx, id, o.VNCPort, o.VNC, o.Samples)...)
		for _, enc := range o.AlsoVNC {
			out = append(out, c.benchDesktop(ctx, id, o.VNCPort, enc, o.Samples)[0])
		}
	}
	if o.PreviewPort > 0 {
		times(fmt.Sprintf("preview page (1+%d requests)", o.Assets), func() error {
			return c.benchPage(ctx, id, o.PreviewPort, o.Assets)
		})
	}
	return out
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// benchTerminal opens a terminal (cat on a tty) and times keystrokes' echoes.
func (c *Client) benchTerminal(ctx context.Context, id string, samples int) []BenchResult {
	open := BenchResult{Op: "terminal: open, first echo"}
	keys := BenchResult{Op: "terminal: keystroke echo"}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	inR, inW := io.Pipe()
	echoes := make(chan struct{}, 64)
	w := writerFunc(func(p []byte) (int, error) {
		for range bytes.Count(p, []byte("x")) {
			echoes <- struct{}{}
		}
		return len(p), nil
	})
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := c.Run(ctx, id, runnerapi.ExecRequest{Command: []string{"cat"}, TTY: true, Rows: 24, Cols: 80}, inR, w, io.Discard, nil)
		done <- err
	}()
	key := func() error {
		if _, err := inW.Write([]byte("x")); err != nil {
			return err
		}
		select {
		case <-echoes:
			return nil
		case err := <-done:
			return fmt.Errorf("the terminal ended: %v", err)
		case <-time.After(30 * time.Second):
			return errors.New("no echo in 30s")
		}
	}
	if err := key(); err != nil {
		open.Err = err
		return []BenchResult{open}
	}
	open.Samples = []time.Duration{time.Since(start)}
	for range samples * 2 {
		t := time.Now()
		if err := key(); err != nil {
			keys.Err = err
			break
		}
		keys.Samples = append(keys.Samples, time.Since(t))
	}
	_ = inW.Close()
	return []BenchResult{open, keys}
}

// benchDesktop times the desktop: connecting to its first whole frame, and
// moving the pointer to the update that follows.
func (c *Client) benchDesktop(ctx context.Context, id string, port int, enc VNCEncodings, samples int) []BenchResult {
	first := BenchResult{Op: fmt.Sprintf("desktop: first frame (quality %d, compression %d)", enc.Quality, enc.Compress)}
	input := BenchResult{Op: "desktop: pointer move to frame"}
	for i := range samples {
		start := time.Now()
		conn, err := c.Dial(ctx, id, port)
		if err != nil {
			first.Err = err
			break
		}
		v, err := rfbOpen(conn, enc)
		// The first update may only say the desktop's size: ask until
		// the pixels come.
		for rects := 0; err == nil && rects == 0; {
			if err = v.request(false); err == nil {
				rects, err = v.update(time.Now().Add(time.Minute))
			}
		}
		if err != nil {
			_ = conn.Close()
			first.Err = err
			break
		}
		first.Samples = append(first.Samples, time.Since(start))
		first.Bytes = v.read
		if i == 0 {
			// Moving across the page, to where something follows the pointer.
			for j := range samples * 2 {
				t := time.Now()
				x, y := v.w/4+(j%2)*v.w/2, v.h/2+j*7%40
				var rects int
				for rects == 0 && err == nil {
					if err = v.pointer(x, y); err == nil {
						rects, err = v.update(time.Now().Add(10 * time.Second))
					}
				}
				if err != nil {
					input.Err = err
					break
				}
				input.Samples = append(input.Samples, time.Since(t))
			}
		}
		_ = conn.Close()
	}
	return []BenchResult{first, input}
}

// benchPage loads a page as a preview does: its index, then assets requests
// six at a time on connections kept open, as the daemon's preview proxy has.
func (c *Client) benchPage(ctx context.Context, id string, port, assets int) error {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return c.Dial(ctx, id, port)
		},
		MaxIdleConnsPerHost: 32,
	}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	get := func(path string) error {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		resp, err := cl.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.Body.Close()
	}
	if err := get("/"); err != nil {
		return err
	}
	work := make(chan int)
	errs := make(chan error, 6)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			for i := range work {
				if err := get("/?asset=" + strconv.Itoa(i)); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	for i := range assets {
		work <- i
	}
	close(work)
	wg.Wait()
	select {
	case err := <-errs:
		return err
	default:
		return nil
	}
}

// BenchTable is results as a table: each operation's cold (first) and
// median time.
func BenchTable(results []BenchResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-48s %9s %9s %s\n", "operation", "first", "median", "")
	for _, r := range results {
		if r.Err != nil && len(r.Samples) == 0 {
			fmt.Fprintf(&b, "%-48s %9s %9s %v\n", r.Op, "-", "-", r.Err)
			continue
		}
		note := ""
		if r.Bytes > 0 {
			note = fmt.Sprintf("%d KiB", r.Bytes>>10)
		}
		if r.Err != nil {
			note += " (" + r.Err.Error() + ")"
		}
		fmt.Fprintf(&b, "%-48s %9s %9s %s\n", r.Op, ms(r.Samples[0]), ms(r.Median()), note)
	}
	return b.String()
}

func ms(d time.Duration) string { return strconv.FormatInt(d.Milliseconds(), 10) + " ms" }
