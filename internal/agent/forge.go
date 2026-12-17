package agent

import (
	"context"
	"fmt"
	"strings"

	"agentbox/internal/forge"
	"agentbox/internal/forges"
	"agentbox/internal/state"
)

// GitLab for agents, as GitHub is: when GitLab is turned on
// (state.SettingForgeGitLab) and an agent's project pushes to a GitLab host
// AgentBox has a token for, the agent gets the token as GITLAB_TOKEN, with
// GITLAB_HOST, and a git credential helper that answers for that host with
// it, so `git push` works over HTTPS and glab works if a project installs
// it. Pull requests themselves go through `agentbox pr`, which the daemon
// answers (internal/daemon/selfpr.go).

// gitLabFor is the GitLab host and token an agent of project pushes with, or
// "" for both when the project isn't on GitLab, GitLab is off, or there is no
// token for its host.
func (m *Manager) gitLabFor(ctx context.Context, project string) (host, token string) {
	if m.Store == nil {
		return "", ""
	}
	on, err := m.Store.Flag(ctx, state.SettingForgeGitLab)
	if err != nil || !on {
		return "", ""
	}
	p, err := m.Store.Project(ctx, project)
	if err != nil || p.Root == "" {
		return "", ""
	}
	hosts, err := m.Creds.GitLabHosts()
	if err != nil {
		return "", ""
	}
	opt := forges.Options{GitLab: true}
	for _, h := range hosts {
		opt.GitLabHosts = append(opt.GitLabHosts, h.Host)
	}
	r, err := forges.RemoteOf(p.Root, opt)
	if err != nil || r.Kind != forge.GitLab {
		return "", ""
	}
	token, err = m.Creds.GitLabToken(r.Host)
	if err != nil || token == "" {
		return "", ""
	}
	return r.Host, token
}

// forgeName is what the brief calls the project's forge: "GitLab" for a
// GitLab project its agents have a token for, "" otherwise (GitHub, or none).
func (m *Manager) forgeName(ctx context.Context, project string) string {
	if host, _ := m.gitLabFor(ctx, project); host != "" {
		return "GitLab"
	}
	return ""
}

// gitLabEnv is the env file's lines for a GitLab host's token.
func gitLabEnv(host, token string) string {
	if host == "" || token == "" {
		return ""
	}
	return "export GITLAB_TOKEN=" + shellQuote(token) + "\nexport GITLAB_HOST=" + shellQuote(host) + "\n"
}

// gitLabCredentialHelper answers git's credential requests for the GitLab
// host with GITLAB_TOKEN, as GitLab takes a token for any user name with
// oauth2 the conventional one. It reads the variable at the time, so a token
// moved on in the env file reaches the next push without rewriting this.
const gitLabCredentialHelper = `!f() { test "$1" = get && test -n "$GITLAB_TOKEN" || return 0; echo username=oauth2; echo "password=$GITLAB_TOKEN"; }; f`

// withGitLab adds the GitLab host's credential helper to a ~/.gitconfig, and
// rewrites its SSH remotes to HTTPS, since an agent gets a token but never
// an SSH key. A host with a port keeps the port for HTTPS only.
func withGitLab(config, host string) string {
	if host == "" {
		return config
	}
	name, _, _ := strings.Cut(host, ":")
	return config + fmt.Sprintf(`[credential "https://%[1]s"]
	helper =
	helper = %[3]s
[url "https://%[1]s/"]
	insteadOf = git@%[2]s:
	insteadOf = ssh://git@%[2]s/
`, host, name, gitQuote(gitLabCredentialHelper))
}
