package connectorstest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// StdioArg, as a test binary's first argument, makes it the fake stdio MCP
// server below: a TestMain calls MaybeStdio first.
const StdioArg = "fake-stdio-mcp"

// MaybeStdio runs the fake stdio MCP server and exits, when this process was
// started as one: <binary> fake-stdio-mcp <dir> [stubborn] [mute] [late] [textids]. Like Roblox
// Studio's, it says why on stderr and exits 1 while it can't work (dir/down is
// there), and writes warnings there all the while. It keeps dir/starts and
// dir/ends, a line each; stubborn doesn't end when it is told to, and mute
// answers nothing; textids answers with each request's id as text ("5" for 5),
// after an answer under text that isn't its id ("05").
func MaybeStdio() {
	if len(os.Args) < 3 || os.Args[1] != StdioArg {
		return
	}
	dir, how := os.Args[2], os.Args[3:]
	note(dir, "starts", os.Getpid())
	fmt.Fprintln(os.Stderr, "WARN fake: starting")
	if why, err := os.ReadFile(filepath.Join(dir, "down")); err == nil {
		fmt.Fprintf(os.Stderr, "%s\n", strings.TrimSpace(string(why)))
		note(dir, "ends", os.Getpid())
		os.Exit(1)
	}
	if slices.Contains(how, "stubborn") {
		signal.Ignore(syscall.SIGTERM)
	}
	for slices.Contains(how, "late") { // until dir/ready is there
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f := &stdio{dir: dir, mute: slices.Contains(how, "mute"), textIDs: slices.Contains(how, "textids"), answers: map[string]chan json.RawMessage{}, cancelled: map[string]chan struct{}{}}
	in := bufio.NewReaderSize(os.Stdin, 1<<20)
	for {
		line, err := in.ReadBytes('\n')
		if len(line) > 0 {
			f.take(line)
		}
		if err != nil {
			break
		}
	}
	if slices.Contains(how, "stubborn") {
		select {}
	}
	note(dir, "ends", os.Getpid())
	os.Exit(0)
}

func note(dir, file string, pid int) {
	f, err := os.OpenFile(filepath.Join(dir, file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	_, _ = fmt.Fprintln(f, pid)
	_ = f.Close()
}

// Lines are what a fake noted in dir/file.
func Lines(dir, file string) []string {
	b, _ := os.ReadFile(filepath.Join(dir, file))
	return strings.Fields(string(b))
}

type stdio struct {
	dir     string
	mute    bool
	textIDs bool

	out       sync.Mutex
	mu        sync.Mutex
	asked     int
	extra     bool
	answers   map[string]chan json.RawMessage
	cancelled map[string]chan struct{}
}

func (f *stdio) send(v any) {
	b, _ := json.Marshal(v)
	f.out.Lock()
	defer f.out.Unlock()
	_, _ = os.Stdout.Write(append(b, '\n'))
}

func (f *stdio) take(line []byte) {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name      string `json:"name"`
			RequestID any    `json:"requestId"`
			URI       string `json:"uri"`
			Arguments struct {
				Text string `json:"text"`
				N    int    `json:"n"`
			} `json:"arguments"`
			Meta struct {
				ProgressToken json.RawMessage `json:"progressToken"`
			} `json:"_meta"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &m) != nil || f.mute {
		return
	}
	reply := func(result any) {
		var id any = m.ID
		if f.textIDs {
			f.send(map[string]any{"jsonrpc": "2.0", "id": "0" + string(m.ID), "result": map[string]any{}})
			id = string(m.ID)
		}
		f.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	text := func(s string) {
		reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}})
	}
	notify := func(method string, params any) {
		f.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	}
	switch m.Method {
	case "":
		f.mu.Lock()
		ch := f.answers[string(m.ID)]
		f.mu.Unlock()
		if ch != nil {
			ch <- line
		}
	case "initialize":
		reply(map[string]any{"protocolVersion": "2025-06-18", "serverInfo": map[string]any{"name": "fake", "version": "1"},
			"instructions": "Be gentle.",
			"capabilities": map[string]any{"tools": map[string]any{"listChanged": true}, "resources": map[string]any{"subscribe": true}, "tasks": map[string]any{}}})
	case "notifications/cancelled":
		f.mu.Lock()
		if ch := f.cancelled[fmt.Sprint(m.Params.RequestID)]; ch != nil {
			close(ch)
		}
		f.mu.Unlock()
	case "tools/list":
		tools := []any{}
		names := []string{"echo", "slow", "big", "crash", "hang", "progress", "ask", "env", "grow", "spawn", "log", "touch"}
		f.mu.Lock()
		if f.extra {
			names = append(names, "grown")
		}
		f.mu.Unlock()
		for _, n := range names {
			tools = append(tools, map[string]any{"name": n, "description": "The fake's " + n, "inputSchema": map[string]any{"type": "object"}})
		}
		reply(map[string]any{"tools": tools})
	case "resources/list":
		reply(map[string]any{"resources": []any{}})
	case "resources/subscribe", "resources/unsubscribe":
		note(f.dir, strings.TrimPrefix(m.Method, "resources/"), os.Getpid())
		reply(map[string]any{})
	case "tools/call":
		fmt.Fprintln(os.Stderr, "WARN fake: called", m.Params.Name)
		args := m.Params.Arguments
		switch m.Params.Name {
		case "echo":
			text(args.Text)
		case "slow":
			go func() { time.Sleep(time.Duration(args.N) * time.Millisecond); text(args.Text) }()
		case "big":
			text(strings.Repeat("x", args.N) + fmt.Sprint(len(args.Text)))
		case "crash":
			fmt.Fprintln(os.Stderr, "panic: the fake fell over with "+os.Getenv("FAKE_KEY"))
			os.Exit(3)
		case "hang":
			ch := make(chan struct{})
			f.mu.Lock()
			f.cancelled[string(m.ID)] = ch
			f.mu.Unlock()
			go func() { <-ch; note(f.dir, "cancelled", os.Getpid()) }()
		case "progress":
			go func() {
				for i := range 3 {
					notify("notifications/progress", map[string]any{"progressToken": m.Params.Meta.ProgressToken, "progress": i, "message": args.Text})
					time.Sleep(20 * time.Millisecond)
				}
				text(args.Text)
			}()
		case "ask":
			f.mu.Lock()
			f.asked++
			id := f.asked
			ch := make(chan json.RawMessage, 1)
			f.answers[fmt.Sprint(id)] = ch
			f.mu.Unlock()
			f.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": "sampling/createMessage", "params": map[string]any{}})
			go func() { text(string(<-ch)) }()
		case "env":
			text(strings.Join(os.Environ(), "\n"))
		case "grow":
			f.mu.Lock()
			f.extra = true
			f.mu.Unlock()
			notify("notifications/tools/list_changed", map[string]any{})
			text("grown")
		case "spawn":
			c := exec.Command("sleep", "300")
			_ = c.Start()
			text(fmt.Sprint(c.Process.Pid))
		case "log":
			notify("notifications/message", map[string]any{"level": "info", "data": args.Text})
			f.out.Lock()
			fmt.Println("this isn't MCP")
			f.out.Unlock()
			go func() { time.Sleep(50 * time.Millisecond); text("logged") }()
		case "touch":
			notify("notifications/resources/updated", map[string]any{"uri": args.Text})
			text("touched")
		}
	default:
		if len(m.ID) > 0 {
			f.send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
		}
	}
}
