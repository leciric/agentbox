package state_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

func fresh(t *testing.T) state.ClaudeMenu {
	t.Helper()
	m, err := openStore(t).ClaudeMenu(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// An installation nobody changed offers Fable beside the account's own menu.
func TestTheBuiltInModelIsOffered(t *testing.T) {
	m := fresh(t)
	merged := m.Merge(nil)
	if len(merged) != 1 || merged[0].Value != "claude-fable-5-2" || !state.IsAddedClaudeChoice(merged[0]) {
		t.Fatalf("Merge(nil) = %+v, want Fable alone, as added", merged)
	}

	// A menu that lists it already keeps the adapter's own entry for it.
	adapterFable := api.ChatOptionChoice{Value: "claude-fable-5-2", Name: "Fable (really offered)", Description: "from the adapter"}
	merged = m.Merge([]api.ChatOptionChoice{adapterFable})
	if len(merged) != 1 || !reflect.DeepEqual(merged[0], adapterFable) || state.IsAddedClaudeChoice(merged[0]) {
		t.Fatalf("a menu that already offers it = %+v", merged)
	}

	// Claude Code lists the model by its alias once the account offers it:
	// that entry is Fable, so no second "Fable 5.2" joins it.
	merged = m.Merge([]api.ChatOptionChoice{{Value: "fable", Name: "Fable 5.2", Description: "Fable 5.2 · Most capable"}})
	if len(merged) != 1 || merged[0].Value != "fable" {
		t.Fatalf("a menu offering Fable by its alias got the built-in one too: %+v", merged)
	}

	// A "[1m]" variant beside its own model is folded into it (D91); one with
	// no plain entry beside it stays, since it is the only way to that model.
	merged = m.Merge([]api.ChatOptionChoice{{Value: "opus"}, {Value: "opus[1m]"}, {Value: "claude-sonnet-4-5[1m]"}})
	if hasValue(merged, "opus[1m]") || !hasValue(merged, "opus") || !hasValue(merged, "claude-sonnet-4-5[1m]") {
		t.Fatalf("the 1M variants weren't folded as they should be: %+v", merged)
	}

	// It is not asked of the session itself while it is as it came.
	if c := m.Custom(); len(c) != 0 {
		t.Errorf("Custom() = %+v, want none", c)
	}
}

func TestAddingAndRemovingAClaudeModel(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	menu := []api.ChatOptionChoice{{Value: "default", Name: "Default (recommended)"}, {Value: "opus", Name: "Opus 5.5"}}
	m, err := st.ClaudeMenu(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for value, want := range map[string]string{
		"":                 "type the model's id",
		"opus 5":           "isn't a model id",
		"--dangerous":      "isn't a model id",
		"default":          "isn't a model",
		"auto":             "isn't a model",
		"opus":             "already on the list",
		"claude-fable-5-2": "already on the list",
	} {
		if err := m.Add(value, "", menu); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Add(%q) = %v, want %q", value, err, want)
		}
	}
	if err := m.Add("claude-opus-5-6", " Opus  5.6 ", menu); err != nil {
		t.Fatal(err)
	}
	if err := m.Add("claude-next-9", "", menu); err != nil {
		t.Fatal(err)
	}
	if err := st.SetClaudeMenu(ctx, m); err != nil {
		t.Fatal(err)
	}
	if m, err = st.ClaudeMenu(ctx); err != nil {
		t.Fatal(err)
	}
	merged := m.Merge(menu)
	if c, _ := find(merged, "claude-opus-5-6"); c.Name != "Opus 5.6" {
		t.Errorf("the added model is %+v", c)
	}
	if c, _ := find(merged, "claude-next-9"); c.Name != "claude-next-9" {
		t.Errorf("one added without a name is %+v, want its id", c)
	}
	if len(m.Custom()) != 2 {
		t.Errorf("Custom() = %+v, want the two the user added", m.Custom())
	}
	// What a session sent back only because AgentBox asked isn't remembered as
	// the account's; a model of the same id the account really lists is.
	sent := append(menu,
		api.ChatOptionChoice{Value: "claude-next-9", Name: "claude-next-9", Description: "Custom model (claude-next-9)"},
		api.ChatOptionChoice{Value: "claude-opus-5-6", Name: "Opus 5.6", Description: "For complex work"})
	if got := state.AdvertisedClaudeModels(sent, m.Added); hasValue(got, "claude-next-9") || !hasValue(got, "claude-opus-5-6") || len(got) != 3 {
		t.Errorf("AdvertisedClaudeModels() = %+v", got)
	}

	// Removing them all, the built-in one too, stays that way.
	for _, v := range []string{"claude-opus-5-6", "claude-next-9", "claude-fable-5-2"} {
		if err := m.Remove(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Remove("opus"); err == nil {
		t.Error("a model of the account's own was removed")
	}
	if err := st.SetClaudeMenu(ctx, m); err != nil {
		t.Fatal(err)
	}
	if m, err = st.ClaudeMenu(ctx); err != nil || len(m.Merge(menu)) != len(menu) {
		t.Errorf("after removing every added model: %+v, %v", m.Merge(menu), err)
	}
}

func TestHidingAClaudeModel(t *testing.T) {
	m := fresh(t)
	menu := []api.ChatOptionChoice{{Value: "default"}, {Value: "opus"}, {Value: "haiku"}}
	if err := m.Hide("default", true); err == nil {
		t.Error("the default entry was hidden")
	}
	for _, v := range []string{"haiku", "claude-fable-5-2"} {
		if err := m.Hide(v, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.Visible(menu); hasValue(got, "haiku") || hasValue(got, "claude-fable-5-2") || len(got) != 2 {
		t.Errorf("Visible() = %+v", got)
	}
	// What a chat already runs stays on its own menu, so it keeps its name.
	if got := m.Visible(menu, "haiku"); !hasValue(got, "haiku") {
		t.Errorf("Visible(keep haiku) = %+v", got)
	}
	// The whole menu still has it, to show it again.
	if !hasValue(m.Merge(menu), "haiku") {
		t.Error("a hidden model left the whole menu")
	}
	// Fable hidden by its id stays hidden once the account lists the alias,
	// and showing the alias undoes it.
	if !m.Hides("fable") {
		t.Error("hidden by its id, Fable came back by its alias")
	}
	if err := m.Hide("fable", false); err != nil || m.Hides("claude-fable-5-2") {
		t.Errorf("showing the alias left it hidden (%v)", err)
	}
}

// New models are told by name: an alias keeps its value when it moves on.
func TestNewClaudeModels(t *testing.T) {
	seen := []state.AddedClaudeModel{{Value: "opus", Name: "Opus 5.5"}, {Value: "claude-fable-5-2", Name: "Fable 5.2"}}
	got := state.NewClaudeModels(seen, []api.ChatOptionChoice{
		{Value: "default", Name: "Default (new wording)"},
		{Value: "opus", Name: "Opus 5.6"},
		{Value: "fable", Name: "Fable 5.2"},
		{Value: "claude-lyric-1", Name: "Lyric 1"},
	})
	want := []state.AddedClaudeModel{{Value: "opus", Name: "Opus 5.6"}, {Value: "claude-lyric-1", Name: "Lyric 1"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NewClaudeModels() = %+v, want %+v", got, want)
	}
}

// A model this AgentBox never heard of gets a window that works: the long one
// for an Opus or a Sonnet yet to come, the short one otherwise.
func TestAnUnknownModelHasAWindow(t *testing.T) {
	w := state.ClaudeWindows{}
	for model, want := range map[string]int64{
		"claude-opus-5-6": state.ClaudeFullWindow, "claude-sonnet-6-1": state.ClaudeFullWindow,
		"us.anthropic.claude-opus-7-v1:0": state.ClaudeFullWindow,
		"claude-opus-4-5":                 state.ClaudeShortWindow, "claude-opus-4-1-20250805": state.ClaudeShortWindow,
		"claude-lyric-1": state.ClaudeShortWindow, "my/own.model": state.ClaudeShortWindow,
	} {
		if got := w.Window(model); got != want {
			t.Errorf("Window(%q) = %d, want %d", model, got, want)
		}
		if name, compact := w.Launch(model, "", state.DefaultClaudeCompactWindow); name != model || compact <= 0 || compact > want {
			t.Errorf("Launch(%q) = %q, %d", model, name, compact)
		}
	}
}

func hasValue(choices []api.ChatOptionChoice, value string) bool {
	_, ok := find(choices, value)
	return ok
}

func find(choices []api.ChatOptionChoice, value string) (api.ChatOptionChoice, bool) {
	for _, c := range choices {
		if c.Value == value {
			return c, true
		}
	}
	return api.ChatOptionChoice{}, false
}
