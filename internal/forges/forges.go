// Package forges picks a project's forge from its git remote, and makes the
// client for it: internal/github for github.com, internal/gitlab for
// gitlab.com and the self-hosted GitLab hosts AgentBox has a token for.
//
// GitHub is read first and exactly as before, so a GitHub project resolves to
// the same repository it always did, and a remote that is neither keeps
// github's NotGitHubError, which the app explains. GitLab is behind a flag
// (state.SettingForgeGitLab), off until it has run against a real gitlab.com
// repository; with it off, a GitLab project is what it was before: one with
// no GitHub remote.
//
// Bitbucket Cloud comes next: a Kind, bitbucket.org here, and an
// implementation of forge.Forge over its REST API 2.0 (see the pull request
// that added this package for what maps to what).
package forges

import (
	"net/http"
	"os/exec"
	"strings"

	"agentbox/internal/forge"
	"agentbox/internal/github"
	"agentbox/internal/gitlab"
)

// Options is what decides and builds a forge, beyond the remote itself.
type Options struct {
	// GitLab turns GitLab on.
	GitLab bool
	// GitLabHosts are the self-hosted GitLab hosts AgentBox has a token for;
	// gitlab.com is always one. A host may carry a port, for its API.
	GitLabHosts []string
	// GitHubAPI and GitLabAPI point the clients at a stub; "" is the real one.
	GitHubAPI string
	GitLabAPI string
	HTTP      *http.Client
}

// Detect reads which forge, host and repository a git remote URL is.
func Detect(remote string, opt Options) (forge.Remote, error) {
	repo, err := github.ParseRemote(remote)
	if err == nil {
		return forge.Remote{Kind: forge.GitHub, Host: "github.com", Repo: repo}, nil
	}
	if !opt.GitLab {
		return forge.Remote{}, err
	}
	host, path, ok := forge.SplitRemote(remote)
	if !ok {
		return forge.Remote{}, err
	}
	if gl := gitLabHost(host, opt.GitLabHosts); gl != "" {
		return forge.Remote{Kind: forge.GitLab, Host: gl, Repo: forge.NestedRepo(path)}, nil
	}
	return forge.Remote{}, err
}

// gitLabHost is the stored host a remote's host is, port and all, or "" when
// it isn't a GitLab host AgentBox knows. A remote's host never has the port
// (git@host:path has none, and the API's port isn't the SSH one), so hosts
// match by name.
func gitLabHost(host string, hosts []string) string {
	if host == gitlab.DefaultHost {
		return host
	}
	for _, h := range hosts {
		h = forge.NormalizeHost(h)
		name, _, _ := strings.Cut(h, ":")
		if name == host || h == host {
			return h
		}
	}
	return ""
}

// RemoteOf finds the forge a checkout pushes to, from its origin.
func RemoteOf(root string, opt Options) (forge.Remote, error) {
	out, err := exec.Command("git", "-C", root, "remote", "get-url", "origin").Output()
	if err != nil {
		// github.RepoOf says it the way the daemon already explains.
		_, err := github.RepoOf(root)
		return forge.Remote{}, err
	}
	return Detect(string(out), opt)
}

// New is the client for a remote's forge, with token.
func New(r forge.Remote, token string, opt Options) forge.Forge {
	if r.Kind == forge.GitLab {
		return gitlab.Client{Host: r.Host, Token: token, BaseURL: opt.GitLabAPI, HTTP: opt.HTTP}
	}
	return github.Client{Token: token, BaseURL: opt.GitHubAPI, HTTP: opt.HTTP}
}

// Refused is the forge's own reason for a 403 or 404, or "".
func Refused(err error) string {
	if r := github.Refused(err); r != "" {
		return r
	}
	return gitlab.Refused(err)
}
