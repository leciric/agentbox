package hooks

import (
	"encoding/json"
	"strings"
	"testing"
)

func renderOK(t *testing.T, template string, f Facts) string {
	t.Helper()
	got, err := Render(template, f)
	if err != nil {
		t.Fatalf("%s: %v", template, err)
	}
	return string(got)
}

func TestRenderNeverReparsesValues(t *testing.T) {
	t.Parallel()
	// A title that looks like a placeholder, or like JSON, is data: it can't
	// pull in another variable or change the arguments' shape.
	f := Facts{Title: `{{task}}", "evil": "1`, Task: "secret", Vars: map[string]string{"x": `{"a":1}`}}
	if got := renderOK(t, `{"t":"{{title}}","u":"<{{title}}>","x":"{{vars.x}}"}`, f); got !=
		`{"t":"{{task}}\", \"evil\": \"1","u":"<{{task}}\", \"evil\": \"1>","x":"{\"a\":1}"}` {
		t.Errorf("got %s", got)
	}
}

func TestRenderAlternatives(t *testing.T) {
	t.Parallel()
	f := Facts{
		Vars:   map[string]string{"card": "C-1", "empty": ""},
		Before: map[string]Result{"mk": {OK: true, JSON: json.RawMessage(`{"id":"B-9","n":0,"gone":null}`)}},
	}
	for _, tc := range []struct{ tpl, want string }{
		{`{"c":"{{before.mk.json.id | vars.card}}"}`, `{"c":"B-9"}`},
		{`{"c":"{{before.mk.json.gone | vars.card}}"}`, `{"c":"C-1"}`},       // null falls through
		{`{"c":"{{vars.empty | vars.card}}"}`, `{"c":"C-1"}`},                // empty falls through
		{`{"c":"{{vars.empty | vars.none}}"}`, `{"c":""}`},                   // all empty: the last one's value
		{`{"c":"{{before.mk.json.n | vars.card}}"}`, `{"c":0}`},              // zero is a value
		{`{"c":"{{before.no.json.id | before.mk.json.id}}"}`, `{"c":"B-9"}`}, // hook that didn't run
		{`{"c":"id={{before.no.json.id | vars.card}}!"}`, `{"c":"id=C-1!"}`},
	} {
		if got := renderOK(t, tc.tpl, f); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.tpl, got, tc.want)
		}
	}
}

func TestRenderBeforeResults(t *testing.T) {
	t.Parallel()
	f := Facts{Before: map[string]Result{
		"ok":   {OK: true, Text: "fine"},
		"bad":  {OK: false, Error: "boom: 500"},
		"junk": {OK: true, JSON: json.RawMessage(`{not json`)},
		"big":  {OK: true, JSON: json.RawMessage(`{"id":12345678901234567890,"f":1.50,"list":[{"k":"v"}]}`)},
	}}
	for _, tc := range []struct{ tpl, want string }{
		{`{"a":"{{before.ok.ok}}","b":"{{before.bad.ok}}","c":"{{before.never.ok}}"}`, `{"a":true,"b":false,"c":false}`},
		{`{"a":"ok={{before.ok.ok}} never={{before.never.ok}}"}`, `{"a":"ok=true never=false"}`},
		{`{"e":"{{before.bad.error}}"}`, `{"e":"boom: 500"}`},
		{`{"j":"{{before.junk.json}}"}`, `{"j":null}`}, // malformed stored JSON reads as absent, not a panic
		// Numbers keep their digits: no float rounding of a big id.
		{`{"i":"{{before.big.json.id}}","f":"{{before.big.json.f}}","t":"n={{before.big.json.id}}"}`,
			`{"f":1.50,"i":12345678901234567890,"t":"n=12345678901234567890"}`},
		{`{"k":"{{before.big.json.list.0.k}}","oob":"{{before.big.json.list.5.k}}","neg":"{{before.big.json.list.-1}}","word":"{{before.big.json.list.x}}"}`,
			`{"k":"v","neg":null,"oob":null,"word":null}`},
		{`{"l":"list={{before.big.json.list}}"}`, `{"l":"list=[{\"k\":\"v\"}]"}`},
		{`{"deep":"{{before.ok.result.more}}"}`, `{"deep":null}`}, // walking into a string finds nothing
	} {
		if got := renderOK(t, tc.tpl, f); got != tc.want {
			t.Errorf("%s\n got %s\nwant %s", tc.tpl, got, tc.want)
		}
	}
}

func TestRenderTextOfValues(t *testing.T) {
	t.Parallel()
	f := Facts{PR: &PR{Number: 7, URL: "u"}, Project: "<p&q>"}
	// An embedded number is written as digits, and HTML characters aren't escaped.
	if got := renderOK(t, `{"s":"#{{pr.number}} {{project}}"}`, f); got != `{"s":"#7 <p&q>"}` {
		t.Errorf("got %s", got)
	}
	// A PR with neither a number nor a URL is no PR.
	if got := renderOK(t, `{"n":"{{pr.number}}"}`, Facts{PR: &PR{Title: "t"}}); got != `{"n":null}` {
		t.Errorf("got %s", got)
	}
	// Non-string values and keys are untouched, even if they look like placeholders.
	if got := renderOK(t, `{"{{title}}":1,"b":false,"z":null,"f":1.0}`, Facts{Title: "T"}); got != `{"b":false,"f":1.0,"z":null,"{{title}}":1}` {
		t.Errorf("got %s", got)
	}
}

