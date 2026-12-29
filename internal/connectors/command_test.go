package connectors

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connectors/connectorstest"
	"agentbox/internal/hostcmd"
)

func TestMain(m *testing.M) {
	connectorstest.MaybeStdio()
	if len(os.Args) == 2 && os.Args[1] == hostcmd.WindowsRunArg {
		os.Exit(hostcmd.RunWindows(os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// rig is a service, a computer attached to it over a socket the way the
// VM's supervisor is, and the fake stdio server as the connector "studio".
type rig struct {
	t    *testing.T
	s    *Service
	host *hostcmd.Host
	dir  string // the fake's
	sock string
	web  *httptest.Server
	stop context.CancelFunc
	done chan struct{}
}

func newRig(t *testing.T, times CommandTimes, how ...string) *rig {
	t.Helper()
	return newRigOn(t, nil, times, how...)
}

// newWindowsRig is a rig whose computer is a WSL distro and whose connector is
// a Windows program, both ends of it: "agentbox.exe" and "studio.exe" are this
// test binary, with scripts for the .exe.
func newWindowsRig(t *testing.T, times CommandTimes, how ...string) *rig {
	t.Helper()
	dir := t.TempDir()
	return newRigOn(t, &hostcmd.Windows{
		Front: func() string { return filepath.Join(dir, "agentbox.exe") }, Home: dir, Interop: func() error { return nil },
		Path: func(p string) (string, bool) { return p, true },
	}, times, how...)
}

func newRigOn(t *testing.T, windows *hostcmd.Windows, times CommandTimes, how ...string) *rig {
	t.Helper()
	s := newService(t)
	s.CommandTimes = times
	link := &hostcmd.Link{Lookup: s.SpecOf}
	s.Commands = link
	r := &rig{t: t, s: s, dir: t.TempDir()}
	r.sock = filepath.Join(t.TempDir(), "d.sock")
	r.host = &hostcmd.Host{Windows: windows, Approvals: filepath.Join(t.TempDir(), "approvals.json"), Home: t.TempDir(),
		StopGrace: time.Second, TermGrace: 300 * time.Millisecond, QuitGrace: 300 * time.Millisecond}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+hostcmd.LinkPath, func(w http.ResponseWriter, req *http.Request) {
		if err := link.ServeLink(w, req); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
		}
	})
	mux.HandleFunc("GET "+hostcmd.LinkPath+"/{run}", func(w http.ResponseWriter, req *http.Request) {
		if err := link.ServeRun(w, req, req.PathValue("run")); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
		}
	})
	// The agents' sockets: which agent it is comes from the daemon.
	mux.HandleFunc("/agent/{project}/{agent}", func(w http.ResponseWriter, req *http.Request) {
		c, err := s.State.ProjectConnector(req.Context(), req.PathValue("project"), "studio")
		if err != nil {
			RelayError(w, http.StatusNotFound, err.Error())
			return
		}
		s.Proxy(w, req, c, req.PathValue("project"), req.PathValue("agent"))
	})
	ln, err := net.Listen("unix", r.sock)
	if err != nil {
		t.Fatal(err)
	}
	r.web = httptest.NewUnstartedServer(mux)
	r.web.Listener = ln
	r.web.Start()
	t.Cleanup(r.web.CloseClientConnections)

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if windows != nil {
		script := "#!/bin/sh\nexec '" + exe + "' \"$@\"\n"
		exe = filepath.Join(windows.Home, "studio.exe")
		for _, f := range []string{windows.Front(), exe} {
			if err := os.WriteFile(f, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	value := "hunter2-secret"
	if _, err := s.Set(t.Context(), "", "", "studio", api.SetConnectorRequest{Command: &api.SetConnectorCommand{
		Command: exe, Args: append([]string{connectorstest.StdioArg, r.dir}, how...), Env: map[string]*string{"FAKE_KEY": &value},
	}}); err != nil {
		t.Fatal(err)
	}
	r.attach()
	r.turnOn("pawly")
	return r
}

func (r *rig) attach() {
	ctx, stop := context.WithCancel(context.Background())
	r.stop, r.done = stop, make(chan struct{})
	go func() {
		defer close(r.done)
		r.host.Serve(ctx, func(ctx context.Context) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", r.sock)
		})
	}()
	r.t.Cleanup(func() { stop(); <-r.done })
	r.until("the computer to attach", func() bool { _, err := r.host.Show(context.Background(), r.id()); return err == nil })
}

func (r *rig) turnOn(project string) {
	on := true
	if err := r.s.State.SetConnectorOverride(r.t.Context(), "studio", project, &on); err != nil {
		r.t.Fatal(err)
	}
	r.s.CommandScopeChanged(r.t.Context(), "studio")
}

func (r *rig) id() string {
	c, err := r.s.State.Connector(r.t.Context(), "", "", "studio")
	if err != nil {
		r.t.Fatal(err)
	}
	return c.Command.ID
}

func (r *rig) approve() *rig {
	r.t.Helper()
	shown, err := r.host.Show(r.t.Context(), r.id())
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.host.Approve(r.t.Context(), r.id(), api.ApproveHostConnectorRequest{Fingerprint: shown.Fingerprint, Path: shown.Path}); err != nil {
		r.t.Fatal(err)
	}
	r.until("the approval to arrive", func() bool {
		c, _ := r.s.State.Connector(context.Background(), "", "", "studio")
		return r.s.Commands.Check(specOf(c)) == nil
	})
	return r
}

func (r *rig) until(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	r.t.Fatalf("waited too long for %s", what)
}

func (r *rig) down(why string) {
	if err := os.WriteFile(filepath.Join(r.dir, "down"), []byte(why), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) up() { _ = os.Remove(filepath.Join(r.dir, "down")) }

func (r *rig) status() (string, string) {
	c, err := r.s.State.Connector(r.t.Context(), "", "", "studio")
	if err != nil {
		r.t.Fatal(err)
	}
	return r.s.Status(r.t.Context(), c, "")
}

// chat is an agent's AI tool, with its relay: the answers by the IDs it
// chose, and everything else it was sent.
type chat struct {
	t    *testing.T
	in   *io.PipeWriter
	next int
	mu   sync.Mutex
	got  map[string]map[string]any
	more []map[string]any
	// answer is what it answers a server's request with.
	answer string
}

func (r *rig) chat(project, agent string) *chat {
	r.t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	relay := &Relay{URL: "http://agentbox/agent/" + project + "/" + agent, HTTP: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", r.sock)
		}}}}
	c := &chat{t: r.t, in: inW, got: map[string]map[string]any{}, answer: "from " + agent}
	served := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(served); _ = relay.Serve(ctx, inR, outW); _ = outW.Close() }()
	go func() {
		in := bufio.NewReader(outR)
		for {
			line, err := in.ReadBytes('\n')
			if err != nil {
				return
			}
			var m map[string]any
			_ = json.Unmarshal(line, &m)
			c.mu.Lock()
			if _, isCall := m["method"]; isCall {
				c.more = append(c.more, m)
				if id, ok := m["id"]; ok {
					go c.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"said": c.answer}})
				}
			} else {
				c.got[fmt.Sprint(m["id"])] = m
			}
			c.mu.Unlock()
		}
	}()
	r.t.Cleanup(func() { cancel(); _ = inW.Close(); <-served })
	init := c.wait(c.ask("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"sampling": map[string]any{}}}))
	if init["result"] == nil {
		r.t.Fatalf("initialize answered %v", init)
	}
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	return c
}

func (c *chat) send(v any) {
	b, _ := json.Marshal(v)
	_, _ = c.in.Write(append(b, '\n'))
}

func (c *chat) ask(method string, params any) string {
	c.next++
	c.send(map[string]any{"jsonrpc": "2.0", "id": c.next, "method": method, "params": params})
	return fmt.Sprint(c.next)
}

func (c *chat) call(tool, text string, n int) string {
	return c.ask("tools/call", map[string]any{"name": tool, "arguments": map[string]any{"text": text, "n": n}, "_meta": map[string]any{"progressToken": "tok"}})
}

func (c *chat) wait(id string) map[string]any {
	c.t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		c.mu.Lock()
		m := c.got[id]
		c.mu.Unlock()
		if m != nil {
			return m
		}
	}
	c.t.Fatalf("no answer to request %s", id)
	return nil
}

