package acp

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestSessionUpdateHelpers(t *testing.T) {
	t.Parallel()
	var u SessionUpdate
	if err := json.Unmarshal([]byte(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hi"}}`), &u); err != nil {
		t.Fatal(err)
	}
	if u.Text() != "hi" {
		t.Errorf("Text() = %q", u.Text())
	}
	for _, raw := range []string{``, `[1]`, `"s"`} { // content that isn't a block reads as empty
		if got := (SessionUpdate{Content: json.RawMessage(raw)}).Text(); got != "" {
			t.Errorf("Text() of %q = %q", raw, got)
		}
	}

	tc := SessionUpdate{Content: json.RawMessage(`[{"type":"diff","path":"a.go","newText":"x"},{"type":"content","content":{"type":"text","text":"out"}}]`)}
	content, ok := tc.ToolContent()
	if !ok || len(content) != 2 || content[0].Path != "a.go" || content[1].Content.Text != "out" {
		t.Errorf("ToolContent() = %+v, %v", content, ok)
	}
	for _, raw := range []string{``, `null`, `{"type":"text"}`, `[{`} {
		if c, ok := (SessionUpdate{Content: json.RawMessage(raw)}).ToolContent(); ok || c != nil {
			t.Errorf("ToolContent() of %q = %v, %v", raw, c, ok)
		}
	}
}

func TestReturned(t *testing.T) {
	t.Parallel()
	for resp, want := range map[string]bool{
		`{"status":"completed"}`:      true,
		`{"status":"async_launched"}`: true,
		`{"isAsync":true}`:            true,
		`{"status":"running"}`:        false,
		`{}`:                          false,
		`"completed"`:                 false, // not an object
		`{bad`:                        false,
		``:                            false,
	} {
		var u SessionUpdate
		u.Meta.ClaudeCode.ToolResponse = json.RawMessage(resp)
		if got := u.Returned(); got != want {
			t.Errorf("Returned() with %q = %v", resp, got)
		}
	}
}

func TestBlockText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		b    ContentBlock
		want string
	}{
		{ContentBlock{Type: "text", Text: "a"}, "a"},
		{ContentBlock{Text: "untyped"}, "untyped"},
		{ContentBlock{Type: "resource_link", Name: "n", URI: "file:///x"}, "[n](file:///x)"},
		{ContentBlock{Type: "image", Text: "ignored"}, "[image]"},
		{ContentBlock{Type: "audio"}, "[audio]"},
	} {
		if got := BlockText(tc.b); got != tc.want {
			t.Errorf("BlockText(%+v) = %q, want %q", tc.b, got, tc.want)
		}
	}
}

func TestSubagentSessionsMeta(t *testing.T) {
	t.Parallel()
	// The adapter reads this exact path; the declaration must survive JSON.
	b, err := json.Marshal(SubagentSessionsMeta())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		JetBrains struct {
			Air struct {
				Version      int      `json:"version"`
				Capabilities []string `json:"capabilities"`
			} `json:"air"`
		} `json:"jetbrains"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.JetBrains.Air.Version != 1 || !reflect.DeepEqual(got.JetBrains.Air.Capabilities, []string{"nativeSubagentSessions", "asyncTasks"}) {
		t.Errorf("got %s", b)
	}
}

func TestMainOutput(t *testing.T) {
	t.Parallel()
	quota := &PromptMeta{Quota: &Quota{TokenCount: &TokenCount{OutputTokens: 90}}}
	for name, tc := range map[string]struct {
		r    PromptResponse
		want int64
	}{
		"usage wins over the quota's whole count": {PromptResponse{Usage: &Usage{OutputTokens: 10}, Meta: quota}, 10},
		"usage of zero is still usage":            {PromptResponse{Usage: &Usage{}, Meta: quota}, 0},
		"quota when there's no usage":             {PromptResponse{Meta: quota}, 90},
		"quota without a count":                   {PromptResponse{Meta: &PromptMeta{Quota: &Quota{}}}, 0},
		"meta without quota":                      {PromptResponse{Meta: &PromptMeta{}}, 0},
		"nothing":                                 {PromptResponse{}, 0},
	} {
		if got := tc.r.MainOutput(); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}
