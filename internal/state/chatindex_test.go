package state_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/state"
)

// Reading a chat in order, or just its last item or line, walks
// chat_items_by_position: sorting it in a temp B-tree cost the whole chat
// every time. A lead session's newest shown item has a partial index of its
// own (TestAQuietScheduledRunIsNoActivity).
func TestChatReadsDoNotSort(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	for name, read := range map[string]struct {
		query string
		more  []any // parameters after the project and the agent
	}{
		"whole chat": {query: state.ChatItemsSQL}, "last item": {query: state.LastChatItemSQL},
		"last line": {query: state.LastChatLineSQL}, "last answer": {query: state.LastChatAnswerSQL},
		"items to pack": {query: state.ToPackSQL, more: []any{400}},
	} {
		rows, err := st.DB().QueryContext(ctx, "EXPLAIN QUERY PLAN "+read.query, append([]any{"pawly", "lead"}, read.more...)...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
		got := strings.Join(plan, "; ")
		if !strings.Contains(got, "chat_items_by_position") || strings.Contains(got, "TEMP B-TREE") {
			t.Errorf("%s: plan is %q, want chat_items_by_position and no temp B-tree", name, got)
		}
	}
}
