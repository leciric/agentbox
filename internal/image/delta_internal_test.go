package image

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

type entry struct {
	name    string
	content []byte
	link    string // a symlink to it, when set
	dir     bool
	mtime   int64
}

func tarOf(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.content)), Typeflag: tar.TypeReg, ModTime: time.Unix(1_700_000_000+e.mtime, 0), Format: tar.FormatPAX}
		switch {
		case e.dir:
			hdr.Typeflag, hdr.Size, hdr.Mode = tar.TypeDir, 0, 0o755
		case e.link != "":
			hdr.Typeflag, hdr.Size, hdr.Linkname = tar.TypeSymlink, 0, e.link
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag == tar.TypeReg {
			if _, err := tw.Write(e.content); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// noise is n bytes that don't compress, the same for the same seed.
func noise(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, seed))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// oldAndNew are two images, the second the first moved on: a file the same
// but for its time, one renamed, one changed, one new, a long name, a link.
func oldAndNew(t *testing.T) (old, new []byte) {
	long := "rootfs/usr/lib/" + strings.Repeat("a-long-directory-name/", 8) + "file"
	old = tarOf(t,
		entry{name: "metadata.yaml", content: []byte("architecture: x86_64\ncreation_date: 1\n")},
		entry{name: "rootfs/", dir: true},
		entry{name: "rootfs/usr/bin/go", content: noise(1, 300<<10)},
		entry{name: "rootfs/usr/bin/node", content: noise(2, 200<<10)},
		entry{name: "rootfs/etc/os-release", content: noise(3, 500)},
		entry{name: "rootfs/usr/lib/libold.so", content: noise(4, 100<<10)},
		entry{name: long, content: noise(5, 4000)},
		entry{name: "rootfs/var/log/tiny", content: []byte("x")},
	)
	new = tarOf(t,
		entry{name: "metadata.yaml", content: []byte("architecture: x86_64\ncreation_date: 2\n")},
		entry{name: "rootfs/", dir: true},
		entry{name: "rootfs/usr/bin/go", content: noise(1, 300<<10), mtime: 99},
		entry{name: "rootfs/usr/local/bin/node", content: noise(2, 200<<10)},
		entry{name: "rootfs/usr/bin/node", link: "/usr/local/bin/node"},
		entry{name: "rootfs/etc/os-release", content: noise(30, 500)},
		entry{name: "rootfs/usr/lib/libnew.so", content: noise(6, 50<<10)},
		entry{name: long, content: noise(5, 4000)},
		entry{name: "rootfs/etc/copy-of-go", content: noise(1, 300<<10)},
		entry{name: "rootfs/var/log/tiny", content: []byte("y")},
	)
	return old, new
}

func deltaOf(t *testing.T, old, new []byte) ([]byte, deltaResult) {
	t.Helper()
	var d bytes.Buffer
	res, err := writeDelta(bytes.NewReader(old), bytes.NewReader(new), &d, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d.Bytes(), res
}

func TestDeltaRebuildsTheNewTarball(t *testing.T) {
	old, new := oldAndNew(t)
	d, res := deltaOf(t, old, new)
	if res.TarSize != int64(len(new)) || res.TarSHA256 != sha256Hex(new) || res.FromTarSHA256 != sha256Hex(old) {
		t.Errorf("writeDelta() = %+v, not the tarballs' sizes and sums", res)
	}
	// go (twice: renamed copies are one file), node and the long name.
	if res.Refs != 4 || res.RefBytes != 2*(300<<10)+200<<10+4000 {
		t.Errorf("writeDelta() left out %d files, %d bytes", res.Refs, res.RefBytes)
	}
	if len(d) > 60<<10 {
		t.Errorf("the delta is %d bytes: it should hold little more than what changed", len(d))
	}
	var out bytes.Buffer
	if err := applyDelta(bytes.NewReader(old), bytes.NewReader(d), &out, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), new) {
		t.Errorf("applyDelta() made %d bytes, not the new tarball's %d", out.Len(), len(new))
	}
}

// Files come from wherever the old image has them, not where the delta's was.
func TestDeltaAppliesToAnyImageWithItsFiles(t *testing.T) {
	old, new := oldAndNew(t)
	d, _ := deltaOf(t, old, new)
	other := tarOf(t,
		entry{name: "elsewhere/node", content: noise(2, 200<<10)},
		entry{name: "x/" + strings.Repeat("b", 120), content: noise(5, 4000)},
		entry{name: "go-binary", content: noise(1, 300<<10)},
	)
	var out bytes.Buffer
	if err := applyDelta(bytes.NewReader(other), bytes.NewReader(d), &out, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), new) {
		t.Error("applyDelta() didn't make the new tarball from another with its files")
	}
}

