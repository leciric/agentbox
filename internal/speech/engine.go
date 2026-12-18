package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// The engine's binaries, one process per recording or paragraph: loading a
// model takes a fraction of a second against the seconds it then runs, and
// nothing stays in the VM's memory between uses.
const (
	binOffline = "sherpa-onnx-offline"
	binVAD     = "sherpa-onnx-vad-with-offline-asr"
	binTTS     = "sherpa-onnx-offline-tts"
)

// runner runs one of the engine's binaries; tests replace it.
type runner func(ctx context.Context, bin string, args []string) (stdout, stderr []byte, err error)

func execRunner(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	return out.Bytes(), errb.Bytes(), err
}

// inferenceTimeout bounds one run: a recording of ten minutes on a slow model.
const inferenceTimeout = 10 * time.Minute

func threads() int { return max(1, min(4, runtime.NumCPU()/2)) }

func (m *Manager) bin(name string) string { return filepath.Join(m.runtimeDir(), "bin", name) }

func (m *Manager) run(ctx context.Context, name string, args []string) ([]byte, error) {
	m.init()
	select {
	case m.busy <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-m.busy }()
	ctx, cancel := context.WithTimeout(ctx, inferenceTimeout)
	defer cancel()
	r := m.runner
	if r == nil {
		r = execRunner
	}
	out, errb, err := r(ctx, m.bin(name), args)
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, lastLine(errb))
	}
	return out, nil
}

func lastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// Transcribe turns a recording into text with a local model. language is a
// two-letter code, or "" to let the model tell.
func (m *Manager) Transcribe(ctx context.Context, modelID string, audio Audio, language string) (string, error) {
	c, ok := find(modelID)
	if !ok || c.Kind != KindTranscription {
		return "", fmt.Errorf("%w: %s", ErrUnknownModel, modelID)
	}
	if !Local() {
		return "", ErrNoEngine
	}
	if !m.RuntimeReady() || !m.Ready(modelID) {
		return "", fmt.Errorf("%s isn't downloaded", c.Name)
	}
	audio = Resample(audio, SampleRate)
	if len(audio.Samples) == 0 || Silent(audio) {
		return "", nil
	}
	dir, err := os.MkdirTemp("", "agentbox-speech-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	wav := filepath.Join(dir, "in.wav")
	if err := os.WriteFile(wav, EncodeWAV(audio), 0o600); err != nil {
		return "", err
	}
	md := m.modelDir(modelID)
	args := []string{"--num-threads=" + strconv.Itoa(threads()), "--tokens=" + filepath.Join(md, "tokens.txt")}
	switch c.Engine {
	case engineWhisper:
		args = append(args, "--whisper-encoder="+filepath.Join(md, "encoder.onnx"), "--whisper-decoder="+filepath.Join(md, "decoder.onnx"),
			"--whisper-language="+whisperLanguage(language), "--whisper-task=transcribe")
	case engineTransducer:
		args = append(args, "--encoder="+filepath.Join(md, "encoder.onnx"), "--decoder="+filepath.Join(md, "decoder.onnx"),
			"--joiner="+filepath.Join(md, "joiner.onnx"), "--model-type=nemo_transducer")
	}
	// Silero finds the speech: Whisper hears 30 seconds at a time and makes
	// words up from silence, and every model does better on speech alone.
	if m.Ready(VADModel) {
		vad := filepath.Join(m.modelDir(VADModel), "silero_vad.onnx")
		out, err := m.run(ctx, binVAD, append(args, "--silero-vad-model="+vad, wav))
		if err != nil {
			return "", err
		}
		return segments(out), nil
	}
	out, err := m.run(ctx, binOffline, append(args, wav))
	if err != nil {
		return "", err
	}
	return offlineText(out)
}

// whisperLanguage is the code Whisper takes: "" detects it.
func whisperLanguage(lang string) string {
	lang, _, _ = strings.Cut(strings.ToLower(lang), "-")
	if len(lang) != 2 {
		return ""
	}
	return lang
}

var segmentLine = regexp.MustCompile(`^\s*\d+(?:\.\d+)?\s*--\s*\d+(?:\.\d+)?\s*:\s?(.*)$`)

// segments reads the VAD binary's "start -- end: text" lines.
func segments(out []byte) string {
	var parts []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if m := segmentLine.FindStringSubmatch(line); m != nil {
			if t := strings.TrimSpace(m[1]); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, " ")
}

// offlineText reads the plain binary's result: a JSON line with the text.
func offlineText(out []byte) (string, error) {
	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var r struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(line), &r); err == nil {
			return strings.TrimSpace(r.Text), nil
		}
	}
	return "", fmt.Errorf("the engine gave no text")
}

// VoiceRef is "<model>/<voice>", as the settings name a local voice.
func VoiceRef(modelID, voiceID string) string { return modelID + "/" + voiceID }

// Synthesize reads text with a local voice and answers WAV.
func (m *Manager) Synthesize(ctx context.Context, ref, text string) ([]byte, error) {
	modelID, voiceID, _ := strings.Cut(ref, "/")
	c, ok := find(modelID)
	if !ok || c.Kind != KindVoice {
		return nil, fmt.Errorf("%w: %s", ErrUnknownModel, ref)
	}
	var v voice
	for _, cv := range c.Voices {
		if cv.ID == voiceID || voiceID == "" {
			v, ok = cv, true
			break
		}
		ok = false
	}
	if !ok {
		return nil, fmt.Errorf("%s has no voice %q", c.Name, voiceID)
	}
	if !Local() {
		return nil, ErrNoEngine
	}
	if !m.RuntimeReady() || !m.Ready(modelID) {
		return nil, fmt.Errorf("%s isn't downloaded", c.Name)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return EncodeWAV(Audio{Rate: SampleRate}), nil
	}
	dir, err := os.MkdirTemp("", "agentbox-speech-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	wav := filepath.Join(dir, "out.wav")
	md := m.modelDir(modelID)
	args := []string{"--num-threads=" + strconv.Itoa(threads()), "--output-filename=" + wav}
	switch c.Engine {
	case enginePiper:
		onnx, err := firstMatch(md, "*.onnx")
		if err != nil {
			return nil, err
		}
		args = append(args, "--vits-model="+onnx, "--vits-tokens="+filepath.Join(md, "tokens.txt"),
			"--vits-data-dir="+filepath.Join(md, "espeak-ng-data"))
	case engineKokoro:
		args = append(args, "--kokoro-model="+filepath.Join(md, "model.int8.onnx"), "--kokoro-voices="+filepath.Join(md, "voices.bin"),
			"--kokoro-tokens="+filepath.Join(md, "tokens.txt"), "--kokoro-data-dir="+filepath.Join(md, "espeak-ng-data"),
			"--kokoro-lexicon="+filepath.Join(md, kokoroLexicon(v.Language)), "--kokoro-lang="+strings.ToLower(v.Language),
			"--sid="+strconv.Itoa(v.Speaker))
	}
	// The text is one argument after "--", so nothing in it reads as a flag.
	if _, err := m.run(ctx, binTTS, append(args, "--", text)); err != nil {
		return nil, err
	}
	return os.ReadFile(wav)
}

func kokoroLexicon(lang string) string {
	if strings.EqualFold(lang, "en-GB") {
		return "lexicon-gb-en.txt"
	}
	return "lexicon-us-en.txt"
}

func firstMatch(dir, pattern string) (string, error) {
	found, _ := filepath.Glob(filepath.Join(dir, pattern))
	if len(found) == 0 {
		return "", fmt.Errorf("no %s in %s", pattern, dir)
	}
	return found[0], nil
}
