package hostos

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"agentbox/internal/testguard"
)

// WindowsHomeEnv is the Windows user's home (C:\Users\ana) at its path in
// WSL (/mnt/c/Users/ana), which the Windows front end gives the daemon it
// starts (package hostwsl). It isn't HomeEnv: Windows's home isn't shared at
// the same path, and the Linux side mostly has no business there.
const WindowsHomeEnv = "AGENTBOX_WINDOWS_HOME"

// WindowsFrontEnv is the front end itself, agentbox.exe, at its path in WSL:
// it gives it to the daemon it starts, which runs Windows programs with it
// (package hostcmd).
const WindowsFrontEnv = "AGENTBOX_WINDOWS_FRONT"

// WSLEnv names the variables WSL passes on from Linux to a Windows program
// started there, and from Windows to a distro. It passes no others.
const WSLEnv = "WSLENV"

var (
	// C:\x and C:/x; \\?\C:\x and \??\C:\x are how a junction's or a long
	// path's target can read.
	drivePath = regexp.MustCompile(`^(?:[\\/]{2}\?[\\/]|\\\?\?\\)?([A-Za-z]):(?:[\\/](.*))?$`)
	// \\wsl.localhost\<distro>\... and the older \\wsl$\<distro>\...
	wslPath = regexp.MustCompile(`(?i)^[\\/]{2}(?:wsl\.localhost|wsl\$)[\\/]([^\\/]+)(?:[\\/](.*))?$`)
)

// IsWindowsPath reports whether p is, whole, a path on a Windows drive or in a
// WSL distro, as Windows writes them.
func IsWindowsPath(p string) bool {
	return drivePath.MatchString(p) || wslPath.MatchString(p)
}

// LinuxPath is where a Windows path is in WSL: C:\Users\ana is
// /mnt/c/Users/ana, and \\wsl.localhost\AgentBox\home\ana is /home/ana. A Linux
// path is itself. ok is false for a path WSL can't see: another distro's
// files (distro "" takes any), or a network share.
func LinuxPath(p, distro string) (string, bool) {
	if strings.HasPrefix(p, "/") {
		return p, true
	}
	if m := drivePath.FindStringSubmatch(p); m != nil {
		rest := strings.TrimRight(strings.ReplaceAll(m[2], `\`, "/"), "/")
		out := "/mnt/" + strings.ToLower(m[1])
		if rest != "" {
			out += "/" + rest
		}
		return out, true
	}
	if m := wslPath.FindStringSubmatch(p); m != nil {
		if distro != "" && !strings.EqualFold(m[1], distro) {
			return "", false
		}
		return "/" + strings.TrimRight(strings.ReplaceAll(m[2], `\`, "/"), "/"), true
	}
	return "", false
}

// windowsUsers is where Windows keeps its users' homes, in WSL. A variable
// for tests.
var windowsUsers = "/mnt/c/Users"

// WindowsHome is the Windows user's home at its path in WSL: what the front
// end said (WindowsHomeEnv), else, for a daemon started some other way,
// /mnt/c/Users/<the Linux user> when there is one, since AgentBox's distro
// names its user after the Windows one. "" outside WSL.
func WindowsHome() string {
	if !WSL() {
		return ""
	}
	if h := os.Getenv(WindowsHomeEnv); h != "" {
		return h
	}
	name := os.Getenv("USER")
	if u, err := user.Current(); name == "" && err == nil {
		name = u.Username
	}
	if name == "" {
		return ""
	}
	home := filepath.Join(windowsUsers, name)
	if st, err := os.Stat(home); err == nil && st.IsDir() {
		return home
	}
	return ""
}

// WindowsFront is agentbox.exe at its path in WSL: the one that started this
// daemon (WindowsFrontEnv), else the copy the app keeps. "" when there is
// neither.
func WindowsFront() string {
	try := []string{os.Getenv(WindowsFrontEnv)}
	if home := WindowsHome(); home != "" {
		try = append(try, filepath.Join(home, "AppData", "Local", "AgentBox", "bin", "agentbox.exe"))
	}
	for _, p := range try {
		if st, err := os.Stat(p); p != "" && err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

var driveMount = regexp.MustCompile(`^/mnt/([a-z])(?:/(.*))?$`)

// DrivePath is what Windows calls a file on one of its drives: C:\x for
// /mnt/c/x. ok is false for a file that is on none.
func DrivePath(p string) (string, bool) {
	m := driveMount.FindStringSubmatch(p)
	if m == nil {
		return "", false
	}
	return strings.ToUpper(m[1]) + `:\` + strings.ReplaceAll(m[2], "/", `\`), true
}

// binfmt is where the kernel says which programs that aren't Linux's it can
// start, and through what. A variable for tests.
var binfmt = testguard.Path("/proc/sys/fs/binfmt_misc")

// ErrInterop is WSL not starting Windows programs.
var ErrInterop = errors.New("AgentBox's Linux distro can't start Windows programs: WSL's interop is off. Take enabled=false out from under [interop] in its /etc/wsl.conf (agentbox wsl shell opens it), then run wsl --shutdown in PowerShell and open AgentBox again")

// Interop is ErrInterop when the kernel says that WSL doesn't start Windows
// programs. Where it can't be asked, starting one tells.
func Interop() error {
	if _, err := os.Stat(filepath.Join(binfmt, "status")); err != nil {
		return nil // not mounted
	}
	found, _ := filepath.Glob(filepath.Join(binfmt, "WSLInterop*"))
	for _, f := range found {
		if b, err := os.ReadFile(f); err == nil && strings.HasPrefix(string(b), "enabled") {
			return nil
		}
	}
	return ErrInterop
}

// CrossWSL is env with the variables names passed on to the Windows programs
// started with it, in WSL, and by those to a distro. Elsewhere it is env.
func CrossWSL(env []string, names ...string) []string {
	if !WSL() {
		return env
	}
	return AddWSLEnv(env, names...)
}

// AddWSLEnv is CrossWSL wherever this runs: on Windows, for what starts wsl.exe.
func AddWSLEnv(env []string, names ...string) []string {
	var all []string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, WSLEnv+"="); ok {
			all = strings.FieldsFunc(v, func(r rune) bool { return r == ':' }) // the last one counts
		}
	}
	for _, name := range names {
		if !slices.Contains(all, name) {
			all = append(all, name)
		}
	}
	return append(slices.Clone(env), WSLEnv+"="+strings.Join(all, ":"))
}
