package daemon

import (
	"context"
	"net/http"
	"slices"
	"sort"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/skills"
	"agentbox/internal/state"
)

// listOrgSkills is GET /v1/org-skills: the skills the Claude organizations of
// the stored Claude accounts provision (agent.Manager.OrgSkills). ?account=
// names one account ("" being the default), ?project= the accounts a project's
// agents run on; neither is every account. An account whose skills can't be
// fetched has none: it is never an error.
func (s *Server) listOrgSkills(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	m := s.manager(nil)
	q := r.URL.Query()
	var accounts []string
	switch {
	case q.Has("account"):
		accounts = []string{q.Get("account")}
	case q.Get("project") != "":
		p, err := s.store.Project(ctx, q.Get("project"))
		if err != nil {
			return err
		}
		accounts = projectClaudeAccounts(ctx, s.store, p)
	default:
		list, err := m.Creds.ClaudeAccounts()
		if err != nil {
			return err
		}
		for _, a := range list {
			accounts = append(accounts, a.Name)
		}
	}
	return writeJSON(w, http.StatusOK, orgSkillsOf(ctx, m.Creds, accounts, m.OrgSkills))
}

// projectClaudeAccounts are the Claude accounts a project's agents run on: its
// own and the ones it allows, and those its agents hold now.
func projectClaudeAccounts(ctx context.Context, store *state.Store, p state.Project) []string {
	out := append([]string{p.ClaudeAccount}, p.ClaudeAccounts...)
	if agents, err := store.Agents(ctx, p.Name); err == nil {
		for _, a := range agents {
			if a.AI == "claude" {
				out = append(out, a.ClaudeAccount)
			}
		}
	}
	return out
}

// orgSkillsOf merges the org skills of accounts, by name, each saying which of
// them has it.
func orgSkillsOf(ctx context.Context, creds credentials.Store, accounts []string, fetch func(context.Context, string) []skills.OrgSkill) []api.OrgSkill {
	out := []api.OrgSkill{}
	at := map[string]int{}
	seen := map[string]bool{}
	for _, account := range accounts {
		name, err := creds.ClaudeAccountOf(account)
		if err != nil || name == "" || seen[name] {
			continue
		}
		seen[name] = true
		for _, sk := range fetch(ctx, name) {
			if i, ok := at[sk.Name]; ok {
				if !slices.Contains(out[i].Accounts, name) {
					out[i].Accounts = append(out[i].Accounts, name)
				}
				continue
			}
			info := api.OrgSkill{Name: sk.Name, Description: sk.Description, Accounts: []string{name}, UserInvocable: sk.UserInvocable, FileCount: len(sk.Files), UpdatedAt: sk.UpdatedAt}
			for _, f := range sk.Files {
				info.Size += int64(len(f.Content))
				if f.Path == skills.File {
					info.Content = string(f.Content)
				}
			}
			at[sk.Name] = len(out)
			out = append(out, info)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
