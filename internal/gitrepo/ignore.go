package gitrepo

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A file given to an agent is ignored where it came from, maybe by rules that
// don't come with it: that repository's info/exclude, the user's own global
// excludes, a .gitignore not committed yet. Wherever it lands, git must ignore
// it before it is written, or the agent's next "git add -A", and the runner's
// push of its work in progress, take a secret with them.

// ExcludeLine is the line of a .git/info/exclude that ignores the file at rel
// and nothing else; false for a name no line can spell.
func ExcludeLine(rel string) (string, bool) {
	if rel == "" || strings.ContainsAny(rel, "\n\r\x00") {
		return "", false
	}
	escaped := strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, ` `, `\ `).Replace(rel)
	return "/" + escaped, true
}

// IgnoreIn makes worktree's git ignore each of paths by the rules an agent
// there has, its branch's and the repository's but not this user's global
// ones, adding to info/exclude those it doesn't. It answers the ones it now
// ignores: the rest are not to be written, as where the branch's own .gitignore
// brings a file back. No path may lie behind a link.
func IgnoreIn(worktree string, paths []string) ([]string, error) {
	ignored, err := ignoredIn(worktree, paths)
	if err != nil {
		return nil, err
	}
	var add []string
	for _, p := range paths {
		if slices.Contains(ignored, p) {
			continue
		}
		if line, ok := ExcludeLine(p); ok {
			add = append(add, line)
		}
	}
	if len(add) == 0 {
		return ignored, nil
	}
	exclude, err := run(worktree, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(worktree, exclude)
	}
	if err := appendLines(exclude, add); err != nil {
		return nil, err
	}
	return ignoredIn(worktree, paths)
}

func ignoredIn(worktree string, paths []string) ([]string, error) {
	out, err := checkIgnore(worktree, paths)
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

// excludeHeading says in a user's info/exclude whose lines follow.
const excludeHeading = "# Files AgentBox gave an agent, ignored so they aren't committed."

func appendLines(name string, lines []string) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	have, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var b strings.Builder
	if len(have) > 0 && have[len(have)-1] != '\n' {
		b.WriteByte('\n')
	}
	if !strings.Contains(string(have), excludeHeading) {
		b.WriteString(excludeHeading + "\n")
	}
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(b.String())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Visible is the untracked files of the checkout that git doesn't ignore: its
// user's own work, which no line added to info/exclude may hide.
func (r Repo) Visible() ([]string, error) {
	out, err := output(r.Root, nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(out, func(c rune) bool { return c == 0 }), nil
}

// TrackedAmong are those of paths that worktree's git tracks.
func TrackedAmong(worktree string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	args := []string{"--literal-pathspecs", "ls-files", "-z", "--"}
	out, err := run(worktree, append(args, paths...)...)
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), nil
}
