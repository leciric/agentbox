package daemon

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// Who is on the other end of the daemon's socket. The user's app and CLI, and
// the shell of a project's chat, all reach it as the same Unix user, so the
// few things only the user may change ask which process connected: one started
// by a chat's AI tool descends from a process whose HOME is that chat's own
// (Paths.LeadSessionHome), and carries the mark a chat's processes are
// started with (api.LeadEnv), which stays when it is given another HOME or
// another parent (setsid, nohup).
//
// What the daemon runs itself is a chat's too: a schedule's precheck, a
// connector's command, and a tool in a chat's HOME are written or steered by
// one, and nothing the user runs descends from the daemon. So a process under
// the daemon is a chat's whatever its environment says, and those commands
// carry a mark of their own (api.ForChatEnv) for when they leave it: a new
// command whose text a chat or an agent can write must be given it.
//
// It keeps a chat from changing them with `agentbox`, by mistake or because
// something it read told it to. It isn't a wall: a shell running as the user
// can clear its environment, or write to the database, and pass for the user.
// That is why a chat asks before it runs a command.

type peerKey struct{}

// withPeer remembers a connection's process, for http.Server.ConnContext.
func withPeer(ctx context.Context, c net.Conn) context.Context {
	if pid, ok := peerPID(c); ok {
		return context.WithValue(ctx, peerKey{}, pid)
	}
	return ctx
}

// fromLead is whether a request came from a project's chat or from what the
// daemon runs, or from a process that can't be told: one this machine can't
// see (a chat's sandbox on a server), or that ended without its answer.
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
		if home, lead := processEnv(pid); lead || strings.HasPrefix(home, homes) {
			return true
		}
		if pid, ok = parentOf(pid); !ok || pid == os.Getpid() {
			return true
		}
		if pid <= 1 {
			return false
		}
	}
	return true // deeper than any shell of the user's
}
