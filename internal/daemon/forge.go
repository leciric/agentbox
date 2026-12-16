package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"agentbox/internal/forge"
	"agentbox/internal/forges"
	"agentbox/internal/github"
	"agentbox/internal/state"
)

// The forge layer, as the daemon sees it: which forge a project's remote is
// on, the token for it, and the client. Everything that reads pull requests
// goes through forgeFor, never through internal/github directly.

// errNoGitHubToken means the project has no GitHub account with a token, so
// pull requests are quietly unavailable rather than an error: most projects
// never share one. A GitLab project with no token for its host is the same
// failure, and carries the same error.
var errNoGitHubToken = errors.New("no GitHub token for this project")

// forgeOptions is what decides a project's forge: whether GitLab is on, and
// the GitLab hosts AgentBox has a token for.
func (s *Server) forgeOptions(ctx context.Context) forges.Options {
	opt := forges.Options{GitHubAPI: s.cfg.GitHubAPI, GitLabAPI: s.cfg.GitLabAPI}
	opt.GitLab, _ = s.store.Flag(ctx, state.SettingForgeGitLab)
	if opt.GitLab {
		hosts, _ := s.manager(nil).Creds.GitLabHosts()
		for _, h := range hosts {
			opt.GitLabHosts = append(opt.GitLabHosts, h.Host)
		}
	}
	return opt
}

// remoteOf is the forge, host and repository a project pushes to. Its errors
// are github's (ErrNoRepo, ErrNoOrigin, NotGitHubError), which the app
// explains.
func (s *Server) remoteOf(ctx context.Context, p state.Project) (forge.Remote, error) {
	return forges.RemoteOf(p.Root, s.forgeOptions(ctx))
}

// forgeToken is the token a project, or one of its agents with its own GitHub
// account, reads its forge with: the GitHub account's on GitHub, the host's
// on GitLab. "" with errNoGitHubToken when there is none.
func (s *Server) forgeToken(p state.Project, r forge.Remote, githubAccount string) (string, error) {
	m := s.manager(nil)
	var token string
	var err error
	if r.Kind == forge.GitLab {
		token, err = m.Creds.GitLabToken(r.Host)
	} else {
		account, accErr := m.GitHubAccountFor(p, githubAccount)
		if accErr != nil {
			if errors.As(accErr, new(*fs.PathError)) {
				return "", fmt.Errorf("reading the GitHub accounts: %w", accErr)
			}
			return "", errNoGitHubToken
		}
		token, err = m.Creds.GitHubToken(account)
	}
	if err != nil && errors.As(err, new(*fs.PathError)) {
		return "", fmt.Errorf("reading the token: %w", err)
	}
	if err != nil || token == "" {
		return "", errNoGitHubToken
	}
	return token, nil
}

// forgeFor resolves the forge client and repository for a project, using
// its account, or the machine's default when it doesn't pick one. It returns
// errNoGitHubToken or github.ErrNoRepo when pull requests aren't available:
// a project with no forge remote has nothing to read, while one without a
// token has something to read and no way to, which githubErrorFor tells
// apart. github.ErrNoRepo itself comes in the two shapes remoteProblemOf
// tells apart. The repository is returned alongside errNoGitHubToken, so the
// error can name what wasn't read.
func (s *Server) forgeFor(p state.Project) (forge.Forge, forge.Repo, error) {
	return s.forgeForAgent(context.Background(), p, "")
}

// forgeForAgent is forgeFor with an agent's own GitHub account, when it has
// one other than its project's.
func (s *Server) forgeForAgent(ctx context.Context, p state.Project, githubAccount string) (forge.Forge, forge.Repo, error) {
	r, err := s.remoteOf(ctx, p)
	if err != nil {
		return nil, forge.Repo{}, err
	}
	token, err := s.forgeToken(p, r, githubAccount)
	if err != nil {
		return nil, r.Repo, err
	}
	return forges.New(r, token, s.forgeOptions(ctx)), r.Repo, nil
}

// pullsAbsent reports whether err, from forgeFor, says a project has no pull
// requests to read (no forge remote, or no account to read it with) as
// opposed to a read failing, after which they are unknown. Any other error is
// a read that failed (git, or the credentials' files), which says nothing
// either way.
func pullsAbsent(err error) bool {
	return errors.Is(err, errNoGitHubToken) || errors.Is(err, github.ErrNoRepo)
}

// githubOnlyFor is forgeFor for what only GitHub does (issues, retargeting a
// stack's pull requests): a project on another forge answers like one whose
// origin isn't on GitHub.
func (s *Server) githubOnlyFor(p state.Project) (github.Client, github.Repo, error) {
	f, repo, err := s.forgeFor(p)
	if err != nil {
		return github.Client{}, repo, err
	}
	c, ok := f.(github.Client)
	if !ok {
		return github.Client{}, repo, &github.NotGitHubError{Remote: f.Kind().Name() + " " + repo.String()}
	}
	return c, repo, nil
}

// What only some forges do. GitHub's client has all of these; the daemon asks
// for each where it needs it and does without on another forge.

// stackForge retargets the pull requests stacked on a merged one.
type stackForge interface {
	PullRequestsOnto(ctx context.Context, repo github.Repo, branch string) ([]github.PullRequest, error)
	Retarget(ctx context.Context, repo github.Repo, number int, base string) error
}

// watchRepository is one look at a repository's pull requests, with what
// opts asks for besides where the forge can read it (GitHub), and without
// where it can't.
func watchRepository(ctx context.Context, client forge.Forge, repo github.Repo, numbers []int, opts github.WatchOptions) (github.Watch, error) {
	if c, ok := client.(interface {
		WatchRepository(ctx context.Context, repo github.Repo, numbers []int, opts github.WatchOptions) (github.Watch, error)
	}); ok {
		return c.WatchRepository(ctx, repo, numbers, opts)
	}
	return client.WatchPullRequests(ctx, repo, numbers)
}

// slowdown is how much to stretch a poll's interval when the account's
// budget runs low: 1 on a forge that doesn't say.
func slowdown(client forge.Forge) float64 {
	if c, ok := client.(interface{ Slowdown() float64 }); ok {
		return c.Slowdown()
	}
	return 1
}

// closePullRequest closes a pull request without merging it.
func closePullRequest(ctx context.Context, client forge.Forge, repo github.Repo, number int) error {
	c, ok := client.(interface {
		ClosePullRequest(ctx context.Context, repo github.Repo, number int) error
	})
	if !ok {
		return fmt.Errorf("closing a pull request isn't supported on %s: %w", client.Kind().Name(), forge.ErrUnsupported)
	}
	return c.ClosePullRequest(ctx, repo, number)
}

// pullRequestDetailAt reads a pull request's detail, at its head when the
// forge can use it to read the check runs alongside.
func pullRequestDetailAt(ctx context.Context, client forge.Forge, repo github.Repo, number int, head string) (github.PullRequestDetail, error) {
	if c, ok := client.(interface {
		PullRequestDetailAt(ctx context.Context, repo github.Repo, number int, head string) (github.PullRequestDetail, error)
	}); ok {
		return c.PullRequestDetailAt(ctx, repo, number, head)
	}
	return client.PullRequestDetail(ctx, repo, number)
}
