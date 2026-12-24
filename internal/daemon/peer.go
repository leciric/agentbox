package daemon

import (
	"context"
	"net"
	"path/filepath"
	"strings"
)

// Who is on the other end of the daemon's socket. The user's app and CLI, and
// the shell of a project's chat, all reach it as the same Unix user, so the
// few things only the user may change ask which process connected: one started
// by a chat's AI tool descends from a process whose HOME is that chat's own
// (Paths.LeadSessionHome).
//
// It keeps a chat from changing them with `agentbox`, by mistake or because
// something it read told it to. It isn't a wall: a shell running as the user
// can do anything the user can, which is why a chat asks before it runs a
// command.

type peerKey struct{}

// withPeer remembers a connection's process, for http.Server.ConnContext.
func withPeer(ctx context.Context, c net.Conn) context.Context {
	if pid, ok := peerPID(c); ok {
		return context.WithValue(ctx, peerKey{}, pid)
	}
	return ctx
}

// fromLead is whether a request came from a project's chat, or from a process
// this machine can't see (a chat's sandbox on a server).
func (s *Server) fromLead(ctx context.Context) bool {
	pid, ok := ctx.Value(peerKey{}).(int)
	if !ok {
		return false // not over the socket: the hub's own signed-in user
	}
	if pid == 0 {
		return true
	}
	homes := filepath.Join(s.cfg.Paths.Data, "projects") + string(filepath.Separator)
	for range 64 {
		if pid <= 1 {
			return false
		}
		if home, ok := processHome(pid); ok && strings.HasPrefix(home, homes) {
			return true
		}
		if pid, ok = parentOf(pid); !ok {
			return false
		}
	}
	return true // deeper than any shell of the user's
}
