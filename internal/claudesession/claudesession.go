// Package claudesession moves a Claude Code session from one machine to
// another. Claude Code keeps a session as one transcript, <id>.jsonl, with
// what it spilled out of it (subagents, large tool results) in a directory
// <id>/ beside it, all in a directory named for the session's working
// directory (ProjectDir) under ~/.claude/projects. Resuming the session on
// another machine needs those files in the directory named for the working
// directory there, with the old one's path in the transcripts made the new
// one's (RewritePaths).
//
// An agent moved to another machine carries its session this way
// (internal/agent, CopyDir), and so does a pool agent whose runner is taken
// away: the runner packs the session for the hub (Pack) and the next runner
// unpacks it (Unpack).
package claudesession

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// ProjectDir is the directory under ~/.claude/projects where Claude Code
// keeps the sessions started in dir: its path with every character that isn't
// a letter or digit made a '-'.
func ProjectDir(dir string) string {
	return nonAlnum.ReplaceAllString(dir, "-")
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// ValidID reports whether id can be a session's ID: a file name, never a
// path.
func ValidID(id string) bool { return idPattern.MatchString(id) }

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// CopyDir copies src's files and directories to dst, with from made to in
// its sessions' transcripts (*.jsonl): the session's working directory, and
// every path it named in it. Anything but files and directories is left out.
func CopyDir(src, dst, from, to string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case !d.Type().IsRegular():
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".jsonl") {
			data = RewritePaths(data, from, to)
		}
		return os.WriteFile(target, data, 0o600)
	})
}

// RewritePaths replaces the directory from with to in data wherever it is a
// whole path or the start of one, not where it is the start of a longer
// name (/w/agent-1 in /w/agent-10). Nothing changes when either is "" or
// they are the same.
func RewritePaths(data []byte, from, to string) []byte {
	from = strings.TrimSuffix(from, "/")
	to = strings.TrimSuffix(to, "/")
	if from == "" || to == "" || from == to {
		return data
	}
	re := regexp.MustCompile(regexp.QuoteMeta(from) + `([/"\\\s'` + "`" + `:)]|$)`)
	return re.ReplaceAll(data, []byte(strings.ReplaceAll(to, "$", "$$")+"${1}"))
}

// cwdEntry is the archive's entry naming the working directory the session
// was packed from.
const cwdEntry = "cwd"

// MaxUnpacked is the most an archive may unpack to: a session larger than
// this isn't one.
const MaxUnpacked = 2 << 30

// Pack is session id, kept in projectDir (a directory under
// ~/.claude/projects), as a gzipped tar: its transcript, the directory
// beside it if there is one, and cwd, the working directory it ran in.
// A session projectDir doesn't have is fs.ErrNotExist.
func Pack(projectDir, id, cwd string) ([]byte, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("%q isn't a session ID", id)
	}
	transcript := filepath.Join(projectDir, id+".jsonl")
	if _, err := os.Stat(transcript); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := add(cwdEntry, []byte(cwd)); err != nil {
		return nil, err
	}
	addFile := func(file, name string) error {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		return add(name, data)
	}
	if err := addFile(transcript, id+".jsonl"); err != nil {
		return nil, err
	}
	dir := filepath.Join(projectDir, id)
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			rel, err := filepath.Rel(projectDir, p)
			if err != nil {
				return err
			}
			return addFile(p, filepath.ToSlash(rel))
		})
		if err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Unpack writes session id, packed by Pack, into projectDir, with the
// working directory it was packed from made cwd in its transcripts. owned is
// called with every directory and file it makes, for the caller to give
// them to the session's user; it may be nil. Entries that aren't the
// session's are refused.
func Unpack(data []byte, id, projectDir, cwd string, owned func(path string)) error {
	if !ValidID(id) {
		return fmt.Errorf("%q isn't a session ID", id)
	}
	if owned == nil {
		owned = func(string) {}
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	type file struct {
		name string
		data []byte
	}
	var files []file
	from, total := "", int64(0)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean(h.Name)
		if total += h.Size; total > MaxUnpacked {
			return fmt.Errorf("the session unpacks to more than %d bytes", MaxUnpacked)
		}
		b, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return err
		}
		switch {
		case name == cwdEntry:
			from = string(b)
		case name == id+".jsonl", strings.HasPrefix(name, id+"/") && !strings.Contains(name, ".."):
			files = append(files, file{name, b})
		default:
			return fmt.Errorf("%q isn't part of session %s", h.Name, id)
		}
	}
	found := false
	for _, f := range files {
		found = found || f.name == id+".jsonl"
	}
	if !found {
		return fmt.Errorf("the archive has no transcript for session %s", id)
	}
	if err := mkdirAll(projectDir, owned); err != nil {
		return err
	}
	for _, f := range files {
		target := filepath.Join(projectDir, filepath.FromSlash(f.name))
		if err := mkdirAll(filepath.Dir(target), owned); err != nil {
			return err
		}
		content := f.data
		if strings.HasSuffix(f.name, ".jsonl") {
			content = RewritePaths(content, from, cwd)
		}
		if err := os.WriteFile(target, content, 0o600); err != nil {
			return err
		}
		owned(target)
	}
	return nil
}

// mkdirAll makes dir and the directories above it that are missing, calling
// owned with each it made.
func mkdirAll(dir string, owned func(string)) error {
	if fi, err := os.Stat(dir); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s isn't a directory", dir)
		}
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := mkdirAll(parent, owned); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	owned(dir)
	return nil
}
