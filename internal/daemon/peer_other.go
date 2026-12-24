//go:build !linux

package daemon

import "net"

// The daemon runs on Linux; elsewhere it only has to build.

func peerPID(net.Conn) (int, bool)   { return 0, false }
func processHome(int) (string, bool) { return "", false }
func parentOf(int) (int, bool)       { return 0, false }
