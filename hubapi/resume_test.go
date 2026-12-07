package hubapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

// cutter is a TCP proxy whose connections the test can cut all at once, as
// a hub replica going away does.
type cutter struct {
	l     net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func newCutter(t *testing.T, target string) *cutter {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &cutter{l: l}
	t.Cleanup(func() { _ = l.Close(); c.cut() })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			c.mu.Lock()
			c.conns = append(c.conns, in, out)
			c.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
		}
	}()
	return c
}

func (c *cutter) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.conns {
		_ = conn.Close()
	}
	c.conns = nil
}

// TestResumableStreamSurvivesCuts streams lines both ways over a yamux
// session on a resumable WebSocket while its connection is cut again and
// again: every line arrives, once and in order, and the session never
// notices.
func TestResumableStreamSurvivesCuts(t *testing.T) {
	var rs ResumeServer
	const lines = 20000
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := rs.Accept(w, r, nil)
		if err != nil || conn == nil {
			return
		}
		session, err := yamux.Server(conn, ResumableTunnelConfig())
		if err != nil {
			return
		}
		defer func() { _ = session.Close() }()
		for {
			st, err := session.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = st.Close() }()
				// Echo each line back, numbered by this end too, and
				// stream lines of its own.
				go func() {
					for i := range lines {
						_, _ = fmt.Fprintf(st, "server %d\n", i)
					}
				}()
				sc := bufio.NewScanner(st)
				for sc.Scan() {
					_, _ = fmt.Fprintf(st, "echo %s\n", sc.Text())
				}
			}()
		}
	}))
	defer srv.Close()
	cut := newCutter(t, strings.TrimPrefix(srv.URL, "http://"))
	conn, resumable, err := DialResumable(context.Background(), func(ctx context.Context, h http.Header) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws://"+cut.l.Addr().String(), &websocket.DialOptions{HTTPHeader: h})
	})
	if err != nil || !resumable {
		t.Fatal(resumable, err)
	}
	session, err := yamux.Client(conn, ResumableTunnelConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	st, err := session.Open()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for i := range lines {
			_, _ = fmt.Fprintf(st, "client %d\n", i)
		}
	}()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(30 * time.Millisecond):
				cut.cut()
			}
		}
	}()
	sc := bufio.NewScanner(st)
	var server, echo int
	deadline := time.After(30 * time.Second)
	for server < lines || echo < lines {
		select {
		case <-deadline:
			t.Fatalf("after 30s: %d of the server's lines, %d echoes", server, echo)
		default:
		}
		if !sc.Scan() {
			t.Fatalf("the stream ended after %d of the server's lines and %d echoes: %v", server, echo, sc.Err())
		}
		switch line := sc.Text(); line {
		case fmt.Sprintf("server %d", server):
			server++
		case fmt.Sprintf("echo client %d", echo):
			echo++
		default:
			t.Fatalf("got %q, wanting server %d or echo client %d", line, server, echo)
		}
	}
}

// TestResumableEnds: a stream closed at one end ends at the other, and one
// whose far end has forgotten it ends when it tries to resume.
func TestResumableEnds(t *testing.T) {
	var rs ResumeServer
	accepted := make(chan net.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := rs.Accept(w, r, nil); err == nil && conn != nil {
			accepted <- conn
			<-conn.(*ResumeConn).Done()
		}
	}))
	defer srv.Close()
	cut := newCutter(t, strings.TrimPrefix(srv.URL, "http://"))
	dial := func(ctx context.Context, h http.Header) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws://"+cut.l.Addr().String(), &websocket.DialOptions{HTTPHeader: h})
	}

	conn, _, err := DialResumable(context.Background(), dial)
	if err != nil {
		t.Fatal(err)
	}
	far := <-accepted
	_, _ = conn.Write([]byte("bye"))
	_ = conn.Close()
	b, err := io.ReadAll(far)
	if string(b) != "bye" || err != nil {
		t.Fatalf("the far end read %q, %v", b, err)
	}

	conn, _, err = DialResumable(context.Background(), dial)
	if err != nil {
		t.Fatal(err)
	}
	far = <-accepted
	far.(*ResumeConn).End(errors.New("forgotten"))
	cut.cut()
	_, err = conn.Read(make([]byte, 1))
	if !errors.Is(err, ErrResumeGone) {
		t.Fatalf("reading a stream the far end forgot: %v", err)
	}
}

// TestNotResumable: a far end from before resuming gets a plain WebSocket.
func TestNotResumable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = ws.Write(r.Context(), websocket.MessageBinary, []byte("old"))
		_ = ws.Close(websocket.StatusNormalClosure, "")
	}))
	defer srv.Close()
	conn, resumable, err := DialResumable(context.Background(), func(ctx context.Context, h http.Header) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{HTTPHeader: h})
	})
	if err != nil || resumable {
		t.Fatal(resumable, err)
	}
	b, _ := io.ReadAll(conn)
	if string(b) != "old" {
		t.Fatalf("read %q", b)
	}
}