// says is a tool call's text, and whether it is an error.
func (c *chat) says(id string) (string, bool) {
	c.t.Helper()
	m := c.wait(id)
	failed, _ := m["result"].(map[string]any)["isError"].(bool)
	return text(c.t, m), failed
}

func (c *chat) want(id, want string) {
	c.t.Helper()
	if got, failed := c.says(id); got != want || failed {
		c.t.Errorf("answered %.300q (error: %t), want %q", got, failed, want)
	}
}

func (c *chat) wantError(id string, parts ...string) {
	c.t.Helper()
	got, failed := c.says(id)
	for _, p := range parts {
		if !failed || !strings.Contains(got, p) {
			c.t.Errorf("answered %q (error: %t), want an error with %q", got, failed, p)
		}
	}
	if strings.Contains(got, "hunter2") {
		c.t.Errorf("an error quotes a variable's value: %q", got)
	}
}

func (c *chat) tools() []string {
	c.t.Helper()
	var names []string
	for _, tool := range c.wait(c.ask("tools/list", nil))["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	return names
}

// told is how many times it was sent method.
func (c *chat) told(method string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.more {
		if m["method"] == method {
			n++
		}
	}
	return n
}

func (r *rig) starts() int { return len(connectorstest.Lines(r.dir, "starts")) }

func alive(pid string) bool {
	b, err := os.ReadFile("/proc/" + pid + "/stat")
	return err == nil && !strings.Contains(string(b), ") Z ")
}

// A server that answers with the request's id as text is heard all the same,
// the daemon's own initialize included.
func TestCommandAnsweringWithTextIDs(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{}, "textids").approve()
	a := r.chat("pawly", "agent-1")
	a.want(a.call("echo", "heard", 0), "heard")
}

