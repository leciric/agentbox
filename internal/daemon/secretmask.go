package daemon

import (
	"context"
	"time"

	"agentbox/internal/redact"
)

// Masking agents' secrets in what's stored (state.MaskStoredSecrets).
//
// The daemon learns every stored value as it starts, before any chat
// resumes, so what is published and stored from then on is masked. Then,
// and whenever the secrets change — set in the app, given through a
// request, arriving from a sync or an import — it learns them again and
// rewrites what was stored before: transcripts, handoffs, agent events and
// memory. Which set it last did that for is kept as a setting, so a restart
// with the same secrets reads nothing. Only counts are logged, never a value.

const maskedSecretsSetting = "secrets.masked_version"

// maskCheckEvery is how often the daemon looks for a change it wasn't told
// about, like secrets a sync wrote.
const maskCheckEvery = time.Minute

// learnSecrets teaches internal/redact every stored value.
func (s *Server) learnSecrets(ctx context.Context) {
	if err := s.secrets().LearnAll(ctx); err != nil {
		s.logf("masking secrets in transcripts: %v", err)
	}
}

// maskStoredSecrets rewrites what was stored before the current secrets were
// known, once per set of secrets, until ctx ends.
func (s *Server) maskStoredSecrets(ctx context.Context) {
	tick := time.NewTicker(maskCheckEvery)
	defer tick.Stop()
	for {
		s.maskStoredOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Server) maskStoredOnce(ctx context.Context) {
	version, err := s.store.SecretsVersion(ctx)
	if err != nil {
		return
	}
	if done, _ := s.store.Setting(ctx, maskedSecretsSetting); done == version {
		return
	}
	s.learnSecrets(ctx)
	if redact.KnownCount() == 0 {
		_ = s.store.SetSetting(ctx, maskedSecretsSetting, version)
		return
	}
	rows, err := s.store.MaskStoredSecrets(ctx)
	if err != nil {
		s.logf("masking secrets in stored transcripts: %v", err)
		return // again at the next check
	}
	scrubbed, err := s.memory().ScrubAll(ctx)
	if err != nil {
		s.logf("masking secrets in memory: %v", err)
		return
	}
	if n := scrubbed.Total(); n > 0 {
		rows["memory"] = n
	}
	if len(rows) > 0 {
		s.logf("masked the secrets agents were given in stored rows: %v", rows)
	}
	_ = s.store.SetSetting(ctx, maskedSecretsSetting, version)
}
