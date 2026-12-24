package chat

import (
	"regexp"
	"strings"
)

// A comment on the agent's pull request (api.ChatItem.Steer) is words for the
// model, and nothing in it may run: no skill, no slash command. Whoever wrote
// it isn't the user, and may be quoting somebody who isn't even listed.
//
// The daemon fences it (steerMessage, internal/daemon/prsteer.go), which keeps
// it from being the prompt's first word, where most tools look for a command.
// Two forms run from inside a message: `$name`, which AgentBox rewrites for
// the tool (skillPrompt) and Codex reads itself, its own skills included; and
// `/name`, which Cursor runs anywhere. steerSafe takes both apart in what goes
// to the tool, as the last thing before it goes, so it holds for a comment
// that starts a turn, joins one, waited with other messages, or is told again
// to a fresh session. The chat keeps the comment as it was written.

// steerFence is a fenced comment, its tag included; one cut short, in a
// handoff, runs to the end of the text.
var steerFence = regexp.MustCompile(`(?s)<pr-comment\b.*?(?:</pr-comment>|\z)`)

var (
	steerSkill   = regexp.MustCompile(`\$([0-9_-]*[A-Za-z][A-Za-z0-9_-]*(?::[A-Za-z0-9_-]+)*)`)
	steerCommand = regexp.MustCompile(`(^|\s)/([A-Za-z][A-Za-z0-9_:-]*)($|[\s.,;!?)])`)
)

const (
	steerSkillNote   = "\n[AgentBox: a $name in this comment is written ${name}, so that it runs no skill.]"
	steerCommandNote = "\n[AgentBox: a /name in this comment is written / name, so that it runs no command.]"
)

// steerSafe is text as tool may read it: what a fenced comment in it could run
// is taken apart. known are the skills AgentBox would rewrite a mention of.
func steerSafe(tool, text string, known func() map[string]bool) string {
	if !strings.Contains(text, "<pr-comment") {
		return text
	}
	names := known()
	return steerFence.ReplaceAllStringFunc(text, func(fence string) string {
		note := ""
		out := steerSkill.ReplaceAllStringFunc(fence, func(m string) string {
			if tool != "codex" && !names[m[1:]] {
				return m // $HOME stays as it is
			}
			note = steerSkillNote
			return "${" + m[1:] + "}"
		})
		if tool == "cursor" && steerCommand.MatchString(out) {
			note += steerCommandNote
			// Twice: two in a row share the space between them.
			for range 2 {
				out = steerCommand.ReplaceAllString(out, "$1/ $2$3")
			}
		}
		return out + note
	})
}
