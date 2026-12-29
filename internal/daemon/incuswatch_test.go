package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/incus"
)

// watchedIncus is fakeIncus for the watch on Incus: /1.0 hangs while the file
// $INCUS_HANG exists, as an Incus does whose incusd died while systemd holds
// its socket, and asking an agent anything fails while $INCUS_EXEC_FAIL does.
// The agent's socket is always hidden, so plugging it in again shows in the
// log.
const watchedIncus = `case "$1" in
  query)
    case "$2" in
      /1.0)
        [ -e "$INCUS_HANG" ] && exec sleep 30
        echo '{}' ;;
      *) echo '{"config": {}, "devices": {"agentbox": {"type": "proxy", "listen": "unix:/run/agentbox.sock"}}}' ;;
    esac ;;
  list) if [ -e "$INCUS_LIST" ]; then cat "$INCUS_LIST"; else echo '[{"name": "ab-hello-stack-agent-01", "status": "Running"}]'; fi ;;
  exec)
    [ -e "$INCUS_EXEC_FAIL" ] && { echo "Error: EOF" >&2; exit 1; }
    echo missing ;;
  config) echo "$*" >> "$INCUS_LOG" ;;
esac
exit 0
`

func startWatchedIncus(t *testing.T) (testDaemon, string) {
	t.Helper()
	root := t.TempDir()
	hang := filepath.Join(root, "hang")
	d := startTestDaemon(t, root, watchedIncus, testConfig{env: map[string]string{
		"INCUS_HANG": hang, "INCUS_EXEC_FAIL": filepath.Join(root, "exec-fail"),
		"INCUS_LIST": filepath.Join(root, "list.json"),
	}})
	w := d.srv.incus
	w.probeTimeout = 300 * time.Millisecond
	w.usable = func() bool { return true }
	return d, hang
}

func plugged(t *testing.T, d testDaemon) bool {
	t.Helper()
	got, _ := os.ReadFile(filepath.Join(d.root, "incus.log"))
	return strings.Contains(string(got), "config device remove ab-hello-stack-agent-01 agentbox") &&
		strings.Contains(string(got), "config device add ab-hello-stack-agent-01 agentbox proxy")
}

