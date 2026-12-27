package hostcmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"agentbox/internal/api"
	"agentbox/internal/hostos"
)

// On Windows the host is the daemon in AgentBox's WSL distro, which runs the
// distro's programs as any Linux host does, and Windows' through WSL's interop.
// What interop gives it for one of those is a process in the distro (the shim)
// that relays its stdio. Signals don't cross, and the shim's end ends only the
// one process it started: cmd.exe would go and the server it started stay.
//
// So a Windows program is started by agentbox.exe (RunWindows), which puts
// itself and all it starts in a job object that Windows ends as a whole, however
// agentbox.exe goes: told to (frameKill), or ended by interop because the shim
// went, which goes with this process (commandAttr). Nothing is looked for by
// its name, so the user's own Chrome or Node isn't touched.
//
//	Host ═ frames ═ shim ═ interop ═ agentbox.exe connector-run ─ stdio ─ command

// WindowsRunArg is agentbox.exe's command for it.
const WindowsRunArg = "connector-run"

// Frames on agentbox.exe's stdin, beside frameStdin and frameClose.
const (
	frameSpec = 'S' // the first: a windowsSpec
	frameKill = 'K' // end the command, and all it started, now
)

// windowsSpec is what agentbox.exe runs. The variables aren't in it: they are
// its own (WSLENV), and what it starts inherits them.
type windowsSpec struct {
	Path string   `json:"path"` // as Windows has it
	Args []string `json:"args"`
}

// Windows is how a Host in a WSL distro runs Windows programs.
type Windows struct {
	// Front is agentbox.exe, at its path in the distro, "" when it isn't known.
	Front func() string
	// Home is the folder they run in: the Windows user's home, at its path in
	// the distro. In one of the distro's own, cmd.exe complains of a UNC path
	// and moves to C:\Windows.
	Home string
	// Interop says why Windows programs can't be started from the distro.
	Interop func() error
	// Path is a file of the distro's as Windows has it, false for one that
	// isn't on a Windows drive.
	Path func(string) (string, bool)
}

// InWSL is Windows for the distro this process runs in.
func InWSL() *Windows {
	home := hostos.WindowsHome()
	if home == "" {
		home = "/mnt/c"
	}
	return &Windows{Front: hostos.WindowsFront, Home: home, Interop: hostos.Interop, Path: hostos.DrivePath}
}

// windowsExts are the programs Windows starts, in the order it looks for them.
var windowsExts = []string{".com", ".exe", ".bat", ".cmd"}

func isWindowsProgram(p string) bool {
	return slices.Contains(windowsExts, strings.ToLower(path.Ext(p)))
}

// isBatch is whether cmd.exe runs p, which reads its arguments its own way.
func isBatch(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	return ext == ".bat" || ext == ".cmd"
}

var driveCommand = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// resolve finds the program command names: a Windows path (C:\...), with or
// without its extension, or what resolve takes.
func (w *Windows) resolve(command, home string) (string, error) {
	if !driveCommand.MatchString(command) {
		p, err := resolve(command, home)
		if err != nil && !strings.Contains(command, "/") {
			return "", fmt.Errorf(`%s isn't on the PATH of AgentBox's Linux distro, where Windows' programs aren't: for one of those give its full path, like C:\Program Files\nodejs\npx.cmd`, command)
		}
		return p, err
	}
	p, _ := hostos.LinuxPath(command, "")
	try := []string{p}
	if !isWindowsProgram(p) {
		try = nil
		for _, ext := range windowsExts {
			try = append(try, p+ext)
		}
	}
	for _, p := range try {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return "", fmt.Errorf("%s isn't a program Windows can start: it takes a .exe, .com, .bat or .cmd", command)
	}
	return "", fmt.Errorf("%s isn't on your computer (AgentBox looks for it at %s)", command, p)
}

