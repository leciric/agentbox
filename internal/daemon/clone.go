package daemon

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/github"
	"agentbox/internal/state"
)

// A project added from a link is a repository cloned and then added like any
// folder. The app and the CLI do it as a job (POST /v1/projects/clone), the
// Home chat's add_project and another machine's lead (peers.go) as part of
// their own request; all of them go through cloneAndAdd, which clones with
// agent.Manager.Clone.

// badRepoURL is cloneable refusing what isn't a repository's link.
type badRepoURL string

func (u badRepoURL) Error() string {
	return fmt.Sprintf("%q isn't a repository's link: give one like https://github.com/owner/repo or git@github.com:owner/repo", string(u))
}

// cloneable refuses what can't be a repository's link on a git host: a path,
// on this machine or another (/home/…, file://, C:\…), or a host with no
// repository after it.
func cloneable(u string) error {
	ok := false
	if i := strings.Index(u, "://"); i > 0 {
		switch strings.ToLower(u[:i]) {
		case "https", "http", "ssh", "git":
			ok = true
		}
	} else if host, _, found := strings.Cut(u, ":"); found && len(host) > 1 && !strings.ContainsAny(host, `/\`) {
		// scp-like, git@github.com:owner/repo, and not a Windows drive (C:)
		ok = true
	}
	if ok && !strings.ContainsAny(u, " \t\n") {
		if _, rest, _ := strings.Cut(repoKey(u), "/"); rest != "" {
			return nil
		}
	}
	return badRepoURL(u)
}

// repoName is what a project cloned from a repository is called unless it is
// given a name: the repository's, without .git.
func repoName(u string) string {
	u = strings.TrimRight(u, "/")
	u = u[strings.LastIndexAny(u, "/:")+1:]
	return strings.TrimSuffix(u, ".git")
}

// cloneProject answers POST /v1/projects/clone. What can refuse the project
// (the link, the name, the accounts, a folder already there) is checked
// before the job starts, so the answer says so at once.
func (s *Server) cloneProject(w http.ResponseWriter, r *http.Request) error {
	var req api.CloneProjectRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	url := strings.TrimSpace(req.URL)
	if err := cloneable(url); err != nil {
		return err
	}
	add, err := s.cloneRequest(r.Context(), url, req.AddProjectRequest)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(add.Path); err == nil {
		s.releaseClone(add.Path)
		return fmt.Errorf("%s already exists: add it as it is, or clone into another folder: %w", add.Path, agent.ErrCloneDestExists)
	}
	j, err := s.launchJob("clone", add.Name, func(ctx context.Context, log io.Writer) (any, error) {
		p, err := s.cloneAndAdd(ctx, url, add, log)
		if err != nil {
			return nil, err
		}
		_, _ = fmt.Fprintf(log, "==> Added the project %s from %s\n", p.DisplayName, p.Root)
		return s.projectInfo(ctx, p), nil
	})
	if err != nil {
		s.releaseClone(add.Path) // the job, which would have, never ran
		return err
	}
	// The job holds the folder now, whatever becomes of this answer: an
	// asker that hung up before it (an ingress's timeout) and asks again
	// must find the clone underway, not a folder it may clear.
	return writeJSON(w, http.StatusAccepted, j)
}

// reserveClone holds path for one clone, from cloneRequest until
// cloneAndAdd ends (or its caller gives up, releaseClone): a second request
// for the same folder is refused while it lasts, rather than clearing the
// first's checkout as a removed project's, or failing into it and taking it
// away.
func (s *Server) reserveClone(path string) error {
	if _, busy := s.cloning.LoadOrStore(path, true); busy {
		return fmt.Errorf("%s is being cloned into already: wait for that to finish, or give the project another name: %w", path, agent.ErrCloneDestExists)
	}
	return nil
}

// releaseClone ends reserveClone's hold on path. Only the clone that holds
// it may: one whose reservation was refused never calls it.
func (s *Server) releaseClone(path string) { s.cloning.Delete(path) }

// cloneRequest checks a project to be cloned from url and fills in what it
// left out: its name, the repository's, and its folder, in the clone folder,
// which it holds for this clone (reserveClone) until cloneAndAdd ends.
// The link is the caller's to check: the Home chat may clone a repository on
// this machine, the app and another machine's lead may not (cloneable).
func (s *Server) cloneRequest(ctx context.Context, url string, add api.AddProjectRequest) (api.AddProjectRequest, error) {
	add.Create, add.CommitFiles, add.CopyToLinux = false, false, false
	add.Name = strings.TrimSpace(add.Name)
	if add.Name == "" {
		add.Name = repoName(url)
	}
	if err := s.projectNameFree(ctx, add.Name); err != nil {
		return add, err
	}
	if err := s.checkClaudeAccount(strings.TrimSpace(add.ClaudeAccount)); err != nil {
		return add, err
	}
	if err := s.checkGitHubAccount(strings.TrimSpace(add.GitHubAccount)); err != nil {
		return add, err
	}
	if _, err := s.newProjectToolAccounts(add); err != nil {
		return add, err
	}
	if s.onServer() {
		// The folder would be named on the asker's computer, and the
		// clone made on the server's.
		if strings.TrimSpace(add.Path) != "" {
			return add, s.notOnServer(api.ServerFeatureCloneFolder, "Cloning into a folder of your choice", "leave the folder out: an AgentBox server clones every project under its data directory")
		}
		if _, err := github.ParseRemote(url); err != nil {
			return add, fmt.Errorf("an AgentBox server's projects are on GitHub, where its pool's runners clone them from: %w", err)
		}
	}
	if strings.TrimSpace(add.Path) != "" {
		p, err := fullPath(add.Path)
		if err != nil {
			return add, err
		}
		add.Path = p
		return add, s.reserveClone(add.Path)
	}
	root, err := s.cloneFolder(ctx)
	if err != nil {
		return add, err
	}
	slug, err := s.store.ProjectSlug(ctx, add.Name)
	if err != nil {
		return add, err
	}
	add.Path = filepath.Join(root, slug)
	if err := s.reserveClone(add.Path); err != nil {
		return add, err
	}
	if s.onServer() {
		if err := s.clearServerCheckout(ctx, add.Path); err != nil {
			s.releaseClone(add.Path)
			return add, err
		}
	}
	return add, nil
}

// clearServerCheckout takes away what a removed project left in a server's
// checkout folder, so its link can be added again: the folder is the
// server's own, which no client could otherwise reach to clear or reuse. A
// folder a project still uses is left for the clone's check to refuse.
func (s *Server) clearServerCheckout(ctx context.Context, path string) error {
	if _, err := os.Lstat(path); err != nil {
		return nil
	}
	projects, err := s.store.Projects(ctx)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if sameFolder(p.Root, path) {
			return nil
		}
	}
	s.logf("clearing %s, left by a removed project, to clone into it again", path)
	return os.RemoveAll(path)
}

// sameFolder reports whether a and b are one folder, however spelled: a
// project's root may be stored as git resolved it, through a link.
func sameFolder(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}

// cloneAndAdd clones url into add.Path and adds it, and takes the clone away
// again if it can't be added, so asking twice doesn't find the folder in the
// way.
func (s *Server) cloneAndAdd(ctx context.Context, url string, add api.AddProjectRequest, log io.Writer) (state.Project, error) {
	defer s.releaseClone(add.Path) // cloneRequest's
	if err := s.cloneRepo(ctx, url, add.Path, strings.TrimSpace(add.GitHubAccount), log); err != nil {
		return state.Project{}, err
	}
	p, err := s.addProjectRepo(ctx, add)
	if err != nil {
		_ = os.RemoveAll(add.Path)
		return state.Project{}, err
	}
	s.logf("cloned %s into %s as the project %s", url, add.Path, p.Name)
	return p, nil
}

// cloneRepo clones a repository with the GitHub account githubAccount ("" for
// the machine's default); tests replace it with cloneHook.
func (s *Server) cloneRepo(ctx context.Context, repo, dest, githubAccount string, log io.Writer) error {
	if s.cloneHook != nil {
		return s.cloneHook(ctx, repo, dest)
	}
	return s.manager(s.cfg.Log).Clone(ctx, repo, dest, githubAccount, log)
}

// cloneFolder is where a project added from a link is cloned when no folder
// was chosen for it: Settings.CloneFolder, or ~/src.
func (s *Server) cloneFolder(ctx context.Context) (string, error) {
	if s.onServer() {
		// A server's projects are its own, under its data directory.
		return s.cfg.Paths.ServerProjects(), nil
	}
	if dir, err := s.store.Setting(ctx, state.SettingCloneFolder); err != nil || dir != "" {
		return dir, err
	}
	if s.cloneRoot != "" {
		return s.cloneRoot, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "src"), nil
}

// fullPath is a folder given in a request as a full path, ~/ standing for the
// home folder.
func fullPath(p string) (string, error) {
	given := p
	p = strings.TrimSpace(p)
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q isn't a full path: give the folder from /", given)
	}
	return filepath.Clean(p), nil
}

// projectNameOf is what a project cloned for another machine is called: the
// repository's name, or that with -2, -3… when it's taken here.
func (s *Server) projectNameOf(ctx context.Context, repo string) (string, error) {
	base := strings.TrimSuffix(path.Base(strings.TrimRight(repoKey(repo), "/")), ".git")
	name := base
	for n := 2; s.projectNameFree(ctx, name) != nil; n++ {
		if n > 50 {
			return "", fmt.Errorf("every name like %s is taken by another project here", base)
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
	return name, nil
}
