package acp

import (
	"regexp"
	"strconv"
	"strings"
)

// ClaudeSessionMeta is session/new's, session/resume's and session/load's
// _meta for Claude Code. The adapter spreads _meta.claudeCode.options into the
// Agent SDK's options, over its own defaults.
//
// It turns prompt suggestions off: the adapter defaults promptSuggestions to
// true, which costs one extra request every turn for a suggestion nothing in
// AgentBox shows.
//
// And it asks for Claude's thinking as summarized text, for a model that takes
// it (ClaudeAdaptiveThinking). Left to itself, the SDK asks current models for
// display "omitted", whose thinking blocks stream with no text, which the
// adapter drops, so the client sees no agent_thought_chunk at all. Adaptive is
// current models' default anyway, and the only thinking type they take:
// "enabled" with a budget, and "disabled", are refused.
//
// custom are the models the user added in Settings: Claude Code lists them in
// the session's menu too (claudePicker).
func ClaudeSessionMeta(model string, custom ...ClaudeModel) map[string]any {
	options := map[string]any{"promptSuggestions": false}
	if picker := claudePicker(custom); picker != nil {
		options["settings"] = picker
	}
	if ClaudeAdaptiveThinking(model) {
		options["thinking"] = map[string]any{"type": "adaptive", "display": "summarized"}
	}
	return claudeMeta(options)
}

func claudeMeta(options map[string]any) map[string]any {
	return map[string]any{"claudeCode": map[string]any{"options": options}}
}

// ClaudeModel is a model Claude Code is asked to list: its id, and the name
// to show for it.
type ClaudeModel struct{ ID, Name string }

// ClaudeCustomModelsMeta is session/new's _meta for a session that needs only
// the user's added models listed, or nil without any.
func ClaudeCustomModelsMeta(custom ...ClaudeModel) map[string]any {
	picker := claudePicker(custom)
	if picker == nil {
		return nil
	}
	return claudeMeta(map[string]any{"settings": picker})
}

// claudePicker is Claude Code's modelPicker setting with a row per model, or
// nil without any. A session's set_config_option takes only what its menu
// lists, or what the API then says exists, so without this an added model
// could be chosen only as a session starts. Checked on Claude Code 2.1.354
// with claude-agent-acp 0.119.0: the built-in rows stay, an id Claude Code
// never heard of gets a row described "Custom model (id)", and one that an
// alias already is ("claude-opus-5-6" while opus is Opus 5.6) gets none, but
// setting it chooses the alias. It goes in the session's own settings, not the
// machine's settings.json, so removing a model leaves nothing behind.
func claudePicker(custom []ClaudeModel) map[string]any {
	if len(custom) == 0 {
		return nil
	}
	rows := make([]map[string]any, 0, len(custom))
	for _, m := range custom {
		row := map[string]any{"model": m.ID}
		if m.Name != "" {
			row["label"] = m.Name
		}
		rows = append(rows, row)
	}
	return map[string]any{"modelPicker": map[string]any{"options": rows}}
}

// claudeVersioned finds a model id's family and version: "claude-haiku-4-5-20251001",
// "us.anthropic.claude-sonnet-4-5-v1:0", "claude-opus-4-1".
var claudeVersioned = regexp.MustCompile(`claude-(opus|sonnet|haiku|fable|mythos)-(\d+)(?:-(\d{1,2}))?(?:\D|$)`)

// ClaudeAdaptiveThinking reports whether model takes thinking {type: "adaptive"}:
// Claude 4.6 and later, Fable and Mythos. Claude Haiku 4.5, Sonnet and Opus 4.5
// and older take only a budget_tokens, and answer adaptive with a 400. An alias
// ("opus", "haiku", "default", "opus[1m]") or no model at all is Claude Code's
// current model of that name, so it does. Ids in the old order
// ("claude-3-7-sonnet-20250219") are all older than 4.6.
func ClaudeAdaptiveThinking(model string) bool {
	m := strings.ToLower(model)
	if strings.Contains(m, "claude-3") {
		return false
	}
	match := claudeVersioned.FindStringSubmatch(m)
	if match == nil {
		return true
	}
	if match[1] == "fable" || match[1] == "mythos" {
		return true
	}
	major, _ := strconv.Atoi(match[2])
	minor, _ := strconv.Atoi(match[3])
	return major > 4 || major == 4 && minor >= 6
}
