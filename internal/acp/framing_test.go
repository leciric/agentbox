package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

// chanHandler hands each notification and request to a channel, so a test
// waits for what it needs instead of sleeping.
type chanHandler struct {
	events chan string
	reqs   chan func(any, error)
}

func newChanHandler() *chanHandler {
	return &chanHandler{events: make(chan string, 32), reqs: make(chan func(any, error), 8)}
}

func (h *chanHandler) Notify(method string, params json.RawMessage) {
	h.events <- method + " " + string(params)
}

func (h *chanHandler) Request(method string, params json.RawMessage, reply func(any, error)) {
	h.events <- "request " + method + " " + string(params)
	h.reqs <- reply
}

// syncBuf is the client's output, written from the goroutines that reply.
type syncBuf struct {
	mu    sync.Mutex
	b     bytes.Buffer
	wrote chan struct{}
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.b.Write(p)
	select {
	case s.wrote <- struct{}{}:
	default:
	}
	return n, err
}

func (s *syncBuf) lines() []message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []message
	for _, l := range strings.Split(strings.TrimSpace(s.b.String()), "\n") {
		var m message
		if l != "" && json.Unmarshal([]byte(l), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

type failWriter struct{ err error }

func (f failWriter) Write([]byte) (int, error) { return 0, f.err }

// rig is a connection fed from a pipe the test writes raw bytes to.
type rig struct {
	c   *Conn
	h   *chanHandler
	in  *io.PipeWriter
	out *syncBuf
}

func newRig(t *testing.T, o ConnOptions) *rig {
	t.Helper()
	r, w := io.Pipe()
	h := newChanHandler()
	out := &syncBuf{wrote: make(chan struct{}, 16)}
	c := NewConnWith(r, out, h, o)
	t.Cleanup(func() { _ = w.Close() })
	return &rig{c: c, h: h, in: w, out: out}
}

func (g *rig) feed(t *testing.T, s string) {
	t.Helper()
	if _, err := io.WriteString(g.in, s); err != nil {
		t.Fatal(err)
	}
}

func TestFramingSurvivesNoiseAndSplitWrites(t *testing.T) {
	t.Parallel()
	g := newRig(t, ConnOptions{})
	// Blank lines, a log line, JSON that isn't a message, a response nobody
	// asked for, and ids that aren't numbers: all ignored, none stop the reader.
	g.feed(t, "\n\r\n   \n")
	g.feed(t, "WARN something on stdout\n")
	g.feed(t, "[1,2,3]\n")
	g.feed(t, `"a string"`+"\n")
	g.feed(t, `{"jsonrpc":"2.0","id":99,"result":{}}`+"\n")
	g.feed(t, `{"jsonrpc":"2.0","id":"not-a-number","result":{}}`+"\n")
	g.feed(t, `{"jsonrpc":"2.0","id":null,"result":{}}`+"\n")
	g.feed(t, `{"jsonrpc":"2.0","method":"a","params":{"n":`) // a message split across writes
	g.feed(t, `1}}`+"\r\n")                                   // CRLF line ending
	if got := <-g.h.events; got != `a {"n":1}` {
		t.Fatalf("got %q", got)
	}
	// A notification without params arrives with none.
	g.feed(t, `{"jsonrpc":"2.0","method":"b"}`+"\n")
	if got := <-g.h.events; got != "b " {
		t.Fatalf("got %q", got)
	}
}

func TestFramingLargeLine(t *testing.T) {
	t.Parallel()
	g := newRig(t, ConnOptions{})
	big := strings.Repeat("x", 3<<20) // a tool call carrying a whole file, far over the buffer
	g.feed(t, `{"jsonrpc":"2.0","method":"session/update","params":{"t":"`+big+`"}}`+"\n")
	if got := <-g.h.events; len(got) != len(`session/update {"t":""}`)+len(big) {
		t.Fatalf("got %d bytes", len(got))
	}
}

func TestFramingLastLineWithoutNewline(t *testing.T) {
	t.Parallel()
	g := newRig(t, ConnOptions{})
	g.feed(t, `{"jsonrpc":"2.0","method":"last","params":1}`) // the adapter died mid-write of the newline
	_ = g.in.Close()
	if got := <-g.h.events; got != "last 1" {
		t.Fatalf("got %q", got)
	}
	<-g.c.Done()
	if !errors.Is(g.c.Err(), ErrClosed) {
		t.Fatalf("Err() = %v", g.c.Err())
	}
}

func TestReadErrorEndsTheConnection(t *testing.T) {
	t.Parallel()
	g := newRig(t, ConnOptions{})
	boom := errors.New("pipe broke")
	done := make(chan error, 1)
	go func() { done <- g.c.Call(context.Background(), "session/prompt", nil, nil) }()
	<-g.out.wrote
	_ = g.in.CloseWithError(boom)
	if err := <-done; !errors.Is(err, boom) {
		t.Fatalf("Call() = %v, want the read error", err)
	}
	<-g.c.Done()
	if !errors.Is(g.c.Err(), boom) || errors.Is(g.c.Err(), ErrClosed) {
		t.Fatalf("Err() = %v", g.c.Err())
	}
	// Notifying still tries the writer; calling fails at once with the reason.
	if err := g.c.Call(context.Background(), "x", nil, nil); !errors.Is(err, boom) {
		t.Fatalf("Call() after = %v", err)
	}
}

func TestResponsesMatchByIDOutOfOrder(t *testing.T) {
	t.Parallel()
	g := newRig(t, ConnOptions{})
	type res struct {
		n   int
		out struct{ V string }
		err error
	}
	ch := make(chan res, 2)
	call := func(n int) {
		var r res
		r.n = n
		r.err = g.c.Call(context.Background(), "m", map[string]int{"n": n}, &r.out)
		ch <- r
	}
	go call(1)
	<-g.out.wrote
	go call(2)
	<-g.out.wrote
	reqs := g.out.lines()
	if len(reqs) != 2 {
		t.Fatalf("sent %d requests", len(reqs))
	}
	byN := map[string]string{}
	for _, m := range reqs {
		byN[string(m.Params)] = string(m.ID)
	}
	// Answer the second request first; each caller still gets its own answer.
	g.feed(t, `{"jsonrpc":"2.0","id":`+byN[`{"n":2}`]+`,"result":{"V":"two"}}`+"\n")
	if r := <-ch; r.err != nil || r.out.V != "two" || r.n != 2 {
		t.Fatalf("first answer = %+v", r)
	}
	g.feed(t, `{"jsonrpc":"2.0","id":`+byN[`{"n":1}`]+`,"result":{"V":"one"}}`+"\n")
	if r := <-ch; r.err != nil || r.out.V != "one" || r.n != 1 {
		t.Fatalf("second answer = %+v", r)
	}
}

func TestCallErrorPaths(t *testing.T) {
	t.Parallel()
	t.Run("unencodable params", func(t *testing.T) {
		t.Parallel()
		g := newRig(t, ConnOptions{})
		if err := g.c.Call(context.Background(), "m", make(chan int), nil); err == nil {
			t.Fatal("sent a channel")
		}
		if err := g.c.Notify("m", make(chan int)); err == nil {
			t.Fatal("notified a channel")
		}
	})
	t.Run("write fails", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("stdin closed")
		r, w := io.Pipe()
		t.Cleanup(func() { _ = w.Close() })
		c := NewConn(r, failWriter{boom}, newChanHandler())
		if err := c.Call(context.Background(), "m", nil, nil); !errors.Is(err, boom) {
			t.Fatalf("Call() = %v", err)
		}
		c.mu.Lock()
		left := len(c.pending)
		c.mu.Unlock()
		if left != 0 {
			t.Fatalf("%d calls left pending after a failed write", left)
		}
		if err := c.Notify("m", nil); !errors.Is(err, boom) {
			t.Fatalf("Notify() = %v", err)
		}
	})
	t.Run("context cancelled", func(t *testing.T) {
		t.Parallel()
		g := newRig(t, ConnOptions{})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- g.c.Call(ctx, "m", nil, nil) }()
		<-g.out.wrote
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("Call() = %v", err)
		}
		g.c.mu.Lock()
		left := len(g.c.pending)
		g.c.mu.Unlock()
		if left != 0 {
			t.Fatalf("%d calls left pending after a cancel", left)
		}
		// The late answer to a forgotten call is dropped without harm.
		g.feed(t, `{"jsonrpc":"2.0","id":1,"result":{}}`+"\n")
		g.feed(t, `{"jsonrpc":"2.0","method":"after"}`+"\n")
		if got := <-g.h.events; got != "after " {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("response doesn't fit the result", func(t *testing.T) {
		t.Parallel()
		g := newRig(t, ConnOptions{})
		done := make(chan error, 1)
		var out struct{ N int }
		go func() { done <- g.c.Call(context.Background(), "m", nil, &out) }()
		<-g.out.wrote
		g.feed(t, `{"jsonrpc":"2.0","id":1,"result":{"N":"text"}}`+"\n")
		if err := <-done; err == nil || !strings.Contains(err.Error(), "m: reading the response") {
			t.Fatalf("Call() = %v", err)
		}
	})
	t.Run("error with data", func(t *testing.T) {
		t.Parallel()
		g := newRig(t, ConnOptions{})
		done := make(chan error, 1)
		go func() { done <- g.c.Call(context.Background(), "m", nil, nil) }()
		<-g.out.wrote
		g.feed(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"bad params","data":{"field":"cwd"}}}`+"\n")
		err := <-done
		var rpc *Error
		if !errors.As(err, &rpc) || rpc.Code != -32602 || err.Error() != `m: bad params: {"field":"cwd"}` {
			t.Fatalf("Call() = %v", err)
		}
		if got := (&Error{Message: "x", Data: json.RawMessage("null")}).Error(); got != "x" {
			t.Fatalf("null data: %q", got)
		}
	})
}

func TestRepliesToTheAgentsRequests(t *testing.T) {
	t.Parallel()
	g := newRig(t, ConnOptions{})
	ask := func(id, method string) func(any, error) {
		g.feed(t, `{"jsonrpc":"2.0","id":`+id+`,"method":"`+method+`","params":{}}`+"\n")
		<-g.h.events
		return <-g.h.reqs
	}
	wait := func(n int) []message {
		for {
			if l := g.out.lines(); len(l) >= n {
				return l
			}
			<-g.out.wrote
		}
	}
	ask("1", "a")(nil, errors.New("disk on fire")) // a plain error becomes an internal error
	ask("2", "b")(make(chan int), nil)             // a result that can't be encoded too
	ask("3", "c")(map[string]int{"ok": 1}, nil)
	ask(`"s-4"`, "d")(nil, &Error{Code: CodeAuthRequired, Message: "log in", Data: json.RawMessage(`{"u":1}`)})
	got := wait(4)
	byID := map[string]message{}
	for _, m := range got {
		byID[string(m.ID)] = m
	}
	if m := byID["1"]; m.Error == nil || m.Error.Code != CodeInternalError || m.Error.Message != "disk on fire" || m.Result != nil {
		t.Errorf("plain error answered %+v", m)
	}
	if m := byID["2"]; m.Error == nil || m.Error.Code != CodeInternalError || m.Result != nil {
		t.Errorf("unencodable result answered %+v", m)
	}
	if m := byID["3"]; m.Error != nil || string(m.Result) != `{"ok":1}` {
		t.Errorf("result answered %+v", m)
	}
	if m := byID[`"s-4"`]; m.Error == nil || m.Error.Code != CodeAuthRequired || string(m.Error.Data) != `{"u":1}` {
		t.Errorf("rpc error answered %+v", m)
	}
}

func TestOrphanResponsesAndFirstID(t *testing.T) {
	t.Parallel()
	type orphan struct {
		result string
		err    *Error
	}
	orphans := make(chan orphan, 4)
	g := newRig(t, ConnOptions{FirstID: 100, Orphan: func(r json.RawMessage, e *Error) { orphans <- orphan{string(r), e} }})

	// The first request of a reattached connection is above any the last client sent.
	done := make(chan error, 1)
	go func() { done <- g.c.Call(context.Background(), "m", nil, nil) }()
	<-g.out.wrote
	if m := g.out.lines()[0]; string(m.ID) != "100" {
		t.Fatalf("first id = %s", m.ID)
	}
	// An answer to the last client's request goes to Orphan; an unknown id above FirstID is dropped.
	g.feed(t, `{"jsonrpc":"2.0","id":7,"result":{"late":true}}`+"\n")
	g.feed(t, `{"jsonrpc":"2.0","id":8,"error":{"code":1,"message":"nope"}}`+"\n")
	g.feed(t, `{"jsonrpc":"2.0","id":500,"result":{}}`+"\n")
	g.feed(t, `{"jsonrpc":"2.0","id":100,"result":{}}`+"\n")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if o := <-orphans; o.result != `{"late":true}` || o.err != nil {
		t.Errorf("orphan 1 = %+v", o)
	}
	if o := <-orphans; o.err == nil || o.err.Message != "nope" {
		t.Errorf("orphan 2 = %+v", o)
	}
	select {
	case o := <-orphans:
		t.Errorf("an id above FirstID reached Orphan: %+v", o)
	default:
	}
}
