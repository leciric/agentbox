package image_test

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"agentbox/internal/image"
)

// Incus with neither a storage pool nor incusbr0: `incus storage show` and
// `incus network show` fail, as they do for one that isn't there.
const noPoolNoBridge = `  storage) [ "$2" = show ] && exit 1 ;;
  network) [ "$2" = show ] && exit 1 ;;
`

// A Windows install whose host setup stopped before "Default profile
// devices": no pool, no bridge, a default profile with nothing on it. The
// build makes them the way host setup does, before it creates anything.
func TestBuildMakesWhatHostSetupLeftOut(t *testing.T) {
	inc := fakeIncus(t, noPoolNoBridge)
	inc.setProfile(t, `{"devices":{}}`)
	var log bytes.Buffer
	if err := image.Build(t.Context(), inc.Client, host, image.Options{}, &log); err != nil {
		t.Fatalf("Build() = %v\n%s", err, log.String())
	}
	pool := inc.ran(t, "storage|create|default|dir|")
	root := inc.ran(t, "profile|device|add|default|root|disk|path=/|pool=default|")
	bridge := inc.ran(t, "network|create|incusbr0|ipv4.address=auto|ipv4.nat=true|ipv6.address=none|")
	eth0 := inc.ran(t, "profile|device|add|default|eth0|nic|network=incusbr0|name=eth0|")
	created := inc.ran(t, "init|"+image.Source+"|agentbox-base-next")
	if pool >= root || root >= created || bridge >= eth0 || eth0 >= created {
		t.Errorf("the host should be set up before the image is created:\n%s", strings.Join(inc.commands(t), "\n"))
	}
	for _, want := range []string{"Incus has no storage pool", "no root disk", "Incus has no incusbr0", "no network device"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log should say %q:\n%s", want, log.String())
		}
	}
}

