package state

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Claude Code's allow-list moves into allowed_accounts, and a project's
// chat's composer choice for the tool it runs becomes the project's default:
// what new agents already got. Choices for other tools stay the chat's own.
func TestAllowedAccountsMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "ADD COLUMN allowed_accounts ") })
	for i, m := range migrations[:at] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", at)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO projects (name, root, created_at, claude_account, claude_accounts, codex_account) VALUES ('a', '/a', 1, 'work', 'work,home', 'team')`,
		`INSERT INTO projects (name, root, created_at, claude_account, codex_account) VALUES ('b', '/b', 1, '', 'team')`,
		`INSERT INTO projects (name, root, created_at) VALUES ('c', '/c', 1)`,
		// a's chat runs Claude Code on home, and chose a Codex account too.
		`INSERT INTO chats (project, agent, tool, account, tool_accounts) VALUES ('a', 'lead', 'claude', 'home', 'codex=solo')`,
		// b's runs Codex on solo, and is about to move to it: Cursor chosen too.
		`INSERT INTO chats (project, agent, tool, next_tool, tool_accounts) VALUES ('b', 'lead', 'claude', 'codex', 'codex=solo,cursor=mine')`,
		// A second session of b's keeps its own choice.
		`INSERT INTO chats (project, agent, tool, tool_accounts) VALUES ('b', 'lead-2', 'codex', 'codex=other')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	a, err := st.Project(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.Allowed, AccountLists{"claude": {"work", "home"}}) || !reflect.DeepEqual(a.ClaudeAccounts, []string{"work", "home"}) {
		t.Errorf("a's lists = %v (claude %v), want claude: work, home", a.Allowed, a.ClaudeAccounts)
	}
	if a.ClaudeAccount != "home" || a.CodexAccount != "team" {
		t.Errorf("a's defaults = claude %q, codex %q; want home (its chat's) and team", a.ClaudeAccount, a.CodexAccount)
	}
	b, _ := st.Project(ctx, "b")
	if b.Allowed != nil || b.CodexAccount != "solo" || b.CursorAccount != "" {
		t.Errorf("b = lists %v, codex %q, cursor %q; want none, solo, none", b.Allowed, b.CodexAccount, b.CursorAccount)
	}
	c, _ := st.Project(ctx, "c")
	if c.Allowed != nil || c.ClaudeAccount != "" {
		t.Errorf("c = %v, %q; want nothing", c.Allowed, c.ClaudeAccount)
	}
	for _, want := range []struct{ project, agent, account, tools string }{
		{"a", "lead", "", "codex=solo"},
		{"b", "lead", "", "cursor=mine"},
		{"b", "lead-2", "", "codex=other"},
	} {
		chat, err := st.Chat(ctx, want.project, want.agent)
		if err != nil {
			t.Fatal(err)
		}
		if chat.Account != want.account || chat.ToolAccounts.String() != want.tools {
			t.Errorf("%s/%s chat = %q, %q; want %q, %q", want.project, want.agent, chat.Account, chat.ToolAccounts.String(), want.account, want.tools)
		}
	}
}

func TestSetProjectToolAccounts(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.AddProject(ctx, Project{Name: "pawly", Root: "/src/pawly", CodexAccount: "work", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	get := func() Project {
		t.Helper()
		p, err := st.Project(ctx, "pawly")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// A list that leaves out the default is refused.
	err = st.SetProjectToolAccounts(ctx, "pawly", ProjectAccountsChange{Allowed: map[string][]string{"codex": {"home"}}})
	if err == nil || !strings.Contains(err.Error(), `"work"`) {
		t.Fatalf("a list without the default: %v", err)
	}
	// Changing both at once is fine.
	err = st.SetProjectToolAccounts(ctx, "pawly", ProjectAccountsChange{Defaults: map[string]string{"codex": "home"}, Allowed: map[string][]string{"codex": {"home", " home"}, "opencode/anthropic": {"team"}}})
	if err != nil {
		t.Fatal(err)
	}
	if p := get(); p.CodexAccount != "home" || !reflect.DeepEqual(p.Allowed, AccountLists{"codex": {"home"}, "opencode/anthropic": {"team"}}) {
		t.Fatalf("stored %q, %v", p.CodexAccount, p.Allowed)
	}
	// An OpenCode default its provider's list leaves out is refused.
	if err := st.SetProjectToolAccounts(ctx, "pawly", ProjectAccountsChange{OpenCode: AccountMap{"anthropic": "solo"}}); err == nil {
		t.Fatal("an OpenCode default outside its list was stored")
	}
	if err := st.SetProjectToolAccount(ctx, "pawly", "codex", "work"); err == nil {
		t.Fatal("SetProjectToolAccount stored a default outside the list")
	}
	for _, key := range []string{"claude", "opencode", "nope", "codex/x"} {
		if err := st.SetProjectToolAccounts(ctx, "pawly", ProjectAccountsChange{Allowed: map[string][]string{key: {"a"}}}); err == nil {
			t.Errorf("key %q was taken", key)
		}
	}
	// An empty list allows everything again; Claude Code's sits beside it.
	if err := st.SetProjectToolAccounts(ctx, "pawly", ProjectAccountsChange{Allowed: map[string][]string{"codex": nil}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectClaudeAccounts(ctx, "pawly", "", []string{"me"}); err != nil {
		t.Fatal(err)
	}
	if p := get(); !reflect.DeepEqual(p.Allowed, AccountLists{"claude": {"me"}, "opencode/anthropic": {"team"}}) {
		t.Fatalf("lists = %v", p.Allowed)
	}
	// Renaming carries a list's entry over.
	if _, err := st.RenameToolAccount(ctx, "opencode", "anthropic", "team", "crew", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RenameClaudeAccount(ctx, "me", "myself", nil); err != nil {
		t.Fatal(err)
	}
	if p := get(); !reflect.DeepEqual(p.Allowed, AccountLists{"claude": {"myself"}, "opencode/anthropic": {"crew"}}) {
		t.Fatalf("renamed lists = %v", p.Allowed)
	}
}

func TestAccountListsRoundTrip(t *testing.T) {
	l := ParseAccountLists(" codex=a|b|a ; opencode/openai=x;bad;empty=")
	if !reflect.DeepEqual(l, AccountLists{"codex": {"a", "b"}, "opencode/openai": {"x"}}) {
		t.Fatalf("parsed %v", l)
	}
	if got := l.String(); got != "codex=a|b;opencode/openai=x" {
		t.Fatalf("String = %q", got)
	}
	if !l.Allows("cursor", "any") || l.Allows("codex", "c") || !l.Allows("codex", "b") {
		t.Fatal("Allows")
	}
}
