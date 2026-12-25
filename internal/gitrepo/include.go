package gitrepo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"agentbox/internal/gitsafe"
)

// IncludeFile, at a repository's root, names the gitignored files its new
// worktrees need besides .env and .env.*, in .gitignore syntax. Claude Code and
// Orca read the same file.
const IncludeFile = ".worktreeinclude"

// What a repository with an IncludeFile may give a worktree. The file is in the
// repository, so anyone who can change it chooses what gets copied: these keep
// a broad pattern from copying a disk's worth.
const (
	MaxIncludedFile  = 10 << 20
	MaxIncludedTotal = 100 << 20
	MaxIncludedFiles = 1000
	maxIncludeSize   = 256 << 10
	maxWalked        = 100_000
)

// Why a file the include file matches isn't copied.
const (
	SkipSymlink     = "symlink"      // a link leading out of the repository, or to something not copied
	SkipNodeModules = "node-modules" // in node_modules
	SkipBuildOutput = "build-output" // in a folder of build output
	SkipLarge       = "too-large"    // over MaxIncludedFile
	SkipBudget      = "over-limit"   // past MaxIncludedTotal or MaxIncludedFiles
	SkipUnreadable  = "unreadable"   // not a regular file, or one that can't be read
	SkipRepository  = "repository"   // another repository or worktree inside this one
	SkipSearch      = "too-many"     // the search stopped after maxWalked entries
	SkipIgnoreRules = "ignore-rules" // a .gitignore, which would change what git ignores where it lands
)

// buildOutputs are the folders that, ignored as a whole, hold what a build
// makes.
var buildOutputs = []string{"dist", "build", "out", "target", ".next", ".nuxt", ".output", ".svelte-kit", ".turbo", ".parcel-cache", ".gradle", "__pycache__"}

// IncludedFile is one file a new worktree is given.
type IncludedFile struct {
	Path string // relative to the repository's root, with slashes
	Size int64
	// Listed is a file only IncludeFile asks for: not a .env file.
	Listed bool
}

// SkippedFile is a file or folder IncludeFile matches that isn't copied.
type SkippedFile struct {
	Path   string // a folder ends in "/"
	Reason string // one of the Skip constants
}

// Included is what a new worktree of a repository is given.
type Included struct {
	// HasFile reports an IncludeFile. Without one, Files are EnvFiles.
	HasFile bool
	Files   []IncludedFile
	Skipped []SkippedFile
}

// Paths are the paths of Files.
func (in Included) Paths() []string {
	paths := make([]string, len(in.Files))
	for i, f := range in.Files {
		paths[i] = f.Path
	}
	return paths
}