// One host setup finished touches nothing.
func TestBuildLeavesASetUpHostAlone(t *testing.T) {
	inc := fakeIncus(t, "")
	if err := image.Build(t.Context(), inc.Client, host, image.Options{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	inc.neverRan(t, "storage|create")
	inc.neverRan(t, "network|create")
	inc.neverRan(t, "profile|device|add")
}

// A root disk on a pool that's gone gets the pool back, under its name, rather
// than a second root disk.
func TestBuildMakesAgainThePoolTheRootDiskIsOn(t *testing.T) {
	inc := fakeIncus(t, `  storage) [ "$2" = show ] && exit 1 ;;
`)
	inc.setProfile(t, `{"devices":{"root":{"type":"disk","path":"/","pool":"fast"},"eth0":{"type":"nic","network":"incusbr0","name":"eth0"}}}`)
	if err := image.Build(t.Context(), inc.Client, host, image.Options{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	inc.ran(t, "storage|create|fast|dir|")
	inc.neverRan(t, "profile|device|add")
}

// With no pool called default, the root disk goes on the one there is.
func TestBuildPutsTheRootDiskOnThePoolThereIs(t *testing.T) {
	inc := fakeIncus(t, `  storage) [ "$2" = show ] && exit 1 ;;
  query) case "$*" in *storage-pools) echo '["/1.0/storage-pools/zfs1"]' ;; *profiles/default) echo '{"devices":{"eth0":{"type":"nic","network":"incusbr0"}}}' ;; *) echo '[]' ;; esac ;;
`)
	if err := image.Build(t.Context(), inc.Client, host, image.Options{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	inc.ran(t, "profile|device|add|default|root|disk|path=/|pool=zfs1|")
	inc.neverRan(t, "storage|create")
}

// When Incus finds no free subnet by itself (WSL with mirrored networking),
// the bridge is made on a fixed one.
func TestBuildMakesTheBridgeOnAFixedSubnetWhenAutoFails(t *testing.T) {
	inc := fakeIncus(t, `  network) [ "$2" = show ] && exit 1
    case "$*" in *ipv4.address=auto*) echo "Error: Failed to automatically find an unused IPv4 subnet, manual configuration required" >&2; exit 1 ;; esac ;;
`)
	inc.setProfile(t, `{"devices":{"root":{"type":"disk","path":"/","pool":"default"}}}`)
	var log bytes.Buffer
	if err := image.Build(t.Context(), inc.Client, host, image.Options{}, &log); err != nil {
		t.Fatalf("Build() = %v\n%s", err, log.String())
	}
	auto := inc.ran(t, "network|create|incusbr0|ipv4.address=auto|")
	fixed := inc.ran(t, "network|create|incusbr0|ipv4.address=10.47.83.1/24|")
	eth0 := inc.ran(t, "profile|device|add|default|eth0|nic|network=incusbr0|name=eth0|")
	if auto >= fixed || fixed >= eth0 {
		t.Errorf("out of order:\n%s", strings.Join(inc.commands(t), "\n"))
	}
	if !strings.Contains(log.String(), "unused IPv4 subnet") {
		t.Errorf("the log should say why auto didn't do:\n%s", log.String())
	}
}

// What can't be made fails the build at once, saying what's missing and how to
// fix it, before anything is downloaded or created.
func TestBuildFailsFastWhenTheHostCantBeSetUp(t *testing.T) {
	p := publish(t, specs(image.PublishedTools()), nil)
	inc := fakeIncus(t, `  storage) [ "$2" = show ] && exit 1
    [ "$2" = create ] && { echo "Error: permission denied" >&2; exit 1; } ;;
`)
	inc.setProfile(t, `{"devices":{}}`)
	var log bytes.Buffer
	err := image.Build(t.Context(), inc.Client, host, publishedOptions(t, p), &log)
	var h *image.HostError
	if !errors.As(err, &h) {
		t.Fatalf("Build() = %v, want a HostError\n%s", err, log.String())
	}
	for _, want := range []string{"a storage pool", "root disk", "permission denied", "host setup"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should say %q: %v", want, err)
		}
	}
	if n := p.requests.Load(); n != 0 {
		t.Errorf("nothing should be downloaded, but %d requests were made", n)
	}
	inc.neverRan(t, "init|")
}

// failingInit is Incus failing every instance as it did on the Windows
// install: the image is fine, the host isn't.
const failingInit = `  init) echo "Error: Failed instance creation: Failed creating instance record: Failed initialising instance: Failed getting root disk: No root device could be found" >&2; exit 1 ;;
`

// A published image Incus can't make an instance of, for a reason of the
// host's, isn't followed by a local build that would fail the same way after
// half an hour; and the next build uses what was downloaded.
func TestHostProblemWithThePublishedImageIsNotBuiltHereAndKeepsTheDownload(t *testing.T) {
	defer image.SetHaveZstd(true)()
	p := publish(t, specs(image.PublishedTools()), nil)
	opts := publishedOptions(t, p)
	inc := fakeIncus(t, failingInit)
	var sources []string
	opts.Source = func(s string) { sources = append(sources, s) }
	var log bytes.Buffer
	err := image.Build(t.Context(), inc.Client, host, opts, &log)
	if err == nil || !strings.Contains(err.Error(), "No root device") || !strings.Contains(err.Error(), "host setup") {
		t.Fatalf("Build() = %v, want the root disk and how to fix it\n%s", err, log.String())
	}
	inc.neverRan(t, "/root/provision.sh")
	if !slices.Equal(sources, []string{image.SourcePublished}) {
		t.Errorf("sources = %v: there should have been no local build", sources)
	}
	file := filepath.Join(opts.DownloadDir, zstdName)
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("the checked download should stay for the next build: %v", err)
	}

	parts := len(asked(p, zstdName))
	inc = fakeIncus(t, "")
	log.Reset()
	if err := image.Build(t.Context(), inc.Client, host, opts, &log); err != nil {
		t.Fatalf("Build() again = %v\n%s", err, log.String())
	}
	if n := len(asked(p, zstdName)); n != parts {
		t.Errorf("the second build downloaded %d parts again", n-parts)
	}
	inc.ran(t, "image|import|"+file+"|")
	if !strings.Contains(log.String(), "already downloaded and checked") {
		t.Errorf("the log should say the download was reused:\n%s", log.String())
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the download should be gone once an instance is made from it: %v", err)
	}
}

// Without zstd, the .tar unpacked from the download is what's kept and used.
func TestUnpackedDownloadIsReused(t *testing.T) {
	defer image.SetHaveZstd(false)()
	p := publishAs(t, zstdOnly, specs(image.PublishedTools()), nil)
	opts := publishedOptions(t, p)
	if err := image.Build(t.Context(), fakeIncus(t, failingInit).Client, host, opts, &bytes.Buffer{}); err == nil {
		t.Fatal("Build() should fail")
	}
	tar := filepath.Join(opts.DownloadDir, strings.TrimSuffix(zstdName, ".zst"))
	if _, err := os.Stat(tar); err != nil {
		t.Fatalf("the unpacked image should stay: %v", err)
	}
	requests := p.requests.Load()
	inc := fakeIncus(t, "")
	var log bytes.Buffer
	if err := image.Build(t.Context(), inc.Client, host, opts, &log); err != nil {
		t.Fatalf("Build() again = %v\n%s", err, log.String())
	}
	inc.ran(t, "image|import|"+tar+"|")
	// The manifest is read again, to know what the image is; no part is.
	if got := asked(p, zstdName); len(got) != 3 {
		t.Errorf("parts asked for = %v, want only the first build's 3", got)
	}
	if p.requests.Load()-requests != 2 {
		t.Errorf("the second build made %d requests, want SHA256SUMS and the manifest", p.requests.Load()-requests)
	}
	if entries, _ := os.ReadDir(opts.DownloadDir); len(entries) != 0 {
		t.Errorf("nothing should be left once the image is made: %v", entries)
	}
}

// A mirror that fails for a moment doesn't cost the published image: the
// manifest is asked for again.
func TestManifestIsFetchedAgainAfterAFailure(t *testing.T) {
	defer image.SetHaveZstd(true)()
	p := publish(t, specs(image.PublishedTools()), nil)
	var failures atomic.Int32
	p.setHandle(func(w http.ResponseWriter, r *http.Request, name string) bool {
		if name == "SHA256SUMS" && failures.Add(1) <= 2 {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return true
		}
		return false
	})
	opts := publishedOptions(t, p)
	var sources []string
	opts.Source = func(s string) { sources = append(sources, s) }
	inc := fakeIncus(t, "")
	var log bytes.Buffer
	if err := image.Build(t.Context(), inc.Client, host, opts, &log); err != nil {
		t.Fatalf("Build() = %v\n%s", err, log.String())
	}
	if !slices.Equal(sources, []string{image.SourcePublished}) {
		t.Errorf("sources = %v, want only the published image", sources)
	}
	inc.neverRan(t, "/root/provision.sh")
}

// A 404 is an answer: no image is published for this version, so nothing is
// asked again.
func TestManifestNotPublishedIsNotAskedAgain(t *testing.T) {
	p := publish(t, specs(image.PublishedTools()), func(files map[string][]byte) { delete(files, "SHA256SUMS") })
	inc := fakeIncus(t, "")
	if err := image.Build(t.Context(), inc.Client, host, publishedOptions(t, p), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if got := asked(p, "SHA256SUMS"); len(got) != 1 {
		t.Errorf("SHA256SUMS was asked for %d times, want once", len(got))
	}
	inc.ran(t, "/root/provision.sh")
}
