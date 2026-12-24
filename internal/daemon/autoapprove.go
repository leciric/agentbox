package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// autoApprove is the chat's AutoApprove: whether the settings have a's
// permission requests answered on bypass permissions, read at each one. A
// setting that can't be read asks the user.
func (s *Server) autoApprove(a state.Agent) bool {
	scope, err := s.autoApproveScope(context.Background())
	if err != nil {
		s.logf("reading what is approved automatically for %s: %v", a.Ref(), err)
		return false
	}
	return scope.Includes(a)
}

func (s *Server) autoApproveScope(ctx context.Context) (chat.AutoApproveScope, error) {
	var scope chat.AutoApproveScope
	var err error
	if scope.On, err = s.store.Flag(ctx, state.SettingAutoApproveBypass); err != nil {
		return scope, err
	}
	if scope.Agents, err = s.store.FlagOn(ctx, state.SettingAutoApproveAgents); err != nil {
		return scope, err
	}
	if scope.Leads, err = s.store.Flag(ctx, state.SettingAutoApproveLeads); err != nil {
		return scope, err
	}
	scope.Excluded, err = s.store.AutoApproveExcluded(ctx)
	return scope, err
}

// setAutoApprove stores what req changes of it, all together or not at all: a
// request turning it on with a project left out never covers that project.
func (s *Server) setAutoApprove(ctx context.Context, req api.UpdateSettingsRequest) error {
	values := map[string]string{}
	if req.AutoApproveExcluded != nil {
		names := append([]string{}, *req.AutoApproveExcluded...)
		slices.Sort(names)
		names = slices.Compact(names)
		projects, err := s.store.Projects(ctx)
		if err != nil {
			return err
		}
		for _, name := range names {
			if !slices.ContainsFunc(projects, func(p state.Project) bool { return p.Name == name }) {
				return fmt.Errorf("autoApproveExcluded: there is no project %q", name)
			}
		}
		raw, err := json.Marshal(names)
		if err != nil {
			return err
		}
		values[state.SettingAutoApproveExcluded] = string(raw)
	}
	for key, on := range map[string]*bool{
		state.SettingAutoApproveAgents: req.AutoApproveAgents,
		state.SettingAutoApproveLeads:  req.AutoApproveLeads,
		state.SettingAutoApproveBypass: req.AutoApproveBypass,
	} {
		if on == nil {
			continue
		}
		values[key] = "0"
		if *on {
			values[key] = "1"
		}
	}
	if len(values) == 0 {
		return nil
	}
	return s.store.SetSettings(ctx, values)
}
