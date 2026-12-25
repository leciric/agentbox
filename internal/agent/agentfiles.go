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
	var copied []string
	for _, rel := range in.Paths() {
		content, mode, err := readAgentFile(repo, in.HasFile, rel)
		if err != nil {
			return nil, err
		}
		if in.HasFile {
			// The branch's own file stays: a pattern is broad enough to name
			// one that is ignored here and committed there.
			if _, err := root.Lstat(rel); err == nil {
				m.logf("Left %s as the branch has it", rel)
				continue
			}
		}
		err = root.MkdirAll(path.Dir(rel), 0o755)
		if err == nil {
			err = root.WriteFile(rel, content, mode)
		}
		if err != nil {
			m.logf("Skipped %s: the branch has a link or a file in the way (%v)", rel, err)
			continue
		}
		copied = append(copied, rel)
	}
	if len(copied) > 0 {
		m.logf("Copied %s from the project", listFiles(copied))
	}
	return copied, nil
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
		m.logf("Skipped %s: %s", s.Path, skipReason(s.Reason))
	}
	if err := m.Store.SetProjectSeenFiles(ctx, project, in.Paths()); err != nil {
		m.logf("Couldn't record the files given: %v", err)
	}
}

func skipReason(reason string) string {
	switch reason {
	case gitrepo.SkipSymlink:
		return "a link leading out of what may be copied"
	case gitrepo.SkipNodeModules:
		return "node_modules is never copied"
	case gitrepo.SkipBuildOutput:
		return "build output is never copied"
	case gitrepo.SkipLarge:
		return fmt.Sprintf("over %d MB", gitrepo.MaxIncludedFile>>20)
	case gitrepo.SkipBudget:
		return fmt.Sprintf("past %d files or %d MB in all", gitrepo.MaxIncludedFiles, gitrepo.MaxIncludedTotal>>20)
	case gitrepo.SkipRepository:
		return "another repository or worktree"
	case gitrepo.SkipSearch:
		return "too many files to search"
	}
	return "not a file that can be read"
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
	in, err := repo.Included()
	if err != nil {
		return nil, err
	}
	kept, err := m.Store.ProjectFiles(ctx, a.Project)
	if err != nil {
		return nil, err
	}
	if !kept.Send {
		if len(in.Files) > 0 {
			m.logf("Its %d gitignored file(s) (.env and the like) stay on this computer: the project's settings can send them", len(in.Files))
		}
		return nil, nil
	}
	if creating {
		m.reportFiles(ctx, a.Project, in)
	}
	var sent []string
	for _, rel := range in.Paths() {
		// The branch's own file stays, as in a worktree here.
		if in.HasFile && gitRun(repo.Root, "cat-file", "-e", a.BaseCommit+":"+rel) == nil {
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

// agentFilesFor lists the files a has been given, for a brief written after it
// was made: what the project's would be now, of those it can have.
func (m *Manager) agentFilesFor(ctx context.Context, a state.Agent) []string {
	if a.NoFiles {
		return nil
	}
	in, kept, err := m.AgentFiles(ctx, a.Project)
	if err != nil {
		return nil
	}
	if _, onPool := PoolOf(a); onPool {
		if !kept.Send {
			return nil
		}
		return in.Paths()
	}
	return slices.DeleteFunc(in.Paths(), func(rel string) bool {
		_, err := os.Lstat(filepath.Join(a.Worktree, rel))
		return errors.Is(err, fs.ErrNotExist)
	})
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
func (m *Manager) writeCarried(worktree string, files []gitrepo.CarriedFile) ([]string, error) {
	if len(files) == 0 {
		return nil, nil
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var written []string
	for _, f := range files {
		if !filepath.IsLocal(f.Path) || slices.ContainsFunc(strings.Split(f.Path, "/"), func(p string) bool { return strings.EqualFold(p, ".git") }) {
			m.logf("Refused %q, which isn't a file of a worktree", f.Path)
			continue
		}
		if _, err := root.Lstat(f.Path); err == nil {
			continue
		}
		err := root.MkdirAll(path.Dir(f.Path), 0o755)
		if err == nil {
			err = root.WriteFile(f.Path, f.Content, f.Mode.Perm())
		}
		if err != nil {
			m.logf("Skipped %s: %v", f.Path, err)
			continue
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
