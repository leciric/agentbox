package hostcmd

import (
	"os/exec"
	"path/filepath"
	"syscall"
	"unicode/utf16"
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

// currentEnv is have with what the user's environment in Windows has now
// (freshEnv): Windows makes it from the registry, as for a new session, the
// machine's PATH before the user's, expanded.
func currentEnv(have []string) []string {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &token); err != nil {
		return have
	}
	defer func() { _ = token.Close() }()
	fresh, err := token.Environ(false)
	if err != nil {
		return have
	}
	return freshEnv(have, fresh)
}

// decodeConsole is b, in the console's code page, in UTF-8.
func decodeConsole(b []byte) []byte {
	page, err := windows.GetConsoleOutputCP()
	if err != nil || page == 0 {
		page = 1 // CP_OEMCP, what a console starts with
	}
	wide := make([]uint16, 2*len(b)+1)
	n, err := windows.MultiByteToWideChar(page, 0, &b[0], int32(len(b)), &wide[0], int32(len(wide)))
	if err != nil {
		return b
	}
	return []byte(string(utf16.Decode(wide[:n])))
}
