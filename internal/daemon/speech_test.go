package daemon

import (
	"context"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/speech"
)

// Speech's settings are kept and checked, a cloud key is stored sealed and
// never read back, and dictation says plainly what it lacks.
func TestSpeechSettingsKeysAndDictation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)

	status, err := d.client.Speech(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Settings.Engine != api.SpeechEngineLocal || status.Settings.Voice != api.SpeechVoiceSystem || status.Dictation || len(status.Models) == 0 || len(status.Cloud) != 2 {
		t.Fatalf("fresh status %+v", status)
	}
	for _, m := range status.Models {
		if m.State != "missing" {
			t.Errorf("%s is %s before any download", m.ID, m.State)
		}
	}

	str := func(v string) *string { return &v }
	if _, err := d.client.UpdateSpeech(ctx, api.UpdateSpeechRequest{Voice: str("nobody/none")}); err == nil {
		t.Fatal("an unknown voice was accepted")
	}
	status, err = d.client.UpdateSpeech(ctx, api.UpdateSpeechRequest{Language: str("pt"), Engine: str(api.SpeechEngineOpenAI)})
	if err != nil || status.Settings.Language != "pt" || status.Settings.Engine != api.SpeechEngineOpenAI || status.Dictation {
		t.Fatalf("UpdateSpeech = %+v, %v", status.Settings, err)
	}

	wav := speech.EncodeWAV(speech.Audio{Rate: 16000, Samples: make([]float32, 1600)})
	if _, err := d.client.Transcribe(ctx, api.TranscribeRequest{Audio: wav}); err == nil || !strings.Contains(err.Error(), "no key") {
		t.Fatalf("transcribe without a key: %v", err)
	}

	const key = "sk-test-not-a-real-key"
	status, err = d.client.SetSpeechKey(ctx, api.SpeechEngineOpenAI, key)
	if err != nil || !status.Dictation {
		t.Fatalf("SetSpeechKey = %+v, %v", status, err)
	}
	if got, _ := d.srv.store.Setting(ctx, speech.KeySetting(api.SpeechEngineOpenAI)); got == "" || strings.Contains(got, key) {
		t.Fatal("the key isn't stored sealed")
	}
	if got := d.srv.speechKey(ctx, api.SpeechEngineOpenAI); got != key {
		t.Fatal("the sealed key doesn't open")
	}
	if status, err = d.client.SetSpeechKey(ctx, api.SpeechEngineOpenAI, ""); err != nil || status.Dictation {
		t.Fatalf("removing the key: %+v, %v", status, err)
	}

	if _, err := d.client.UpdateSpeech(ctx, api.UpdateSpeechRequest{Engine: str(api.SpeechEngineLocal)}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.client.Transcribe(ctx, api.TranscribeRequest{Audio: wav}); err == nil || !strings.Contains(err.Error(), "no speech model") {
		t.Fatalf("transcribe with no model: %v", err)
	}
	if _, err := d.client.Transcribe(ctx, api.TranscribeRequest{Audio: []byte("nope")}); err == nil {
		t.Fatal("garbage audio was accepted")
	}
	if _, err := d.client.Synthesize(ctx, api.SynthesizeRequest{Text: "hi"}); err == nil {
		t.Fatal("the system voice was synthesized by the daemon")
	}
	if _, err := d.client.DownloadSpeechModel(ctx, "nope"); err == nil {
		t.Fatal("an unknown model downloaded")
	}
}
