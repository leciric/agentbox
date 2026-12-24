package state

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Activity is the newest item of any kind across a project's chats, and the
// user's last message ignores what AgentBox woke a chat with or hid. Times
// are compared as times: a later item written with an earlier-sorting
// string (another offset, a trimmed fraction) still wins.
func TestProjectsActivity(t *testing.T) {
	t.Parallel()
	s := openSearchStore(t)
	ctx := context.Background()
	for _, name := range []string{"pawly", "quiet", "empty"} {
		if err := s.AddProject(ctx, Project{Name: name, Root: "/src/" + name}); err != nil {
			t.Fatal(err)
		}
	}
	save := func(project, agent string, items ...map[string]any) {
		t.Helper()
		if err := s.SaveChatItems(ctx, project, agent, chatRows(t, items...)); err != nil {
			t.Fatal(err)
		}
	}
	save("pawly", "lead",
		map[string]any{"id": "u1", "kind": "user", "text": "hi", "createdAt": "2026-10-15T10:00:00Z"},
		map[string]any{"id": "w1", "kind": "user", "text": "wake", "woken": true, "createdAt": "2026-10-15T11:00:00Z"},
		map[string]any{"id": "h1", "kind": "user", "text": "hidden", "hidden": true, "createdAt": "2026-10-15T11:30:00Z"})
	save("pawly", "fix-login",
		// 12:00:00.5Z sorts before 12:00:00Z as a string, but is later.
		map[string]any{"id": "a1", "kind": "assistant", "text": "done", "createdAt": "2026-10-15T12:00:00.5Z"},
		map[string]any{"id": "a0", "kind": "tool", "createdAt": "2026-10-15T12:00:00Z"},
		// 10:30 in -03:00 is 13:30Z: the user's latest.
		map[string]any{"id": "u2", "kind": "user", "text": "more", "createdAt": "2026-10-15T10:30:00-03:00"})
	save("quiet", "lead", map[string]any{"id": "w", "kind": "user", "woken": true, "createdAt": "2026-10-14T09:00:00Z"})

	got, err := s.ProjectsActivity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []ProjectActivity{
		{Project: "pawly", LastActivity: "2026-10-15T10:30:00-03:00", LastMessage: "2026-10-15T10:30:00-03:00"},
		{Project: "quiet", LastActivity: "2026-10-14T09:00:00Z"},
	}
	if len(got) != len(want) {
		t.Fatalf("ProjectsActivity() = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ProjectsActivity()[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	// Without u2, the activity is the assistant's half second.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM chat_items WHERE id = 'u2'`); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ProjectsActivity(ctx)
	if got[0].LastActivity != "2026-10-15T12:00:00.5Z" || got[0].LastMessage != "2026-10-15T10:00:00Z" {
		t.Errorf("after deleting u2: %+v", got[0])
	}
}

// A scheduled run that had nothing to report (api.ChatItem.Held) is no
// activity: not the project's, nor its session's, which would otherwise never
// settle and would be the one that notices nobody owns go to.
func TestAQuietRunIsNoActivity(t *testing.T) {
	t.Parallel()
	s := openSearchStore(t)
	ctx := context.Background()
	if err := s.AddProject(ctx, Project{Name: "web", Root: "/src/web"}); err != nil {
		t.Fatal(err)
	}
	day := func(n int) time.Time { return time.Date(2026, 10, n, 9, 0, 0, 0, time.UTC) }
	old, err := s.AddLeadSession(ctx, "web", "Checks", day(1))
	if err != nil {
		t.Fatal(err)
	}
	recent, err := s.AddLeadSession(ctx, "web", "Prod", day(2))
	if err != nil {
		t.Fatal(err)
	}
	said := func(id string, at time.Time, held bool) map[string]any {
		return map[string]any{"id": id, "kind": "assistant", "text": id, "createdAt": at, "updatedAt": at, "held": held, "hidden": held}
	}
	if err := s.SaveChatItems(ctx, "web", LeadSessionName(recent.ID), chatRows(t, said("b", day(4), false))); err != nil {
		t.Fatal(err)
	}
	rows := []map[string]any{said("a", day(3), false)}
	if err := s.SaveChatItems(ctx, "web", LeadSessionName(old.ID), chatRows(t, rows...)); err != nil {
		t.Fatal(err)
	}
	before, err := s.ChatFingerprint(ctx, "web", LeadSessionName(old.ID))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		rows = append(rows, said(fmt.Sprint("held", i), day(5+i), true))
	}
	if err := s.SaveChatItems(ctx, "web", LeadSessionName(old.ID), chatRows(t, rows...)); err != nil {
		t.Fatal(err)
	}
	check := func(what string, oldAt time.Time, project time.Time, last string) {
		t.Helper()
		activity, err := s.LeadSessionActivity(ctx, "web")
		if err != nil || !activity[old.ID].Equal(oldAt) || !activity[recent.ID].Equal(day(4)) {
			t.Errorf("%s: the sessions' activity = %v, %v", what, activity, err)
		}
		if got, err := s.ProjectsActivity(ctx); err != nil || len(got) != 1 || got[0].LastActivity != project.Format(time.RFC3339) {
			t.Errorf("%s: the project's activity = %+v, %v, want %s", what, got, err, project)
		}
		if ls, err := s.LastActiveLeadSession(ctx, "web"); err != nil || ls.ID != last {
			t.Errorf("%s: last active = %+v, %v, want %s", what, ls, err, last)
		}
	}
	check("after quiet runs", day(3), day(4), recent.ID)
	if after, err := s.ChatFingerprint(ctx, "web", LeadSessionName(old.ID)); err != nil || after != before {
		t.Errorf("the chat's fingerprint went from %s to %s, %v", before, after, err)
	}
	// One that shows after all is.
	rows[len(rows)-1] = said("held4", day(9), false)
	if err := s.SaveChatItems(ctx, "web", LeadSessionName(old.ID), chatRows(t, rows...)); err != nil {
		t.Fatal(err)
	}
	check("once one shows", day(9), day(9), old.ID)

	var id, parent, unused int
	var plan string
	if err := s.db.QueryRowContext(ctx, `EXPLAIN QUERY PLAN `+lastShownItemQuery, "web", "lead").Scan(&id, &parent, &unused, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "SEARCH chat_items USING INDEX chat_items_shown (project=? AND agent=?") {
		t.Errorf("a chat's newest item isn't one lookup: %s", plan)
	}
}

// Both maxima are index lookups, not scans of chat_items: it is polled.
func TestProjectsActivityUsesItsIndexes(t *testing.T) {
	t.Parallel()
	s := openSearchStore(t)
	rows, err := s.db.QueryContext(context.Background(), `EXPLAIN QUERY PLAN `+projectsActivityQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	all := strings.Join(plan, "\n")
	for _, index := range []string{"chat_items_shown_created", "chat_items_user_created"} {
		if !strings.Contains(all, "SEARCH chat_items USING INDEX "+index+" (project=?") {
			t.Errorf("the plan doesn't search %s by project:\n%s", index, all)
		}
	}
	if strings.Contains(all, "SCAN chat_items") || strings.Contains(all, "TEMP B-TREE") {
		t.Errorf("the plan scans or sorts chat_items:\n%s", all)
	}
}

func TestProjectIcons(t *testing.T) {
	t.Parallel()
	s := openSearchStore(t)
	ctx := context.Background()
	if err := s.AddProject(ctx, Project{Name: "pawly", Root: "/src/pawly"}); err != nil {
		t.Fatal(err)
	}
	if v, err := s.ProjectIconVersion(ctx, "pawly"); v != 0 || err != nil {
		t.Fatalf("ProjectIconVersion with no row = %d, %v", v, err)
	}
	t0 := time.UnixMilli(1_000_000)
	if err := s.SaveDetectedProjectIcon(ctx, "pawly", []byte("png"), "image/png", "favicon.ico", []string{"favicon.ico", "logo.svg"}, t0); err != nil {
		t.Fatal(err)
	}
	v1, _ := s.ProjectIconVersion(ctx, "pawly")
	if v1 != t0.UnixMilli() {
		t.Errorf("version after the first detection = %d, want %d", v1, t0.UnixMilli())
	}
	// The same icon found again doesn't change the version.
	if err := s.SaveDetectedProjectIcon(ctx, "pawly", []byte("png"), "image/png", "favicon.ico", []string{"favicon.ico"}, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.ProjectIconVersion(ctx, "pawly"); v != v1 {
		t.Errorf("version after the same detection = %d, want %d", v, v1)
	}
	ic, ok, _ := s.ProjectIcon(ctx, "pawly")
	if !ok || !ic.DetectedAt.Equal(t0.Add(time.Hour)) || string(ic.Detected) != "png" || strings.Join(ic.Candidates, " ") != "favicon.ico" {
		t.Errorf("ProjectIcon = %+v, %v", ic, ok)
	}
	// A choice made in the same millisecond still moves the version.
	if err := s.ChooseProjectIcon(ctx, "pawly", "emoji", "🐶", nil, "", t0); err != nil {
		t.Fatal(err)
	}
	v2, _ := s.ProjectIconVersion(ctx, "pawly")
	if v2 <= v1 {
		t.Errorf("version after choosing = %d, want more than %d", v2, v1)
	}
	ic, _, _ = s.ProjectIcon(ctx, "pawly")
	if ic.Chosen != "emoji" || ic.Emoji != "🐶" || string(ic.Detected) != "png" {
		t.Errorf("after choosing: %+v", ic)
	}
	if err := s.RemoveProject(ctx, "pawly"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.ProjectIcon(ctx, "pawly"); ok {
		t.Error("the icon outlived its project")
	}
}
