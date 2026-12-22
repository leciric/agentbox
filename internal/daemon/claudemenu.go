package daemon

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// New Claude models without an AgentBox release. A chat remembers the model
// menu its Claude Code advertised (rememberChoices, internal/chat), so a model
// a new Claude Code knows used to reach the menus only once a chat started on
// it. Now the daemon reads the menu itself whenever the Claude Code or the
// adapter of project chats has moved on (toolupdates.go), however it moved: an
// update from npm, or new pins in an AgentBox release. A model that wasn't
// there before is announced in the app (Settings.NewClaudeModels), once.
//
// Settings → Models adds models by id and hides them; state.ClaudeMenu says
// what that does to the menus.

// watchClaudeMenu is watchToolUpdates for an AgentBox server, whose tools move
// only with its release: it has project chats, and so a menu, all the same.
func (s *Server) watchClaudeMenu(ctx context.Context) {
	tick := time.NewTicker(toolUpdateInterval)
	defer tick.Stop()
	for {
		s.refreshClaudeMenu(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// refreshClaudeMenu reads the Claude model menu when the versions that decide
// it aren't the ones it was last read with. It costs a file read when they
// are. A failure keeps the menu there was, and the next check, an hour later,
// tries again.
//
// One read runs at a time. Asked for meanwhile, it returns at once, and the
// read that runs looks again as it ends, since the versions may have moved.
func (s *Server) refreshClaudeMenu(ctx context.Context) {
	if s.claudeMenuAsked.Add(1) > 1 {
		return
	}
	for asked := int32(1); asked > 0; {
		s.refreshClaudeMenuOnce(ctx)
		asked = s.claudeMenuAsked.Add(-asked)
	}
}

func (s *Server) refreshClaudeMenuOnce(ctx context.Context) {
	version := s.claudeMenuVersion(ctx)
	if version == "" {
		return
	}
	was, err := s.store.Setting(ctx, state.SettingClaudeMenuVersion)
	if err != nil || was == version {
		return
	}
	// No lock is held here: Claude Code may take minutes to answer, and the
	// user answers notices meanwhile.
	choices, err := s.claudeModels(ctx)
	if err == nil {
		err = s.storeClaudeMenu(ctx, version, choices)
	}
	if err != nil {
		s.logf("reading the model menu of Claude Code %s: %v; the menus keep the models they have", version, err)
	}
}

// storeClaudeMenu stores the menu read with version, and the notices of what
// is new on it. Everything it goes by is read here, once Claude Code has
// answered, so a notice dismissed while it did stays dismissed.
func (s *Server) storeClaudeMenu(ctx context.Context, version string, choices []api.ChatOptionChoice) error {
	encoded, err := json.Marshal(choices)
	if err != nil {
		return err
	}
	changed, fresh, err := s.storeClaudeNotices(ctx, version, choices, string(encoded))
	if err != nil {
		return err
	}
	s.logf("read the model menu of Claude Code %s: %d models, %d new", version, len(choices), fresh)
	if changed {
		s.claudeMenuChanged(ctx, false)
	} else if fresh > 0 {
		s.events.publish(api.EventSettings, struct{}{})
	}
	return nil
}

// storeClaudeNotices is storeClaudeMenu's part under claudeNoticeMu. It says
// whether the menu changed and how many of its models are new.
func (s *Server) storeClaudeNotices(ctx context.Context, version string, choices []api.ChatOptionChoice, encoded string) (changed bool, news int, err error) {
	s.claudeNoticeMu.Lock()
	defer s.claudeNoticeMu.Unlock()
	raw, err := s.store.Setting(ctx, state.SettingClaudeModelChoices)
	if err != nil {
		return false, 0, err
	}
	menu, err := s.store.ClaudeMenu(ctx)
	if err != nil {
		return false, 0, err
	}
	seen, err := s.seenClaudeModels(ctx)
	if err != nil {
		return false, 0, err
	}
	fresh := []state.AddedClaudeModel{}
	if len(seen) > 0 {
		// What the user added is on their menu already, by the name they gave it.
		fresh = state.NewClaudeModels(append(slices.Clone(seen), menu.Added...), choices)
	}
	// Stored together, so a model is never marked as seen without its notice.
	store := map[string]string{
		state.SettingClaudeModelChoices: encoded,
		state.SettingClaudeModelsSeen:   state.EncodeClaudeModels(append(seen, state.NewClaudeModels(seen, choices)...)),
		state.SettingClaudeMenuVersion:  version,
	}
	if len(fresh) > 0 {
		pending, err := s.store.ClaudeModelList(ctx, state.SettingClaudeModelsNew)
		if err != nil {
			return false, 0, err
		}
		// "opus" again, another model on: the notice about the last one is stale.
		pending = slices.DeleteFunc(pending, func(p state.AddedClaudeModel) bool {
			return slices.ContainsFunc(fresh, func(f state.AddedClaudeModel) bool { return f.Value == p.Value })
		})
		store[state.SettingClaudeModelsNew] = state.EncodeClaudeModels(append(pending, fresh...))
	}
	return encoded != raw, len(fresh), s.store.SetSettings(ctx, store)
}

// seenClaudeModels are the models the user's menus have had. Until the daemon
// has read a menu they are the ones a chat remembered, kept from here on: the
// daemon asks as it starts, before a chat can restart on a newer Claude Code
// and remember its menu instead. None at all is a new
// installation, whose user has seen no menu and is told of no model.
func (s *Server) seenClaudeModels(ctx context.Context) ([]state.AddedClaudeModel, error) {
	seen, err := s.store.ClaudeModelList(ctx, state.SettingClaudeModelsSeen)
	if err != nil || len(seen) > 0 {
		return seen, err
	}
	raw, err := s.store.Setting(ctx, state.SettingClaudeModelChoices)
	if err != nil {
		return nil, err
	}
	if seen = state.NewClaudeModels(nil, state.ClaudeChoices(raw)); len(seen) == 0 {
		return nil, nil
	}
	return seen, s.store.SetClaudeModelList(ctx, state.SettingClaudeModelsSeen, seen)
}

// claudeMenuChanged tells whoever shows the menu: the apps, the chats'
// composers, and the leads' briefs, which name the models. edited says the
// user changed it (chat.ClaudeMenuChanged).
func (s *Server) claudeMenuChanged(ctx context.Context, edited bool) {
	s.reconfigureLeads(ctx)
	s.chat.ClaudeMenuChanged(edited)
	s.events.publish(api.EventSettings, struct{}{})
}

// updateClaudeModels applies what req changes about the menu: a model added or
// removed, hidden or shown, or a notice answered.
func (s *Server) updateClaudeModels(ctx context.Context, req api.UpdateSettingsRequest) error {
	if req.DismissNewClaudeModel != nil {
		if err := s.dismissNewClaudeModel(ctx, *req.DismissNewClaudeModel); err != nil {
			return err
		}
		s.events.publish(api.EventSettings, struct{}{})
	}
	if req.AddClaudeModel == nil && req.RemoveClaudeModel == nil && req.HideClaudeModel == nil && req.ShowClaudeModel == nil {
		return nil
	}
	// One change at a time, since each reads the list and writes it back.
	s.claudeEditMu.Lock()
	defer s.claudeEditMu.Unlock()
	menu, err := s.store.ClaudeMenu(ctx)
	if err != nil {
		return err
	}
	raw, err := s.store.Setting(ctx, state.SettingClaudeModelChoices)
	if err != nil {
		return err
	}
	if add := req.AddClaudeModel; add != nil {
		err = menu.Add(add.Value, add.Name, state.ClaudeChoices(raw))
	}
	if err == nil && req.RemoveClaudeModel != nil {
		err = menu.Remove(*req.RemoveClaudeModel)
	}
	if err == nil && req.HideClaudeModel != nil {
		err = menu.Hide(*req.HideClaudeModel, true)
	}
	if err == nil && req.ShowClaudeModel != nil {
		err = menu.Hide(*req.ShowClaudeModel, false)
	}
	if err != nil {
		return err
	}
	if err := s.store.SetClaudeMenu(ctx, menu); err != nil {
		return err
	}
	s.claudeMenuChanged(ctx, true)
	return nil
}

// dismissNewClaudeModel closes the notice of the model called name. Its name,
// not its value, since a newer model may have taken the alias over by the time
// the answer to the last one's notice arrives.
func (s *Server) dismissNewClaudeModel(ctx context.Context, name string) error {
	s.claudeNoticeMu.Lock()
	defer s.claudeNoticeMu.Unlock()
	pending, err := s.store.ClaudeModelList(ctx, state.SettingClaudeModelsNew)
	if err != nil {
		return err
	}
	return s.store.SetClaudeModelList(ctx, state.SettingClaudeModelsNew,
		slices.DeleteFunc(pending, func(p state.AddedClaudeModel) bool { return p.Name == name }))
}

// claudeMenuSettings are the menu as Settings shows it: what may be chosen,
// every model with what the user did to it, and the new ones to announce.
// def is the stored default for new agents.
func (s *Server) claudeMenuSettings(ctx context.Context, advertised []api.ChatOptionChoice, def string) (visible []api.ChatOptionChoice, all []api.ClaudeModel, fresh []api.NewClaudeModel, err error) {
	menu, err := s.store.ClaudeMenu(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	windows, err := s.store.ClaudeWindows(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	merged := menu.Merge(advertised)
	all = []api.ClaudeModel{}
	for _, c := range merged {
		all = append(all, api.ClaudeModel{
			Value: c.Value, Name: c.Name, Description: c.Description, Added: state.IsAddedClaudeChoice(c), Hidden: menu.Hides(c.Value),
		})
	}
	pending, err := s.store.ClaudeModelList(ctx, state.SettingClaudeModelsNew)
	if err != nil {
		return nil, nil, nil, err
	}
	if strings.TrimSpace(def) == "" {
		def = state.DefaultClaudeModel
	}
	fresh = []api.NewClaudeModel{}
	for _, p := range pending {
		// One the user hides isn't news to them, nor one the menu hasn't got
		// (any more, or for the account the last chat ran on): by its name
		// too, as the alias may be on another model.
		if menu.Hides(p.Value) || !slices.ContainsFunc(merged, func(c api.ChatOptionChoice) bool { return c.Value == p.Value && c.Name == p.Name }) {
			continue
		}
		fresh = append(fresh, api.NewClaudeModel{Value: p.Value, Name: p.Name, Default: windows.NormalizeClaudeModel(def) == p.Value})
	}
	return menu.Visible(advertised), all, fresh, nil
}

// defaultClaudeMenu reads the menu with the Claude Code project chats run.
func (s *Server) defaultClaudeMenu(m func() *agent.Manager) {
	s.claudeMenuVersion = func(ctx context.Context) string { return m().ClaudeMenuVersion(ctx) }
	s.claudeModels = func(ctx context.Context) ([]api.ChatOptionChoice, error) { return m().ClaudeModels(ctx) }
}
