package hostwsl

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func yes() *bool { b := true; return &b }
func no() *bool  { b := false; return &b }

// realPC is a real computer with everything WSL 2 needs: Hyper-V's own
// hypervisor runs, so Windows reads the firmware's virtualization as off.
func realPC() windowsFacts {
	return windowsFacts{Build: 26100, WSLFeature: 1, VMPFeature: 1, FirmwareVirtualization: no(), VMX: no(),
		HypervisorPresent: true, Manufacturer: "Dell Inc.", Model: "XPS 15 9530", CPU: "GenuineIntel", BootTime: "boot-1", UEFI: true}
}

func TestDiagnose(t *testing.T) {
	notInstalled := errors.New("not installed")
	for _, tc := range []struct {
		name     string
		facts    func(*windowsFacts)
		haveWSL  bool
		version  string
		err      error
		marks    setupMarks
		step     string
		fixable  bool
		firmware string
		check    func(t *testing.T, s Setup)
	}{
		{name: "ready", haveWSL: true, version: "2.4.13.0", step: "", firmware: "on"},
		{name: "old Windows", facts: func(f *windowsFacts) { f.Build = 18363 }, haveWSL: false, err: notInstalled, step: StepWindowsOld},
		{name: "no wsl.exe", haveWSL: false, err: notInstalled, facts: func(f *windowsFacts) { f.WSLFeature = 2 }, step: StepWSLMissing, fixable: true},
		{name: "the stub before WSL", haveWSL: true, err: notInstalled, facts: func(f *windowsFacts) { f.WSLFeature = 2 }, step: StepWSLMissing, fixable: true},
		{name: "inbox WSL", haveWSL: true, err: notInstalled, step: StepWSLOld, fixable: true},
		{name: "Store WSL without systemd", haveWSL: true, version: "0.66.2", step: StepWSLOld, fixable: true,
			check: func(t *testing.T, s Setup) {
				if !strings.Contains(s.Message, "0.66.2") {
					t.Error(s.Message)
				}
			}},
		{name: "VMP off", haveWSL: true, version: "2.4.13.0", facts: func(f *windowsFacts) { f.VMPFeature, f.HypervisorPresent, f.FirmwareVirtualization = 2, false, yes() },
			step: StepFeaturesOff, fixable: true, firmware: "on",
			check: func(t *testing.T, s Setup) {
				if s.VMPFeature != "disabled" || !strings.Contains(s.Message, "Virtual Machine Platform") || strings.Contains(s.Message, "Subsystem") {
					t.Errorf("%+v", s)
				}
			}},
		// The case that started this: WSL installed, Ubuntu too, a restart,
		// and still nothing, because the BIOS has virtualization off.
		{name: "firmware off", haveWSL: true, version: "2.4.13.0",
			facts: func(f *windowsFacts) { f.HypervisorPresent, f.CPU = false, "AuthenticAMD" },
			step:  StepFirmwareOff, firmware: "off",
			check: func(t *testing.T, s Setup) {
				if s.CPU != "amd" || !s.FirmwareSettings || !strings.Contains(s.Message, "SVM Mode (AMD-V)") {
					t.Errorf("%+v", s)
				}
			}},
		{name: "firmware off, features off too", haveWSL: true, version: "2.4.13.0",
			facts: func(f *windowsFacts) { f.HypervisorPresent, f.VMPFeature = false, 2 }, step: StepFeaturesOff, fixable: true, firmware: "off"},
		{name: "firmware unknown is no problem", haveWSL: true, version: "2.4.13.0",
			facts: func(f *windowsFacts) { f.HypervisorPresent, f.FirmwareVirtualization = false, nil }, step: ""},
		{name: "VM without nested virtualization", haveWSL: true, version: "2.4.13.0",
			facts: func(f *windowsFacts) {
				f.Manufacturer, f.Model, f.VMPFeature = "Microsoft Corporation", "Virtual Machine", 2
			},
			// The features come first: the fix turns them on, and the host's
			// part is still to do.
			step: StepFeaturesOff, fixable: true},
		{name: "VM, platform on, no nested", haveWSL: true, version: "2.4.13.0",
			facts: func(f *windowsFacts) { f.Manufacturer, f.Model = "VMware, Inc.", "VMware20,1" },
			marks: setupMarks{NoWSL2: "boot-1"}, step: StepNestedOff,
			check: func(t *testing.T, s Setup) {
				if s.VM != "VMware" || !strings.Contains(s.Message, "Virtualize Intel VT-x/EPT") {
					t.Errorf("%+v", s)
				}
			}},
		{name: "VM with nested, platform not on yet", haveWSL: true, version: "2.4.13.0",
			facts: func(f *windowsFacts) { f.Manufacturer, f.Model, f.VMX = "innotek GmbH", "VirtualBox", yes() },
			step:  "", firmware: "on"},
		{name: "VM, platform on, WSL not tried yet", haveWSL: true, version: "2.4.13.0",
			facts: func(f *windowsFacts) { f.Manufacturer, f.Model = "QEMU", "Standard PC (Q35 + ICH9, 2009)" }, step: ""},
		{name: "restart pending", haveWSL: true, err: notInstalled, facts: func(f *windowsFacts) { f.VMPFeature = 2 },
			marks: setupMarks{RestartFrom: "boot-1"}, step: StepRestart,
			check: func(t *testing.T, s Setup) {
				if !s.Restart || s.Resume || s.VMPFeature != "pending" {
					t.Errorf("%+v", s)
				}
			}},
		{name: "restart pending, firmware off first", haveWSL: true, version: "2.4.13.0",
			facts: func(f *windowsFacts) { f.HypervisorPresent = false },
			marks: setupMarks{RestartFrom: "boot-1"}, step: StepFirmwareOff, firmware: "off"},
		{name: "restarted", haveWSL: true, version: "2.4.13.0", marks: setupMarks{RestartFrom: "boot-0"}, step: "", firmware: "on",
			check: func(t *testing.T, s Setup) {
				if !s.Resume || s.Restart {
					t.Errorf("%+v", s)
				}
			}},
		{name: "WSL 2 failed this boot", haveWSL: true, version: "2.4.13.0", marks: setupMarks{NoWSL2: "boot-1"}, step: StepWSL2Unavailable, fixable: true, firmware: "on"},
		{name: "WSL 2 failed a boot ago", haveWSL: true, version: "2.4.13.0", marks: setupMarks{NoWSL2: "boot-0"}, step: "", firmware: "on"},
		{name: "Windows didn't answer", facts: func(f *windowsFacts) { *f = windowsFacts{} }, haveWSL: true, version: "2.4.13.0", step: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := realPC()
			if tc.facts != nil {
				tc.facts(&f)
			}
			s := diagnose(f, tc.haveWSL, tc.version, tc.err, tc.marks)
			if s.Step != tc.step || s.Fixable != tc.fixable {
				t.Errorf("step %q fixable %v, want %q %v: %+v", s.Step, s.Fixable, tc.step, tc.fixable, s)
			}
			if tc.firmware != "" && s.Firmware != tc.firmware {
				t.Errorf("firmware %q, want %q", s.Firmware, tc.firmware)
			}
			if (s.Step == "") != (s.Message == "") {
				t.Errorf("message %q for step %q", s.Message, s.Step)
			}
			if tc.check != nil {
				tc.check(t, s)
			}
		})
	}
}

