package transfer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agentbox/internal/redact"
	"agentbox/internal/state"
)

// Not parallel: what redact knows is the process's.
func TestExportsAndImportsMaskSecretsInTranscripts(t *testing.T) {
	const value = "made-up-transfer-secret-9" // made up for this test
	redact.ForgetAll()
	t.Cleanup(redact.ForgetAll)
	in := newInstance(t)
	ctx := context.Background()
	// Stored before the value was known, as an older AgentBox stored it.
	data := `{"id":"i1","kind":"assistant","text":"` + value + `"}`
	if err := in.Store.SaveChatItems(ctx, "p", "a", []state.ChatItem{{ID: "i1", Data: []byte(data)}}); err != nil {
		t.Fatal(err)
	}
	redact.Learn([]redact.Known{{Name: "TRANSFER_KEY", Value: value}})

	rows, err := dumpWhere(ctx, in.Store.DB(), tableSpec{table: "chat_items", where: agentOf}, "p", "a")
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(rows)
	if strings.Contains(string(out), value) || !strings.Contains(string(out), "‹secret:TRANSFER_KEY›") {
		t.Errorf("the export holds the value: %s", out)
	}
	if got := maskText("chat_items", "data", []string{"project", "agent", "id"}, data); got == data {
		t.Error("an imported item kept the value")
	}
	if got := maskText("chat_items", "id", []string{"project", "agent", "id"}, value); got != value {
		t.Error("a key was masked")
	}
	if got := maskText("connectors", "config", nil, value); got != value {
		t.Error("a table that isn't text was masked")
	}
}
