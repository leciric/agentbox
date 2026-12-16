package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// npmPrefix is an npm prefix in AgentBox's tools directory: the lead's Claude
// Code adapter, Codex, OpenCode, Gemini CLI and Copilot share <tools>, and
// Cursor's SDK has <tools>/cursor.
//
// npm used to install into the prefix itself, and a machine that went down
// before the page cache reached the disk (a VM stopped uncleanly, on a Mac)
// was left with files that exist but are empty: package.json among them, and
// the 400 MiB Claude Code binary the SDK runs. Everything that looks for a
// tool only checks a version and an executable bit, so the chat broke with an
// error nobody could place, and doctor said Claude Code was installed.
//
// So an install never touches the tree in use. Each one goes into a directory
// of its own under <root>/npm-installs, starting from a hard-linked copy of
// the current one (only what npm changes costs disk) or, when that one can't
// be trusted, from nothing but its list of packages. When npm is done and the
// result checks out, it is synced to disk, marked complete, and
// <root>/node_modules — a symlink — is renamed onto it in one step. Whoever
// reads <root>/node_modules/... sees the old tree or the new one, never a
// half-written one, and a tree without the mark is one to check before use.
//
// A tree npm left in the prefix itself, from before, has no mark: it is
// checked file by file (treeProblem) and, broken, installed again from its
// package list; the first install moves it aside. Old installs are deleted by
// the first install of a later daemon, not by the one that replaces them: a
// chat started before still runs from its tree.
type npmPrefix struct{ root string }

const (
	npmInstallsDir  = "npm-installs"
	npmCompleteMark = ".agentbox-complete"
)

// npmInstalls serialises installs into every prefix: two at once would each
// start from the same tree, and the second to go live would drop the first's
// package.
var npmInstalls sync.Mutex

// npmSwept is the prefixes whose old installs this process has deleted.
var npmSwept sync.Map

func (p npmPrefix) nodeModules() string { return filepath.Join(p.root, "node_modules") }
func (p npmPrefix) installs() string    { return filepath.Join(p.root, npmInstallsDir) }

// current is the prefix the live node_modules is in, "" when there is none,
// and whether an install made it and marked it complete.
func (p npmPrefix) current() (dir string, complete bool) {
	live := p.nodeModules()
	info, err := os.Lstat(live)
	if err != nil {
		return "", false
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		if !info.IsDir() {
			return "", false
		}
		return p.root, false // npm's own, from before
	}
	// Read, not resolved: a tools directory reached through a symlink of its
	// own (a Mac's /var) still names its installs as installs() does, which
	// sweep compares with.
	target, err := os.Readlink(live)
	if err != nil {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(p.root, target)
	}
	dir = filepath.Dir(target)
	if _, err := os.Stat(target); err != nil {
		return "", false
	}
	_, err = os.Stat(filepath.Join(dir, npmCompleteMark))
	return dir, err == nil
}

// problem says why the live tree can't be used: nil for one an install
// completed, or one from before whose every file checks out. A prefix with
// nothing installed has no problem; its tools are simply missing.
func (p npmPrefix) problem() error {
	dir, complete := p.current()
	if dir == "" || complete {
		return nil
	}
	return treeProblem(dir, true)
}

// treeProblem finds what a crash before the disk was written leaves in an npm
// prefix: a package.json that is empty or cut short (npm never writes one
// that isn't JSON), and, strict, an executable that is empty. Strict is for a
// tree nobody marked complete: a package could ship an empty executable, but
// then it is installed again once, and marked.
func treeProblem(prefix string, strict bool) error {
	if raw, err := os.ReadFile(filepath.Join(prefix, "package.json")); err == nil && !json.Valid(raw) {
		return fmt.Errorf("%s is empty or cut short", filepath.Join(prefix, "package.json"))
	}
	var found error
	err := filepath.WalkDir(filepath.Join(prefix, "node_modules"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if d.Name() == "package.json" {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !json.Valid(raw) {
				found = fmt.Errorf("%s is empty or cut short", path)
				return fs.SkipAll
			}
			return nil
		}
		if strict {
			info, err := d.Info()
			if err == nil && info.Mode()&0o111 != 0 && info.Size() == 0 {
				found = fmt.Errorf("%s is empty", path)
				return fs.SkipAll
			}
		}
		return nil
	})
	if found != nil {
		return found
	}
	return err
}