// check says why the Windows program p can't be run, before the user approves
// it and before it is.
func (w *Windows) check(p string, args, env []string) error {
	if err := w.Interop(); err != nil {
		return err
	}
	if w.Front() == "" {
		return errors.New("AgentBox's daemon doesn't know where agentbox.exe is, which starts Windows programs for it: quit AgentBox, run agentbox daemon stop in PowerShell, and open AgentBox again")
	}
	win, ok := w.Path(p)
	if !ok {
		return fmt.Errorf("%s is a Windows program inside AgentBox's Linux distro: put it on C: or another Windows drive", p)
	}
	for _, name := range env {
		if strings.EqualFold(name, hostos.WSLEnv) {
			return fmt.Errorf("a Windows program can't be given %s, which is how WSL gives it the others", name)
		}
	}
	if isBatch(p) {
		return batchProblem(win, args)
	}
	return nil
}

// batchProblem refuses what cmd.exe would change on its way to a batch file,
// quoted or not: it would run something the user wasn't shown.
func batchProblem(win string, args []string) error {
	for _, a := range append([]string{win}, args...) {
		if strings.ContainsAny(a, `"%`) {
			return fmt.Errorf(`%s is a batch file, which can't be given " or %% as they are: run C:\Windows\System32\cmd.exe with /c and the whole line as its arguments instead`, win)
		}
	}
	return nil
}

var batchPlain = regexp.MustCompile(`^[A-Za-z0-9_@+:./\\-]+$`)

