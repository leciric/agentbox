//go:build !windows

package hostwsl

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// On Linux the front end runs only in tests and demos (AGENTBOX_FRONT_END=wsl),
// with a fake wsl.exe: these are the nearest things to the Windows ones.

func hideWindow(*exec.Cmd) {}

func showWindow(*exec.Cmd) {}

func startDetached(cmd *exec.Cmd) (*exec.Cmd, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}

func runForeground(cmd *exec.Cmd) error {
	signal.Ignore(os.Interrupt)
	defer signal.Reset(os.Interrupt)
	return cmd.Run()
}

// windowsMemory is the computer's memory; 0 off Windows, where the front end
// runs only in tests and .wslconfig is left alone.
func windowsMemory() int64 { return 0 }

// tryLock takes f's lock, unless another process has it.
func tryLock(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}
