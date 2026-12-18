package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/mail"
	"os/exec"
	"strings"

	"agentbox/internal/github"
	"agentbox/internal/state"
)

// gitIdentity is the identity in this machine's global git config, which
// is the user's own.
var gitIdentity = func() (name, email string) {
	get := func(key string) string {
		out, _ := exec.Command("git", "config", "--global", key).Output()
		return strings.TrimSpace(string(out))
	}
	return get("user.name"), get("user.email")
}

// GitIdentity is who commits are by in project p when they are pushed with
// githubAccount ("" for the machine's default): an agent's, its pool
// runner's and the project's chat's alike, so commits and pushes come from
// the same GitHub user.
//
//  1. The project's own CommitName and CommitEmail, each where it set one.
//  2. The user's global git identity, when it is the account's: its email is
//     one GitHub lists for the account (gitHubIdentity).
//  3. Otherwise the account's own, as GitHub knows it: its name and public
//     email, or its <id>+<login>@users.noreply.github.com address, which GitHub
//     credits to it. A user whose global identity is a personal address and
//     whose projects push as a work account gets commits the work account
//     is credited for.
//  4. The global identity when the account isn't known yet: what it was before
//     AgentBox asked GitHub. Learning it happens in the background
//     (LearnGitHubIdentity), never here, so writing a .gitconfig never waits
//     on the network.
//  5. With no global identity either, the account's login and its old-style
//     noreply address; both empty when nothing is known, and git then refuses
//     to commit, which says so.
func (m *Manager) GitIdentity(p state.Project, githubAccount string) (name, email string) {
	name, email = m.accountGitIdentity(githubAccount)
	if n := strings.TrimSpace(p.CommitName); n != "" {
		name = n
	}
	if e := strings.TrimSpace(p.CommitEmail); e != "" {
		email = e
	}
	return name, email
}

// agentGitIdentity is GitIdentity for an agent's project and account. A
// project that can't be read loses only its override.
func (m *Manager) agentGitIdentity(ctx context.Context, a state.Agent) (name, email string) {
	var p state.Project
	if m.Store != nil {
		if got, err := m.Store.Project(ctx, a.Project); err == nil {
			p = got
		}
	}
	return m.GitIdentity(p, a.GitHubAccount)
}

func (m *Manager) accountGitIdentity(account string) (name, email string) {
	globalName, globalEmail := gitIdentity()
	hasGlobal := globalName != "" && globalEmail != ""
	if id, ok := m.gitHubIdentity(account); ok {
		if hasGlobal && id.Owns(globalEmail) {
			return globalName, globalEmail
		}
		return id.CommitName(), id.CommitEmail()
	}
	if hasGlobal {
		return globalName, globalEmail
	}
	login, err := m.Creds.GitHubLogin(account)
	if err != nil || login == "" {
		return "", ""
	}
	return login, login + "@users.noreply.github.com"
}

// gitHubIdentity is who account is on GitHub, as last asked of it. Not known
// yet, it asks LearnGitHubIdentity to find out for next time.
func (m *Manager) gitHubIdentity(account string) (github.Identity, bool) {
	if token, err := m.Creds.GitHubToken(account); err != nil || token == "" {
		return github.Identity{}, false
	}
	data, err := m.Creds.GitHubIdentity(account)
	var id github.Identity
	if err == nil && len(data) > 0 && json.Unmarshal(data, &id) == nil && id.Login != "" {
		return id, true
	}
	if m.LearnGitHubIdentity != nil {
		m.LearnGitHubIdentity(account)
	}
	return github.Identity{}, false
}

// CheckCommitIdentity reports whether a project's commit name and email are
// ones git can write: no line breaks or angle brackets, and an email that is
// an address. Either may be empty.
func CheckCommitIdentity(name, email string) error {
	if strings.ContainsAny(name, "<>\n\r\x00") {
		return errors.New("a commit name can't hold <, > or a line break")
	}
	if email == "" {
		return nil
	}
	if strings.ContainsAny(email, "<>\n\r\x00 \t") {
		return errors.New("a commit email can't hold spaces, <, > or a line break")
	}
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
		return errors.New("the commit email isn't an email address")
	}
	return nil
}
