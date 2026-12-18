package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"agentbox/internal/acp"
	"agentbox/internal/redact"
)

// Not parallel: what redact knows is the process's, and this test empties it.
func TestSecretsAreMaskedInWhatTheChatPublishesAndStores(t *testing.T) {
	const value = "Zq9-made-up-secret_77" // made up for this test
	redact.ForgetAll()
	t.Cleanup(redact.ForgetAll)
	redact.Learn([]redact.Known{{Name: "SHOP_TOKEN", Value: value}})
	encoded := base64.StdEncoding.EncodeToString([]byte("user:" + value))

	store := openStore(t)
	f := newFakeTool(func(f *fakeTool, s, _ string) acp.PromptResponse {
		// The value cut across three chunks, as a model streams it.
		for _, piece := range []string{"Your token is Zq9-ma", "de-up-sec", "ret_77, and that's all"} {
			f.update(s, `{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"`+piece+`"}}`)
		}
		f.update(s, `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"It ends in ret_77: Zq9-made-up-secr"}}`)
		f.update(s, `{"sessionUpdate":"tool_call","toolCallId":"t1","title":"curl -H 'Authorization: Basic `+encoded+`'","kind":"execute","status":"in_progress","rawInput":{"command":"echo `+value+`"}}`)
		f.update(s, `{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","rawOutput":"SHOP_TOKEN=`+value+`\n"}`)
		return acp.PromptResponse{StopReason: "end_turn"}
	})
	m, rec := newManager(t, store, f)
	if _, err := m.Send(testAgent, "Show me "+value); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, testAgent, "the turn to end", turnsEnded(1))

	if it := find(th, "assistant", 0); it.Text != "Your token is ‹secret:SHOP_TOKEN›, and that's all" {
		t.Errorf("message = %q", it.Text)
	}
	if it := find(th, "user", 0); it.Text != "Show me ‹secret:SHOP_TOKEN›" {
		t.Errorf("user message = %q", it.Text)
	}
	// What was held back of the thought, a value's start, comes out when it
	// closes, as itself.
	if it := find(th, "thought", 0); it.Text != "It ends in ret_77: Zq9-made-up-secr" {
		t.Errorf("thought = %q", it.Text)
	}
	inThread, _ := json.Marshal(th)
	events, _ := json.Marshal(rec.all())
	rows, err := store.ChatItems(context.Background(), testAgent.Project, testAgent.Name)
	if err != nil {
		t.Fatal(err)
	}
	var stored strings.Builder
	for _, r := range rows {
		stored.Write(r.Data)
	}
	for what, got := range map[string]string{"thread": string(inThread), "events": string(events), "stored": stored.String()} {
		if strings.Contains(got, value) || strings.Contains(got, encoded[8:]) {
			t.Errorf("the %s holds the value", what)
		}
		if !strings.Contains(got, "‹secret:SHOP_TOKEN›") {
			t.Errorf("the %s has no placeholder", what)
		}
	}
	// The events' appended text never showed the value whole, nor any
	// piece of it past what a chunk could still turn into.
	var appended strings.Builder
	for _, ev := range rec.all() {
		if ev.Append != nil {
			appended.WriteString(ev.Append.Text)
		}
	}
	if strings.Contains(appended.String(), "Zq9-made-up") {
		t.Errorf("appended text showed part of the value: %q", appended.String())
	}
}
