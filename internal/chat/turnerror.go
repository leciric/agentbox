package chat

import (
	"strings"
	"unicode/utf8"
)

// maxErrorGist is how much of an error the model is told: its gist, not a stack.
const maxErrorGist = 300

// turnErrorNote is what the model is told before the prompt that follows a
// turn that ended in an error (a tool or adapter crash, an API or ACP failure).
// Without it the model sees only that its turn stopped, and takes the user to
// have interrupted it. A turn the user stopped never gets one: the model
// already assumes that. The conversation keeps it in errorNote until the next
// prompt carries it.
func turnErrorNote(err error) string {
	gist := firstLine(errText(err))
	if utf8.RuneCountInString(gist) > maxErrorGist {
		gist = string([]rune(gist)[:maxErrorGist]) + "…"
	}
	note := "[AgentBox: your previous turn ended with an error; the user did not stop it."
	if gist != "" {
		note += " The error was: " + strings.TrimSpace(gist)
	}
	return note + " If you were in the middle of something, it may be unfinished.]"
}
