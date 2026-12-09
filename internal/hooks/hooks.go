// Package hooks renders an agent lifecycle hook's arguments: a JSON template
// whose strings may name the agent's facts as {{name}}. The daemon runs the
// hooks (internal/daemon/hooks.go); this is only the template language, with
// no I/O, so it can be checked when a hook is saved and tested on its own.
//
// A string that is nothing but one placeholder becomes the value itself, so
// "{{pr.number}}" is a number and "{{before.ticket.json}}" an object; a
// placeholder inside a longer string is written into it as text. Only string
// values are rendered: keys, numbers and booleans are left as they are, and a
// value is never parsed again, so nothing an agent's title holds can change
// the arguments' shape.
package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"agentbox/internal/naming"
)

// The events a hook runs on, as state names them.
const (
	BeforeCreate = "before_create"
	AfterRetire  = "after_retire"
)

// Events are the events there are, in the order they happen.
var Events = []string{BeforeCreate, AfterRetire}

// Variables are the names a template may use, and what each is. before.* and
// pr.* are for after_retire.
var Variables = []struct{ Name, About string }{
	{"project", "the project's name"},
	{"agent", "the agent's name, like agent-12"},
	{"title", "the agent's title"},
	{"task", "the task it was given"},
	{"branch", "its branch"},
	{"model", "the model it was asked to start on; empty for the project's default"},
	{"ai", "its AI tool: claude, codex, opencode or cursor"},
	{"event", "before_create or after_retire"},
	{"how", "after_retire: stop or destroy"},
	{"reason", "after_retire: why, like retired, destroyed, merged, or the cleanup's reason"},
	{"pr.url", "after_retire: its pull request's URL, empty when it has none"},
	{"pr.number", "after_retire: its pull request's number, null when it has none"},
	{"pr.title", "after_retire: its pull request's title"},
	{"pr.state", "after_retire: open, closed or merged"},
	{"before.<hook>.result", "after_retire: what that before_create hook's tool returned for this agent, as text"},
	{"before.<hook>.json.<path>", "after_retire: a value inside it, when it returned JSON: dot-separated keys and array indexes, like before.ticket.json.issue.id"},
	{"before.<hook>.ok", "after_retire: whether that call succeeded"},
	{"before.<hook>.error", "after_retire: why it failed"},
}

var roots = []string{"project", "agent", "title", "task", "branch", "model", "ai", "event", "how", "reason", "pr", "before"}

var placeholder = regexp.MustCompile(`\{\{\s*([^{}\s]*)\s*\}\}`)

// Facts are what a template can say about an agent.
type Facts struct {
	Project, Agent, Title, Task, Branch, Model, AI, Event string
	// How and Reason are how and why it was retired.
	How, Reason string
	PR          *PR
	// Before is what its before_create hooks returned, by hook name.
	Before map[string]Result
}

// PR is a retired agent's pull request.
type PR struct {
	URL    string
	Number int
	Title  string
	State  string
}

// Result is one call's outcome, as a later hook reads it.
type Result struct {
	OK    bool
	Error string
	// Text is the tool's text; JSON its structured content, or Text when
	// that parses as JSON; nil when neither.
	Text string
	JSON json.RawMessage
}

// CheckName refuses a hook name that a template couldn't name as before.<name>.
func CheckName(name string) error {
	return naming.Validate("hook", name, 40)
}

// Check parses a template and checks every placeholder in it names a
// variable, without rendering it. It returns the variables the template
// uses, as written: "title", "before.ticket.json.id".
func Check(template string) (used []string, err error) {
	v, err := parse(template)
	if err != nil {
		return nil, err
	}
	err = walkStrings(v, func(s string) error {
		for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
			path := strings.Split(m[1], ".")
			if m[1] == "" || !slices.Contains(roots, path[0]) {
				return fmt.Errorf("%s names no variable: use one of %s", m[0], strings.Join(names(), ", "))
			}
			if path[0] == "before" && len(path) < 3 {
				return fmt.Errorf("%s names no result: use {{before.<hook>.result}} or {{before.<hook>.json.<path>}}", m[0])
			}
			if !slices.Contains(used, m[1]) {
				used = append(used, m[1])
			}
		}
		return nil
	})
	return used, err
}

