package image

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/sync/errgroup"
)

// How the published image is downloaded: its parts at the same time, each
// from the first mirror that has it, into a directory of its own under
// DownloadDir that stays when the download fails or the daemon stops, so the
// next build carries on from where this one got to. A part is checked against
// its sum before it is joined, and a part that doesn't match is fetched again
// whole.

// parallelParts is how many parts are downloaded at once. One connection to
// GitHub or the CDN rarely fills a fast line, a few do.
const parallelParts = 4

// partAttempts is how many times a part is tried on each mirror, resuming from
// where the last try stopped, before the next mirror is asked; manifestAttempts
// the same for SHA256SUMS and image-<arch>.json. A connection that drops for a
// moment (WSL's DNS tunnelling does) costs a wait, not the published image.
const (
	partAttempts     = 5
	manifestAttempts = 4
)

// retryDelay is how long to wait before the second try, doubled for each try
// after it up to maxRetryDelay. A variable for the tests.
var retryDelay = 2 * time.Second

const maxRetryDelay = 30 * time.Second

// backoff is how long to wait before try attempt (from 1).
func backoff(attempt int) time.Duration {
	d := retryDelay
	for i := 1; i < attempt && d < maxRetryDelay; i++ {
		d *= 2
	}
	return min(d, maxRetryDelay)
}

// sleep waits d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// stallTimeout is how long a part's download may get nothing before it is
// given up and tried again, resuming: a connection can hang without failing.
// A variable for the tests.
var stallTimeout = time.Minute

// haveZstd says whether this machine, where Incus unpacks the images it
// imports, has the zstd command Incus runs for a .tar.zst. A variable for
// the tests.
var haveZstd = func() bool {
	_, err := exec.LookPath("zstd")
	return err == nil
}

// errNotFound is a mirror answering 404 for a file: no use asking it again.
var errNotFound = errors.New("not found")

// mirrors are the places a published image's files may be fetched from, each
// ending in /image-<version>/, the first preferred.
type mirrors []string

func newMirrors(bases []string) mirrors {
	var m mirrors
	for _, b := range bases {
		m = append(m, strings.TrimRight(b, "/")+"/image-"+Version+"/")
	}
	return m
}

// downloadDir is where the parts of a are kept while they download: named
// after a's sum, so that parts of another image are never taken for its own.
func downloadDir(dir string, a Archive) string {
	return filepath.Join(dir, "download-"+a.SHA256[:16])
}

// cleanDownloads removes what earlier downloads left in dir, keeping keep: the
// parts of another image, and the joined file a download of before parts
// resumed left behind.
func cleanDownloads(dir, keep string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		// agentbox-base-…: a joined image, or one unpacked, that a failed
		// import or a stopped daemon left behind.
		if path != keep && (strings.HasPrefix(e.Name(), "download-") || strings.HasPrefix(e.Name(), "agentbox-base-") || strings.HasPrefix(e.Name(), "updated-") || strings.HasSuffix(e.Name(), ".part")) {
			_ = os.RemoveAll(path)
		}
	}
}

// findManifest gets SHA256SUMS and image-<arch>.json from the first of bases
// that has them. It returns the mirrors to fetch the parts from, the one that
// answered first.
func findManifest(ctx context.Context, client *http.Client, bases []string) (mirrors, Published, map[string]string, error) {
	m := newMirrors(bases)
	if len(m) == 0 {
		return nil, Published{}, nil, errors.New("no published images to download from")
	}
	var errs []error
	for i, url := range m {
		p, sums, err := fetchManifest(ctx, client, url)
		if err == nil {
			// Parts from the mirror that answered first, then from the
			// others: they are checked against the same sums.
			return append(mirrors{url}, append(m[:i:i], m[i+1:]...)...), p, sums, nil
		}
		if ctx.Err() != nil {
			return nil, Published{}, nil, ctx.Err()
		}
		errs = append(errs, err)
	}
	return nil, Published{}, nil, errors.Join(errs...)
}

// fetchArchive downloads a's parts from m into dir, joins them into one file
// and checks it against a's sum. It returns the joined file's path. Parts
// already downloaded, whole or in part, by an earlier try are kept and only
// what they lack is fetched, as are those prefetched has (adopt).
func fetchArchive(ctx context.Context, client *http.Client, m mirrors, dir, prefetched string, a Archive, sums map[string]string, log io.Writer) (string, error) {
	parts := downloadDir(dir, a)
	cleanDownloads(dir, parts)
	if err := os.MkdirAll(parts, 0o755); err != nil {
		return "", err
	}
	adopt(prefetched, parts, a, log)
	if err := fetchParts(ctx, client, m, parts, a, sums, &progress{log: log, total: a.Size}); err != nil {
		return "", err
	}
	path := filepath.Join(dir, a.File)
	if err := join(path, parts, a); err != nil {
		return "", err
	}
	return path, nil
}

