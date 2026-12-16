package daemon

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// Codex, OpenCode and Cursor accounts (credentials/toolaccounts.go): stored,
// renamed, made the default and removed under Settings → Accounts or with
// `agentbox auth <tool>`, and picked per project. Cursor's sign-ins are
// cursor.go's; a ChatGPT or OAuth sign-in for Codex or OpenCode runs the tool's
// own login, which only the CLI can (cli/auth.go).

// accountMap is an AccountMap as the API has it: never nil.
func accountMap(m state.AccountMap) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// toolAccounts lists a tool's stored accounts for the API.
func toolAccounts(creds credentials.Store, tool string) ([]api.ToolAccount, error) {
	stored, err := creds.ToolAccounts(tool)
	if err != nil {
		return nil, err
	}
	out := make([]api.ToolAccount, 0, len(stored))
	for _, a := range stored {
		acc := api.ToolAccount{Tool: a.Tool, Provider: a.Provider, Name: a.Name, Default: a.Default, SavedAt: a.SavedAt,
			Kind: a.Kind, Email: a.Email, Expired: a.Expired}
		if !a.Expiry.IsZero() {
			expiry := a.Expiry
			acc.Expiry = &expiry
		}
		out = append(out, acc)
	}
	return out, nil
}

// checkToolAccount refuses a Codex or Cursor account that isn't stored, and
// an OpenCode account a provider doesn't have; "" is the machine's default.
func (s *Server) checkToolAccount(tool, provider, account string) error {
	if account == "" {
		return nil
	}
	ok, err := s.manager(nil).Creds.HasToolAccount(tool, provider, account)
	if err != nil {
		return err
	}
	if !ok {
		if provider != "" {
			return fmt.Errorf("no OpenCode account named %q for %s: add it with agentbox auth opencode --account %s", account, provider, account)
		}
		return fmt.Errorf("no %s account named %q: add it with agentbox auth %s --account %s", credentials.ToolName(tool), account, tool, account)
	}
	return nil
}

// checkOpenCodeAccounts cleans and checks a project's OpenCode accounts.
func (s *Server) checkOpenCodeAccounts(accounts map[string]string) (state.AccountMap, error) {
	clean := state.AccountMap{}
	for provider, account := range accounts {
		provider, account = strings.TrimSpace(provider), strings.TrimSpace(account)
		if account == "" {
			continue
		}
		if err := s.checkToolAccount(credentials.ToolOpenCode, provider, account); err != nil {
			return nil, err
		}
		clean[provider] = account
	}
	return clean, nil
}

// newProjectToolAccounts are the other tools' accounts a project is added
// with, checked.
func (s *Server) newProjectToolAccounts(req api.AddProjectRequest) (state.Project, error) {
	p := state.Project{CodexAccount: strings.TrimSpace(req.CodexAccount), CursorAccount: strings.TrimSpace(req.CursorAccount), GeminiAccount: strings.TrimSpace(req.GeminiAccount),
		CopilotAccount: strings.TrimSpace(req.CopilotAccount)}
	if err := s.checkToolAccount(credentials.ToolCodex, "", p.CodexAccount); err != nil {
		return p, err
	}
	if err := s.checkToolAccount(credentials.ToolCursor, "", p.CursorAccount); err != nil {
		return p, err
	}
	if err := s.checkToolAccount(credentials.ToolGemini, "", p.GeminiAccount); err != nil {
		return p, err
	}
	if err := s.checkToolAccount(credentials.ToolCopilot, "", p.CopilotAccount); err != nil {
		return p, err
	}
	var err error
	p.OpenCodeAccounts, err = s.checkOpenCodeAccounts(req.OpenCodeAccounts)
	return p, err
}