// npmInstall is one package to install into a prefix.
type npmInstall struct {
	NPM  string   // the npm to run
	Env  []string // its environment
	Pkg  string   // name@version
	What string   // what it is, for errors: the package, or the tool's name
	// Fresh starts from the package list alone rather than the current tree,
	// which is what a repair wants: nothing of a broken tree is kept.
	Fresh bool
	// Check says whether the new tree has what was asked for, given its
	// node_modules, before it goes live.
	Check func(nodeModules string) error
}

// install installs in.Pkg into the prefix: into a directory of its own,
// synced and marked complete, which then goes live in one rename.
func (p npmPrefix) install(ctx context.Context, in npmInstall) error {
	npmInstalls.Lock()
	defer npmInstalls.Unlock()
	if err := os.MkdirAll(p.installs(), 0o700); err != nil {
		return err
	}
	p.sweep()
	cur, complete := p.current()
	stage, err := os.MkdirTemp(p.installs(), "install-")
	if err != nil {
		return err
	}
	live := false
	defer func() {
		if !live {
			_ = os.RemoveAll(stage)
		}
	}()
	switch {
	case cur != "" && complete && !in.Fresh:
		if err := cloneTree(cur, stage); err != nil {
			return fmt.Errorf("copying the installed tools to install %s: %w", in.What, err)
		}
	case cur != "":
		// What was installed is installed again, so nothing else that runs
		// from the prefix loses its package.
		seedPackageList(cur, stage)
	}
	cmd := exec.CommandContext(ctx, in.NPM, "install", "--silent", "--no-fund", "--no-audit", "--prefix", stage, in.Pkg)
	cmd.Env = in.Env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return installError(in.What, err, out.String(), ctx)
	}
	nodeModules := filepath.Join(stage, "node_modules")
	if in.Check != nil {
		if err := in.Check(nodeModules); err != nil {
			return fmt.Errorf("installing %s: it reported success but %w: %s", in.What, err, tail(out.String()))
		}
	}
	if err := treeProblem(stage, false); err != nil {
		return fmt.Errorf("installing %s: it reported success but %w: %s", in.What, err, tail(out.String()))
	}
	if err := syncTree(stage); err != nil {
		return fmt.Errorf("writing %s to disk: %w", in.What, err)
	}
	if err := writeSynced(filepath.Join(stage, npmCompleteMark), []byte(in.Pkg+"\n")); err != nil {
		return err
	}
	if err := syncDir(stage); err != nil {
		return err
	}
	if err := p.goLive(stage); err != nil {
		return fmt.Errorf("putting %s in place: %w", in.What, err)
	}
	live = true
	return nil
}

// goLive points <root>/node_modules at stage's, in one rename, moving a tree
// npm left in the prefix itself aside first.
func (p npmPrefix) goLive(stage string) error {
	live := p.nodeModules()
	target, err := filepath.Rel(p.root, filepath.Join(stage, "node_modules"))
	if err != nil {
		return err
	}
	next := live + ".next"
	_ = os.Remove(next)
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	if info, err := os.Lstat(live); err == nil && info.Mode()&fs.ModeSymlink == 0 {
		// From before: npm's tree in the prefix itself, moved whole, with
		// npm's own files beside it, to be deleted with the other old ones.
		// Between the two renames there is no node_modules, which reads as
		// nothing installed: a crash there costs an install, not a broken one.
		before, err := os.MkdirTemp(p.installs(), "before-")
		if err != nil {
			return err
		}
		if err := os.Rename(live, filepath.Join(before, "node_modules")); err != nil {
			return err
		}
		for _, f := range []string{"package.json", "package-lock.json"} {
			_ = os.Rename(filepath.Join(p.root, f), filepath.Join(before, f))
		}
	}
	if err := os.Rename(next, live); err != nil {
		return err
	}
	return syncDir(p.root)
}

