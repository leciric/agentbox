package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/speech"
	"agentbox/internal/state"
)

// Speech: dictation and read aloud, run here (internal/speech) for the app
// and the phone, which only record and play. Models download on demand into
// <data>/speech; cloud keys are sealed settings, never delivered to an agent
// nor read back.

func (s *Server) speechRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	if s.speech == nil {
		s.speech = &speech.Manager{Dir: filepath.Join(s.cfg.Paths.Data, "speech")}
	}
	s.speech.Logf = s.logf
	s.speech.OnChange = s.publishSpeech
	h("GET /v1/speech", s.getSpeech)
	h("PATCH /v1/speech", s.updateSpeech)
	h("POST /v1/speech/models/{id}", s.downloadSpeechModel)
	h("DELETE /v1/speech/models/{id}", s.removeSpeechModel)
	h("PUT /v1/speech/keys/{provider}", s.setSpeechKey)
	h("DELETE /v1/speech/keys/{provider}", s.removeSpeechKey)
	h("POST /v1/speech/transcribe", s.transcribe)
	h("POST /v1/speech/synthesize", s.synthesize)
}

func (s *Server) speechSettings(ctx context.Context) (api.SpeechSettings, error) {
	raw, err := s.store.Setting(ctx, speech.SettingsKey)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return api.SpeechSettings{}, err
	}
	return speech.ParseSettings(raw), nil
}

func (s *Server) speechKey(ctx context.Context, provider string) string {
	key, err := s.secrets().Setting(ctx, speech.KeySetting(provider))
	if err != nil {
		return ""
	}
	return key
}

func (s *Server) speechStatus(ctx context.Context) (api.SpeechStatus, error) {
	settings, err := s.speechSettings(ctx)
	if err != nil {
		return api.SpeechStatus{}, err
	}
	rt, models := s.speech.Models()
	out := api.SpeechStatus{Settings: settings, Local: speech.Local(), Runtime: rt, Models: models, Cloud: []api.SpeechCloud{}}
	for _, p := range speech.Providers {
		out.Cloud = append(out.Cloud, api.SpeechCloud{Provider: p.ID, Name: p.Name, KeySet: s.speechKey(ctx, p.ID) != ""})
	}
	if out.Local && s.speech.RuntimeReady() {
		out.Model = s.speech.TranscriptionModel(settings)
	}
	if settings.Engine == api.SpeechEngineLocal {
		out.Dictation = out.Local && s.speech.RuntimeReady() && s.speech.TranscriptionModel(settings) != ""
	} else {
		for _, c := range out.Cloud {
			out.Dictation = out.Dictation || (c.Provider == settings.Engine && c.KeySet)
		}
	}
	if modelID, _, ok := strings.Cut(settings.Voice, "/"); ok {
		out.ReadAloud = out.Local && s.speech.RuntimeReady() && s.speech.Ready(modelID)
	}
	return out, nil
}

func (s *Server) publishSpeech() {
	if s.events == nil {
		return
	}
	status, err := s.speechStatus(context.Background())
	if err != nil {
		s.logf("speech: %v", err)
		return
	}
	s.events.publish(api.EventSpeech, status)
}

func (s *Server) getSpeech(w http.ResponseWriter, r *http.Request) error {
	status, err := s.speechStatus(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, status)
}

