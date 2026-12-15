// Package image builds the base instance that agents are copied from.
//
// The image is Debian plus provision.sh, around a placeholder user that
// personalise.sh then renames to the host's own before the image is
// snapshotted as ready. A new machine downloads it, as CI built and published
// it (published.go), unless it wants a component only provision.sh puts in
// (NeedsLocalBuild), and builds it then, or when the download fails. The published image leaves out what
// AgentBox may not redistribute, Claude Code first of all: every machine
// installs those itself, so they stay the user's own install. Its Debian
// packages are published with a list of their sources, as the GPL asks.
package image

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/bridgecheck"
	"agentbox/internal/dockerfw"
	"agentbox/internal/hostincus"
	"agentbox/internal/hostsetup"
	"agentbox/internal/incus"
)

//go:embed provision.sh
var provision []byte

//go:embed personalise.sh
var personalise []byte

const (
	Base     = "agentbox-base"
	Snapshot = "ready"
	// Generic is the image before it is made this machine's: the placeholder
	// user, no host of its own.
	Generic = "generic"
	Profile = "agentbox"
	Source  = "images:debian/13"
)

// User is the host user agents act as: the same name, UID and GID in every agent.
type User struct {
	Name string
	UID  int
	GID  int
}

// Placeholder is the user provision.sh creates. It belongs to no machine:
// Build renames it to the host's user before snapshotting the image as ready.
// (Go has no constant structs.)
var Placeholder = User{Name: "agent", UID: 1000, GID: 1000}

// SnapshotRef is the snapshot agents are copied from.
func SnapshotRef() string { return Base + "/" + Snapshot }

// IDMap maps only the host user's UID and GID 1:1 into an instance. Files an
// agent writes in its mounted worktree belong to the host user, while
// container root stays an unprivileged UID on the host. (With shift=true
// mounts, container root would write files as host root.)
func IDMap(u User) string {
	return fmt.Sprintf("uid %d %d\ngid %d %d", u.UID, u.UID, u.GID, u.GID)
}

// CheckHost verifies that Incus may map the user's UID and GID, which
// agentbox host setup sets up.
func CheckHost(u User) error {
	for _, c := range []struct {
		file string
		id   int
	}{{"/etc/subuid", u.UID}, {"/etc/subgid", u.GID}} {
		b, err := os.ReadFile(c.file)
		if err != nil {
			return err
		}
		want := fmt.Sprintf("root:%d:1", c.id)
		if !slices.Contains(strings.Split(string(b), "\n"), want) {
			return fmt.Errorf("%s has no %q entry, so agents can't map your user: run sudo agentbox host setup", c.file, want)
		}
	}
	return nil
}

// Version changes whenever provision.sh changes what agents get, so Setup can
// ask you to rebuild a base image made by an older AgentBox. The pinned agent
// tools aren't part of it: they are in tools.txt, and their own version
// (ToolsVersion) moves them on in place, without a rebuild. Bumping it means
// saying what changed in Changes, which is what a project base saved before it
// is shown.
const Version = "2026.11.20.1"

// OpenCode2Version is the OpenCode 2 each agent installs on demand, beside
// OpenCode 1 as `opencode2`, the first time it starts on OpenCode 2. The base
// image carries none of it, so a choice of OpenCode 2 never needs a rebuild. It
// is not in tools.txt: OpenCode 2 is not a mise tool here, it is the npm
// platform binary the install links into place.
const OpenCode2Version = "2.1.4"

// OpenCodeMissing is what Setup and agent creation say about an image built
// without OpenCode. Both use the same words, because the fix is the same one.
const OpenCodeMissing = "not built into the image; enable it and rebuild"

// CodexComing is what they say about a base image built before Codex was in
// every image, whose agent tools haven't been updated in place yet
// (UpdateTools adds it, with no rebuild).
const CodexComing = "being added to the base image with its agent tools update"