func TestDeltaNeedsTheFilesItNames(t *testing.T) {
	old, new := oldAndNew(t)
	d, _ := deltaOf(t, old, new)
	lacking := tarOf(t, entry{name: "rootfs/usr/bin/go", content: noise(1, 300<<10)})
	err := applyDelta(bytes.NewReader(lacking), bytes.NewReader(d), &bytes.Buffer{}, t.TempDir())
	if !errors.Is(err, errBaseLacks) {
		t.Errorf("applyDelta() = %v, want errBaseLacks", err)
	}
	if err := applyDelta(bytes.NewReader(old), strings.NewReader("not a delta"), &bytes.Buffer{}, t.TempDir()); err == nil {
		t.Error("applyDelta() took something that isn't a delta")
	}
}

// publishedDir writes an image as CI publishes it into dir: the zstd archive
// of tarball in parts, image-<arch>.json for version, and SHA256SUMS.
func publishedDir(t *testing.T, dir, version string, tarball []byte) Published {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	enc, _ := zstd.NewWriter(nil)
	src := filepath.Join(dir, "whole")
	if err := os.WriteFile(src, enc.EncodeAll(tarball, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = enc.Close()
	file := imageFile(runtime.GOARCH, ".tar.zst")
	parts, err := splitFile(src, filepath.Join(dir, file), 100<<10)
	if err != nil {
		t.Fatal(err)
	}
	a := Archive{File: file, Parts: parts}
	var sums strings.Builder
	whole := sha256.New()
	for _, pt := range parts {
		b, _ := os.ReadFile(filepath.Join(dir, pt.File))
		whole.Write(b)
		a.Size += int64(len(b))
		sums.WriteString(pt.SHA256 + "  " + pt.File + "\n")
	}
	a.SHA256 = hex.EncodeToString(whole.Sum(nil))
	p := Published{Version: version, Arch: runtime.GOARCH, Archive: a}
	manifest, _ := json.Marshal(p)
	name := manifestFile(runtime.GOARCH)
	sums.WriteString(sha256Hex(manifest) + "  " + name + "\n")
	_ = os.WriteFile(filepath.Join(dir, name), manifest, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0o644)
	return p
}

// serve serves dir as image-<Version>/, recording what is asked for.
func serve(t *testing.T, dir string) (*httptest.Server, func() []string) {
	var mu sync.Mutex
	var asked []string
	fs := http.StripPrefix("/image-"+Version+"/", http.FileServer(http.Dir(dir)))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, filepath.Base(r.URL.Path))
		mu.Unlock()
		fs.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(asked) }
}

const previous = "2000.01.01.1"

// withDelta publishes old as the previous version and new as this one, with
// MakeDelta's delta, and returns where new is served and the download
// directory, with old kept in it as a machine keeps its base.
func withDelta(t *testing.T, old, new []byte) (srv *httptest.Server, asked func() []string, downloads string, log *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	prev := publishedDir(t, filepath.Join(root, "prev"), previous, old)
	publishedDir(t, filepath.Join(root, "new"), Version, new)
	log = &bytes.Buffer{}
	if err := MakeDelta(t.Context(), filepath.Join(root, "new"), filepath.Join(root, "prev"), log); err != nil {
		t.Fatalf("MakeDelta() = %v\n%s", err, log)
	}
	srv, asked = serve(t, filepath.Join(root, "new"))

	downloads = filepath.Join(root, "images")
	_ = os.MkdirAll(downloads, 0o755)
	var whole []byte
	for _, pt := range prev.Parts {
		b, _ := os.ReadFile(filepath.Join(root, "prev", pt.File))
		whole = append(whole, b...)
	}
	kept := filepath.Join(downloads, prev.File)
	_ = os.WriteFile(kept, whole, 0o644)
	keepBase(downloads, kept, prev)
	return srv, asked, downloads, log
}

func unzstdBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec, _ := zstd.NewReader(nil)
	defer dec.Close()
	out, err := dec.DecodeAll(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMakeDeltaPublishesADelta(t *testing.T) {
	old, new := oldAndNew(t)
	root := t.TempDir()
	publishedDir(t, filepath.Join(root, "prev"), previous, old)
	before := publishedDir(t, filepath.Join(root, "new"), Version, new)
	var log bytes.Buffer
	if err := MakeDelta(t.Context(), filepath.Join(root, "new"), filepath.Join(root, "prev"), &log); err != nil {
		t.Fatalf("MakeDelta() = %v\n%s", err, log.String())
	}
	p, sums, err := readPublished(filepath.Join(root, "new"))
	if err != nil {
		t.Fatal(err)
	}
	d := p.Delta
	if d == nil || d.From != previous || d.FromTarSHA256 != sha256Hex(old) || d.TarSHA256 != sha256Hex(new) || d.TarSize != int64(len(new)) {
		t.Fatalf("image-<arch>.json has delta %+v", d)
	}
	if !slices.Equal(p.Archive.Parts, before.Parts) {
		t.Error("the image's own entry changed")
	}
	if d.File != deltaFile(runtime.GOARCH) || d.Size >= p.Size/2 {
		t.Errorf("the delta is %s, %d bytes, of an image of %d", d.File, d.Size, p.Size)
	}
	for _, pt := range d.Parts {
		if sums[pt.File] != pt.SHA256 {
			t.Errorf("SHA256SUMS has no line for %s", pt.File)
		}
	}
	if err := checkArchive("image.json", d.Archive, sums); err != nil {
		t.Error(err)
	}
	// Made again, as a workflow run again does, it replaces itself.
	if err := MakeDelta(t.Context(), filepath.Join(root, "new"), filepath.Join(root, "prev"), &log); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "new", "SHA256SUMS"))
	if n := strings.Count(string(b), d.Parts[0].File); n != 1 {
		t.Errorf("SHA256SUMS has %d lines for %s:\n%s", n, d.Parts[0].File, b)
	}
}

func TestDownloadUpdatesFromTheImageHere(t *testing.T) {
	defer SetHaveZstd(true)()
	old, new := oldAndNew(t)
	srv, asked, downloads, _ := withDelta(t, old, new)
	var log bytes.Buffer
	path, p, err := download(t.Context(), srv.Client(), []string{srv.URL}, downloads, "", &log)
	if err != nil {
		t.Fatalf("download() = %v\n%s", err, log.String())
	}
	if p.Delta == nil || p.Delta.From != previous {
		t.Fatalf("image-<arch>.json has no delta from %s: %+v", previous, p.Delta)
	}
	if path != updatedFile(downloads) || !bytes.Equal(unzstdBytes(t, path), new) {
		t.Errorf("download() = %s, not the new image made from the one here", path)
	}
	for _, f := range asked() {
		if strings.HasPrefix(f, p.File+".") {
			t.Errorf("the whole image was downloaded too: %s", f)
		}
	}
	if !strings.Contains(log.String(), "==> Updating base image "+Version+" from "+previous+": ") {
		t.Errorf("the log doesn't say it updates:\n%s", log.String())
	}

	// Once Incus has it, it is kept as the next update's base.
	keepBase(downloads, path, p)
	k, ok := readKeptBase(downloads)
	if !ok || k.Version != Version || k.TarSHA256 != sha256Hex(new) || !bytes.Equal(unzstdBytes(t, keptBasePath(downloads)), new) {
		t.Errorf("kept %+v, %v; want the new image", k, ok)
	}
	if entries, _ := os.ReadDir(downloads); len(entries) != 2 {
		t.Errorf("the download directory should hold the kept image alone, has %v", entries)
	}
}

func TestDownloadUpdatesWithoutZstd(t *testing.T) {
	defer SetHaveZstd(false)()
	old, new := oldAndNew(t)
	srv, _, downloads, _ := withDelta(t, old, new)
	var log bytes.Buffer
	path, p, err := download(t.Context(), srv.Client(), []string{srv.URL}, downloads, "", &log)
	if err != nil {
		t.Fatalf("download() = %v\n%s", err, log.String())
	}
	b, _ := os.ReadFile(path)
	if !strings.HasSuffix(path, ".tar") || !bytes.Equal(b, new) {
		t.Errorf("download() = %s; want the new tarball, unpacked for Incus", path)
	}
	keepBase(downloads, path, p)
	if _, err := os.Stat(path); err == nil {
		t.Error("the unpacked tarball should go once Incus has it")
	}
	if !bytes.Equal(unzstdBytes(t, keptBasePath(downloads)), new) {
		t.Error("the new image isn't kept compressed")
	}
}

