package daemon

import (
	"encoding/json"
	"time"

	"agentbox/internal/state"
)

// codexModelsEvery is how often the daemon asks Codex for its catalog again
// while it has none.
const codexModelsEvery = time.Hour

// refreshCodexModels asks the Codex that agents run for its model catalog
// (agent.CodexModels) and remembers it, each model with its reasoning
// efforts, as refreshCopilotModels does for Copilot: in the background, once
// per daemon run (the catalog moves with Codex's pin, which moves with an
// update) and at most once an hour after that while there is none. Only when
// agents could run Codex at all.
func (s *Server) refreshCodexModels(force bool) {
	m := s.manager(nil)
	if !m.CodexReady() {
		return
	}
	s.mu.Lock()
	if s.codexModels.running || !force && !s.codexModels.last.IsZero() && time.Since(s.codexModels.last) < codexModelsEvery {
		s.mu.Unlock()
		return
	}
	s.codexModels.running, s.codexModels.last = true, time.Now()
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.codexModels.running = false
			s.mu.Unlock()
		}()
		ctx := s.background()
		ask := m.CodexModels
		if s.codexModelsFor != nil {
			ask = s.codexModelsFor
		}
		choices, err := ask(ctx)
		if err != nil {
			s.logf("asking Codex which models it has: %v", err)
			return
		}
		if len(choices) == 0 {
			return
		}
		raw, err := json.Marshal(choices)
		if err != nil {
			return
		}
		if err := s.store.SetSetting(ctx, state.SettingCodexModelChoices, string(raw)); err != nil {
			s.logf("remembering Codex's model menu: %v", err)
		}
	}()
}
