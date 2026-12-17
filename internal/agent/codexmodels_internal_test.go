package agent

import (
	"slices"
	"testing"
)

// parseCodexModels keeps the models Codex lists in its own picker, each with
// its reasoning levels, from `codex debug models`.
func TestParseCodexModels(t *testing.T) {
	t.Parallel()
	got, err := parseCodexModels([]byte(`{"models":[
		{"slug":"gpt-6.3-astra","display_name":"GPT-6.3-Astra","description":"Most capable.","visibility":"list",
		 "supported_reasoning_levels":[{"effort":"low"},{"effort":"xhigh"},{"effort":"ultra"}]},
		{"slug":"codex-auto-review","display_name":"Auto review","visibility":"hide","supported_reasoning_levels":[{"effort":"low"}]},
		{"slug":"gpt-5.5","display_name":"GPT-5.5","visibility":"list","supported_reasoning_levels":[]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Value != "gpt-6.3-astra" || got[0].Name != "GPT-6.3-Astra" ||
		!slices.Equal(got[0].Efforts, []string{"low", "xhigh", "ultra"}) || got[1].Value != "gpt-5.5" || got[1].Efforts != nil {
		t.Errorf("parseCodexModels = %+v", got)
	}
	if _, err := parseCodexModels([]byte(`{"models":[]}`)); err == nil {
		t.Error("an empty catalog was taken for a menu")
	}
	if _, err := parseCodexModels([]byte(`not json`)); err == nil {
		t.Error("output that isn't JSON was taken for a menu")
	}
}