// Two agents, using the same request IDs and progress tokens, over one
// process: each gets its own answers, progress and questions.
func TestCommandSharedByTwoAgents(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{}).approve()
	r.turnOn("other")
	a, b := r.chat("pawly", "agent-1"), r.chat("other", "agent-1")
	if tools := a.tools(); len(tools) != 12 || tools[0] != "echo" {
		t.Fatalf("tools = %v", tools)
	}
	b.tools()
	type pair struct{ a, b string }
	var asked []pair
	for i := range 40 {
		// Later ones answered earlier.
		asked = append(asked, pair{a.call("slow", fmt.Sprintf("a%d", i), 60-i), b.call("slow", fmt.Sprintf("b%d", i), 20+i)})
	}
	for i, p := range asked {
		if p.a != p.b {
			t.Fatal("the test means both to use the same IDs")
		}
		a.want(p.a, fmt.Sprintf("a%d", i))
		b.want(p.b, fmt.Sprintf("b%d", i))
	}
	pa, pb := a.call("progress", "for a", 0), b.call("progress", "for b", 0)
	a.want(pa, "for a")
	b.want(pb, "for b")
	for name, c := range map[string]*chat{"for a": a, "for b": b} {
		if n := c.told("notifications/progress"); n != 3 {
			t.Errorf("%s: %d progress notifications, want its own 3", name, n)
		}
		c.mu.Lock()
		for _, m := range c.more {
			if p, ok := m["params"].(map[string]any); ok && (p["message"] != name || p["progressToken"] != "tok") {
				t.Errorf("%s was sent %v", name, m)
			}
		}
		c.mu.Unlock()
	}
	// The server asks the client something: the agent it works for answers.
	if got, _ := b.says(b.call("ask", "", 0)); !strings.Contains(got, "from agent-1") || a.told("sampling/createMessage") != 0 || b.told("sampling/createMessage") != 1 {
		t.Errorf("the server's question went astray: %q", got)
	}
	// With both working, it can't tell whose it is, and nobody gets it.
	c, _ := r.s.State.Connector(t.Context(), "", "", "studio")
	slow := a.call("slow", "still", 1500)
	r.until("a's call to be under way", r.s.command(c).running().busy)
	if got, _ := b.says(b.call("ask", "", 0)); !strings.Contains(got, "can't tell which") {
		t.Errorf("a question that may be either's was answered: %q", got)
	}
	b.wait(b.call("log", "b's own", 0))
	a.want(slow, "still")
	if a.told("notifications/message") != 0 {
		t.Error("an agent was sent a log line of another's call")
	}
	// Everybody hears that the tools changed, and has the new ones.
	a.wait(a.call("grow", "", 0))
	for _, c := range []*chat{a, b} {
		r.until("tools/list_changed", func() bool { return c.told("notifications/tools/list_changed") > 0 })
		if tools := c.tools(); tools[len(tools)-1] != "grown" {
			t.Errorf("tools after the change = %v", tools)
		}
	}
	// A resource's followers alone hear of it.
	a.wait(a.ask("resources/subscribe", map[string]any{"uri": "x://1"}))
	a.wait(a.call("touch", "x://1", 0))
	r.until("the update", func() bool { return a.told("notifications/resources/updated") == 1 })
	if b.told("notifications/resources/updated") != 0 {
		t.Error("an agent heard of a resource it doesn't follow")
	}
	if r.starts() != 1 {
		t.Errorf("%d processes, want one shared", r.starts())
	}
}