func (s *Server) updateSpeech(w http.ResponseWriter, r *http.Request) error {
	var req api.UpdateSpeechRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	settings, err := s.speechSettings(r.Context())
	if err != nil {
		return err
	}
	if settings, err = speech.Apply(settings, req); err != nil {
		return err
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	if err := s.store.SetSetting(r.Context(), speech.SettingsKey, string(raw)); err != nil {
		return err
	}
	s.publishSpeech()
	return s.getSpeech(w, r)
}

func speechModelError(err error) error {
	if errors.Is(err, speech.ErrUnknownModel) {
		return fmt.Errorf("%w: %w", state.ErrNotFound, err)
	}
	return err
}

func (s *Server) downloadSpeechModel(w http.ResponseWriter, r *http.Request) error {
	ctx := s.speechCtx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := s.speech.Download(ctx, r.PathValue("id")); err != nil {
		return speechModelError(err)
	}
	return s.getSpeech(w, r)
}

func (s *Server) removeSpeechModel(w http.ResponseWriter, r *http.Request) error {
	if err := s.speech.Remove(r.PathValue("id")); err != nil {
		return speechModelError(err)
	}
	return s.getSpeech(w, r)
}

func speechProvider(r *http.Request) (speech.Provider, error) {
	p, ok := speech.ProviderByID(r.PathValue("provider"))
	if !ok {
		return p, fmt.Errorf("%w: no speech provider %q", state.ErrNotFound, r.PathValue("provider"))
	}
	return p, nil
}

func (s *Server) setSpeechKey(w http.ResponseWriter, r *http.Request) error {
	p, err := speechProvider(r)
	if err != nil {
		return err
	}
	var req api.SpeechKeyRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	value := strings.TrimSpace(req.Value)
	if value == "" {
		return errors.New("the key is empty")
	}
	if err := s.secrets().SetSetting(r.Context(), speech.KeySetting(p.ID), value); err != nil {
		return err
	}
	s.publishSpeech()
	return s.getSpeech(w, r)
}

func (s *Server) removeSpeechKey(w http.ResponseWriter, r *http.Request) error {
	p, err := speechProvider(r)
	if err != nil {
		return err
	}
	if err := s.secrets().SetSetting(r.Context(), speech.KeySetting(p.ID), ""); err != nil {
		return err
	}
	s.publishSpeech()
	return s.getSpeech(w, r)
}

// speechBody reads a JSON body of at most limit bytes of payload, which
// base64 grows by a third.
func speechBody(r *http.Request, limit int, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)*4/3+4096))
	if err != nil {
		return err
	}
	if len(body) > limit*4/3+4000 {
		return errors.New("the request is too large")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("invalid request body: %w", err)
	}
	return nil
}

func (s *Server) transcribe(w http.ResponseWriter, r *http.Request) error {
	var req api.TranscribeRequest
	if err := speechBody(r, api.SpeechMaxAudio*2, &req); err != nil {
		return err
	}
	audio, err := speech.DecodeWAV(req.Audio)
	if err != nil {
		return err
	}
	settings, err := s.speechSettings(r.Context())
	if err != nil {
		return err
	}
	lang := settings.Language
	if req.Language != "" {
		lang = req.Language
	}
	out := api.Transcription{Engine: settings.Engine}
	if p, cloud := speech.ProviderByID(settings.Engine); cloud {
		key := s.speechKey(r.Context(), p.ID)
		if key == "" {
			return fmt.Errorf("dictation is set to %s, which has no key: add one in Settings → Speech", p.Name)
		}
		// What goes out is 16 kHz mono, however the app recorded it.
		wav := speech.EncodeWAV(speech.Resample(audio, speech.SampleRate))
		if out.Text, err = speech.CloudTranscribe(r.Context(), p, key, wav, lang); err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, out)
	}
	model := s.speech.TranscriptionModel(settings)
	if model == "" {
		return fmt.Errorf("%w: no speech model is downloaded: pick one in Settings → Speech", state.ErrNotFound)
	}
	if out.Text, err = s.speech.Transcribe(r.Context(), model, audio, lang); err != nil {
		return speechModelError(err)
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) synthesize(w http.ResponseWriter, r *http.Request) error {
	var req api.SynthesizeRequest
	if err := speechBody(r, api.SpeechMaxText*4, &req); err != nil {
		return err
	}
	if len([]rune(req.Text)) > api.SpeechMaxText {
		return fmt.Errorf("the text is over %d characters: read it a paragraph at a time", api.SpeechMaxText)
	}
	voice := req.Voice
	if voice == "" {
		settings, err := s.speechSettings(r.Context())
		if err != nil {
			return err
		}
		voice = settings.Voice
	}
	if voice == api.SpeechVoiceSystem {
		return errors.New("the system voice is the app's, not the daemon's")
	}
	wav, err := s.speech.Synthesize(r.Context(), voice, req.Text)
	if err != nil {
		return speechModelError(err)
	}
	return writeJSON(w, http.StatusOK, api.Synthesis{Audio: wav})
}
