package hostos

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWindowsHome(t *testing.T) {
	users := t.TempDir()
	old := windowsUsers
	windowsUsers = users
	t.Cleanup(func() { windowsUsers = old })
	t.Setenv("USER", "ana")
	t.Setenv(WindowsHomeEnv, "")

	fakeRelease(t, "6.1.0-generic")
	t.Setenv(WindowsHomeEnv, "/mnt/c/Users/Ana")
	if got := WindowsHome(); got != "" {
		t.Errorf("outside WSL: %q, want none", got)
	}

	fakeRelease(t, "6.6.87.2-microsoft-standard-WSL2")
	if got := WindowsHome(); got != "/mnt/c/Users/Ana" {
		t.Errorf("with the front end's: %q", got)
	}
	t.Setenv(WindowsHomeEnv, "")
	if got := WindowsHome(); got != "" {
		t.Errorf("with no such user's folder: %q, want none", got)
	}
	if err := os.Mkdir(filepath.Join(users, "ana"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := WindowsHome(); got != filepath.Join(users, "ana") {
		t.Errorf("found by the user's name: %q", got)
	}
}

func TestDrivePath(t *testing.T) {
	for p, want := range map[string]string{"/mnt/c": `C:\`, "/mnt/c/Program Files/x.exe": `C:\Program Files\x.exe`, "/home/ana/x.exe": "", "/mnt/wsl/x": ""} {
		if got, ok := DrivePath(p); got != want || ok != (want != "") {
			t.Errorf("DrivePath(%s) = %s, %v", p, got, ok)
		}
	}
}

func TestInterop(t *testing.T) {
	old := binfmt
	binfmt = t.TempDir()
	t.Cleanup(func() { binfmt = old })
	if err := Interop(); err != nil {
		t.Errorf("where the kernel can't be asked: %v", err)
	}
	if err := os.WriteFile(filepath.Join(binfmt, "status"), []byte("enabled\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if Interop() == nil {
		t.Error("nothing registered, and it's on")
	}
	for text, on := range map[string]bool{"disabled\n": false, "enabled\ninterpreter /init\n": true} {
		if err := os.WriteFile(filepath.Join(binfmt, "WSLInterop-late"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if (Interop() == nil) != on {
			t.Errorf("%q: %v", text, Interop())
		}
	}
}

func TestCrossWSL(t *testing.T) {
	env := []string{"A=1", "WSLENV=X/p:Y"}
	fakeRelease(t, "6.1.0-generic")
	if got := CrossWSL(env, "A"); !slices.Equal(got, env) {
		t.Errorf("outside WSL: %q", got)
	}
	fakeRelease(t, "6.6.87.2-microsoft-standard-WSL2")
	if got := CrossWSL(env, "A"); got[len(got)-1] != "WSLENV=X/p:Y:A" {
		t.Errorf("in WSL: %q", got)
	}
}

func TestWindowsFront(t *testing.T) {
	fakeRelease(t, "6.6.87.2-microsoft-standard-WSL2")
	home := t.TempDir()
	t.Setenv(WindowsHomeEnv, home)
	t.Setenv(WindowsFrontEnv, filepath.Join(home, "gone.exe"))
	if got := WindowsFront(); got != "" {
		t.Errorf("with none there: %q", got)
	}
	exe := filepath.Join(home, "AppData", "Local", "AgentBox", "bin", "agentbox.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := WindowsFront(); got != exe {
		t.Errorf("the app's copy: %q", got)
	}
}
