package memory

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

// EventSupersedeLoss records that a memory meant to replace another left out
// concrete things the old one said (D72). Its payload is a SupersedeLoss.
const EventSupersedeLoss = "memory_supersede_loss"

// SupersedeLoss is what replacing a memory would have dropped: the concrete
// tokens the old text had and the new lacks. Held is true when that was
// enough to leave the old memory live instead of superseding it.
type SupersedeLoss struct {
	Old    string   `json:"old"`
	New    string   `json:"new"`
	Tokens []string `json:"tokens"`
	Held   bool     `json:"held"`
}

// softLossLimit is how many lost identifiers, pull requests or versions
// make a replacement suspect. A path, a URL or an error is enough alone:
// those are what somebody greps for, and a summary rarely drops one on purpose.
const softLossLimit = 3

var (
	urlPattern     = regexp.MustCompile(`https?://[^\s)>\]"'` + "`" + `]*[^\s)>\]"'.,;:` + "`" + `]`)
	versionPattern = regexp.MustCompile(`\bv?\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?\b`)
	// Error codes and strings: ENOENT, ERR_X, SQLITE_BUSY, "exit code 137",
	// "HTTP 502", and a quoted text after the word error or failed.
	errorPattern = regexp.MustCompile(`\b(?:E[A-Z]{3,}|[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)\b|(?i:\b(?:exit (?:code|status)|http|status)\s+[1-5]\d\d\b)|(?i:\b(?:error|failed|fails)\b[^"` + "`" + `\n]{0,20}["` + "`" + `][^"` + "`" + `\n]{3,80}["` + "`" + `])`)
)

type lossToken struct {
	text string
	hard bool // a path, URL or error: one lost is enough
}

// lossTokens lists the concrete tokens of a text: what ExtractAnchors finds
// (paths, symbols, pull requests) plus URLs, versions and errors.
func lossTokens(text string) []lossToken {
	var out []lossToken
	seen := map[string]bool{}
	add := func(t string, hard bool) {
		t = strings.TrimSpace(t)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, lossToken{t, hard})
		}
	}
	for _, a := range ExtractAnchors(text) {
		switch a.Kind {
		case AnchorPath:
			add(a.Value, true)
		case AnchorSymbol:
			add(a.Value, false)
		case AnchorPR:
			add(a.String(), false)
		}
	}
	for _, u := range urlPattern.FindAllString(text, -1) {
		add(u, true)
	}
	for _, e := range errorPattern.FindAllString(text, -1) {
		add(e, true)
	}
	for _, v := range versionPattern.FindAllString(text, -1) {
		add(v, false)
	}
	return out
}

// ReplacementLoss compares the old text with the new and reports the tokens
// only the old had, and whether that is past the threshold. A token the new
// text still contains verbatim (a path inside a longer one, "v1.2.3" as
// "1.2.3") isn't lost.
func ReplacementLoss(oldText, newText string) (lost []string, held bool) {
	have := map[string]bool{}
	for _, t := range lossTokens(newText) {
		have[t.text] = true
	}
	soft := 0
	for _, t := range lossTokens(oldText) {
		if have[t.text] || strings.Contains(newText, t.text) {
			continue
		}
		lost = append(lost, t.text)
		if t.hard {
			held = true
		} else {
			soft++
		}
	}
	return lost, held || soft >= softLossLimit
}

// lossOf is what m, about to replace old, leaves out of it; nil when nothing
// concrete is dropped. When Held, the caller writes m without superseding.
func lossOf(old, m Memory) *SupersedeLoss {
	lost, held := ReplacementLoss(old.Title+"\n"+old.Content, m.Title+"\n"+m.Content)
	if len(lost) == 0 {
		return nil
	}
	return &SupersedeLoss{Old: old.ID, New: m.ID, Tokens: lost, Held: held}
}

// recordLoss puts the loss in an event. Best effort: the report on the
// memory itself is what callers act on.
func (s *Store) recordLoss(ctx context.Context, m Memory, l *SupersedeLoss) {
	if payload, err := json.Marshal(l); err == nil {
		_, _ = s.AppendEvent(ctx, Event{Project: m.Project, Type: EventSupersedeLoss, Payload: payload})
	}
}
