package daemon

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// Account profiles (state/accountprofiles.go): named sets of AI account
// choices, and of places (places.go), that projects use, made, changed and
// assigned under Settings → AI accounts. Under /v1/auth, so phones never reach them (lan.go). Whatever
// changes a profile, or which profile a project uses, moves the projects'
// chats to the accounts they resolve to now, as changing a project's own
// accounts does.

func (s *Server) apiAccountProfile(ctx context.Context, a state.AccountProfile) (api.AccountProfile, error) {
	projects, err := s.store.ProjectsOfAccountProfile(ctx, a.ID)
	if err != nil {
		return api.AccountProfile{}, err
	}
	return api.AccountProfile{ID: a.ID, Name: a.Name, Default: a.Default, ClaudeAccount: a.ClaudeAccount, CodexAccount: a.CodexAccount,
		CursorAccount: a.CursorAccount, GeminiAccount: a.GeminiAccount, CopilotAccount: a.CopilotAccount,
		OpenCodeAccounts: accountMap(a.OpenCodeAccounts), AllowedAccounts: allowedAccounts(a.Allowed), Places: s.apiProfilePlaces(a.Places), Projects: nonNil(projects)}, nil
}

// listAccountProfiles answers GET /v1/auth/account-profiles.
func (s *Server) listAccountProfiles(w http.ResponseWriter, r *http.Request) error {
	profiles, err := s.store.AccountProfiles(r.Context())
	if err != nil {
		return err
	}
	out := make([]api.AccountProfile, 0, len(profiles))
	for _, a := range profiles {
		p, err := s.apiAccountProfile(r.Context(), a)
		if err != nil {
			return err
		}
		out = append(out, p)
	}
	return writeJSON(w, http.StatusOK, out)
}

// createAccountProfile answers POST /v1/auth/account-profiles.
func (s *Server) createAccountProfile(w http.ResponseWriter, r *http.Request) error {
	var req api.CreateAccountProfileRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	a, err := s.addAccountProfile(r.Context(), req)
	if err != nil {
		return err
	}
	return s.writeProfile(w, r, http.StatusCreated, a.ID)
}

func profileID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("account profile %q: %w", r.PathValue("id"), state.ErrNotFound)
	}
	return id, nil
}

// updateAccountProfile answers PATCH /v1/auth/account-profiles/{id}.
func (s *Server) updateAccountProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := profileID(r)
	if err != nil {
		return err
	}
	var req api.UpdateAccountProfileRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := s.changeAccountProfile(r.Context(), id, req); err != nil {
		return err
	}
	return s.writeProfile(w, r, http.StatusOK, id)
}

// addAccountProfile makes a profile, for the user or a chat (chatprofiles.go).
func (s *Server) addAccountProfile(ctx context.Context, req api.CreateAccountProfileRequest) (state.AccountProfile, error) {
	a, err := s.store.AddAccountProfile(ctx, req.Name, req.From)
	if err == nil {
		s.profilesChanged()
	}
	return a, err
}

// changeAccountProfile applies a request to a profile, for the user or a chat:
// all of it, or none when any part is refused.
func (s *Server) changeAccountProfile(ctx context.Context, id int64, req api.UpdateAccountProfileRequest) error {
	accounts, err := s.accountsChange(req.ClaudeAccount, map[string]*string{credentials.ToolCodex: req.CodexAccount, credentials.ToolCursor: req.CursorAccount,
		credentials.ToolGemini: req.GeminiAccount, credentials.ToolCopilot: req.CopilotAccount}, req.OpenCodeAccounts, req.AllowedAccounts)
	if err != nil {
		return err
	}
	change := state.ProfileChange{Name: req.Name}
	if req.Places != nil {
		places, err := s.profilePlacesChange(ctx, id, *req.Places)
		if err != nil {
			return err
		}
		change.Places = &places
	}
	changesAccounts := len(accounts.Defaults) > 0 || accounts.OpenCode != nil || len(accounts.Allowed) > 0
	if changesAccounts {
		change.Accounts = &accounts
	}
	if err := s.store.ChangeAccountProfile(ctx, id, change); err != nil {
		return err
	}
	s.profilesChanged()
	if !changesAccounts {
		return nil
	}
	projects, err := s.store.ProjectsOfAccountProfile(ctx, id)
	if err != nil {
		return err
	}
	_, claudeDefault := accounts.Defaults["claude"]
	_, claudeList := accounts.Allowed["claude"]
	s.projectAccountsChanged(projects, claudeDefault || claudeList)
	return nil
}