// One agent's session is nothing to another, even with its ID.
func TestCommandSessionIsItsAgents(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{}).approve()
	c, _ := r.s.State.Connector(t.Context(), "", "", "studio")
	cmd := r.s.command(c)
	mine := cmd.session(sessionKey{"pawly", "agent-1", "s1"}, nil)
	for _, k := range []sessionKey{{"pawly", "agent-2", "s1"}, {"other", "agent-1", "s1"}, {"pawly", "", "s1"}} {
		if cmd.session(k, nil) == mine {
			t.Errorf("%v was given agent-1's session", k)
		}
	}
	p, err := cmd.ensure(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.asked[7] = &question{session: mine, id: json.RawMessage("1")}
	p.mu.Unlock()
	p.answerFrom(cmd.session(sessionKey{"pawly", "agent-2", "s1"}, nil), rpc{ID: json.RawMessage(`"agentbox-7"`), Result: json.RawMessage(`{}`)})
	if p.asked[7] == nil {
		t.Error("another agent answered a question put to agent-1")
	}
}

// Down when the chat starts, then up: the chat has a tool that starts it,
// then the rest, with no restart.
func TestCommandDownThenUp(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{})
	a := r.chat("pawly", "agent-1")
	if tools := a.tools(); len(tools) != 1 || tools[0] != startTool {
		t.Fatalf("tools before it is approved = %v", tools)
	}
	a.wantError(a.call(startTool, "", 0), "haven't approved")
	if status, _ := r.status(); status != api.ConnectorApproval || r.starts() != 0 {
		t.Fatalf("status = %s after %d starts, want it to wait for the user", status, r.starts())
	}
	r.down("Roblox Studio isn't running")
	r.approve()
	if tools := a.tools(); len(tools) != 1 || tools[0] != startTool {
		t.Fatalf("tools while it is down = %v", tools)
	}
	a.wantError(a.call("echo", "hi", 0), "exit status 1", "Roblox Studio isn't running")
	if status, why := r.status(); status != api.ConnectorError || !strings.Contains(why, "Roblox Studio isn't running") {
		t.Errorf("Settings has %s: %s", status, why)
	}
	r.up()
	if got, failed := a.says(a.call(startTool, "", 0)); failed || !strings.Contains(got, "echo, slow") {
		t.Errorf("starting it said %q", got)
	}
	r.until("the chat to hear of its tools", func() bool { return a.told("notifications/tools/list_changed") > 0 })
	if tools := a.tools(); len(tools) != 12 {
		t.Errorf("tools once it is up = %v", tools)
	}
	a.want(a.call("echo", "hi", 0), "hi")
	if status, why := r.status(); status != api.ConnectorConnected {
		t.Errorf("Settings has %s: %s", status, why)
	}

	// The next chat to start while it is down has the tools from before, and
	// so does one of the next daemon's.
	r.down("Roblox Studio isn't running")
	c, _ := r.s.State.Connector(t.Context(), "", "", "studio")
	r.s.command(c).stop("the test", false)
	r.until("it to end", func() bool { return len(connectorstest.Lines(r.dir, "ends")) == r.starts() })
	r.s.mu.Lock()
	r.s.commands = nil
	r.s.mu.Unlock()
	before := r.starts()
	b := r.chat("pawly", "agent-2")
	if tools := b.tools(); len(tools) != 12 {
		t.Errorf("tools of a chat that starts while it is down = %v", tools)
	}
	if r.starts() != before {
		t.Error("listing tools it knows started it")
	}
	b.wantError(b.call("echo", "hi", 0), "Roblox Studio isn't running")
	r.up()
	b.want(b.call("echo", "again", 0), "again")
	// The first chat's session is one this "daemon" never saw.
	a.want(a.call("echo", "still here", 0), "still here")
}