const (
	versionKey   = "user.agentbox.image-version"
	androidKey   = "user.agentbox.with-android"
	codexKey     = "user.agentbox.with-codex"
	opencodeKey  = "user.agentbox.with-opencode"
	devCachesKey = "user.agentbox.with-dev-caches"
	incusKey     = "user.agentbox.with-incus"
	// The tools version and the tools themselves, as specs separated by
	// spaces: UpdateTools needs to know which ones moved on.
	toolsVersionKey = "user.agentbox.tools-version"
	toolsKey        = "user.agentbox.tools"
)

// Installed is what the base image on this machine was built with.
type Installed struct {
	// Version is the image version that built it, or "" for an image from
	// before versions were recorded.
	Version string
	// Components are the optional parts in it. An image built before they
	// existed records neither and so reads as having neither, which is the
	// right answer for the rebuild prompt either way: its version no longer
	// matches, so Setup already asks for a rebuild.
	Components Components
	// ToolsVersion is the version of the agent tools in it, or "" for an
	// image from before tools were versioned apart from it; Tools are their
	// specs, like "claude@2.1.280".
	ToolsVersion string
	Tools        []string
}

// InstalledBuild reads what the base image was built with.
func InstalledBuild(ctx context.Context, inc incus.Client) (Installed, error) {
	config, err := inc.Config(ctx, Base)
	if err != nil {
		return Installed{}, err
	}
	return InstalledFrom(config), nil
}

// InstalledFrom reads what an instance's configuration says it was built with.
// A machine copied from the base image carries the same keys — `incus copy`
// copies configuration — so for an agent, or a project base saved from one, it
// is what the image it descends from was built with.
func InstalledFrom(config map[string]string) Installed {
	return Installed{
		Version: config[versionKey],
		Components: Components{
			Android:   config[androidKey] == "1",
			Codex:     config[codexKey] == "1",
			OpenCode:  config[opencodeKey] == "1",
			DevCaches: config[devCachesKey] == "1",
			Incus:     config[incusKey] == "1",
		},
		ToolsVersion: config[toolsVersionKey],
		Tools:        strings.Fields(config[toolsKey]),
	}
}

// HasCodex reports whether the image has Codex. Every image made since Codex
// is in all of them does, and an older one does once UpdateTools has added
// it in place. One that doesn't record its tools has its tools all installed
// again by that update, so it isn't held up here.
func (i Installed) HasCodex() bool {
	if i.Tools == nil {
		return true
	}
	return slices.ContainsFunc(i.Tools, func(spec string) bool { return toolName(spec) == "codex" })
}

// Ready reports whether the base snapshot exists.
//
// It waits while a new base image is being swapped in, when for a moment
// there is none.
func Ready(ctx context.Context, inc incus.Client) (bool, error) {
	defer UseBase()()
	return inc.HasSnapshot(ctx, Base, Snapshot)
}

// baseLock keeps Base where it is while it's being read: agents copied from
// it hold it for reading (UseBase), and swapIn, which renames it away and the
// new one in, holds it for writing. So a create never finds no base halfway
// through a swap, and a swap never renames a base Incus is still copying.
// Every create and every swap runs in the daemon, so a lock in the process
// is enough.
var baseLock sync.RWMutex

// UseBase keeps the base image from being swapped until release is called:
// hold it around copying an instance from SnapshotRef. It waits for a swap
// under way to finish.
func UseBase() (release func()) {
	baseLock.RLock()
	return baseLock.RUnlock
}

var kernelModules = []string{
	"overlay", "br_netfilter", "ip_tables", "ip6_tables", "iptable_nat",
	"nf_nat", "nf_tables", "xt_conntrack", "xt_MASQUERADE", "xt_addrtype",
}

