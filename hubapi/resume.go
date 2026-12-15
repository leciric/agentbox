package hubapi

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

// A resumable WebSocket outlives the connection it is on. A hub replica going
// away closes every connection through it once its drain runs out, and a
// stream through the hub — a daemon's mux to its runner, with the AI tool's
// turn on it — would end with it. Resumable, both ends keep the stream's
// state instead: the dialler dials again, through whichever replica the
// Service picks, and the two carry on from the byte each had received, so
// whatever rides on it (a yamux session) sees a pause and no more.
//
// The dialler names the stream with HeaderResume, an ID it picked, on every
// dial; on the first, without HeaderResumeOffset. Each dial after carries
// HeaderResumeOffset, the bytes it has received, and the far end answers the
// upgrade with its own in HeaderResumeOffset: each side sends again from what
// the other has. A far end that doesn't know the ID (a new process) answers
// 410, and the stream ends there. A far end from before resuming answers the
// upgrade without the header: the WebSocket is then a plain one, as before.
//
// On the WebSocket each message starts with its kind: resumeData, bytes of
// the stream; resumeAck, the eight-byte count of bytes received, so the
// sender can let go of them, sent now and then and as a heartbeat; resumeClose,
// the stream ends for good. Bytes sent and not yet acknowledged are kept
// (up to resumeMaxUnacked, after which writes wait) to be sent again.
//
// The hub needs nothing of this: it only passes the WebSocket on. It does see
// the header, and doesn't hold a drain up for a stream that will resume.
const (
	HeaderResume       = "Agentbox-Resume"
	HeaderResumeOffset = "Agentbox-Resume-Offset"
)

const (
	resumeData  byte = 0
	resumeAck   byte = 1
	resumeClose byte = 2
)

var (
	// ResumeGrace is how long a resumable stream waits for its connection
	// to come back before it ends: the dialler dials again until then, and
	// the far end waits as long for it.
	ResumeGrace = time.Minute
	// resumeHeartbeat is how often each end acknowledges what it has
	// received, whether or not it changed, and resumeSilence how long it
	// may hear nothing before it takes the connection to be gone.
	resumeHeartbeat = 5 * time.Second
	resumeSilence   = 20 * time.Second
	// resumeAckEvery acknowledges at least every so many bytes received.
	resumeAckEvery int64 = 64 << 10
	// resumeMaxUnacked is how much a writer may have sent and not had
	// acknowledged before its writes wait.
	resumeMaxUnacked = 16 << 20
	// resumeChunk is the most a data message carries.
	resumeChunk = 64 << 10
)

// ErrResumeGone is a resumable stream's far end not knowing it any more: a
// process started since, or it gave up waiting.
var ErrResumeGone = errors.New("the far end no longer has this stream")

// ResumableTunnelConfig is TunnelConfig for a yamux session on a resumable
// stream: it can pause for as long as a stream waits to resume without the
// session taking its keepalive's missing answer for a dead connection.
func ResumableTunnelConfig() *yamux.Config {
	c := TunnelConfig()
	c.ConnectionWriteTimeout = ResumeGrace + 30*time.Second
	return c
}

// ResumeConn is one end of a resumable stream, a net.Conn whose WebSocket
// may change underneath it.
type ResumeConn struct {
	id string
	// attach is held while a connection is taken over, from the offsets'
	// exchange to its use, so two can't interleave.
	attach sync.Mutex
	// lost is called, outside mu, each time the connection drops while
	// the stream goes on: the dialler dials again, the far end waits.
	lost func(*ResumeConn)

	mu   sync.Mutex
	cond *sync.Cond
	// out is what was written and not yet acknowledged: bytes
	// [outBase, outBase+len(out)) of the stream.
	out     []byte
	outBase int64
	// in is what was received and not yet read; recv counts every byte
	// received, and acked the count last acknowledged.
	in         []byte
	recv       int64
	acked      int64
	ackNeeded  bool
	ws         *websocket.Conn
	gen        uint64 // which connection; goroutines of an older one stop
	lastHeard  time.Time
	detachedAt time.Time
	closing    bool // Close asked: send what is left, then resumeClose
	closed     bool
	err        error // what Read and Write answer once closed
	done       chan struct{}
}

