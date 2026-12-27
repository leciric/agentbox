//go:build !windows

package hostcmd

import "os/exec"

// RunWindows runs on Windows only: these let its tests run elsewhere, and end
// no more than the process itself.
func windowsCommand(path string, args []string) (*exec.Cmd, error) {
	return exec.Command(path, args...), nil
}

func ownTree() error { return nil }

func currentEnv(have []string) []string { return have }

func decodeConsole(b []byte) []byte { return b }
