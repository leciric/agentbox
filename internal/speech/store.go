package speech

import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
)

// ErrUnknownModel is an ID the catalog doesn't have.
var ErrUnknownModel = errors.New("no such speech model")

// ErrNoEngine is a daemon on a platform sherpa-onnx has no build for.
var ErrNoEngine = errors.New("local speech isn't available on this computer: use a cloud key or the system voice")

// readyMark is written into a model's directory once every file is in and
// checked: a directory without it is a download that never finished.
const readyMark = ".ready"

// Manager keeps the engine and the models under Dir, downloads them, and runs
// them (engine.go). Its zero value isn't usable: set Dir.
type Manager struct {
	// Dir is the daemon's speech directory (<data>/speech).
	Dir string
	// HTTP downloads; nil is http.DefaultClient.
	HTTP *http.Client
	// OnChange is called (not too often) as a download moves on, starts or
	// ends, for the daemon to publish the status.
	OnChange func()
	// Logf logs; nil is silent.
	Logf func(format string, args ...any)

	mu        sync.Mutex
	downloads map[string]*download
	failed    map[string]string
	// busy lets one inference run at a time: the VM's CPU is the agents'.
	busy chan struct{}
	// runner runs the engine's binaries (engine.go); nil runs them.
	runner runner
	once   sync.Once
}

type download struct {
	total, done int64
	cancel      context.CancelFunc
	last        time.Time
}

func (m *Manager) init() {
	m.once.Do(func() {
		m.downloads = map[string]*download{}
		m.failed = map[string]string{}
		m.busy = make(chan struct{}, 1)
	})
}

func (m *Manager) logf(format string, args ...any) {
	if m.Logf != nil {
		m.Logf(format, args...)
	}
}

func (m *Manager) changed() {
	if m.OnChange != nil {
		m.OnChange()
	}
}

func (m *Manager) modelDir(id string) string { return filepath.Join(m.Dir, "models", id) }
func (m *Manager) runtimeDir() string        { return filepath.Join(m.Dir, "runtime", runtimeVersion) }

func ready(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, readyMark))
	return err == nil
}

// Local says whether this daemon can run models at all.
func Local() bool {
	_, ok := platformRuntime()
	return ok
}

// RuntimeReady is whether the engine is downloaded.
func (m *Manager) RuntimeReady() bool { return ready(m.runtimeDir()) }

// Ready is whether a model is downloaded and checked.
func (m *Manager) Ready(id string) bool {
	if _, ok := find(id); !ok {
		return false
	}
	return ready(m.modelDir(id))
}

// Models is the catalog as it stands here, with the engine apart.
func (m *Manager) Models() (runtimeModel api.SpeechModel, models []api.SpeechModel) {
	m.init()
	m.mu.Lock()
	defer m.mu.Unlock()
	rt, _ := platformRuntime()
	runtimeModel = api.SpeechModel{ID: RuntimeID, Kind: "runtime", Name: "sherpa-onnx " + runtimeVersion, Size: rt.Size, Languages: []string{}, Voices: []api.SpeechVoice{}}
	m.stateLocked(&runtimeModel, m.runtimeDir())
	for _, c := range catalog {
		out := api.SpeechModel{
			ID: c.ID, Kind: c.Kind, Name: c.Name, Description: c.Description, Size: c.size(),
			Languages: append([]string{}, c.Languages...), Recommended: c.Recommended, Voices: []api.SpeechVoice{},
		}
		for _, v := range c.Voices {
			out.Voices = append(out.Voices, api.SpeechVoice{ID: v.ID, Name: v.Name, Language: v.Language})
		}
		m.stateLocked(&out, m.modelDir(c.ID))
		models = append(models, out)
	}
	return runtimeModel, models
}

func (m *Manager) stateLocked(out *api.SpeechModel, dir string) {
	out.State = "missing"
	if d, ok := m.downloads[out.ID]; ok {
		out.State, out.Downloaded = "downloading", d.done
		return
	}
	if ready(dir) {
		out.State, out.Downloaded = "ready", out.Size
		return
	}
	out.Error = m.failed[out.ID]
}