// fetchParts downloads a's parts from m into parts, parallelParts at once,
// counting what's there already into prog first.
func fetchParts(ctx context.Context, client *http.Client, m mirrors, parts string, a Archive, sums map[string]string, prog *progress) error {
	var have int64
	for _, pt := range a.Parts {
		if fi, err := os.Stat(filepath.Join(parts, pt.File)); err == nil && fi.Size() <= pt.Size {
			have += fi.Size()
		}
	}
	if have > 0 {
		_, _ = fmt.Fprintf(prog.log, "Resuming the download: %d of %d MB are already here\n", have>>20, a.Size>>20)
		prog.shown = int(have * 100 / a.Size)
		prog.add(have)
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(parallelParts)
	for _, pt := range a.Parts {
		g.Go(func() error {
			return fetchPartFrom(gctx, client, m, filepath.Join(parts, pt.File), pt, sums[pt.File], prog)
		})
	}
	return g.Wait()
}

// fetchPartFrom gets one part into path, from each mirror in turn until one
// gives it whole and with the right sum.
func fetchPartFrom(ctx context.Context, client *http.Client, m mirrors, path string, pt Part, wantSum string, prog *progress) error {
	var errs []error
	for _, base := range m {
		for attempt := range partAttempts {
			if attempt > 0 {
				if err := sleep(ctx, backoff(attempt)); err != nil {
					return err
				}
			}
			err := fetchPart(ctx, client, base+pt.File, path, pt, wantSum, prog)
			if err == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			errs = append(errs, err)
			if errors.Is(err, errNotFound) {
				break
			}
		}
	}
	return errors.Join(errs...)
}

// fetchPart downloads what path lacks of pt from url, appending to it, and
// checks the whole part's sum. A part that turns out wrong is deleted, so the
// next try starts it again.
func fetchPart(ctx context.Context, client *http.Client, url, path string, pt Part, wantSum string, prog *progress) (err error) {
	if wantSum == "" || wantSum != pt.SHA256 {
		return fmt.Errorf("%s doesn't match its SHA256SUMS line", pt.File)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	h := sha256.New()
	have, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if have > pt.Size {
		// Not counted in the progress: fetchArchive skips a part this long.
		have = 0
		h.Reset()
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	if have < pt.Size {
		n, err := fetchRange(ctx, client, url, f, h, have, pt.Size, prog)
		if err != nil {
			return err
		}
		have = n
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSum {
		prog.add(-have)
		_ = os.Remove(path)
		return fmt.Errorf("%s doesn't match its SHA256SUMS line: its sum is %s, not %s", pt.File, got, wantSum)
	}
	return nil
}

// fetchRange appends to f, which holds the first have bytes of a file of size
// bytes, the rest from url, hashing it into h. A server that ignores the range
// sends the whole file, which is then written again from the start. It
// returns how much of the file f holds.
func fetchRange(ctx context.Context, client *http.Client, url string, f *os.File, h hash.Hash, have, size int64, prog *progress) (int64, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := fmt.Errorf("downloading %s: nothing came for %s", url, stallTimeout)
	watchdog := time.AfterFunc(stallTimeout, func() { cancel(stalled) })
	defer watchdog.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return have, err
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := client.Do(req)
	if err != nil {
		if context.Cause(ctx) == stalled {
			return have, stalled
		}
		return have, fmt.Errorf("downloading %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
	case resp.StatusCode == http.StatusOK:
		if have > 0 {
			prog.add(-have)
			have = 0
			h.Reset()
			if err := f.Truncate(0); err != nil {
				return 0, err
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return 0, err
			}
		}
	case resp.StatusCode == http.StatusNotFound:
		return have, fmt.Errorf("downloading %s: %w (404)", url, errNotFound)
	default:
		return have, fmt.Errorf("downloading %s: %s", url, resp.Status)
	}
	// One byte more than the part should have, to tell a longer one.
	body := &watched{r: io.LimitReader(resp.Body, size-have+1), watchdog: watchdog}
	n, err := io.Copy(io.MultiWriter(f, h, prog), body)
	have += n
	if err != nil {
		if context.Cause(ctx) == stalled {
			return have, stalled
		}
		return have, fmt.Errorf("downloading %s: %w", url, err)
	}
	if have != size {
		// A longer file is wrong whatever its start; a shorter one may
		// have been cut off, and the next try resumes it.
		if have > size {
			prog.add(-have)
			_ = f.Truncate(0)
			have = 0
		}
		return have, fmt.Errorf("downloading %s: got %d bytes, not the %d image-<arch>.json says", url, have, size)
	}
	return have, nil
}

// watched pushes its watchdog back whenever something is read.
type watched struct {
	r        io.Reader
	watchdog *time.Timer
}

func (w *watched) Read(b []byte) (int, error) {
	n, err := w.r.Read(b)
	if n > 0 {
		w.watchdog.Reset(stallTimeout)
	}
	return n, err
}

// join writes a's parts, from dir, into path through a .part file, deleting
// each once it is in, and renames it only once the whole has a's sum. dir is
// removed once it is empty.
func join(path, dir string, a Archive) (err error) {
	tmp := path + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer func() {
		_ = out.Close()
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	whole := sha256.New()
	for _, pt := range a.Parts {
		in, err := os.Open(filepath.Join(dir, pt.File))
		if err != nil {
			return err
		}
		_, err = io.Copy(io.MultiWriter(out, whole), in)
		_ = in.Close()
		if err != nil {
			return err
		}
	}
	if got := hex.EncodeToString(whole.Sum(nil)); got != a.SHA256 {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("%s doesn't match its SHA256SUMS line: its sum is %s, not %s", a.File, got, a.SHA256)
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// reuse finds a, or the .tar unzstd made of it, already in dir: left by a
// download whose import or instance failed, which the next build uses rather
// than download and unpack again. A joined file is checked against its sum
// first; an unpacked one is taken on its marker, which unzstd writes only once
// the .tar is whole.
func reuse(dir string, a Archive, log io.Writer) (string, bool) {
	if a.zstd() {
		tar := filepath.Join(dir, strings.TrimSuffix(a.File, ".zst"))
		if b, err := os.ReadFile(tar + markerExt); err == nil && strings.TrimSpace(string(b)) == a.SHA256 {
			if _, err := os.Stat(tar); err == nil {
				_, _ = fmt.Fprintf(log, "Using %s, already downloaded and unpacked\n", filepath.Base(tar))
				return tar, true
			}
		}
	}
	path := filepath.Join(dir, a.File)
	fi, err := os.Stat(path)
	if err != nil || fi.Size() != a.Size {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return "", false
	}
	_, _ = fmt.Fprintf(log, "Using %s, already downloaded and checked\n", a.File)
	return path, true
}

// markerExt is the file next to an unpacked .tar holding the sum of the
// .tar.zst it was unpacked from.
const markerExt = ".sha256"

// unzstd decompresses a .tar.zst into a plain .tar next to it, which Incus
// imports without the zstd command, and removes the .tar.zst. It returns the
// .tar's path. sum is the .tar.zst's, which it writes next to the .tar
// (reuse). The .tar.zst stays, for keepBase.
func unzstd(path, sum string) (_ string, err error) {
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	dec, err := zstd.NewReader(in, zstd.WithDecoderMaxWindow(1<<31))
	if err != nil {
		return "", err
	}
	defer dec.Close()
	tar := strings.TrimSuffix(path, ".zst")
	out, err := os.Create(tar + ".part")
	if err != nil {
		return "", err
	}
	defer func() {
		_ = out.Close()
		if err != nil {
			_ = os.Remove(tar + ".part")
		}
	}()
	if _, err := io.Copy(out, dec); err != nil {
		return "", fmt.Errorf("decompressing %s: %w", filepath.Base(path), err)
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tar+".part", tar); err != nil {
		return "", err
	}
	_ = os.WriteFile(tar+markerExt, []byte(sum+"\n"), 0o644)
	return tar, nil
}

// progress writes a line to the build log at every tenth of the download.
// Parts download at once, so it takes a lock.
type progress struct {
	mu          sync.Mutex
	log         io.Writer
	total, done int64
	shown       int
	// report, when set, is told every change, under the lock.
	report func(done, total int64)
}

func (p *progress) Write(b []byte) (int, error) {
	p.add(int64(len(b)))
	return len(b), nil
}

// add counts n more bytes, or takes -n back for bytes thrown away.
func (p *progress) add(n int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done += n
	if p.report != nil {
		p.report(p.done, p.total)
	}
	if p.total > 0 {
		if pct := int(p.done * 100 / p.total); pct/progressEvery > p.shown/progressEvery && pct <= 100 {
			p.shown = pct
			_, _ = fmt.Fprintf(p.log, "%d%% of %d MB\n", pct/progressEvery*progressEvery, p.total>>20)
		}
	}
}
