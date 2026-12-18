// Package speech is AgentBox's speech: dictation (speech to text) and read
// aloud (text to speech), run by the daemon. The app and the phone only
// capture and play audio; the models, the engine that runs them and the
// cloud keys are the daemon's.
//
// The engine is sherpa-onnx (https://github.com/k2-fsa/sherpa-onnx), whose
// prebuilt Linux binaries run Whisper, Parakeet, Silero VAD, Piper and
// Kokoro. It and every model are downloaded on demand into the daemon's data
// directory (never the repository or the base image), checked against the
// SHA-256 this catalog pins, and run as child processes: the daemon stays
// pure Go (no cgo, so its cross builds don't change), a crashing model can't
// take the daemon down, and nothing is loaded while nobody is speaking.
package speech

import "runtime"

// A file is one download: a single file kept under its Name, or a tar.bz2
// Archive unpacked into the model's directory, its top folder dropped.
type file struct {
	Name    string
	URL     string
	SHA256  string
	Size    int64
	Archive bool
}

// Kinds of model.
const (
	KindTranscription = "transcription"
	KindVAD           = "vad"
	KindVoice         = "voice"
)

// Engines: how the binaries are told to run a model.
const (
	engineWhisper    = "whisper"
	engineTransducer = "nemo-transducer"
	engineSilero     = "silero"
	enginePiper      = "piper"
	engineKokoro     = "kokoro"
)

// voice is one speaker of a voice model.
type voice struct {
	ID       string
	Name     string
	Language string // BCP 47, as the app's languages are
	Speaker  int
}

type model struct {
	ID          string
	Kind        string
	Engine      string
	Name        string
	Description string
	// Languages are the ones it is good at; empty is "many" (Whisper).
	Languages   []string
	Recommended bool
	Files       []file
	Voices      []voice
}

func (m model) size() int64 {
	var n int64
	for _, f := range m.Files {
		n += f.Size
	}
	return n
}

const hfWhisper = "https://huggingface.co/csukuangfj/sherpa-onnx-whisper-"
const ttsModels = "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/"

// whisperTokens is the same file in every multilingual Whisper repository.
const whisperTokensSHA = "b34b360dbb493e781e479794586d661700670d65564001f23024971d1f2fa126"

// blob is a file's pinned hash and size.
type blob struct {
	sha  string
	size int64
}

func whisper(id, name, desc, size, rev string, enc, dec blob, recommended bool) model {
	base := hfWhisper + size + "/resolve/" + rev + "/"
	return model{
		ID: id, Kind: KindTranscription, Engine: engineWhisper, Name: name, Description: desc, Recommended: recommended,
		Files: []file{
			{Name: "encoder.onnx", URL: base + size + "-encoder.int8.onnx", SHA256: enc.sha, Size: enc.size},
			{Name: "decoder.onnx", URL: base + size + "-decoder.int8.onnx", SHA256: dec.sha, Size: dec.size},
			{Name: "tokens.txt", URL: base + size + "-tokens.txt", SHA256: whisperTokensSHA, Size: 816730},
		},
	}
}

func piper(id, name, lang, archive, sha string, size int64) model {
	return model{
		ID: id, Kind: KindVoice, Engine: enginePiper, Name: name, Languages: []string{lang},
		Files:  []file{{URL: ttsModels + archive, SHA256: sha, Size: size, Archive: true}},
		Voices: []voice{{ID: "default", Name: name, Language: lang}},
	}
}

