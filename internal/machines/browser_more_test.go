package machines

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type nopCloser struct{ *bytes.Buffer }

func (nopCloser) Close() error { return nil }

func TestClientCallSkipsWhatIsntItsAnswer(t *testing.T) {
	t.Parallel()
	in := nopCloser{&bytes.Buffer{}}
	// A notification, an answer to another request, a ping and a request it
	// can't serve, then the answer.
	out := `{"jsonrpc":"2.0","method":"notifications/progress"}
{"jsonrpc":"2.0","id":99,"result":{"stale":true}}
{"jsonrpc":"2.0","id":7,"method":"ping"}
{"jsonrpc":"2.0","id":8,"method":"sampling/createMessage"}
{"jsonrpc":"2.0","id":1,"result":{"ok":1}}
`
	c := newClient(in, strings.NewReader(out))
	got, err := c.call("tools/list", nil)
	if err != nil || string(got) != `{"ok":1}` {
		t.Fatalf("call = %s, %v", got, err)
	}
	lines := strings.Split(strings.TrimSpace(in.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("wrote %d lines:\n%s", len(lines), in.String())
	}
	if !strings.Contains(lines[0], `"method":"tools/list"`) || !strings.Contains(lines[0], `"id":1`) {
		t.Errorf("request = %s", lines[0])
	}
	if !strings.Contains(lines[1], `"id":7`) || !strings.Contains(lines[1], `"result":{}`) {
		t.Errorf("ping answer = %s", lines[1])
	}
	if !strings.Contains(lines[2], `"id":8`) || !strings.Contains(lines[2], "-32601") || !strings.Contains(lines[2], "not supported: sampling/createMessage") {
		t.Errorf("refusal = %s", lines[2])
	}
}

func TestClientCallErrors(t *testing.T) {
	t.Parallel()
	c := newClient(nopCloser{&bytes.Buffer{}}, strings.NewReader(`{"id":1,"error":{"message":"no such tool"}}`+"\n"))
	if _, err := c.call("tools/call", nil); err == nil || err.Error() != "no such tool" || errors.Is(err, errStopped) {
		t.Errorf("server error = %v", err)
	}
	// The stream ends before an answer: the server stopped.
	c = newClient(nopCloser{&bytes.Buffer{}}, strings.NewReader(`{"method":"x"}`+"\n"))
	if _, err := c.call("tools/call", nil); !errors.Is(err, errStopped) || !strings.Contains(err.Error(), "the server's tools") {
		t.Errorf("EOF = %v", err)
	}
	// A server that is gone can't be written to.
	c = newClient(failingCloser{}, strings.NewReader(""))
	if _, err := c.call("x", nil); !errors.Is(err, errStopped) {
		t.Errorf("write = %v", err)
	}
	if err := c.initialize(); !errors.Is(err, errStopped) {
		t.Errorf("initialize = %v", err)
	}
	// A result that isn't a tool's.
	c = newClient(nopCloser{&bytes.Buffer{}}, strings.NewReader(`{"id":1,"result":"text"}`+"\n"))
	if _, err := c.callTool("t", nil); err == nil {
		t.Error("a string result was accepted")
	}
	// A tool that says it failed, in as many parts as it likes.
	c = newClient(nopCloser{&bytes.Buffer{}}, strings.NewReader(`{"id":1,"result":{"isError":true,"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}}`+"\n"))
	if _, err := c.callTool("t", nil); err == nil || err.Error() != "a\nb" {
		t.Errorf("isError = %v", err)
	}
}

type failingCloser struct{}

func (failingCloser) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }
func (failingCloser) Close() error              { return nil }

func TestStartClientFailures(t *testing.T) {
	t.Parallel()
	if _, err := startClient(exec.Command("/nonexistent/server"), "the x"); err == nil {
		t.Error("a missing server started")
	}
	// A server that exits without answering initialize.
	if _, err := startClient(exec.Command("sh", "-c", "exit 0"), "the x"); !errors.Is(err, errStopped) {
		t.Errorf("err = %v", err)
	}
	// A command whose stdin is already taken.
	cmd := exec.Command("true")
	cmd.Stdin = strings.NewReader("")
	if _, err := startClient(cmd, "the x"); err == nil {
		t.Error("a command with its own stdin started")
	}
}

// restartingServer is an MCP server in a shell script that dies after its
// handshake the first time it is run, and answers every call the next.
func restartingServer(t *testing.T) func(string, []string) *exec.Cmd {
	flag := filepath.Join(t.TempDir(), "died")
	script := `read l; echo '{"jsonrpc":"2.0","id":1,"result":{}}'; read l
read l
if [ -e "` + flag + `" ]; then echo "$l" >>"` + flag + `.calls"
  echo '{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"clicked"}]}}'; read l
else touch "` + flag + `"; fi`
	return func(string, []string) *exec.Cmd { return sh(script) }
}

func TestRelayRestartsAServerThatStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b := &stub{running: true, cmd: restartingServer(t)}
	s := newSession(t, b)
	defer func() {
		for _, c := range s.clients {
			c.close()
		}
	}()
	content, err := s.relay(ctx, playwright, "browser_click", json.RawMessage(`{"ref":"e1"}`))
	if err != nil || len(content) != 1 || content[0].Text != "clicked" {
		t.Fatalf("relay = %+v, %v", content, err)
	}
	if len(b.asked) != 2 {
		t.Errorf("started the server %d times, want 2: %v", len(b.asked), b.asked)
	}
}

func TestRelayNeedsAMachineAndAServer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newSession(t, &stub{cmd: func(string, []string) *exec.Cmd { return sh("true") }})
	if _, err := s.relay(ctx, playwright, "x", nil); err == nil || !strings.Contains(err.Error(), "machine_start") {
		t.Errorf("err = %v", err)
	}
	s = newSession(t, &stub{running: true, cmd: func(string, []string) *exec.Cmd { return exec.Command("/nonexistent/server") }})
	if _, err := s.relay(ctx, playwright, "x", nil); err == nil || !strings.Contains(err.Error(), "starting the browser's tools") {
		t.Errorf("err = %v", err)
	}
	// A server that stops twice in a row is an error, not a loop.
	b := &stub{running: true, cmd: func(string, []string) *exec.Cmd {
		return sh(`read l; echo '{"jsonrpc":"2.0","id":1,"result":{}}'; read l; read l`)
	}}
	s = newSession(t, b)
	if _, err := s.relay(ctx, playwright, "x", nil); !errors.Is(err, errStopped) || len(b.asked) != 2 {
		t.Errorf("err = %v after %d starts", err, len(b.asked))
	}
}

func TestBrowserToolAppliesItsDefaults(t *testing.T) {
	t.Parallel()
	b := &stub{running: true, cmd: restartingServer(t)}
	s := newSession(t, b)
	defer func() {
		for _, c := range s.clients {
			c.close()
		}
	}()
	run := s.browserTool(context.Background(), "browser_snapshot", map[string]any{"depth": 3})
	if _, err := run(json.RawMessage(`{`)); err == nil {
		t.Error("broken arguments were relayed")
	}
	if got, err := run(json.RawMessage(`{"ref":"e1"}`)); err != nil || len(got) != 1 || got[0].Text != "clicked" {
		t.Errorf("run = %+v, %v", got, err)
	}
}
