package portable

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewerSchemaErrorMessage(t *testing.T) {
	t.Parallel()
	msg := (&NewerSchemaError{Schema: Schema + 1, App: "9.0.0"}).Error()
	if !strings.Contains(msg, "9.0.0") || !strings.Contains(msg, "update AgentBox") {
		t.Errorf("message = %q", msg)
	}
}

func TestEntryPathAndEntries(t *testing.T) {
	t.Parallel()
	if got := EntryPath("", "logins", ".json"); got != "installation/logins.json" {
		t.Errorf("installation path = %q", got)
	}
	if got := EntryPath("web", "notes", ".md"); got != "projects/web/notes.md" {
		t.Errorf("project path = %q", got)
	}
	w, err := NewWriter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Discard()
	if len(w.Entries()) != 0 {
		t.Error("a new writer has entries")
	}
	if _, err := w.AddJSON(Entry{ID: "a", Kind: "notes", Project: "p"}, 1); err != nil {
		t.Fatal(err)
	}
	if got := w.Entries(); len(got) != 1 || got[0].ID != "a" || got[0].SHA256 == "" {
		t.Errorf("entries = %+v", got)
	}
}

func TestExtractAndMissingEntries(t *testing.T) {
	t.Parallel()
	path := write(t, "", func(w *Writer) {
		_, _ = w.Add(Entry{ID: "b", Kind: "bundle", Path: "agent/repo.bundle"}, "", func(out io.Writer) error {
			_, err := out.Write([]byte("raw bytes"))
			return err
		})
	})
	r, err := Open(path, "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	dst := filepath.Join(t.TempDir(), "out.bin")
	if err := r.Extract("b", dst); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "raw bytes" {
		t.Errorf("extracted %q", got)
	}
	if err := r.Extract("b", filepath.Join(t.TempDir(), "no", "dir", "x")); err == nil {
		t.Error("extracted into a directory that isn't there")
	}
	if _, err := r.Open("nope"); err == nil || !strings.Contains(err.Error(), "no nope") {
		t.Errorf("Open(missing) = %v", err)
	}
	if err := r.Extract("nope", dst); err == nil {
		t.Error("extracted an entry that isn't listed")
	}
	var v string
	if err := r.DecodeJSON("nope", &v); err == nil {
		t.Error("decoded an entry that isn't listed")
	}
	// A listing whose file the zip doesn't hold.
	r.Manifest.Entries = append(r.Manifest.Entries, Entry{ID: "ghost", Path: "ghost.json"})
	if _, err := r.Open("ghost"); err == nil || !strings.Contains(err.Error(), "doesn't hold") {
		t.Errorf("Open(ghost) = %v", err)
	}
}

func TestDecodeJSONRejectsBadContent(t *testing.T) {
	t.Parallel()
	path := write(t, "", func(w *Writer) {
		_, _ = w.AddJSON(Entry{ID: "a", Kind: "k"}, map[string]int{"n": 1})
	})
	r, err := Open(path, "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var s string // a JSON object isn't a string
	if err := r.DecodeJSON("a", &s); err == nil || !strings.Contains(err.Error(), "reading a") {
		t.Errorf("wrong shape: %v", err)
	}
	var m map[string]json.Number
	if err := r.DecodeJSON("a", &m); err != nil || m["n"] != "1" {
		t.Errorf("numbers: %v, %v", m, err)
	}
}

func TestEncryptedDamage(t *testing.T) {
	t.Parallel()
	path := write(t, "pw", func(w *Writer) {
		_, _ = w.AddJSON(Entry{ID: "a", Kind: "k"}, strings.Repeat("x", 4096))
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := Encrypted(path); err != nil || !ok {
		t.Fatalf("Encrypted = %v, %v", ok, err)
	}
	tmp := t.TempDir()
	// Cut in the body: the header decrypts, the payload doesn't finish.
	cut := filepath.Join(t.TempDir(), "cut")
	_ = os.WriteFile(cut, data[:len(data)-40], 0o600)
	if _, err := Open(cut, "pw", tmp); err == nil {
		t.Error("a truncated encrypted export opened")
	}
	// A flipped byte in the body fails its MAC.
	flip := append([]byte(nil), data...)
	flip[len(flip)-5] ^= 0xff
	bad := filepath.Join(t.TempDir(), "flip")
	_ = os.WriteFile(bad, flip, 0o600)
	if _, err := Open(bad, "pw", tmp); err == nil {
		t.Error("a corrupted encrypted export opened")
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("failed opens left %d files behind", len(left))
	}
	// A header with nothing after it.
	head := filepath.Join(t.TempDir(), "head")
	_ = os.WriteFile(head, data[:len(ageHeader)], 0o600)
	if _, err := Open(head, "pw", tmp); err == nil {
		t.Error("a bare header opened")
	}
}

func TestEncryptedOnOddFiles(t *testing.T) {
	t.Parallel()
	if _, err := Encrypted(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing file was checked")
	}
	short := filepath.Join(t.TempDir(), "short")
	_ = os.WriteFile(short, []byte("x"), 0o600)
	if _, err := Encrypted(short); !errors.Is(err, ErrNotExport) {
		t.Errorf("a file shorter than the header: %v", err)
	}
	if _, err := Open(filepath.Join(t.TempDir(), "missing"), "", t.TempDir()); err == nil {
		t.Error("a missing file opened")
	}
}

func TestOpenRefusesMalformedManifests(t *testing.T) {
	t.Parallel()
	// A zip with no manifest at all.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("other.txt")
	_, _ = f.Write([]byte("x"))
	_ = zw.Close()
	p := filepath.Join(t.TempDir(), "nomanifest.zip")
	_ = os.WriteFile(p, buf.Bytes(), 0o600)
	if _, err := Open(p, "", t.TempDir()); !errors.Is(err, ErrNotExport) {
		t.Errorf("no manifest: %v", err)
	}
	// A manifest that isn't JSON.
	buf.Reset()
	zw = zip.NewWriter(&buf)
	f, _ = zw.Create(manifestName)
	_, _ = f.Write([]byte("{not json"))
	_ = zw.Close()
	p = filepath.Join(t.TempDir(), "badjson.zip")
	_ = os.WriteFile(p, buf.Bytes(), 0o600)
	if _, err := Open(p, "", t.TempDir()); !errors.Is(err, ErrNotExport) {
		t.Errorf("bad manifest: %v", err)
	}
}

type failWriter struct{ after int }

func (f *failWriter) Write(p []byte) (int, error) {
	if f.after -= len(p); f.after < 0 {
		return 0, errors.New("disk full")
	}
	return len(p), nil
}

func TestFinishReportsWriteErrorsAndCleansUp(t *testing.T) {
	t.Parallel()
	for _, pass := range []string{"", "pw"} {
		dir := t.TempDir()
		w, err := NewWriter(dir)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.AddJSON(Entry{ID: "a", Kind: "k"}, strings.Repeat("y", 1<<16))
		if _, err := w.Finish(&failWriter{after: 10}, "1", pass); err == nil {
			t.Errorf("passphrase %q: a full disk wasn't reported", pass)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("passphrase %q: the staging area kept %d files", pass, len(left))
		}
	}
}

func TestAddFailureIsReported(t *testing.T) {
	t.Parallel()
	w, err := NewWriter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Discard()
	boom := errors.New("boom")
	if _, err := w.Add(Entry{ID: "a", Kind: "k", Path: "a.bin"}, "", func(io.Writer) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("Add = %v", err)
	}
}