// catalog is every model AgentBox offers, pinned to a revision and a hash.
// Descriptions are the app's to translate: it keys them by ID.
var catalog = []model{
	whisper("whisper-tiny", "Whisper tiny", "Fastest; rough on accents and noise", "tiny", "65176e2deb88badc814a94058666cadccc29b61c",
		blob{"d24fb083ae3b1041fc24e97971d60e280c9342201fbb67b0ab428a8b4a51a434", 12937772},
		blob{"d2fece8dd42771f1df975c6c0445770d0c292bf7547c2cae04a6c0cc57540925", 89855401}, false),
	whisper("whisper-small", "Whisper small", "Good balance of speed and accuracy", "small", "8f3c18b358db4d1f2fc1eae49d75cd20989e4309",
		blob{"4cbe7b22fa9026b843b60a68640c747de05bafb1a11b57edc0e66c232d9f33a9", 112442483},
		blob{"acad50b5c782696e91b55914cc5ab4f756f1532f76e22aa6fc615f39fb69a8ee", 262226114}, true),
	whisper("whisper-large-v3-turbo", "Whisper large v3 turbo", "Most accurate Whisper; slow without a fast CPU", "turbo", "2ca6ff69fc878651b770880507669577ac41c2ff",
		blob{"b02dcdf54f348741e93fe732b67d933c8dcb6735655f710640143081db38878b", 674716297},
		blob{"20accd02388482eb3a46bd615631adfdc85e1eb2c7db9ea3f02a40ffe6b81547", 361080764}, false),
	{
		ID: "parakeet-tdt-0.6b-v3", Kind: KindTranscription, Engine: engineTransducer, Name: "Parakeet TDT 0.6B v3",
		Description: "Fast and accurate in 25 European languages",
		Languages:   []string{"en", "pt", "es", "fr", "de", "it", "nl", "pl", "ru", "uk"},
		Files: func() []file {
			base := "https://huggingface.co/csukuangfj/sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8/resolve/47ae16ffe8296c615b38407145d645adf5f9e8c0/"
			return []file{
				{Name: "encoder.onnx", URL: base + "encoder.int8.onnx", SHA256: "269c3819b33395c9a85b68afa6378d76cb52ccb2f38cb9e657285c23e0a1ebe8", Size: 653312901},
				{Name: "decoder.onnx", URL: base + "decoder.int8.onnx", SHA256: "0222a86147299d4dee90edf95b6d13827edb42ad8b7c9cf0b2582f030937c0b5", Size: 11845274},
				{Name: "joiner.onnx", URL: base + "joiner.int8.onnx", SHA256: "cbd02f3696e9944970111fb439d9c3fd365a80374565f13f2b9c7007d253fc98", Size: 6355277},
				{Name: "tokens.txt", URL: base + "tokens.txt", SHA256: "d58544679ea4bc6ac563d1f545eb7d474bd6cfa467f0a6e2c1dc1c7d37e3c35d", Size: 93939},
			}
		}(),
	},
	{
		ID: VADModel, Kind: KindVAD, Engine: engineSilero, Name: "Silero VAD",
		Description: "Finds the speech in a recording, so long dictations and silences transcribe well",
		Files: []file{{Name: "silero_vad.onnx", URL: "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/silero_vad.onnx",
			SHA256: "9e2449e1087496d8d4caba907f23e0bd3f78d91fa552479bb9c23ac09cbb1fd6", Size: 643854}},
	},
	{
		ID: "kokoro-v1.0", Kind: KindVoice, Engine: engineKokoro, Name: "Kokoro 82M", Recommended: true,
		Description: "Natural voices in English, Portuguese and more",
		Languages:   []string{"en", "pt", "es", "fr", "it"},
		Files: []file{{URL: ttsModels + "kokoro-int8-multi-lang-v1_0.tar.bz2", Archive: true, Size: 132353410,
			SHA256: "72c347230107ef8a31098ec4d468a605244beef5f1ed00db97efa13518800653"}},
		Voices: []voice{
			{ID: "af_heart", Name: "Heart", Language: "en-US", Speaker: 3},
			{ID: "af_bella", Name: "Bella", Language: "en-US", Speaker: 2},
			{ID: "am_michael", Name: "Michael", Language: "en-US", Speaker: 16},
			{ID: "bf_emma", Name: "Emma", Language: "en-GB", Speaker: 21},
			{ID: "bm_george", Name: "George", Language: "en-GB", Speaker: 26},
			{ID: "pf_dora", Name: "Dora", Language: "pt-BR", Speaker: 42},
			{ID: "pm_alex", Name: "Alex", Language: "pt-BR", Speaker: 43},
			{ID: "ef_dora", Name: "Dora", Language: "es", Speaker: 28},
			{ID: "ff_siwis", Name: "Siwis", Language: "fr", Speaker: 30},
			{ID: "if_sara", Name: "Sara", Language: "it", Speaker: 35},
		},
	},
	piper("piper-en-us-lessac", "Piper Lessac", "en-US", "vits-piper-en_US-lessac-medium-int8.tar.bz2",
		"f1c6d0295cf16087b05f80fdca5b44daca5cd78e2c425d419a42ba34929805f9", 20969179),
	piper("piper-pt-br-faber", "Piper Faber", "pt-BR", "vits-piper-pt_BR-faber-medium-int8.tar.bz2",
		"dbc8b1d7d729fd417ea78a350ed35696c928770ac93513d3f507bd4e88eee3fd", 21336772),
}

// VADModel is Silero's ID: downloaded with the first transcription model.
const VADModel = "silero-vad"

// RuntimeID names the engine's own download in status and progress.
const RuntimeID = "sherpa-onnx"

// runtimeVersion is the sherpa-onnx release whose binaries run the models.
// Not 2.x: those dropped espeak-ng, so Piper and Kokoro need a phonemizer
// of their own there.
const runtimeVersion = "v1.13.8"

// runtimes are its builds for the daemon's platforms: it always runs on
// Linux, in the VM on a Mac or Windows too.
var runtimes = map[string]file{
	"linux/amd64": {URL: "https://github.com/k2-fsa/sherpa-onnx/releases/download/" + runtimeVersion + "/sherpa-onnx-" + runtimeVersion + "-linux-x64-shared.tar.bz2",
		SHA256: "c0bdb7907d3a74bba1d55d22bf4d9fa75586cf1530614ebe88a27b9118e015c4", Size: 28156791, Archive: true},
	"linux/arm64": {URL: "https://github.com/k2-fsa/sherpa-onnx/releases/download/" + runtimeVersion + "/sherpa-onnx-" + runtimeVersion + "-linux-aarch64-shared-cpu.tar.bz2",
		SHA256: "4e3734f82bc1379fd91f219f5869c7e9d03b7a4f7561907d8abca4849c51a789", Size: 28091778, Archive: true},
}

// platformRuntime is the engine for this daemon, if there is one.
func platformRuntime() (file, bool) {
	f, ok := runtimes[runtime.GOOS+"/"+runtime.GOARCH]
	return f, ok
}

func find(id string) (model, bool) {
	for _, m := range catalog {
		if m.ID == id {
			return m, true
		}
	}
	return model{}, false
}
