package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// A new worktree has none of the files git ignores, so an agent is given
// copies of some: the main checkout's .env files, and what the repository's
// .worktreeinclude adds (gitrepo.Included). They are secrets, so they stay on
// this computer unless the user turned sending them on for the project, and
// an agent made without them (--no-env, or a fork's pull request) never gets
// them, wherever it goes.

// AgentFiles is what a new agent of project would be given now.
func (m *Manager) AgentFiles(ctx context.Context, project string) (gitrepo.Included, state.ProjectFiles, error) {
	_, repo, err := m.project(ctx, project)
	if err != nil {
		return gitrepo.Included{}, state.ProjectFiles{}, err
	}
	in, err := repo.Included()
	if err != nil {
		return gitrepo.Included{}, state.ProjectFiles{}, err
	}
	kept, err := m.Store.ProjectFiles(ctx, project)
	return in, kept, err
}

// copyAgentFiles gives a new agent's worktree on this computer its files, and
// answers those it copied.
func (m *Manager) copyAgentFiles(ctx context.Context, project string, repo gitrepo.Repo, worktree string) ([]string, error) {
	in, err := repo.Included()
	if err != nil {
		return nil, err
	}
	m.reportFiles(ctx, project, in)
	// Never through a link the agent's branch put in the worktree, which
	// would write a secret wherever it points.
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var free []string
	for _, rel := range in.Paths() {
		if in.HasFile {
			// The branch's own file stays: a pattern is broad enough to name
			// one that is ignored here and committed there.
			if _, err := root.Lstat(rel); err == nil || linked(root, path.Dir(rel)) {
				m.logf("Left %s as the branch has it", rel)
				continue
			}
		}
		// Nothing goes through a link of the branch's, to where git wouldn't
		// ignore it.
		if linked(root, rel) {
			m.logf("Skipped %s: the branch has a link or a file in the way", rel)
			continue
		}
		free = append(free, rel)
	}
	ignored, err := gitrepo.IgnoreIn(worktree, free)
	if err != nil {
		return nil, fmt.Errorf("ignoring the files in the worktree: %w", err)
	}
	var copied []string
	for _, rel := range free {
		if !slices.Contains(ignored, rel) {
			m.logf(leftUnignored, rel)
			continue
		}
		content, mode, err := readAgentFile(repo, in.HasFile, rel)
		if err != nil {
			return nil, err
		}
		if err := writeIn(root, rel, content, mode); err != nil {
			return nil, fmt.Errorf("copying %s: %w", rel, err)
		}
		copied = append(copied, rel)
	}
	if len(copied) > 0 {
		m.logf("Copied %s from the project", listFiles(copied))
	}
	return copied, nil
}

// leftUnignored is the log's line for a file not written because git, where it
// would land, wouldn't ignore it.
const leftUnignored = "Left out %s: the branch doesn't ignore it, so it could be committed"

func writeIn(root *os.Root, rel string, content []byte, mode fs.FileMode) error {
	if err := root.MkdirAll(path.Dir(rel), 0o755); err != nil {
		return err
	}
	return root.WriteFile(rel, content, mode)
}

// linked reports a link at rel or above it in root, or a file where one of its
// folders would be.
func linked(root *os.Root, rel string) bool {
	for p := rel; p != "."; p = path.Dir(p) {
		info, err := root.Lstat(p)
		if err == nil && (info.Mode()&fs.ModeSymlink != 0 || (p != rel && !info.IsDir())) {
			return true
		}
	}
	return false
}

// readAgentFile reads one of the project's files. Without a .worktreeinclude a
// .env file is read wherever a link of the user's leads, as it always was.
func readAgentFile(repo gitrepo.Repo, hasFile bool, rel string) ([]byte, fs.FileMode, error) {
	if hasFile {
		return repo.ReadIncluded(rel)
	}
	src := filepath.Join(repo.Root, rel)
	info, err := os.Stat(src)
	if err != nil {
		return nil, 0, err
	}
	content, err := os.ReadFile(src)
	return content, info.Mode().Perm(), err
}