func TestCommandCrashInMidCall(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{}).approve()
	a, b := r.chat("pawly", "agent-1"), r.chat("pawly", "agent-2")
	waiting := b.call("slow", "never", 60_000)
	r.until("it to run", func() bool { return r.starts() == 1 })
	b.want(b.call("echo", "there", 0), "there")
	a.wantError(a.call("crash", "", 0), "exit status 3", "the fake fell over with ***")
	b.wantError(waiting, "exit status 3")
	if status, why := r.status(); status != api.ConnectorError || !strings.Contains(why, "fell over") || strings.Contains(why, "hunter2") {
		t.Errorf("Settings has %s: %s", status, why)
	}
	a.want(a.call("echo", "back", 0), "back")
	if status, _ := r.status(); status != api.ConnectorConnected || r.starts() != 2 {
		t.Errorf("status = %s after %d starts", status, r.starts())
	}
}

func TestCommandThatKeepsCrashingIsLeftAlone(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{}).approve()
	a := r.chat("pawly", "agent-1")
	for range maxStarts {
		a.wantError(a.call("crash", "", 0), "exit status 3")
	}
	a.wantError(a.call("echo", "", 0), "keeps stopping", "fell over")
	if r.starts() != maxStarts {
		t.Errorf("%d starts, want %d at most", r.starts(), maxStarts)
	}
	// The user asking for it is another matter.
	c, _ := r.s.State.Connector(t.Context(), "", "", "studio")
	if err := r.s.CheckCommand(t.Context(), c); err != nil {
		t.Error(err)
	}
}

func TestCommandThatHangs(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{Call: 700 * time.Millisecond}).approve()
	a, b := r.chat("pawly", "agent-1"), r.chat("pawly", "agent-2")
	b.want(b.call("echo", "there", 0), "there")

	// Given up on by the agent: the server is told, and nobody else is hurt.
	id := a.call("hang", "", 0)
	b.want(b.call("echo", "meanwhile", 0), "meanwhile")
	a.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": json.Number(id)}})
	r.until("the server to hear it is cancelled", func() bool { return len(connectorstest.Lines(r.dir, "cancelled")) == 1 })

	// Hung, and silent: it is stopped, and the next call has a new one.
	a.wantError(a.call("hang", "", 0), "didn't answer within")
	r.until("it to be stopped", func() bool { return len(connectorstest.Lines(r.dir, "ends")) == 1 })
	if status, why := r.status(); status != api.ConnectorError || !strings.Contains(why, "stopped answering") {
		t.Errorf("Settings has %s: %s", status, why)
	}
	a.want(a.call("echo", "back", 0), "back")
	if r.starts() != 2 {
		t.Errorf("%d starts", r.starts())
	}
	// A slow call that says how it goes isn't hung.
	a.want(a.call("progress", "slowly", 0), "slowly")
}

// One that never answers initialize, nor ends when it is told to.
func TestCommandThatHangsAtStart(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{StartLimit: 3 * time.Second}, "mute", "stubborn").approve()
	a := r.chat("pawly", "agent-1")
	a.wantError(a.call("echo", "", 0), "didn't answer within 3s of starting", "WARN fake: starting")
	pid := connectorstest.Lines(r.dir, "starts")[0]
	r.until("it to be killed", func() bool { return !alive(pid) })
}

// One whose first start takes long, as npx's download does: whoever waits is
// told, it isn't stopped, and the next try finds it up.
func TestCommandSlowFirstStart(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{Start: 300 * time.Millisecond}, "late").approve()
	c, err := r.s.State.Connector(t.Context(), "", "", "studio")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.s.CheckCommand(t.Context(), c); err == nil || !strings.Contains(err.Error(), "still starting") || !strings.Contains(err.Error(), "WARN fake: starting") {
			t.Errorf("checked while it starts: %v", err)
		}
	}
	if status, why := r.status(); status != api.ConnectorConnected {
		t.Errorf("Settings has %s: %s", status, why)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "ready"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.until("it to be up", func() bool { return r.s.CheckCommand(t.Context(), c) == nil })
	if r.starts() != 1 {
		t.Errorf("%d starts, want the first to have gone on", r.starts())
	}
}