// EnsureProfile creates the Incus profile that lets agents run Docker.
func EnsureProfile(ctx context.Context, inc incus.Client) error {
	if ok, _ := inc.HasProfile(ctx, Profile); ok {
		return nil
	}
	// Containers can't load kernel modules, so Incus loads Docker's on the host when an agent starts.
	var modules []string
	for _, m := range kernelModules {
		if exec.CommandContext(ctx, "modinfo", "-n", m).Run() == nil {
			modules = append(modules, m)
		}
	}
	if err := inc.CreateProfile(ctx, Profile); err != nil {
		return err
	}
	return inc.SetProfileConfig(ctx, Profile,
		"security.nesting=true",
		"security.syscalls.intercept.mknod=true",
		"security.syscalls.intercept.setxattr=true",
		"linux.kernel_modules="+strings.Join(modules, ","))
}

// Components are the parts of the base image that are only in it if you ask.
// All are off by default: together they are about 400 MB on top of a 1.6 GB
// build, and most agents use none of them.
type Components struct {
	// Android adds scrcpy, which mirrors the screen of an agent's Android
	// emulator. Only agents of Android projects ever use it.
	Android bool
	// Codex was the Codex CLI and its ACP adapter, which every image has
	// now. It stays so older settings, requests and machines' records still
	// read, and nothing in this package looks at it: turning it on asks for
	// no rebuild and no local build.
	Codex bool
	// OpenCode adds the OpenCode CLI, which is its own ACP adapter
	// (`opencode acp`). An agent created with --ai opencode needs it.
	OpenCode bool
	// DevCaches fills the Go module and build caches, npm's cache and
	// Electron's download from AgentBox's own repository, so an agent working
	// on AgentBox itself starts testing without downloading or compiling its
	// dependencies first. Only a machine that develops AgentBox wants it.
	DevCaches bool
	// Incus adds Incus itself, so an agent whose project turns on nesting
	// (Project.Nesting) can run a real Incus daemon of its own: agents working
	// on AgentBox can then test features that touch agent machines (image
	// builds, devices, networking) for real, inside their own machine.
	Incus bool
}

// Any reports whether any component is asked for.
func (c Components) Any() bool {
	return c.chosen() != Components{}
}

// chosen is the components without Codex, which is in every image: the ones
// that make two images differ.
func (c Components) chosen() Components {
	c.Codex = false
	return c
}

// NeedsLocalBuild reports whether a component asked for is one only a local
// build makes, because provision.sh puts it in: scrcpy and its libraries, the
// development caches, Incus and its packages. OpenCode is no more
// than tools.txt pins, which a machine installs on top of the published image
// as it does the tools that image leaves out (fromPublished).
// A published image from before Codex was in it gets Codex the same way.
func (c Components) NeedsLocalBuild() bool {
	return c.Android || c.DevCaches || c.Incus
}

// provisioned is the components without the ones that are only tools.
func (c Components) provisioned() Components {
	c.Codex, c.OpenCode = false, false
	return c
}

// homeDirs are the directories in the user's home that provision.sh makes for
// these components, which AgentBox writes into later and so must belong to the
// user rather than root: fromPublished makes them for the ones it installs.
func (c Components) homeDirs() []string {
	dirs := []string{"~/.codex"}
	if c.OpenCode {
		dirs = append(dirs, "~/.local/share/opencode", "~/.config/opencode")
	}
	return dirs
}

// Env renders the components as the environment variables provision.sh checks.
func (c Components) Env() []string {
	return []string{
		"AGENTBOX_WITH_ANDROID=" + envFlag(c.Android),
		// Codex is in every image: provision.sh then makes ~/.codex.
		"AGENTBOX_WITH_CODEX=1",
		"AGENTBOX_WITH_OPENCODE=" + envFlag(c.OpenCode),
		"AGENTBOX_WITH_DEV_CACHES=" + envFlag(c.DevCaches),
		"AGENTBOX_WITH_INCUS=" + envFlag(c.Incus),
	}
}

// Summary names the optional components that are on, for a person to read.
func (c Components) Summary() string {
	var on []string
	if c.Android {
		on = append(on, "the Android tools")
	}
	if c.OpenCode {
		on = append(on, "OpenCode")
	}
	if c.DevCaches {
		on = append(on, "AgentBox's development caches")
	}
	if c.Incus {
		on = append(on, "Incus")
	}
	if len(on) == 0 {
		return "no optional components"
	}
	return strings.Join(on, " and ")
}