// sweep deletes the installs the live tree isn't, once per process: an
// install replaces a tree a chat may still run from, so they wait for the
// next daemon.
func (p npmPrefix) sweep() {
	if _, done := npmSwept.LoadOrStore(p.root, true); done {
		return
	}
	cur, _ := p.current()
	entries, err := os.ReadDir(p.installs())
	if err != nil {
		return
	}
	for _, e := range entries {
		dir := filepath.Join(p.installs(), e.Name())
		if dir != cur {
			_ = os.RemoveAll(dir)
		}
	}
}

// seedPackageList gives stage the packages prefix has, when its package.json
// can be read.
func seedPackageList(prefix, stage string) {
	raw, err := os.ReadFile(filepath.Join(prefix, "package.json"))
	if err != nil {
		return
	}
	var manifest struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if json.Unmarshal(raw, &manifest) != nil || len(manifest.Dependencies) == 0 {
		return
	}
	out, err := json.Marshal(map[string]any{"dependencies": manifest.Dependencies})
	if err == nil {
		_ = os.WriteFile(filepath.Join(stage, "package.json"), out, 0o600)
	}
}

// cloneTree copies an install into stage for npm to change: hard links for
// the packages, which npm replaces rather than writes into, and real copies
// of the files it rewrites in place (its package.json and lock files), so
// the tree in use never changes under it.
func cloneTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if rel == npmCompleteMark {
			return nil
		}
		dst := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			if rel == "." {
				return nil
			}
			return os.Mkdir(dst, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(target, dst)
		case !d.Type().IsRegular():
			return nil
		case filepath.Dir(rel) == "." || rel == filepath.Join("node_modules", ".package-lock.json"):
			return copyFile(path, dst)
		default:
			return os.Link(path, dst)
		}
	})
}

func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

// writeSynced writes a file and syncs it before returning.
func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// syncDir syncs a directory's entries, so a rename in it is on disk.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := f.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) && !strings.Contains(err.Error(), "not supported") {
		return err
	}
	return nil
}

// claudeResolveScript asks Node where the adapter's Agent SDK and the SDK's
// Claude Code binary are, the way the SDK finds them (require.resolve of
// <platform package>/claude from the SDK), and checks each file it finds:
// a package.json has to be JSON, the binary not empty. It prints a JSON
// object: the problems found, and the binary.
const claudeResolveScript = `
const fs = require("fs"), path = require("path"), { createRequire } = require("module");
const [manifest, sdkName, ...platforms] = process.argv.slice(1);
const out = { problems: [], binary: "" };
function check(file, binary) {
  let st;
  try { st = fs.statSync(file); } catch (e) { out.problems.push(file + " is missing"); return; }
  if (st.size === 0) { out.problems.push(file + " is empty"); return; }
  if (!binary) { try { JSON.parse(fs.readFileSync(file, "utf8")); } catch { out.problems.push(file + " is cut short"); } }
}
check(manifest);
let sdk = "";
try { sdk = createRequire(manifest).resolve(sdkName); }
catch (e) { out.problems.push("Node can't find " + sdkName + " from the adapter: " + String(e.message).split("\n")[0]); }
if (sdk) {
  let dir = path.dirname(sdk);
  while (!fs.existsSync(path.join(dir, "package.json")) && dir !== path.dirname(dir)) dir = path.dirname(dir);
  check(path.join(dir, "package.json"));
  const req = createRequire(sdk);
  for (const p of platforms) { try { out.binary = req.resolve(p + "/claude"); break; } catch {} }
  // A package whose package.json is empty doesn't resolve: look for it where
  // Node would have, to name what's wrong with it.
  if (!out.binary) for (const p of platforms) {
    const dir = (req.resolve.paths(p) || []).map((d) => path.join(d, p)).find((d) => fs.existsSync(d));
    if (dir) { out.binary = path.join(dir, "claude"); break; }
  }
  if (!out.binary) out.problems.push("Node can't find Claude Code for this machine: none of " + platforms.join(", ") + " is installed");
  else { check(path.join(path.dirname(out.binary), "package.json")); check(out.binary, true); }
}
console.log(JSON.stringify(out));
`
