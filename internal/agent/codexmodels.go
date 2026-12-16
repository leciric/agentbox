package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"agentbox/internal/api"
)

// codexModelsTimeout bounds CodexModels, an npm install included the first
// time.
const codexModelsTimeout = 3 * time.Minute

// CodexModels is Codex's model menu, each model with the reasoning efforts it
// takes, as the Codex that agents run names it: `codex debug models`, run
// through the lead's codex-acp (its `cli` passthrough to the Codex it
// bundles), installed the first time as a lead on Codex would be.
//
// It runs in a scratch CODEX_HOME with no login in it, so it is the catalog
// Codex ships with rather than one fetched for an account. A login there
// would have Codex refresh its token into the scratch home, and OpenAI
// rotates refresh tokens, so the stored account would be signed out. The
// models a chat's session lists are what an account really has; this is what
// is worth offering before one has started. Models Codex hides from its own
// picker are left out.
func (m *Manager) CodexModels(ctx context.Context) ([]api.ChatOptionChoice, error) {
	ctx, cancel := context.WithTimeout(ctx, codexModelsTimeout)
	defer cancel()
	t, err := m.leadNPMTool(ctx, "codex")
	if err != nil {
		return nil, err
	}
	path, nodeBin, err := m.ensureNPMTool(ctx, "codex", t, func(string) {})
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.Creds.Dir, 0o700); err != nil {
		return nil, err
	}
	home, err := os.MkdirTemp(m.Creds.Dir, ".codex-models-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(home) }()
	cmd := exec.CommandContext(ctx, path, "cli", "debug", "models")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + home, "PATH=" + nodeBin + string(os.PathListSeparator) + systemPath}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("codex debug models: %w: %s", err, tail(stderr.String()))
	}
	return parseCodexModels(stdout.Bytes())
}

// parseCodexModels reads `codex debug models`: {"models": [{"slug",
// "display_name", "description", "visibility", "supported_reasoning_levels":
// [{"effort"}]}]}. Only the models Codex lists in its own picker
// (visibility "list") are kept.
func parseCodexModels(b []byte) ([]api.ChatOptionChoice, error) {
	var catalog struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Description string `json:"description"`
			Visibility  string `json:"visibility"`
			Levels      []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &catalog); err != nil {
		return nil, fmt.Errorf("reading Codex's models: %w", err)
	}
	var choices []api.ChatOptionChoice
	for _, model := range catalog.Models {
		if model.Slug == "" || model.Visibility != "" && model.Visibility != "list" {
			continue
		}
		choice := api.ChatOptionChoice{Value: model.Slug, Name: model.DisplayName, Description: model.Description}
		for _, l := range model.Levels {
			if l.Effort != "" {
				choice.Efforts = append(choice.Efforts, l.Effort)
			}
		}
		choices = append(choices, choice)
	}
	if len(choices) == 0 {
		return nil, errors.New("codex debug models named no models")
	}
	return choices, nil
}

// codexEffortOffered refuses an effort the model chosen with it doesn't take,
// when menu (SettingCodexModelChoices) names that model and its levels. A
// model the menu doesn't know, or an installation with no menu yet, is let
// through: what an account runs is Codex's answer, not this list's.
func codexEffortOffered(menu, model, effort string) error {
	if menu == "" {
		return nil
	}
	var choices []api.ChatOptionChoice
	if err := json.Unmarshal([]byte(menu), &choices); err != nil {
		return nil
	}
	i := slices.IndexFunc(choices, func(c api.ChatOptionChoice) bool { return c.Value == model })
	if i < 0 || len(choices[i].Efforts) == 0 || slices.Contains(choices[i].Efforts, effort) {
		return nil
	}
	return fmt.Errorf("the effort %q isn't one Codex's %s takes: it takes %s", effort, model, strings.Join(choices[i].Efforts, ", "))
}
