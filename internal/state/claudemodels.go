package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"agentbox/internal/api"
)

// The Claude model menu. What it lists is what a Claude Code adapter really
// advertised (SettingClaudeModelChoices), plus the models the user added by
// id, minus the ones they hid (Settings → Models). Every place that shows a
// Claude model menu goes through ClaudeMenu, so an added or hidden model is
// added or hidden everywhere.
//
// Hiding is about menus alone. A chat, a project or a default already on a
// hidden model keeps running on it, and one can still be named by hand.

const (
	// SettingClaudeModelsAdded is the models the user added, a JSON array of
	// AddedClaudeModel. Never written, it is builtinClaudeModels; "[]" is a
	// user who removed those too.
	SettingClaudeModelsAdded = "claude_models_added"
	// SettingClaudeModelsHidden is the values the menus leave out, a JSON
	// array of strings.
	SettingClaudeModelsHidden = "claude_models_hidden"
	// SettingClaudeModelsSeen is every model the daemon has found on the menu
	// when it read it after an update, a JSON array of AddedClaudeModel that
	// only grows: a model not in it is new (NewClaudeModels). It is apart from
	// SettingClaudeModelChoices because a chat restarting on the new Claude
	// Code may write that before the daemon has compared anything.
	SettingClaudeModelsSeen = "claude_models_seen"
	// SettingClaudeModelsNew is the new models the app still has to tell the
	// user about, a JSON array of AddedClaudeModel, until they answer.
	SettingClaudeModelsNew = "claude_models_new"
	// SettingClaudeMenuVersion is the Claude Code and adapter versions the
	// daemon last read the menu with.
	SettingClaudeMenuVersion = "claude_menu_version"
)

// ClaudeDefaultChoice is the menu's own word for "the tool's default". It is
// no model, so it can't be added, hidden or announced.
const ClaudeDefaultChoice = "default"

// AddedClaudeModel is a model by its value, with the name menus show for it.
type AddedClaudeModel struct {
	Value string `json:"value"`
	Name  string `json:"name,omitempty"`
}

// name is what menus call it: its id, when the user gave no name.
func (a AddedClaudeModel) name() string {
	if a.Name != "" {
		return a.Name
	}
	return a.Value
}

// builtinClaudeModels are the models an installation starts out with as
// added, before the user changes the list (D69). Fable is there because the
// account gates it: a menu may not list it though the account can run it.
//
// alias is the short name Claude Code's own menu lists it by once the account
// does offer it: that entry is the same model, so this one would be a second
// "Fable 5.2" beside it.
var builtinClaudeModels = []struct {
	AddedClaudeModel
	alias string
}{
	{AddedClaudeModel{Value: "claude-fable-5-2", Name: "Fable 5.2"}, "fable"},
}

// builtinAlias is the alias of a built-in model the user left as it came.
func builtinAlias(a AddedClaudeModel) (string, bool) {
	for _, b := range builtinClaudeModels {
		if b.AddedClaudeModel == a {
			return b.alias, true
		}
	}
	return "", false
}

// addedClaudeModelNote is the description of an added choice, and what tells
// one from a choice the adapter sent: adding a model is no promise it runs,
// and Claude Code and the account still decide that.
const addedClaudeModelNote = "may not be enabled for this account"

// IsAddedClaudeChoice reports whether AgentBox put this choice on the menu
// (ClaudeMenu.Merge), rather than a Claude Code adapter.
func IsAddedClaudeChoice(c api.ChatOptionChoice) bool { return c.Description == addedClaudeModelNote }

// customClaudeModel starts the description claude-agent-acp gives a model it
// lists only because AgentBox asked it to (acp.ClaudeSessionMeta).
const customClaudeModel = "Custom model ("

// ClaudeMenu is what the user changed about the Claude model menu.
type ClaudeMenu struct {
	Added  []AddedClaudeModel
	Hidden []string
}

// ClaudeMenu reads it.
func (s *Store) ClaudeMenu(ctx context.Context) (ClaudeMenu, error) {
	var m ClaudeMenu
	raw, err := s.Setting(ctx, SettingClaudeModelsAdded)
	if err != nil {
		return m, err
	}
	if raw == "" || json.Unmarshal([]byte(raw), &m.Added) != nil {
		m.Added = nil
		for _, b := range builtinClaudeModels {
			m.Added = append(m.Added, b.AddedClaudeModel)
		}
	}
	if raw, err = s.Setting(ctx, SettingClaudeModelsHidden); err != nil {
		return m, err
	}
	if raw != "" && json.Unmarshal([]byte(raw), &m.Hidden) != nil {
		m.Hidden = nil
	}
	return m, nil
}

