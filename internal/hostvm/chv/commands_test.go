package chv

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/hostcmd"
	"agentbox/internal/paths"
)

// guestDaemon is the daemon's end in a VM: its routes, over a hybrid vsock
// socket like Cloud Hypervisor's.
func guestDaemon(t *testing.T, socket string, h http.Handler) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(inner) }()
	t.Cleanup(func() { _ = ln.Close(); _ = srv.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				if line, _ := r.ReadString('\n'); line != "CONNECT 1024\n" {
					return
				}
				to, err := net.Dial("tcp", inner.Addr().String())
				if err != nil {
					return
				}
				defer func() { _ = to.Close() }()
				_, _ = io.WriteString(c, "OK 1073741824\n")
				go func() { _, _ = io.Copy(to, r); _ = to.Close() }()
				_, _ = io.Copy(c, to)
			}()
		}
	}()
}

// The supervisor attaches to the daemon over vsock, shows and approves on its
// own socket, runs what is approved, and ends it as the VM stops.
func TestSupervisorRunsConnectorsCommands(t *testing.T) {
	if !hostcmd.Supported() {
		t.Skip("connectors don't run commands on this OS yet, so the supervisor has no routes for them")
	}
	s := testSupervisor(t, &fakeCH{})
	s.p = paths.In(t.TempDir())
	s.commands = s.newCommandHost()
	s.commands.Logf = t.Logf
	spec := hostcmd.Spec{ID: "cmd-1", Name: "studio", Command: "cat", Env: []string{"KEY"}}
	values := map[string]string{"KEY": "v"}
	link := &hostcmd.Link{Lookup: func(context.Context, string) (hostcmd.Spec, map[string]string, error) { return spec, values, nil }}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+hostcmd.LinkPath, func(w http.ResponseWriter, r *http.Request) { _ = link.ServeLink(w, r) })
	mux.HandleFunc("GET "+hostcmd.LinkPath+"/{run}", func(w http.ResponseWriter, r *http.Request) {
		_ = link.ServeRun(w, r, r.PathValue("run"))
	})
	guestDaemon(t, s.l.VsockSocket(), mux)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.commandLoop(ctx) }()
	defer func() { stop(); <-done }()

	ask := func(method, path string, body any, into any) int {
		b, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, httptest.NewRequest(method, api.HostConnectorsPath+path, strings.NewReader(string(b))))
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			t.Fatalf("%s %s: %s", method, path, w.Body)
		}
		return w.Code
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("waited too long for %s", what)
			}
		}
	}
	var shown api.HostConnector
	until("the supervisor to attach", func() bool { return ask("GET", "/cmd-1", nil, &shown) == http.StatusOK })
	if shown.Approved || shown.Line != "cat" || !filepath.IsAbs(shown.Path) {
		t.Fatalf("shown = %+v", shown)
	}
	if err := link.Check(spec); err == nil {
		t.Fatal("it may run before it is approved")
	}
	if code := ask("POST", "/cmd-1/approve", api.ApproveHostConnectorRequest{Fingerprint: shown.Fingerprint, Path: shown.Path}, &shown); code != http.StatusOK || !shown.Approved {
		t.Fatalf("approving: %d %+v", code, shown)
	}
	until("the daemon to hear of it", func() bool { return link.Check(spec) == nil })
	p, err := link.Start(ctx, spec, values)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = p.Write([]byte("hello\n"))
	if line, err := bufio.NewReader(p.Stdout).ReadString('\n'); err != nil || line != "hello\n" {
		t.Fatalf("it said %q, %v", line, err)
	}
	go func() { _, _ = io.Copy(io.Discard, p.Stdout) }()
	stop() // as run does, however the VM ends
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor left while a command ran")
	}
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the daemon wasn't told")
	}
}
