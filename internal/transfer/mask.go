package transfer

import (
	"slices"

	"agentbox/internal/redact"
)

// maskedTables hold what agents and their chats wrote: a transcript, a
// handoff, a finish summary, a report, a memory. The secrets AgentBox gave
// agents are masked in their text columns as they are exported and as they
// are imported (redact.MaskJSON), so an archive or a sync carries
// ‹secret:NAME›, not the value — even one made before AgentBox masked its
// transcripts, or by an older AgentBox. Keys are left alone, and so is every
// other table: a connector's settings or a project's configuration are
// values to keep, not text to read.
var maskedTables = map[string]bool{
	"chats": true, "chat_items": true, "agent_events": true, "events": true,
	"agent_reports": true, "memories": true, "artifacts": true, "working_memory": true,
	"questions": true, "notifications": true, "archived_agents": true,
	"project_messages": true, "project_threads": true, "agent_goals": true,
	"agent_tasks": true, "review_notes": true, "todos": true,
}

// maskText is a text column's value with the known secrets masked; a JSON
// document stays one.
func maskText(table, column string, key []string, v any) any {
	s, ok := v.(string)
	if !ok || !maskedTables[table] || slices.Contains(key, column) {
		return v
	}
	if masked, changed := redact.MaskJSON([]byte(s)); changed {
		return string(masked)
	}
	return s
}