func newResumeConn(id string, lost func(*ResumeConn)) *ResumeConn {
	c := &ResumeConn{id: id, lost: lost, done: make(chan struct{}), detachedAt: time.Now()}
	c.cond = sync.NewCond(&c.mu)
	return c
}

// ID is the stream's name.
func (c *ResumeConn) ID() string { return c.id }

// Done is closed once the stream has ended.
func (c *ResumeConn) Done() <-chan struct{} { return c.done }

// Received is how many bytes of the stream have come in.
func (c *ResumeConn) Received() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recv
}

// detach drops the connection gen, if it is still the current one.
func (c *ResumeConn) detach(gen uint64) {
	c.mu.Lock()
	if c.gen != gen || c.ws == nil {
		c.mu.Unlock()
		return
	}
	ws := c.ws
	c.ws = nil
	c.gen++
	c.detachedAt = time.Now()
	closed := c.closed
	c.cond.Broadcast()
	c.mu.Unlock()
	_ = ws.CloseNow()
	if !closed && c.lost != nil {
		go c.lost(c)
	}
}

// use makes ws the stream's connection, the far end having received peerRecv
// bytes: what it hasn't is sent again. The previous connection, if any, must
// be gone (detach).
func (c *ResumeConn) use(ws *websocket.Conn, peerRecv int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		_ = ws.CloseNow()
		return c.err
	}
	if c.ws != nil {
		_ = ws.CloseNow()
		return errors.New("the stream already has a connection")
	}
	if peerRecv < c.outBase || peerRecv > c.outBase+int64(len(c.out)) {
		err := fmt.Errorf("the far end has %d bytes of the stream, and this end kept %d to %d", peerRecv, c.outBase, c.outBase+int64(len(c.out)))
		_ = ws.CloseNow()
		c.endLocked(err)
		return err
	}
	c.trimLocked(peerRecv)
	ws.SetReadLimit(int64(resumeChunk) + 16)
	c.ws = ws
	c.gen++
	c.lastHeard = time.Now()
	c.ackNeeded = c.recv != c.acked
	gen := c.gen
	go c.reader(ws, gen)
	go c.writer(ws, gen, peerRecv)
	go c.heartbeat(gen)
	c.cond.Broadcast()
	return nil
}

func (c *ResumeConn) trimLocked(to int64) {
	if to <= c.outBase {
		return
	}
	n := to - c.outBase
	if n > int64(len(c.out)) {
		n = int64(len(c.out))
	}
	c.out = c.out[n:]
	c.outBase += n
	if len(c.out) == 0 {
		c.out = nil // let the old array go
	}
	c.cond.Broadcast()
}

func (c *ResumeConn) reader(ws *websocket.Conn, gen uint64) {
	for {
		_, msg, err := ws.Read(context.Background())
		if err != nil || len(msg) == 0 {
			c.detach(gen)
			return
		}
		c.mu.Lock()
		if c.gen != gen {
			// Dropped meanwhile: what came after isn't counted, so the far
			// end sends it again on the next connection.
			c.mu.Unlock()
			return
		}
		c.lastHeard = time.Now()
		switch msg[0] {
		case resumeData:
			if !c.closing {
				c.in = append(c.in, msg[1:]...)
			}
			c.recv += int64(len(msg) - 1)
			if c.recv-c.acked >= resumeAckEvery {
				c.ackNeeded = true
			}
			c.cond.Broadcast()
		case resumeAck:
			if len(msg) == 9 {
				c.trimLocked(int64(binary.BigEndian.Uint64(msg[1:])))
			}
		case resumeClose:
			c.endLocked(errPeerClosed)
			c.mu.Unlock()
			_ = ws.Close(websocket.StatusNormalClosure, "")
			return
		}
		c.mu.Unlock()
	}
}

