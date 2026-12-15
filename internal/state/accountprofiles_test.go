package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Projects that chose the same accounts share a generated profile, named
// after its default accounts when that name is its own, Profile N otherwise;
// those that chose nothing get Default. Every project reads back exactly what
// it had.
func TestAccountProfilesMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "CREATE TABLE account_profiles") })
	for i, m := range migrations[:at] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", at)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO projects (name, display_name, root, created_at, claude_account, codex_account) VALUES ('a', 'A', '/a', 1, 'work', 'work')`,
		`INSERT INTO projects (name, display_name, root, created_at, claude_account, codex_account) VALUES ('b', 'B', '/b', 1, 'work', 'work')`,
		`INSERT INTO projects (name, display_name, root, created_at) VALUES ('c', 'C', '/c', 1)`,
		// Same defaults as d, but a list too: neither can be named after them.
		`INSERT INTO projects (name, display_name, root, created_at, claude_account) VALUES ('d', 'D', '/d', 1, 'personal')`,
		`INSERT INTO projects (name, display_name, root, created_at, claude_account, allowed_accounts) VALUES ('e', 'E', '/e', 1, 'personal', 'claude=personal|work')`,
		`INSERT INTO projects (name, display_name, root, created_at, opencode_accounts, allowed_accounts) VALUES ('f', 'F', '/f', 1, 'anthropic=team', 'opencode/anthropic=team')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// What each resolved to before.
	before := map[string]Project{}
	_ = db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	profiles, err := st.AccountProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range profiles {
		names = append(names, a.Name)
	}
	if want := []string{"Default", "Claude work · Codex work", "Profile 1", "Profile 2", "Profile 3"}; !reflect.DeepEqual(names, want) {
		t.Errorf("profiles = %q, want %q", names, want)
	}
	before["a"] = Project{ClaudeAccount: "work", CodexAccount: "work"}
	before["b"] = before["a"]
	before["c"] = Project{}
	before["d"] = Project{ClaudeAccount: "personal"}
	before["e"] = Project{ClaudeAccount: "personal", Allowed: AccountLists{"claude": {"personal", "work"}}}
	before["f"] = Project{OpenCodeAccounts: AccountMap{"anthropic": "team"}, Allowed: AccountLists{"opencode/anthropic": {"team"}}}
	wantProfile := map[string]string{"a": "Claude work · Codex work", "b": "Claude work · Codex work", "c": "Default", "d": "Profile 1", "e": "Profile 2", "f": "Profile 3"}
	for name, want := range before {
		p, err := st.Project(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if p.AccountProfileName != wantProfile[name] || len(p.AccountOverrides) > 0 {
			t.Errorf("%s uses %q (overrides %v), want %q", name, p.AccountProfileName, p.AccountOverrides, wantProfile[name])
		}
		if p.ClaudeAccount != want.ClaudeAccount || p.CodexAccount != want.CodexAccount || !reflect.DeepEqual(p.Allowed, want.Allowed) ||
			p.OpenCodeAccounts.String() != want.OpenCodeAccounts.String() {
			t.Errorf("%s reads %q %q %v %v, want %q %q %v %v", name, p.ClaudeAccount, p.CodexAccount, p.Allowed, p.OpenCodeAccounts,
				want.ClaudeAccount, want.CodexAccount, want.Allowed, want.OpenCodeAccounts)
		}
	}
}

func TestAccountProfiles(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	for _, name := range []string{"pawly", "web", "cli"} {
		if err := st.AddProject(ctx, Project{Name: name, Root: "/src/" + name, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(name string) Project {
		t.Helper()
		p, err := st.Project(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	work, err := st.AddAccountProfile(ctx, "Work", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAccountProfile(ctx, "work", 0); !errors.Is(err, ErrExists) {
		t.Errorf("a second Work: %v", err)
	}
	// A default its list leaves out is refused; both at once are fine.
	if err := st.SetAccountProfileAccounts(ctx, work.ID, AccountsChange{Defaults: map[string]string{"claude": "work"}, Allowed: map[string][]string{"claude": {"home"}}}); err == nil {
		t.Error("a default outside its list was taken")
	}
	if err := st.SetAccountProfileAccounts(ctx, work.ID, AccountsChange{
		Defaults: map[string]string{"claude": "work", "codex": "team"},
		Allowed:  map[string][]string{"claude": {"work", "home"}, "codex": {"team"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectsAccountProfile(ctx, work.ID, []string{"pawly", "web"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectsAccountProfile(ctx, work.ID, []string{"nope"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown project: %v", err)
	}
	p := get("pawly")
	if p.AccountProfileName != "Work" || p.ClaudeAccount != "work" || p.CodexAccount != "team" || !reflect.DeepEqual(p.ClaudeAccounts, []string{"work", "home"}) {
		t.Fatalf("pawly through Work = %+v", p)
	}
	if c := get("cli"); c.ClaudeAccount != "" || c.Allowed != nil || c.AccountProfileName != "Default" {
		t.Errorf("cli = %q %v %q", c.ClaudeAccount, c.Allowed, c.AccountProfileName)
	}
	all, _ := st.Projects(ctx)
	for _, q := range all {
		if q.Name == "web" && (q.ClaudeAccount != "work" || q.CodexAccount != "team") {
			t.Errorf("Projects() has web on %q %q", q.ClaudeAccount, q.CodexAccount)
		}
	}

	// A project's own Codex choice overrides the profile's for Codex only.
	if err := st.SetProjectToolAccounts(ctx, "pawly", ProjectAccountsChange{Defaults: map[string]string{"codex": "solo"}, Allowed: map[string][]string{"codex": {}}}); err != nil {
		t.Fatal(err)
	}
	p = get("pawly")
	if p.CodexAccount != "solo" || p.Allowed["codex"] != nil || p.ClaudeAccount != "work" || !slices.Equal(p.AccountOverrides, []string{"codex"}) {
		t.Fatalf("pawly with Codex its own = %q %v %q %v", p.CodexAccount, p.Allowed, p.ClaudeAccount, p.AccountOverrides)
	}
	// The profile changing moves its other tools, not the overridden one.
	if err := st.SetAccountProfileAccounts(ctx, work.ID, AccountsChange{Defaults: map[string]string{"claude": "home", "codex": ""}}); err != nil {
		t.Fatal(err)
	}
	if p = get("pawly"); p.ClaudeAccount != "home" || p.CodexAccount != "solo" {
		t.Errorf("after the profile changed: claude %q, codex %q", p.ClaudeAccount, p.CodexAccount)
	}
	// Starting to override keeps what it read; stopping follows the profile.
	if err := st.SetProjectAccountOverrides(ctx, "pawly", []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	if p = get("pawly"); p.ClaudeAccount != "home" || !reflect.DeepEqual(p.ClaudeAccounts, []string{"work", "home"}) || p.CodexAccount != "" || p.Allowed["codex"][0] != "team" {
		t.Errorf("overriding Claude Code instead: claude %q %v, codex %q %v", p.ClaudeAccount, p.ClaudeAccounts, p.CodexAccount, p.Allowed)
	}
	if err := st.SetProjectAccountOverrides(ctx, "pawly", []string{"nope"}); err == nil {
		t.Error("an unknown tool was overridden")
	}

	// Renaming an account carries it into profiles, and names their projects.
	done, err := st.RenameClaudeAccount(ctx, "work", "office", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(done.Projects, "web") {
		t.Errorf("rename named %v, want web among them", done.Projects)
	}
	if w := get("web"); !reflect.DeepEqual(w.ClaudeAccounts, []string{"office", "home"}) {
		t.Errorf("web after the rename: %v", w.ClaudeAccounts)
	}
	tdone, err := st.RenameToolAccount(ctx, "codex", "", "team", "crew", nil)
	if err != nil {
		t.Fatal(err)
	}
	if w := get("web"); !reflect.DeepEqual(w.Allowed["codex"], []string{"crew"}) || !slices.Contains(tdone.Projects, "web") {
		t.Errorf("web's Codex list after the rename: %v (%v)", w.Allowed["codex"], tdone.Projects)
	}

	// Duplicating copies; removing moves its projects to Default, which
	// can't be removed itself.
	copied, err := st.AddAccountProfile(ctx, "Work copy", work.ID)
	if err != nil {
		t.Fatal(err)
	}
	if copied.ClaudeAccount != "home" || !reflect.DeepEqual(copied.Allowed["claude"], []string{"office", "home"}) {
		t.Errorf("the copy = %+v", copied)
	}
	if err := st.RenameAccountProfile(ctx, copied.ID, "Work"); !errors.Is(err, ErrExists) {
		t.Errorf("renaming onto Work: %v", err)
	}
	moved, err := st.RemoveAccountProfile(ctx, work.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(moved, []string{"pawly", "web"}) {
		t.Errorf("moved %v", moved)
	}
	if w := get("web"); w.AccountProfileName != "Default" || w.ClaudeAccount != "" {
		t.Errorf("web after Work went: %q %q", w.AccountProfileName, w.ClaudeAccount)
	}
	def, err := st.DefaultAccountProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RemoveAccountProfile(ctx, def.ID); err == nil {
		t.Error("Default was removed")
	}

	// A project added naming accounts overrides those tools.
	if err := st.AddProject(ctx, Project{Name: "named", Root: "/src/named", CodexAccount: "solo", AccountProfile: copied.ID, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if n := get("named"); n.AccountProfileName != "Work copy" || n.CodexAccount != "solo" || n.ClaudeAccount != "home" || !slices.Equal(n.AccountOverrides, []string{"codex"}) {
		t.Errorf("named = %q %q %q %v", n.AccountProfileName, n.CodexAccount, n.ClaudeAccount, n.AccountOverrides)
	}
}
