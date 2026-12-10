package hooks

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	f := Facts{
		Project: "shop", Agent: "agent-07", Title: `Fix "login"`, Task: "line one\nline two", Branch: "agentbox/fix-login",
		Event: AfterRetire, How: "destroy", Reason: "merged",
		PR: &PR{URL: "https://github.com/o/r/pull/12", Number: 12, Title: "fix: login", State: "merged"},
		Before: map[string]Result{
			"ticket": {OK: true, Text: `{"issue":{"id":"LIN-4","labels":["a","b"]}}`, JSON: json.RawMessage(`{"issue":{"id":"LIN-4","labels":["a","b"]}}`)},
			"note":   {OK: true, Text: "created page 99"},
		},
	}
	tests := []struct{ name, template, want string }{
		{"embedded text", `{"text":"{{agent}} ({{title}}) on {{ branch }}"}`, `{"text":"agent-07 (Fix \"login\") on agentbox/fix-login"}`},
		{"whole value keeps its type", `{"n":"{{pr.number}}","url":"{{pr.url}}"}`, `{"n":12,"url":"https://github.com/o/r/pull/12"}`},
		{"before text", `{"body":"{{before.note.result}}"}`, `{"body":"created page 99"}`},
		{"before json path", `{"id":"{{before.ticket.json.issue.id}}","second":"{{before.ticket.json.issue.labels.1}}"}`, `{"id":"LIN-4","second":"b"}`},
		{"before json object", `{"o":"{{before.ticket.json.issue}}"}`, `{"o":{"id":"LIN-4","labels":["a","b"]}}`},
		{"missing is null or empty", `{"a":"{{before.nope.result}}","b":"x{{before.nope.json.id}}y","c":"{{before.note.json.id}}"}`, `{"a":null,"b":"xy","c":null}`},
		{"nested and arrays", `{"l":["{{how}}",{"r":"{{reason}}"}],"keep":3,"t":true}`, `{"keep":3,"l":["destroy",{"r":"merged"}],"t":true}`},
		{"newlines stay inside the string", `{"task":"{{task}}"}`, `{"task":"line one\nline two"}`},
		{"empty template", ``, `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Render(tt.template, f)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestRenderWithoutPR(t *testing.T) {
	got, err := Render(`{"n":"{{pr.number}}","u":"PR: {{pr.url}}"}`, Facts{})
	if err != nil || string(got) != `{"n":null,"u":"PR: "}` {
		t.Errorf("got %s, %v", got, err)
	}
}

func TestCheck(t *testing.T) {
	used, err := Check(`{"a":"{{before.ticket.json.id}}","b":["{{ title }}","{{before.ticket.json.id}}"]}`)
	if err != nil || strings.Join(used, ",") != "before.ticket.json.id,title" {
		t.Errorf("used = %v, %v", used, err)
	}
	for _, bad := range []string{`{"a":"{{titel}}"}`, `{"a":"{{}}"}`, `{"a":"{{before.x}}"}`, `[1]`, `"x"`, `{"a":`, `{} {}`} {
		if _, err := Check(bad); err == nil {
			t.Errorf("Check(%s) took it", bad)
		}
	}
	if !AfterRetireOnly("pr.url") || !AfterRetireOnly("before.x.result") || AfterRetireOnly("title") {
		t.Error("AfterRetireOnly")
	}
}

func TestCheckName(t *testing.T) {
	if err := CheckName("linear-ticket"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "Ticket", "a.b", "has space"} {
		if CheckName(bad) == nil {
			t.Errorf("CheckName(%q) took it", bad)
		}
	}
}

func TestResultJSON(t *testing.T) {
	if got := ResultJSON(json.RawMessage(`{"a":1}`), "text"); string(got) != `{"a":1}` {
		t.Errorf("structured: %s", got)
	}
	if got := ResultJSON(nil, ` {"b":2} `); string(got) != `{"b":2}` {
		t.Errorf("text: %s", got)
	}
	if got := ResultJSON(nil, "not json"); got != nil {
		t.Errorf("plain: %s", got)
	}
}
