package daemon

import (
	"errors"
	"net/http"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/forge"
	"agentbox/internal/forges"
)

// saveGitLabToken stores a token for a GitLab host, after checking it there:
// a token GitLab refuses is better refused now than failing inside an agent
// later. The host is gitlab.com or a self-hosted GitLab, whose API is at
// https://<host>/api/v4.
func (s *Server) saveGitLabToken(w http.ResponseWriter, r *http.Request) error {
	var req api.GitLabTokenRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	host := forge.NormalizeHost(req.Host)
	if host == "" {
		host = "gitlab.com"
	}
	if !forge.ValidHost(host) {
		return errors.New("the host is a name like gitlab.com or gitlab.example.com, without a path")
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		return errors.New("no token: paste a personal access token with the api scope")
	}
	client := forges.New(forge.Remote{Kind: forge.GitLab, Host: host}, token, s.forgeOptions(r.Context()))
	login, err := client.Login(r.Context())
	if err != nil {
		return err
	}
	if err := s.manager(nil).Creds.SaveGitLabToken(host, token, login); err != nil {
		return err
	}
	s.forgetForgeReads()
	return writeJSON(w, http.StatusOK, map[string]string{"user": login})
}

// removeGitLabToken forgets a GitLab host's token. Agents that already have
// it in their environment keep it until they restart, like a GitHub token.
func (s *Server) removeGitLabToken(w http.ResponseWriter, r *http.Request) error {
	if err := s.manager(nil).Creds.RemoveGitLabToken(r.PathValue("host")); err != nil {
		return err
	}
	s.forgetForgeReads()
	w.WriteHeader(http.StatusNoContent)
	return nil
}