// AfterRetireOnly is whether a variable only has a value after an agent is
// retired.
func AfterRetireOnly(name string) bool {
	root, _, _ := strings.Cut(name, ".")
	return root == "before" || root == "pr" || root == "how" || root == "reason"
}

func names() []string {
	out := make([]string, 0, len(Variables))
	for _, v := range Variables {
		out = append(out, v.Name)
	}
	return out
}

// Render fills a template in with f, giving the tool's arguments: a JSON
// object.
func Render(template string, f Facts) (json.RawMessage, error) {
	if _, err := Check(template); err != nil {
		return nil, err
	}
	v, err := parse(template)
	if err != nil {
		return nil, err
	}
	vars := f.vars()
	out := render(v, vars)
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimSpace(b.Bytes())), nil
}

func parse(template string) (any, error) {
	if strings.TrimSpace(template) == "" {
		template = "{}"
	}
	dec := json.NewDecoder(strings.NewReader(template))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("the arguments aren't JSON: %w", err)
	}
	if dec.More() {
		return nil, errors.New("the arguments aren't JSON: there is more after the object")
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, errors.New("the arguments must be a JSON object, like {\"title\": \"{{title}}\"}")
	}
	return v, nil
}

func walkStrings(v any, fn func(string) error) error {
	switch t := v.(type) {
	case string:
		return fn(t)
	case map[string]any:
		for _, k := range sortedKeys(t) {
			if err := walkStrings(t[k], fn); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range t {
			if err := walkStrings(e, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func render(v any, vars map[string]any) any {
	switch t := v.(type) {
	case string:
		if m := placeholder.FindStringSubmatch(t); m != nil && m[0] == t {
			return lookup(vars, m[1])
		}
		return placeholder.ReplaceAllStringFunc(t, func(s string) string {
			return text(lookup(vars, placeholder.FindStringSubmatch(s)[1]))
		})
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = render(e, vars)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = render(e, vars)
		}
		return out
	}
	return v
}

// lookup walks a dotted path through vars: map keys, and array indexes.
// Anything it can't find is nil.
func lookup(vars map[string]any, path string) any {
	var cur any = vars
	for _, seg := range strings.Split(path, ".") {
		switch t := cur.(type) {
		case map[string]any:
			cur = t[seg]
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			cur = t[i]
		default:
			return nil
		}
	}
	return cur
}

// text is a value written into a longer string.
func text(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.Itoa(t)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func (f Facts) vars() map[string]any {
	pr := map[string]any{"url": "", "number": nil, "title": "", "state": ""}
	if f.PR != nil && (f.PR.Number != 0 || f.PR.URL != "") {
		pr = map[string]any{"url": f.PR.URL, "number": f.PR.Number, "title": f.PR.Title, "state": f.PR.State}
	}
	before := map[string]any{}
	for name, r := range f.Before {
		var parsed any
		if len(r.JSON) > 0 {
			dec := json.NewDecoder(bytes.NewReader(r.JSON))
			dec.UseNumber()
			if dec.Decode(&parsed) != nil {
				parsed = nil
			}
		}
		before[name] = map[string]any{"ok": r.OK, "error": r.Error, "result": r.Text, "json": parsed}
	}
	return map[string]any{
		"project": f.Project, "agent": f.Agent, "title": f.Title, "task": f.Task, "branch": f.Branch,
		"model": f.Model, "ai": f.AI, "event": f.Event, "how": f.How, "reason": f.Reason,
		"pr": pr, "before": before,
	}
}

// ResultJSON is what a tool's result offers a later hook as JSON: its
// structured content, else its text when that is JSON, else nothing.
func ResultJSON(structured json.RawMessage, text string) json.RawMessage {
	if len(bytes.TrimSpace(structured)) > 0 && json.Valid(structured) {
		return structured
	}
	t := strings.TrimSpace(text)
	if t != "" && (t[0] == '{' || t[0] == '[') && json.Valid([]byte(t)) {
		return json.RawMessage(t)
	}
	return nil
}