func TestHypervisorOf(t *testing.T) {
	for _, tc := range []struct{ manufacturer, model, want string }{
		{"Microsoft Corporation", "Virtual Machine", "Hyper-V"},
		{"Microsoft Corporation", "Surface Laptop 5", ""},
		{"VMware, Inc.", "VMware7,1", "VMware"},
		{"innotek GmbH", "VirtualBox", "VirtualBox"},
		{"Parallels International GmbH.", "Parallels ARM Virtual Machine", "Parallels"},
		{"QEMU", "Standard PC (Q35 + ICH9, 2009)", "QEMU/KVM"},
		{"Xen", "HVM domU", "Xen"},
		{"Google", "Google Compute Engine", "Google Cloud"},
		{"Amazon EC2", "t3.large", "Amazon EC2"},
		{"Amazon EC2", "m5.metal", ""},
		{"LENOVO", "21CB0067US", ""},
		{"", "", ""},
	} {
		if got := hypervisorOf(tc.manufacturer, tc.model); got != tc.want {
			t.Errorf("hypervisorOf(%q, %q) = %q, want %q", tc.manufacturer, tc.model, got, tc.want)
		}
	}
}

func TestOlderWSL(t *testing.T) {
	for v, want := range map[string]bool{"2.4.13.0": false, "0.67.6": false, "0.67.5": true, "0.66.2.0": true, "1.0.0": false, "0.70": false} {
		if got := olderWSL(v); got != want {
			t.Errorf("olderWSL(%q) = %v", v, got)
		}
	}
}

