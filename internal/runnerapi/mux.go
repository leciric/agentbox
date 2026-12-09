package runnerapi

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// PathMux is one WebSocket from the daemon, through the hub, carrying yamux:
// the daemon is the yamux client and opens a stream for each connection,
// command or request it would otherwise have dialled a WebSocket of its own
// for. A dial through the hub costs the daemon a TCP connection, a TLS
// handshake and an upgrade, two to four round trips across a WAN before the
// first byte; a yamux stream costs none, since its first frame goes out with
// what the daemon sends on it.
//
// A stream starts with a MuxOpen in JSON and a newline. For MuxDial and
// MuxExec the runner answers one line, empty when it went ahead, or what went
// wrong, and the daemon reads it only with what follows: it writes without
// waiting for it. A MuxHTTP stream is plain HTTP/1.1 to the runner's API, as
// the hub's own tunnel is.
const PathMux = "/v1/runner/mux"

// What a mux stream is.
const (
	// MuxDial is a TCP connection to 127.0.0.1:Port in the pod.
	MuxDial = "dial"
	// MuxExec runs Exec, with exec frames (WriteFrame) both ways.
	MuxExec = "exec"
	// MuxHTTP is HTTP/1.1 requests to the runner's API.
	MuxHTTP = "http"
	// MuxAttach reattaches to a detached command (ExecRequest.Detach), with
	// exec frames both ways as MuxExec has: FrameAttached, any FramePending,
	// its stdout, and FrameExit once it has ended and all of it was sent. A
	// command has one client at a time: attaching takes it from the one
	// before, whose stream ends without FrameExit. The runner's answer line
	// is ErrNoDetached for a command it doesn't have.
	MuxAttach = "attach"
)

// MuxOpen is the first line of a mux stream.
type MuxOpen struct {
	Op   string       `json:"op"`
	Port int          `json:"port,omitempty"`
	Exec *ExecRequest `json:"exec,omitempty"`
	// Attach is MuxAttach's.
	Attach *Attach `json:"attach,omitempty"`
}

// WriteMuxOpen writes o as a stream's first line.
func WriteMuxOpen(w io.Writer, o MuxOpen) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ReadMuxOpen reads a stream's first line.
func ReadMuxOpen(r *bufio.Reader) (MuxOpen, error) {
	var o MuxOpen
	line, err := r.ReadSlice('\n')
	if err != nil {
		return o, err
	}
	return o, json.Unmarshal(line, &o)
}

// ReadMuxAnswer reads the runner's answer line: nil when it went ahead.
func ReadMuxAnswer(r *bufio.Reader) error {
	line, err := r.ReadString('\n')
	if err != nil {
		return fmt.Errorf("the runner closed the stream: %w", err)
	}
	if line == "\n" {
		return nil
	}
	return errors.New(line[:len(line)-1])
}

// maxFrame bounds an exec frame on a stream: what a WebSocket's read limit
// did on the old path.
const maxFrame = 4 << 20

// WriteFrame writes an exec frame on a stream: its kind, its payload's length
// in four bytes, big-endian, and the payload.
func WriteFrame(w io.Writer, kind byte, payload []byte) error {
	out := make([]byte, 5+len(payload))
	out[0] = kind
	binary.BigEndian.PutUint32(out[1:], uint32(len(payload)))
	copy(out[5:], payload)
	_, err := w.Write(out)
	return err
}

// ReadFrame reads an exec frame WriteFrame wrote.
func ReadFrame(r io.Reader) (kind byte, payload []byte, err error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > maxFrame {
		return 0, nil, fmt.Errorf("an exec frame of %d bytes", n)
	}
	payload = make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return hdr[0], payload, nil
}
