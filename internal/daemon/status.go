package daemon

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// statusFacts is what the daemon knows of an agent's work beyond its chat,
// for the side responder's snapshot (chat/status.go): the diff stat of its
// worktree against where it started, read with git on this side the way the
// lead's agent_diff reads it, and its pull request as the pull request watch
// last read it. A project's lead gets its agents instead (leadstatus.go).
// Nothing here runs in the agent's machine or calls GitHub.
func (s *Server) statusFacts(ctx context.Context, a state.Agent) string {
	if a.IsHome() {
		return "" // the Home chat, of no project
	}
	if a.IsLead() {
		return s.leadStatusFacts(ctx, a.Project)
	}
	var b strings.Builder
	if a.Worktree != "" && a.BaseCommit != "" {
		if stat, err := gitrepo.DiffWorktree(a.Worktree, a.BaseCommit, true); err == nil {
			stat = strings.TrimSpace(stat)
			if stat == "" {
				stat = "no changes yet"
			}
			fmt.Fprintf(&b, "Diff of its branch against where it started (read now):\n%s\n", lastLines(stat, 25))
		}
	}
	if watches, err := s.store.PRWatches(ctx, a.Project); err == nil {
		for _, w := range watches {
			if w.Agent != a.Name || (w.AgentID != "" && a.ID != "" && w.AgentID != a.ID) {
				continue
			}
			fmt.Fprintf(&b, "Pull request #%d: %s", w.Number, prStanding(w.Checks, w.Review, w.Conflict))
			if !w.UpdatedAt.IsZero() {
				fmt.Fprintf(&b, " (as of %s)", w.UpdatedAt.UTC().Format("2006-01-02 15:04 UTC"))
			}
			b.WriteString("\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return b.String()
}

// prStanding is how an open pull request stands, in words.
func prStanding(checks, review string, conflict bool) string {
	if checks == "" {
		checks = "none reported"
	}
	out := "checks " + checks
	if review != "" {
		out += ", review " + strings.ReplaceAll(review, "_", " ")
	}
	if conflict {
		out += ", conflicts with its base"
	}
	return out
}

// lastLines keeps the last n lines of s: a diff stat's summary is its last.
func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return fmt.Sprintf("(%d more files)\n", len(lines)-n) + strings.Join(lines[len(lines)-n:], "\n")
}

// sendStatusToAgent sends a status question the side responder answered on
// to the agent, as a message the user typed: steered into its running turn,
// or a turn of its own, waking its machine first if it has stopped.
func (s *Server) sendStatusToAgent(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		id := r.PathValue("item")
		text, err := s.chat.StatusQuestion(a, id)
		if err != nil {
			return err
		}
		t, err := s.tellAgentMessage(r.Context(), a, api.ChatMessageRequest{Text: text, Intent: api.ChatIntentTell})
		if err != nil {
			s.chat.StatusSent(a, id, "")
			return err
		}
		s.chat.StatusSent(a, id, t.item.ID)
		return writeJSON(w, http.StatusAccepted, t.item)
	}
}
