package hostwsl

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"agentbox/internal/image"
)

// The base image's prefetch: on a first install, `agentbox wsl init` downloads
// the published image's parts to %LOCALAPPDATA%\AgentBox\images while it makes
// the distro, and the daemon's first build takes them from there through
// /mnt/c (image.Prefetch, image.PrefetchDirEnv) instead of starting the
// download only once the distro is up. The two downloads, Ubuntu's and the
// image's, report as one (meter). A prefetch that fails, or that init stops
// before the daemon starts, costs nothing: the daemon downloads what's
// missing, resuming the parts it was in the middle of.

// prefetchImage and imagesURLs are image's, variables for the tests.
var (
	prefetchImage = image.Prefetch
	imagesURLs    = image.ImagesURLs
)

// prefetchDir is %LOCALAPPDATA%\AgentBox\images, beside the distro's
// directory, as the install ID is.
func (d *Distro) prefetchDir() string {
	if d.Dir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(d.Dir), "images")
}

// hasPrefetch says whether an earlier init left a prefetch to carry on.
func (d *Distro) hasPrefetch() bool {
	dir := d.prefetchDir()
	if dir == "" {
		return false
	}
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}

// prefetch is the image's download under way while init makes the distro.
type prefetch struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// startPrefetch starts downloading the published image into prefetchDir,
// its progress going to m. Nil when there's nothing to download from.
func (d *Distro) startPrefetch(ctx context.Context, m *meter) *prefetch {
	urls, dir := imagesURLs(), d.prefetchDir()
	if len(urls) == 0 || dir == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &prefetch{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		p.err = prefetchImage(ctx, nil, urls, dir, func(done, total int64) { m.set(meterImage, done, total) })
	}()
	return p
}

// handOver stops the prefetch, unless it's done, as the daemon is about to
// start and take it over, and says how far it got.
func (p *prefetch) handOver(log io.Writer) {
	if p == nil {
		return
	}
	select {
	case <-p.done:
	default:
		p.cancel()
		<-p.done
		_, _ = fmt.Fprintln(log, "==> The base image's download carries on in the distro, from where it got to")
		return
	}
	if p.err != nil {
		_, _ = fmt.Fprintf(log, "note: downloading the base image on Windows failed, so the distro downloads it: %v\n", p.err)
		return
	}
	_, _ = fmt.Fprintln(log, "==> The base image is downloaded and checked: the distro takes it from Windows")
}

// stop stops the prefetch, if it's still going: init failed or returned.
func (p *prefetch) stop() {
	if p != nil {
		p.cancel()
		<-p.done
	}
}

// The downloads a meter counts, in the order it names them.
const (
	meterUbuntu = "Ubuntu"
	meterImage  = "the base image"
)

// meterEvery is how often, in percent, a meter prints a line.
const meterEvery = 2

// meter is one progress line for the downloads init runs at once: a line,
// every meterEvery percent of their sum, like
//
//	==> Downloading Ubuntu and the base image: 34% (520 of 1530 MB)
//
// which the app's first-run card shows as one bar (lib/firstRun's
// downloadProgress). A download's total counts once it is known.
type meter struct {
	mu    sync.Mutex
	log   io.Writer
	names []string
	done  map[string]int64
	total map[string]int64
	shown int // the percent last printed, -1 for none
	label string
}

func newMeter(log io.Writer) *meter {
	return &meter{log: log, done: map[string]int64{}, total: map[string]int64{}, shown: -1}
}

// set records that name has done bytes of total. A nil meter does nothing.
func (m *meter) set(name string, done, total int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.total[name]; !ok {
		// Ubuntu first, whichever started first.
		if name == meterUbuntu {
			m.names = append([]string{name}, m.names...)
		} else {
			m.names = append(m.names, name)
		}
	}
	m.done[name], m.total[name] = done, total
	var sum, all int64
	for _, n := range m.names {
		sum += m.done[n]
		all += m.total[n]
	}
	if all <= 0 || m.log == nil {
		return
	}
	pct := int(min(sum, all) * 100 / all)
	label := strings.Join(m.names, " and ")
	if label == m.label && pct/meterEvery == m.shown/meterEvery {
		return
	}
	m.label, m.shown = label, pct
	_, _ = fmt.Fprintf(m.log, "==> Downloading %s: %d%% (%d of %d MB)\n", label, pct, sum>>20, all>>20)
}

// counting tells m how much of name's total has gone through it.
type counting struct {
	m     *meter
	name  string
	n     int64
	total int64
}

func (c *counting) Write(b []byte) (int, error) {
	c.n += int64(len(b))
	c.m.set(c.name, c.n, c.total)
	return len(b), nil
}
