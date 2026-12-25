package agent

import (
	"context"
	"time"

	"agentbox/internal/state"
)

// GHPath is where the lead's own GitHub CLI is installed, for tests that stub
// it so no download is attempted.
func (m *Manager) GHPath() string { return m.ghPath() }

// EnsureRecordingStage mounts an agent's recording stage, as StartRecording does.
func (m *Manager) EnsureRecordingStage(ctx context.Context, a state.Agent) (bool, error) {
	return m.ensureRecordingStage(ctx, a)
}

// KeepTurnCheckpoints is how many turns' checkpoints are kept.
const KeepTurnCheckpoints = keepTurnCheckpoints

// CheckPair is checkPair, which makes a before/after pair whole.
var CheckPair = checkPair

func (m *Manager) EnsureNodeModules(ctx context.Context, a state.Agent) { m.ensureNodeModules(ctx, a) }
func (m *Manager) EnsureBuildOutputs(ctx context.Context, a state.Agent) {
	m.ensureBuildOutputs(ctx, a)
}

// KeepNodeModules is what Destroy does with a's node_modules.
func (m *Manager) KeepNodeModules(a state.Agent) {
	m.keepNodeModules(a, m.nodeModulesInstalls(context.Background(), a, false))
}

// NodeModulesSources is what Start does with a's node_modules before it boots.
func (m *Manager) NodeModulesSources(ctx context.Context, a state.Agent) {
	m.nodeModulesSources(ctx, a)
}

// SetReadingMemory has fn called as an agent's brief starts to search the
// project's memory.
func (m *Manager) SetReadingMemory(fn func()) { m.readingMemory = fn }

// SetAskAgainAfter changes how old a remote's answer may be, for one test.
func SetAskAgainAfter(d time.Duration) (restore func()) {
	was := askAgainAfter
	askAgainAfter = d
	return func() { askAgainAfter = was }
}