// fakeWindows stands in for what Windows says about itself, for the test.
func fakeWindows(t *testing.T, f windowsFacts) *windowsFacts {
	t.Helper()
	was := gatherFacts
	gatherFacts = func(context.Context) (windowsFacts, error) { return f, nil }
	t.Cleanup(func() { gatherFacts = was })
	return &f
}

// elevation is what a fake administrator ran: each time it was asked, the
// steps' names.
type elevation struct{ asked [][]string }

// fakeElevate runs `agentbox wsl fix`'s steps as the administrator would:
// wsl.exe's on fakewsl, with the distro's environment, and dism's by turning
// the fake Windows' feature on for the next boot (exit status 3010). refuse
// is the prompt answered no.
func fakeElevate(t *testing.T, d *Distro, refuse bool) *elevation {
	t.Helper()
	e := &elevation{}
	was := runElevated
	runElevated = func(ctx context.Context, steps []fixStep) ([]int, error) {
		var names []string
		for _, s := range steps {
			names = append(names, s.Name)
		}
		e.asked = append(e.asked, names)
		if refuse {
			return nil, errRefused
		}
		var codes []int
		for _, s := range steps {
			if strings.HasPrefix(s.Name, "dism") {
				codes = append(codes, 3010)
				continue
			}
			if err := d.command(ctx, s.Args...).Run(); err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					return codes, err
				}
				codes = append(codes, exit.ExitCode())
				continue
			}
			codes = append(codes, 0)
		}
		return codes, nil
	}
	t.Cleanup(func() { runElevated = was })
	return e
}

var wantSteps = []string{
	"wsl --install --no-distribution",
	"dism /online /enable-feature /featurename:Microsoft-Windows-Subsystem-Linux /all /norestart",
	"dism /online /enable-feature /featurename:VirtualMachinePlatform /all /norestart",
	"wsl --update",
	"wsl --set-default-version 2",
}

// TestFixNoRestart: WSL missing, everything fixed behind one prompt, and WSL
// 2 works at once: no restart, and the distro is next.
func TestFixNoRestart(t *testing.T) {
	d := fakeDistro(t)
	d.Env = append(d.Env, "FAKEWSL_NOT_INSTALLED=1")
	f := realPC()
	f.WSLFeature = 2
	fakeWindows(t, f)
	ctx := context.Background()
	if s := d.Diagnose(ctx); s.Step != StepWSLMissing || !s.Fixable {
		t.Fatalf("before: %+v", s)
	}
	e := fakeElevate(t, d, false)
	if err := d.Fix(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.asked) != 1 || strings.Join(e.asked[0], "\n") != strings.Join(wantSteps, "\n") {
		t.Fatalf("asked an administrator %d times for %q", len(e.asked), e.asked)
	}
	if st := d.Status(ctx); st.WSL == "" || st.Problem != ErrNotCreated.Error() || st.Setup == nil || st.Setup.Step != "" {
		t.Fatalf("after: %+v %+v", st, st.Setup)
	}
	if left, _ := d.State(ctx); left.Exists {
		t.Fatalf("the probe distro was left behind: %+v", left)
	}
	if _, err := os.Stat(d.marksPath()); err == nil {
		t.Error("a fix with no restart left setup to resume")
	}
}

