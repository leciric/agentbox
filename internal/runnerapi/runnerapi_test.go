package runnerapi

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRefs(t *testing.T) {
	t.Parallel()
	if got := WIPRef("agentbox/x"); got != "refs/agentbox/wip/agentbox/x" {
		t.Errorf("WIPRef = %q", got)
	}
	if got := RestoreRef("b"); got != "refs/agentbox/restore/b" {
		t.Errorf("RestoreRef = %q", got)
	}
}

func TestExecFrameRoundTrip(t *testing.T) {
	t.Parallel()
	msg := Frame(7, []byte("hello"))
	k, p, err := ParseFrame(msg)
	if err != nil || k != 7 || string(p) != "hello" {
		t.Fatalf("ParseFrame = %d %q %v", k, p, err)
	}
	// An empty payload is a valid frame; an empty message is not.
	if k, p, err = ParseFrame(Frame(1, nil)); err != nil || k != 1 || len(p) != 0 {
		t.Errorf("empty payload: %d %q %v", k, p, err)
	}
	if _, _, err = ParseFrame(nil); err == nil {
		t.Error("an empty message parsed")
	}
}

func TestJSONFrame(t *testing.T) {
	t.Parallel()
	k, p, err := ParseFrame(JSONFrame(3, Resize{Rows: 24, Cols: 80}))
	if err != nil || k != 3 || string(p) != `{"rows":24,"cols":80}` {
		t.Fatalf("JSONFrame = %d %q %v", k, p, err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a value that can't be marshalled didn't panic")
		}
	}()
	JSONFrame(1, make(chan int))
}

func TestStreamFrames(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	if err := WriteFrame(&buf, 2, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := WriteFrame(&buf, 9, nil); err != nil {
		t.Fatal(err)
	}
	k, p, err := ReadFrame(&buf)
	if err != nil || k != 2 || string(p) != "abc" {
		t.Fatalf("first = %d %q %v", k, p, err)
	}
	if k, p, err = ReadFrame(&buf); err != nil || k != 9 || len(p) != 0 {
		t.Fatalf("second = %d %q %v", k, p, err)
	}
	if _, _, err = ReadFrame(&buf); !errors.Is(err, io.EOF) {
		t.Errorf("at the end: %v", err)
	}
}

func TestReadFrameRefusesOversizeAndTruncated(t *testing.T) {
	t.Parallel()
	hdr := make([]byte, 5)
	binary.BigEndian.PutUint32(hdr[1:], maxFrame+1)
	if _, _, err := ReadFrame(bytes.NewReader(hdr)); err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Errorf("oversize: %v", err)
	}
	// A header promising 10 bytes with 3 following: the stream broke mid-frame.
	binary.BigEndian.PutUint32(hdr[1:], 10)
	_, _, err := ReadFrame(bytes.NewReader(append(hdr, 'a', 'b', 'c')))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("truncated payload: %v", err)
	}
	// A header cut short.
	if _, _, err = ReadFrame(bytes.NewReader(hdr[:2])); err == nil {
		t.Error("a short header read")
	}
}

func TestMuxOpenRoundTrip(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	in := MuxOpen{Op: MuxAttach, Port: 5900, Attach: &Attach{}}
	if err := WriteMuxOpen(&buf, in); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(buf.String(), "\n") {
		t.Fatal("the open line has no newline")
	}
	out, err := ReadMuxOpen(bufio.NewReader(&buf))
	if err != nil || out.Op != MuxAttach || out.Port != 5900 || out.Attach == nil || out.Exec != nil {
		t.Errorf("ReadMuxOpen = %+v %v", out, err)
	}
}

func TestReadMuxOpenErrors(t *testing.T) {
	t.Parallel()
	if _, err := ReadMuxOpen(bufio.NewReader(strings.NewReader("not json\n"))); err == nil {
		t.Error("garbage parsed")
	}
	if _, err := ReadMuxOpen(bufio.NewReader(strings.NewReader(`{"op":"x"}`))); !errors.Is(err, io.EOF) {
		t.Errorf("no newline: %v", err)
	}
}

func TestReadMuxAnswer(t *testing.T) {
	t.Parallel()
	if err := ReadMuxAnswer(bufio.NewReader(strings.NewReader("\n"))); err != nil {
		t.Errorf("an empty line is going ahead, got %v", err)
	}
	err := ReadMuxAnswer(bufio.NewReader(strings.NewReader("port 1 refused\n")))
	if err == nil || err.Error() != "port 1 refused" {
		t.Errorf("a refusal: %v", err)
	}
	err = ReadMuxAnswer(bufio.NewReader(strings.NewReader("")))
	if err == nil || !errors.Is(err, io.EOF) {
		t.Errorf("a closed stream: %v", err)
	}
}