// Download fetches a model in the background, with the engine first if it
// isn't here and, for a transcription model, Silero VAD. ctx bounds the
// download (the daemon's lifetime), not this call.
func (m *Manager) Download(ctx context.Context, id string) error {
	m.init()
	c, ok := find(id)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownModel, id)
	}
	rt, ok := platformRuntime()
	if !ok {
		return ErrNoEngine
	}
	type job struct {
		id    string
		dir   string
		files []file
	}
	var jobs []job
	if !m.RuntimeReady() {
		jobs = append(jobs, job{RuntimeID, m.runtimeDir(), []file{rt}})
	}
	if c.Kind == KindTranscription && !m.Ready(VADModel) {
		vad, _ := find(VADModel)
		jobs = append(jobs, job{VADModel, m.modelDir(VADModel), vad.Files})
	}
	jobs = append(jobs, job{c.ID, m.modelDir(c.ID), c.Files})

	m.mu.Lock()
	var started []job
	for _, j := range jobs {
		if _, busy := m.downloads[j.id]; busy || ready(j.dir) {
			continue
		}
		var total int64
		for _, f := range j.files {
			total += f.Size
		}
		m.downloads[j.id] = &download{total: total}
		delete(m.failed, j.id)
		started = append(started, j)
	}
	m.mu.Unlock()
	if len(started) == 0 {
		return nil
	}
	m.changed()
	go func() {
		for _, j := range started {
			dctx, cancel := context.WithCancel(ctx)
			m.mu.Lock()
			if d := m.downloads[j.id]; d != nil {
				d.cancel = cancel
			}
			m.mu.Unlock()
			err := m.fetch(dctx, j.id, j.dir, j.files)
			cancel()
			m.mu.Lock()
			delete(m.downloads, j.id)
			if err != nil && !errors.Is(err, context.Canceled) {
				m.failed[j.id] = err.Error()
			}
			m.mu.Unlock()
			if err != nil {
				m.logf("speech: downloading %s: %v", j.id, err)
				// What came after it needs it (the engine) or was asked with it.
				m.mu.Lock()
				for _, rest := range started {
					delete(m.downloads, rest.id)
				}
				m.mu.Unlock()
				m.changed()
				return
			}
			m.logf("speech: %s downloaded", j.id)
			m.changed()
		}
	}()
	return nil
}

// fetch downloads files into a new directory beside dir and moves it into
// place once every file is in and matches its hash.
func (m *Manager) fetch(ctx context.Context, id, dir string, files []file) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	part := dir + ".part"
	_ = os.RemoveAll(part)
	if err := os.MkdirAll(part, 0o755); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(part) }()
	for _, f := range files {
		if err := m.fetchFile(ctx, id, part, f); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(part, readyMark), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return err
	}
	_ = os.RemoveAll(dir)
	return os.Rename(part, dir)
}

func (m *Manager) fetchFile(ctx context.Context, id, dir string, f file) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	client := m.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum, progressWriter{m, id}), io.LimitReader(res.Body, f.Size+1))
	if err != nil {
		return err
	}
	if n != f.Size {
		return fmt.Errorf("%s: got %d bytes, want %d", filepath.Base(f.URL), n, f.Size)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != f.SHA256 {
		return fmt.Errorf("%s doesn't match its checksum", filepath.Base(f.URL))
	}
	if !f.Archive {
		if err := tmp.Close(); err != nil {
			return err
		}
		return os.Rename(tmp.Name(), filepath.Join(dir, f.Name))
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return untar(bzip2.NewReader(tmp), dir)
}

type progressWriter struct {
	m  *Manager
	id string
}

func (p progressWriter) Write(b []byte) (int, error) {
	p.m.mu.Lock()
	d := p.m.downloads[p.id]
	notify := false
	if d != nil {
		d.done += int64(len(b))
		if time.Since(d.last) > 500*time.Millisecond {
			d.last, notify = time.Now(), true
		}
	}
	p.m.mu.Unlock()
	if notify {
		p.m.changed()
	}
	return len(b), nil
}

// untar unpacks an archive into dir, dropping its top folder. Only regular
// files and folders, and only inside dir: an archive is checked by its hash,
// but a path that climbs out is refused all the same.
func untar(r io.Reader, dir string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.ToSlash(filepath.Clean(h.Name))
		if name == ".." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
			return fmt.Errorf("the archive has a path out of place: %s", h.Name)
		}
		if _, rest, ok := strings.Cut(name, "/"); ok {
			name = rest
		} else {
			continue // the top folder itself
		}
		if name == "" || strings.HasPrefix(name, "../") || filepath.IsAbs(name) || name == readyMark {
			return fmt.Errorf("the archive has a path out of place: %s", h.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
}

// Remove deletes a downloaded model, or stops its download. The engine goes
// with the last model.
func (m *Manager) Remove(id string) error {
	m.init()
	if _, ok := find(id); !ok {
		return fmt.Errorf("%w: %s", ErrUnknownModel, id)
	}
	m.mu.Lock()
	if d := m.downloads[id]; d != nil && d.cancel != nil {
		d.cancel()
	}
	delete(m.failed, id)
	m.mu.Unlock()
	if err := os.RemoveAll(m.modelDir(id)); err != nil {
		return err
	}
	if !m.anyModel() {
		_ = os.RemoveAll(filepath.Join(m.Dir, "runtime"))
	}
	m.changed()
	return nil
}

func (m *Manager) anyModel() bool {
	for _, c := range catalog {
		if c.ID != VADModel && m.Ready(c.ID) {
			return true
		}
	}
	return false
}