// TestFixThenRestart: the Virtual Machine Platform turned on for the next
// boot. The card asks for a restart; after it, setup resumes by itself.
func TestFixThenRestart(t *testing.T) {
	d := fakeDistro(t)
	d.Env = append(d.Env, "FAKEWSL_NO_VMP=1")
	f := realPC()
	f.VMPFeature = 2
	windows := fakeWindows(t, f)
	ctx := context.Background()
	fakeElevate(t, d, false)
	if err := d.Fix(ctx); !errors.Is(err, ErrRestartWindows) {
		t.Fatalf("Fix = %v", err)
	}
	st := d.Status(ctx)
	if st.Setup == nil || st.Setup.Step != StepRestart || !st.Setup.Restart || st.Setup.VMPFeature != "pending" || !strings.Contains(st.Problem, "restart") {
		t.Fatalf("before the restart: %+v %+v", st, st.Setup)
	}
	// Init waits for it too, rather than download Ubuntu for nothing.
	var setupErr *SetupError
	if err := d.Init(ctx); !errors.As(err, &setupErr) || setupErr.Setup.Step != StepRestart {
		t.Fatalf("Init before the restart = %v", err)
	}

	var restarted []bool
	wasShutdown := shutdown
	shutdown = func(_ context.Context, firmware bool) error { restarted = append(restarted, firmware); return nil }
	t.Cleanup(func() { shutdown = wasShutdown })
	if err := d.Restart(ctx, false, ""); err != nil || len(restarted) != 1 || restarted[0] {
		t.Fatalf("Restart = %v, %v", err, restarted)
	}

	// The next boot: the platform is on.
	windows.BootTime, windows.VMPFeature = "boot-2", 1
	d.Env = d.Env[:len(d.Env)-1]
	st = d.Status(ctx)
	if st.Setup == nil || st.Setup.Step != "" || !st.Setup.Resume || st.Problem != ErrNotCreated.Error() {
		t.Fatalf("after the restart: %+v %+v", st, st.Setup)
	}
}

// TestFixFirmwareOff: with virtualization off in the BIOS, the fix does
// what it can and says the rest is the user's, in the BIOS.
func TestFixFirmwareOff(t *testing.T) {
	d := fakeDistro(t)
	d.Env = append(d.Env, "FAKEWSL_NO_VMP=1")
	f := realPC()
	f.HypervisorPresent = false
	fakeWindows(t, f)
	fakeElevate(t, d, false)
	ctx := context.Background()
	var setupErr *SetupError
	if err := d.Fix(ctx); !errors.As(err, &setupErr) || setupErr.Setup.Step != StepFirmwareOff {
		t.Fatalf("Fix = %v", err)
	}
	if err := d.Init(ctx); !errors.As(err, &setupErr) || setupErr.Setup.Step != StepFirmwareOff {
		t.Fatalf("Init = %v", err)
	}
	if _, err := os.Stat(filepath.Join(d.Dir, "rootfs.tar.gz")); err == nil {
		t.Error("Init downloaded Ubuntu anyway")
	}
	// Restarting into the firmware's settings is the administrator's; a
	// legacy BIOS can't be restarted into.
	var restarted []bool
	wasShutdown := shutdown
	shutdown = func(_ context.Context, firmware bool) error { restarted = append(restarted, firmware); return nil }
	t.Cleanup(func() { shutdown = wasShutdown })
	if err := d.Restart(ctx, true, ""); err != nil || len(restarted) != 1 || !restarted[0] {
		t.Fatalf("Restart(firmware) = %v, %v", err, restarted)
	}
	f.UEFI = false
	fakeWindows(t, f)
	if err := d.Restart(ctx, true, ""); err == nil || !strings.Contains(err.Error(), "legacy BIOS") || len(restarted) != 1 {
		t.Fatalf("Restart(firmware) on a legacy BIOS = %v, %v", err, restarted)
	}
}

