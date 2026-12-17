package state_test

import (
	"context"
	"strings"
	"testing"

	"agentbox/internal/redact"
	"agentbox/internal/state"
)

// Not parallel: what redact knows is the process's.
func TestMaskStoredSecretsRewritesWhatWasStoredBefore(t *testing.T) {
	const value = "made-up-db-password-31" // made up for this test
	ctx := context.Background()
	redact.ForgetAll()
	t.Cleanup(redact.ForgetAll)
	st := openStore(t)

	// Stored while nothing was known: as it was before this pass existed.
	item := `{"id":"i1","kind":"assistant","text":"the password is ` + value + `"}`
	plain := `{"id":"i2","kind":"assistant","text":"nothing secret here"}`
	if err := st.SaveChatItems(ctx, "p", "a", []state.ChatItem{{ID: "i1", Position: 0, Data: []byte(item)}, {ID: "i2", Position: 1, Data: []byte(plain)}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveChat(ctx, "p", "a", state.Chat{Handoff: "earlier: " + value}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddAgentEvent(ctx, state.AgentEvent{ID: "e1", Project: "p", Agent: "a", Data: []byte(`{"summary":"used ` + value + `"}`)}); err != nil {
		t.Fatal(err)
	}
	if rows, err := st.MaskStoredSecrets(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("with nothing known: %v, %v", rows, err)
	}

	redact.Learn([]redact.Known{{Name: "DB_PASSWORD", Value: value}})
	rows, err := st.MaskStoredSecrets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rows["chat_items"] != 1 || rows["chats"] != 1 || rows["agent_events"] != 1 {
		t.Errorf("rewrote %v", rows)
	}
	items, err := st.ChatItems(ctx, "p", "a")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(items[0].Data); strings.Contains(got, value) || !strings.Contains(got, "‹secret:DB_PASSWORD›") {
		t.Errorf("item = %s", got)
	}
	if got := string(items[1].Data); got != plain {
		t.Errorf("an item with nothing to mask changed: %s", got)
	}
	if c, _ := st.Chat(ctx, "p", "a"); c.Handoff != "earlier: ‹secret:DB_PASSWORD›" {
		t.Errorf("handoff = %q", c.Handoff)
	}
	// The search index follows the item: the value can't be found.
	var hits int
	if err := st.DB().QueryRowContext(ctx, `SELECT count(*) FROM chat_items_fts WHERE chat_items_fts MATCH ?`, `"`+value[:12]+`"`).Scan(&hits); err != nil || hits != 0 {
		t.Errorf("search finds the value: %d, %v", hits, err)
	}
	// Safe to run again: nothing left to do.
	if rows, err := st.MaskStoredSecrets(ctx); err != nil || len(rows) != 0 {
		t.Errorf("a second run rewrote %v, %v", rows, err)
	}

	// From now on the store masks what it writes.
	if err := st.SaveChatItems(ctx, "p", "a", []state.ChatItem{{ID: "i3", Position: 2, Data: []byte(`{"id":"i3","text":"` + value + `"}`)}}); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.ChatItems(ctx, "p", "a"); strings.Contains(string(items[2].Data), value) {
		t.Errorf("a new item was stored with the value: %s", items[2].Data)
	}
}

func TestSecretsVersionChangesWithTheSecrets(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	before, err := st.SecretsVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSecret(ctx, state.Secret{Project: "p", Name: "X", Value: []byte("sealed")}); err != nil {
		t.Fatal(err)
	}
	after, _ := st.SecretsVersion(ctx)
	if after == before {
		t.Errorf("version stayed %s", after)
	}
	all, err := st.AllSecrets(ctx)
	if err != nil || len(all) != 1 {
		t.Errorf("AllSecrets = %v, %v", all, err)
	}
}