func TestText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   any
		want string
	}{
		{nil, ""}, {"s", "s"}, {json.Number("1.5"), "1.5"}, {true, "true"}, {false, "false"}, {42, "42"},
		{[]any{1, "a"}, `[1,"a"]`}, {map[string]any{"a": nil}, `{"a":null}`}, {make(chan int), ""},
	} {
		if got := text(tc.in); got != tc.want {
			t.Errorf("text(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCheckRejects(t *testing.T) {
	t.Parallel()
	for tpl, want := range map[string]string{
		`{"a":"{{ }}"}`:                 "names no variable",
		`{"a":"{{title | }}"}`:          "names no variable",
		`{"a":"{{ti tle}}"}`:            "names no variable",
		`{"a":"{{vars}}"}`:              "hook variable",
		`{"a":"{{vars.a.b}}"}`:          "hook variable",
		`{"a":"{{vars.bad name}}"}`:     "names no variable",
		`{"a":"{{vars.é}}"}`:            "hook variable",
		`{"a":"{{before.x}}"}`:          "names no result",
		`{"a":["ok",{"b":"{{nope}}"}]}`: "{{nope}}",
		`{"a":"{{title}}"} trailing`:    "more after",
		`{"a":"{{title}}"}{"b":1}`:      "more after",
		`[{"a":1}]`:                     "must be a JSON object",
		`null`:                          "must be a JSON object",
		`{"a":"{{title}}"`:              "aren't JSON",
	} {
		_, err := Check(tpl)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Check(%s) = %v, want %q", tpl, err, want)
		}
		if _, err := Render(tpl, Facts{}); err == nil {
			t.Errorf("Render(%s) took it", tpl)
		}
	}
	// Braces that aren't a placeholder are plain text; the innermost pair is the placeholder.
	if got := renderOK(t, `{"a":"{ {x} } {{{title}}} {{"}`, Facts{Title: "T"}); got != `{"a":"{ {x} } {T} {{"}` {
		t.Errorf("got %s", got)
	}
}

func TestWhenCases(t *testing.T) {
	t.Parallel()
	vars := map[string]string{"ticket": "LIN-1", "blank": ""}
	for _, tc := range []struct {
		when string
		want bool
	}{
		{"", true}, {"   ", true},
		{"vars.ticket", true}, {" vars.ticket ", true},
		{"vars.blank", false}, {"vars.missing", false},
		{"!vars.ticket", false}, {"!vars.blank", true}, {"!vars.missing", true},
		{"! vars.missing", true},
		// Conditions that don't parse never run, whatever the vars.
		{"ticket", false}, {"vars.", false}, {"!!vars.x", false}, {"vars.a b", false}, {"$vars.ticket", false}, {"vars.ticket && vars.blank", false},
	} {
		if got := Runs(tc.when, vars); got != tc.want {
			t.Errorf("Runs(%q) = %v, want %v", tc.when, got, tc.want)
		}
	}
	if err := CheckWhen("vars.ticket"); err != nil {
		t.Error(err)
	}
	if err := CheckWhen("pr.url"); err == nil || !strings.Contains(err.Error(), "vars.<name>") {
		t.Errorf("CheckWhen(pr.url) = %v", err)
	}
	if got := Runs("vars.x", nil); got {
		t.Error("nil vars ran a positive condition")
	}
}

func TestCheckVarsAndNames(t *testing.T) {
	t.Parallel()
	if err := CheckVars(map[string]string{"a-b_9": "x", strings.Repeat("n", 40): strings.Repeat("v", MaxVarValue)}); err != nil {
		t.Error(err)
	}
	tooMany := map[string]string{}
	for i := range MaxVars + 1 {
		tooMany[strings.Repeat("a", i+1)] = ""
	}
	for name, vars := range map[string]map[string]string{
		"too many":   tooMany,
		"bad name":   {"has space": "x"},
		"dotted":     {"a.b": "x"},
		"empty name": {"": "x"},
		"long name":  {strings.Repeat("n", 41): "x"},
		"long value": {"a": strings.Repeat("v", MaxVarValue+1)},
	} {
		if err := CheckVars(vars); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if CheckName("ticket") != nil || CheckName("") == nil || CheckName("a b") == nil {
		t.Error("CheckName")
	}
	for name, want := range map[string]bool{"before.x.ok": true, "pr.url": true, "how": true, "reason": true, "title": false, "vars.pr": false, "project": false} {
		if AfterRetireOnly(name) != want {
			t.Errorf("AfterRetireOnly(%s) != %v", name, want)
		}
	}
}

func TestResultJSONCases(t *testing.T) {
	t.Parallel()
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	for _, tc := range []struct {
		name       string
		structured json.RawMessage
		text, want string
	}{
		{"structured wins", raw(`{"a":1}`), `{"b":2}`, `{"a":1}`},
		{"invalid structured falls back to text", raw(`{bad`), `[1,2]`, `[1,2]`},
		{"text object", nil, "  {\"b\":2}\n", `{"b":2}`},
		{"text scalar isn't offered", nil, `42`, ""},
		{"text string isn't offered", nil, `"x"`, ""},
		{"invalid text", nil, `{oops`, ""},
		{"blank structured", raw("  "), "plain", ""},
		{"nothing", nil, "", ""},
	} {
		if got := string(ResultJSON(tc.structured, tc.text)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