// reportFiles names in the create's log what is new since the last agent, the
// file being in the repository for anyone who can change it, and what was
// left out.
func (m *Manager) reportFiles(ctx context.Context, project string, in gitrepo.Included) {
	kept, err := m.Store.ProjectFiles(ctx, project)
	if err != nil {
		m.logf("Couldn't compare the files with the last agent's: %v", err)
	}
	var added []string
	for _, f := range in.Files {
		// Before the first agent, .env files are what it always got.
		if (kept.Seen == nil && f.Listed) || (kept.Seen != nil && !slices.Contains(kept.Seen, f.Path)) {
			added = append(added, f.Path)
		}
	}
	if len(added) > 0 {
		m.logf("New since the last agent: %s (the project's settings list what agents are given)", listFiles(added))
	}
	for i, s := range in.Skipped {
		if i == maxListed {
			m.logf("Skipped %d more: the project's settings list them", len(in.Skipped)-i)
			break
		}
		m.logf("Skipped %s: %s", s.Path, gitrepo.SkipText(s.Reason))
	}
	if err := m.Store.SetProjectSeenFiles(ctx, project, in.Paths()); err != nil {
		m.logf("Couldn't record the files given: %v", err)
	}
}

// maxListed is how many files a log line or a brief names.
const maxListed = 30

