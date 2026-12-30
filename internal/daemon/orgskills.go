package daemon

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"time"

	"golang.org/x/sync/errgroup"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
	"agentbox/internal/skills"
	"agentbox/internal/state"
)

// listOrgSkills is GET /v1/org-skills: the skills the Claude organizations of
// the stored Claude accounts provision (agent.Manager.OrgSkills). ?account=
// names one account ("" being the default), ?project= the accounts a project's
// agents run on; neither is every account. An account whose skills can't be
// fetched has the ones it last had, dated (lastreads.go), or none: it is never
// an error.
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
	return writeJSON(w, http.StatusOK, orgSkillsOf(ctx, m.Creds, accounts, s.lastOrgSkills))
}

// lastOrgSkills is an account's org skills as last listed.
func (s *Server) lastOrgSkills(ctx context.Context, account string) []api.OrgSkill {
	got, err := readLast(ctx, s.last, lastAsk[[]api.OrgSkill]{
		kind: lastOrgSkills, owner: state.LastReadClaude(account),
		ttl: func([]api.OrgSkill) time.Duration { return orgSkillsTTL },
		read: func(ctx context.Context) ([]api.OrgSkill, error) {
			list, err := s.manager(nil).ListOrgSkills(ctx, account)
			return toAPIOrgSkills(list), err
		},
		changed: func() { s.events.publish(api.EventSettings, struct{}{}) },
	})
	if err != nil {
		return nil
	}
	out := slices.Clone(got.Value)
	for i := range out {
		out[i].FetchedAt, out[i].Stale = &got.At, got.Stale
	}
	return out
}

// orgSkillsTTL is how long an account's listed org skills stand.
const orgSkillsTTL = 30 * time.Minute

func toAPIOrgSkills(list []skills.OrgSkill) []api.OrgSkill {
	out := make([]api.OrgSkill, len(list))
	for i, sk := range list {
		out[i] = api.OrgSkill{Name: sk.Name, Description: sk.Description, UserInvocable: sk.UserInvocable, FileCount: len(sk.Files), UpdatedAt: sk.UpdatedAt}
		for _, f := range sk.Files {
			out[i].Size += int64(len(f.Content))
			if f.Path == skills.File {
				out[i].Content = string(f.Content)
			}
		}
	}
	return out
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
func orgSkillsOf(ctx context.Context, creds credentials.Store, accounts []string, fetch func(context.Context, string) []api.OrgSkill) []api.OrgSkill {
	out := []api.OrgSkill{}
	at := map[string]int{}
	var names []string
	for _, account := range accounts {
		if name, err := creds.ClaudeAccountOf(account); err == nil && name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	// At once, so several accounts never read wait for Anthropic together.
	found := make([][]api.OrgSkill, len(names))
	var g errgroup.Group
	for i, name := range names {
		g.Go(func() error {
			found[i] = fetch(ctx, name)
			return nil
		})
	}
	_ = g.Wait()
	for n, name := range names {
		for _, sk := range found[n] {
			if i, ok := at[sk.Name]; ok {
				if !slices.Contains(out[i].Accounts, name) {
					out[i].Accounts = append(out[i].Accounts, name)
				}
				continue
			}
			sk.Accounts = []string{name}
			at[sk.Name] = len(out)
			out = append(out, sk)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
