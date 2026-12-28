package hostwsl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The steps between a Windows computer and AgentBox's distro, in the order
// Diagnose checks them: the first that fails is Setup.Step, and is what the
// app's first-run card shows. "" is nothing in the way: the distro is there,
// or is AgentBox's to make (`agentbox wsl init`).
const (
	// StepWindowsOld is a Windows older than 10 version 2004 (build 19041),
	// which has no WSL 2. Only a Windows update helps.
	StepWindowsOld = "windows-old"
	// StepWSLMissing is no WSL at all. `agentbox wsl fix` installs it.
	StepWSLMissing = "wsl-missing"
	// StepWSLOld is the WSL built into older Windows, which doesn't answer
	// --version and has no systemd, or a Store WSL older than 0.67.6.
	// `agentbox wsl fix` updates it.
	StepWSLOld = "wsl-old"
	// StepFeaturesOff is the Virtual Machine Platform optional feature off
	// (the Windows Subsystem for Linux one counts as WSL missing). `agentbox
	// wsl fix` turns both on, for the next boot.
	StepFeaturesOff = "features-off"
	// StepFirmwareOff is virtualization (Intel VT-x, AMD-V/SVM) off in the
	// computer's BIOS/UEFI settings: only the user can turn it on there.
	StepFirmwareOff = "firmware-off"
	// StepNestedOff is a Windows that is itself a virtual machine whose host
	// doesn't pass virtualization through to it: the host has to.
	StepNestedOff = "nested-off"
	// StepRestart is a fix that counts from Windows' next boot.
	StepRestart = "restart"
	// StepWSL2Unavailable is WSL 2 failing to start a distro in this boot with
	// nothing above to say why: the fix again, and the BIOS if that doesn't.
	StepWSL2Unavailable = "wsl2-unavailable"
)

// Setup.Distro's values. Unfinished is a distro whose setup started and never
// got to the end (setupMarks.Unfinished), or one on WSL 1, which init converts.
const (
	DistroMissing    = "missing"
	DistroUnfinished = "unfinished"
)

// minWSL is the oldest Store WSL with systemd, which AgentBox's distro boots.
var minWSL = []int{0, 67, 6}

// Setup is what stands between this computer and AgentBox's distro, for the
// app's first-run card: `agentbox wsl status --json`'s "setup".
type Setup struct {
	Step string `json:"step"` // the first step that fails (Step…), "" for none
	// Fixable is Step being `agentbox wsl fix`'s to fix, behind one
	// administrator prompt.
	Fixable bool `json:"fixable,omitempty"`
	// Restart is a restart of Windows being pending for what `agentbox wsl
	// fix` did, whatever Step is.
	Restart bool `json:"restart,omitempty"`
	// Resume is setup started before Windows restarted: the app carries on
	// with it when it opens, with nothing to click.
	Resume bool `json:"resume,omitempty"`
	// Distro is why the distro is AgentBox's to make: DistroMissing,
	// DistroUnfinished, or "" when that isn't known (wsl.exe failed) or it is
	// complete. Only the first two have the app start `agentbox wsl init` by
	// itself: one that's merely stopped, or a WSL that didn't answer, never.
	Distro string `json:"distro,omitempty"`
	// Manual is the user having asked for that not to start by itself
	// (`agentbox wsl auto-setup off`, install.ps1 -NoSetup).
	Manual bool `json:"manual,omitempty"`
	// The two optional features: "enabled", "disabled", "pending" (turned on
	// for the next boot), or "" when Windows didn't say.
	WSLFeature string `json:"wslFeature,omitempty"`
	VMPFeature string `json:"vmpFeature,omitempty"`
	// Firmware is virtualization in the BIOS/UEFI settings: "on", "off" or ""
	// when it can't be told (a hypervisor already running hides it).
	Firmware string `json:"firmware,omitempty"`
	// VM is the hypervisor this Windows runs under when it is a virtual
	// machine ("Hyper-V", "VMware", …), "" on a real computer.
	VM string `json:"vm,omitempty"`
	// CPU is the processor's maker, "intel" or "amd", for which setting to
	// look for in the BIOS/UEFI.
	CPU string `json:"cpu,omitempty"`
	// FirmwareSettings is Windows being able to restart into the BIOS/UEFI
	// settings (shutdown /r /fw): UEFI firmware, not a legacy BIOS.
	FirmwareSettings bool   `json:"firmwareSettings,omitempty"`
	Build            int    `json:"build,omitempty"`
	Message          string `json:"message,omitempty"` // Step, said in English with what to do
}