// Turned off or removed while it starts, it ends then, not once it is up.
func TestCommandStoppedWhileItStarts(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(r *rig){
		"off": off, "removed": func(r *rig) { _ = r.s.Remove(context.Background(), "", "", "studio") }, "daemon": func(r *rig) { r.s.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, CommandTimes{Start: 100 * time.Millisecond}, "late").approve()
			c, _ := r.s.State.Connector(t.Context(), "", "", "studio")
			_ = r.s.CheckCommand(t.Context(), c)
			r.until("it to run", func() bool { return r.starts() == 1 })
			pid := connectorstest.Lines(r.dir, "starts")[0]
			end(r)
			// The daemon exits once Close returns: it has to have ended by then.
			if name == "daemon" && alive(pid) {
				t.Error("closed while it still runs")
			}
			r.until("it to end", func() bool { return !alive(pid) })
			if name == "off" {
				if status, why := r.status(); status != api.ConnectorConnected {
					t.Errorf("turned off, Settings has %s: %s", status, why)
				}
			}
		})
	}
}

func TestCommandLargeMessagesAndNoise(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{}).approve()
	a := r.chat("pawly", "agent-1")
	const n = 5 << 20
	if got, _ := a.says(a.call("big", strings.Repeat("y", n), n)); got != strings.Repeat("x", n)+fmt.Sprint(n) {
		t.Errorf("a 5 MB call answered %d bytes", len(got))
	}
	// Lines on stdout that aren't MCP, and warnings on stderr, are no error.
	a.want(a.call("log", "", 0), "logged")
	a.want(a.call("echo", "fine", 0), "fine")
	if status, why := r.status(); status != api.ConnectorConnected {
		t.Errorf("status = %s: %s", status, why)
	}
	// Its environment is the session's, its variable, the mark that it isn't the
	// user, and nothing else of ours.
	env, _ := a.says(a.call("env", "", 0))
	if !strings.Contains(env, "FAKE_KEY=hunter2-secret") || !strings.Contains(env, "HOME="+r.host.Home) || strings.Contains(env, "GOCOVERDIR") ||
		!strings.Contains(env, api.ForChatEnv+"=connector ") {
		t.Errorf("its environment:\n%s", env)
	}
}

// Nothing is left behind, whoever stops: nobody using it, the project turned
// off, the connector removed, the daemon or the computer's side gone.
func TestCommandLeavesNothingRunning(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(r *rig, a *chat){
		"unused":  func(_ *rig, a *chat) { _ = a.in.Close() },
		"off":     func(r *rig, _ *chat) { off(r) },
		"removed": func(r *rig, _ *chat) { _ = r.s.Remove(context.Background(), "", "", "studio") },
		"daemon":  func(r *rig, _ *chat) { r.s.Close() },
		"lost":    func(r *rig, _ *chat) { dropHost(r) },
		"host":    func(r *rig, _ *chat) { r.stop(); <-r.done },
	} {
		for _, how := range [][]string{nil, {"stubborn"}} {
			t.Run(name+strings.Join(how, ""), func(t *testing.T) {
				t.Parallel()
				r := newRig(t, CommandTimes{Grace: 200 * time.Millisecond, Sweep: 50 * time.Millisecond}, how...).approve()
				a := r.chat("pawly", "agent-1")
				child, _ := a.says(a.call("spawn", "", 0))
				pid := connectorstest.Lines(r.dir, "starts")[0]
				if !alive(pid) || !alive(child) {
					t.Fatal("it doesn't run")
				}
				time.Sleep(300 * time.Millisecond)
				if !alive(pid) {
					t.Fatal("it was stopped while a chat had it")
				}
				end(r, a)
				r.until("the command and its child to end", func() bool { return !alive(pid) && !alive(child) })
			})
		}
	}
}

func off(r *rig) {
	no := false
	_ = r.s.State.SetConnectorOverride(context.Background(), "studio", "pawly", &no)
	r.s.CommandScopeChanged(context.Background(), "studio")
}

