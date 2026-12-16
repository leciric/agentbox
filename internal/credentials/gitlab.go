package credentials

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agentbox/internal/forge"
)

// GitLab tokens are kept per host rather than as named accounts: a project's
// remote names its host, gitlab.com or a self-hosted GitLab, and that picks
// the token, so there is nothing for a project to choose. Agents of a project
// whose remote is on that host get it as GITLAB_TOKEN, with GITLAB_HOST, the
// way they get GH_TOKEN, so git pushes over HTTPS and glab works if a
// project installs it.

// GitLabDir holds one "<host>.token" per GitLab host, and its "<host>.login".
func (s Store) GitLabDir() string { return filepath.Join(s.Dir, "gitlab") }

// GitLabHost is one stored GitLab token's host and who it belongs to.
type GitLabHost struct {
	Host    string
	Login   string
	SavedAt time.Time
}

func gitLabHost(host string) (string, error) {
	host = forge.NormalizeHost(host)
	if !forge.ValidHost(host) {
		return "", fmt.Errorf("%q is not a GitLab host name, like gitlab.com or gitlab.example.com", host)
	}
	return host, nil
}

// GitLabTokenPath is where a host's token is stored. A port is kept in the
// file name with its colon replaced, which no host name contains.
func (s Store) GitLabTokenPath(host string) string {
	return filepath.Join(s.GitLabDir(), strings.ReplaceAll(host, ":", "_")+tokenSuffix)
}

func (s Store) gitLabLoginPath(host string) string {
	return filepath.Join(s.GitLabDir(), strings.ReplaceAll(host, ":", "_")+loginSuffix)
}

// SaveGitLabToken stores a host's token, and who it belongs to when login is
// known, replacing any token the host had.
func (s Store) SaveGitLabToken(host, token, login string) error {
	host, err := gitLabHost(host)
	if err != nil {
		return err
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return errors.New("token must be a single non-empty line")
	}
	if err := os.MkdirAll(s.GitLabDir(), 0o700); err != nil {
		return err
	}
	if err := writeTokenFile(s.GitLabTokenPath(host), token); err != nil {
		return err
	}
	if login = strings.TrimSpace(login); login == "" {
		if err := os.Remove(s.gitLabLoginPath(host)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeTokenFile(s.gitLabLoginPath(host), login)
}

// GitLabToken is a host's token, or "" when there is none.
func (s Store) GitLabToken(host string) (string, error) {
	host, err := gitLabHost(host)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(s.GitLabTokenPath(host))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

// GitLabHosts lists the hosts with a token, in name order.
func (s Store) GitLabHosts() ([]GitLabHost, error) {
	entries, err := os.ReadDir(s.GitLabDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []GitLabHost
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), tokenSuffix)
		if !ok || e.IsDir() {
			continue
		}
		h := GitLabHost{Host: strings.ReplaceAll(name, "_", ":")}
		if info, err := e.Info(); err == nil {
			h.SavedAt = info.ModTime()
		}
		if b, err := os.ReadFile(s.gitLabLoginPath(h.Host)); err == nil {
			h.Login = strings.TrimSpace(string(b))
		}
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out, nil
}

// RemoveGitLabToken forgets a host's token. Forgetting one that isn't there
// is not an error.
func (s Store) RemoveGitLabToken(host string) error {
	host, err := gitLabHost(host)
	if err != nil {
		return err
	}
	for _, path := range []string{s.GitLabTokenPath(host), s.gitLabLoginPath(host)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
