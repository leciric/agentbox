package api

import (
	"context"
	"net/http"
	"net/url"
)

// Speech is dictation's and read aloud's status: the settings, the models
// and which cloud keys are set.
func (c *Client) Speech(ctx context.Context) (SpeechStatus, error) {
	var out SpeechStatus
	return out, c.do(ctx, http.MethodGet, "/v1/speech", nil, &out)
}

// UpdateSpeech changes the speech settings given.
func (c *Client) UpdateSpeech(ctx context.Context, req UpdateSpeechRequest) (SpeechStatus, error) {
	var out SpeechStatus
	return out, c.do(ctx, http.MethodPatch, "/v1/speech", req, &out)
}

// DownloadSpeechModel starts a model's download; EventSpeech follows it.
func (c *Client) DownloadSpeechModel(ctx context.Context, id string) (SpeechStatus, error) {
	var out SpeechStatus
	return out, c.do(ctx, http.MethodPost, "/v1/speech/models/"+url.PathEscape(id), nil, &out)
}

// RemoveSpeechModel deletes a downloaded model or stops its download.
func (c *Client) RemoveSpeechModel(ctx context.Context, id string) (SpeechStatus, error) {
	var out SpeechStatus
	return out, c.do(ctx, http.MethodDelete, "/v1/speech/models/"+url.PathEscape(id), nil, &out)
}

// SetSpeechKey stores a cloud provider's key; "" removes it.
func (c *Client) SetSpeechKey(ctx context.Context, provider, value string) (SpeechStatus, error) {
	var out SpeechStatus
	path := "/v1/speech/keys/" + url.PathEscape(provider)
	if value == "" {
		return out, c.do(ctx, http.MethodDelete, path, nil, &out)
	}
	return out, c.do(ctx, http.MethodPut, path, SpeechKeyRequest{Value: value}, &out)
}

// Transcribe turns a WAV recording into text.
func (c *Client) Transcribe(ctx context.Context, req TranscribeRequest) (Transcription, error) {
	var out Transcription
	return out, c.do(ctx, http.MethodPost, "/v1/speech/transcribe", req, &out)
}

// Synthesize reads text aloud with a local voice, as WAV.
func (c *Client) Synthesize(ctx context.Context, req SynthesizeRequest) (Synthesis, error) {
	var out Synthesis
	return out, c.do(ctx, http.MethodPost, "/v1/speech/synthesize", req, &out)
}