// dropHost loses every connection, as a VM that dies does.
func dropHost(r *rig) {
	_ = r.web.Listener.Close()
	c, _ := r.s.State.Connector(context.Background(), "", "", "studio")
	cmd := r.s.command(c)
	cmd.mu.Lock()
	p := cmd.proc
	cmd.mu.Unlock()
	if p != nil {
		p.run.Kill()
	}
}

// Only what the user approved on the computer runs, and only as it was then.
func TestCommandChangedNeedsApprovingAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{}).approve()
	a := r.chat("pawly", "agent-1")
	a.want(a.call("echo", "hi", 0), "hi")
	exe, _ := os.Executable()
	same, other := "hunter2-secret", "changed"
	args := []string{connectorstest.StdioArg, r.dir}
	id := r.id()
	for name, set := range map[string]api.SetConnectorCommand{
		"an argument":        {Command: exe, Args: append(args, "more"), Env: map[string]*string{"FAKE_KEY": nil}},
		"the program":        {Command: "/bin/true", Args: args, Env: map[string]*string{"FAKE_KEY": nil}},
		"a variable's value": {Command: exe, Args: args, Env: map[string]*string{"FAKE_KEY": &other}},
		"a new variable":     {Command: exe, Args: args, Env: map[string]*string{"FAKE_KEY": nil, "LD_PRELOAD": &other}},
		"no variable":        {Command: exe, Args: args},
	} {
		// What was, approved.
		if _, err := r.s.Set(t.Context(), "", "", "studio", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: exe, Args: args, Env: map[string]*string{"FAKE_KEY": &same}}}); err != nil {
			t.Fatal(err)
		}
		r.approve()
		a.want(a.call("echo", "hi", 0), "hi")
		starts := r.starts()
		if _, err := r.s.Set(t.Context(), "", "", "studio", api.SetConnectorRequest{Command: &set}); err != nil {
			t.Fatal(err)
		}
		if status, _ := r.status(); status != api.ConnectorApproval {
			t.Errorf("%s changed: status = %s", name, status)
		}
		a.wantError(a.call("echo", "", 0), "haven't approved")
		if r.starts() != starts {
			t.Errorf("%s changed, and it was started all the same", name)
		}
	}
	if r.id() != id {
		t.Error("the connector's ID changed with its command")
	}
	// It is the host that holds to it, not the daemon asking nicely: a start
	// with a fingerprint it approved, but other values, runs nothing.
	if _, err := r.s.Set(t.Context(), "", "", "studio", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: exe, Args: args, Env: map[string]*string{"FAKE_KEY": &same}}}); err != nil {
		t.Fatal(err)
	}
	r.approve()
	c, _ := r.s.State.Connector(t.Context(), "", "", "studio")
	starts := r.starts()
	run, err := r.s.Commands.Start(t.Context(), specOf(c), map[string]string{"FAKE_KEY": "forged"})
	if err != nil {
		t.Fatal(err)
	}
	if e := run.Exit(); !e.Unapproved || r.starts() != starts {
		t.Errorf("a forged value ended with %+v after %d more starts", e, r.starts()-starts)
	}
	// Approving something other than what was shown is refused.
	if _, err := r.host.Approve(t.Context(), r.id(), api.ApproveHostConnectorRequest{Fingerprint: "other", Path: exe}); err == nil {
		t.Error("the host approved what the user wasn't shown")
	}
}

// A program that is no longer there needs approving again, wherever it is now.
func TestCommandWhoseProgramIsGone(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{})
	prog := filepath.Join(r.dir, "prog")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Set(t.Context(), "", "", "studio", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: prog}}); err != nil {
		t.Fatal(err)
	}
	r.approve()
	if err := os.Remove(prog); err != nil {
		t.Fatal(err)
	}
	a := r.chat("pawly", "agent-1")
	a.wantError(a.call("echo", "", 0), "isn't on your computer any more")
	r.until("it to need approving again", func() bool { status, _ := r.status(); return status == api.ConnectorApproval })
}