// Included is which of the main checkout's gitignored files a new worktree is
// given: its .env files, and with an IncludeFile what that adds, less what its
// "!pattern" lines leave out. Only untracked files git ignores are considered,
// and none outside the repository.
//
// As in .gitignore, the last line that matches decides, and a "!pattern" can't
// bring back or leave out a file whose folder an earlier line matched. A folder
// git ignores as a whole is searched only when a line reaches into it (see
// reaches), so that node_modules isn't walked for "**/.envrc".
func (r Repo) Included() (Included, error) {
	lines, problem, err := r.includeLines()
	if err != nil {
		return Included{}, err
	}
	if lines == nil {
		in := Included{}
		if problem != "" {
			in.Skipped = []SkippedFile{{Path: IncludeFile, Reason: problem}}
		}
		env, err := r.EnvFiles()
		if err != nil {
			return Included{}, err
		}
		for _, p := range env {
			f := IncludedFile{Path: p}
			if info, err := os.Stat(filepath.Join(r.Root, p)); err == nil {
				f.Size = info.Size()
			}
			in.Files = append(in.Files, f)
		}
		return in, nil
	}

	matcher, err := newMatcher(lines)
	if err != nil {
		return Included{}, err
	}
	defer matcher.close()

	in := Included{HasFile: true}
	candidates, searched, err := r.ignored(matcher, lines, &in)
	if err != nil {
		return Included{}, err
	}
	verdicts, err := matcher.match(candidates)
	if err != nil {
		return Included{}, err
	}

	var selected []IncludedFile
	for _, p := range candidates {
		// A .env file needs no line, except in a folder that was searched
		// for the lines' sake: none there was ever copied without one.
		listed := searched[p] || !isEnvFile(p)
		if v := verdicts[p]; v == leftOut || (v == unmatched && listed) {
			continue
		}
		selected = append(selected, IncludedFile{Path: p, Listed: listed})
	}
	// The .env files first, so a broad pattern can't use up their room.
	slices.SortFunc(selected, func(a, b IncludedFile) int {
		if a.Listed != b.Listed {
			if a.Listed {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Path, b.Path)
	})

	root, err := filepath.EvalSymlinks(r.Root)
	if err != nil {
		return Included{}, err
	}
	var total int64
	for _, f := range selected {
		skip := func(reason string) { in.Skipped = append(in.Skipped, SkippedFile{Path: f.Path, Reason: reason}) }
		if slices.Contains(strings.Split(path.Dir(f.Path), "/"), "node_modules") {
			skip(SkipNodeModules)
			continue
		}
		if strings.EqualFold(path.Base(f.Path), ".gitignore") {
			skip(SkipIgnoreRules)
			continue
		}
		real, info, reason := resolveInside(root, f.Path)
		if reason == "" && !readable(real) {
			// A key only root may read, say: it mustn't fail the create.
			reason = SkipUnreadable
		}
		if reason != "" {
			skip(reason)
			continue
		}
		f.Size = info.Size()
		switch {
		case f.Size > MaxIncludedFile:
			skip(SkipLarge)
		case len(in.Files) >= MaxIncludedFiles || total+f.Size > MaxIncludedTotal:
			skip(SkipBudget)
		default:
			total += f.Size
			in.Files = append(in.Files, f)
		}
	}
	slices.SortFunc(in.Files, func(a, b IncludedFile) int { return strings.Compare(a.Path, b.Path) })
	slices.SortFunc(in.Skipped, func(a, b SkippedFile) int { return strings.Compare(a.Path, b.Path) })
	return in, nil
}

// includeLines are the lines of the main checkout's IncludeFile; nil when
// there is none, or, with why in problem, one that isn't read.
func (r Repo) includeLines() (lines []string, problem string, err error) {
	name := filepath.Join(r.Root, IncludeFile)
	info, err := os.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, SkipSymlink, nil
	case !info.Mode().IsRegular():
		return nil, SkipUnreadable, nil
	case info.Size() > maxIncludeSize:
		return nil, SkipLarge, nil
	}
	content, err := os.ReadFile(name)
	if err != nil {
		return nil, "", err
	}
	content = bytes.TrimPrefix(content, []byte("\ufeff"))
	lines = []string{}
	for _, l := range strings.Split(string(content), "\n") {
		lines = append(lines, strings.TrimSuffix(l, "\r"))
	}
	return lines, "", nil
}

