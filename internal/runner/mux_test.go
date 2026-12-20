//go:build linux

package runner

import (
	"bufio"
	"context"
	"io"
	"net"
	"strings"
	"testing"

	"agentbox/internal/runnerapi"
)

// open writes open on a stream served by serveStream and answers the
// runner's answer line (nil: going ahead) and the client's end of the stream.
func openStream(t *testing.T, r *runner, open runnerapi.MuxOpen) (error, *bufio.Reader, net.Conn) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	go r.serveStream(context.Background(), server, &streamListener{ch: make(chan net.Conn), done: make(chan struct{})})
	if err := runnerapi.WriteMuxOpen(client, open); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(client)
	return runnerapi.ReadMuxAnswer(br), br, client
}

func TestServeStreamRefusals(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		open runnerapi.MuxOpen
		want error
	}{
		"an unknown op":                     {runnerapi.MuxOpen{Op: "nope"}, errUnknownOp},
		"a dial with no port":               {runnerapi.MuxOpen{Op: runnerapi.MuxDial}, errBadPort},
		"a dial past the last port":         {runnerapi.MuxOpen{Op: runnerapi.MuxDial, Port: 70000}, errBadPort},
		"an exec with no command":           {runnerapi.MuxOpen{Op: runnerapi.MuxExec}, errNoCommand},
		"an attach with no request":         {runnerapi.MuxOpen{Op: runnerapi.MuxAttach}, errNoCommand},
		"an attach to a command it has not": {runnerapi.MuxOpen{Op: runnerapi.MuxAttach, Attach: &runnerapi.Attach{ID: "x"}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err, _, _ := openStream(t, &runner{}, tc.open)
			if err == nil || (tc.want != nil && err.Error() != tc.want.Error()) {
				t.Errorf("answer = %v, want %v", err, tc.want)
			}
			if tc.want == nil && !strings.Contains(err.Error(), runnerapi.ErrNoDetached) {
				t.Errorf("answer = %v", err)
			}
		})
	}
}

// A dial's bytes go to the port in the pod and its answers come back; a port
// nothing listens on is an error line, not a hang.
func TestServeStreamDialBridgesToAPort(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		b := make([]byte, 4)
		if _, err := io.ReadFull(c, b); err == nil {
			_, _ = c.Write([]byte(strings.ToUpper(string(b))))
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	err, br, client := openStream(t, &runner{}, runnerapi.MuxOpen{Op: runnerapi.MuxDial, Port: port})
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if _, err := client.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(br, got); err != nil || string(got) != "PING" {
		t.Errorf("got %q %v", got, err)
	}

	// Closed listener's port: refused.
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadPort := dead.Addr().(*net.TCPAddr).Port
	_ = dead.Close()
	if err, _, _ := openStream(t, &runner{}, runnerapi.MuxOpen{Op: runnerapi.MuxDial, Port: deadPort}); err == nil {
		t.Error("a dial to a closed port went ahead")
	}
}

func TestServeStreamHangsUpOnAGarbledOpen(t *testing.T) {
	t.Parallel()
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	done := make(chan struct{})
	go func() {
		(&runner{}).serveStream(context.Background(), server, nil)
		close(done)
	}()
	_, _ = client.Write([]byte("not json\n"))
	<-done // serveStream returned, having closed the stream
	if _, err := client.Read(make([]byte, 1)); err == nil {
		t.Error("the stream stayed open")
	}
}