// errPeerClosed is the far end having closed the stream: Read answers EOF
// once what came before is read.
var errPeerClosed = errors.New("closed by the far end")

func (c *ResumeConn) writer(ws *websocket.Conn, gen uint64, pos int64) {
	ctx := context.Background()
	for {
		c.mu.Lock()
		for c.gen == gen && !c.closed && !c.ackNeeded && pos == c.outBase+int64(len(c.out)) && !c.closing {
			c.cond.Wait()
		}
		if c.gen != gen || c.closed {
			c.mu.Unlock()
			return
		}
		if c.ackNeeded {
			c.ackNeeded = false
			c.acked = c.recv
			msg := make([]byte, 9)
			msg[0] = resumeAck
			binary.BigEndian.PutUint64(msg[1:], uint64(c.recv))
			c.mu.Unlock()
			if ws.Write(ctx, websocket.MessageBinary, msg) != nil {
				c.detach(gen)
				return
			}
			continue
		}
		if pos < c.outBase {
			pos = c.outBase
		}
		end := c.outBase + int64(len(c.out))
		if pos == end {
			// closing, with everything sent: say so, and end.
			c.endLocked(net.ErrClosed)
			c.mu.Unlock()
			_ = ws.Write(ctx, websocket.MessageBinary, []byte{resumeClose})
			_ = ws.Close(websocket.StatusNormalClosure, "")
			return
		}
		n := end - pos
		if n > int64(resumeChunk) {
			n = int64(resumeChunk)
		}
		msg := make([]byte, 1+n)
		msg[0] = resumeData
		copy(msg[1:], c.out[pos-c.outBase:pos-c.outBase+n])
		c.mu.Unlock()
		if ws.Write(ctx, websocket.MessageBinary, msg) != nil {
			c.detach(gen)
			return
		}
		pos += n
	}
}

// heartbeat acknowledges now and then, which the far end takes as a sign of
// life, and drops the connection once the far end has been silent too long.
func (c *ResumeConn) heartbeat(gen uint64) {
	t := time.NewTicker(resumeHeartbeat)
	defer t.Stop()
	for range t.C {
		c.mu.Lock()
		if c.gen != gen || c.closed {
			c.mu.Unlock()
			return
		}
		silent := time.Since(c.lastHeard) > resumeSilence
		c.ackNeeded = true
		c.cond.Broadcast()
		c.mu.Unlock()
		if silent {
			c.detach(gen)
			return
		}
	}
}

// endLocked ends the stream with err.
func (c *ResumeConn) endLocked(err error) {
	if c.closed {
		return
	}
	c.closed, c.err = true, err
	c.out = nil
	close(c.done)
	c.cond.Broadcast()
}

// End ends the stream with err without telling the far end, which finds out
// when it next resumes: for an end that gave up.
func (c *ResumeConn) End(err error) {
	c.mu.Lock()
	ws := c.ws
	c.endLocked(err)
	c.mu.Unlock()
	if ws != nil {
		_ = ws.CloseNow()
	}
}

func (c *ResumeConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.in) == 0 && !c.closed && !c.closing {
		c.cond.Wait()
	}
	if c.closing && !c.closed {
		return 0, net.ErrClosed
	}
	if len(c.in) > 0 {
		n := copy(p, c.in)
		c.in = c.in[n:]
		if len(c.in) == 0 {
			c.in = nil
		}
		return n, nil
	}
	if errors.Is(c.err, errPeerClosed) {
		return 0, io.EOF
	}
	return 0, c.err
}

func (c *ResumeConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.out) >= resumeMaxUnacked && !c.closed && !c.closing {
		c.cond.Wait()
	}
	if c.closed || c.closing {
		return 0, net.ErrClosed
	}
	c.out = append(c.out, p...)
	c.cond.Broadcast()
	return len(p), nil
}