// ignored lists the untracked files git ignores that could be asked for:
// those git names one by one, and those in folders it ignores as a whole that
// lines reach into, which are also in searched. What a line reaches and is
// never copied goes on in.Skipped.
func (r Repo) ignored(m *matcher, lines []string, in *Included) (all []string, searched map[string]bool, err error) {
	searched = map[string]bool{}
	out, err := output(r.Root, nil, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, nil, err
	}
	var files, dirs []string
	holds := map[string]bool{} // folders git names something in
	for _, p := range strings.Split(out, "\x00") {
		if p == "" {
			continue
		}
		name := strings.TrimSuffix(p, "/")
		for d := path.Dir(name); d != "."; d = path.Dir(d) {
			holds[d+"/"] = true
		}
		if strings.HasSuffix(p, "/") {
			dirs = append(dirs, p)
		} else {
			files = append(files, p)
		}
	}
	// A folder with nothing named in it is one git ignores as a whole.
	dirs = slices.DeleteFunc(dirs, func(d string) bool { return holds[d] })
	matched, err := m.match(dirs)
	if err != nil {
		return nil, nil, err
	}
	walked := 0
	for _, d := range dirs {
		dir := strings.TrimSuffix(d, "/")
		if matched[d] != included && !slices.ContainsFunc(lines, func(l string) bool { return reaches(l, dir) }) {
			continue
		}
		parts := strings.Split(dir, "/")
		if slices.Contains(parts, "node_modules") {
			in.Skipped = append(in.Skipped, SkippedFile{Path: d, Reason: SkipNodeModules})
			continue
		}
		if slices.ContainsFunc(parts, func(p string) bool { return slices.Contains(buildOutputs, p) }) {
			in.Skipped = append(in.Skipped, SkippedFile{Path: d, Reason: SkipBuildOutput})
			continue
		}
		stopped := false
		err := filepath.WalkDir(filepath.Join(r.Root, dir), func(name string, e fs.DirEntry, err error) error {
			rel, relErr := filepath.Rel(r.Root, name)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			skip := func(reason string) {
				in.Skipped = append(in.Skipped, SkippedFile{Path: rel + "/", Reason: reason})
			}
			if err != nil {
				skip(SkipUnreadable)
				return fs.SkipDir
			}
			if walked++; walked > maxWalked {
				stopped = true
				return fs.SkipAll
			}
			if !e.IsDir() {
				files = append(files, rel)
				searched[rel] = true
				return nil
			}
			switch {
			case e.Name() == "node_modules":
				skip(SkipNodeModules)
			case slices.Contains(buildOutputs, e.Name()):
				skip(SkipBuildOutput)
			case exists(filepath.Join(name, ".git")):
				skip(SkipRepository)
			default:
				return nil
			}
			return fs.SkipDir
		})
		if err != nil {
			return nil, nil, err
		}
		if stopped {
			in.Skipped = append(in.Skipped, SkippedFile{Path: d, Reason: SkipSearch})
			break
		}
	}
	slices.Sort(files)
	return slices.Compact(files), searched, nil
}

func readable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// reaches reports whether line, a pattern of IncludeFile, names something
// inside dir, a folder git ignores as a whole, so that dir is searched for it.
// A line naming its folders ("certs/*.pem", "vendor/**/key") reaches the ones
// it names; one starting with "**/" those with its first name in their path
// ("**/.claude/*.md" reaches .claude), as Claude Code does. A line with no
// folder ("*.pem") reaches none: a folder it matches is found by matching.
func reaches(line, dir string) bool {
	line = strings.TrimRight(line, " ")
	if line == "" || line[0] == '#' || line[0] == '!' {
		return false
	}
	line = strings.TrimSuffix(line, "/")
	if !strings.Contains(line, "/") {
		return false
	}
	pattern := strings.Split(strings.TrimPrefix(line, "/"), "/")
	parts := strings.Split(dir, "/")
	match := func(glob, name string) bool {
		ok, err := path.Match(glob, name)
		return err == nil && ok
	}
	if pattern[0] == "**" {
		for len(pattern) > 0 && pattern[0] == "**" {
			pattern = pattern[1:]
		}
		return len(pattern) > 0 && slices.ContainsFunc(parts, func(p string) bool { return match(pattern[0], p) })
	}
	for i, part := range parts {
		if i >= len(pattern) {
			return false
		}
		if pattern[i] == "**" {
			return true
		}
		if !match(pattern[i], part) {
			return false
		}
	}
	return len(pattern) > len(parts)
}

// resolveInside follows the file at rel under root, itself free of links, and
// answers where it really is, or why it isn't copied.
func resolveInside(root, rel string) (string, fs.FileInfo, string) {
	real, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		return "", nil, SkipUnreadable
	}
	// Where a link leads is held to the same rules as the link's own path.
	if !inside(root, real) || insideDir(root, real, ".git") {
		return "", nil, SkipSymlink
	}
	if insideDir(root, real, "node_modules") {
		return "", nil, SkipNodeModules
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() {
		// A link to a folder, a socket or a pipe, which reading would block on.
		if l, lerr := os.Lstat(filepath.Join(root, rel)); lerr == nil && l.Mode()&fs.ModeSymlink != 0 {
			return "", nil, SkipSymlink
		}
		return "", nil, SkipUnreadable
	}
	return real, info, ""
}

func inside(root, name string) bool {
	rel, err := filepath.Rel(root, name)
	return err == nil && filepath.IsLocal(rel)
}

// insideDir reports a path under root in a folder named dir: a .git, whose
// config can hold a token, or node_modules.
func insideDir(root, name, dir string) bool {
	rel, err := filepath.Rel(root, name)
	return err == nil && slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), dir)
}

