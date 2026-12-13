package image

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// Prefetching: on a first Windows install the app's `agentbox wsl init`
// downloads the published image's parts to Windows' own disk while it makes
// the distro (internal/hostwsl), so that the daemon's first build finds them
// there instead of starting the download only once the distro is up. They
// are the same parts, in the same download-<sum> directory, that a download
// keeps to resume from, and the daemon's download takes them in (adopt) and
// checks them as it does its own.

// PrefetchDirEnv names, to the daemon, the directory a prefetch went into, as
// the daemon sees it (Options.PrefetchDir): on Windows,
// %LOCALAPPDATA%\AgentBox\images through /mnt/c.
const PrefetchDirEnv = "AGENTBOX_IMAGE_PREFETCH_DIR"

// PrefetchDir is the directory PrefetchDirEnv names, or "".
func PrefetchDir() string { return os.Getenv(PrefetchDirEnv) }

// Prefetch downloads the parts of the published image for this version and
// architecture from the first of bases that has it into dir, each checked
// against SHA256SUMS, resuming what an earlier prefetch left, and leaves
// them there unjoined for a download on the machine the image is for to take
// (Options.PrefetchDir). It takes the zstd archive when there is one, as the
// daemon then does. report, when set, is told how many bytes of how many are
// in at every change. A prefetch that fails or is cancelled keeps what it got.
func Prefetch(ctx context.Context, client *http.Client, bases []string, dir string, report func(done, total int64)) error {
	if client == nil {
		client = http.DefaultClient
	}
	m, p, sums, err := findManifest(ctx, client, bases)
	if err != nil {
		return err
	}
	a := p.pick(true)
	parts := downloadDir(dir, a)
	// Another version's parts, from an install that never finished.
	cleanDownloads(dir, parts)
	if err := os.MkdirAll(parts, 0o755); err != nil {
		return err
	}
	return fetchParts(ctx, client, m, parts, a, sums, &progress{log: io.Discard, total: a.Size, report: report})
}

// hasPrefetched says whether prefetched has parts of a.
func hasPrefetched(prefetched string, a *Archive) bool {
	if prefetched == "" || a == nil {
		return false
	}
	entries, err := os.ReadDir(downloadDir(prefetched, *a))
	return err == nil && len(entries) > 0
}

// adopt takes into parts, a's download directory, the parts of a prefetched
// has where parts has less of them, whole or not, and then removes
// prefetched's copy, and prefetched itself once it is empty. prefetched is
// on another file system, Windows' through /mnt, so each part is copied.
// What's taken is no more trusted than a part kept from an earlier try:
// fetchPart checks its sum, resuming one that is short and fetching again
// one that is wrong. A part that can't be copied is downloaded instead, and
// prefetched's copy then stays.
func adopt(prefetched, parts string, a Archive, log io.Writer) {
	if prefetched == "" {
		return
	}
	src := downloadDir(prefetched, a)
	if _, err := os.Stat(src); err != nil {
		return
	}
	var took int64
	failed := false
	for _, pt := range a.Parts {
		from := filepath.Join(src, pt.File)
		fi, err := os.Stat(from)
		if err != nil || fi.Size() > pt.Size {
			continue
		}
		to := filepath.Join(parts, pt.File)
		if have, err := os.Stat(to); err == nil && have.Size() >= fi.Size() && have.Size() <= pt.Size {
			continue
		}
		if err := copyFile(from, to); err != nil {
			_, _ = fmt.Fprintf(log, "note: couldn't take %s from %s: %v\n", pt.File, prefetched, err)
			failed = true
			continue
		}
		took += fi.Size()
	}
	if took > 0 {
		_, _ = fmt.Fprintf(log, "Took %d of %d MB from the download begun on Windows (%s)\n", took>>20, a.Size>>20, prefetched)
	}
	if !failed {
		dropPrefetched(prefetched)
	}
}

// dropPrefetched removes what prefetches left in prefetched, and prefetched
// itself once it is empty.
func dropPrefetched(prefetched string) {
	if prefetched == "" {
		return
	}
	cleanDownloads(prefetched, "")
	_ = os.Remove(prefetched) // only if empty
}

// copyFile copies from into to through a .part file, so that a copy cut off
// never passes for a part downloaded in part.
func copyFile(from, to string) (err error) {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp := to + ".part"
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
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, to)
}
