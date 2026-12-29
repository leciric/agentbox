package hostwsl

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// registered has Windows' registry list these distros, or be unreadable.
func registered(t *testing.T, ok bool, names ...string) {
	t.Helper()
	was := registeredDistros
	registeredDistros = func() ([]string, bool) { return names, ok }
	t.Cleanup(func() { registeredDistros = was })
}

func mustMark(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// unwritable has setup's marks fail to be saved or removed.
func unwritable(t *testing.T, d *Distro) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(d.marksPath(), "x"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestStatusDistro: what the app starts setup by itself for is a distro known
// to be missing or half set up, and never one that's there, or a wsl.exe that
// didn't say.
func TestStatusDistro(t *testing.T) {
	ctx := context.Background()
	distroOf := func(d *Distro) string {
		if s := d.Status(ctx).Setup; s != nil {
			return s.Distro
		}
		return ""
	}
	t.Run("missing, half made, complete, removed", func(t *testing.T) {
		d := fakeDistro(t)
		fakeWindows(t, realPC())
		if got := distroOf(d); got != DistroMissing {
			t.Errorf("missing: %q", got)
		}
		imported(t, d)
		mustMark(t, d.editMarks(func(m *setupMarks) { m.Unfinished = true }))
		if st := d.Status(ctx); distroOf(d) != DistroUnfinished || st.Problem != ErrUnfinished.Error() || !st.Exists {
			t.Errorf("half made: %+v", st)
		}
		// The app must not start a daemon in it meanwhile.
		if code, err := d.Forward(ctx, []string{"daemon", "start"}); code != 1 || err != ErrUnfinished {
			t.Errorf("Forward = %d, %v", code, err)
		}
		mustMark(t, d.editMarks(func(m *setupMarks) { m.Unfinished = false }))
		// Stopped, with no daemon.
		if st := d.Status(ctx); st.Setup != nil || st.Problem != "" || st.State.State != "Stopped" {
			t.Errorf("complete: %+v", st)
		}
		mustMark(t, d.editMarks(func(m *setupMarks) { m.Unfinished = true }))
		if err := d.Unregister(ctx); err != nil {
			t.Fatal(err)
		}
		if m := d.readMarks(); distroOf(d) != DistroMissing || m != (setupMarks{}) {
			t.Errorf("removed: %q, %+v", distroOf(d), m)
		}
	})
	t.Run("wsl.exe stuck", func(t *testing.T) {
		d := fakeDistro(t)
		fakeWindows(t, realPC())
		was := listTimeout
		listTimeout = 300 * time.Millisecond
		t.Cleanup(func() { listTimeout = was })
		d.Env = append(d.Env, "FAKEWSL_HANG=--list")
		registered(t, true)
		if st := d.Status(ctx); st.Problem == "" || distroOf(d) != "" {
			t.Errorf("%+v %+v", st, st.Setup)
		}
	})
	t.Run("wsl --list fails, the registry has the distro", func(t *testing.T) {
		d := fakeDistro(t)
		fakeWindows(t, realPC())
		d.Env = append(d.Env, "FAKEWSL_LANG=pt-BR-old")
		registered(t, true, "Ubuntu", "agentbox")
		if st := d.Status(ctx); !st.Exists || st.Problem == "" || distroOf(d) != "" {
			t.Errorf("%+v %+v", st, st.Setup)
		}
	})
}

// TestInitMarks: a setup that fails once the distro may be made leaves it to
// finish, asks for setup by itself again, and lets the next init in.
func TestInitMarks(t *testing.T) {
	d := fakeDistro(t)
	fakeWindows(t, realPC())
	ctx := context.Background()
	mustMark(t, d.editMarks(func(m *setupMarks) { m.Manual = true }))
	if s := d.Diagnose(ctx); !s.Manual {
		t.Errorf("auto-setup off: %+v", s)
	}
	t.Setenv("AGENTBOX_WSL_ROOTFS", filepath.Join(t.TempDir(), "never.tar.gz"))
	for range 2 {
		if err := d.Init(ctx); err == nil {
			t.Fatal("Init imported an image that isn't there")
		}
	}
	if m := d.readMarks(); !m.Unfinished || m.Manual {
		t.Errorf("marks = %+v", m)
	}
	if s := d.Status(ctx).Setup; s == nil || s.Distro != DistroMissing || s.Step != "" {
		t.Errorf("status = %+v", s)
	}
}

// TestUpgradeUnfinished: an upgrade starts no daemon in a distro half set up,
// and does once it's finished.
func TestUpgradeUnfinished(t *testing.T) {
	d := fakeDistro(t)
	imported(t, d)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = d.exec(ctx, false, nil, "agentbox", "daemon", "stop") })
	mustMark(t, d.editMarks(func(m *setupMarks) { m.Unfinished = true }))
	if err := d.Upgrade(ctx); err != ErrUnfinished {
		t.Fatalf("Upgrade = %v", err)
	}
	if _, err := os.Stat(filepath.Join(d.fakeEnv("FAKEWSL_ROOT"), "daemon-env")); err == nil {
		t.Error("a daemon was started anyway")
	}
	mustMark(t, d.editMarks(func(m *setupMarks) { m.Unfinished = false }))
	if err := d.Upgrade(ctx); err != nil || !d.daemonAnswers(ctx, 0) {
		t.Errorf("Upgrade once finished = %v", err)
	}
}

