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
		d.editMarks(func(m *setupMarks) { m.Unfinished = true })
		if st := d.Status(ctx); distroOf(d) != DistroUnfinished || st.Problem != ErrUnfinished.Error() || !st.Exists {
			t.Errorf("half made: %+v", st)
		}
		// The app must not start a daemon in it meanwhile.
		if code, err := d.Forward(ctx, []string{"daemon", "start"}); code != 1 || err != ErrUnfinished {
			t.Errorf("Forward = %d, %v", code, err)
		}
		d.editMarks(func(m *setupMarks) { m.Unfinished = false })
		// Stopped, with no daemon.
		if st := d.Status(ctx); st.Setup != nil || st.Problem != "" || st.State.State != "Stopped" {
			t.Errorf("complete: %+v", st)
		}
		d.editMarks(func(m *setupMarks) { m.Unfinished = true })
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
	d.editMarks(func(m *setupMarks) { m.Manual = true })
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
	d.writeMarks(setupMarks{RestartFrom: "boot-1", NoWSL2: "boot-1", Manual: true})
	if err := d.Fix(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := d.Diagnose(context.Background()); s.Step != "" || s.Manual {
		t.Errorf("after: %+v", s)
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