// TestInitNestedOff: in a VM whose platform is on, only WSL failing says the
// host gives no nested virtualization; Init then says so.
func TestInitNestedOff(t *testing.T) {
	d := fakeDistro(t)
	d.Env = append(d.Env, "FAKEWSL_NO_VMP=1")
	f := realPC()
	f.Manufacturer, f.Model = "Microsoft Corporation", "Virtual Machine"
	fakeWindows(t, f)
	t.Setenv("AGENTBOX_WSL_ROOTFS", filepath.Join(t.TempDir(), "never.tar.gz"))
	d.WSL, _ = fakeWSL()
	var setupErr *SetupError
	err := d.Init(context.Background())
	if !errors.As(err, &setupErr) || setupErr.Setup.Step != StepNestedOff || !strings.Contains(err.Error(), "ExposeVirtualizationExtensions") {
		t.Fatalf("Init = %v", err)
	}
}

func TestFixRefusedAndFailed(t *testing.T) {
	ctx := context.Background()
	d := fakeDistro(t)
	d.Env = append(d.Env, "FAKEWSL_NOT_INSTALLED=1")
	fakeElevate(t, d, true)
	if err := d.Fix(ctx); !errors.Is(err, errRefused) {
		t.Errorf("refused: %v", err)
	}

	d = fakeDistro(t)
	d.Env = append(d.Env, "FAKEWSL_NOT_INSTALLED=1", "FAKEWSL_INSTALL=fail")
	was := runElevated
	runElevated = func(context.Context, []fixStep) ([]int, error) { return []int{1, 0, 0, 1, 1}, nil }
	t.Cleanup(func() { runElevated = was })
	if err := d.Fix(ctx); err == nil || !strings.Contains(err.Error(), "wsl --install --no-distribution (exit status 1)") {
		t.Errorf("failed: %v", err)
	}

	f := realPC()
	f.Build = 17763
	fakeWindows(t, f)
	var setupErr *SetupError
	if err := d.Fix(ctx); !errors.As(err, &setupErr) || setupErr.Setup.Step != StepWindowsOld {
		t.Errorf("old Windows: %v", err)
	}
}

func TestCmdQuote(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Windows\System32\wsl.exe`:   `C:\Windows\System32\wsl.exe`,
		`C:\Users\Ana Souza\fix.ps1`:    `"C:\Users\Ana Souza\fix.ps1"`,
		``:                              `""`,
		`say "hi"`:                      `"say \"hi\""`,
		`C:\a dir\`:                     `"C:\a dir\\"`,
		`/featurename:VirtualMachinePl`: `/featurename:VirtualMachinePl`,
	} {
		if got := cmdQuote(in); got != want {
			t.Errorf("cmdQuote(%q) = %q, want %q", in, got, want)
		}
	}
	got := elevateScript(`C:\Windows\powershell.exe`, []string{"-File", `C:\Users\O'Neil Souza\fix.ps1`})
	if !strings.Contains(got, `-FilePath 'C:\Windows\powershell.exe' -ArgumentList '-File','"C:\Users\O''Neil Souza\fix.ps1"' -Verb RunAs`) {
		t.Error(got)
	}
}

func TestParseCodes(t *testing.T) {
	if got := parseCodes("\ufeff0 3010 -1 x\r\n"); len(got) != 4 || got[1] != 3010 || got[2] != -1 || got[3] != -1 {
		t.Errorf("%v", got)
	}
}