// TestMarksNotSaved: a distro is neither made nor converted when it couldn't be
// marked as unfinished, as it would be taken for a complete one.
func TestMarksNotSaved(t *testing.T) {
	ctx := context.Background()
	t.Run("made", func(t *testing.T) {
		d := fakeDistro(t)
		fakeWindows(t, realPC())
		t.Setenv("AGENTBOX_WSL_ROOTFS", d.Binary) // any file will do for the fake
		unwritable(t, d)
		if err := d.Init(ctx); err == nil || !strings.Contains(err.Error(), "couldn't save how far setup got") {
			t.Errorf("Init = %v", err)
		}
		if st, err := d.State(ctx); err != nil || st.Exists {
			t.Errorf("made anyway: %+v, %v", st, err)
		}
	})
	t.Run("converted", func(t *testing.T) {
		d := fakeDistro(t)
		imported(t, d)
		if err := os.WriteFile(filepath.Join(d.fakeEnv("FAKEWSL_ROOT"), "distros", "agentbox"), []byte("1"), 0o644); err != nil {
			t.Fatal(err)
		}
		unwritable(t, d)
		if err := d.convert(ctx); err == nil {
			t.Error("convert went on")
		}
		if st, _ := d.State(ctx); st.Version != 1 {
			t.Errorf("converted anyway: %+v", st)
		}
	})
	t.Run("cleared", func(t *testing.T) {
		d := fakeDistro(t)
		if err := d.writeMarks(setupMarks{}); err != nil {
			t.Errorf("no marks to clear: %v", err)
		}
		unwritable(t, d)
		if err := d.writeMarks(setupMarks{}); err == nil {
			t.Error("marks that couldn't be removed count as removed")
		}
	})
}

// TestAutoSetup: the choice outlives the distro, and is never written over a
// running init's marks.
func TestAutoSetup(t *testing.T) {
	ctx := context.Background()
	d := fakeDistro(t)
	fakeWindows(t, realPC())
	imported(t, d)
	mustMark(t, d.setAutoSetup(ctx, false))
	mustMark(t, d.editMarks(func(m *setupMarks) { m.Unfinished, m.RestartFrom = true, "boot-0" }))
	if err := d.Unregister(ctx); err != nil {
		t.Fatal(err)
	}
	if m := d.readMarks(); m != (setupMarks{Manual: true}) {
		t.Errorf("after delete: %+v", m)
	}
	mustMark(t, d.setAutoSetup(ctx, true))
	if m := d.readMarks(); m.Manual {
		t.Errorf("on: %+v", m)
	}

	was := autoSetupWait
	autoSetupWait = 200 * time.Millisecond
	t.Cleanup(func() { autoSetupWait = was })
	unlock, err := d.lockSetup(ctx) // init, running
	if err != nil {
		t.Fatal(err)
	}
	mustMark(t, d.editMarks(func(m *setupMarks) { m.Unfinished = true }))
	if err := d.setAutoSetup(ctx, false); err == nil || !strings.Contains(err.Error(), "being set up right now") {
		t.Errorf("off during init = %v", err)
	}
	unlock()
	mustMark(t, d.setAutoSetup(ctx, false))
	if m := d.readMarks(); m != (setupMarks{Unfinished: true, Manual: true}) {
		t.Errorf("marks = %+v", m)
	}
}

