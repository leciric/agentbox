package speech

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
)

func tone(rate int, seconds float64, amp float32) Audio {
	n := int(float64(rate) * seconds)
	a := Audio{Rate: rate, Samples: make([]float32, n)}
	for i := range n {
		a.Samples[i] = amp * float32(math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
	}
	return a
}

func TestWAVRoundTrip(t *testing.T) {
	in := tone(SampleRate, 0.1, 0.5)
	out, err := DecodeWAV(EncodeWAV(in))
	if err != nil {
		t.Fatal(err)
	}
	if out.Rate != SampleRate || len(out.Samples) != len(in.Samples) {
		t.Fatalf("got %d Hz × %d, want %d × %d", out.Rate, len(out.Samples), SampleRate, len(in.Samples))
	}
	for i := range in.Samples {
		if d := math.Abs(float64(in.Samples[i] - out.Samples[i])); d > 1e-3 {
			t.Fatalf("sample %d off by %f", i, d)
		}
	}
	if _, err := DecodeWAV([]byte("not a wav")); !errors.Is(err, ErrBadAudio) {
		t.Fatalf("garbage: %v", err)
	}
}

func TestResampleAndSilence(t *testing.T) {
	a := Resample(tone(48000, 1, 0.3), SampleRate)
	if a.Rate != SampleRate || len(a.Samples) != SampleRate {
		t.Fatalf("resampled to %d Hz × %d", a.Rate, len(a.Samples))
	}
	if Silent(a) {
		t.Fatal("a tone is not silence")
	}
	if !Silent(tone(SampleRate, 1, 0.001)) {
		t.Fatal("a whisper below the floor is silence")
	}
}

func tarBz2Free(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	return buf.Bytes()
}

func TestUntarDropsTopFolderAndRefusesEscapes(t *testing.T) {
	dir := t.TempDir()
	if err := untar(bytes.NewReader(tarBz2Free(t, map[string]string{"top/a/b.txt": "hi"})), dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "a", "b.txt")); err != nil || string(b) != "hi" {
		t.Fatalf("b.txt: %q %v", b, err)
	}
	err := untar(bytes.NewReader(tarBz2Free(t, map[string]string{"top/../../evil": "x"})), t.TempDir())
	if err == nil {
		t.Fatal("a path out of the folder was unpacked")
	}
}

// hosts answers every catalog URL from a map of path → body.
type hosts map[string][]byte

func (h hosts) RoundTrip(r *http.Request) (*http.Response, error) {
	body, ok := h[r.URL.Path]
	if !ok {
		return &http.Response{StatusCode: 404, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}
	return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
}

// withCatalog swaps the catalog and runtime for small fakes served by h.
func withCatalog(t *testing.T, h hosts, models []model, rt file) {
	t.Helper()
	oldCat, oldRT := catalog, runtimes
	catalog = models
	runtimes = map[string]file{}
	for k := range oldRT {
		runtimes[k] = rt
	}
	t.Cleanup(func() { catalog, runtimes = oldCat, oldRT })
	_ = h
}

func pinned(t *testing.T, h hosts, path string, body []byte, archive bool, name string) file {
	t.Helper()
	h[path] = body
	sum := sha256.Sum256(body)
	return file{Name: name, URL: "https://example.test" + path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body)), Archive: archive}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDownloadVerifiesAndRemoves(t *testing.T) {
	if !Local() {
		t.Skip("no engine build for this platform")
	}
	h := hosts{}
	rt := pinned(t, h, "/rt.tar", tarBz2(t, map[string]string{"sherpa/bin/x": "bin"}), true, "")
	vad := model{ID: VADModel, Kind: KindVAD, Files: []file{pinned(t, h, "/vad.onnx", []byte("vad"), false, "silero_vad.onnx")}}
	good := model{ID: "good", Kind: KindTranscription, Engine: engineWhisper, Files: []file{pinned(t, h, "/enc", []byte("encoder"), false, "encoder.onnx")}}
	bad := model{ID: "bad", Kind: KindTranscription, Engine: engineWhisper, Files: []file{pinned(t, h, "/dec", []byte("decoder"), false, "decoder.onnx")}}
	bad.Files[0].SHA256 = strings.Repeat("0", 64)
	withCatalog(t, h, []model{vad, good, bad}, rt)

	changes := 0
	m := &Manager{Dir: t.TempDir(), HTTP: &http.Client{Transport: h}, OnChange: func() { changes++ }}
	if err := m.Download(context.Background(), "good"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return m.Ready("good") })
	if !m.RuntimeReady() || !m.Ready(VADModel) {
		t.Fatal("the engine and Silero come with the first transcription model")
	}
	if b, _ := os.ReadFile(filepath.Join(m.runtimeDir(), "bin", "x")); string(b) != "bin" {
		t.Fatalf("runtime unpacked wrong: %q", b)
	}
	if changes == 0 {
		t.Fatal("no change was published")
	}

	if err := m.Download(context.Background(), "bad"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		_, models := m.Models()
		i := slices.IndexFunc(models, func(x api.SpeechModel) bool { return x.ID == "bad" })
		return models[i].Error != ""
	})
	if m.Ready("bad") {
		t.Fatal("a file that fails its checksum was installed")
	}
	if _, err := os.Stat(m.modelDir("bad") + ".part"); !os.IsNotExist(err) {
		t.Fatal("a failed download left its partial folder")
	}

	if err := m.Remove("good"); err != nil {
		t.Fatal(err)
	}
	if m.Ready("good") || m.RuntimeReady() {
		t.Fatal("removing the last model keeps neither it nor the engine")
	}
	if err := m.Download(context.Background(), "nope"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("unknown model: %v", err)
	}
}

