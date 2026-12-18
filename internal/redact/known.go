package redact

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Known secrets: the exact values AgentBox handed to agents.
//
// Secrets finds a secret by its shape or the name written beside it, which
// misses most of what a user gives an agent: a database password, a
// webhook's signing key, an API key of a service nobody wrote a pattern for.
// AgentBox knows those values, though — it stored them — so the daemon tells
// this package (Learn), and Mask replaces each wherever it appears, with the
// name it was given under: ‹secret:STRIPE_KEY›.
//
// A value is looked for as it is and in the encodings a transcript shows it
// in without anybody meaning to: base64 (a Basic auth header, a decoded
// config, a Kubernetes Secret), base64 of a longer text that holds it, URL
// encoding (a query string) and JSON escaping (a tool's arguments). Hex, a
// hash, a value cut in two by the model, or one changed in any other way is
// not found.
//
// The set only grows while the daemon runs: a removed secret may still be in
// an agent's shell history or files, so it stays masked until the daemon
// restarts and learns again from what is stored.
//
// Values are never logged, and nothing here returns one: what leaves this
// package is text with the values replaced.

// Known is a secret as the masker learns it: the name its placeholder shows,
// and the value it replaces.
type Known struct {
	Name, Value string
}

// MinKnown is the shortest value masked. Shorter values ("1", "true", a
// three-letter region) would replace that text everywhere, unreadably, and
// are no secret worth hiding.
const MinKnown = 6

// minEncoded is the shortest encoded form looked for: an encoding's fragment
// shorter than this would match ordinary base64 by chance.
const minEncoded = 8

// KnownPlaceholder is what the secret named name becomes.
func KnownPlaceholder(name string) string { return "‹secret:" + name + "›" }

// knownPrefix starts every placeholder, so other patterns leave it be.
const knownPrefix = "‹secret:"

type masker struct {
	values   map[string]string // value → name, for Learn to merge into
	replacer *strings.Replacer
	byFirst  map[byte][]string // every form looked for, by its first byte
	longest  int
}

var (
	known   atomic.Pointer[masker]
	learnMu sync.Mutex
)

// Learn adds values to what Mask replaces. A value already known keeps the
// name it was learnt under; values under MinKnown are ignored.
func Learn(values []Known) {
	learnMu.Lock()
	defer learnMu.Unlock()
	merged := map[string]string{}
	if m := known.Load(); m != nil {
		for v, n := range m.values {
			merged[v] = n
		}
	}
	// Sorted by name, so a value given under two names always shows the
	// same one.
	values = slices.Clone(values)
	slices.SortFunc(values, func(a, b Known) int { return strings.Compare(a.Name, b.Name) })
	changed := false
	for _, k := range values {
		if len(k.Value) < MinKnown || k.Name == "" {
			continue
		}
		if _, ok := merged[k.Value]; !ok {
			merged[k.Value] = k.Name
			changed = true
		}
	}
	if changed {
		known.Store(build(merged))
	}
}

// ForgetAll empties the set: for tests, which share the process.
func ForgetAll() {
	learnMu.Lock()
	defer learnMu.Unlock()
	known.Store(nil)
}

// KnownCount is how many values are masked. It says nothing about them.
func KnownCount() int {
	if m := known.Load(); m != nil {
		return len(m.values)
	}
	return 0
}

