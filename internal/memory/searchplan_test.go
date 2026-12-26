package memory_test

import (
	"strings"
	"testing"
	"time"

	"agentbox/internal/memory"
)

// A search narrowed to a project or to what is recent asks the full-text
// index once and looks up what it found. Left to itself, SQLite walked the
// project's events since then and asked the full-text index about each.
func TestANarrowedSearchAsksTheIndexOnce(t *testing.T) {
	t.Parallel()
	_, db := openDB(t)
	for _, sc := range []struct {
		project string
		since   time.Time
	}{{project: "web"}, {since: time.Now()}, {project: "web", since: time.Now()}} {
		for _, q := range []struct{ table, alias, fts string }{
			{"memories m", "m", "memories_fts"}, {"events", "events", "events_fts"}, {"agent_reports", "agent_reports", "reports_fts"},
		} {
			where, args := memory.ScopeWhere(sc.project, sc.since, q.alias)
			rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT 1 FROM `+q.table+` JOIN `+q.fts+` ON `+q.fts+`.rowid = `+q.alias+`.rowid
				WHERE `+q.fts+` MATCH ?`+where, append([]any{"daemon"}, args...)...)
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
			if len(plan) == 0 || !strings.HasPrefix(plan[0], "SCAN "+q.fts) {
				t.Errorf("%s in %+v: plan is %q, want %s read first", q.table, sc, plan, q.fts)
			}
		}
	}
}