func tarBz2(t *testing.T, files map[string]string) []byte {
	t.Helper()
	// bzip2 can only be read in Go: use the system's to write the fixture.
	raw := tarBz2Free(t, files)
	path := filepath.Join(t.TempDir(), "a.tar")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runBzip2(path)
	if err != nil {
		t.Skipf("no bzip2 to build the fixture: %v", err)
	}
	return out
}

// installed fakes a downloaded engine and models.
func installed(t *testing.T, m *Manager, ids ...string) {
	t.Helper()
	for _, dir := range append([]string{m.runtimeDir()}, func() (d []string) {
		for _, id := range ids {
			d = append(d, m.modelDir(id))
		}
		return
	}()...) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, readyMark), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTranscribeRunsTheEngineWithSilero(t *testing.T) {
	if !Local() {
		t.Skip("no engine build for this platform")
	}
	m := &Manager{Dir: t.TempDir()}
	installed(t, m, "whisper-small", VADModel)
	var gotBin string
	var gotArgs []string
	m.runner = func(_ context.Context, bin string, args []string) ([]byte, []byte, error) {
		gotBin, gotArgs = bin, args
		return []byte("noise\n0.102 -- 1.964: Hello there.\n2.662 -- 6.796: How are you?\n"), nil, nil
	}
	text, err := m.Transcribe(context.Background(), "whisper-small", tone(48000, 1, 0.4), "pt-BR")
	if err != nil {
		t.Fatal(err)
	}
	if text != "Hello there. How are you?" {
		t.Fatalf("text %q", text)
	}
	if filepath.Base(gotBin) != binVAD {
		t.Fatalf("ran %s", gotBin)
	}
	joined := strings.Join(gotArgs, " ")
	for _, want := range []string{"--whisper-language=pt", "--silero-vad-model=", "encoder.onnx"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q lack %q", joined, want)
		}
	}

	// Silence never reaches the engine.
	gotBin = ""
	if text, err := m.Transcribe(context.Background(), "whisper-small", tone(SampleRate, 1, 0), ""); err != nil || text != "" || gotBin != "" {
		t.Fatalf("silence: %q %v ran %q", text, err, gotBin)
	}
	if _, err := m.Transcribe(context.Background(), "whisper-tiny", tone(SampleRate, 1, 0.4), ""); err == nil {
		t.Fatal("a model not downloaded transcribed")
	}
}

func TestOfflineTextReadsTheJSONLine(t *testing.T) {
	text, err := offlineText([]byte("test.wav\n----\n{\"lang\": \"en\", \"text\": \" Hi there.\", \"tokens\": []}\n"))
	if err != nil || text != "Hi there." {
		t.Fatalf("%q %v", text, err)
	}
	if _, err := offlineText([]byte("nothing")); err == nil {
		t.Fatal("no JSON line is an error")
	}
}

func TestSynthesizePassesTheTextAfterDashes(t *testing.T) {
	if !Local() {
		t.Skip("no engine build for this platform")
	}
	m := &Manager{Dir: t.TempDir()}
	installed(t, m, "kokoro-v1.0")
	var gotArgs []string
	m.runner = func(_ context.Context, _ string, args []string) ([]byte, []byte, error) {
		gotArgs = args
		for _, a := range args {
			if out, ok := strings.CutPrefix(a, "--output-filename="); ok {
				return nil, nil, os.WriteFile(out, EncodeWAV(tone(24000, 0.1, 0.2)), 0o644)
			}
		}
		return nil, nil, errors.New("no output")
	}
	wav, err := m.Synthesize(context.Background(), VoiceRef("kokoro-v1.0", "pf_dora"), "--not a flag")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeWAV(wav); err != nil {
		t.Fatal(err)
	}
	n := len(gotArgs)
	if n < 2 || gotArgs[n-2] != "--" || gotArgs[n-1] != "--not a flag" {
		t.Fatalf("text not after --: %q", gotArgs)
	}
	if !slices.Contains(gotArgs, "--sid=42") || !slices.Contains(gotArgs, "--kokoro-lang=pt-br") {
		t.Fatalf("voice args: %q", gotArgs)
	}
	if _, err := m.Synthesize(context.Background(), "kokoro-v1.0/nobody", "hi"); err == nil {
		t.Fatal("an unknown voice spoke")
	}
}

