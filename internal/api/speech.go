package api

// The speech API: dictation (speech to text) and read aloud (text to speech).
// The daemon runs both (internal/speech): the app and the phone record audio
// and send it here, and play what comes back. Audio goes both ways as WAV
// inside JSON (base64), so it crosses the socket relay, the LAN page and the
// tunnel the way every other request does.

// SpeechModel is one model of the catalog and where it stands here.
type SpeechModel struct {
	ID string `json:"id"`
	// Kind is "transcription", "vad" (Silero, which finds the speech in a
	// recording) or "voice".
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Size is what it downloads, in bytes.
	Size int64 `json:"size"`
	// Languages are the ones it's made for; empty is many.
	Languages   []string `json:"languages"`
	Recommended bool     `json:"recommended"`
	// State is "missing", "downloading" or "ready".
	State string `json:"state"`
	// Downloaded is how much of Size is here, while it downloads.
	Downloaded int64 `json:"downloaded"`
	// Error is why its last download failed.
	Error  string        `json:"error,omitempty"`
	Voices []SpeechVoice `json:"voices"`
}

// SpeechVoice is one speaker of a voice model.
type SpeechVoice struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Language string `json:"language"`
}

// Dictation engines.
const (
	SpeechEngineLocal      = "local"
	SpeechEngineOpenAI     = "openai"
	SpeechEngineElevenLabs = "elevenlabs"
)

// SpeechVoiceSystem is the voice of the computer or phone reading, through
// the browser's speechSynthesis: nothing to download.
const SpeechVoiceSystem = "system"

// SpeechSettings are the installation's speech choices.
type SpeechSettings struct {
	// Engine is what dictation transcribes with: "local", "openai" or
	// "elevenlabs".
	Engine string `json:"engine"`
	// Model is the local transcription model's ID.
	Model string `json:"model"`
	// Language is what dictation listens for, as "en" or "pt"; "" detects it.
	Language string `json:"language"`
	// Voice is read aloud's: "system", or "<model>/<voice>" of a local voice.
	Voice string `json:"voice"`
	// SystemVoice names the browser voice (its voiceURI) for "system"; ""
	// is the browser's default for the language.
	SystemVoice string `json:"systemVoice"`
}

// SpeechCloud is a cloud transcription provider and whether its key is set.
// The key itself is never read back.
type SpeechCloud struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	KeySet   bool   `json:"keySet"`
}

// SpeechStatus is what GET /v1/speech answers and EventSpeech carries.
type SpeechStatus struct {
	Settings SpeechSettings `json:"settings"`
	// Local is false where the daemon can't run models (it has no engine
	// build for its platform): only the cloud and the system voice remain.
	Local bool `json:"local"`
	// Runtime is the engine itself, downloaded with the first model.
	Runtime SpeechModel   `json:"runtime"`
	Models  []SpeechModel `json:"models"`
	Cloud   []SpeechCloud `json:"cloud"`
	// Model is the local model dictation uses now: the chosen one when it's
	// downloaded, else the first that is ("" for none).
	Model string `json:"model"`
	// Dictation is whether a recording can be transcribed now, with the
	// chosen engine. When it can't, the app falls back to the browser's
	// own recogniser where it has one.
	Dictation bool `json:"dictation"`
	// ReadAloud is whether the chosen local voice is ready (the system voice
	// needs nothing from here).
	ReadAloud bool `json:"readAloud"`
}

// UpdateSpeechRequest is PATCH /v1/speech: the settings given change.
type UpdateSpeechRequest struct {
	Engine      *string `json:"engine,omitempty"`
	Model       *string `json:"model,omitempty"`
	Language    *string `json:"language,omitempty"`
	Voice       *string `json:"voice,omitempty"`
	SystemVoice *string `json:"systemVoice,omitempty"`
}

// SpeechKeyRequest is PUT /v1/speech/keys/{provider}: the only place a key
// appears, on the way in.
type SpeechKeyRequest struct {
	Value string `json:"value"`
}

// TranscribeRequest is POST /v1/speech/transcribe: a WAV recording.
type TranscribeRequest struct {
	Audio []byte `json:"audio"`
	// Language overrides the setting for this recording ("" keeps it).
	Language string `json:"language,omitempty"`
}

// Transcription is what was heard.
type Transcription struct {
	Text string `json:"text"`
	// Engine is what transcribed it: "local" or a cloud provider.
	Engine string `json:"engine"`
}

// SynthesizeRequest is POST /v1/speech/synthesize: text to read with a local
// voice ("" is the one chosen in the settings).
type SynthesizeRequest struct {
	Text  string `json:"text"`
	Voice string `json:"voice,omitempty"`
}

// Synthesis is the spoken text, as WAV.
type Synthesis struct {
	Audio []byte `json:"audio"`
}

// EventSpeech says the speech status changed (a download moved on, a setting
// changed); its data is a SpeechStatus.
const EventSpeech = "speech"

// SpeechMaxAudio is the largest recording POST /v1/speech/transcribe takes:
// ten minutes of 16 kHz 16-bit mono.
const SpeechMaxAudio = 10 * 60 * 16000 * 2

// SpeechMaxText is the most text one synthesis reads: the app reads a long
// message a paragraph at a time.
const SpeechMaxText = 4000
