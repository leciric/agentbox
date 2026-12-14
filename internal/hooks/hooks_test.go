package hooks

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	f := Facts{
		Project: "shop", Agent: "agent-07", Title: `Fix "login"`, Task: "line one\nline two", Branch: "agentbox/fix-login",
		Model: "opus", AI: "claude", Event: AfterRetire, How: "destroy", Reason: "merged",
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
		{"model and tool", `{"m":"{{model}} on {{ai}}"}`, `{"m":"opus on claude"}`},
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

func TestRenderVars(t *testing.T) {
	f := Facts{
		Event: AfterRetire, Vars: map[string]string{"card": "632", "empty": ""},
		Before: map[string]Result{
			"board-card": {OK: true, JSON: json.RawMessage(`{"card":{"id":"700","none":null}}`)},
		},
	}
	tests := []struct{ name, template, want string }{
		{"var", `{"c":"{{vars.card}}","t":"card #{{ vars.card }}"}`, `{"c":"632","t":"card #632"}`},
		{"missing var is empty", `{"m":"{{vars.nope}}","t":"[{{vars.nope}}]"}`, `{"m":"","t":"[]"}`},
		{"fallback takes the first", `{"id":"{{before.board-card.json.card.id | vars.card}}"}`, `{"id":"700"}`},
		{"fallback past null", `{"id":"{{before.board-card.json.card.none | vars.card}}"}`, `{"id":"632"}`},
		{"fallback past a hook that didn't run", `{"id":"{{before.skipped.json.card.id|vars.card}}","in":"#{{before.skipped.result | vars.card}}"}`, `{"id":"632","in":"#632"}`},
		{"fallback past empty", `{"id":"{{vars.empty | vars.card}}"}`, `{"id":"632"}`},
		{"fallback all empty is the last", `{"a":"{{vars.empty | before.skipped.json.id}}","b":"{{before.skipped.json.id | vars.nope}}"}`, `{"a":null,"b":""}`},
		{"a hook that didn't run isn't ok", `{"ok":"{{before.skipped.ok}}","ran":"{{before.board-card.ok}}"}`, `{"ok":false,"ran":true}`},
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
	// Before create, the vars are there too.
	got, err := Render(`{"c":"{{vars.card}}"}`, Facts{Event: BeforeCreate, Vars: map[string]string{"card": "9"}})
	if err != nil || string(got) != `{"c":"9"}` {
		t.Errorf("before_create: %s, %v", got, err)
	}
}

func TestCheckFallbacksAndVars(t *testing.T) {
	used, err := Check(`{"id":"{{before.board-card.json.card.id | vars.card}}","t":"{{ title|agent }}"}`)
	if err != nil || strings.Join(used, ",") != "before.board-card.json.card.id,vars.card,title,agent" {
		t.Errorf("used = %v, %v", used, err)
	}
	for _, bad := range []string{
		`{"a":"{{vars.card | titel}}"}`, // each alternative is checked
		`{"a":"{{before.x | vars.card}}"}`,
		`{"a":"{{vars.card |}}"}`,
		`{"a":"{{ | vars.card}}"}`,
		`{"a":"{{vars}}"}`,
		`{"a":"{{vars.a.b}}"}`,
		`{"a":"{{vars.has space}}"}`,
		`{"a":"{{title agent}}"}`,
	} {
		if _, err := Check(bad); err == nil {
			t.Errorf("Check(%s) took it", bad)
		}
	}
	if AfterRetireOnly("vars.card") {
		t.Error("vars are for both events")
	}
}

func TestWhen(t *testing.T) {
	vars := map[string]string{"card": "632", "empty": ""}
	for _, tt := range []struct {
		when string
		runs bool
	}{
		{"", true}, {"vars.card", true}, {"!vars.card", false}, {" ! vars.card ", false},
		{"vars.empty", false}, {"!vars.empty", true}, {"vars.nope", false}, {"!vars.nope", true},
	} {
		if err := CheckWhen(tt.when); err != nil {
			t.Errorf("CheckWhen(%q): %v", tt.when, err)
		}
		if got := Runs(tt.when, vars); got != tt.runs {
			t.Errorf("Runs(%q) = %v, want %v", tt.when, got, tt.runs)
		}
	}
	if !Runs("", nil) || Runs("vars.card", nil) || !Runs("!vars.card", nil) {
		t.Error("with no vars")
	}
	for _, bad := range []string{"card", "vars.", "vars.a.b", "title", "!!vars.card", "{{vars.card}}", "vars.card == 1"} {
		if CheckWhen(bad) == nil {
			t.Errorf("CheckWhen(%q) took it", bad)
		}
		if Runs(bad, vars) {
			t.Errorf("Runs(%q) ran a condition that doesn't parse", bad)
		}
	}
}

func TestCheckVars(t *testing.T) {
	if err := CheckVars(map[string]string{"card": "632", "board_id": "", "x-1": "y"}); err != nil {
		t.Error(err)
	}
	if err := CheckVars(nil); err != nil {
		t.Error(err)
	}
	many := map[string]string{}
	for i := range MaxVars + 1 {
		many[strings.Repeat("a", i+1)] = "v"
	}
	for _, bad := range []map[string]string{
		{"": "x"}, {"a.b": "x"}, {"has space": "x"}, {"card": strings.Repeat("x", MaxVarValue+1)}, many,
	} {
		if CheckVars(bad) == nil {
			t.Errorf("CheckVars(%v) took it", len(bad))
		}
	}
}