func TestSettings(t *testing.T) {
	s := ParseSettings("")
	if s.Engine != api.SpeechEngineLocal || s.Voice != api.SpeechVoiceSystem {
		t.Fatalf("defaults %+v", s)
	}
	str := func(v string) *string { return &v }
	s, err := Apply(s, api.UpdateSpeechRequest{Engine: str("openai"), Model: str("whisper-tiny"), Language: str("pt-BR"), Voice: str("piper-pt-br-faber/default")})
	if err != nil {
		t.Fatal(err)
	}
	if s.Engine != "openai" || s.Model != "whisper-tiny" || s.Language != "pt" || s.Voice != "piper-pt-br-faber/default" {
		t.Fatalf("applied %+v", s)
	}
	for _, bad := range []api.UpdateSpeechRequest{{Engine: str("nope")}, {Model: str("kokoro-v1.0")}, {Voice: str("whisper-tiny/x")}, {Language: str("klingon")}} {
		if _, err := Apply(s, bad); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

func TestTranscriptionModelPrefersTheChosenThenRecommended(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	if got := m.TranscriptionModel(api.SpeechSettings{}); got != "" {
		t.Fatalf("none downloaded: %q", got)
	}
	installed(t, m, "whisper-tiny", "whisper-small")
	if got := m.TranscriptionModel(api.SpeechSettings{}); got != "whisper-small" {
		t.Fatalf("recommended first: %q", got)
	}
	if got := m.TranscriptionModel(api.SpeechSettings{Model: "whisper-tiny"}); got != "whisper-tiny" {
		t.Fatalf("chosen: %q", got)
	}
	if got := m.TranscriptionModel(api.SpeechSettings{Model: "whisper-large-v3-turbo"}); got != "whisper-small" {
		t.Fatalf("chosen but missing: %q", got)
	}
}

func TestCloudTranscribe(t *testing.T) {
	var gotAuth, gotModel, gotLang string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization") + r.Header.Get("xi-api-key")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		gotModel = r.FormValue("model") + r.FormValue("model_id")
		gotLang = r.FormValue("language") + r.FormValue("language_code")
		if strings.HasSuffix(gotAuth, "wrong") {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"text":" hello "}`))
	}))
	defer srv.Close()
	wav := EncodeWAV(tone(SampleRate, 0.1, 0.3))

	text, err := CloudTranscribe(context.Background(), Provider{ID: api.SpeechEngineOpenAI, Name: "OpenAI", URL: srv.URL}, "sk-1", wav, "pt")
	if err != nil || text != "hello" || gotAuth != "Bearer sk-1" || gotModel != "gpt-4o-mini-transcribe" || gotLang != "pt" {
		t.Fatalf("openai: %q %v auth=%q model=%q lang=%q", text, err, gotAuth, gotModel, gotLang)
	}
	text, err = CloudTranscribe(context.Background(), Provider{ID: api.SpeechEngineElevenLabs, Name: "ElevenLabs", URL: srv.URL}, "xi-1", wav, "")
	if err != nil || text != "hello" || gotAuth != "xi-1" || gotModel != "scribe_v1" {
		t.Fatalf("elevenlabs: %q %v auth=%q model=%q", text, err, gotAuth, gotModel)
	}
	_, err = CloudTranscribe(context.Background(), Provider{ID: api.SpeechEngineOpenAI, Name: "OpenAI", URL: srv.URL}, "wrong", wav, "")
	if err == nil || !strings.Contains(err.Error(), "Incorrect API key") || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("refused key: %v", err)
	}
}

func TestCatalogIsPinned(t *testing.T) {
	ids := map[string]bool{}
	for _, m := range catalog {
		if ids[m.ID] || strings.Contains(m.ID, "/") {
			t.Errorf("%s: duplicate or unusable ID", m.ID)
		}
		ids[m.ID] = true
		if len(m.Files) == 0 {
			t.Errorf("%s has no files", m.ID)
		}
		for _, f := range m.Files {
			if len(f.SHA256) != 64 || f.Size <= 0 || !strings.HasPrefix(f.URL, "https://") || (!f.Archive && f.Name == "") {
				t.Errorf("%s: %s isn't pinned", m.ID, f.URL)
			}
		}
		if m.Kind == KindVoice && len(m.Voices) == 0 {
			t.Errorf("%s has no voices", m.ID)
		}
	}
	for _, need := range []string{"whisper-tiny", "whisper-small", "whisper-large-v3-turbo", "parakeet-tdt-0.6b-v3", VADModel} {
		if !ids[need] {
			t.Errorf("the catalog lacks %s", need)
		}
	}
}

func runBzip2(path string) ([]byte, error) {
	return exec.Command("bzip2", "-c", path).Output()
}