func envFlag(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// Options control how Build makes the base image.
type Options struct {
	// Components are the optional parts to put in it.
	Components Components
	// ImagesURLs are where published images are (ImagesURLs()), the first
	// preferred. None builds the image here, as does any component that
	// needs a local build, which no published image has.
	ImagesURLs []string
	// DownloadDir is where the published image is downloaded to before Incus
	// imports it: a gigabyte or two, on a disk rather than a tmpfs. A
	// download that fails leaves its parts there, for the next to resume.
	DownloadDir string
	// PrefetchDir is where another machine may have begun downloading the
	// published image's parts (Prefetch): on Windows, the app's cache on
	// Windows' own disk, seen through /mnt (PrefetchDirEnv). The download
	// takes what it finds there and removes it. Empty for none.
	PrefetchDir string
	// HTTP downloads it; nil is http.DefaultClient.
	HTTP *http.Client
	// Source, when set, is told where the image comes from each time the
	// build decides it: SourcePublished, SourceLocal, or
	// SourceLocalAfterPublished when the published one couldn't be used.
	Source func(string)
}

// Where an image comes from, as Options.Source is told.
const (
	SourcePublished           = "downloaded"
	SourceLocal               = "built"
	SourceLocalAfterPublished = "built_after_download_failed"
)

func (o Options) source(s string) {
	if o.Source != nil {
		o.Source(s)
	}
}

// firewall runs the commands that let Docker's firewall pass the Incus bridge;
// tests replace it so they never touch this machine's.
var firewall dockerfw.Run = dockerfw.System

// checkBridge makes sure containers on the Incus bridge reach the internet;
// tests replace it so they never touch this machine's bridge.
var checkBridge = func(ctx context.Context, inc incus.Client) (bridgecheck.Result, error) {
	return bridgecheck.Check(ctx, bridgecheck.System(inc))
}

// readyTimeout is how long an instance gets to boot and take an address.
const readyTimeout = 2 * time.Minute

// Copies must boot with a new machine-id, or DHCP gives them all the same address.
// dropCaches deletes what installing left behind that nothing uses again: the
// .deb files apt downloaded, and mise's downloads and version lists, about
// 800 MB, most of it already compressed, and so most of what the published
// image weighed beyond its contents. apt's package lists stay, so
// `apt-get install` works without an update first.
func dropCaches(user string) string {
	return "apt-get clean && rm -rf /home/" + user + "/.cache/mise"
}

const scrubMachineID = "truncate -s0 /etc/machine-id && rm -f /var/lib/dbus/machine-id"

// Build makes the base image and snapshots it. Existing agents are independent
// copies and aren't affected.
func Build(ctx context.Context, inc incus.Client, u User, opts Options, log io.Writer) error {
	step := stepper(log)
	// scrcpy is x86_64's, and so are the emulators it mirrors.
	if opts.Components.Android && runtime.GOARCH != "amd64" {
		return fmt.Errorf("the Android tools are x86_64 only, and this machine is %s: build the image without them", runtime.GOARCH)
	}
	// Before anything is downloaded or built: without a root disk and a
	// network on the default profile, Incus can make no instance of either.
	if err := EnsureHost(ctx, inc, log); err != nil {
		return err
	}
	if err := EnsureProfile(ctx, inc); err != nil {
		return err
	}
	// Docker's firewall may not have the bridge yet; a build that can't
	// download anything is the cost of finding out later.
	if n, err := dockerfw.Ensure(ctx, firewall); n > 0 {
		step("Let Docker's firewall pass %s: added %d %s rule(s)", dockerfw.Bridge, n, dockerfw.Chain)
	} else if err != nil && !errors.Is(err, dockerfw.ErrNoTool) {
		step("Could not let Docker's firewall pass %s: %v", dockerfw.Bridge, err)
	}
	// Nor may its DNS, IPv6 or MTU work though this machine's do (on WSL
	// especially), which stalls the build at its first download.
	if res, err := checkBridge(ctx, inc); err != nil {
		step("Could not check %s: %v", bridgecheck.Bridge, err)
	} else if res.Message != "" {
		step("%s", res.Message)
	}
	// Build under another name and swap it in at the end: agents can still be
	// created from the current image meanwhile, and a failed build keeps it.
	next := Base + "-next"
	if err := remove(ctx, inc, next); err != nil {
		return err
	}
	fail := func(err error) error {
		_ = inc.Delete(context.WithoutCancel(ctx), next)
		return err
	}

	if err := makeNext(ctx, inc, next, u, opts, log); err != nil {
		return fail(err)
	}
	// Made, from the published image or not: a prefetch of it has no more
	// use, wherever this build got.
	dropPrefetched(opts.PrefetchDir)

	step("Snapshotting the image as %s, before it is made yours", Generic)
	// The components are recorded next to the version, so Setup can ask for a
	// rebuild when you turn one on, the same way a version bump does.
	// So are the tools, so a later AgentBox can move them on in place.
	if err := all(
		func() error {
			return inc.SetConfig(ctx, next, append([]string{
				versionKey + "=" + Version,
				androidKey + "=" + envFlag(opts.Components.Android),
				codexKey + "=1",
				opencodeKey + "=" + envFlag(opts.Components.OpenCode),
				devCachesKey + "=" + envFlag(opts.Components.DevCaches),
				incusKey + "=" + envFlag(opts.Components.Incus)},
				recordTools(ToolsFor(opts.Components))...)...)
		},
		func() error { return inc.CreateSnapshot(ctx, next, Generic) },
	); err != nil {
		return fail(err)
	}

	step("Making it this machine's: the user %s (%d:%d) instead of %s", u.Name, u.UID, u.GID, Placeholder.Name)
	if err := personaliseFor(ctx, inc, next, u, log); err != nil {
		return fail(err)
	}

	step("Snapshotting it as %s", SnapshotRef())
	if err := inc.CreateSnapshot(ctx, next, Snapshot); err != nil {
		return fail(err)
	}

	return swapIn(ctx, inc, next, log)
}

// swapIn replaces the base image with next, which is ready: until the rename,
// agents are made from the previous one, and no moment is without a base but
// the one between the two renames.
func swapIn(ctx context.Context, inc incus.Client, next string, log io.Writer) error {
	stepper(log)("Replacing the previous %s", Base)
	// Agents being copied from the base finish first, and new ones wait for
	// the swap: the base is only missing inside it.
	baseLock.Lock()
	defer baseLock.Unlock()
	old := Base + "-old"
	if err := remove(ctx, inc, old); err != nil {
		_ = inc.Delete(context.WithoutCancel(ctx), next)
		return err
	}
	// A new machine has no previous image, so there's nothing to delete after the swap.
	replaced := false
	if _, err := inc.Instance(ctx, Base); err == nil {
		if err := inc.Rename(ctx, Base, old); err != nil {
			_ = inc.Delete(context.WithoutCancel(ctx), next)
			return err
		}
		replaced = true
	}
	if err := inc.Rename(ctx, next, Base); err != nil {
		if replaced {
			// Put the previous one back rather than leave the machine without a base.
			_ = inc.Rename(context.WithoutCancel(ctx), old, Base)
		}
		return err
	}
	if !replaced {
		return nil
	}
	return inc.Delete(ctx, old)
}

// DebianMirror is the Debian mirror a local build downloads Debian's packages
// from, from the daemon's AGENTBOX_DEBIAN_MIRROR: for a connection on which
// deb.debian.org is slow. Empty means deb.debian.org.
func DebianMirror() string {
	return strings.TrimRight(os.Getenv("AGENTBOX_DEBIAN_MIRROR"), "/")
}

// makeNext makes next the image before it is a machine's own: from the
// published image when there is one for it, and otherwise, or when that
// fails, by building it here.
func makeNext(ctx context.Context, inc incus.Client, next string, u User, opts Options, log io.Writer) error {
	step := stepper(log)
	switch {
	case len(opts.ImagesURLs) == 0:
		opts.source(SourceLocal)
	case opts.Components.NeedsLocalBuild():
		opts.source(SourceLocal)
		step("Building the image here: the published one has none of the optional components, and this one has %s", opts.Components.provisioned().Summary())
	default:
		opts.source(SourcePublished)
		err := fromPublished(ctx, inc, next, u, opts, log)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		// A build here makes its instance the same way, and would fail
		// the same way after half an hour of downloading packages.
		if hostProblem(err) {
			return fmt.Errorf("%w. Run host setup again: %s", err, hostsetup.Command)
		}
		step("The published image can't be used: %v", err)
		step("Building it here instead")
		opts.source(SourceLocalAfterPublished)
		if err := remove(ctx, inc, next); err != nil {
			return err
		}
		if err := buildLocally(ctx, inc, next, u, opts.Components, ToolsFor(opts.Components), log); err != nil {
			return err
		}
		// What the download got is of no more use: the image it was for is
		// made.
		cleanDownloads(opts.DownloadDir, "")
		return nil
	}
	return buildLocally(ctx, inc, next, u, opts.Components, ToolsFor(opts.Components), log)
}

// hostProblems are what Incus says when it can make no instance at all,
// whatever the image: the host's storage or network isn't set up. EnsureHost
// makes them before the build, so they only show up when something undid
// that meanwhile.
var hostProblems = []string{
	"No root device could be found",
	"Failed getting root disk",
	"Failed loading storage pool",
	"Storage pool not found",
	"Failed to load network",
	"Network not found",
}

// hostProblem reports whether err is the host's, not the published image's,
// so a local build would fail at the same place.
func hostProblem(err error) bool {
	var h *HostError
	if errors.As(err, &h) {
		return true
	}
	var ie *importError
	if !errors.As(err, &ie) {
		return false
	}
	msg := err.Error()
	return slices.ContainsFunc(hostProblems, func(p string) bool { return strings.Contains(msg, p) })
}

// buildLocally makes the image from scratch: Debian plus provision.sh, around
// the placeholder user, with tools.
func buildLocally(ctx context.Context, inc incus.Client, next string, u User, components Components, tools []Tool, log io.Writer) error {
	step := stepper(log)
	step("Creating %s from %s", next, Source)
	if err := all(
		func() error { return inc.Init(ctx, Source, next, hostincus.DefaultProfile, Profile) },
		// The host's map from the start, so Incus never has to shift the
		// instance's files: agents copied from it use the same map.
		func() error { return inc.SetConfig(ctx, next, "raw.idmap="+IDMap(u)) },
		func() error { return inc.Start(ctx, next) },
	); err != nil {
		return err
	}
	if _, err := inc.WaitReady(ctx, next, readyTimeout); err != nil {
		return err
	}

	step("Installing Docker, mise, Go, Node.js, pnpm, Claude Code, the GitHub CLI, the browser and media tools, with %s", components.Summary())
	step("Downloading about %d MB; %s", TotalMB(DownloadsFor(components)), DownloadsHint)
	for _, f := range []struct {
		path    string
		content []byte
		mode    os.FileMode
	}{
		{"/root/provision.sh", provision, 0o700},
		{"/root/system.sh", systemScript, 0o700},
		{"/root/tools.sh", toolsScript, 0o700},
		{"/root/tools.list", toolsList(tools), 0o600},
	} {
		if err := inc.WriteFile(ctx, next, f.path, f.content, 0, 0, f.mode); err != nil {
			return err
		}
	}
	// The components reach provision.sh as environment variables rather than
	// arguments, so a script run by hand in an instance defaults to neither.
	args := []string{"exec", next, "-T"}
	for _, env := range components.Env() {
		args = append(args, "--env", env)
	}
	if mirror := DebianMirror(); mirror != "" {
		args = append(args, "--env", "AGENTBOX_DEBIAN_MIRROR="+mirror)
	}
	cmd := inc.Command(ctx, append(args, "--", "/root/provision.sh",
		Placeholder.Name, strconv.Itoa(Placeholder.UID), strconv.Itoa(Placeholder.GID))...)
	tail := &tailWriter{w: log}
	cmd.Stdout, cmd.Stderr = tail, tail
	if err := cmd.Run(); err != nil {
		step("%s", HostNetworkNote(context.WithoutCancel(ctx)))
		if hint := dockerfw.Hint(context.WithoutCancel(ctx), firewall); hint != "" {
			step("%s", hint)
		}
		return tail.failure("provisioning "+next, err)
	}
	return all(
		func() error {
			_, err := inc.Exec(ctx, next, "sh", "-c", "rm /root/provision.sh /root/system.sh /root/tools.sh /root/tools.list && "+dropCaches(Placeholder.Name)+" && "+scrubMachineID)
			return err
		},
		func() error { return inc.Stop(ctx, next) },
	)
}

// personaliseFor turns the user-agnostic image into this machine's: the host
// user in place of the placeholder, and the host's ID map.
func personaliseFor(ctx context.Context, inc incus.Client, next string, u User, log io.Writer) error {
	if err := all(
		// Set before it starts: Incus shifts the filesystem once here, rather
		// than for every agent copied from the image afterwards.
		func() error { return inc.SetConfig(ctx, next, "raw.idmap="+IDMap(u)) },
		func() error { return inc.Start(ctx, next) },
	); err != nil {
		return err
	}
	if _, err := inc.WaitReady(ctx, next, readyTimeout); err != nil {
		return err
	}
	if err := inc.WriteFile(ctx, next, "/root/personalise.sh", personalise, 0, 0, 0o700); err != nil {
		return err
	}
	cmd := inc.Command(ctx, "exec", next, "-T", "--", "/root/personalise.sh",
		Placeholder.Name, u.Name, strconv.Itoa(u.UID), strconv.Itoa(u.GID))
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("making %s yours: %w", next, err)
	}
	return all(
		// Booting to personalise it gave it a machine-id of its own again.
		func() error {
			_, err := inc.Exec(ctx, next, "sh", "-c", "rm -f /root/personalise.sh && "+scrubMachineID)
			return err
		},
		func() error { return inc.Stop(ctx, next) },
	)
}