// windowsFacts is what Windows says about itself that Diagnose goes by, from
// one PowerShell (factsScript). A field Windows didn't answer is its zero
// value, or nil, and is taken as unknown, never as a problem.
type windowsFacts struct {
	Build int `json:"build"`
	// Win32_OptionalFeature's InstallState: 1 enabled, 2 disabled, 3 absent.
	WSLFeature int `json:"wslFeature"`
	VMPFeature int `json:"vmpFeature"`
	// Win32_Processor's VirtualizationFirmwareEnabled and
	// VMMonitorModeExtensions (VT-x/AMD-V there for Windows to use). Both read
	// false once a hypervisor runs, Hyper-V's or WSL 2's own.
	FirmwareVirtualization *bool `json:"firmwareVirtualization"`
	VMX                    *bool `json:"vmx"`
	// Win32_ComputerSystem's HypervisorPresent: a hypervisor runs, which on a
	// real computer means the firmware's virtualization is on. In a virtual
	// machine it is always true (the host's).
	HypervisorPresent bool   `json:"hypervisorPresent"`
	Manufacturer      string `json:"manufacturer"`
	Model             string `json:"model"`
	CPU               string `json:"cpu"`      // Win32_Processor's Manufacturer: GenuineIntel, AuthenticAMD
	BootTime          string `json:"bootTime"` // Win32_OperatingSystem's LastBootUpTime: which boot this is
	UEFI              bool   `json:"uefi"`
}

// factsScript asks Windows for windowsFacts, as one line of JSON, with no
// administrator: CIM's classes, which anyone can read.
const factsScript = `$ErrorActionPreference = 'SilentlyContinue'
$cpu = @(Get-CimInstance Win32_Processor)[0]
$cs = Get-CimInstance Win32_ComputerSystem
$os = Get-CimInstance Win32_OperatingSystem
function State($name) { $f = Get-CimInstance Win32_OptionalFeature -Filter "Name='$name'"; if ($f) { [int]$f.InstallState } else { 0 } }
$boot = ''; if ($os.LastBootUpTime) { $boot = $os.LastBootUpTime.ToUniversalTime().ToString('o') }
[pscustomobject]@{
  build = [int][Environment]::OSVersion.Version.Build
  wslFeature = State 'Microsoft-Windows-Subsystem-Linux'
  vmpFeature = State 'VirtualMachinePlatform'
  firmwareVirtualization = $cpu.VirtualizationFirmwareEnabled
  vmx = $cpu.VMMonitorModeExtensions
  hypervisorPresent = [bool]$cs.HypervisorPresent
  manufacturer = [string]$cs.Manufacturer
  model = [string]$cs.Model
  cpu = [string]$cpu.Manufacturer
  bootTime = $boot
} | ConvertTo-Json -Compress`

// gatherFacts asks Windows for windowsFacts. A variable for tests;
// AGENTBOX_WSL_FAKE_WINDOWS names a JSON file of them instead, for trying the
// app's card and the front end where there's no Windows to ask.
var gatherFacts = func(ctx context.Context) (windowsFacts, error) {
	var f windowsFacts
	if path := os.Getenv("AGENTBOX_WSL_FAKE_WINDOWS"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return f, err
		}
		err = json.Unmarshal(b, &f)
		return f, err
	}
	if !onWindows {
		return f, errors.New("not Windows")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, powershell(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", factsScript)
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return f, fmt.Errorf("asking Windows about virtualization: %w", err)
	}
	if err := json.Unmarshal(bytes.TrimPrefix(bytes.TrimSpace(out), []byte("\xef\xbb\xbf")), &f); err != nil {
		return f, fmt.Errorf("reading what Windows said about virtualization: %w", err)
	}
	f.UEFI = firmwareUEFI()
	return f, nil
}