// accountsChange checks the accounts a request names and gathers them as a
// state.AccountsChange: every account must be stored.
func (s *Server) accountsChange(claude *string, tools map[string]*string, opencode *map[string]string, allowed map[string][]string) (state.AccountsChange, error) {
	change := state.AccountsChange{Defaults: map[string]string{}, Allowed: map[string][]string{}}
	if claude != nil {
		name := strings.TrimSpace(*claude)
		if err := s.checkClaudeAccount(name); err != nil {
			return change, err
		}
		change.Defaults["claude"] = name
	}
	for tool, account := range tools {
		if account == nil {
			continue
		}
		name := strings.TrimSpace(*account)
		if err := s.checkToolAccount(tool, "", name); err != nil {
			return change, err
		}
		change.Defaults[tool] = name
	}
	if opencode != nil {
		accounts, err := s.checkOpenCodeAccounts(*opencode)
		if err != nil {
			return change, err
		}
		change.OpenCode = accounts
	}
	for key, list := range allowed {
		tool, provider, _ := strings.Cut(key, "/")
		for _, name := range list {
			name = strings.TrimSpace(name)
			var err error
			if tool == "claude" {
				err = s.checkClaudeAccount(name)
			} else if slices.Contains(credentials.AccountTools, tool) {
				err = s.checkToolAccount(tool, provider, name)
			}
			if err != nil {
				return change, err
			}
		}
		change.Allowed[key] = list
	}
	return change, nil
}

// deleteAccountProfile answers DELETE /v1/auth/account-profiles/{id}: its
// projects move to the default profile.
func (s *Server) deleteAccountProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := profileID(r)
	if err != nil {
		return err
	}
	if err := s.removeAccountProfile(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) removeAccountProfile(ctx context.Context, id int64) error {
	moved, err := s.store.RemoveAccountProfile(ctx, id)
	if err != nil {
		return err
	}
	s.projectAccountsChanged(moved, true)
	s.profilesChanged()
	return nil
}

// assignAccountProfile answers POST /v1/auth/account-profiles/{id}/projects.
func (s *Server) assignAccountProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := profileID(r)
	if err != nil {
		return err
	}
	var req api.AssignAccountProfileRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if _, err := s.giveAccountProfile(r.Context(), id, req.Projects); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// giveAccountProfile makes the projects named use a profile, and answers their
// slugs.
func (s *Server) giveAccountProfile(ctx context.Context, id int64, projects []string) ([]string, error) {
	var names []string
	for _, name := range projects {
		p, err := s.store.Project(ctx, name)
		if err != nil {
			return nil, err
		}
		names = append(names, p.Name)
	}
	if err := s.store.SetProjectsAccountProfile(ctx, id, names); err != nil {
		return nil, err
	}
	s.projectAccountsChanged(names, true)
	s.profilesChanged()
	return names, nil
}

// projectAccountsChanged moves each project's chats to the accounts the
// project resolves to now, and, when Claude Code's changed, rewrites its
// chats' briefs, which name them. The setting is stored already, so this runs
// after the request is answered (followAccounts): rewriting every session's
// brief of every project a profile reaches took the click seconds to show.
// The list of projects changed is said once, as the list itself.
func (s *Server) projectAccountsChanged(projects []string, claude bool) {
	if len(projects) == 0 {
		return
	}
	if len(projects) == 1 {
		s.events.publish(api.EventProject, api.ProjectChange{Name: projects[0]})
	} else {
		s.events.publish(api.EventProject, api.ProjectChange{})
	}
	s.follow.add(projects, claude, s.followAccounts)
}

// followAccounts is projectAccountsChanged's work for one project.
func (s *Server) followAccounts(ctx context.Context, project string, claude bool) {
	if claude {
		if err := s.manager(nil).ReconfigureLead(ctx, project); err != nil {
			s.logf("reconfiguring the %s chat: %v", project, err)
		}
		s.followClaudeAccounts(ctx, project)
	}
	s.followToolAccounts(ctx, project)
}

// accountFollower runs followAccounts in the background, one project at a
// time, and coalesces: clicks that land while it works are one more pass per
// project, not one per click. Wait is for shutdown and tests.
type accountFollower struct {
	mu      sync.Mutex
	pending map[string]bool // project → Claude Code's accounts changed too
	running bool
	wg      sync.WaitGroup
}

func (f *accountFollower) add(projects []string, claude bool, run func(context.Context, string, bool)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending == nil {
		f.pending = map[string]bool{}
	}
	for _, p := range projects {
		f.pending[p] = f.pending[p] || claude
	}
	if f.running {
		return
	}
	f.running = true
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			f.mu.Lock()
			if len(f.pending) == 0 {
				f.running = false
				f.mu.Unlock()
				return
			}
			var project string
			for project = range f.pending {
				break
			}
			claude := f.pending[project]
			delete(f.pending, project)
			f.mu.Unlock()
			run(context.Background(), project, claude)
		}
	}()
}

// Wait returns once nothing is pending.
func (f *accountFollower) Wait() { f.wg.Wait() }

// updateProjectAccountProfile applies UpdateProjectRequest's AccountProfile
// and AccountOverrides.
func (s *Server) updateProjectAccountProfile(ctx context.Context, p *state.Project, req api.UpdateProjectRequest) error {
	if req.AccountProfile == nil && req.AccountOverrides == nil {
		return nil
	}
	if req.AccountOverrides != nil {
		if err := s.store.SetProjectAccountOverrides(ctx, p.Name, *req.AccountOverrides); err != nil {
			return err
		}
	}
	if req.AccountProfile != nil {
		if err := s.store.SetProjectsAccountProfile(ctx, *req.AccountProfile, []string{p.Name}); err != nil {
			return err
		}
	}
	if stored, err := s.store.Project(ctx, p.Name); err == nil {
		*p = stored
	}
	s.projectAccountsChanged([]string{p.Name}, true)
	s.profilesChanged()
	return nil
}
