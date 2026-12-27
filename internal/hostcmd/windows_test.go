package hostcmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBatchLine(t *testing.T) {
	t.Parallel()
	const npx = `C:\Program Files\nodejs\npx.cmd`
	got := batchLine(npx, []string{"-y", "chrome-devtools-mcp@latest", "--autoConnect", "a b", "x&calc", `C:\my dir\`, ""})
	want := `cmd.exe /e:ON /v:OFF /d /s /c ""C:\Program Files\nodejs\npx.cmd" -y chrome-devtools-mcp@latest --autoConnect "a b" "x&calc" "C:\my dir\\" """`
	if got != want {
		t.Errorf("batchLine\n %s\nwant\n %s", got, want)
	}
	for _, bad := range []string{"%PATH%", `say "hi"`} {
		if batchProblem(npx, []string{bad}) == nil {
			t.Errorf("a batch file is given %s, which cmd.exe changes", bad)
		}
	}
}

func TestWindowsPrograms(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	exe, script := filepath.Join(home, "tool.EXE"), filepath.Join(home, "run.cmd")
	for _, f := range []string{exe, script, filepath.Join(home, "agentbox.exe")} {
		if err := os.WriteFile(f, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	front, interop := filepath.Join(home, "agentbox.exe"), error(nil)
	w := &Windows{Front: func() string { return front }, Home: home, Interop: func() error { return interop },
		Path: func(p string) (string, bool) { return p, strings.HasPrefix(p, home) }}

	if p, err := w.resolve(exe, home); err != nil || p != exe || !isWindowsProgram(p) {
		t.Errorf("resolve(%s) = %s, %v", exe, p, err)
	}
	for command, want := range map[string]string{
		`C:\no\such\npx.cmd`: "/mnt/c/no/such/npx.cmd",
		`C:/no/such/npx.cmd`: "/mnt/c/no/such/npx.cmd",
		"no-such-program-x":  `like C:\Program Files\nodejs\npx.cmd`,
	} {
		if p, err := w.resolve(command, home); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("resolve(%s) = %s, %v; want an error with %s", command, p, err, want)
		}
	}

	if err := w.check(exe, []string{"%A%"}, []string{"KEY"}); err != nil {
		t.Errorf("check: %v", err)
	}
	for name, err := range map[string]error{
		"a batch file given %A%":  w.check(script, []string{"%A%"}, nil),
		"WSLENV as a variable":    w.check(exe, nil, []string{"wslenv"}),
		"a program in the distro": w.check("/opt/tool.exe", nil, nil),
	} {
		if err == nil {
			t.Errorf("%s passes", name)
		}
	}
	interop = errors.New("off")
	if err := w.check(exe, nil, nil); !errors.Is(err, interop) {
		t.Errorf("with interop off: %v", err)
	}
	interop, front = nil, ""
	if err := w.check(exe, nil, nil); err == nil || !strings.Contains(err.Error(), "agentbox.exe") {
		t.Errorf("without agentbox.exe: %v", err)
	}

	// Names cross, never values, and only ours.
	got := w.crossing([]string{"WSLENV=PATH/l", "WSL_INTEROP=/run/WSL/8_interop", "TOKEN=x"}, []string{"API_KEY"})
	if !slices.Equal(got, []string{"WSLENV=API_KEY:AGENTBOX_FOR_CHAT", "WSL_INTEROP=/run/WSL/8_interop"}) {
		t.Errorf("crossing = %q", got)
	}
}

func TestFreshEnv(t *testing.T) {
	t.Parallel()
	fresh := []string{`Path=C:\Windows\system32;C:\Program Files\nodejs\;C:\Users\ana\bin`, "NEW=1", "KEY=windows", "windir=C:\\Windows"}
	have := []string{`PATH=C:\WINDOWS\System32\;D:\only here`, "KEY=secret", "WSLENV=KEY:AGENTBOX_FOR_CHAT", "AGENTBOX_FOR_CHAT=connector x"}
	want := []string{`PATH=C:\Windows\system32;C:\Program Files\nodejs\;C:\Users\ana\bin;D:\only here`, "KEY=secret", "WSLENV=KEY:AGENTBOX_FOR_CHAT", "AGENTBOX_FOR_CHAT=connector x", "NEW=1", "windir=C:\\Windows"}
	if got := freshEnv(have, fresh); !slices.Equal(got, want) {
		t.Errorf("freshEnv\n %q\nwant\n %q", got, want)
	}
	own := []string{`Path=D:\mine`, "WSLENV=Path:AGENTBOX_FOR_CHAT"}
	if got := freshEnv(own, fresh); got[0] != own[0] {
		t.Errorf("the connector's own PATH became %s", got[0])
	}
}

func TestUTF8Lines(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	u := &utf8Lines{to: &out, decode: func(b []byte) []byte { return bytes.ReplaceAll(b, []byte{0xc6}, []byte("ã")) }}
	for _, part := range []string{"\"node\" n\xc6", "o\r\nj\xc3", "\xa1 \u00e9\nend"} {
		_, _ = u.Write([]byte(part))
	}
	u.flush()
	if got := out.String(); got != "\"node\" não\r\njá é\nend" {
		t.Errorf("wrote %q", got)
	}
}