// TestFixScript runs the elevated PowerShell on stand-ins for wsl.exe and
// dism, where there is a PowerShell: every step runs whatever the one
// before ended with, and the result file has each one's exit status.
func TestFixScript(t *testing.T) {
	d := &Distro{WSL: `C:\Windows\System32\wsl.exe`}
	script := fixScript(d.fixSteps())
	for _, want := range append(wantSteps, `'--install','--no-distribution'`, `'/featurename:VirtualMachinePlatform'`, "-Encoding ASCII") {
		if !strings.Contains(script, want) {
			t.Errorf("no %q in:\n%s", want, script)
		}
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no pwsh to run it with")
	}
	dir := t.TempDir()
	wsl, dism := filepath.Join(dir, "wsl"), filepath.Join(dir, "dism")
	log := filepath.Join(dir, "log")
	_ = os.WriteFile(wsl, []byte("#!/bin/sh\necho wsl \"$@\" >>"+log+"\n[ \"$1\" = --update ] && exit 5\nexit 0\n"), 0o755)
	_ = os.WriteFile(dism, []byte("#!/bin/sh\necho dism \"$@\" >>"+log+"\nexit 42\n"), 0o755)
	steps := []fixStep{
		{"wsl --install --no-distribution", wsl, InstallWSLArgs},
		{"dism VMP", dism, []string{"/online", "/featurename:VirtualMachinePlatform"}},
		{"wsl --update", wsl, []string{"--update"}},
		{"missing", filepath.Join(dir, "nothing"), nil},
		{"wsl --set-default-version 2", wsl, []string{"--set-default-version", "2"}},
	}
	ps1, result := filepath.Join(dir, "fix.ps1"), filepath.Join(dir, "result.txt")
	_ = os.WriteFile(ps1, []byte(strings.Replace(fixScript(steps), "Start-Sleep -Seconds 8", "", 1)), 0o644)
	if out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", ps1, "-Result", result).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(result)
	if got := parseCodes(string(b)); len(got) != 5 || got[0] != 0 || got[1] != 42 || got[2] != 5 || got[3] != -1 || got[4] != 0 {
		t.Errorf("codes %v (%q)", got, b)
	}
	ran, _ := os.ReadFile(log)
	if want := "wsl --install --no-distribution\ndism /online /featurename:VirtualMachinePlatform\nwsl --update\nwsl --set-default-version 2\n"; string(ran) != want {
		t.Errorf("ran:\n%s", ran)
	}
}

// TestStatusJSON: the app reads the setup's steps from status --json.
func TestStatusJSON(t *testing.T) {
	d := fakeDistro(t)
	f := realPC()
	f.HypervisorPresent = false
	fakeWindows(t, f)
	b, _ := json.Marshal(d.Status(context.Background()))
	for _, want := range []string{`"setup":{"step":"firmware-off"`, `"firmware":"off"`, `"cpu":"intel"`, `"firmwareSettings":true`, `"problem":"Virtualization is off`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	// A distro that works is asked nothing of Windows.
	imported(t, d)
	gatherFacts = func(context.Context) (windowsFacts, error) { t.Fatal("asked Windows"); return windowsFacts{}, nil }
	if st := d.Status(context.Background()); st.Setup != nil || st.Problem != "" {
		t.Errorf("%+v", st)
	}
}

// TestFactsScript runs the PowerShell that asks Windows about itself, where
// there is a PowerShell: off Windows CIM has nothing to say, and it still
// prints facts Diagnose can read.
func TestFactsScript(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no pwsh to run it with")
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-Command", factsScript).Output()
	if err != nil {
		t.Fatal(err)
	}
	var f windowsFacts
	if err := json.Unmarshal(out, &f); err != nil || f.FirmwareVirtualization != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