// updateProjectToolAccounts applies UpdateProjectRequest's Codex, OpenCode,
// Cursor, Gemini CLI and Copilot accounts, and their allow-lists, together.
// New agents get them; the project's chat moves to them at once when it runs
// that tool (followToolAccounts).
func (s *Server) updateProjectToolAccounts(ctx context.Context, p *state.Project, req api.UpdateProjectRequest) error {
	change := state.ProjectAccountsChange{Defaults: map[string]string{}, Allowed: map[string][]string{}}
	for tool, account := range map[string]*string{credentials.ToolCodex: req.CodexAccount, credentials.ToolCursor: req.CursorAccount, credentials.ToolGemini: req.GeminiAccount, credentials.ToolCopilot: req.CopilotAccount} {
		if account == nil {
			continue
		}
		name := strings.TrimSpace(*account)
		if err := s.checkToolAccount(tool, "", name); err != nil {
			return err
		}
		change.Defaults[tool] = name
	}
	if req.OpenCodeAccounts != nil {
		accounts, err := s.checkOpenCodeAccounts(*req.OpenCodeAccounts)
		if err != nil {
			return err
		}
		change.OpenCode = accounts
	}
	for key, list := range req.AllowedAccounts {
		tool, provider, _ := strings.Cut(key, "/")
		for _, name := range list {
			if err := s.checkToolAccount(tool, provider, strings.TrimSpace(name)); err != nil {
				return err
			}
		}
		change.Allowed[key] = list
	}
	if len(change.Defaults) == 0 && change.OpenCode == nil && len(change.Allowed) == 0 {
		return nil
	}
	if err := s.store.SetProjectToolAccounts(ctx, p.Name, change); err != nil {
		return err
	}
	if stored, err := s.store.Project(ctx, p.Name); err == nil {
		*p = stored
	}
	s.followToolAccounts(ctx, p.Name)
	s.events.publish(api.EventProject, api.ProjectChange{Name: p.Name})
	return nil
}

// allowedAccounts is a project's Allowed as the API has it, never nil.
func allowedAccounts(l state.AccountLists) map[string][]string {
	out := map[string][]string{}
	for k, v := range l {
		out[k] = v
	}
	return out
}

// followToolAccounts moves a project's chat, when it runs Codex, OpenCode or
// Cursor, to the account it should run on now: after the project's account
// changed, or an account was made the default, renamed or removed. Its
// adapter restarts on it (chat.Manager.AccountChanged), which writes the new
// login into its HOME as it starts.
func (s *Server) followToolAccounts(ctx context.Context, project string) {
	leads, err := s.manager(nil).SessionLeads(ctx, project)
	if err != nil {
		return
	}
	for _, lead := range leads {
		if lead.Status == "" || !slices.Contains(credentials.AccountTools, lead.AI) {
			continue
		}
		moved, err := s.leadOnAccount(ctx, lead, state.Project{})
		if err != nil {
			s.logf("moving the %s chat to its %s account: %v", lead.Ref(), credentials.ToolName(lead.AI), err)
			continue
		}
		s.chat.AccountChanged(moved)
	}
}

// followAllToolAccounts is followToolAccounts for every project.
func (s *Server) followAllToolAccounts(ctx context.Context) {
	projects, err := s.store.Projects(ctx)
	if err != nil {
		return
	}
	for _, p := range projects {
		s.followToolAccounts(ctx, p.Name)
	}
}

