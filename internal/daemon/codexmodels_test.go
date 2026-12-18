package daemon

import (
	"context"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/credentials"
)

// With a Codex login, Settings says agents can run Codex and carries Codex's
// catalog, each model with its efforts, asked of Codex in the background;
// with none it says neither and doesn't ask.
func TestSettingsCarryCodexModels(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	asked := make(chan struct{}, 4)
	d.srv.mu.Lock()
	d.srv.codexModelsFor = func(context.Context) ([]api.ChatOptionChoice, error) {
		asked <- struct{}{}
		return []api.ChatOptionChoice{{Value: "gpt-6.3-astra", Name: "GPT-6.3-Astra", Efforts: []string{"low", "xhigh"}}}, nil
	}
	d.srv.mu.Unlock()

	if s, err := d.client.Settings(ctx); err != nil || s.CodexReady || len(s.CodexModelChoices) != 0 {
		t.Errorf("with no Codex login: ready %v, menu %v, %v", s.CodexReady, s.CodexModelChoices, err)
	}
	if len(asked) != 0 {
		t.Error("asked Codex for its models with no login")
	}
	if err := (credentials.Store{Dir: d.paths.Credentials()}).SaveToolAccount("codex", "", "work", []byte(`{"OPENAI_API_KEY":"sk"}`)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Codex's catalog arriving", func() bool {
		s, err := d.client.Settings(ctx)
		return err == nil && s.CodexReady && len(s.CodexModelChoices) == 1 && len(s.CodexModelChoices[0].Efforts) == 2
	})
}
