package meter

import (
	"strings"
	"unicode/utf8"

	"agentbox/internal/redact"
)

// maxCommand is how much of a command a row keeps.
const maxCommand = 200

// shortCommand is what a row keeps of what a call ran: its first line, the
// secrets AgentBox gave out and anything shaped like one masked, cut short.
// Never its output.
func shortCommand(command string) string {
	// Masked whole, before it is cut: a secret may run past either cut.
	masked := redact.Secrets(redact.Mask(strings.TrimSpace(command)))
	line, _, more := strings.Cut(masked, "\n")
	if len(line) > maxCommand {
		n := maxCommand
		for n > 0 && !utf8.RuneStart(line[n]) {
			n--
		}
		line, more = line[:n], true
	}
	if more {
		line += "…"
	}
	return line
}
