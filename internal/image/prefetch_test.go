package image_test

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/internal/image"
)

// prefetched is a prefetch from p into a directory of its own, as `agentbox
// wsl init` does on Windows, with the last progress it reported.
func prefetched(t *testing.T, ctx context.Context, p *published) (dir string, done, total int64, err error) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "windows-images")
	err = image.Prefetch(ctx, p.Client(), []string{p.URL}, dir, func(d, tot int64) { done, total = d, tot })
	return dir, done, total, err
}

// Every part the first build needs is on Windows already: it downloads none
// of them again, and the Windows copy is gone once it has them.
func TestDownloadTakesThePrefetchedParts(t *testing.T) {
	defer image.SetHaveZstd(true)()
	p := publish(t, specs(image.PublishedTools()), nil)
	dir, done, total, err := prefetched(t, t.Context(), p)
	if err != nil {
		t.Fatalf("Prefetch() = %v", err)
	}
	z := *manifestOf(t, p).Zstd
	if total != z.Size || done != z.Size {
		t.Errorf("the prefetch reported %d of %d bytes, want all %d", done, total, z.Size)
	}
	if got := asked(p, gzName); len(got) != 0 {
		t.Errorf("the prefetch should take the zstd archive alone: %v", got)
	}
	before := len(p.requested())

	opts := publishedOptions(t, p)
	opts.PrefetchDir = dir
	var log bytes.Buffer
	inc := fakeIncus(t, `  image) [ "$2" = import ] && cp "$3" `+filepath.Join(t.TempDir(), "imported")+` ;;`)
	if err := image.Build(t.Context(), inc.Client, host, opts, &log); err != nil {
		t.Fatalf("Build() = %v\n%s", err, log.String())
	}
	for _, r := range p.requested()[before:] {
		if strings.HasPrefix(r, zstdName+".") {
			t.Errorf("the build downloaded %s again", r)
		}
	}
	if !strings.Contains(log.String(), "from the download begun on Windows") {
		t.Errorf("the log should say where the parts came from:\n%s", log.String())
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the Windows copy should be gone once the distro has it: %v", err)
	}
}

// A prefetch cut off halfway: the build takes what it got and downloads the
// rest, resuming the part it was in the middle of.
func TestDownloadResumesACutOffPrefetch(t *testing.T) {
	defer image.SetHaveZstd(true)()
	p := publish(t, specs(image.PublishedTools()), nil)
	part := zstdName + ".002"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p.setHandle(func(w http.ResponseWriter, r *http.Request, name string) bool {
		if name != part {
			return false
		}
		b := p.files[part]
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b[:len(b)/2])
		w.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
		cancel()
		<-r.Context().Done()
		return true
	})
	dir, _, _, err := prefetched(t, ctx, p)
	if err == nil {
		t.Fatal("a cancelled prefetch should fail")
	}
	p.setHandle(nil)
	before := len(p.requested())

	opts := publishedOptions(t, p)
	opts.PrefetchDir = dir
	name, content := importedAs(t, opts)
	if name != zstdName || !bytes.Equal(content, zstdOf(t, tarball)) {
		t.Errorf("imported %s, %d bytes; want the zstd archive", name, len(content))
	}
	again := p.requested()[before:]
	if want := part + " bytes=" + strconv.Itoa(len(p.files[part])/2) + "-"; !slices.Contains(again, want) {
		t.Errorf("%s should have been resumed from the prefetch: %q", part, again)
	}
	if slices.Contains(again, zstdName+".001") {
		t.Errorf("the part the prefetch finished was downloaded again: %q", again)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the Windows copy should be gone: %v", err)
	}
}

// A distro without zstd still takes the prefetched zstd parts rather than
// download the gzipped archive, and unpacks it for Incus.
func TestDownloadWithoutZstdTakesThePrefetchedZstdArchive(t *testing.T) {
	p := publish(t, specs(image.PublishedTools()), nil)
	dir, _, _, err := prefetched(t, t.Context(), p)
	if err != nil {
		t.Fatalf("Prefetch() = %v", err)
	}
	defer image.SetHaveZstd(false)()
	before := len(p.requested())
	opts := publishedOptions(t, p)
	opts.PrefetchDir = dir
	name, content := importedAs(t, opts)
	if want := strings.TrimSuffix(zstdName, ".zst"); name != want || !bytes.Equal(content, tarball) {
		t.Errorf("imported %s, %d bytes; want %s, the prefetched archive unpacked", name, len(content), want)
	}
	if got := slices.DeleteFunc(p.requested()[before:], func(r string) bool { return !strings.HasPrefix(r, "agentbox-base-") }); len(got) != 0 {
		t.Errorf("nothing of the image should be downloaded again: %v", got)
	}
}

// A prefetched part that turns out wrong is fetched again, never imported.
func TestDownloadRedoesAWrongPrefetchedPart(t *testing.T) {
	defer image.SetHaveZstd(true)()
	p := publish(t, specs(image.PublishedTools()), nil)
	dir, _, _, err := prefetched(t, t.Context(), p)
	if err != nil {
		t.Fatalf("Prefetch() = %v", err)
	}
	z := *manifestOf(t, p).Zstd
	bad := filepath.Join(dir, "download-"+z.SHA256[:16], zstdName+".001")
	b, _ := os.ReadFile(bad)
	if err := os.WriteFile(bad, bytes.ToUpper(b), 0o644); err != nil {
		t.Fatal(err)
	}
	before := len(p.requested())
	opts := publishedOptions(t, p)
	opts.PrefetchDir = dir
	name, content := importedAs(t, opts)
	if name != zstdName || !bytes.Equal(content, zstdOf(t, tarball)) {
		t.Errorf("imported %s, %d bytes; want the zstd archive", name, len(content))
	}
	if again := p.requested()[before:]; !slices.Contains(again, zstdName+".001") {
		t.Errorf("the wrong part should be downloaded again: %q", again)
	}
}

// A build made some other way (here, locally) leaves no prefetch behind.
func TestLocalBuildRemovesAPrefetch(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "windows-images")
	if err := os.MkdirAll(filepath.Join(dir, "download-0123456789abcdef"), 0o755); err != nil {
		t.Fatal(err)
	}
	inc := fakeIncus(t, "")
	var log bytes.Buffer
	if err := image.Build(t.Context(), inc.Client, host, image.Options{PrefetchDir: dir}, &log); err != nil {
		t.Fatalf("Build() = %v\n%s", err, log.String())
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the prefetch should be gone: %v", err)
	}
}

func TestPrefetchWithNowhereToDownloadFrom(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "images")
	if err := image.Prefetch(t.Context(), nil, nil, dir, nil); err == nil {
		t.Error("Prefetch() with no URLs should fail")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("nothing should be made: %v", err)
	}
}