func listFiles(files []string) string {
	if len(files) <= maxListed {
		return strings.Join(files, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(files[:maxListed], ", "), len(files)-maxListed)
}

// sendAgentFiles writes a's files into its runner's pod, when the project
// sends them off this computer, and answers those written.
func (m *Manager) sendAgentFiles(ctx context.Context, a state.Agent, repo gitrepo.Repo, creating bool) ([]string, error) {
	if a.NoFiles {
		return nil, nil
	}
	kept, err := m.Store.ProjectFiles(ctx, a.Project)
	if err != nil {
		return nil, err
	}
	if !kept.Send {
		// Only to say so: nothing that goes wrong in looking stops the agent.
		if in, err := repo.Included(); err == nil && len(in.Files) > 0 {
			m.logf("Its %d gitignored file(s) (.env and the like) stay on this computer: the project's settings can send them", len(in.Files))
		}
		return nil, nil
	}
	in, err := repo.Included()
	if err != nil {
		return nil, err
	}
	if creating {
		m.reportFiles(ctx, a.Project, in)
	}
	places, err := m.prepareInMachine(ctx, a, in.Paths())
	if err != nil {
		return nil, err
	}
	var sent []string
	for _, rel := range in.Paths() {
		switch places[rel] {
		case placeFree:
		case placeTaken:
			m.logf("Left %s as the branch has it", rel)
			continue
		default:
			m.logf(leftUnignored, rel)
			continue
		}
		content, mode, err := readAgentFile(repo, in.HasFile, rel)
		if err != nil {
			return nil, err
		}
		if err := m.Runtime.WriteFile(ctx, a.Instance, path.Join(a.Worktree, rel), content, m.User.UID, m.User.GID, mode); err != nil {
			return nil, fmt.Errorf("sending %s: %w", rel, err)
		}
		sent = append(sent, rel)
	}
	if len(sent) > 0 {
		m.logf("Sent %s from the project to its runner", listFiles(sent))
	}
	return sent, nil
}

// What prepareInMachine says of a path.
const (
	placeFree  = 'w' // nothing is there, and git ignores it
	placeTaken = 't' // the worktree has something there, or in the way
)

// prepareScript takes, after the worktree, each path with its info/exclude
// line. It prints each path after a letter: t for one taken, w for one git
// ignores, added to info/exclude if need be, u for one it still doesn't.
const prepareScript = `cd -- "$1" || exit 1; shift
g() { git -c safe.directory='*' -c core.excludesFile=/dev/null "$@"; }
x=$(g rev-parse --git-path info/exclude) || exit 1
mkdir -p -- "$(dirname -- "$x")" || exit 1
while [ $# -ge 2 ]; do
  f=$1 line=$2; shift 2
  if [ -e "$f" ] || [ -L "$f" ]; then printf 't%s\0' "$f"; continue; fi
  d=$f
  while d=$(dirname -- "$d"); [ "$d" != . ]; do
    if [ -L "$d" ] || { [ -e "$d" ] && [ ! -d "$d" ]; }; then printf 't%s\0' "$f"; continue 2; fi
  done
  if ! g check-ignore -q --no-index -- "$f"; then
    if [ -n "$line" ]; then printf '\n%s\n' "$line" >>"$x" || exit 1; fi
    g check-ignore -q --no-index -- "$f" || { printf 'u%s\0' "$f"; continue; }
  fi
  printf 'w%s\0' "$f"
done`

// prepareInMachine readies a's worktree in its machine for paths: which it has
// room for, and each of those ignored there before it is written. The machine
// is asked: its runner put back a branch, and work in progress, that this
// computer may not have, and its clone has none of this computer's ignore
// rules.
func (m *Manager) prepareInMachine(ctx context.Context, a state.Agent, paths []string) (map[string]byte, error) {
	places := map[string]byte{}
	if len(paths) == 0 {
		return places, nil
	}
	argv := []string{"sh", "-c", prepareScript, "sh", a.Worktree}
	for _, p := range paths {
		line, _ := gitrepo.ExcludeLine(p)
		argv = append(argv, p, line)
	}
	out, err := m.Runtime.Exec(ctx, a.Instance, argv...)
	if err != nil {
		return nil, fmt.Errorf("making the worktree ignore the project's files: %w", err)
	}
	for _, record := range strings.Split(out, "\x00") {
		if record != "" {
			places[record[1:]] = record[0]
		}
	}
	return places, nil
}

// agentFilesFor lists the files a was given, for a brief written after it was
// made.
func (m *Manager) agentFilesFor(ctx context.Context, a state.Agent) []string {
	given, known, err := m.Store.AgentGivenFiles(ctx, a.Project, a.Name)
	if err != nil {
		return nil
	}
	_, onPool := PoolOf(a)
	if !known {
		// Made before this was recorded: a pool's got none, and one here
		// the .env files.
		_, repo, err := m.project(ctx, a.Project)
		if err != nil || onPool {
			return nil
		}
		if given, err = repo.EnvFiles(); err != nil {
			return nil
		}
	}
	if onPool {
		return given
	}
	return m.filesThere(a, given)
}

// filesThere are those of files that a's worktree on this computer has.
func (m *Manager) filesThere(a state.Agent, files []string) []string {
	return slices.DeleteFunc(slices.Clone(files), func(rel string) bool {
		_, err := os.Lstat(filepath.Join(a.Worktree, rel))
		return errors.Is(err, fs.ErrNotExist)
	})
}

// filesOnNewBase looks again at the files a new agent was given, once its
// untouched worktree was moved to a newer base (moveToBase), whose ignore rules
// are others: one it doesn't ignore goes, rather than be committed, and one
// it has itself is the branch's now.
func (m *Manager) filesOnNewBase(ctx context.Context, a state.Agent, files []string) error {
	tracked, err := gitrepo.TrackedAmong(a.Worktree, files)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(a.Worktree)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	var given []string
	for _, rel := range files {
		if _, err := root.Lstat(rel); err == nil && !slices.Contains(tracked, rel) && !linked(root, rel) {
			given = append(given, rel)
		}
	}
	ignored, err := gitrepo.IgnoreIn(a.Worktree, given)
	if err != nil {
		return fmt.Errorf("ignoring the files in the worktree: %w", err)
	}
	var kept []string
	for _, rel := range given {
		if slices.Contains(ignored, rel) {
			kept = append(kept, rel)
			continue
		}
		m.logf(leftUnignored, rel)
		if err := root.Remove(rel); err != nil {
			return err
		}
	}
	m.recordFiles(ctx, a, kept)
	return nil
}

// recordFiles keeps what a's machine was just given.
func (m *Manager) recordFiles(ctx context.Context, a state.Agent, files []string) {
	if err := m.Store.SetAgentGivenFiles(ctx, a.Project, a.Name, files); err != nil {
		m.logf("Couldn't record the files %s was given: %v", a.Ref(), err)
	}
}

// carriedFiles reads a's files to go with it to another computer: none unless
// its project sends them off this one.
func (m *Manager) carriedFiles(ctx context.Context, a state.Agent, repo gitrepo.Repo) ([]gitrepo.CarriedFile, error) {
	if a.NoFiles {
		return nil, nil
	}
	kept, err := m.Store.ProjectFiles(ctx, a.Project)
	if err != nil || !kept.Send {
		return nil, err
	}
	in, err := repo.Included()
	if err != nil {
		return nil, err
	}
	var files []gitrepo.CarriedFile
	for _, rel := range in.Paths() {
		content, mode, err := readAgentFile(repo, in.HasFile, rel)
		if err != nil {
			return nil, err
		}
		files = append(files, gitrepo.CarriedFile{Path: rel, Content: content, Mode: mode})
	}
	if len(files) > 0 {
		m.logf("Sending %s from the project with it", listFiles(in.Paths()))
	}
	return files, nil
}

// writeCarried writes the files an arriving agent brought into its worktree,
// and answers those written. The sender chose the paths: none may leave the
// worktree or reach its .git, and what the branch has stays.
func (m *Manager) writeCarried(repo gitrepo.Repo, worktree string, files []gitrepo.CarriedFile) ([]string, error) {
	if len(files) == 0 {
		return nil, nil
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	// Ignoring one of these would hide this user's own file of that name.
	own, err := repo.Visible()
	if err != nil {
		return nil, err
	}
	var free []gitrepo.CarriedFile
	var paths []string
	for _, f := range files {
		if !filepath.IsLocal(f.Path) || strings.ContainsRune(f.Path, 0) || slices.ContainsFunc(strings.Split(f.Path, "/"), func(p string) bool { return strings.EqualFold(p, ".git") }) {
			m.logf("Refused %q, which isn't a file of a worktree", f.Path)
			continue
		}
		if strings.EqualFold(path.Base(f.Path), ".gitignore") {
			m.logf("Refused %q, which would change what git ignores", f.Path)
			continue
		}
		if _, err := root.Lstat(f.Path); err == nil || linked(root, f.Path) {
			continue
		}
		if slices.Contains(own, f.Path) {
			m.logf("Left out %s: your checkout has a file of that name that git doesn't ignore", f.Path)
			continue
		}
		free = append(free, f)
		paths = append(paths, f.Path)
	}
	// This computer's repository may ignore none of what the other's did.
	ignored, err := gitrepo.IgnoreIn(worktree, paths)
	if err != nil {
		return nil, fmt.Errorf("ignoring the files in the worktree: %w", err)
	}
	var written []string
	for _, f := range free {
		if !slices.Contains(ignored, f.Path) {
			m.logf(leftUnignored, f.Path)
			continue
		}
		if err := writeIn(root, f.Path, f.Content, f.Mode.Perm()); err != nil {
			return nil, fmt.Errorf("writing %s: %w", f.Path, err)
		}
		written = append(written, f.Path)
	}
	return written, nil
}

// briefFiles keeps the brief short, which is sent with every model call.
func briefFiles(files []string) []string {
	if len(files) <= maxListed {
		return files
	}
	return append(slices.Clone(files[:maxListed]), fmt.Sprintf("and %d more", len(files)-maxListed))
}