// An Incus that accepts connections and answers none makes every call fail at
// once, and the API with them, rather than wait; in the VM the daemon restarts
// incus.service once incusd is gone; and when Incus answers again, the agents'
// sockets, which a boot with Incus down left hidden, are plugged in again.
func TestIncusWatchFailsFastRestartsAndPlugsSocketsAgain(t *testing.T) {
	t.Parallel()
	d, hang := startWatchedIncus(t)
	ctx := context.Background()
	addTestAgent(t, d)
	mustWrite(t, hang, "")

	w := d.srv.incus
	w.deadGrace, w.hungGrace, w.restartEvery = 0, time.Hour, 0
	w.unit = func(context.Context) (incusUnit, error) {
		return incusUnit{State: "activating/start-post", MainPID: 0}, nil
	}
	restarts := 0
	w.restart = func(context.Context) error {
		restarts++
		return os.Remove(hang) // systemd starts a new incusd, which answers
	}

	if d.srv.checkIncus(ctx) {
		t.Fatal("an Incus that doesn't answer was taken as answering")
	}
	if restarts != 1 {
		t.Errorf("%d restarts of incus.service, want 1", restarts)
	}
	st := d.srv.incusStatus()
	if st.Answering || st.Since == nil || st.Restarted == nil || !strings.Contains(st.Detail, "AgentBox restarted incus.service") {
		t.Errorf("status = %+v", st)
	}

	// Until the watch asks again, what needs Incus fails at once, with why,
	// and what doesn't need it answers. A listing from the second before is
	// still reused (incus.listTTL): this drops it.
	if _, err := d.srv.cfg.Incus.ProbeInstances(ctx); err == nil {
		t.Error("asking Incus for its instances answered")
	}
	start := time.Now()
	_, err := d.client.Agents(ctx, "")
	if err == nil || !strings.Contains(err.Error(), "Incus isn't answering") {
		t.Errorf("listing agents: %v", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("listing agents took %s", took)
	}
	setup, err := d.client.Setup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range setup.Checks {
		if c.ID == "incus" && !strings.Contains(c.Detail, "hasn't answered AgentBox since") {
			t.Errorf("Setup's Incus check = %+v", c)
		}
	}
	if err := d.client.Ping(ctx); err != nil {
		t.Errorf("the daemon doesn't answer: %v", err)
	}

	if plugged(t, d) {
		t.Fatal("the sockets were plugged in before Incus answered")
	}
	if !d.srv.checkIncus(ctx) {
		t.Fatal("an Incus answering again wasn't taken as answering")
	}
	if st := d.srv.incusStatus(); !st.Answering || st.Detail != "" {
		t.Errorf("status = %+v, want answering", st)
	}
	if err := d.srv.cfg.Incus.Ping(ctx); err != nil {
		t.Errorf("Incus calls still fail: %v", err)
	}
	d.srv.settleMachines(ctx)
	if !plugged(t, d) {
		t.Error("the agent's socket wasn't plugged in again")
	}
	forgetPlugged(t, d)
	d.srv.settleMachines(ctx)
	if plugged(t, d) {
		t.Error("the sockets were plugged in again with nothing having changed")
	}
}

func forgetPlugged(t *testing.T, d testDaemon) {
	t.Helper()
	mustWrite(t, filepath.Join(d.root, "incus.log"), "")
}

// Incus starts the agents that ran one after another once the VM boots, and
// the daemon is up before the last: one that starts after the daemon's first
// look gets its socket too, and again each time its machine starts.
func TestAgentsIncusStartsLaterGetTheirSocket(t *testing.T) {
	t.Parallel()
	d, _ := startWatchedIncus(t)
	ctx := context.Background()
	addTestAgent(t, d)
	list := filepath.Join(d.root, "list.json")
	look := func(status, lastUsed string) bool {
		t.Helper()
		mustWrite(t, list, `[{"name": "ab-hello-stack-agent-01", "status": "`+status+`", "last_used_at": "`+lastUsed+`"}]`)
		forgetPlugged(t, d)
		// Past the listing kept for a second (incus.Fresh).
		d.srv.settleMachines(incus.Fresh(ctx))
		return plugged(t, d)
	}
	if look("Stopped", "2026-12-22T22:43:16Z") {
		t.Fatal("a stopped agent's socket was plugged in")
	}
	if !look("Running", "2026-12-22T23:45:27Z") {
		t.Fatal("an agent started after the daemon's first look has no socket")
	}
	if look("Running", "2026-12-22T23:45:27Z") {
		t.Error("the same start was set up twice")
	}
	if !look("Running", "2026-12-22T23:59:54Z") {
		t.Error("an agent that restarted between two looks has no socket")
	}
}

// An agent that couldn't be asked for its socket is asked again at the
// watch's next answer, a few times.
func TestAgentSocketsAreTriedAgain(t *testing.T) {
	t.Parallel()
	d, _ := startWatchedIncus(t)
	ctx := context.Background()
	addTestAgent(t, d)
	execFail := filepath.Join(d.root, "exec-fail")
	mustWrite(t, execFail, "")

	d.srv.settleMachines(ctx)
	if plugged(t, d) {
		t.Fatal("plugged in with the agent not answering")
	}
	if err := os.Remove(execFail); err != nil {
		t.Fatal(err)
	}
	d.srv.settleMachines(ctx)
	if !plugged(t, d) {
		t.Error("the agent's socket wasn't plugged in on the second look")
	}

	d.srv.incus.starts = map[string]*machineStart{}
	mustWrite(t, execFail, "")
	for range d.srv.incus.settleTries {
		d.srv.settleMachines(ctx)
	}
	if err := os.Remove(execFail); err != nil {
		t.Fatal(err)
	}
	forgetPlugged(t, d)
	d.srv.settleMachines(ctx)
	if plugged(t, d) {
		t.Error("an agent given up on was asked again")
	}
}

// Outside the VM there is no restarting incus.service: the status says how.
func TestIncusWatchOutsideTheVMSaysHowToRestart(t *testing.T) {
	t.Parallel()
	d, hang := startWatchedIncus(t)
	mustWrite(t, hang, "")
	d.srv.incus.restart = nil
	d.srv.checkIncus(context.Background())
	if st := d.srv.incusStatus(); !strings.Contains(st.Detail, "sudo systemctl restart incus.service") {
		t.Errorf("detail = %q", st.Detail)
	}
}

func TestParseIncusUnit(t *testing.T) {
	u, err := parseIncusUnit("MainPID=0\nActiveState=activating\nSubState=start-post\n")
	if err != nil || u.MainPID != 0 || u.State != "activating/start-post" {
		t.Errorf("= %+v, %v", u, err)
	}
	if _, err := parseIncusUnit("nothing"); err == nil {
		t.Error("parsed nothing")
	}
}

func mustWrite(t *testing.T, file, content string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The watch probes Incus past its own mark. On 2026-10-11 a probe timed out
// once, during a memory stall, and Incus answered again 20 ms later; but the
// probe went through the same gate as every other call, which failed it at
// once while the mark was set, so the mark was never cleared and the watch
// went on restarting a healthy incus.service. Through Incus' REST API, as the
// daemon talks to it outside tests: /1.0 hangs once, then answers.
func TestIncusWatchClearsOnceIncusAnswersAgain(t *testing.T) {
	root := t.TempDir()
	l, err := net.Listen("unix", filepath.Join(root, "incus.sock"))
	if err != nil {
		t.Fatal(err)
	}
	var stall atomic.Bool
	reply := func(w http.ResponseWriter, metadata any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "sync", "status": "Success", "status_code": 200, "metadata": metadata})
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/1.0" {
			reply(w, []any{})
			return
		}
		// Every request stalls while stall is set, not only the first: the
		// daemon's own calls may reach /1.0 before the watch's probe does.
		if stall.Load() {
			<-r.Context().Done()
			return
		}
		reply(w, map[string]any{"api_extensions": []string{}, "environment": map[string]any{"server": "incus"}})
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	t.Setenv("INCUS_SOCKET", l.Addr().String())
	// The shared REST connection stays on the socket of the first run, which
	// is gone by the next one (-count>1).
	incus.Forget()
	t.Cleanup(incus.Forget)
	// Probe wants the incus command installed, and runs none of it.
	installed := t.TempDir()
	if err := os.WriteFile(filepath.Join(installed, "incus"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", installed+string(os.PathListSeparator)+os.Getenv("PATH"))

	d := startTestDaemon(t, root, watchedIncus, testConfig{setup: func(s *Server) {
		s.cfg.Incus.Bin = "" // the REST API, not the fake command
	}})
	ctx := context.Background()
	w := d.srv.incus
	w.probeTimeout = 300 * time.Millisecond
	w.usable = func() bool { return true }
	w.hungGrace, w.restartEvery = 0, 0
	w.unit = func(context.Context) (incusUnit, error) {
		return incusUnit{State: "active/running", MainPID: 4242}, nil
	}
	restarts := 0
	w.restart = func(context.Context) error { restarts++; return nil }

	stall.Store(true)
	d.srv.checkIncus(ctx)
	if err := d.srv.cfg.Incus.Ping(ctx); !errors.Is(err, incus.ErrNotAnswering) {
		t.Fatalf("Ping during the stall = %v, want ErrNotAnswering", err)
	}
	if restarts != 1 {
		t.Fatalf("%d restarts of a hung Incus with no grace, want 1", restarts)
	}

	// Incus answers again: the next probe must reach it past the mark.
	stall.Store(false)
	d.srv.checkIncus(ctx)
	if st := d.srv.incusStatus(); !st.Answering {
		t.Errorf("status = %+v, want answering", st)
	}
	if err := d.srv.cfg.Incus.Ping(ctx); err != nil {
		t.Errorf("Incus calls still fail once it answers: %v", err)
	}
	d.srv.checkIncus(ctx)
	if restarts != 1 {
		t.Errorf("incus.service was restarted %d times, %d of them while Incus answered", restarts, restarts-1)
	}
}