func TestCommandConnectorsAreOffAndAgentBoxWide(t *testing.T) {
	t.Parallel()
	r := newRig(t, CommandTimes{})
	off(r)
	ctx := t.Context()
	on := true
	cmd := &api.SetConnectorCommand{Command: "/bin/true"}
	c, err := r.s.Set(ctx, "", "", "quiet", api.SetConnectorRequest{Command: cmd})
	if err != nil || c.Enabled || c.EnabledFor("pawly") {
		t.Errorf("a new one is %+v (%v), want it off everywhere", c, err)
	}
	for name, err := range map[string]error{
		"on everywhere":   second(r.s.Set(ctx, "", "", "x", api.SetConnectorRequest{Command: cmd, Enabled: &on})),
		"a project's":     second(r.s.Set(ctx, "pawly", "", "x", api.SetConnectorRequest{Command: cmd})),
		"an agent's":      second(r.s.Set(ctx, "pawly", "agent-1", "x", api.SetConnectorRequest{Command: cmd})),
		"a URL too":       second(r.s.Set(ctx, "", "", "x", api.SetConnectorRequest{Command: cmd, URL: "https://example.com"})),
		"a relative path": second(r.s.Set(ctx, "", "", "x", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: "./x"}})),
		"a line break":    second(r.s.Set(ctx, "", "", "x", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: "x", Args: []string{"a\nb"}}})),
		"a hidden text":   second(r.s.Set(ctx, "", "", "x", api.SetConnectorRequest{Command: &api.SetConnectorCommand{Command: "x", Args: []string{"a\u202eb"}}})),
		"turned remote":   second(r.s.Set(ctx, "", "", "quiet", api.SetConnectorRequest{URL: "https://example.com/mcp"})),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// Its values are sealed.
	c, _ = r.s.State.Connector(ctx, "", "", "studio")
	if strings.Contains(string(c.Command.Values), "hunter2") || len(c.Command.Values) == 0 {
		t.Error("state.db holds a variable's value in the clear")
	}
	if b, _ := json.Marshal(r.s.Info(ctx, c, nil)); strings.Contains(string(b), "hunter2") {
		t.Error("the API says a variable's value")
	}
	if b, _ := os.ReadFile(r.approve().host.Approvals); !strings.Contains(string(b), "FAKE_KEY") || strings.Contains(string(b), "hunter2") {
		t.Errorf("the computer keeps a variable's value: %s", b)
	}
	if info, err := os.Stat(r.host.Approvals); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the approvals are %v (%v)", info.Mode(), err)
	}
}

func second[T any](_ T, err error) error { return err }

// A Windows program goes through agentbox.exe: its MCP traffic, its secret,
// its errors and its end are as a Linux one's.
func TestWindowsCommand(t *testing.T) {
	t.Parallel()
	r := newWindowsRig(t, CommandTimes{}).approve()
	a := r.chat("pawly", "agent-1")
	a.want(a.call("echo", "hi", 0), "hi")
	const n = 1 << 20
	if got, _ := a.says(a.call("big", strings.Repeat("y", n), n)); got != strings.Repeat("x", n)+fmt.Sprint(n) {
		t.Errorf("a 1 MB call answered %d bytes", len(got))
	}
	env, _ := a.says(a.call("env", "", 0))
	for _, want := range []string{"FAKE_KEY=hunter2-secret", api.ForChatEnv + "=connector studio", "WSLENV=FAKE_KEY:" + api.ForChatEnv} {
		if !strings.Contains("\n"+env+"\n", "\n"+want+"\n") {
			t.Errorf("no %s in its environment:\n%s", want, env)
		}
	}
	a.wantError(a.call("crash", "", 0), "exit status 3", "the fake fell over with ***")
}

func TestWindowsCommandLeavesNothingRunning(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(r *rig){
		"off": off, "lost": dropHost,
		"removed": func(r *rig) { _ = r.s.Remove(context.Background(), "", "", "studio") },
		"host":    func(r *rig) { r.stop(); <-r.done },
	} {
		for _, how := range [][]string{nil, {"stubborn"}} {
			t.Run(name+strings.Join(how, ""), func(t *testing.T) {
				t.Parallel()
				r := newWindowsRig(t, CommandTimes{Grace: 200 * time.Millisecond, Sweep: 50 * time.Millisecond}, how...).approve()
				a := r.chat("pawly", "agent-1")
				a.want(a.call("echo", "hi", 0), "hi")
				pid := connectorstest.Lines(r.dir, "starts")[0]
				end(r)
				r.until("the command to end", func() bool { return !alive(pid) })
			})
		}
	}
}
