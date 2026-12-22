//go:build !linux

package hostcmd

import (
	"os"
	"syscall"
	"time"
)

// Commands run on Linux only so far (Supported): these only let the rest
// build.
func commandAttr() *syscall.SysProcAttr { return nil }
func signalGroup(int, bool)             {}
func killGroup(int, time.Duration)      {}

func exitOf(state *os.ProcessState) Exit { return Exit{Code: state.ExitCode()} }