// saveToolAccount answers POST /v1/auth/accounts/{tool}: a Codex, OpenCode
// Gemini CLI login from an API key, or a Copilot one from a GitHub token. Cursor's key is checked with Cursor first
// (saveCursorKey).
func (s *Server) saveToolAccount(w http.ResponseWriter, r *http.Request) error {
	tool := r.PathValue("tool")
	if tool == credentials.ToolCursor {
		return s.saveCursorKey(w, r)
	}
	var req api.ToolAccountRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	account := cmp.Or(strings.TrimSpace(req.Account), credentials.DefaultAccount)
	provider := strings.TrimSpace(req.Provider)
	var auth []byte
	var err error
	switch tool {
	case credentials.ToolCodex:
		auth, err = credentials.CodexAPIKeyAuth(req.APIKey)
	case credentials.ToolOpenCode:
		auth, err = credentials.OpenCodeAPIKeyAuth(req.APIKey)
	case credentials.ToolGemini:
		auth, err = credentials.GeminiAPIKeyAuth(req.APIKey)
	case credentials.ToolCopilot:
		// Checked for its shape first, so a malformed one costs no request.
		if _, err = credentials.CopilotTokenAuth(req.APIKey, ""); err == nil {
			auth, err = credentials.CopilotTokenAuth(req.APIKey, s.copilotTokenUser(r.Context(), strings.TrimSpace(req.APIKey)))
		}
	default:
		return fmt.Errorf("%q has no accounts: use codex, opencode, cursor, gemini or copilot", tool)
	}
	if err != nil {
		return err
	}
	if err := s.manager(nil).Creds.SaveToolAccount(tool, provider, account, auth); err != nil {
		return err
	}
	s.logf("Stored the %s account %q", credentials.ToolName(tool), account)
	if tool == credentials.ToolGemini {
		s.refreshGeminiModels(true)
	}
	if tool == credentials.ToolCopilot {
		s.refreshCopilotModels(true)
	}
	if tool == credentials.ToolCodex {
		s.refreshCodexModels(false)
	}
	s.followAllToolAccounts(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// toolAccountFromPath is the tool, OpenCode's provider and the account a path
// names.
func toolAccountFromPath(r *http.Request) (tool, provider, account string) {
	return r.PathValue("tool"), strings.TrimSpace(r.URL.Query().Get("provider")), r.PathValue("account")
}

// removeToolAccount answers DELETE /v1/auth/accounts/{tool}/{account}.
// Agents already created keep the login they were given.
func (s *Server) removeToolAccount(w http.ResponseWriter, r *http.Request) error {
	tool, provider, account := toolAccountFromPath(r)
	if err := s.forgetToolAccount(r.Context(), tool, provider, account); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) forgetToolAccount(ctx context.Context, tool, provider, account string) error {
	if err := s.manager(nil).Creds.RemoveToolAccount(tool, provider, account); err != nil {
		return err
	}
	s.logf("Removed the %s account %q", credentials.ToolName(tool), account)
	if tool == credentials.ToolCursor {
		if err := s.cursorAccountGone(ctx, account); err != nil {
			return err
		}
	}
	s.followAllToolAccounts(ctx)
	return nil
}

// setDefaultToolAccount answers POST /v1/auth/accounts/{tool}/{account}/default.
func (s *Server) setDefaultToolAccount(w http.ResponseWriter, r *http.Request) error {
	tool, provider, account := toolAccountFromPath(r)
	if err := s.manager(nil).Creds.SetDefaultToolAccount(tool, provider, account); err != nil {
		return err
	}
	if tool == credentials.ToolCursor {
		s.refreshCursorModels(true)
	}
	if tool == credentials.ToolGemini {
		s.refreshGeminiModels(true)
	}
	if tool == credentials.ToolCopilot {
		s.refreshCopilotModels(true)
	}
	if tool == credentials.ToolCodex {
		s.refreshCodexModels(false)
	}
	s.followAllToolAccounts(r.Context())
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// renameToolAccount answers POST /v1/auth/accounts/{tool}/{account}/rename,
// carrying every reference to the account over (state.RenameToolAccount). The
// login doesn't change, so agents holding it keep running.
func (s *Server) renameToolAccount(w http.ResponseWriter, r *http.Request) error {
	var req api.RenameToolAccountRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	tool, provider, old := toolAccountFromPath(r)
	name := strings.TrimSpace(req.Name)
	creds := s.manager(nil).Creds
	// The store's checks come first, so a refused name leaves the database
	// alone; the move itself runs again inside the transaction.
	if err := credentials.ValidateAccount(name); err != nil {
		return err
	}
	if ok, err := creds.HasToolAccount(tool, provider, old); err != nil {
		return err
	} else if !ok {
		return s.checkToolAccount(tool, provider, old)
	}
	moved := false
	done, err := s.store.RenameToolAccount(r.Context(), tool, provider, old, name, func() error {
		if err := creds.RenameToolAccount(tool, provider, old, name); err != nil {
			return err
		}
		moved = true
		return nil
	})
	if err != nil {
		if moved {
			if undo := creds.RenameToolAccount(tool, provider, name, old); undo != nil {
				s.logf("renaming the %s account %q back from %q: %v", credentials.ToolName(tool), old, name, undo)
			}
		}
		return err
	}
	s.logf("Renamed the %s account %q to %q", credentials.ToolName(tool), old, name)
	for _, p := range done.Projects {
		s.events.publish(api.EventProject, api.ProjectChange{Name: p})
	}
	// The chats holding it carry on with the same login, now under its new name.
	for _, ref := range done.Agents {
		project, agentName, _ := strings.Cut(ref, "/")
		if a, err := s.store.Agent(r.Context(), project, agentName); err == nil && a.IsLead() {
			s.chat.AccountRenamed(a)
		}
	}
	out := api.RenamedToolAccount{Tool: tool, Provider: provider, Old: old, Name: name,
		Projects: nonNil(done.Projects), Agents: nonNil(done.Agents)}
	return writeJSON(w, http.StatusOK, out)
}

// leadToolLogins is the chat.Manager hook that gives a lead switching to
// Codex, OpenCode or Cursor the accounts it runs that tool on.
func (s *Server) leadToolLogins(a state.Agent) (state.Agent, error) {
	logins, err := s.manager(nil).LeadLogins(context.Background(), a)
	if err != nil {
		return a, err
	}
	a.CodexAccount, a.OpenCodeAccounts, a.CursorAccount, a.GeminiAccount, a.CopilotAccount = logins.Codex, logins.OpenCode, logins.Cursor, logins.Gemini, logins.Copilot
	return a, nil
}

// leadToolRows are the Codex or Cursor accounts a lead's composer offers,
// with the project's marked.
func (s *Server) leadToolRows(p state.Project, tool string) ([]api.LeadAccount, error) {
	accounts, err := s.manager(nil).Creds.ToolAccounts(tool)
	if err != nil {
		return nil, err
	}
	own := map[string]string{credentials.ToolCodex: p.CodexAccount, credentials.ToolCursor: p.CursorAccount, credentials.ToolGemini: p.GeminiAccount, credentials.ToolCopilot: p.CopilotAccount}[tool]
	if own == "" {
		for _, a := range accounts {
			if a.Default {
				own = a.Name
			}
		}
	}
	if list := p.Allowed[tool]; len(list) > 0 && !slices.Contains(list, own) {
		own = list[0] // what CheckLogin gives a project whose list leaves out the default
	}
	// Only Codex has usage readings (codexStatus); Cursor's rows have none.
	readings := map[string]state.ToolLimitReading{}
	if tool == credentials.ToolCodex {
		list, err := s.store.ToolLimits(context.Background(), tool)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			readings[r.Account] = r
		}
	}
	var rows []api.LeadAccount
	for _, a := range accounts {
		// Only the accounts the project allows: the composer chooses among
		// those for its own chat (Settings → AI accounts sets them).
		if a.Expired || !p.Allowed.Allows(tool, a.Name) {
			continue
		}
		row := api.LeadAccount{Name: a.Name, Default: a.Default, Project: a.Name == own}
		if r, ok := readings[a.Name]; ok {
			if limit, ok := toCodexLimit(r, a.Default); ok {
				row.Limit = &limit
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// formatOpenCode says which account each OpenCode provider is on.
func formatOpenCode(m state.AccountMap) string {
	var parts []string
	for _, p := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, p+": "+m[p])
	}
	return strings.Join(parts, ", ")
}