func build(values map[string]string) *masker {
	forms := map[string]string{} // form → placeholder
	// Longer values first, so a value's forms win over a shorter value's
	// that happen to be the same text.
	ordered := make([]string, 0, len(values))
	for v := range values {
		ordered = append(ordered, v)
	}
	slices.SortFunc(ordered, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	for _, v := range ordered {
		ph := KnownPlaceholder(values[v])
		for i, f := range encodings(v) {
			if _, ok := forms[f]; ok || (i > 0 && len(f) < minEncoded) {
				continue
			}
			forms[f] = ph
		}
	}
	m := &masker{values: values, byFirst: map[byte][]string{}}
	keys := make([]string, 0, len(forms))
	for f := range forms {
		keys = append(keys, f)
	}
	// strings.Replacer tries its pairs in order at each position, so the
	// longest form there wins: a value and a longer one that starts with it.
	slices.SortFunc(keys, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	pairs := make([]string, 0, 2*len(keys))
	for _, f := range keys {
		pairs = append(pairs, f, forms[f])
		m.byFirst[f[0]] = append(m.byFirst[f[0]], f)
		m.longest = max(m.longest, len(f))
	}
	m.replacer = strings.NewReplacer(pairs...)
	return m
}

// encodings is v and the forms it takes in a transcript, v first.
func encodings(v string) []string {
	out := []string{v}
	add := func(f string) {
		if f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	// JSON, with and without Go's HTML escaping of <, > and &.
	if b, err := json.Marshal(v); err == nil {
		add(string(b[1 : len(b)-1]))
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) == nil {
		b := bytes.TrimSpace(buf.Bytes())
		add(string(b[1 : len(b)-1]))
	}
	add(url.QueryEscape(v))
	add(url.PathEscape(v))
	// base64 of v alone, and of v inside a longer text: it encodes three
	// ways, by where it falls in a group of three bytes. Of each, only the
	// characters v alone decides are kept; padding is left out, so the
	// unpadded and padded forms both match.
	for lead := range 3 {
		raw := strings.Repeat("\x00", lead) + v
		n := len(raw)
		start := (lead*8 + 5) / 6 // the first character with none of the lead's bits
		ends := []int{n * 8 / 6}  // the characters v's bits alone fill
		if lead == 0 {
			ends = append(ends, (n*8+5)/6) // and v alone, its last character padded with zeros
		}
		for _, e := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
			s := e.EncodeToString([]byte(raw))
			for _, end := range ends {
				if start < end && end <= len(s) {
					add(s[start:end])
				}
			}
		}
	}
	return out
}

// Mask is s with every known value, in any of its forms, replaced by its
// placeholder. With nothing learnt it is s.
func Mask(s string) string {
	m := known.Load()
	if m == nil || s == "" {
		return s
	}
	return m.replacer.Replace(s)
}

// MaskJSON is a JSON document with the known values in its strings masked,
// and whether it changed. Masking the text itself is enough almost always —
// JSON escaping is one of the forms looked for — and when it would break the
// document (a value that spells JSON's own punctuation), each string is
// masked on its own instead.
func MaskJSON(doc []byte) ([]byte, bool) {
	if known.Load() == nil || len(doc) == 0 {
		return doc, false
	}
	masked := Mask(string(doc))
	if masked == string(doc) {
		return doc, false
	}
	if json.Valid([]byte(masked)) {
		return []byte(masked), true
	}
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		// Not JSON to begin with: masked as text, it holds no value.
		return []byte(masked), true
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(maskValue(v)); err != nil {
		return []byte(masked), true
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), true
}

func maskValue(v any) any {
	switch v := v.(type) {
	case string:
		return Mask(v)
	case []any:
		for i := range v {
			v[i] = maskValue(v[i])
		}
		return v
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			out[Mask(k)] = maskValue(e)
		}
		return out
	}
	return v
}

// Stream masks text that arrives in pieces, such as a model's streamed reply,
// where a value can be cut between two of them. Push returns what is safe to
// show of everything pushed so far, masked, and holds back the end that
// could still turn into a value with the next piece; Flush returns that end
// once nothing more is coming. Everything Push and Flush return, joined, is
// Mask of everything pushed. The zero Stream is ready to use.
type Stream struct {
	held string
}

// Push adds a piece and returns the newly safe text.
func (st *Stream) Push(piece string) string {
	m := known.Load()
	buf := st.held + piece
	if m == nil {
		st.held = ""
		return buf
	}
	cut := m.safeCut(buf)
	st.held = buf[cut:]
	return m.replacer.Replace(buf[:cut])
}

// Flush returns what Push held back, masked, and empties the stream.
func (st *Stream) Flush() string {
	out := Mask(st.held)
	st.held = ""
	return out
}

// Held is whether the stream holds text Flush would return.
func (st *Stream) Held() bool { return st.held != "" }

// safeCut is where s can be cut so that no form is cut in two: before the
// longest end of s that starts a form, and before any whole form the cut
// would split.
func (m *masker) safeCut(s string) int {
	cut := len(s)
	for i := max(0, len(s)-m.longest+1); i < len(s); i++ {
		if m.startsForm(s[i:]) {
			cut = i
			break
		}
	}
	for moved := true; moved; {
		moved = false
		for _, forms := range m.byFirst {
			for _, f := range forms {
				lo := max(0, cut-len(f)+1)
				hi := min(len(s), cut+len(f)-1)
				if hi-lo < len(f) {
					continue
				}
				if j := strings.Index(s[lo:hi], f); j >= 0 && lo+j < cut {
					cut, moved = lo+j, true
				}
			}
		}
	}
	return cut
}

// startsForm is whether rest is a form's beginning but not all of it.
func (m *masker) startsForm(rest string) bool {
	for _, f := range m.byFirst[rest[0]] {
		if len(rest) < len(f) && strings.HasPrefix(f, rest) {
			return true
		}
	}
	return false
}
