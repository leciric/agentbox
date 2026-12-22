package chv

import (
	"context"
	"net"
	"os"

	"agentbox/internal/hostcmd"
)

// newCommandHost is this computer's side of connectors that run a command on
// it, like Roblox Studio's MCP server (internal/hostcmd). The user approves
// each on the supervisor's own socket (handler), which nothing in the VM can
// connect to: on the share it is a file, not a socket.
func (s *supervisor) newCommandHost() *hostcmd.Host {
	home, err := os.UserHomeDir()
	if err != nil {
		s.logf("connectors' commands: %v", err)
	}
	return &hostcmd.Host{Approvals: s.p.ConnectorApprovals(), Home: home, Logf: s.logf}
}

// commandLoop attaches to the daemon and runs what it asks for, until ctx
// ends. The supervisor calls the daemon, as for everything else: the VM is
// given no way to call this computer. A Mac doesn't run them yet
// (hostcmd.Supported), whose vz driver has this supervisor too.
func (s *supervisor) commandLoop(ctx context.Context) {
	if !hostcmd.Supported() {
		return
	}
	s.commands.Serve(ctx, func(ctx context.Context) (net.Conn, error) {
		return dialVsock(ctx, s.l.VsockSocket(), PortDaemon)
	})
}
