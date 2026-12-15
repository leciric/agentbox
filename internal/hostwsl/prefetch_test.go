package hostwsl

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"agentbox/internal/image"
)

// fakePrefetch makes startPrefetch run fn instead of image.Prefetch, with a
// URL to download from, until the test ends.
func fakePrefetch(t *testing.T, fn func(ctx context.Context, dir string, report func(done, total int64)) error) {
	t.Helper()
	wasPrefetch, wasURLs := prefetchImage, imagesURLs
	prefetchImage = func(ctx context.Context, _ *http.Client, _ []string, dir string, report func(done, total int64)) error {
		return fn(ctx, dir, report)
	}
	imagesURLs = func() []string { return []string{"https://images.example"} }
	t.Cleanup(func() { prefetchImage, imagesURLs = wasPrefetch, wasURLs })
}

func prefetchDistro(t *testing.T) *Distro {
	return &Distro{Name: DefaultName, Dir: filepath.Join(t.TempDir(), "AgentBox", "wsl")}
}

// Still downloading when the daemon is about to start: the prefetch is
// stopped, keeping what it got, and the daemon is told where it is.
func TestPrefetchHandedOverUnfinished(t *testing.T) {
	d := prefetchDistro(t)
	started := make(chan struct{})
	var stopped bool
	fakePrefetch(t, func(ctx context.Context, dir string, report func(done, total int64)) error {
		if err := os.MkdirAll(filepath.Join(dir, "download-0123456789abcdef"), 0o755); err != nil {
			return err
		}
		report(300<<20, 1000<<20)
		close(started)
		<-ctx.Done()
		stopped = true
		return ctx.Err()
	})
	var log bytes.Buffer
	m := newMeter(&log)
	p := d.startPrefetch(t.Context(), m)
	if p == nil {
		t.Fatal("no prefetch started")
	}
	<-started
	p.handOver(&log)
	if !stopped || !strings.Contains(log.String(), "carries on in the distro") {
		t.Errorf("handOver should stop the prefetch and say the distro carries on (stopped: %v):\n%s", stopped, log.String())
	}
	if !strings.Contains(log.String(), "==> Downloading the base image: 30% (300 of 1000 MB)") {
		t.Errorf("the prefetch's progress should be in the log:\n%s", log.String())
	}
	// The daemon reads it in the distro: the directory as Linux sees it.
	linux, ok := LinuxPath(d.prefetchDir(), d.Name)
	if want := image.PrefetchDirEnv + "=" + linux; !ok || !slices.Contains(d.daemonEnv(), want) {
		t.Errorf("daemonEnv() = %q, want it to have %q", d.daemonEnv(), want)
	}
	p.stop() // again, as init's defer does
}

func TestPrefetchHandedOverDoneOrFailed(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"done", nil, "downloaded and checked"},
		{"failed", errors.New("no image-amd64.json"), "the distro downloads it: no image-amd64.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakePrefetch(t, func(context.Context, string, func(done, total int64)) error { return tc.err })
			var log bytes.Buffer
			p := prefetchDistro(t).startPrefetch(t.Context(), nil)
			<-p.done
			p.handOver(&log)
			if !strings.Contains(log.String(), tc.want) {
				t.Errorf("handOver said %q, want %q", log.String(), tc.want)
			}
		})
	}
}

// AGENTBOX_IMAGES_URL=off: nothing to prefetch, and the daemon isn't told of
// a prefetch that isn't there.
func TestNoPrefetch(t *testing.T) {
	d := prefetchDistro(t)
	if p := d.startPrefetch(t.Context(), nil); p != nil {
		t.Error("a prefetch started with nowhere to download from")
	}
	p := (*prefetch)(nil)
	p.handOver(&bytes.Buffer{})
	p.stop()
	for _, kv := range d.daemonEnv() {
		if strings.HasPrefix(kv, image.PrefetchDirEnv+"=") {
			t.Errorf("daemonEnv() has %q with no prefetch", kv)
		}
	}
}

// Ubuntu and the image report as one line, Ubuntu named first, every
// meterEvery percent.
func TestMeterSumsTheDownloads(t *testing.T) {
	var log bytes.Buffer
	m := newMeter(&log)
	m.set(meterImage, 0, 900<<20)
	m.set(meterUbuntu, 0, 100<<20)
	m.set(meterImage, 5<<20, 900<<20) // under 2%: no line
	m.set(meterImage, 400<<20, 900<<20)
	m.set(meterUbuntu, 100<<20, 100<<20)
	m.set(meterImage, 900<<20, 900<<20)
	want := []string{
		"==> Downloading the base image: 0% (0 of 900 MB)",
		"==> Downloading Ubuntu and the base image: 0% (0 of 1000 MB)",
		"==> Downloading Ubuntu and the base image: 40% (400 of 1000 MB)",
		"==> Downloading Ubuntu and the base image: 50% (500 of 1000 MB)",
		"==> Downloading Ubuntu and the base image: 100% (1000 of 1000 MB)",
	}
	if got := strings.Split(strings.TrimSpace(log.String()), "\n"); !slices.Equal(got, want) {
		t.Errorf("the meter printed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var nothing *meter
	nothing.set(meterUbuntu, 1, 2)
}

// Ubuntu's download reports to the same meter.
func TestUbuntuDownloadReports(t *testing.T) {
	body := bytes.Repeat([]byte("u"), 3<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	t.Setenv("AGENTBOX_WSL_ROOTFS", srv.URL+"/rootfs.tar.gz")
	d := prefetchDistro(t)
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	d.Log = &log
	d.downloads = newMeter(&log)
	if _, err := d.rootfs(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "==> Downloading Ubuntu: 100% (3 of 3 MB)") {
		t.Errorf("Ubuntu's download should report its progress:\n%s", log.String())
	}
}

// Only init prefetches: deleting the distro, there or not, downloads nothing,
// even with an earlier prefetch's folder beside it.
func TestUnregisterDoesntPrefetch(t *testing.T) {
	d := fakeDistro(t)
	if err := os.MkdirAll(filepath.Join(d.prefetchDir(), "download-0123456789abcdef"), 0o755); err != nil {
		t.Fatal(err)
	}
	var ran atomic.Bool
	fakePrefetch(t, func(context.Context, string, func(done, total int64)) error { ran.Store(true); return nil })
	if err := d.Unregister(t.Context()); err == nil || !strings.Contains(err.Error(), "doesn't exist") {
		t.Fatalf("Unregister() = %v", err)
	}
	if ran.Load() {
		t.Error("Unregister started a prefetch")
	}
}