// remove deletes an instance left behind by an interrupted build, or what's
// left of it: an Incus interrupted copying or deleting it can keep its storage
// and forget the instance, and every build after then fails making it again.
// Any of the base's copies lost with it is taken back too, for the next
// remove to delete. Recovering asks Incus' admin API: when that fails, the
// build goes on as it did before, and fails making the copy only if there
// really is one left.
func remove(ctx context.Context, inc incus.Client, name string) error {
	if _, err := inc.Instance(ctx, name); err != nil {
		if !errors.Is(err, incus.ErrNotFound) {
			return err
		}
		names := []string{name}
		for _, n := range []string{Base + "-next", Base + "-old"} {
			if n != name {
				names = append(names, n)
			}
		}
		recovered, err := inc.RecoverLeftovers(ctx, names...)
		if err != nil {
			if errors.Is(err, incus.ErrCantRecover) {
				return err
			}
			return nil
		}
		if !slices.Contains(recovered, name) {
			return nil
		}
	}
	return inc.Delete(ctx, name)
}

// all takes steps one after another, and stops at the first that fails.
func all(steps ...func() error) error {
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// stepper writes the headings of a job log.
func stepper(log io.Writer) func(string, ...any) {
	return func(format string, args ...any) { _, _ = fmt.Fprintf(log, "==> "+format+"\n", args...) }
}
