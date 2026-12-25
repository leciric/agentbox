package runner

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

// A detached command's output is kept in memory, then on disk, and trimmed
// to the latest half of the cap once it passes it: every byte still kept
// reads back at its offset, and what was dropped answers errTrimmed.
func TestSpoolSpillsAndTrims(t *testing.T) {
	s := newSpool(64, 1000)
	defer s.release()
	var all bytes.Buffer
	for i := range 200 {
		line := fmt.Appendf(nil, "line %03d\n", i) // 9 bytes
		all.Write(line)
		if err := s.append(line); err != nil {
			t.Fatal(err)
		}
	}
	if s.file == nil {
		t.Fatal("past its memory, the spool didn't go to disk")
	}
	if got, want := s.end(), int64(all.Len()); got != want {
		t.Fatalf("end = %d, want %d", got, want)
	}
	start := s.start()
	if start == 0 || s.end()-start > 1000 {
		t.Fatalf("kept %d..%d: past its cap", start, s.end())
	}
	buf := make([]byte, 4096)
	n, err := s.readAt(buf, start)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf[:n], all.Bytes()[start:]) {
		t.Fatal("what it kept isn't the end of the output")
	}
	if _, err := s.readAt(buf, start-1); !errors.Is(err, errTrimmed) {
		t.Fatalf("reading before what is kept = %v", err)
	}
	if n, err := s.readAt(buf, s.end()); n != 0 || err != nil {
		t.Fatalf("reading at the end = %d, %v", n, err)
	}
	wait := s.waiter()
	_ = s.append([]byte("more"))
	select {
	case <-wait:
	default:
		t.Fatal("appending woke nobody")
	}
}

// An adapter that answers a prompt with its id as text ends the turn too.
func TestRPCWatchTextID(t *testing.T) {
	ended := 0
	w := newRPCWatch(func() { ended++ })
	w.input([]byte(`{"jsonrpc":"2.0","id":12,"method":"session/prompt","params":{}}` + "\n"))
	w.output([]byte(`{"jsonrpc":"2.0","id":"012","result":{}}` + "\n"))
	if !w.turning() {
		t.Fatal("a reply under other text ended the turn")
	}
	w.output([]byte(`{"jsonrpc":"2.0","id":"12","result":{"stopReason":"end_turn"}}` + "\n"))
	if w.turning() || ended != 1 {
		t.Fatalf("the turn's answer didn't end it (ended %d times)", ended)
	}
}

// The watch tells a turn at work from one waiting on the user, from the
// JSON-RPC going by, however it is cut into reads; and keeps the adapter's
// unanswered requests, with where they were, for a daemon starting afresh.
func TestRPCWatch(t *testing.T) {
	ended := 0
	w := newRPCWatch(func() { ended++ })
	if w.turning() {
		t.Fatal("turning before any prompt")
	}
	prompt := `{"jsonrpc":"2.0","id":12,"method":"session/prompt","params":{"prompt":[]}}` + "\n"
	w.input([]byte(prompt[:20]))
	w.input([]byte(prompt[20:]))
	if !w.turning() {
		t.Fatal("a prompt sent isn't a turn")
	}
	update := `{"jsonrpc":"2.0","method":"session/update","params":{}}` + "\n"
	ask := `{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{}}` + "\n"
	w.output([]byte(update))
	w.output([]byte(ask[:10]))
	w.output([]byte(ask[10:]))
	if w.turning() {
		t.Fatal("a turn waiting on the user's answer is at work")
	}
	if got := w.pending(int64(len(update))); len(got) != 0 {
		t.Fatalf("pending before the request = %q", got)
	}
	got := w.pending(int64(len(update) + len(ask)))
	if len(got) != 1 || string(got[0]) != ask {
		t.Fatalf("pending = %q, want the request", got)
	}
	w.input([]byte(`{"jsonrpc":"2.0","id":0,"result":{"outcome":{"outcome":"cancelled"}}}` + "\n"))
	if !w.turning() || len(w.pending(1<<40)) != 0 {
		t.Fatal("the answer didn't settle the request")
	}
	// Other answers of the adapter's (session/new's) end no turn.
	w.output([]byte(`{"jsonrpc":"2.0","id":3,"result":{"sessionId":"s"}}` + "\n"))
	if ended != 0 {
		t.Fatalf("ended = %d before the turn's answer", ended)
	}
	w.output([]byte(`{"jsonrpc":"2.0","id":12,"result":{"stopReason":"end_turn"}}` + "\n"))
	if w.turning() || ended != 1 {
		t.Fatalf("the turn's answer didn't end it (ended %d times)", ended)
	}
	// Not JSON, and a line too long to read, are let by.
	w.output([]byte("not json\n"))
	w.output(bytes.Repeat([]byte("x"), maxWatchedLine+10))
	w.output([]byte("\n" + `{"jsonrpc":"2.0","id":"s1","method":"x"}` + "\n"))
	if got := w.pending(1 << 40); len(got) != 1 {
		t.Fatalf("after a long line: pending = %d requests", len(got))
	}
}
