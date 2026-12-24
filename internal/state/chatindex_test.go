package state_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/state"
)

// Reading a chat in order, or just its last item, walks
// chat_items_by_position: sorting it in a temp B-tree cost the whole chat
// every time.
func TestChatReadsDoNotSort(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := open(t, filepath.Join(t.TempDir(), "state.db"))
	for name, query := range map[string]string{"whole chat": state.ChatItemsSQL, "last item": state.LastChatItemSQL} {
		rows, err := st.DB().QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, "pawly", "lead")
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
