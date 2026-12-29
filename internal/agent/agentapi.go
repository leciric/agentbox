package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// recheckTimeout bounds goRecheckAgentAPI's wait for a freshly started
// agent's boot: longer than RestoreAgentAPISocket's own 120s systemctl wait, so
// that timeout is what gives up first.
const recheckTimeout = 3 * time.Minute

// The in-agent API: an Incus proxy device exposes, inside the agent, a host
// socket that belongs to that agent alone. The daemon knows who is calling by
// the socket a request arrives on, so an agent can never act on another one.
const agentAPIDevice = "agentbox"

// AgentBinaryPath is where EnsureAgentAPI pushes the agentbox binary inside an
// agent. It is on the agent's PATH, and it is also what the desktop MCP server
// is started from (D64).
const AgentBinaryPath = "/usr/local/bin/agentbox"

// EnsureAgentAPI wires a running agent to the daemon: the proxy device for its
// in-agent API socket and a current copy of the agentbox binary.
func (m *Manager) EnsureAgentAPI(ctx context.Context, a state.Agent) error {
	if m.AgentSocket == nil {
		return nil
	}
	unlock, err := lockMachine(ctx, a.Instance)
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.plugAgentAPI(ctx, a); err != nil {
		return err
	}
	if m.Binary != "" {
		return m.pushBinary(ctx, a.Instance)
	}
	return nil
}

// plugAgentAPI is EnsureAgentAPI's device alone, without lockMachine: a
// machine that is still being made has nobody else setting it up.
func (m *Manager) plugAgentAPI(ctx context.Context, a state.Agent) error {
	if m.AgentSocket == nil {
		return nil
	}
	devices, err := m.devices().Devices(ctx, a.Instance)
	if err != nil {
		return err
	}
	if _, ok := devices[agentAPIDevice]; !ok {
		return m.addAgentAPIDevice(ctx, a)
	}
	// An agent it can't ask (stopped, say) is left as it is.
	if hidden, err := m.socketHidden(ctx, a); err == nil && hidden {
		return m.replugSocket(ctx, a)
	}
	return nil
}

func (m *Manager) addAgentAPIDevice(ctx context.Context, a state.Agent) error {
	return m.devices().AddDevice(ctx, a.Instance, agentAPIDevice,
		"proxy",
		"connect=unix:"+m.AgentSocket(a.Instance),
		"listen=unix:"+api.InAgentSocket,
		"bind=instance",
		fmt.Sprintf("uid=%d", m.User.UID),
		fmt.Sprintf("gid=%d", m.User.GID),
		"mode=0660")
}

// machineLocks has a lock for each machine whose devices or agentbox binary
// were set up since this process started.
var machineLocks sync.Map // instance name → chan struct{}, full while held

// lockMachine keeps two setups of one machine's devices or binary apart, and
// returns what lets go of it: Start sets up the machine it started, while the
// daemon does the same for every start it sees (its incuswatch.go). Both would
// push the binary to the same file, or add the same device. It gives up when
// ctx ends: a setup stuck in a machine must not hold the others past their own
// time.
func lockMachine(ctx context.Context, instance string) (unlock func(), err error) {
	l, _ := machineLocks.LoadOrStore(instance, make(chan struct{}, 1))
	held := l.(chan struct{})
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for another setup of %s: %w", instance, ctx.Err())
	}
}

// RestoreAgentAPISocket waits for a running agent to finish booting, and
// plugs its in-agent API device in again if its socket is hidden. An agent it
// can't ask is an error, for the caller to ask again: Incus may not be
// answering yet.
func (m *Manager) RestoreAgentAPISocket(ctx context.Context, a state.Agent) error {
	if m.AgentSocket == nil {
		return nil
	}
	if _, err := m.Runtime.Exec(ctx, a.Instance, "sh", "-c",
		"timeout 120 systemctl is-system-running --wait >/dev/null 2>&1; true"); err != nil {
		return err
	}
	unlock, err := lockMachine(ctx, a.Instance)
	if err != nil {
		return err
	}
	defer unlock()
	hidden, err := m.socketHidden(ctx, a)
	if err != nil || !hidden {
		return err
	}
	return m.replugSocket(ctx, a)
}

// socketHidden reports whether the in-agent API's socket isn't in the agent.
// Incus starts the device's listener as the agent starts, while its systemd
// mounts a tmpfs over /run, which hides a socket made before it: whether an
// agent started again has its socket is a race.
func (m *Manager) socketHidden(ctx context.Context, a state.Agent) (bool, error) {
	out, err := m.Runtime.Exec(ctx, a.Instance, "sh", "-c",
		"test -S "+api.InAgentSocket+" && echo there || echo missing")
	return strings.TrimSpace(out) == "missing", err
}

// replugSocket plugs the in-agent API device in again, which puts a hidden
// socket back once the agent has booted.
func (m *Manager) replugSocket(ctx context.Context, a state.Agent) error {
	m.logf("%s's in-agent API socket is hidden under its /run: plugging it in again", a.Ref())
	if err := m.devices().RemoveDevice(ctx, a.Instance, agentAPIDevice); err != nil {
		return err
	}
	return m.addAgentAPIDevice(ctx, a)
}

// goRecheckAgentAPI waits, once an agent Start just booted has finished
// coming up, and plugs its in-agent API socket in again if its systemd
// mounted a tmpfs over /run after EnsureAgentAPI's immediate check found the
// socket there (socketHidden's race). Start doesn't wait for this
// itself: a cold boot can take a while, and the caller only needs the
// instance back.
func (m *Manager) goRecheckAgentAPI(ctx context.Context, a state.Agent) {
	run := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recheckTimeout)
		defer cancel()
		if err := m.RestoreAgentAPISocket(ctx, a); err != nil {
			m.logf("in-agent API socket for %s: %v", a.Ref(), err)
		}
	}
	if m.RecheckAgentAPI != nil {
		m.RecheckAgentAPI(run)
		return
	}
	go run()
}

// pushBinary replaces the agent's agentbox binary with the daemon's. `incus
// file push` opens its target for writing, which a running agent refuses with
// "text file busy": the agent's MCP servers run from that binary. So it pushes
// beside it and renames it into place, which leaves the running processes on
// the old file and starts every new one on the new.
func (m *Manager) pushBinary(ctx context.Context, instance string) error {
	next := AgentBinaryPath + ".new"
	if err := m.Runtime.PushFile(ctx, m.Binary, instance, next, 0o755); err != nil {
		return err
	}
	if _, err := m.Runtime.Exec(ctx, instance, "mv", "-f", next, AgentBinaryPath); err != nil {
		_, _ = m.Runtime.Exec(context.WithoutCancel(ctx), instance, "rm", "-f", next)
		return err
	}
	return nil
}
