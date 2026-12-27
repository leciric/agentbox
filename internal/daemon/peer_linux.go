package daemon

import (
	"bytes"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"agentbox/internal/api"
)

// peerPID is the process that connected a Unix socket, 0 when it can't
// be told or is in a process namespace this one can't see into.
func peerPID(c net.Conn) (int, bool) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, true
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || credErr != nil {
		return 0, true
	}
	return int(cred.Pid), true
}

// processEnv is the HOME a process was started with, and whether a project's
// chat started it (api.LeadEnv), or AgentBox did for one (api.ForChatEnv).
func processEnv(pid int) (home string, lead bool) {
	file := "/proc/" + strconv.Itoa(pid) + "/environ"
	env, err := os.ReadFile(file)
	// Empty while the process is replacing its program (execve), which would
	// hide a chat's mark: one that has none stays empty.
	for try := 0; err == nil && len(env) == 0 && try < 20; try++ {
		time.Sleep(time.Millisecond)
		env, err = os.ReadFile(file)
	}
	if err != nil {
		return "", false
	}
	for kv := range bytes.SplitSeq(env, []byte{0}) {
		if v, ok := bytes.CutPrefix(kv, []byte("HOME=")); ok {
			home = string(v)
		}
		for _, mark := range []string{api.LeadEnv, api.ForChatEnv} {
			if v, ok := bytes.CutPrefix(kv, []byte(mark+"=")); ok {
				lead = lead || len(v) > 0
			}
		}
	}
	return home, lead
}

func parentOf(pid int) (int, bool) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	// The command's name, in brackets, may hold spaces and brackets itself.
	_, rest, ok := strings.Cut(string(stat[bytes.LastIndexByte(stat, ')')+1:]), " ")
	fields := strings.Fields(rest)
	if !ok || len(fields) < 2 {
		return 0, false
	}
	parent, err := strconv.Atoi(fields[1])
	return parent, err == nil
}
