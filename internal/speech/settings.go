package speech

import (
	"encoding/json"
	"fmt"
	"strings"

	"agentbox/internal/api"
)

// SettingsKey is the state setting the speech settings are kept in, as JSON.
const SettingsKey = "speech"

// ParseSettings reads the stored settings; "" or garbage is the defaults.
func ParseSettings(raw string) api.SpeechSettings {
	s := api.SpeechSettings{Engine: api.SpeechEngineLocal, Voice: api.SpeechVoiceSystem}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &s)
	}
	if s.Engine == "" {
		s.Engine = api.SpeechEngineLocal
	}
	if s.Voice == "" {
		s.Voice = api.SpeechVoiceSystem
	}
	return s
}

// Apply changes settings by a request, refusing what isn't in the catalog.
func Apply(s api.SpeechSettings, req api.UpdateSpeechRequest) (api.SpeechSettings, error) {
	if req.Engine != nil {
		e := *req.Engine
		if _, cloud := ProviderByID(e); e != api.SpeechEngineLocal && !cloud {
			return s, fmt.Errorf("unknown dictation engine %q", e)
		}
		s.Engine = e
	}
	if req.Model != nil {
		if c, ok := find(*req.Model); *req.Model != "" && (!ok || c.Kind != KindTranscription) {
			return s, fmt.Errorf("%w: %s", ErrUnknownModel, *req.Model)
		}
		s.Model = *req.Model
	}
	if req.Language != nil {
		l := strings.TrimSpace(*req.Language)
		if l != "" && whisperLanguage(l) == "" {
			return s, fmt.Errorf("unknown language %q", l)
		}
		s.Language = whisperLanguage(l)
	}
	if req.Voice != nil {
		v := *req.Voice
		if v != api.SpeechVoiceSystem && !knownVoice(v) {
			return s, fmt.Errorf("unknown voice %q", v)
		}
		s.Voice = v
	}
	if req.SystemVoice != nil {
		s.SystemVoice = strings.TrimSpace(*req.SystemVoice)
	}
	return s, nil
}

func knownVoice(ref string) bool {
	modelID, voiceID, ok := strings.Cut(ref, "/")
	c, found := find(modelID)
	if !ok || !found || c.Kind != KindVoice {
		return false
	}
	for _, v := range c.Voices {
		if v.ID == voiceID {
			return true
		}
	}
	return false
}

// TranscriptionModel is the local model dictation uses: the chosen one when
// it's ready, else the first ready one, recommended first.
func (m *Manager) TranscriptionModel(s api.SpeechSettings) string {
	if s.Model != "" && m.Ready(s.Model) {
		return s.Model
	}
	for _, pass := range []bool{true, false} {
		for _, c := range catalog {
			if c.Kind == KindTranscription && c.Recommended == pass && m.Ready(c.ID) {
				return c.ID
			}
		}
	}
	return ""
}