// Close ends the stream for good, at once: what was written is sent after,
// if there is a connection to send it on within a second, and the far end
// told.
func (c *ResumeConn) Close() error {
	c.mu.Lock()
	if c.closed || c.closing {
		c.mu.Unlock()
		return nil
	}
	c.closing = true
	c.in = nil
	c.cond.Broadcast()
	attached := c.ws != nil
	c.mu.Unlock()
	if !attached {
		c.End(net.ErrClosed)
		return nil
	}
	go func() {
		select {
		case <-c.done:
		case <-time.After(time.Second):
			c.End(net.ErrClosed)
		}
	}()
	return nil
}

type resumeAddr string

func (a resumeAddr) Network() string { return "resume" }
func (a resumeAddr) String() string  { return string(a) }

func (c *ResumeConn) LocalAddr() net.Addr              { return resumeAddr(c.id) }
func (c *ResumeConn) RemoteAddr() net.Addr             { return resumeAddr(c.id) }
func (c *ResumeConn) SetDeadline(time.Time) error      { return nil }
func (c *ResumeConn) SetReadDeadline(time.Time) error  { return nil }
func (c *ResumeConn) SetWriteDeadline(time.Time) error { return nil }

// ResumeDialer dials a resumable stream's connection: header carries what
// resuming needs, and goes on the upgrade request.
type ResumeDialer func(ctx context.Context, header http.Header) (*websocket.Conn, *http.Response, error)

// DialResumable dials a stream that resumes when its connection drops:
// dial is called again, with the stream's offsets, until it is back or
// ResumeGrace has passed. resumable is false when the far end predates
// resuming: conn is then the WebSocket as a plain net.Conn, which ends with
// it. ctx bounds the first dial only.
func DialResumable(ctx context.Context, dial ResumeDialer) (conn net.Conn, resumable bool, err error) {
	var b [16]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	ws, resp, err := dial(ctx, http.Header{HeaderResume: {id}})
	if err != nil {
		return nil, false, err
	}
	if resp == nil || resp.Header.Get(HeaderResume) != id {
		return websocket.NetConn(context.Background(), ws, websocket.MessageBinary), false, nil
	}
	c := newResumeConn(id, func(c *ResumeConn) { c.redial(dial) })
	if err := c.use(ws, 0); err != nil {
		return nil, false, err
	}
	return c, true, nil
}