// setupMarks is what setup remembers across a restart of Windows, in
// setup.json in the distro's folder: which boot a fix waits for a restart
// from, and which boot WSL 2 couldn't start a distro in.
type setupMarks struct {
	// RestartFrom is the boot a fix, or the user, asked to restart from.
	// Seen from another boot it is setup to resume.
	RestartFrom string `json:"restartFrom,omitempty"`
	// NoWSL2 is the boot WSL 2 failed to start even a probe distro in.
	NoWSL2 string `json:"noWSL2,omitempty"`
	// Unfinished is init having started on a distro and not got to the end,
	// from just before it makes it until its daemon answers. A distro set up
	// before there was this mark has none, and counts as complete.
	Unfinished bool `json:"unfinished,omitempty"`
	// Manual is Setup.Manual, until the user starts setup themselves.
	Manual bool `json:"manual,omitempty"`
}

// editMarks changes the marks there are, and fails when they can't be saved.
func (d *Distro) editMarks(change func(*setupMarks)) error {
	was := d.readMarks()
	m := was
	change(&m)
	if m == was {
		return nil
	}
	return d.writeMarks(m)
}

// noteMarks says marks weren't saved, where going on without them is better
// than stopping.
func (d *Distro) noteMarks(err error) {
	if err != nil {
		d.progress("note: %v", err)
	}
}

// sameBoot reports whether two of Windows' boot times are the same boot's.
// Windows works its boot time out from the clock, so setting the clock, which
// it does by itself soon after a first start, moves it a little: read as
// another boot, a pending restart would turn into the fix to do again.
func sameBoot(a, b string) bool {
	if a == b {
		return true
	}
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)
	return errA == nil && errB == nil && ta.Sub(tb).Abs() < time.Minute
}

func (d *Distro) marksPath() string { return filepath.Join(d.Dir, "setup.json") }