func TestDownloadFallsBackToTheWholeImage(t *testing.T) {
	defer SetHaveZstd(true)()
	old, new := oldAndNew(t)
	for name, spoil := range map[string]func(dir string){
		"another version kept": func(dir string) {
			_ = os.WriteFile(keptBaseInfo(dir), []byte(`{"version":"1999.01.01.1"}`), 0o644)
		},
		"nothing kept": func(dir string) {
			_ = os.Remove(keptBasePath(dir))
		},
		"the kept image lacks files": func(dir string) {
			enc, _ := zstd.NewWriter(nil)
			_ = os.WriteFile(keptBasePath(dir), enc.EncodeAll(tarOf(t, entry{name: "a", content: noise(9, 1000)}), nil), 0o644)
		},
		"the kept image is broken": func(dir string) {
			_ = os.WriteFile(keptBasePath(dir), []byte("not zstd"), 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, asked, downloads, _ := withDelta(t, old, new)
			spoil(downloads)
			var log bytes.Buffer
			path, p, err := download(t.Context(), srv.Client(), []string{srv.URL}, downloads, "", &log)
			if err != nil {
				t.Fatalf("download() = %v\n%s", err, log.String())
			}
			if path != filepath.Join(downloads, p.File) || !bytes.Equal(unzstdBytes(t, path), new) {
				t.Errorf("download() = %s; want the whole image", path)
			}
			gotWhole := false
			for _, f := range asked() {
				gotWhole = gotWhole || strings.HasPrefix(f, p.File+".")
			}
			if !gotWhole {
				t.Errorf("the whole image wasn't downloaded: %v", asked())
			}
			if _, err := os.Stat(updatedFile(downloads) + ".part"); err == nil {
				t.Error("a half-made image was left behind")
			}
		})
	}
}

// A delta that doesn't rebuild the image it says is caught by its sum.
func TestDownloadChecksWhatTheDeltaMakes(t *testing.T) {
	defer SetHaveZstd(true)()
	old, new := oldAndNew(t)
	_, _, downloads, _ := withDelta(t, old, new)
	other := bytes.Clone(new)
	other[len(other)-1] = 1
	d := Delta{From: previous, TarSize: int64(len(new)), TarSHA256: sha256Hex(other)}
	var raw bytes.Buffer
	if _, err := writeDelta(bytes.NewReader(old), bytes.NewReader(new), &raw, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	enc, _ := zstd.NewWriter(nil)
	deltaPath := filepath.Join(downloads, "delta")
	_ = os.WriteFile(deltaPath, enc.EncodeAll(raw.Bytes(), nil), 0o644)
	if _, err := rebuild(downloads, deltaPath, d, false); err == nil || !strings.Contains(err.Error(), "not the") {
		t.Errorf("rebuild() = %v, want a sum that doesn't match", err)
	}
	if _, ok := reuseUpdated(downloads, d, false); ok {
		t.Error("an image that didn't check out is reused")
	}
}

func TestMakeDeltaLeavesOutADeltaNoSmallerThanTheImage(t *testing.T) {
	root := t.TempDir()
	publishedDir(t, filepath.Join(root, "prev"), previous, tarOf(t, entry{name: "a", content: noise(1, 200<<10)}))
	publishedDir(t, filepath.Join(root, "new"), Version, tarOf(t, entry{name: "a", content: noise(2, 200<<10)}))
	var log bytes.Buffer
	if err := MakeDelta(t.Context(), filepath.Join(root, "new"), filepath.Join(root, "prev"), &log); err != nil {
		t.Fatal(err)
	}
	p, _, err := readPublished(filepath.Join(root, "new"))
	if err != nil || p.Delta != nil {
		t.Errorf("readPublished() = %+v, %v; want no delta", p.Delta, err)
	}
	if !strings.Contains(log.String(), "Not publishing it") {
		t.Errorf("the log doesn't say why:\n%s", log.String())
	}
}