// redial dials until the stream is back, it ends, or it has waited
// ResumeGrace since it dropped.
func (c *ResumeConn) redial(dial ResumeDialer) {
	c.attach.Lock()
	defer c.attach.Unlock()
	c.mu.Lock()
	since := c.detachedAt
	attached, closed := c.ws != nil, c.closed
	c.mu.Unlock()
	if attached || closed {
		return
	}
	deadline := since.Add(ResumeGrace)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	go func() {
		select {
		case <-c.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	wait := 50 * time.Millisecond
	var last error
	for ctx.Err() == nil {
		recv := c.Received()
		ws, resp, err := dial(ctx, http.Header{HeaderResume: {c.id}, HeaderResumeOffset: {strconv.FormatInt(recv, 10)}})
		if err == nil {
			peer, perr := strconv.ParseInt(resp.Header.Get(HeaderResumeOffset), 10, 64)
			if resp.Header.Get(HeaderResume) != c.id || perr != nil {
				_ = ws.CloseNow()
				c.End(fmt.Errorf("%w: it answered without resuming", ErrResumeGone))
				return
			}
			if err := c.use(ws, peer); err != nil {
				c.End(err)
			}
			return
		}
		last = err
		if resp != nil && (resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound ||
			resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			c.End(fmt.Errorf("%w: %v", ErrResumeGone, err))
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, 2*time.Second)
	}
	c.End(fmt.Errorf("the connection didn't come back within %s: %v", ResumeGrace, last))
}

// ResumeServer is the accepting end's streams that may resume, by ID.
type ResumeServer struct {
	mu    sync.Mutex
	conns map[string]*ResumeConn
}

// Accept accepts a WebSocket that may be resumable. A new stream answers
// its net.Conn, resumable when the dialler asked for that; a dial resuming
// one answers (nil, nil) once it has carried the stream on its way, for the
// handler to return. A stream that never comes back ends after ResumeGrace.
func (s *ResumeServer) Accept(w http.ResponseWriter, r *http.Request, opts *websocket.AcceptOptions) (net.Conn, error) {
	id := r.Header.Get(HeaderResume)
	if id == "" || len(id) > 64 {
		ws, err := websocket.Accept(w, r, opts)
		if err != nil {
			return nil, err
		}
		ws.SetReadLimit(-1)
		return websocket.NetConn(context.Background(), ws, websocket.MessageBinary), nil
	}
	offset := r.Header.Get(HeaderResumeOffset)
	if offset == "" {
		c := newResumeConn(id, s.wait)
		s.mu.Lock()
		if s.conns == nil {
			s.conns = map[string]*ResumeConn{}
		}
		if _, dup := s.conns[id]; dup {
			s.mu.Unlock()
			http.Error(w, "a stream with this ID exists", http.StatusConflict)
			return nil, errors.New("a resumable stream's ID used twice")
		}
		s.conns[id] = c
		s.mu.Unlock()
		go func() {
			<-c.done
			s.mu.Lock()
			if s.conns[id] == c {
				delete(s.conns, id)
			}
			s.mu.Unlock()
		}()
		w.Header().Set(HeaderResume, id)
		ws, err := websocket.Accept(w, r, opts)
		if err != nil {
			c.End(err)
			return nil, err
		}
		if err := c.use(ws, 0); err != nil {
			return nil, err
		}
		return c, nil
	}
	peer, err := strconv.ParseInt(offset, 10, 64)
	s.mu.Lock()
	c := s.conns[id]
	s.mu.Unlock()
	if err != nil || c == nil {
		http.Error(w, ErrResumeGone.Error(), http.StatusGone)
		return nil, nil
	}
	c.attach.Lock()
	// The old connection may not have noticed yet that it is gone: it is.
	c.mu.Lock()
	gen := c.gen
	c.mu.Unlock()
	c.detach(gen)
	w.Header().Set(HeaderResume, id)
	w.Header().Set(HeaderResumeOffset, strconv.FormatInt(c.Received(), 10))
	ws, err := websocket.Accept(w, r, opts)
	if err != nil {
		c.attach.Unlock()
		return nil, err
	}
	err = c.use(ws, peer)
	c.attach.Unlock()
	if err != nil {
		return nil, nil
	}
	// The handler stays until the connection does, as the request's.
	c.mu.Lock()
	for c.ws == ws && !c.closed {
		c.cond.Wait()
	}
	c.mu.Unlock()
	return nil, nil
}

// wait ends a stream whose connection dropped once it has waited
// ResumeGrace for the dialler to come back.
func (s *ResumeServer) wait(c *ResumeConn) {
	select {
	case <-c.done:
		return
	case <-time.After(ResumeGrace):
	}
	c.mu.Lock()
	back := c.ws != nil || time.Since(c.detachedAt) < ResumeGrace
	c.mu.Unlock()
	if !back {
		c.End(fmt.Errorf("%w: the connection didn't come back within %s", ErrResumeGone, ResumeGrace))
	}
}

// CloseAll ends every stream for good, telling each far end, which then
// doesn't wait to resume it: for a process about to exit. It waits up to
// timeout for what they still had to send to go.
func (s *ResumeServer) CloseAll(timeout time.Duration) {
	s.mu.Lock()
	conns := make([]*ResumeConn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	deadline := time.After(timeout)
	for _, c := range conns {
		_ = c.Close()
	}
	for _, c := range conns {
		select {
		case <-c.done:
		case <-deadline:
			return
		}
	}
}
