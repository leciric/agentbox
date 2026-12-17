package hub

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"agentbox/hubapi"
)

// TestTurnSurvivesAReplicaGoing is an AI tool's turn streaming from a
// runner to its daemon, on a stream of the daemon's mux through hub replica
// A, as A goes away: A drains without waiting for the stream, which is
// resumable, and closes; the daemon dials again, through B, and the turn
// carries on where it stopped, on the same stream, its output whole, once,
// and in order, the daemon's input reaching the runner too.
//
// Twice: with the runner's tunnel on A, and on B with the daemon's
// connection through A, which passes it on to B.
func TestTurnSurvivesAReplicaGoing(t *testing.T) {
	for _, tunnelOnA := range []bool{true, false} {
		name := "runner on B"
		if tunnelOnA {
			name = "runner on A"
		}
		t.Run(name, func(t *testing.T) {
			eachDatabase(t, func(t *testing.T, dsn string) {
				testTurnSurvivesAReplicaGoing(t, dsn, tunnelOnA)
			})
		})
	}
}

func testTurnSurvivesAReplicaGoing(t *testing.T, dsn string, tunnelOnA bool) {
	const before, total = 100, 3000
	rs := newReplicas(t, dsn, 2)
	a, b := rs[0], rs[1]
	svc := service(t, a, b)
	h := &poolHub{testHub: a.testHub}
	h.token = h.newToken(hubapi.PoolTokenUser, "ana")
	h.secret = h.newToken(hubapi.PoolTokenRunner, "")
	p, _ := h.place(h.token, "a")
	c := h.claim("pod-1", 0)

	// The runner's mux, as internal/runner serves it: a yamux session on a
	// resumable WebSocket. Its one stream is a turn: the daemon's prompt
	// in, output out, then, once the daemon says so, the rest.
	var resumes hubapi.ResumeServer
	var dials, resumed atomic.Int32
	runner := http.NewServeMux()
	runner.HandleFunc("/v1/mux", func(w http.ResponseWriter, r *http.Request) {
		dials.Add(1)
		if r.Header.Get(hubapi.HeaderResumeOffset) != "" {
			resumed.Add(1)
		}
		conn, err := resumes.Accept(w, r, nil)
		if conn == nil || err != nil {
			return
		}
		session, err := yamux.Server(conn, hubapi.ResumableTunnelConfig())
		if err != nil {
			return
		}
		defer func() { _ = session.Close() }()
		st, err := session.Accept()
		if err != nil {
			return
		}
		defer func() { _ = st.Close() }()
		in := bufio.NewScanner(st)
		if !in.Scan() || in.Text() != "prompt" {
			return
		}
		for i := range before {
			_, _ = fmt.Fprintf(st, "output %d\n", i)
		}
		if !in.Scan() || in.Text() != "go on" {
			return
		}
		for i := before; i < total; i++ {
			_, _ = fmt.Fprintf(st, "output %d\n", i)
			if i%100 == 0 {
				time.Sleep(time.Millisecond)
			}
		}
		_, _ = fmt.Fprintf(st, "end of turn\n")
		_, _ = st.Read(make([]byte, 1)) // until the daemon has it all
	})
	tunnelHub := svc.URL
	if !tunnelOnA {
		tunnelHub = b.http.URL
	}
	runTestRunner(t, tunnelHub, c.RunnerToken, runner)
	if tunnelOnA {
		waitHeld(t, a, b, p.ID)
	} else {
		waitHeld(t, b, a, p.ID)
	}

	// The daemon, through the Service, which sends it to A.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	via := make(chan string, 8)
	conn, resumable, err := hubapi.DialResumable(ctx, func(ctx context.Context, header http.Header) (*websocket.Conn, *http.Response, error) {
		header.Set("Authorization", "Bearer "+h.token)
		ws, resp, err := websocket.Dial(ctx, hubapi.WebSocketURL(svc.URL)+hubapi.PoolRunnerAPI(p.ID)+"/v1/mux", &websocket.DialOptions{HTTPHeader: header})
		if err == nil {
			if a.server.Draining() {
				via <- "b"
			} else {
				via <- "a"
			}
		}
		return ws, resp, err
	})
	if err != nil || !resumable {
		t.Fatalf("dialling the mux: resumable %t, %v", resumable, err)
	}
	if v := <-via; v != "a" {
		t.Fatalf("the daemon's connection went to %s", v)
	}
	session, err := yamux.Client(conn, hubapi.ResumableTunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	turn, err := session.Open()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(turn, "prompt\n")
	out := bufio.NewScanner(turn)
	next := 0
	read := func(upTo int) {
		t.Helper()
		for next < upTo {
			if !out.Scan() {
				t.Fatalf("the turn's output ended after %d lines: %v", next, out.Err())
			}
			if want := fmt.Sprintf("output %d", next); out.Text() != want {
				t.Fatalf("line %d of the turn's output is %q, want %q", next, out.Text(), want)
			}
			next++
		}
	}
	read(before / 2)

	// A goes away mid-turn. Its drain doesn't wait for the turn.
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelDrain()
	start := time.Now()
	a.server.Drain(drainCtx)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("A's drain took %s, waiting for a stream that resumes", took)
	}
	waitHeld(t, b, a, p.ID)
	// And A's process ends: every connection it still has is cut.
	a.http.CloseClientConnections()
	a.http.Close()
	a.internal.Close()

	// The rest of the turn, which the runner sends only once it hears from
	// the daemon after A is gone.
	_, _ = fmt.Fprintf(turn, "go on\n")
	read(total)
	if !out.Scan() || out.Text() != "end of turn" {
		t.Fatalf("after the turn's output: %q, %v", out.Text(), out.Err())
	}
	if resumed.Load() < 1 {
		t.Fatalf("the stream never resumed: %d dials", dials.Load())
	}
	if v := <-via; v != "b" {
		t.Fatalf("the daemon's connection came back through %s", v)
	}
	if session.IsClosed() {
		t.Fatal("the daemon's mux closed")
	}
}