func (d *Distro) readMarks() setupMarks {
	var m setupMarks
	if b, err := os.ReadFile(d.marksPath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (d *Distro) writeMarks(m setupMarks) error {
	var err error
	if m == (setupMarks{}) {
		if err = os.Remove(d.marksPath()); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	} else if err = os.MkdirAll(d.Dir, 0o755); err == nil {
		b, _ := json.Marshal(m)
		err = os.WriteFile(d.marksPath(), b, 0o644)
	}
	if err != nil {
		return fmt.Errorf("couldn't save how far setup got: %w", err)
	}
	return nil
}

// markRestart remembers that setup goes on after Windows restarts.
func (d *Distro) markRestart(boot string) {
	if boot == "" {
		return
	}
	d.noteMarks(d.editMarks(func(m *setupMarks) { m.RestartFrom = boot }))
}

// markNoWSL2 remembers that WSL 2 couldn't start a distro in this boot.
func (d *Distro) markNoWSL2(ctx context.Context) {
	f, err := gatherFacts(ctx)
	if err != nil || f.BootTime == "" {
		return
	}
	d.noteMarks(d.editMarks(func(m *setupMarks) { m.NoWSL2 = f.BootTime }))
}

// Diagnose finds what stands between this computer and AgentBox's distro, in
// order: Windows too old, WSL missing or too old, its optional features off,
// virtualization off in the firmware, a virtual machine with no nested
// virtualization, a restart pending. It asks wsl.exe and Windows, and never
// fails: what it can't find out it leaves out.
func (d *Distro) Diagnose(ctx context.Context) Setup {
	facts, _ := gatherFacts(ctx)
	var version string
	var versionErr error
	if d.WSL == "" {
		versionErr = errNoWSL
	} else {
		version, versionErr = d.Version(ctx)
	}
	return diagnose(facts, d.WSL != "", version, versionErr, d.readMarks())
}

// diagnose is Diagnose on what was found: the facts Windows gave, whether
// there is a wsl.exe, what `wsl --version` said, and setup's marks.
func diagnose(f windowsFacts, haveWSL bool, version string, versionErr error, m setupMarks) Setup {
	s := Setup{
		Build:            f.Build,
		WSLFeature:       featureState(f.WSLFeature),
		VMPFeature:       featureState(f.VMPFeature),
		VM:               hypervisorOf(f.Manufacturer, f.Model),
		CPU:              cpuMaker(f.CPU),
		FirmwareSettings: f.UEFI,
		Manual:           m.Manual,
	}
	thisBoot := f.BootTime != ""
	s.Restart = thisBoot && sameBoot(m.RestartFrom, f.BootTime)
	s.Resume = thisBoot && m.RestartFrom != "" && !s.Restart
	noWSL2 := thisBoot && sameBoot(m.NoWSL2, f.BootTime)
	// A feature turned on for the next boot reads as off until then.
	for _, st := range []*string{&s.WSLFeature, &s.VMPFeature} {
		if *st == "disabled" && s.Restart {
			*st = "pending"
		}
	}

	// The firmware's virtualization: on when a hypervisor runs on a real
	// computer, or Windows says so; off when Windows says so and none runs.
	switch {
	case s.VM != "":
		// A guest always sees its host's hypervisor, so HypervisorPresent
		// says nothing; VMMonitorModeExtensions is what the host passed on.
		if isTrue(f.VMX) || isTrue(f.FirmwareVirtualization) {
			s.Firmware = "on"
		}
	case f.HypervisorPresent || isTrue(f.FirmwareVirtualization):
		s.Firmware = "on"
	case f.FirmwareVirtualization != nil && !*f.FirmwareVirtualization:
		s.Firmware = "off"
	}

	switch {
	case f.Build > 0 && f.Build < 19041:
		s.Step = StepWindowsOld
	case (!haveWSL || versionErr != nil) && !s.Restart:
		// The WSL built into Windows is there when its feature is on, and
		// fails --version; with neither, there's no WSL.
		if haveWSL && s.WSLFeature == "enabled" {
			s.Step = StepWSLOld
		} else {
			s.Step = StepWSLMissing
		}
	case versionErr == nil && olderWSL(version):
		s.Step = StepWSLOld
	case s.VMPFeature == "disabled":
		// The Windows Subsystem for Linux feature is the WSL built into
		// Windows: a Store WSL that answers doesn't need it, and one that
		// doesn't is a step above.
		s.Step = StepFeaturesOff
	case s.VM == "" && s.Firmware == "off":
		s.Step = StepFirmwareOff
	case s.VM != "" && s.Firmware != "on" && (s.VMPFeature != "enabled" || noWSL2):
		// With the Virtual Machine Platform running, Windows is the guest's
		// hypervisor itself and hides VT-x as a real computer's Hyper-V does:
		// only WSL failing tells then.
		s.Step = StepNestedOff
	case s.Restart:
		s.Step = StepRestart
	case noWSL2:
		s.Step = StepWSL2Unavailable
	}
	switch s.Step {
	case StepWSLMissing, StepWSLOld, StepFeaturesOff, StepWSL2Unavailable:
		s.Fixable = true
	}
	s.Message = s.message(version)
	return s
}

func isTrue(b *bool) bool { return b != nil && *b }

func featureState(installState int) string {
	switch installState {
	case 1:
		return "enabled"
	case 2, 3:
		return "disabled"
	}
	return ""
}

// olderWSL reports whether a Store WSL's version is older than minWSL.
func olderWSL(version string) bool {
	parts := strings.Split(version, ".")
	for i, want := range minWSL {
		got := 0
		if i < len(parts) {
			got, _ = strconv.Atoi(parts[i])
		}
		if got != want {
			return got < want
		}
	}
	return false
}

func cpuMaker(manufacturer string) string {
	switch m := strings.ToLower(manufacturer); {
	case strings.Contains(m, "intel"):
		return "intel"
	case strings.Contains(m, "amd"):
		return "amd"
	}
	return ""
}

var hypervisors = []struct {
	match *regexp.Regexp
	name  string
}{
	{regexp.MustCompile(`(?i)vmware`), "VMware"},
	{regexp.MustCompile(`(?i)virtualbox|innotek`), "VirtualBox"},
	{regexp.MustCompile(`(?i)parallels`), "Parallels"},
	{regexp.MustCompile(`(?i)qemu|kvm|standard pc \(|red hat|nutanix|proxmox`), "QEMU/KVM"},
	{regexp.MustCompile(`(?i)xen|hvm domu`), "Xen"},
	{regexp.MustCompile(`(?i)google compute engine`), "Google Cloud"},
	{regexp.MustCompile(`(?i)amazon ec2`), "Amazon EC2"},
	// Hyper-V's guests, Azure's included: Microsoft's "Virtual Machine".
	// A Surface is Microsoft's too, and isn't one.
	{regexp.MustCompile(`(?i)^microsoft corporation virtual machine$`), "Hyper-V"},
}

// hypervisorOf names the hypervisor a computer whose firmware says it is
// manufacturer and model is a virtual machine of, or "" for a real computer.
func hypervisorOf(manufacturer, model string) string {
	both := strings.TrimSpace(manufacturer) + " " + strings.TrimSpace(model)
	if strings.TrimSpace(both) == "" {
		return ""
	}
	if strings.Contains(strings.ToLower(manufacturer), "amazon") && strings.Contains(strings.ToLower(model), "metal") {
		return ""
	}
	for _, h := range hypervisors {
		if h.match.MatchString(both) {
			return h.name
		}
	}
	return ""
}

// message says the step in English, with what to do: the command line's, and
// Status' problem. The app says it itself, translated, from the fields.
func (s Setup) message(version string) string {
	const fix = "Run agentbox wsl fix (one administrator prompt), or the app's Setup does it."
	switch s.Step {
	case StepWindowsOld:
		return fmt.Sprintf("This is Windows build %d, and WSL 2 needs Windows 10 version 2004 (build 19041) or later, or Windows 11: update Windows (Settings > Windows Update), then open AgentBox again", s.Build)
	case StepWSLMissing:
		return "WSL isn't installed. " + fix
	case StepWSLOld:
		if version != "" {
			return fmt.Sprintf("WSL %s is too old: AgentBox needs 0.67.6 or later, for systemd. %s", version, fix)
		}
		return "This is the WSL built into older Windows, which has no systemd: AgentBox needs the current one. " + fix
	case StepFeaturesOff:
		return "Windows' Virtual Machine Platform is off, and WSL 2 needs it. " + fix + " Windows then has to restart"
	case StepFirmwareOff:
		return "Virtualization is off in this computer's BIOS/UEFI settings, and WSL 2 needs it: restart into them (agentbox wsl restart --firmware, or hold the setup key as the computer starts: F2, F10, F12, Del or Esc), turn on " +
			firmwareSetting(s.CPU) + ", save and restart. Task Manager > Performance > CPU then shows \"Virtualization: Enabled\""
	case StepNestedOff:
		host := "the host"
		if s.VM != "" {
			host = s.VM
		}
		return fmt.Sprintf("This Windows is a virtual machine (%s), and its host doesn't let it run virtual machines of its own, which WSL 2 does: turn on nested virtualization for it in %s, with the virtual machine off, then start it again", host, host) + nestedHowTo(s.VM)
	case StepRestart:
		return "Windows has to restart to finish turning WSL on: restart it (agentbox wsl restart), then open AgentBox, which carries on by itself"
	case StepWSL2Unavailable:
		return ErrNoVirtualization.Error()
	}
	return ""
}

func firmwareSetting(cpu string) string {
	switch cpu {
	case "intel":
		return "Intel Virtualization Technology (VT-x)"
	case "amd":
		return "SVM Mode (AMD-V)"
	}
	return "Intel Virtualization Technology (VT-x) or SVM Mode (AMD-V)"
}

func nestedHowTo(vm string) string {
	switch vm {
	case "Hyper-V":
		return ": in PowerShell on the host, as administrator, Set-VMProcessor -VMName <name> -ExposeVirtualizationExtensions $true"
	case "VMware":
		return ": the virtual machine's Settings > Processors > Virtualize Intel VT-x/EPT or AMD-V/RVI"
	case "VirtualBox":
		return ": the virtual machine's Settings > System > Processor > Enable Nested VT-x/AMD-V"
	case "Parallels":
		return ": the virtual machine's Configuration > Hardware > CPU & Memory > Enable nested virtualization"
	case "QEMU/KVM":
		return ": the host's kvm_intel or kvm_amd module with nested=1, and the guest's CPU as host-passthrough"
	}
	return ""
}

// SetupError is a step that stops `agentbox wsl init` before it downloads
// anything: what Diagnose found, said.
type SetupError struct{ Setup Setup }

func (e *SetupError) Error() string { return e.Setup.Message }

// blocks reports whether init can't go on past step: everything but nothing,
// and WSL 2 failing earlier in this boot, which init tries again.
func blocks(step string) bool { return step != "" && step != StepWSL2Unavailable }