// SetClaudeMenu stores it.
func (s *Store) SetClaudeMenu(ctx context.Context, m ClaudeMenu) error {
	hidden, err := json.Marshal(append([]string{}, m.Hidden...))
	if err != nil {
		return err
	}
	return s.SetSettings(ctx, map[string]string{
		SettingClaudeModelsAdded:  EncodeClaudeModels(m.Added),
		SettingClaudeModelsHidden: string(hidden),
	})
}

// EncodeClaudeModels is models as the settings that hold them store them.
func EncodeClaudeModels(models []AddedClaudeModel) string {
	raw, err := json.Marshal(append([]AddedClaudeModel{}, models...))
	if err != nil {
		return "[]" // two strings each: it can't fail
	}
	return string(raw)
}

// ClaudeChoices reads a remembered menu, as SettingClaudeModelChoices stores
// it. One that can't be read is no menu.
func ClaudeChoices(raw string) []api.ChatOptionChoice {
	var out []api.ChatOptionChoice
	if raw == "" || json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

// Merge is the whole menu, hidden models included: the choices an adapter
// advertised, then the added models it didn't. An added model the adapter
// lists itself is the adapter's entry.
//
// It also folds a "[1m]" variant into its model when the adapter lists both,
// like "opus[1m]" beside "opus": the window is chosen on its own (D91), and
// two entries for one model would be the duplicate that replaced.
func (m ClaudeMenu) Merge(advertised []api.ChatOptionChoice) []api.ChatOptionChoice {
	has := func(value string) bool {
		return slices.ContainsFunc(advertised, func(c api.ChatOptionChoice) bool { return c.Value == value })
	}
	out := slices.DeleteFunc(slices.Clone(advertised), func(c api.ChatOptionChoice) bool {
		base, oneM := SplitClaudeModel(c.Value)
		return oneM && has(base)
	})
	for _, a := range m.Added {
		if has(a.Value) {
			continue
		}
		if alias, ok := builtinAlias(a); ok && (has(alias) ||
			slices.ContainsFunc(advertised, func(c api.ChatOptionChoice) bool { return c.Name == a.Name })) {
			continue
		}
		out = append(out, api.ChatOptionChoice{Value: a.Value, Name: a.name(), Description: addedClaudeModelNote})
	}
	return out
}

// Visible is the menu to choose from: Merge without the hidden models, except
// one named in keep, which is what the menu's chat already runs.
func (m ClaudeMenu) Visible(advertised []api.ChatOptionChoice, keep ...string) []api.ChatOptionChoice {
	return slices.DeleteFunc(m.Merge(advertised), func(c api.ChatOptionChoice) bool {
		return m.Hides(c.Value) && !slices.Contains(keep, c.Value)
	})
}

// Hides reports whether menus leave value out. A built-in model and its alias
// are one model, whichever of them the account's menu had when it was hidden.
func (m ClaudeMenu) Hides(value string) bool {
	if value == ClaudeDefaultChoice {
		return false
	}
	if slices.Contains(m.Hidden, value) {
		return true
	}
	for _, b := range builtinClaudeModels {
		if value == b.alias && slices.Contains(m.Hidden, b.Value) || value == b.Value && slices.Contains(m.Hidden, b.alias) {
			return true
		}
	}
	return false
}

// Adds reports whether the user added value.
func (m ClaudeMenu) Adds(value string) bool {
	return slices.ContainsFunc(m.Added, func(a AddedClaudeModel) bool { return a.Value == value })
}

// Custom are the added models a session is asked to list too (acp.ClaudeSessionMeta),
// so that they can be chosen in it like any other. A built-in one is left
// out while it is as it came.
func (m ClaudeMenu) Custom() []AddedClaudeModel {
	return slices.DeleteFunc(slices.Clone(m.Added), func(a AddedClaudeModel) bool {
		_, builtin := builtinAlias(a)
		return builtin
	})
}

// AdvertisedClaudeModels is what of a session's menu is Claude Code's own:
// without the entries that are there only because AgentBox asked the session,
// as it started, to list asked too. Which those are is the session's to say,
// not the added models of now: the user may have removed one since.
func AdvertisedClaudeModels(choices []api.ChatOptionChoice, asked []AddedClaudeModel) []api.ChatOptionChoice {
	return slices.DeleteFunc(slices.Clone(choices), func(c api.ChatOptionChoice) bool {
		return IsAddedClaudeChoice(c) || strings.HasPrefix(c.Description, customClaudeModel) &&
			slices.ContainsFunc(asked, func(a AddedClaudeModel) bool { return a.Value == c.Value })
	})
}

// claudeModelID is what a model's id may look like: what Project.ReviewModel
// takes, so an added model can be chosen everywhere.
var claudeModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,79}$`)

const maxClaudeModelName = 60

// Add adds a model by its id. advertised is the menu it joins.
func (m *ClaudeMenu) Add(value, name string, advertised []api.ChatOptionChoice) error {
	value, name = strings.TrimSpace(value), strings.Join(strings.Fields(name), " ")
	switch {
	case value == "":
		return errors.New("type the model's id, like claude-opus-5-6")
	case !claudeModelID.MatchString(value):
		return fmt.Errorf("%q isn't a model id: it is letters, numbers, dots and dashes, like claude-opus-5-6", value)
	case value == ClaudeDefaultChoice || value == AgentModelAuto:
		return fmt.Errorf("%q isn't a model", value)
	case len([]rune(name)) > maxClaudeModelName:
		return fmt.Errorf("a model's name is at most %d characters", maxClaudeModelName)
	case slices.ContainsFunc(m.Merge(advertised), func(c api.ChatOptionChoice) bool { return c.Value == value }):
		return fmt.Errorf("%s is already on the list", value)
	}
	// One added before, that the menu shows as the adapter's now.
	_ = m.Remove(value)
	m.Added = append(m.Added, AddedClaudeModel{Value: value, Name: name})
	return nil
}

// Remove takes an added model off. What runs on it stays on it.
func (m *ClaudeMenu) Remove(value string) error {
	if !m.Adds(value) {
		return fmt.Errorf("%s isn't a model you added; hide it instead", value)
	}
	m.Added = slices.DeleteFunc(m.Added, func(a AddedClaudeModel) bool { return a.Value == value })
	m.Hidden = slices.DeleteFunc(m.Hidden, func(v string) bool { return v == value })
	return nil
}

// Hide leaves value out of the menus, or puts it back.
func (m *ClaudeMenu) Hide(value string, hide bool) error {
	if value == ClaudeDefaultChoice {
		return errors.New("the default entry can't be hidden")
	}
	if value == "" {
		return errors.New("name the model to hide or show")
	}
	same := []string{value}
	for _, b := range builtinClaudeModels {
		if value == b.alias || value == b.Value {
			same = []string{b.alias, b.Value}
		}
	}
	m.Hidden = slices.DeleteFunc(m.Hidden, func(v string) bool { return slices.Contains(same, v) })
	if hide {
		m.Hidden = append(m.Hidden, value)
	}
	return nil
}

// NewClaudeModels are the models of menu that seen has never had. They are
// compared by name, not only by value: the alias "opus" keeps its value when
// it moves from Opus 5.5 to Opus 5.6, and a model listed by its id first and
// by an alias later is the same model.
func NewClaudeModels(seen []AddedClaudeModel, menu []api.ChatOptionChoice) []AddedClaudeModel {
	var out []AddedClaudeModel
	for _, c := range menu {
		m := AddedClaudeModel{Value: c.Value, Name: c.Name}
		if c.Value == ClaudeDefaultChoice || c.Value == "" {
			continue
		}
		known := func(s AddedClaudeModel) bool {
			return strings.EqualFold(s.name(), m.name()) || c.Name == "" && s.Value == c.Value
		}
		if !slices.ContainsFunc(seen, known) && !slices.ContainsFunc(out, known) {
			out = append(out, m)
		}
	}
	return out
}

// ClaudeModelList reads one of the settings that hold AddedClaudeModels.
func (s *Store) ClaudeModelList(ctx context.Context, key string) ([]AddedClaudeModel, error) {
	raw, err := s.Setting(ctx, key)
	if err != nil || raw == "" {
		return nil, err
	}
	var out []AddedClaudeModel
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil, nil
	}
	return out, nil
}

// SetClaudeModelList stores one.
func (s *Store) SetClaudeModelList(ctx context.Context, key string, models []AddedClaudeModel) error {
	return s.SetSetting(ctx, key, EncodeClaudeModels(models))
}
