package daemon

import (
	"context"
	"encoding/json"
	"time"

	"agentbox/internal/github"
)

// identityWait is how long asking GitHub who an account is may take.
const identityWait = 15 * time.Second

// saveGitHubIdentity keeps who account is when it commits
// (agent.Manager.GitIdentity), so writing a .gitconfig never asks GitHub.
func (s *Server) saveGitHubIdentity(account string, id github.Identity) {
	data, err := json.Marshal(id)
	if err == nil {
		err = s.manager(nil).Creds.SaveGitHubIdentity(account, data)
	}
	if err != nil {
		s.logf("remembering who the GitHub account %q commits as: %v", account, err)
	}
}

// learnGitHubIdentity is agent.Manager.LearnGitHubIdentity: it asks GitHub
// who account is, in the background and once at a time for each account, and
// writes the chats' git config again when it finds out. An account GitHub
// can't answer for keeps committing as before, and is asked again next time
// it is needed.
func (s *Server) learnGitHubIdentity(account string) {
	s.identityMu.Lock()
	if s.identityLearning == nil {
		s.identityLearning = map[string]bool{}
	}
	if s.identityLearning[account] {
		s.identityMu.Unlock()
		return
	}
	s.identityLearning[account] = true
	s.identityMu.Unlock()
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	// Tracked with the account checks, so Run doesn't return while one is
	// about to write its answer beside the token.
	s.bgChecks.Go(func() {
		defer func() {
			s.identityMu.Lock()
			delete(s.identityLearning, account)
			s.identityMu.Unlock()
		}()
		if s.learnGitHubIdentityNow(ctx, account) && ctx.Err() == nil {
			s.reconfigureLeads(ctx)
		}
	})
}

// learnGitHubIdentityNow asks GitHub who account is and keeps the answer,
// reporting whether it did. The token goes to GitHub only, never to a log:
// an error is GitHub's answer, which doesn't carry it.
func (s *Server) learnGitHubIdentityNow(ctx context.Context, account string) bool {
	token, err := s.manager(nil).Creds.GitHubToken(account)
	if err != nil || token == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, identityWait)
	defer cancel()
	id, err := s.gitHub(token).Identity(github.WithCaller(ctx, "accounts"))
	if err != nil {
		s.logf("asking GitHub who the account %q commits as: %v", account, err)
		return false
	}
	s.saveGitHubIdentity(account, id)
	return true
}

// learnGitHubIdentities asks GitHub, once as the daemon starts, who each
// stored account that AgentBox doesn't know yet is: accounts saved before it
// asked, whose agents would otherwise commit as the user's global identity
// until the first one of them needs to know.
func (s *Server) learnGitHubIdentities(ctx context.Context) {
	creds := s.manager(nil).Creds
	accounts, err := creds.GitHubAccounts()
	if err != nil {
		return
	}
	learnt := false
	for _, a := range accounts {
		if data, err := creds.GitHubIdentity(a.Name); err == nil && len(data) > 0 {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		learnt = s.learnGitHubIdentityNow(ctx, a.Name) || learnt
	}
	if learnt && ctx.Err() == nil {
		s.reconfigureLeads(ctx)
	}
}