// ReadIncluded reads one of the files Included answered, following a link only
// as far as it stays in the repository.
func (r Repo) ReadIncluded(rel string) ([]byte, fs.FileMode, error) {
	root, err := filepath.EvalSymlinks(r.Root)
	if err != nil {
		return nil, 0, err
	}
	real, info, reason := resolveInside(root, rel)
	if reason != "" {
		return nil, 0, fmt.Errorf("%s can't be copied (%s)", rel, reason)
	}
	content, err := os.ReadFile(real)
	if err != nil {
		return nil, 0, err
	}
	return content, info.Mode().Perm(), nil
}

// A verdict is what IncludeFile's lines say of a path.
type verdict int

const (
	unmatched verdict = iota
	included
	leftOut // a "!pattern" matched it last
)

// matcher matches paths against IncludeFile's lines as git would match them
// against a .gitignore with those lines: it is git, asked in an empty
// repository whose only ignore rules they are.
type matcher struct{ dir string }

func newMatcher(lines []string) (*matcher, error) {
	dir, err := os.MkdirTemp("", "agentbox-include-*")
	if err != nil {
		return nil, err
	}
	m := &matcher{dir: dir}
	if _, err := output(dir, nil, "init", "--quiet", "--template="); err != nil {
		m.close()
		return nil, err
	}
	info := filepath.Join(dir, ".git", "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		m.close()
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(info, "exclude"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		m.close()
		return nil, err
	}
	return m, nil
}

func (m *matcher) close() { _ = os.RemoveAll(m.dir) }

// match is the verdict on each of paths; a folder ends in "/".
func (m *matcher) match(paths []string) (map[string]verdict, error) {
	verdicts := make(map[string]verdict, len(paths))
	if len(paths) == 0 {
		return verdicts, nil
	}
	out, err := checkIgnore(m.dir, paths, "--verbose", "--non-matching")
	if err != nil {
		return nil, fmt.Errorf("matching %s: %w", IncludeFile, err)
	}
	// Each answer is source, line number, pattern and path.
	fields := bufio.NewScanner(bytes.NewReader(out))
	fields.Buffer(nil, 1<<20)
	fields.Split(splitNUL)
	var record []string
	for fields.Scan() {
		if record = append(record, fields.Text()); len(record) < 4 {
			continue
		}
		switch pattern := record[2]; {
		case pattern == "":
		case strings.HasPrefix(pattern, "!"):
			verdicts[record[3]] = leftOut
		default:
			verdicts[record[3]] = included
		}
		record = record[:0]
	}
	return verdicts, fields.Err()
}

// checkIgnore is "git check-ignore" of paths in dir, by its ignore files and
// info/exclude, not the user's global excludes.
func checkIgnore(dir string, paths []string, args ...string) ([]byte, error) {
	if len(paths) == 0 {
		return nil, nil // git refuses an empty list
	}
	args = append([]string{"-c", "core.excludesFile=" + os.DevNull, "check-ignore", "--no-index", "-z", "--stdin"}, args...)
	cmd := gitsafe.Command(context.Background(), dir, args...)
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	// 1 says none is ignored.
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, &gitError{args: args, err: err, stderr: strings.TrimSpace(stderr.String())}
	}
	return out, nil
}

func splitNUL(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// CarriedFile is one of those files on its way to another machine.
type CarriedFile struct {
	Path    string      `json:"path"`
	Content []byte      `json:"content"`
	Mode    fs.FileMode `json:"mode"`
}

// SkipText says in words why a file isn't copied, by its Skip constant.
func SkipText(reason string) string {
	switch reason {
	case SkipSymlink:
		return "a link leading out of what may be copied"
	case SkipNodeModules:
		return "node_modules is never copied"
	case SkipBuildOutput:
		return "build output is never copied"
	case SkipLarge:
		return fmt.Sprintf("over %d MB", MaxIncludedFile>>20)
	case SkipBudget:
		return fmt.Sprintf("past %d files or %d MB in all", MaxIncludedFiles, MaxIncludedTotal>>20)
	case SkipRepository:
		return "another repository or worktree"
	case SkipSearch:
		return "too many files to search"
	case SkipIgnoreRules:
		return "a .gitignore would change what git ignores there"
	}
	return "not a file that can be read"
}
