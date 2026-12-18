package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"agentbox/internal/api"
)

// Cloud transcription with the user's own key, for a computer too slow for
// a local model or a user who'd rather. The recording goes to the provider;
// the key stays sealed in the daemon (Keys) and is never read back.

// Provider is a cloud transcription service.
type Provider struct {
	ID   string
	Name string
	// URL is its transcription endpoint; tests point it elsewhere.
	URL string
}

// Providers are the cloud services dictation can use.
var Providers = []Provider{
	{ID: api.SpeechEngineOpenAI, Name: "OpenAI", URL: "https://api.openai.com/v1/audio/transcriptions"},
	{ID: api.SpeechEngineElevenLabs, Name: "ElevenLabs", URL: "https://api.elevenlabs.io/v1/speech-to-text"},
}

// ProviderByID finds a provider.
func ProviderByID(id string) (Provider, bool) {
	for _, p := range Providers {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// KeySetting is the sealed setting a provider's key is kept in
// (secrets.Store.SetSetting): encrypted with the secrets key, delivered to
// no agent.
func KeySetting(provider string) string { return "speech.key." + provider }

var cloudClient = &http.Client{Timeout: 5 * time.Minute}

// CloudTranscribe sends a WAV recording to a provider.
func CloudTranscribe(ctx context.Context, p Provider, key string, wav []byte, language string) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "dictation.wav")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(wav); err != nil {
		return "", err
	}
	lang := whisperLanguage(language)
	switch p.ID {
	case api.SpeechEngineOpenAI:
		_ = mw.WriteField("model", "gpt-4o-mini-transcribe")
		_ = mw.WriteField("response_format", "json")
		if lang != "" {
			_ = mw.WriteField("language", lang)
		}
	case api.SpeechEngineElevenLabs:
		_ = mw.WriteField("model_id", "scribe_v1")
		_ = mw.WriteField("tag_audio_events", "false")
		if lang != "" {
			_ = mw.WriteField("language_code", lang)
		}
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if p.ID == api.SpeechEngineElevenLabs {
		req.Header.Set("xi-api-key", key)
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := cloudClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%s: %w", p.Name, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s: %s", p.Name, res.Status, cloudError(raw))
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("%s answered something else than a transcript", p.Name)
	}
	return strings.TrimSpace(out.Text), nil
}

// cloudError picks the message out of a provider's error, which never
// carries the key.
func cloudError(raw []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Detail any `json:"detail"`
	}
	if json.Unmarshal(raw, &e) == nil {
		if e.Error.Message != "" {
			return e.Error.Message
		}
		if d, ok := e.Detail.(map[string]any); ok {
			if msg, ok := d["message"].(string); ok {
				return msg
			}
		}
		if d, ok := e.Detail.(string); ok {
			return d
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
