package hostcmd

import (
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// windowsCommand is path with args. A batch file is given to cmd.exe here
// rather than by CreateProcess, which quotes its arguments for a program that
// isn't cmd.exe.
func windowsCommand(path string, args []string) (*exec.Cmd, error) {
	if !isBatch(path) {
		return exec.Command(path, args...), nil
	}
	if err := batchProblem(path, args); err != nil {
		return nil, err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(filepath.Join(system, "cmd.exe"))
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: batchLine(path, args)}
	return cmd, nil
}

// ownTree puts this process, and so all it starts from here on, in a job that
// Windows ends with the last handle to it: this process's, which nothing
// inherits, and which goes with it however it ends.
func ownTree() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return err
	}
	return windows.AssignProcessToJobObject(job, windows.CurrentProcess())
}
