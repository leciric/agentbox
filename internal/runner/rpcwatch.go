package runner

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

// rpcWatch follows the JSON-RPC a detached command (an ACP adapter) speaks,
// one message a line, just far enough to tell two things the runner needs
// while nobody is attached: whether a turn is running (a session/prompt the
// client sent that the command hasn't answered), which keeps the pod from
// going idle; and which of the command's own requests — a question for the
// user — are still unanswered, which a client attaching afresh is sent again
// (runnerapi.Attach.Pending). It reads nothing else of what goes by.
type rpcWatch struct {
	mu  sync.Mutex
	in  lineBuf // the command's input
	out lineBuf // its output, whose offsets are its stdout's
	// prompts are the ids of the client's prompts not answered yet, and asks
	// the command's requests not answered yet, by id.
	prompts map[string]bool
	asks    map[string]ask
	// ended, when set, is called as a turn ends, under the watch's lock.
	ended func()
}

type ask struct {
	at   int64 // the offset of its line
	line []byte
}

// maxWatchedLine is the longest line the watch reads: a prompt carrying
// images can be megabytes, and anything longer is let by unread.
const maxWatchedLine = 32 << 20

// methodPrompt is ACP's session/prompt: the request that runs a turn.
const methodPrompt = "session/prompt"

func newRPCWatch(ended func()) *rpcWatch {
	return &rpcWatch{prompts: map[string]bool{}, asks: map[string]ask{}, ended: ended}
}

// rpcHead is all of a message the watch reads.
type rpcHead struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

func (h rpcHead) id() string {
	if len(h.ID) == 0 || string(h.ID) == "null" {
		return ""
	}
	return string(h.ID)
}

// input reads what went to the command.
func (w *rpcWatch) input(p []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.in.feed(p, func(line []byte, _ int64) {
		var h rpcHead
		if json.Unmarshal(line, &h) != nil || h.id() == "" {
			return
		}
		switch h.Method {
		case "":
			delete(w.asks, h.id()) // the client answered the command
		case methodPrompt:
			w.prompts[h.id()] = true
		}
	})
}

// output reads what the command wrote, the next bytes of its stdout.
func (w *rpcWatch) output(p []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.out.feed(p, func(line []byte, start int64) {
		var h rpcHead
		if json.Unmarshal(line, &h) != nil || h.id() == "" {
			return
		}
		if h.Method == "" {
			id := h.id()
			// Some adapters answer 5 with "5".
			if n := strings.Trim(id, `"`); id == `"`+n+`"` && w.prompts[n] {
				id = n
			}
			if w.prompts[id] {
				delete(w.prompts, id) // it answered the client: a turn ended
				if w.ended != nil {
					w.ended()
				}
			}
			return
		}
		w.asks[h.id()] = ask{at: start, line: append(append([]byte(nil), line...), '\n')}
	})
}

// turning reports whether a turn runs and isn't waiting on an answer from
// the user: the command is at work.
func (w *rpcWatch) turning() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.prompts) > 0 && len(w.asks) == 0
}

// pending is the command's unanswered requests whose lines start before
// off, in the order it wrote them.
func (w *rpcWatch) pending(off int64) [][]byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	var asks []ask
	for _, a := range w.asks {
		if a.at < off {
			asks = append(asks, a)
		}
	}
	sort.Slice(asks, func(i, j int) bool { return asks[i].at < asks[j].at })
	out := make([][]byte, len(asks))
	for i, a := range asks {
		out[i] = a.line
	}
	return out
}

// lineBuf cuts a stream into lines.
type lineBuf struct {
	buf  []byte
	seen int64 // bytes of the stream before buf
	skip bool  // the line under way is too long to read
}

// feed adds p and calls each with every line it completes, without its
// newline, and the offset in the whole stream at which the line starts.
func (b *lineBuf) feed(p []byte, each func(line []byte, start int64)) {
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			if b.skip {
				b.seen += int64(len(p))
			} else if b.buf = append(b.buf, p...); len(b.buf) > maxWatchedLine {
				b.skip, b.seen, b.buf = true, b.seen+int64(len(b.buf)), nil
			}
			return
		}
		if b.skip {
			b.skip = false
			b.seen += int64(i + 1)
		} else {
			line, start := append(b.buf, p[:i]...), b.seen
			b.seen += int64(len(line) + 1)
			if len(bytes.TrimSpace(line)) > 0 {
				each(line, start)
			}
			b.buf = line[:0]
			if cap(b.buf) > 1<<20 {
				b.buf = nil // a big line's buffer isn't kept for small ones
			}
		}
		p = p[i+1:]
	}
}