// batchLine is the cmd.exe command line that runs a batch file with args as
// they are, past batchProblem: in quotes, where nothing else means anything.
func batchLine(win string, args []string) string {
	line := `"` + win + `"`
	for _, a := range args {
		if !batchPlain.MatchString(a) {
			// The program the batch file hands it to reads \" as a quote.
			end := len(a) - len(strings.TrimRight(a, `\`))
			a = `"` + a + strings.Repeat(`\`, end) + `"`
		}
		line += " " + a
	}
	return `cmd.exe /e:ON /v:OFF /d /s /c "` + line + `"`
}

// command is agentbox.exe about to run the Windows program p, once it is sent
// the spec.
func (w *Windows) command(p string, args, env []string, values map[string]string) (*exec.Cmd, []byte, error) {
	if err := w.check(p, args, slices.Collect(maps.Keys(values))); err != nil {
		return nil, nil, err
	}
	win, _ := w.Path(p)
	spec, err := json.Marshal(windowsSpec{Path: win, Args: args})
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(w.Front(), WindowsRunArg)
	cmd.Dir, cmd.Env = w.Home, env
	return cmd, spec, nil
}

// crossing are the variables that take names into Windows: WSLENV, which is
// how interop knows which of the environment a Windows program gets (names,
// never values), and the way to interop, which this process has when WSL started
// it and its children otherwise find from pid 1's.
//
// The mark that a command isn't the user (api.ForChatEnv) always crosses, for a
// Linux program too: either may start agentbox.exe, or wsl.exe, and be back in
// the distro as a process of nobody's.
func (w *Windows) crossing(have, names []string) []string {
	names = append(slices.Clone(names), api.ForChatEnv)
	out := []string{hostos.WSLEnv + "=" + strings.Join(names, ":")}
	for _, kv := range have {
		if strings.HasPrefix(kv, "WSL_INTEROP=") {
			out = append(out, kv)
		}
	}
	return out
}

// startError is why agentbox.exe didn't start.
func (w *Windows) startError(err error) error {
	if errors.Is(err, syscall.ENOEXEC) {
		return hostos.ErrInterop
	}
	return fmt.Errorf("starting agentbox.exe, which runs Windows programs: %w", err)
}

// RunWindows is `agentbox.exe connector-run`: it runs the command in the first
// frame on in, with the rest as its stdin, and out and stderr as its own. What
// it returns, the command's exit code, is for the process to exit with: that
// ends whatever the command left behind.
func RunWindows(in io.Reader, out, stderr *os.File) int {
	fail := func(err error) int {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	kind, b, err := readFrame(in)
	if err != nil || kind != frameSpec {
		return fail(errors.New("agentbox connector-run is AgentBox's own: it runs a connector's command for the daemon"))
	}
	var spec windowsSpec
	if err := json.Unmarshal(b, &spec); err != nil {
		return fail(err)
	}
	cmd, err := windowsCommand(spec.Path, spec.Args)
	if err != nil {
		return fail(err)
	}
	cmd.Env = currentEnv(os.Environ())
	said := &utf8Lines{to: stderr, decode: decodeConsole}
	cmd.Stdout, cmd.Stderr = out, said
	// Its stderr is read here, and what it leaves behind may hold it open.
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fail(err)
	}
	// Before it starts, so nothing it starts is outside.
	if err := ownTree(); err != nil {
		return fail(fmt.Errorf("%s can't be started so that all of it can be stopped: %w", spec.Path, err))
	}
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("Windows didn't start %s: %w", spec.Path, err))
	}
	input := newQueue()
	go func() {
		for {
			kind, b, err := readFrame(in)
			switch {
			case err != nil, kind == frameKill, kind == frameStdin && !input.put(b):
				// Told to, or the distro's side is gone, which only goes
				// without a word when it was killed.
				os.Exit(1)
			case kind == frameClose:
				input.close()
			}
		}
	}()
	go feed(input, stdin.Write, func() { _ = stdin.Close() })
	_ = cmd.Wait()
	said.flush()
	return cmd.ProcessState.ExitCode()
}

// freshEnv is have, an environment WSL's interop gave, brought up to date with
// fresh, which is the user's in Windows now. Interop's was read when WSL
// started: a program installed since, as Node is before its npx is run, isn't
// on its PATH. Whatever have has stays as it is, a connector's own variables
// among them, except for PATH, whose folders follow fresh's, unless the
// connector gives one.
func freshEnv(have, fresh []string) []string {
	get := func(env []string, name string) (int, string) {
		for i, kv := range env {
			if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, name) {
				return i, v
			}
		}
		return -1, ""
	}
	out := slices.Clone(have)
	for _, kv := range fresh {
		name, _, _ := strings.Cut(kv, "=")
		if i, _ := get(out, name); i < 0 && name != "" {
			out = append(out, kv)
		}
	}
	_, crossed := get(have, hostos.WSLEnv)
	if slices.ContainsFunc(strings.Split(crossed, ":"), func(n string) bool {
		n, _, _ = strings.Cut(n, "/")
		return strings.EqualFold(n, "PATH")
	}) {
		return out
	}
	i, inherited := get(have, "PATH")
	_, now := get(fresh, "PATH")
	if i < 0 || now == "" {
		return out
	}
	var dirs []string
	seen := map[string]bool{}
	for _, dir := range strings.Split(now+";"+inherited, ";") {
		key := strings.ToLower(strings.TrimRight(dir, `\`))
		if key != "" && !seen[key] {
			seen[key] = true
			dirs = append(dirs, dir)
		}
	}
	name, _, _ := strings.Cut(have[i], "=")
	out[i] = name + "=" + strings.Join(dirs, ";")
	return out
}

// utf8Lines passes lines on in UTF-8. Windows' own programs write in the
// console's code page (cmd.exe's errors in Portuguese, say) and Node's in
// UTF-8, to the same stderr: a line that isn't UTF-8 is taken for the former.
type utf8Lines struct {
	to     io.Writer
	decode func([]byte) []byte
	mu     sync.Mutex
	rest   []byte
}

func (u *utf8Lines) Write(b []byte) (int, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.rest = append(u.rest, b...)
	end := bytes.LastIndexAny(u.rest, "\r\n") + 1
	if end == 0 && len(u.rest) > 64<<10 {
		end = len(u.rest)
	}
	if end == 0 {
		return len(b), nil
	}
	err := u.pass(u.rest[:end])
	u.rest = append([]byte(nil), u.rest[end:]...)
	return len(b), err
}

func (u *utf8Lines) flush() {
	u.mu.Lock()
	defer u.mu.Unlock()
	_ = u.pass(u.rest)
	u.rest = nil
}

func (u *utf8Lines) pass(b []byte) error {
	var out []byte
	for line := range bytes.Lines(b) {
		if !utf8.Valid(line) {
			line = u.decode(line)
		}
		out = append(out, line...)
	}
	_, err := u.to.Write(out)
	return err
}