// TestListFails: only a `wsl --list` that says there are no distros is one: any
// other failure has the app start nothing.
func TestListFails(t *testing.T) {
	const legacy = "O Subsistema do Windows para Linux não tem distribuições instaladas."
	for _, tc := range []struct {
		name, said string
		readable   bool
		names      []string
		missing    bool
	}{
		{"legacy message, no distros", legacy, true, nil, true},
		{"legacy message, registry unreadable", legacy, false, nil, false},
		{"no code, but there are distros", "Falha não especificada", true, []string{"Ubuntu"}, false},
		{"access denied", "Acesso negado.\r\nCódigo de erro: Wsl/Service/E_ACCESSDENIED", true, nil, false},
		{"service error", "The service did not respond.\r\nError code: 0x8007041d", true, nil, false},
		{"access denied, other distros", "Access is denied.\r\nError code: Wsl/Service/E_ACCESSDENIED", true, []string{"Ubuntu"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := fakeDistro(t)
			fakeWindows(t, realPC())
			d.Env = append(d.Env, "FAKEWSL_LIST_FAIL="+tc.said)
			registered(t, tc.readable, tc.names...)
			st := d.Status(context.Background())
			if got := st.Setup.Distro == DistroMissing; got != tc.missing || (!tc.missing && (st.Setup.Distro != "" || st.Problem == ErrNotCreated.Error())) {
				t.Errorf("%+v %+v", st, st.Setup)
			}
		})
	}
}

// TestInitConvertsWSL1: a distro on WSL 1 is converted, not refused each time.
func TestInitConvertsWSL1(t *testing.T) {
	d := fakeDistro(t)
	fakeWindows(t, realPC())
	ctx := context.Background()
	imported(t, d)
	if err := os.WriteFile(filepath.Join(d.fakeEnv("FAKEWSL_ROOT"), "distros", "agentbox"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := d.Status(ctx).Setup; s == nil || s.Distro != DistroUnfinished {
		t.Fatalf("status = %+v", s)
	}
	var log strings.Builder
	d.Log = &log
	if err := d.convert(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := d.State(ctx); st.Version != 2 || !strings.Contains(log.String(), "Converting AgentBox") {
		t.Errorf("%+v\n%s", st, log.String())
	}
	if !d.readMarks().Unfinished {
		t.Error("a converted distro isn't marked as unfinished")
	}
}

// TestSetupLock: one init at a time.
func TestSetupLock(t *testing.T) {
	d := fakeDistro(t)
	unlock, err := d.lockSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := d.lockSetup(ctx); err == nil {
		t.Fatal("two setups at once")
	}
	unlock()
	again, err := d.lockSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	again()
}

// TestFixClearsAnEarlierTrys: a fix that works ends the restart an earlier
// one in the same boot asked for, which would stop setup.
func TestFixClearsAnEarlierTrys(t *testing.T) {
	d := fakeDistro(t)
	fakeWindows(t, realPC())
	fakeElevate(t, d, false)
	mustMark(t, d.writeMarks(setupMarks{RestartFrom: "boot-1", NoWSL2: "boot-1", Manual: true}))
	if err := d.Fix(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := d.Diagnose(context.Background()); s.Step != "" || s.Manual {
		t.Errorf("after: %+v", s)
	}
}

// TestFixInconclusive: a probe that failed for another reason doesn't show WSL
// 2 works, so a restart asked for still is.
func TestFixInconclusive(t *testing.T) {
	d := fakeDistro(t)
	fakeWindows(t, realPC())
	fakeElevate(t, d, false)
	d.Env = append(d.Env, "FAKEWSL_IMPORT_FAIL=1")
	marks := setupMarks{RestartFrom: "boot-1", NoWSL2: "boot-1"}
	mustMark(t, d.writeMarks(marks))
	if err := d.Fix(context.Background()); err != ErrRestartWindows {
		t.Errorf("Fix = %v", err)
	}
	if m := d.readMarks(); m != marks {
		t.Errorf("marks = %+v", m)
	}
}

func TestSameBoot(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"2026-12-27T10:00:00.5000000Z", "2026-12-27T10:00:00.5000000Z", true},
		{"2026-12-27T10:00:00.5000000Z", "2026-12-27T10:00:09.1234567Z", true}, // the clock was set
		{"2026-12-27T10:00:00.5000000Z", "2026-12-27T10:05:00.0000000Z", false},
		{"boot-1", "boot-2", false},
		{"", "2026-12-27T10:00:00Z", false},
	} {
		if got := sameBoot(tc.a, tc.b); got != tc.want {
			t.Errorf("sameBoot(%q, %q) = %v", tc.a, tc.b, got)
		}
	}
}

// TestVersionLabels: `wsl --version`'s label is Windows' language's.
func TestVersionLabels(t *testing.T) {
	for _, line := range []string{"WSL version: 2.4.13.0", "Versão do WSL: 2.4.13.0", "Version WSL : 2.4.13.0", "WSL 版本： 2.4.13.0", "WSL バージョン: 2.4.13.0"} {
		if m := versionLine.FindStringSubmatch(line); m == nil || m[1] != "2.4.13.0" {
			t.Errorf("%q: %q", line, m)
		}
	}
}
