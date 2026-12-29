package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// steerArg, as the test binary's first argument, makes it an `agentbox
// pr-steering <project> on`: <binary> steer <socket> <project> <answer file>.
const steerArg = "steer-as-somebody"

func maybeSteer() {
	if len(os.Args) != 5 || os.Args[1] != steerArg {
		return
	}
	answer := "ok"
	if _, err := api.NewClient(os.Args[2]).SetPRSteering(context.Background(), os.Args[3], true); err != nil {
		answer = err.Error()
	}
	// In one step, for a test waiting for it.
	_ = os.WriteFile(os.Args[4]+".tmp", []byte(answer), 0o600)
	_ = os.Rename(os.Args[4]+".tmp", os.Args[4])
	os.Exit(0)
}

// steering is the command line that turns steering on for project "web", which
// is on GitHub, and the answer it got.
func steering(t *testing.T, d testDaemon) (command string, answer func() string) {
	t.Helper()
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skip("needs /proc")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.srv.store.Project(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	githubRepoStub(t, d, p.Root)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":42,"login":"me","type":"User"}`))
	}))
	t.Cleanup(stub.Close)
	d.setGitHub(t, stub.URL)
	file := filepath.Join(t.TempDir(), "answer")
	return fmt.Sprintf("'%s' %s '%s' web '%s'", exe, steerArg, d.paths.Socket(), file), func() string {
		var b []byte
		waitFor(t, "the command's answer", func() bool {
			var err error
			b, err = os.ReadFile(file)
			return err == nil
		})
		return string(b)
	}
}

// aside is command started once whoever starts it is gone, so that it
// descends from nobody, with another HOME.
func aside(command string) string {
	return "(HOME=/tmp setsid sh -c \"sleep 0.3; exec " + strings.ReplaceAll(command, `"`, `\"`) + "\" >/dev/null 2>&1 </dev/null &)"
}

// A chat writes prechecks, and the daemon runs them itself: what one asks the
// daemon for is the chat's, not the user's.
func TestAPrecheckMayNotChangeWhoSteers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		as   func(command string) string
	}{
		{"as it is", func(c string) string { return c }},
		{"with another HOME", func(c string) string { return "HOME=/tmp " + c }},
		{"with no environment", func(c string) string { return "exec env -i " + c }},
		{"out of the precheck's processes", aside},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, lead := oneProject(t)
			command, answer := steering(t, d)
			sc, err := lead.LeadAddSchedule(ctx, api.ScheduleRequest{Task: str("Triage."), Every: str("1h"), Precheck: str(tc.as(command))})
			if err != nil {
				t.Fatal(err)
			}
			if run, err := d.client.RunSchedule(ctx, "web", sc.ID); err != nil || run.Outcome != state.ScheduleRunSent {
				t.Fatalf("RunSchedule() = %+v, %v", run, err)
			}
			if got := answer(); got != errUserOnly.Error() {
				t.Errorf("the daemon answered %q", got)
			}
			if st, err := d.client.PRSteering(ctx, "web"); err != nil || st.On {
				t.Errorf("a precheck turned steering on: %+v, %v", st, err)
			}
		})
	}
}

// The user's own terminal still may.
func TestTheUsersProcessChangesWhoSteers(t *testing.T) {
	t.Parallel()
	d, _ := oneProject(t)
	command, answer := steering(t, d)
	cmd := exec.Command("sh", "-c", aside(command))
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got := answer(); got != "ok" {
		t.Errorf("the daemon answered %q", got)
	}
	if st, err := d.client.PRSteering(context.Background(), "web"); err != nil || !st.On {
		t.Errorf("steering is %+v, %v", st, err)
	}
}

// A process that ended before the daemon could look at it may be anybody's: it
// doesn't pass for the user's.
func TestWhoCantBeToldIsNotTheUser(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skip("needs /proc")
	}
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if !d.srv.fromLead(context.WithValue(context.Background(), peerKey{}, gone.Process.Pid)) {
		t.Error("a process that is gone passes for the user's")
	}
}

// A precheck is told apart without passing for a command the chat runs in a
// scheduled run: what it changes doesn't show the quiet run before it, and it
// has the environment it had besides.
func TestAPrecheckLeavesQuietRunsQuiet(t *testing.T) {
	t.Setenv(api.LeadEnv, "")
	t.Setenv("PRECHECK_TEST", "the daemon's")
	h := newHeldRuns(t)
	ctx := context.Background()
	quiet := h.during(t, func() {})
	if quiet.Outcome != state.ScheduleRunNothing {
		t.Fatalf("the run went %+v", quiet)
	}
	before := len(scheduleChips(t, h.d, "web"))

	command, answer := steering(t, h.d)
	check := command + `; echo "[$AGENTBOX_LEAD] [$AGENTBOX_FOR_CHAT] [$PRECHECK_TEST]"; exit 1`
	sc, err := h.d.client.AddSchedule(ctx, "web", api.ScheduleRequest{Task: str("Triage."), Every: str("1h"), Precheck: &check})
	if err != nil {
		t.Fatal(err)
	}
	run, err := h.d.client.RunSchedule(ctx, "web", sc.ID)
	if err != nil || run.Outcome != state.ScheduleRunSkipped {
		t.Fatalf("RunSchedule() = %+v, %v", run, err)
	}
	if want := "[] [" + h.ref + "] [the daemon's]"; !strings.HasSuffix(run.Error, want) {
		t.Errorf("the precheck said %q, want %q", run.Error, want)
	}
	answer() // it did ask the daemon for a change
	time.Sleep(50 * time.Millisecond)
	runs, err := h.d.client.ScheduleRuns(ctx, "web", h.sc.ID)
	if err != nil || runs[0].Outcome != state.ScheduleRunNothing || runs[0].ChatItem != "" {
		t.Errorf("the quiet run before it went %+v, %v", runs[0], err)
	}
	if chips := scheduleChips(t, h.d, "web"); len(chips) != before {
		t.Errorf("%d runs show in the chat, want %d", len(chips), before)
	}
}
