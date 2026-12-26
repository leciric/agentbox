package hostcmd

import (
	"encoding/binary"
	"fmt"
	"io"
	"sync"
)

// A running command has a connection of its own between the two ends, so one
// that doesn't read its input holds up no other. On it go frames: what it is,
// the length, and that many bytes.
const (
	frameStdin  = 'I' // daemon → host
	frameClose  = 'C' // daemon → host: no more input; the command should end
	frameStdout = 'O' // host → daemon
	frameStderr = 'E' // host → daemon
	frameExit   = 'X' // host → daemon, the last one: an Exit
)

// maxFrame bounds one frame; a longer message goes in several.
const maxFrame = 256 << 10

type frames struct {
	mu sync.Mutex
	w  io.Writer
}

func (f *frames) send(kind byte, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for {
		n := min(len(b), maxFrame)
		out := make([]byte, 5, 5+n)
		out[0] = kind
		binary.BigEndian.PutUint32(out[1:], uint32(n))
		if _, err := f.w.Write(append(out, b[:n]...)); err != nil {
			return err
		}
		if b = b[n:]; len(b) == 0 {
			return nil
		}
	}
}

func readFrame(r io.Reader) (kind byte, b []byte, err error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxFrame {
		return 0, nil, fmt.Errorf("a frame of %d bytes", n)
	}
	b = make([]byte, n)
	_, err = io.ReadFull(r, b)
	return head[0], b, err
}

// Exit is how a command ended, or why it didn't start.
type Exit struct {
	// Failed is why it didn't start; empty for one that did.
	Failed string `json:"failed,omitempty"`
	// Unapproved is a command the user has to approve (again) first.
	Unapproved bool `json:"unapproved,omitempty"`
	Code       int  `json:"code"`
	// Signal is what ended it, if a signal did.
	Signal string `json:"signal,omitempty"`
}

func (e Exit) String() string {
	switch {
	case e.Failed != "":
		return e.Failed
	case e.Signal != "":
		return "signal: " + e.Signal
	}
	return fmt.Sprintf("exit status %d", e.Code)
}
