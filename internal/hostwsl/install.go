package hostwsl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// InstallWSLArgs is what installs WSL itself: the Store's WSL, and the
// Virtual Machine Platform feature WSL 2 needs, with no distro of the user's
// (AgentBox imports its own).
var InstallWSLArgs = []string{"--install", "--no-distribution"}

// ErrRestartWindows is a fix that went through, and counts after Windows
// restarts: the Virtual Machine Platform is only on from the next boot. Its
// exit code is restartExit, for the apps.
var ErrRestartWindows = errors.New("WSL is installed, and Windows has to restart to finish: restart it, then open AgentBox again, which carries on by itself")

// restartExit is what `agentbox wsl fix` exits with when Windows has to
// restart before WSL can be used, and manualExit when what's left is the
// user's to do outside Windows (the BIOS/UEFI, a VM's host): the apps tell
// them from a failure by them.
const (
	restartExit = 3
	manualExit  = 4
)

// errRefused is the administrator prompt answered no, or closed.
var errRefused = errors.New("setting up WSL needs an administrator: answer yes to Windows' prompt (or, in PowerShell as administrator: wsl --install --no-distribution)")

// elevated runs a program as administrator, behind Windows' prompt, waits
// for it and returns how it exited. A variable for tests.
//
// It is PowerShell's Start-Process -Verb RunAs, since only ShellExecute can
// ask for elevation and Go has no wait for what it starts. The program gets
// a console window of its own, which is where wsl.exe shows its progress: an
// elevated program's output can't be read from one that isn't.
var elevated = func(ctx context.Context, exe string, args ...string) (int, error) {
	cmd := exec.CommandContext(ctx, powershell(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", elevateScript(exe, args))
	hideWindow(cmd)
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

// elevateScript is elevated's PowerShell. Start-Process joins -ArgumentList
// with spaces and quotes nothing, so each argument is quoted for Windows'
// command line first, and then for PowerShell.
func elevateScript(exe string, args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = psQuote(cmdQuote(a))
	}
	list := ""
	if len(quoted) > 0 {
		list = " -ArgumentList " + strings.Join(quoted, ",")
	}
	return fmt.Sprintf("$ErrorActionPreference = 'Stop'; try { $p = Start-Process -FilePath %s%s -Verb RunAs -Wait -PassThru } catch { exit 1223 }; exit $p.ExitCode",
		psQuote(exe), list)
}

// cmdQuote quotes s for a Windows command line as programs built with
// Microsoft's C runtime split it: in double quotes when it has a space, a tab
// or a quote, backslashes before a quote doubled.
func cmdQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for _, c := range s {
		switch c {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, 2*slashes+1))
			slashes = 0
		default:
			b.WriteString(strings.Repeat(`\`, slashes))
			slashes = 0
		}
		if c != '\\' {
			b.WriteRune(c)
		}
	}
	b.WriteString(strings.Repeat(`\`, 2*slashes))
	b.WriteByte('"')
	return b.String()
}

// cancelled is ERROR_CANCELLED, what ShellExecute fails with when the
// administrator prompt is refused; elevated's script exits with it.
const cancelled = 1223

// psQuote quotes s for PowerShell: in single quotes, where only a single
// quote means anything.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// powershell is Windows PowerShell, which every Windows has, by its full
// path when Windows says where it is.
func powershell() string { return system32("WindowsPowerShell", "v1.0", "powershell.exe") }

// system32 is a program in System32, by its full path when Windows says
// where that is, or else by its name alone.
func system32(path ...string) string {
	if root := os.Getenv("SystemRoot"); root != "" {
		p := filepath.Join(append([]string{root, "System32"}, path...)...)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return path[len(path)-1]
}

// fixStep is one of what `agentbox wsl fix` runs as administrator.
type fixStep struct {
	Name string // the command, said
	Exe  string
	Args []string
}

// fixSteps is everything `agentbox wsl fix` does, all of it safe to do again:
// WSL itself (the Store's, which also turns the Virtual Machine Platform on),
// both optional features WSL 2 needs, in case it didn't, WSL brought up to
// date (from the WSL built into older Windows too), and WSL 2 as the default.
func (d *Distro) fixSteps() []fixStep {
	wsl := d.WSL
	if wsl == "" {
		// Not there until the first feature is on: the script looks again
		// when it gets to it.
		wsl = "wsl.exe"
		if root := os.Getenv("SystemRoot"); root != "" {
			wsl = filepath.Join(root, "System32", "wsl.exe")
		}
	}
	dism := system32("dism.exe")
	feature := func(name string) fixStep {
		return fixStep{"dism /online /enable-feature /featurename:" + name + " /all /norestart", dism,
			[]string{"/online", "/enable-feature", "/featurename:" + name, "/all", "/norestart"}}
	}
	return []fixStep{
		{"wsl --install --no-distribution", wsl, InstallWSLArgs},
		feature("Microsoft-Windows-Subsystem-Linux"),
		feature("VirtualMachinePlatform"),
		{"wsl --update", wsl, []string{"--update"}},
		{"wsl --set-default-version 2", wsl, []string{"--set-default-version", "2"}},
	}
}

// fixScript is the PowerShell that runs steps, one after the other whatever
// each ends with, and writes their exit statuses to the file given as
// -Result as it goes, since an elevated program's output can't be read.
func fixScript(steps []fixStep) string {
	var b strings.Builder
	b.WriteString(`param([string]$Result)
$codes = @()
$failed = $false
function Run($name, $exe, [string[]]$argv) {
  Write-Host ''
  Write-Host "==> $name"
  $c = -1
  if (Get-Command -Name $exe -ErrorAction SilentlyContinue) {
    try { & $exe @argv; if ($null -ne $LASTEXITCODE) { $c = $LASTEXITCODE } } catch { Write-Host $_ }
  } else {
    Write-Host "$exe isn't there"
  }
  # 3010 and 1641: done, from the next boot.
  if ($c -ne 0 -and $c -ne 3010 -and $c -ne 1641) { $script:failed = $true }
  $script:codes += $c
  Set-Content -LiteralPath $Result -Value ($script:codes -join ' ') -Encoding ASCII
}
Write-Host 'AgentBox is setting up WSL. This window closes by itself when it is done.'
`)
	for _, s := range steps {
		args := make([]string, len(s.Args))
		for i, a := range s.Args {
			args[i] = psQuote(a)
		}
		fmt.Fprintf(&b, "Run %s %s @(%s)\n", psQuote(s.Name), psQuote(s.Exe), strings.Join(args, ","))
	}
	b.WriteString("if ($failed) { Start-Sleep -Seconds 8 }\n")
	return b.String()
}

// runElevated runs steps as administrator, behind one prompt from Windows,
// and returns each one's exit status, as many as ran. A variable for tests.
var runElevated = func(ctx context.Context, steps []fixStep) ([]int, error) {
	dir, err := os.MkdirTemp("", "agentbox-wsl-fix-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	script, result := filepath.Join(dir, "fix.ps1"), filepath.Join(dir, "result.txt")
	if err := os.WriteFile(script, []byte(fixScript(steps)), 0o644); err != nil {
		return nil, err
	}
	code, err := elevated(ctx, powershell(), "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script, "-Result", result)
	if err != nil {
		return nil, fmt.Errorf("couldn't ask Windows for an administrator: %w", err)
	}
	if code == cancelled {
		return nil, errRefused
	}
	b, _ := os.ReadFile(result)
	return parseCodes(string(b)), nil
}

func parseCodes(s string) []int {
	var codes []int
	for _, f := range strings.Fields(strings.TrimPrefix(s, "\ufeff")) {
		c, err := strconv.Atoi(f)
		if err != nil {
			c = -1
		}
		codes = append(codes, c)
	}
	return codes
}

// Fix does everything that stands between this computer and WSL 2 that
// Windows can do, behind one administrator prompt: WSL installed or brought
// up to date, the Windows Subsystem for Linux and Virtual Machine Platform
// features on, WSL 2 the default (fixSteps). It says whether WSL 2 can be
// used at once: ErrRestartWindows when it can't until Windows restarts, and
// a *SetupError when what's left is the user's (virtualization off in the
// BIOS/UEFI, a VM's host). It is what the apps' Setup runs, and is safe to
// run again.
func (d *Distro) Fix(ctx context.Context) error {
	if before := d.Diagnose(ctx); before.Step == StepWindowsOld {
		return &SetupError{before}
	}
	d.progress("Setting up WSL: Windows asks for an administrator once, then shows the progress in a window of its own")
	steps := d.fixSteps()
	codes, err := runElevated(ctx, steps)
	if err != nil {
		return err
	}
	restart := false
	var failed []string
	for i, c := range codes {
		switch c {
		case 0:
		case 3010, 1641:
			restart = true
		default:
			failed = append(failed, fmt.Sprintf("%s (exit status %d)", steps[i].Name, c))
		}
		d.progress("%s: exit status %d", steps[i].Name, c)
	}
	if len(codes) < len(steps) {
		failed = append(failed, fmt.Sprintf("the administrator's window closed before %s", steps[len(codes)].Name))
	}
	if d.WSL == "" {
		if wsl, err := FindWSL(); err == nil {
			d.WSL = wsl
		}
	}
	// The elevated one may have been another user's default.
	if d.WSL != "" {
		_, _ = d.run(ctx, nil, "--set-default-version", "2")
	}
	// Running it is asking for setup, whatever was said before.
	d.noteMarks(d.editMarks(func(m *setupMarks) { m.Manual = false }))
	works, proven := d.works(ctx)
	switch {
	case proven:
		// An earlier try's marks would still ask for a restart, or say WSL 2
		// can't start.
		d.noteMarks(d.editMarks(func(m *setupMarks) { m.RestartFrom, m.NoWSL2 = "", "" }))
		return nil
	case works:
		// Nothing says it doesn't, which doesn't undo a restart asked for.
		if d.Diagnose(ctx).Step == StepRestart {
			return ErrRestartWindows
		}
		return nil
	}
	// Whatever restarts Windows from here, setup carries on after it.
	d.markRestart(d.bootTime(ctx))
	after := d.Diagnose(ctx)
	switch {
	case after.Step == StepFirmwareOff || after.Step == StepNestedOff:
		return &SetupError{after}
	case len(failed) > 0 && !restart:
		return fmt.Errorf("setting up WSL failed: %s. Run it in PowerShell as administrator to see why", strings.Join(failed, "; "))
	}
	return ErrRestartWindows
}

// works reports whether WSL answers and nothing says it can't start a WSL 2
// distro now, and whether that is proven: a probe distro was made.
func (d *Distro) works(ctx context.Context) (works, proven bool) {
	if d.WSL == "" {
		return false, false
	}
	if _, err := d.Version(ctx); err != nil {
		return false, false
	}
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		return true, false
	}
	proven, err := d.probeWSL2(ctx)
	return err == nil, proven
}

func (d *Distro) bootTime(ctx context.Context) string {
	f, _ := gatherFacts(ctx)
	return f.BootTime
}

// shutdown restarts Windows, into its firmware's settings when firmware is
// set (which takes an administrator). A variable for tests.
var shutdown = func(ctx context.Context, firmware bool) error {
	exe := system32("shutdown.exe")
	if !firmware {
		// /t 0: with a longer timeout Windows forces programs closed (/f),
		// with none it asks them, and the user can save their work.
		cmd := exec.CommandContext(ctx, exe, "/r", "/t", "0")
		hideWindow(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("shutdown /r: %v %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	code, err := elevated(ctx, exe, "/r", "/fw", "/t", "0")
	switch {
	case err != nil:
		return fmt.Errorf("couldn't ask Windows for an administrator: %w", err)
	case code == cancelled:
		return errors.New("restarting into the BIOS/UEFI settings needs an administrator: answer yes to Windows' prompt, or restart and hold the setup key (F2, F10, F12, Del or Esc) as the computer starts")
	case code != 0:
		return fmt.Errorf("shutdown /r /fw failed (exit status %d): this computer's firmware may not let Windows open its settings. Restart and hold the setup key (F2, F10, F12, Del or Esc) as the computer starts", code)
	}
	return nil
}

// Restart restarts Windows to finish setting up, into the BIOS/UEFI settings
// when firmware is set, remembering that setup goes on afterwards; open is
// an app for Windows to open once the user signs in again, "" for none.
func (d *Distro) Restart(ctx context.Context, firmware bool, open string) error {
	f, _ := gatherFacts(ctx)
	if firmware && !f.UEFI {
		return errors.New("this computer starts from a legacy BIOS, which Windows can't restart into: restart and hold the setup key (F2, F10, F12, Del or Esc) as the computer starts")
	}
	d.markRestart(f.BootTime)
	if open != "" {
		if err := openAfterLogin(open); err != nil {
			d.progress("note: AgentBox won't open by itself after the restart: %v", err)
		}
	}
	return shutdown(ctx, firmware)
}
