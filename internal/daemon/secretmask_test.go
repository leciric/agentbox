package daemon

import (
	"context"
	"strings"
	"testing"

	"agentbox/internal/state"
)

// A value stored as a secret after a chat quoted it leaves that chat at the
// next check, once: the check after finds the same secrets and reads nothing.
func TestStoredTranscriptsAreMaskedWhenTheSecretsChange(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	const value = "made-up-later-secret-5521" // made up for this test, unique to it
	data := []byte(`{"id":"i1","kind":"assistant","text":"try ` + value + `"}`)
	if err := d.srv.store.SaveChatItems(ctx, "masked", "agent-01", []state.ChatItem{{ID: "i1", Data: data}}); err != nil {
		t.Fatal(err)
	}
	// Stored straight into the table, as a sync or an import does, so the
	// daemon wasn't told.
	sealed, err := d.srv.secrets().Seal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.store.SetSecret(ctx, state.Secret{Project: "masked", Name: "LATER_KEY", Value: sealed}); err != nil {
		t.Fatal(err)
	}
	d.srv.maskStoredOnce(ctx)
	items, err := d.srv.store.ChatItems(ctx, "masked", "agent-01")
	if err != nil || len(items) != 1 {
		t.Fatalf("items %v, %v", items, err)
	}
	if got := string(items[0].Data); strings.Contains(got, value) || !strings.Contains(got, "‹secret:LATER_KEY›") {
		t.Errorf("stored item = %s", got)
	}
	version, _ := d.srv.store.SecretsVersion(ctx)
	if done, _ := d.srv.store.Setting(ctx, maskedSecretsSetting); done != version {
		t.Errorf("the pass wasn't marked done: %q, want %q", done, version)
	}
}
